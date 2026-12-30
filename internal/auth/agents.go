package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Agents are operational credentials, never owner sessions or replicated data.
type Agent struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Sources     []string `json:"sources"`
	Streams     []string `json:"streams"`
	Actions     []string `json:"actions"`
	CreatedAt   string   `json:"created_at"`
	LastUsedAt  string   `json:"last_used_at,omitempty"`
	ToolCalls   int64    `json:"tool_calls,omitempty"`
	ClientName  string   `json:"client_name,omitempty"`
	ExpiresAt   string   `json:"expires_at,omitempty"`
	Hash        string   `json:"hash,omitempty"`
	RefreshHash string   `json:"refresh_hash,omitempty"`
}

func (a Agent) Allows(source, action string) bool {
	return slices.Contains(a.Sources, source) && slices.Contains(a.Actions, action)
}
func (a Agent) AllowsContent(stream, action string) bool {
	return slices.Contains(a.Streams, stream) && slices.Contains(a.Actions, action)
}
func (a Agent) AllowsWiki(action string) bool {
	if action == "wiki:read" {
		return slices.Contains(a.Actions, "wiki:read") ||
			slices.Contains(a.Actions, "wiki:write") ||
			slices.Contains(a.Actions, "wiki:delete")
	}
	return slices.Contains(a.Actions, action)
}
func (a Agent) AllowsArchiveRead() bool {
	return slices.Contains(a.Actions, "archive:read")
}
func (a Agent) AllowsDevicePing() bool {
	return slices.Contains(a.Actions, "devices:ping")
}
func (m *Manager) readAgents() ([]Agent, error) {
	raw, err := os.ReadFile(filepath.Join(m.cfg.DataDir, "agents.json"))
	if os.IsNotExist(err) {
		return []Agent{}, nil
	}
	if err != nil {
		return nil, err
	}
	var agents []Agent
	err = json.Unmarshal(raw, &agents)
	return agents, err
}
// LookupAgentToken validates a raw agent token directly against dataDir/agents.json
// without mutating any local auth state (used by direct stdio CLI commands).
func LookupAgentToken(dataDir, token string) (Agent, bool) {
	if token == "" {
		return Agent{}, false
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "agents.json"))
	if err != nil {
		return Agent{}, false
	}
	var agents []Agent
	if err := json.Unmarshal(raw, &agents); err != nil {
		return Agent{}, false
	}
	hash := digest(token)
	now := time.Now().UTC()
	for _, a := range agents {
		if equal(hash, a.Hash) {
			if a.ExpiresAt != "" {
				if exp, err := time.Parse(time.RFC3339Nano, a.ExpiresAt); err == nil && now.After(exp) {
					return Agent{}, false
				}
			}
			a.Hash = ""
			a.RefreshHash = ""
			return a, true
		}
	}
	return Agent{}, false
}
func (m *Manager) ValidateAgentToken(token string) (Agent, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := LookupAgentToken(m.cfg.DataDir, token)
	if !ok {
		return Agent{}, false
	}
	if u, exists := m.agentUsage[a.ID]; exists {
		a.LastUsedAt = u.LastUsedAt
		a.ToolCalls = u.ToolCalls
	}
	return a, true
}
func (m *Manager) RecordAgentUsage(agentID string) {
	if agentID == "" {
		return
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.agentUsage[agentID]
	u.LastUsedAt = nowStr
	u.ToolCalls++
	shouldPersist := u.LastPersisted.IsZero() || now.Sub(u.LastPersisted) >= 15*time.Second
	if shouldPersist {
		u.LastPersisted = now
	}
	m.agentUsage[agentID] = u
	if !shouldPersist {
		return
	}
	agents, err := m.readAgents()
	if err != nil {
		return
	}
	changed := false
	for i := range agents {
		if agents[i].ID == agentID {
			agents[i].LastUsedAt = u.LastUsedAt
			agents[i].ToolCalls = u.ToolCalls
			changed = true
			break
		}
	}
	if changed {
		_ = m.saveAgents(agents)
	}
}
func (m *Manager) Agent(r *http.Request) (Agent, bool) {
	if r.Header.Get("Origin") != "" {
		return Agent{}, false
	}
	value := r.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Bearer ") {
		return Agent{}, false
	}
	return m.ValidateAgentToken(strings.TrimPrefix(value, "Bearer "))
}
func (m *Manager) Agents() ([]Agent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	agents, err := m.readAgents()
	for i := range agents {
		if u, ok := m.agentUsage[agents[i].ID]; ok {
			if u.LastUsedAt > agents[i].LastUsedAt {
				agents[i].LastUsedAt = u.LastUsedAt
			}
			if u.ToolCalls > agents[i].ToolCalls {
				agents[i].ToolCalls = u.ToolCalls
			}
		}
		agents[i].Hash = ""
		agents[i].RefreshHash = ""
	}
	return agents, err
}
func (m *Manager) saveAgents(agents []Agent) error {
	raw, err := json.Marshal(agents)
	if err != nil {
		return err
	}
	return writeFileAtomic(m.cfg.DataDir, ".agents-*", "agents.json", raw)
}
func (m *Manager) CreateAgent(a Agent) (Agent, string, error) {
	allowed := []string{"sources:read", "sources:write", "sources:configure", "item.create", "item.update", "item.delete", "status.change", "wiki:read", "wiki:write", "wiki:delete", "archive:read", "devices:ping"}
	if strings.TrimSpace(a.Name) == "" || len(a.Name) > 100 || len(a.Actions) == 0 {
		return Agent{}, "", errors.New("agent needs a name and explicit actions")
	}
	for _, action := range a.Actions {
		if !slices.Contains(allowed, action) {
			return Agent{}, "", errors.New("unsupported agent action")
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	agents, err := m.readAgents()
	if err != nil {
		return Agent{}, "", err
	}
	token := "osl_agent_" + randomToken()
	a.ID = randomToken()
	a.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	a.Hash = digest(token)
	if err = m.saveAgents(append(agents, a)); err != nil {
		return Agent{}, "", err
	}
	a.Hash = ""
	a.RefreshHash = ""
	return a, token, nil
}
func (m *Manager) CreateOAuthAgent(a Agent, accessTTL time.Duration) (Agent, string, string, error) {
	if accessTTL <= 0 {
		accessTTL = 30 * 24 * time.Hour
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	agents, err := m.readAgents()
	if err != nil {
		return Agent{}, "", "", err
	}
	token := "osl_agent_" + randomToken()
	refresh := "osl_refresh_" + randomToken()
	now := time.Now().UTC()
	a.ID = randomToken()
	a.CreatedAt = now.Format(time.RFC3339Nano)
	a.ExpiresAt = now.Add(accessTTL).Format(time.RFC3339Nano)
	a.Hash = digest(token)
	a.RefreshHash = digest(refresh)
	if err = m.saveAgents(append(agents, a)); err != nil {
		return Agent{}, "", "", err
	}
	a.Hash = ""
	a.RefreshHash = ""
	return a, token, refresh, nil
}
const refreshGraceWindow = 30 * time.Second

func (m *Manager) RotateOAuthAgentToken(refreshToken string, accessTTL time.Duration) (Agent, string, string, bool, error) {
	if refreshToken == "" {
		return Agent{}, "", "", false, nil
	}
	if accessTTL <= 0 {
		accessTTL = 30 * 24 * time.Hour
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for k, g := range m.refreshGrace {
		if now.After(g.Expires) {
			delete(m.refreshGrace, k)
		}
	}
	agents, err := m.readAgents()
	if err != nil {
		return Agent{}, "", "", false, err
	}
	refHash := digest(refreshToken)
	if g, ok := m.refreshGrace[refHash]; ok && !now.After(g.Expires) {
		for _, a := range agents {
			if a.ID == g.AgentID {
				out := a
				out.Hash = ""
				out.RefreshHash = ""
				return out, g.AccessToken, g.RefreshToken, true, nil
			}
		}
		delete(m.refreshGrace, refHash)
	}
	for i := range agents {
		if equal(refHash, agents[i].RefreshHash) {
			newToken := "osl_agent_" + randomToken()
			newRefresh := "osl_refresh_" + randomToken()
			agents[i].Hash = digest(newToken)
			agents[i].RefreshHash = digest(newRefresh)
			agents[i].ExpiresAt = now.Add(accessTTL).Format(time.RFC3339Nano)
			agents[i].LastUsedAt = now.Format(time.RFC3339Nano)
			if err := m.saveAgents(agents); err != nil {
				return Agent{}, "", "", false, err
			}
			m.refreshGrace[refHash] = refreshGraceEntry{
				AgentID:      agents[i].ID,
				AccessToken:  newToken,
				RefreshToken: newRefresh,
				Expires:      now.Add(refreshGraceWindow),
			}
			out := agents[i]
			out.Hash = ""
			out.RefreshHash = ""
			return out, newToken, newRefresh, true, nil
		}
	}
	return Agent{}, "", "", false, nil
}
func (m *Manager) RevokeAgent(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.agentUsage, id)
	for k, g := range m.refreshGrace {
		if g.AgentID == id {
			delete(m.refreshGrace, k)
		}
	}
	agents, err := m.readAgents()
	if err != nil {
		return err
	}
	return m.saveAgents(slices.DeleteFunc(agents, func(a Agent) bool { return a.ID == id }))
}
