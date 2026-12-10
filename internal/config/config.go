package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// AdapterConfig defines a CLI agent or shell profile.
type AdapterConfig struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Kind         string            `json:"kind"` // trae | claude | claude-deepseek | codex | gemini | shell | custom
	Command      string            `json:"command"`
	DefaultArgs  []string          `json:"defaultArgs"`
	Models       []string          `json:"models"`
	DefaultModel string            `json:"defaultModel,omitempty"`
	Env          map[string]string `json:"env"`
	Builtin      bool              `json:"builtin,omitempty"`
}

// Config is persisted in <dataDir>/config.json.
type Config struct {
	Port                    int                      `json:"port"`
	AutoOpenBrowser         bool                     `json:"autoOpenBrowser"`
	GitPath                 string                   `json:"gitPath"`
	WorkspacesDir           string                   `json:"workspacesDir"`
	DefaultViewMode         string                   `json:"defaultViewMode"`       // chat | terminal
	DefaultPermissionMode   string                   `json:"defaultPermissionMode"` // plan | default | acceptEdits | bypassPermissions
	LeadStrictOrchestration bool                     `json:"leadStrictOrchestration"`
	LeadAutoReport          bool                     `json:"leadAutoReport"`
	Theme                   string                   `json:"theme"` // light | dark
	Adapters                map[string]AdapterConfig `json:"adapters"`
}

// BuiltinOrder defines the preferred display order of built-in adapters.
var BuiltinOrder = []string{
	"trae",
	"claude",
	"claude-deepseek",
	"codex",
	"gemini",
	"shell",
}

// DefaultAdapters returns a fresh copy of the 6 built-in adapter profiles.
func DefaultAdapters() map[string]AdapterConfig {
	return map[string]AdapterConfig{
		"trae": {
			ID:           "trae",
			Name:         "Trae 2.0 CLI",
			Kind:         "trae",
			Command:      "trae-cli",
			DefaultArgs:  []string{"interactive"},
			Models:       []string{"doubao-seed-code", "deepseek-v3", "claude-sonnet-4"},
			DefaultModel: "doubao-seed-code",
			Env: map[string]string{
				"HTTP_PROXY": "",
				"NO_PROXY":   "localhost,127.0.0.1",
			},
			Builtin: true,
		},
		"claude": {
			ID:           "claude",
			Name:         "Claude Code",
			Kind:         "claude",
			Command:      "claude",
			DefaultArgs:  []string{},
			Models:       []string{"claude-sonnet-4-6", "claude-opus-4-6", "claude-haiku-4-5"},
			DefaultModel: "claude-sonnet-4-6",
			Env:          map[string]string{},
			Builtin:      true,
		},
		"claude-deepseek": {
			ID:           "claude-deepseek",
			Name:         "Claude Code (DeepSeek)",
			Kind:         "claude-deepseek",
			Command:      "claude",
			DefaultArgs:  []string{},
			Models:       []string{"deepseek-chat", "deepseek-reasoner"},
			DefaultModel: "deepseek-chat",
			Env: map[string]string{
				"ANTHROPIC_BASE_URL":                       "https://api.deepseek.com/anthropic",
				"ANTHROPIC_AUTH_TOKEN":                     "",
				"ANTHROPIC_MODEL":                          "deepseek-chat",
				"ANTHROPIC_SMALL_FAST_MODEL":               "deepseek-chat",
				"API_TIMEOUT_MS":                           "600000",
				"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
			},
			Builtin: true,
		},
		"codex": {
			ID:           "codex",
			Name:         "Codex CLI",
			Kind:         "codex",
			Command:      "codex",
			DefaultArgs:  []string{},
			Models:       []string{"gpt-5.3-codex", "o4-mini"},
			DefaultModel: "gpt-5.3-codex",
			Env:          map[string]string{},
			Builtin:      true,
		},
		"gemini": {
			ID:           "gemini",
			Name:         "Gemini CLI",
			Kind:         "gemini",
			Command:      "gemini",
			DefaultArgs:  []string{},
			Models:       []string{"gemini-2.5-pro", "gemini-2.5-flash"},
			DefaultModel: "gemini-2.5-pro",
			Env:          map[string]string{},
			Builtin:      true,
		},
		"shell": {
			ID:           "shell",
			Name:         "PowerShell",
			Kind:         "shell",
			Command:      "pwsh.exe",
			DefaultArgs:  []string{"-NoLogo"},
			Models:       []string{},
			DefaultModel: "",
			Env:          map[string]string{},
			Builtin:      true,
		},
	}
}

// DefaultConfig creates a default Config struct.
func DefaultConfig() Config {
	return Config{
		Port:                    0,
		AutoOpenBrowser:         true,
		GitPath:                 "",
		WorkspacesDir:           "./data/workspaces",
		DefaultViewMode:         "chat",
		DefaultPermissionMode:   "bypassPermissions",
		LeadStrictOrchestration: true,
		LeadAutoReport:          true,
		Theme:                   "light",
		Adapters:                DefaultAdapters(),
	}
}

// ResolveDataDir determines the portable data directory without touching Registry or AppData.
func ResolveDataDir(flagDataDir string) (string, error) {
	if d := strings.TrimSpace(flagDataDir); d != "" {
		return filepath.Abs(d)
	}
	if d := strings.TrimSpace(os.Getenv("COVE_DATA_DIR")); d != "" {
		return filepath.Abs(d)
	}
	exe, err := os.Executable()
	if err == nil && exe != "" {
		return filepath.Join(filepath.Dir(exe), "data"), nil
	}
	return filepath.Abs("./data")
}

// Manager manages reading and writing config.json and portable directories.
type Manager struct {
	mu      sync.RWMutex
	dataDir string
	cfgPath string
	cfg     Config
}

// NewManager initializes the portable directory structure and loads or creates config.json.
func NewManager(dataDir string) (*Manager, error) {
	absDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}
	if err := os.MkdirAll(absDataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(absDataDir, "logs"), 0o755); err != nil {
		return nil, fmt.Errorf("create logs dir: %w", err)
	}

	m := &Manager{
		dataDir: absDataDir,
		cfgPath: filepath.Join(absDataDir, "config.json"),
		cfg:     DefaultConfig(),
	}

	if data, err := os.ReadFile(m.cfgPath); err == nil {
		// Seed with defaults so newly introduced boolean fields (e.g. leadStrictOrchestration)
		// keep their intended default when upgrading an older config.json.
		loaded := DefaultConfig()
		loaded.Adapters = nil
		if err := json.Unmarshal(data, &loaded); err != nil {
			return nil, fmt.Errorf("parse %s: %w", m.cfgPath, err)
		}
		m.cfg = normalizeConfig(loaded)
	} else if errors.Is(err, os.ErrNotExist) {
		if err := m.saveLocked(); err != nil {
			return nil, fmt.Errorf("write default config: %w", err)
		}
	} else {
		return nil, fmt.Errorf("read %s: %w", m.cfgPath, err)
	}

	if err := os.MkdirAll(m.WorkspacesDir(), 0o755); err != nil {
		return nil, fmt.Errorf("create workspaces dir: %w", err)
	}

	return m, nil
}

func normalizeConfig(in Config) Config {
	def := DefaultConfig()
	if in.Port < 0 || in.Port > 65535 {
		in.Port = 0
	}
	if in.WorkspacesDir == "" {
		in.WorkspacesDir = def.WorkspacesDir
	}
	if in.DefaultViewMode != "chat" && in.DefaultViewMode != "terminal" {
		in.DefaultViewMode = "chat"
	}
	switch strings.TrimSpace(in.DefaultPermissionMode) {
	case "plan", "default", "acceptEdits", "bypassPermissions":
		in.DefaultPermissionMode = strings.TrimSpace(in.DefaultPermissionMode)
	default:
		in.DefaultPermissionMode = def.DefaultPermissionMode
	}
	if in.Theme != "light" && in.Theme != "dark" {
		in.Theme = "light"
	}
	if in.Adapters == nil {
		in.Adapters = map[string]AdapterConfig{}
	}
	// Ensure all built-in adapters exist while preserving user customizations.
	for id, base := range def.Adapters {
		if existing, ok := in.Adapters[id]; !ok {
			in.Adapters[id] = base
		} else {
			existing.ID = id
			if existing.Name == "" {
				existing.Name = base.Name
			}
			if existing.Kind == "" {
				existing.Kind = base.Kind
			}
			if existing.Command == "" {
				existing.Command = base.Command
			}
			if existing.DefaultArgs == nil {
				existing.DefaultArgs = []string{}
			}
			if existing.Models == nil {
				existing.Models = []string{}
			}
			if existing.Env == nil {
				existing.Env = map[string]string{}
			}
			existing.Builtin = true
			in.Adapters[id] = existing
		}
	}
	for id, ad := range in.Adapters {
		ad.ID = id
		if ad.Kind == "" {
			ad.Kind = "custom"
		}
		if ad.DefaultArgs == nil {
			ad.DefaultArgs = []string{}
		}
		if ad.Models == nil {
			ad.Models = []string{}
		}
		if ad.Env == nil {
			ad.Env = map[string]string{}
		}
		in.Adapters[id] = ad
	}
	return in
}

func cloneAdapter(a AdapterConfig) AdapterConfig {
	out := a
	out.DefaultArgs = slices.Clone(a.DefaultArgs)
	if out.DefaultArgs == nil {
		out.DefaultArgs = []string{}
	}
	out.Models = slices.Clone(a.Models)
	if out.Models == nil {
		out.Models = []string{}
	}
	out.Env = make(map[string]string, len(a.Env))
	for k, v := range a.Env {
		out.Env[k] = v
	}
	return out
}

func cloneConfig(c Config) Config {
	out := c
	out.Adapters = make(map[string]AdapterConfig, len(c.Adapters))
	for k, v := range c.Adapters {
		out.Adapters[k] = cloneAdapter(v)
	}
	return out
}

// DataDir returns the absolute path to the portable data directory.
func (m *Manager) DataDir() string {
	return m.dataDir
}

// LogsDir returns the absolute path to the logs directory.
func (m *Manager) LogsDir() string {
	return filepath.Join(m.dataDir, "logs")
}

// LeadsDir returns the absolute path to the isolated Lead coordinator homes directory.
func (m *Manager) LeadsDir() string {
	return filepath.Join(m.dataDir, "leads")
}

// AttachmentsDir returns the absolute path to the portable attachments directory.
func (m *Manager) AttachmentsDir() string {
	return filepath.Join(m.dataDir, "attachments")
}

// DBPath returns the absolute path to cove.db.
func (m *Manager) DBPath() string {
	return filepath.Join(m.dataDir, "cove.db")
}

// ConfigPath returns the absolute path to config.json.
func (m *Manager) ConfigPath() string {
	return m.cfgPath
}

// WorkspacesDir resolves the effective workspaces root directory.
func (m *Manager) WorkspacesDir() string {
	m.mu.RLock()
	ws := strings.TrimSpace(m.cfg.WorkspacesDir)
	m.mu.RUnlock()

	if ws == "" || ws == "./data/workspaces" || ws == `.\data\workspaces` || ws == "data/workspaces" {
		return filepath.Join(m.dataDir, "workspaces")
	}
	if filepath.IsAbs(ws) {
		return filepath.Clean(ws)
	}
	return filepath.Clean(filepath.Join(filepath.Dir(m.dataDir), ws))
}

// Get returns a deep copy of the current configuration.
func (m *Manager) Get() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneConfig(m.cfg)
}

// Update replaces global settings and optionally adapters, persisting to disk.
func (m *Manager) Update(next Config) (Config, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Preserve existing adapters if caller omitted the adapters map.
	if next.Adapters == nil {
		next.Adapters = cloneConfig(m.cfg).Adapters
	}
	m.cfg = normalizeConfig(next)
	if err := m.saveLocked(); err != nil {
		return Config{}, err
	}
	_ = os.MkdirAll(m.workspacesDirLocked(), 0o755)
	return cloneConfig(m.cfg), nil
}

// GetAdapter returns a single adapter profile by ID.
func (m *Manager) GetAdapter(id string) (AdapterConfig, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ad, ok := m.cfg.Adapters[id]
	if !ok {
		return AdapterConfig{}, false
	}
	return cloneAdapter(ad), true
}

// UpsertAdapter creates or updates an adapter profile and persists config.json.
func (m *Manager) UpsertAdapter(ad AdapterConfig) (AdapterConfig, error) {
	id := strings.TrimSpace(ad.ID)
	if id == "" {
		return AdapterConfig{}, errors.New("adapter id is required")
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return AdapterConfig{}, fmt.Errorf("invalid adapter id %q: use letters, digits, '-' or '_'", id)
		}
	}
	if strings.TrimSpace(ad.Name) == "" {
		ad.Name = id
	}
	if strings.TrimSpace(ad.Command) == "" {
		return AdapterConfig{}, errors.New("adapter command is required")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if prev, ok := m.cfg.Adapters[id]; ok {
		ad.Builtin = prev.Builtin
	}
	ad.ID = id
	if ad.Kind == "" {
		ad.Kind = "custom"
	}
	if ad.DefaultArgs == nil {
		ad.DefaultArgs = []string{}
	}
	if ad.Models == nil {
		ad.Models = []string{}
	}
	if ad.Env == nil {
		ad.Env = map[string]string{}
	}

	m.cfg.Adapters[id] = cloneAdapter(ad)
	if err := m.saveLocked(); err != nil {
		return AdapterConfig{}, err
	}
	return cloneAdapter(m.cfg.Adapters[id]), nil
}

// ReplaceAdapters updates all provided adapters in bulk.
func (m *Manager) ReplaceAdapters(adapters map[string]AdapterConfig) (map[string]AdapterConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	next := cloneConfig(m.cfg)
	next.Adapters = make(map[string]AdapterConfig, len(adapters))
	for id, ad := range adapters {
		ad.ID = id
		next.Adapters[id] = cloneAdapter(ad)
	}
	m.cfg = normalizeConfig(next)
	if err := m.saveLocked(); err != nil {
		return nil, err
	}
	return cloneConfig(m.cfg).Adapters, nil
}

// DeleteAdapter deletes a non-builtin custom adapter profile.
func (m *Manager) DeleteAdapter(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	ad, ok := m.cfg.Adapters[id]
	if !ok {
		return os.ErrNotExist
	}
	if ad.Builtin {
		return errors.New("cannot delete built-in adapter profile")
	}
	delete(m.cfg.Adapters, id)
	return m.saveLocked()
}

func (m *Manager) workspacesDirLocked() string {
	ws := strings.TrimSpace(m.cfg.WorkspacesDir)
	if ws == "" || ws == "./data/workspaces" || ws == `.\data\workspaces` || ws == "data/workspaces" {
		return filepath.Join(m.dataDir, "workspaces")
	}
	if filepath.IsAbs(ws) {
		return filepath.Clean(ws)
	}
	return filepath.Clean(filepath.Join(filepath.Dir(m.dataDir), ws))
}

func (m *Manager) saveLocked() error {
	b, err := json.MarshalIndent(m.cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := m.cfgPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.cfgPath)
}
