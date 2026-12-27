package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/open-source-life/open-source-life/internal/model"
)

const defaultVaultID = "default"

var vaultIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

type vaultRecord struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
}

type vaultRegistry struct {
	ActiveID string        `json:"active_id"`
	Vaults   []vaultRecord `json:"vaults"`
}

func (s *Service) vaultsFilePath() string {
	return filepath.Join(s.cfg.DataDir, "vaults.json")
}

func (s *Service) vaultPaths(id string) (dataDir, archivePath, wikiPath, keyDir string) {
	if id == defaultVaultID {
		return s.cfg.DataDir, s.cfg.ArchivePath, s.cfg.WikiPath, filepath.Join(s.cfg.DataDir, "private")
	}
	dir := filepath.Join(s.cfg.DataDir, "vaults", id)
	return dir, filepath.Join(dir, "archive"), filepath.Join(dir, "wiki"), filepath.Join(dir, "private")
}

func (s *Service) loadVaultRegistryLocked() (vaultRegistry, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	raw, err := os.ReadFile(s.vaultsFilePath())
	if errors.Is(err, os.ErrNotExist) {
		return vaultRegistry{
			ActiveID: defaultVaultID,
			Vaults: []vaultRecord{
				{ID: defaultVaultID, Name: "Main", CreatedAt: now},
			},
		}, nil
	}
	if err != nil {
		return vaultRegistry{}, err
	}
	var reg vaultRegistry
	if err := json.Unmarshal(raw, &reg); err != nil {
		return vaultRegistry{}, fmt.Errorf("read vaults.json: %w", err)
	}
	valid := make([]vaultRecord, 0, len(reg.Vaults))
	seen := map[string]bool{}
	for _, v := range reg.Vaults {
		if !vaultIDRe.MatchString(v.ID) || seen[v.ID] {
			continue
		}
		seen[v.ID] = true
		if strings.TrimSpace(v.Name) == "" {
			v.Name = v.ID
		}
		if v.CreatedAt == "" {
			v.CreatedAt = now
		}
		valid = append(valid, v)
	}
	if len(valid) == 0 {
		valid = []vaultRecord{{ID: defaultVaultID, Name: "Main", CreatedAt: now}}
	}
	reg.Vaults = valid
	if !seen[reg.ActiveID] {
		reg.ActiveID = reg.Vaults[0].ID
	}
	return reg, nil
}

func (s *Service) saveVaultRegistryLocked(reg vaultRegistry) error {
	return writeJSONAtomic(s.vaultsFilePath(), reg)
}

func (s *Service) snapshotVaultsLocked(reg vaultRegistry) model.VaultsState {
	out := model.VaultsState{
		ActiveID: reg.ActiveID,
		Vaults:   make([]model.Vault, 0, len(reg.Vaults)),
	}
	for _, v := range reg.Vaults {
		dataDir, _, _, _ := s.vaultPaths(v.ID)
		out.Vaults = append(out.Vaults, model.Vault{
			ID:        v.ID,
			Name:      v.Name,
			CreatedAt: v.CreatedAt,
			Active:    v.ID == reg.ActiveID,
			Default:   v.ID == defaultVaultID,
			SizeBytes: vaultDataSize(dataDir, v.ID == defaultVaultID),
		})
	}
	return out
}

func vaultDataSize(dataDir string, isDefault bool) int64 {
	var total int64
	addFile := func(p string) {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			total += fi.Size()
		}
	}
	addDir := func(p string) {
		_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
				total += fi.Size()
			}
			return nil
		})
	}
	addFile(filepath.Join(dataDir, "open-source-life.sqlite"))
	addFile(filepath.Join(dataDir, "open-source-life.sqlite-wal"))
	addFile(filepath.Join(dataDir, "archive", "Data", "Records.sqlite"))
	addDir(filepath.Join(dataDir, "wiki-blobs"))
	addDir(filepath.Join(dataDir, "collectors"))
	if !isDefault {
		addDir(filepath.Join(dataDir, "wiki"))
	}
	return total
}

func sanitizeVaultName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > 60 {
		return "", &model.Error{Code: "invalid_request", Message: "Vault name must be 1–60 characters"}
	}
	return name, nil
}

func generateVaultID(name string, existing map[string]bool) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 32 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" || slug == defaultVaultID {
		slug = "vault"
	}
	if !existing[slug] && vaultIDRe.MatchString(slug) {
		return slug
	}
	var rnd [4]byte
	for {
		_, _ = rand.Read(rnd[:])
		candidate := slug + "-" + hex.EncodeToString(rnd[:])
		if !existing[candidate] && vaultIDRe.MatchString(candidate) {
			return candidate
		}
	}
}

// Vaults returns all configured vaults and which one is active.
func (s *Service) Vaults(ctx context.Context) (model.VaultsState, error) {
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()
	reg, err := s.loadVaultRegistryLocked()
	if err != nil {
		return model.VaultsState{}, err
	}
	return s.snapshotVaultsLocked(reg), nil
}

// CreateVault creates a new isolated vault directory and optionally switches to it immediately.
func (s *Service) CreateVault(ctx context.Context, rawName string, switchNow bool) (model.VaultsState, error) {
	name, err := sanitizeVaultName(rawName)
	if err != nil {
		return model.VaultsState{}, err
	}
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()

	reg, err := s.loadVaultRegistryLocked()
	if err != nil {
		return model.VaultsState{}, err
	}
	existing := map[string]bool{}
	for _, v := range reg.Vaults {
		existing[v.ID] = true
	}
	id := generateVaultID(name, existing)
	vaultDir, _, _, _ := s.vaultPaths(id)
	if err := os.MkdirAll(vaultDir, 0700); err != nil {
		return model.VaultsState{}, err
	}

	reg.Vaults = append(reg.Vaults, vaultRecord{
		ID:        id,
		Name:      name,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err := s.saveVaultRegistryLocked(reg); err != nil {
		_ = os.RemoveAll(vaultDir)
		return model.VaultsState{}, err
	}

	if switchNow {
		if err := s.switchVaultLocked(id, &reg); err != nil {
			return model.VaultsState{}, err
		}
	}
	return s.snapshotVaultsLocked(reg), nil
}

// SwitchVault live-switches the running node to another vault without restarting the HTTP server.
func (s *Service) SwitchVault(ctx context.Context, id string) (model.VaultsState, error) {
	id = strings.TrimSpace(id)
	if !vaultIDRe.MatchString(id) {
		return model.VaultsState{}, &model.Error{Code: "invalid_request", Message: "Invalid vault ID"}
	}
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()

	reg, err := s.loadVaultRegistryLocked()
	if err != nil {
		return model.VaultsState{}, err
	}
	found := false
	for _, v := range reg.Vaults {
		if v.ID == id {
			found = true
			break
		}
	}
	if !found {
		return model.VaultsState{}, &model.Error{Code: "not_found", Message: "Vault not found"}
	}
	if err := s.switchVaultLocked(id, &reg); err != nil {
		return model.VaultsState{}, err
	}
	return s.snapshotVaultsLocked(reg), nil
}

// RenameVault updates a vault's display name.
func (s *Service) RenameVault(ctx context.Context, id, rawName string) (model.VaultsState, error) {
	id = strings.TrimSpace(id)
	name, err := sanitizeVaultName(rawName)
	if err != nil {
		return model.VaultsState{}, err
	}
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()

	reg, err := s.loadVaultRegistryLocked()
	if err != nil {
		return model.VaultsState{}, err
	}
	found := false
	for i := range reg.Vaults {
		if reg.Vaults[i].ID == id {
			reg.Vaults[i].Name = name
			found = true
			break
		}
	}
	if !found {
		return model.VaultsState{}, &model.Error{Code: "not_found", Message: "Vault not found"}
	}
	if err := s.saveVaultRegistryLocked(reg); err != nil {
		return model.VaultsState{}, err
	}
	return s.snapshotVaultsLocked(reg), nil
}

// DeleteVault removes a vault and its database/files. If deleting the active vault,
// the server first live-switches to another remaining vault so all file handles close cleanly.
func (s *Service) DeleteVault(ctx context.Context, id string) (model.VaultsState, error) {
	id = strings.TrimSpace(id)
	if !vaultIDRe.MatchString(id) {
		return model.VaultsState{}, &model.Error{Code: "invalid_request", Message: "Invalid vault ID"}
	}
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()

	reg, err := s.loadVaultRegistryLocked()
	if err != nil {
		return model.VaultsState{}, err
	}
	idx := -1
	for i, v := range reg.Vaults {
		if v.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return model.VaultsState{}, &model.Error{Code: "not_found", Message: "Vault not found"}
	}
	if len(reg.Vaults) <= 1 {
		return model.VaultsState{}, &model.Error{Code: "invalid_request", Message: "Cannot delete the last remaining vault. Create another vault first."}
	}

	// Switch away first so the deleted vault's SQLite DB and watchers are completely closed.
	if reg.ActiveID == id {
		nextID := reg.Vaults[0].ID
		if nextID == id {
			nextID = reg.Vaults[1].ID
		}
		if err := s.switchVaultLocked(nextID, &reg); err != nil {
			return model.VaultsState{}, err
		}
	}

	if err := s.wipeVaultFiles(id); err != nil {
		return model.VaultsState{}, err
	}

	reg.Vaults = append(reg.Vaults[:idx], reg.Vaults[idx+1:]...)
	if err := s.saveVaultRegistryLocked(reg); err != nil {
		return model.VaultsState{}, err
	}
	return s.snapshotVaultsLocked(reg), nil
}

func (s *Service) switchVaultLocked(targetID string, reg *vaultRegistry) error {
	if s.current != nil && s.current.vaultID == targetID && reg.ActiveID == targetID {
		return nil
	}
	next, err := s.openNode(targetID)
	if err != nil {
		return err
	}
	prev := s.current
	s.installNode(next)
	reg.ActiveID = targetID
	if err := s.saveVaultRegistryLocked(*reg); err != nil {
		// Roll back handler swap on registry write failure.
		if prev != nil {
			s.installNode(prev)
		}
		next.close()
		return err
	}
	if prev != nil {
		prev.close()
	}
	if next.refreshWidget != nil {
		next.refreshWidget()
	}
	return nil
}

func (s *Service) wipeVaultFiles(id string) error {
	if id == defaultVaultID {
		// Preserve root auth sessions, certs, service-url, vaults.json, and sub-vaults directory.
		targets := []string{
			"open-source-life.sqlite",
			"open-source-life.sqlite-wal",
			"open-source-life.sqlite-shm",
			"archive",
			"archive-index.sqlite",
			"archive-index.sqlite-wal",
			"archive-index.sqlite-shm",
			"archive-media-manifest.json",
			"wiki",
			"wiki-blobs",
			"collectors",
			"exports",
			filepath.Join("private", "cluster-key"),
			filepath.Join("private", "identity.key"),
		}
		for _, rel := range targets {
			if err := os.RemoveAll(filepath.Join(s.cfg.DataDir, rel)); err != nil {
				return err
			}
		}
		return nil
	}
	dir := filepath.Join(s.cfg.DataDir, "vaults", id)
	return os.RemoveAll(dir)
}
