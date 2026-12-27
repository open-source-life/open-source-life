package processing

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	envVarNameRe       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	scriptDeclBlockRe  = regexp.MustCompile(`(?ms)^\s*(?:ENV_VARS|SECRETS|REQUIRED_ENV)\s*=\s*[\[\(\{]([^\]\)\}]*)[\]\)\}]`)
	scriptDeclCommentRe = regexp.MustCompile(`(?m)^\s*(?:#|//)\s*(?:ENV_VARS|ENV|SECRETS)\s*:\s*([^\r\n]+)`)
	quotedStringRe     = regexp.MustCompile(`["']([A-Za-z_][A-Za-z0-9_]*)["']`)
	scriptEnvReadRe    = regexp.MustCompile(`(?:os\.environ\.get|os\.getenv)\(\s*["']([A-Za-z_][A-Za-z0-9_]*)["']|os\.environ\[\s*["']([A-Za-z_][A-Za-z0-9_]*)["']\s*\]|process\.env\.([A-Za-z_][A-Za-z0-9_]*)|process\.env\[\s*["']([A-Za-z_][A-Za-z0-9_]*)["']\s*\]`)
)

func isIgnoredRuntimeEnv(name string) bool {
	if strings.HasPrefix(name, "OSL_") || strings.HasPrefix(name, "PYTHON") {
		return true
	}
	switch name {
	case "PATH", "HOME", "USER", "TMPDIR", "TEMP", "TMP", "TZ", "LANG", "LC_ALL", "PWD", "SHELL":
		return true
	}
	return false
}

func resolveCollectorScriptPath(dir string, cfg CollectorConfig) string {
	if dir == "" {
		return ""
	}
	candidates := []string{}
	if cfg.Script != "" {
		candidates = append(candidates, cfg.Script)
	}
	if cfg.Module != "" {
		modPath := strings.ReplaceAll(cfg.Module, ".", string(os.PathSeparator)) + ".py"
		candidates = append(candidates, modPath)
		if strings.HasPrefix(cfg.Module, "collectors.") {
			trimmed := strings.TrimPrefix(cfg.Module, "collectors.")
			candidates = append(candidates, strings.ReplaceAll(trimmed, ".", string(os.PathSeparator))+".py")
		}
	}
	for _, arg := range cfg.Command {
		if strings.HasSuffix(arg, ".py") || strings.HasSuffix(arg, ".sh") || strings.HasSuffix(arg, ".js") || strings.HasSuffix(arg, ".mjs") {
			candidates = append(candidates, arg)
		}
	}
	for _, rel := range candidates {
		safe, err := safeRelativePath(dir, rel)
		if err != nil || safe == "" {
			continue
		}
		full := filepath.Join(dir, filepath.FromSlash(safe))
		if info, err := os.Stat(full); err == nil && !info.IsDir() {
			return full
		}
	}
	return ""
}

// DiscoverScriptSecrets extracts env var names declared inside a collector's script.
// Explicit declarations (ENV_VARS = [...], SECRETS = [...], REQUIRED_ENV = [...], or "# ENV: ...")
// take precedence; otherwise standard os.environ/os.getenv/process.env reads are discovered.
func DiscoverScriptSecrets(dir string, cfg CollectorConfig) []string {
	path := resolveCollectorScriptPath(dir, cfg)
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if len(raw) > 256*1024 {
		raw = raw[:256*1024]
	}
	src := string(raw)

	seen := map[string]bool{}
	explicit := []string{}
	addTo := func(dst *[]string, name string) {
		name = strings.TrimSpace(name)
		if name == "" || !envVarNameRe.MatchString(name) || isIgnoredRuntimeEnv(name) || seen[name] {
			return
		}
		seen[name] = true
		*dst = append(*dst, name)
	}

	for _, m := range scriptDeclBlockRe.FindAllStringSubmatch(src, -1) {
		for _, q := range quotedStringRe.FindAllStringSubmatch(m[1], -1) {
			addTo(&explicit, q[1])
		}
	}
	for _, m := range scriptDeclCommentRe.FindAllStringSubmatch(src, -1) {
		for _, part := range strings.FieldsFunc(m[1], func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
			addTo(&explicit, part)
		}
	}
	if len(explicit) > 0 {
		return explicit
	}

	inferred := []string{}
	for _, m := range scriptEnvReadRe.FindAllStringSubmatch(src, -1) {
		for _, g := range m[1:] {
			if g != "" {
				addTo(&inferred, g)
			}
		}
	}
	return inferred
}

// CollectorConfig describes a user-supplied collector script loaded from disk.
type CollectorConfig struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Source           string         `json:"source,omitempty"`
	Kind             string         `json:"kind,omitempty"`
	Group            string         `json:"group,omitempty"`
	Node             string         `json:"node,omitempty"`
	Script           string         `json:"script,omitempty"`
	Entry            string         `json:"entry,omitempty"`
	Module           string         `json:"module,omitempty"`
	Command          []string       `json:"command,omitempty"`
	Schema           string         `json:"schema,omitempty"`
	Username         string         `json:"username,omitempty"`
	Connection       string         `json:"connection,omitempty"`
	Interval         int            `json:"interval,omitempty"`
	TimeoutSeconds   int            `json:"timeout_seconds,omitempty"`
	Enabled          *bool          `json:"enabled,omitempty"`
	Monitor          *bool          `json:"monitor,omitempty"`
	ConfirmsCoverage *bool          `json:"confirms_coverage,omitempty"`
	Platforms        []string       `json:"platforms,omitempty"`
	HeartbeatFile    string         `json:"heartbeat_file,omitempty"`
	HeartbeatMount   string         `json:"heartbeat_mount,omitempty"`
	HeartbeatDetail  string         `json:"heartbeat_detail,omitempty"`
	Secrets          []string       `json:"secrets,omitempty"`
	Config           map[string]any `json:"config,omitempty"`
	ManifestPath     string         `json:"manifest_path,omitempty"`
}

func (c CollectorConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

func (c CollectorConfig) IsMonitored() bool {
	return c.Monitor == nil || *c.Monitor
}

func (c CollectorConfig) IsRunnable() bool {
	return c.Kind != "agent" && c.Kind != "external"
}

func (c CollectorConfig) SourceKind() string {
	switch c.Kind {
	case "agent", "external":
		return c.Kind
	default:
		return "collector"
	}
}

func (c CollectorConfig) EffectiveTimeout() int {
	if c.TimeoutSeconds > 0 {
		return c.TimeoutSeconds
	}
	return 120
}

// PayloadMap returns the JSON-serializable map passed to the Python runner.
func (c CollectorConfig) PayloadMap() map[string]any {
	out := map[string]any{
		"id":                c.ID,
		"name":              c.Name,
		"source":            c.Source,
		"kind":              c.Kind,
		"group":             c.Group,
		"interval":          c.Interval,
		"timeout_seconds":   c.EffectiveTimeout(),
		"enabled":           c.IsEnabled(),
		"monitor":           c.IsMonitored(),
		"confirms_coverage": c.ConfirmsCoverage == nil || *c.ConfirmsCoverage,
	}
	if c.Script != "" {
		out["script"] = c.Script
	}
	if c.Entry != "" {
		out["entry"] = c.Entry
	}
	if c.Module != "" {
		out["module"] = c.Module
	}
	if len(c.Command) > 0 {
		out["command"] = c.Command
	}
	if c.Schema != "" {
		out["schema"] = c.Schema
	}
	if c.Username != "" {
		out["username"] = c.Username
	}
	if len(c.Platforms) > 0 {
		out["platforms"] = c.Platforms
	}
	if len(c.Config) > 0 {
		out["config"] = c.Config
	}
	return out
}

// CollectorDir resolves the external user collectors directory.
func CollectorDir(dataDir string) string {
	if configured := strings.TrimSpace(os.Getenv("OSL_COLLECTORS_DIR")); configured != "" {
		return filepath.Clean(configured)
	}
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "collectors")
}

func safeRelativePath(base, rel string) (string, error) {
	if rel == "" {
		return "", nil
	}
	if filepath.IsAbs(rel) {
		return "", sourceError("invalid_request", "Collector paths must be relative to the collectors directory")
	}
	cleaned := filepath.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(os.PathSeparator)) {
		return "", sourceError("invalid_request", "Collector path escapes the collectors directory")
	}
	if base != "" {
		absBase, err := filepath.Abs(base)
		if err != nil {
			return "", err
		}
		absTarget, err := filepath.Abs(filepath.Join(absBase, cleaned))
		if err != nil {
			return "", err
		}
		if absTarget != absBase && !strings.HasPrefix(absTarget, absBase+string(os.PathSeparator)) {
			return "", sourceError("invalid_request", "Collector path escapes the collectors directory")
		}
	}
	return filepath.ToSlash(cleaned), nil
}

func normalizeCollector(dir string, c CollectorConfig) (CollectorConfig, error) {
	c.ID = strings.TrimSpace(c.ID)
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		c.Name = c.ID
	}
	c.Source = strings.TrimSpace(c.Source)
	if c.Source == "" {
		c.Source = c.Name
	}
	if !sourceID.MatchString(c.ID) || len(c.Name) > 200 || len(c.Source) > 200 {
		return c, sourceError("invalid_request", "Collector needs a lowercase ID, name, and source label")
	}
	if c.Kind == "" {
		c.Kind = "collector"
	}
	if c.Group == "" {
		c.Group = "live"
	}
	if c.Schema == "" {
		c.Schema = "osl.raw.v2"
	}
	if c.Interval == 0 {
		c.Interval = 300
	}
	if c.Interval < 15 || c.Interval > 3600 {
		return c, sourceError("invalid_request", "Collector interval must be 15–3600 seconds")
	}
	if c.TimeoutSeconds < 0 || c.TimeoutSeconds > 7200 {
		return c, sourceError("invalid_request", "Collector timeout must be 1–7200 seconds")
	}
	if c.Script != "" {
		rel, err := safeRelativePath(dir, c.Script)
		if err != nil {
			return c, err
		}
		c.Script = rel
	}
	if c.HeartbeatFile != "" {
		rel, err := safeRelativePath("", c.HeartbeatFile)
		if err != nil {
			return c, err
		}
		c.HeartbeatFile = rel
	}
	if c.IsRunnable() && c.Script == "" && c.Module == "" && len(c.Command) == 0 && dir != "" {
		underscored := strings.ReplaceAll(c.ID, "-", "_")
		for _, candidate := range []string{
			c.ID + ".py",
			underscored + ".py",
			filepath.Join(c.ID, "collector.py"),
			filepath.Join("collectors", underscored+".py"),
		} {
			if info, err := os.Stat(filepath.Join(dir, candidate)); err == nil && !info.IsDir() {
				c.Script = filepath.ToSlash(candidate)
				break
			}
		}
	}
	return c, nil
}

// LoadCollectors discovers user collector definitions from dir.
// Missing directories return an empty list without error.
func LoadCollectors(dir string) ([]CollectorConfig, error) {
	if dir == "" {
		return []CollectorConfig{}, nil
	}
	info, err := os.Stat(dir)
	if os.IsNotExist(err) {
		return []CollectorConfig{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("collectors path is not a directory: %s", dir)
	}

	seen := map[string]bool{}
	loaded := []CollectorConfig{}
	add := func(cfg CollectorConfig, manifestPath string) error {
		normalized, err := normalizeCollector(dir, cfg)
		if err != nil {
			return fmt.Errorf("collector %s (%s): %w", cfg.ID, filepath.Base(manifestPath), err)
		}
		if seen[normalized.ID] {
			return fmt.Errorf("duplicate collector id %q", normalized.ID)
		}
		seen[normalized.ID] = true
		normalized.ManifestPath = manifestPath
		loaded = append(loaded, normalized)
		return nil
	}

	// 1. Optional bulk manifest: <dir>/sources.json
	sourcesPath := filepath.Join(dir, "sources.json")
	if raw, err := os.ReadFile(sourcesPath); err == nil {
		var list []CollectorConfig
		if err := json.Unmarshal(raw, &list); err != nil {
			var wrapper struct {
				Collectors []CollectorConfig `json:"collectors"`
			}
			if wErr := json.Unmarshal(raw, &wrapper); wErr != nil {
				return nil, fmt.Errorf("parse %s: %w", sourcesPath, err)
			}
			list = wrapper.Collectors
		}
		for _, item := range list {
			if err := add(item, sourcesPath); err != nil {
				return nil, err
			}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	// 2. Drop-in per-collector manifests: <dir>/<id>.json or <dir>/<id>/{manifest,collector}.json
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || name == "sources.json" || name == "auth.json" {
			continue
		}
		full := filepath.Join(dir, name)
		if !entry.IsDir() {
			if !strings.HasSuffix(name, ".json") {
				continue
			}
			raw, err := os.ReadFile(full)
			if err != nil {
				return nil, err
			}
			var item CollectorConfig
			if err := json.Unmarshal(raw, &item); err != nil {
				return nil, fmt.Errorf("parse %s: %w", full, err)
			}
			if item.ID == "" {
				item.ID = strings.TrimSuffix(name, ".json")
			}
			if err := add(item, full); err != nil {
				return nil, err
			}
			continue
		}
		for _, manifestName := range []string{"manifest.json", "collector.json"} {
			manifestPath := filepath.Join(full, manifestName)
			raw, err := os.ReadFile(manifestPath)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			var item CollectorConfig
			if err := json.Unmarshal(raw, &item); err != nil {
				return nil, fmt.Errorf("parse %s: %w", manifestPath, err)
			}
			if item.ID == "" {
				item.ID = name
			}
			if item.Script != "" && !strings.Contains(item.Script, "/") {
				candidate := filepath.Join(name, item.Script)
				if _, e := os.Stat(filepath.Join(dir, candidate)); e == nil {
					item.Script = filepath.ToSlash(candidate)
				}
			}
			if err := add(item, manifestPath); err != nil {
				return nil, err
			}
			break
		}
	}

	sort.Slice(loaded, func(i, j int) bool { return loaded[i].ID < loaded[j].ID })
	return loaded, nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SaveCollector writes or updates a user collector manifest (and optional script) inside dir.
func SaveCollector(dir string, cfg CollectorConfig, scriptSource *string) (CollectorConfig, error) {
	if dir == "" {
		return CollectorConfig{}, sourceError("invalid_request", "Collectors directory unavailable")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return CollectorConfig{}, err
	}
	if scriptSource != nil && cfg.Script == "" {
		cfg.Script = cfg.ID + ".py"
	}
	normalized, err := normalizeCollector(dir, cfg)
	if err != nil {
		return CollectorConfig{}, err
	}
	if normalized.Schema != "osl.raw.v2" {
		return CollectorConfig{}, sourceError("invalid_request", "Unsupported ingestion schema")
	}
	if scriptSource != nil {
		if normalized.Script == "" {
			normalized.Script = normalized.ID + ".py"
		}
		target := filepath.Join(dir, filepath.FromSlash(normalized.Script))
		if err := atomicWriteFile(target, []byte(*scriptSource), 0600); err != nil {
			return CollectorConfig{}, err
		}
	}

	// If this collector already lives in sources.json, update it in place.
	sourcesPath := filepath.Join(dir, "sources.json")
	if raw, err := os.ReadFile(sourcesPath); err == nil {
		var list []CollectorConfig
		if json.Unmarshal(raw, &list) == nil {
			for i := range list {
				if list[i].ID == normalized.ID {
					toStore := normalized
					toStore.ManifestPath = ""
					list[i] = toStore
					encoded, err := json.MarshalIndent(list, "", "  ")
					if err != nil {
						return CollectorConfig{}, err
					}
					if err := atomicWriteFile(sourcesPath, append(encoded, '\n'), 0600); err != nil {
						return CollectorConfig{}, err
					}
					normalized.ManifestPath = sourcesPath
					return normalized, nil
				}
			}
		}
	}

	// Otherwise store as a clean drop-in <id>.json file.
	manifestPath := filepath.Join(dir, normalized.ID+".json")
	toStore := normalized
	toStore.ManifestPath = ""
	encoded, err := json.MarshalIndent(toStore, "", "  ")
	if err != nil {
		return CollectorConfig{}, err
	}
	if err := atomicWriteFile(manifestPath, append(encoded, '\n'), 0600); err != nil {
		return CollectorConfig{}, err
	}
	normalized.ManifestPath = manifestPath
	return normalized, nil
}

// DeleteCollector removes a collector manifest (and owned drop-in script) from dir.
func DeleteCollector(dir, id string) error {
	if !sourceID.MatchString(id) {
		return sourceError("invalid_request", "Invalid collector ID")
	}
	if dir == "" {
		return sourceError("not_found", "Collector unavailable")
	}

	// 1. Check drop-in <id>.json
	dropIn := filepath.Join(dir, id+".json")
	if raw, err := os.ReadFile(dropIn); err == nil {
		var item CollectorConfig
		_ = json.Unmarshal(raw, &item)
		if err := os.Remove(dropIn); err != nil && !os.IsNotExist(err) {
			return err
		}
		if item.Script == id+".py" || item.Script == "" {
			_ = os.Remove(filepath.Join(dir, id+".py"))
		}
		return nil
	}

	// 2. Check subdirectory manifest
	for _, manifestName := range []string{"manifest.json", "collector.json"} {
		manifestPath := filepath.Join(dir, id, manifestName)
		if _, err := os.Stat(manifestPath); err == nil {
			return os.Remove(manifestPath)
		}
	}

	// 3. Check sources.json entry
	sourcesPath := filepath.Join(dir, "sources.json")
	if raw, err := os.ReadFile(sourcesPath); err == nil {
		var list []CollectorConfig
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		filtered := make([]CollectorConfig, 0, len(list))
		found := false
		for _, item := range list {
			if item.ID == id {
				found = true
				continue
			}
			filtered = append(filtered, item)
		}
		if found {
			encoded, err := json.MarshalIndent(filtered, "", "  ")
			if err != nil {
				return err
			}
			return atomicWriteFile(sourcesPath, append(encoded, '\n'), 0600)
		}
	}

	return sourceError("not_found", "Collector unavailable")
}
