package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// AdapterConfig defines a CLI agent or shell profile.
type AdapterConfig struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Kind         string            `json:"kind"` // trae | claude | claude-deepseek | codex | gemini | codebuddy | shell | custom
	Command      string            `json:"command"`
	DefaultArgs  []string          `json:"defaultArgs"`
	Models       []string          `json:"models"`                 // optional user-added extra models; real list is discovered at runtime
	DefaultModel string            `json:"defaultModel,omitempty"` // empty = let the CLI use its own configured default
	Env          map[string]string `json:"env"`
	Builtin      bool              `json:"builtin,omitempty"`
}

// Config is persisted in <dataDir>/config.json.
type Config struct {
	Port                        int                      `json:"port"`
	AutoOpenBrowser             bool                     `json:"autoOpenBrowser"`
	GitPath                     string                   `json:"gitPath"`
	WorkspacesDir               string                   `json:"workspacesDir"`
	DefaultViewMode             string                   `json:"defaultViewMode"`       // chat | terminal
	DefaultPermissionMode       string                   `json:"defaultPermissionMode"` // plan | default | acceptEdits | bypassPermissions
	LeadStrictOrchestration     bool                     `json:"leadStrictOrchestration"`
	LeadAutoReport              bool                     `json:"leadAutoReport"`
	ResponseLanguage            string                   `json:"responseLanguage"`            // zh-CN | auto | en
	WorkerModelStrategy         string                   `json:"workerModelStrategy"`         // inherit | fixed
	WorkerDefaultAdapterID      string                   `json:"workerDefaultAdapterId"`      // used when workerModelStrategy == "fixed" (empty = inherit Lead)
	WorkerDefaultModel          string                   `json:"workerDefaultModel"`          // used when workerModelStrategy == "fixed" (empty = CLI/Lead default)
	WorkerDefaultEffort         string                   `json:"workerDefaultEffort"`         // "" (inherit Lead) | low | medium | high
	WorkerDefaultContextWindow  int                      `json:"workerDefaultContextWindow"`  // 0 = inherit Lead, -1 = CLI auto, >0 = explicit window tokens
	WorkerDefaultPermissionMode string                   `json:"workerDefaultPermissionMode"` // "" (inherit Lead) | plan | default | acceptEdits | bypassPermissions
	DisabledSkills              []string                 `json:"disabledSkills"`              // skill IDs explicitly disabled by user
	OnboardingCompleted         bool                     `json:"onboardingCompleted"`         // whether first-run storage directory setup completed
	LeadDisplayName             string                   `json:"leadDisplayName"`
	LeadAvatar                  string                   `json:"leadAvatar"`
	UserAvatar                  string                   `json:"userAvatar"`
	WorkerAvatar                string                   `json:"workerAvatar"`
	FontPreset                  string                   `json:"fontPreset"`    // modern | clean | serif | system
	TimelineStyle               string                   `json:"timelineStyle"` // verbs | compact | counts
	AccentPreset                string                   `json:"accentPreset"`  // indigo | teal | clay
	NotifyDesktop               bool                     `json:"notifyDesktop"`
	NotifySound                 bool                     `json:"notifySound"`
	NotifyWorkerDone            bool                     `json:"notifyWorkerDone"`
	Theme                       string                   `json:"theme"`         // light | dark
	DefaultEditor               string                   `json:"defaultEditor"` // idea | vscode | explorer
	Adapters                    map[string]AdapterConfig `json:"adapters"`
}

// BuiltinOrder defines the preferred display order of built-in adapters.
var BuiltinOrder = []string{
	"claude",
	"codebuddy",
	"codex",
	"gemini",
	"trae",
	"opencode",
	"shell",
}

// legacyPresetModels lists model presets shipped by older Cove builds. They are stripped on load
// because model lists are now discovered from each CLI's real configuration/API at runtime.
var legacyPresetModels = map[string]struct {
	Models       []string
	DefaultModel string
}{
	"trae":            {[]string{"doubao-seed-code", "deepseek-v3", "claude-sonnet-4"}, "doubao-seed-code"},
	"claude":          {[]string{"claude-sonnet-4-6", "claude-opus-4-6", "claude-haiku-4-5"}, "claude-sonnet-4-6"},
	"claude-deepseek": {[]string{"deepseek-chat", "deepseek-reasoner"}, "deepseek-chat"},
	"codex":           {[]string{"gpt-5.3-codex", "o4-mini"}, "gpt-5.3-codex"},
	"gemini":          {[]string{"gemini-2.5-pro", "gemini-2.5-flash"}, "gemini-2.5-pro"},
}

// IsLegacyPresetModel reports whether model was an old hard-coded default for adapterID.
func IsLegacyPresetModel(adapterID, model string) bool {
	p, ok := legacyPresetModels[adapterID]
	if !ok || strings.TrimSpace(model) == "" {
		return false
	}
	return slices.Contains(p.Models, strings.TrimSpace(model))
}

func stripLegacyPresets(id string, ad AdapterConfig) AdapterConfig {
	p, ok := legacyPresetModels[id]
	if !ok {
		return ad
	}
	if slices.Equal(ad.Models, p.Models) {
		ad.Models = []string{}
	}
	if ad.DefaultModel == p.DefaultModel {
		ad.DefaultModel = ""
	}
	if id == "trae" {
		if slices.Equal(ad.DefaultArgs, []string{"interactive"}) {
			ad.DefaultArgs = []string{}
		}
		if ad.Env != nil && ad.Env["NO_PROXY"] == "localhost,127.0.0.1" && strings.TrimSpace(ad.Env["HTTP_PROXY"]) == "" {
			delete(ad.Env, "NO_PROXY")
			delete(ad.Env, "HTTP_PROXY")
		}
	}
	if id == "claude-deepseek" && ad.Env != nil {
		for _, k := range []string{"ANTHROPIC_MODEL", "ANTHROPIC_SMALL_FAST_MODEL"} {
			if v, ok := ad.Env[k]; ok && slices.Contains(p.Models, v) {
				delete(ad.Env, k)
			}
		}
	}
	return ad
}

// DefaultAdapters returns a fresh copy of the built-in adapter profiles.
// Model lists are intentionally empty: they are discovered from each CLI at runtime.
func DefaultAdapters() map[string]AdapterConfig {
	return map[string]AdapterConfig{
		"trae": {
			ID:          "trae",
			Name:        "Trae 2.0 CLI",
			Kind:        "trae",
			Command:     "trae-cli",
			DefaultArgs: []string{},
			Models:      []string{},
			Env:         map[string]string{},
			Builtin:     true,
		},
		"claude": {
			ID:          "claude",
			Name:        "Claude Code",
			Kind:        "claude",
			Command:     "claude",
			DefaultArgs: []string{},
			Models:      []string{},
			Env:         map[string]string{},
			Builtin:     true,
		},
		"codex": {
			ID:          "codex",
			Name:        "Codex CLI",
			Kind:        "codex",
			Command:     "codex",
			DefaultArgs: []string{},
			Models:      []string{},
			Env:         map[string]string{},
			Builtin:     true,
		},
		"gemini": {
			ID:          "gemini",
			Name:        "Gemini CLI",
			Kind:        "gemini",
			Command:     "gemini",
			DefaultArgs: []string{},
			Models:      []string{},
			Env:         map[string]string{},
			Builtin:     true,
		},
		"codebuddy": {
			ID:          "codebuddy",
			Name:        "CodeBuddy Code",
			Kind:        "codebuddy",
			Command:     "codebuddy",
			DefaultArgs: []string{},
			Models:      []string{},
			Env:         map[string]string{},
			Builtin:     true,
		},
		"opencode": {
			ID:          "opencode",
			Name:        "OpenCode 2",
			Kind:        "opencode",
			Command:     "opencode",
			DefaultArgs: []string{},
			Models:      []string{},
			Env:         map[string]string{},
			Builtin:     true,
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
		WorkspacesDir:           "./workspaces",
		DefaultViewMode:         "chat",
		DefaultPermissionMode:   "default",
		LeadStrictOrchestration: true,
		LeadAutoReport:          true,
		ResponseLanguage:        "zh-CN",
		WorkerModelStrategy:     "inherit",
		WorkerDefaultAdapterID:  "",
		WorkerDefaultModel:      "",
		DisabledSkills:          []string{},
		OnboardingCompleted:     false,
		LeadDisplayName:         "Lead",
		LeadAvatar:              "preset:commander",
		UserAvatar:              "preset:developer",
		WorkerAvatar:            "preset:bot",
		FontPreset:              "modern",
		TimelineStyle:           "verbs",
		AccentPreset:            "indigo",
		NotifyDesktop:           true,
		NotifySound:             false,
		NotifyWorkerDone:        false,
		Theme:                   "light",
		DefaultEditor:           "idea",
		Adapters:                DefaultAdapters(),
	}
}

// HomePointerPath returns the portable pointer file next to the executable (marc-home.json).
// It allows remembering a custom data directory without touching Windows Registry or AppData.
func HomePointerPath() string {
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "marc-home.json")
}

func legacyHomePointerPath() string {
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "cove-home.json")
}

// ReadHomePointer reads the new pointer first and falls back to the old filename for upgrades.
func ReadHomePointer() string {
	for _, p := range []string{HomePointerPath(), legacyHomePointerPath()} {
		if p == "" {
			continue
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var doc struct {
			DataDir string `json:"dataDir"`
		}
		if err := json.Unmarshal(raw, &doc); err == nil && strings.TrimSpace(doc.DataDir) != "" {
			return strings.TrimSpace(doc.DataDir)
		}
	}
	return ""
}

// WriteHomePointer persists the user's chosen portable data directory into marc-home.json.
func WriteHomePointer(targetDir string) error {
	p := HomePointerPath()
	if p == "" {
		return errors.New("cannot resolve executable directory for marc-home.json")
	}
	abs, err := filepath.Abs(strings.TrimSpace(targetDir))
	if err != nil {
		return err
	}
	payload, err := json.MarshalIndent(map[string]string{"dataDir": abs}, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// DefaultPortableDataDir returns the default storage directory for MArc (D:\MArc on Windows when D:\ exists).
func DefaultPortableDataDir() string {
	if runtime.GOOS == "windows" {
		if info, err := os.Stat(`D:\`); err == nil && info.IsDir() {
			return `D:\MArc`
		}
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		return filepath.Join(filepath.Dir(exe), "data")
	}
	abs, err := filepath.Abs("./data")
	if err == nil {
		return abs
	}
	return "./data"
}

// ResolveDataDir determines the portable data directory without touching Registry or AppData.
// Priority: --data-dir flag > MARC_DATA_DIR > legacy COVE_DATA_DIR > home pointer > D:\MArc (or ./data fallback).
func ResolveDataDir(flagDataDir string) (string, error) {
	if d := strings.TrimSpace(flagDataDir); d != "" {
		return filepath.Abs(d)
	}
	if d := strings.TrimSpace(os.Getenv("MARC_DATA_DIR")); d != "" {
		return filepath.Abs(d)
	}
	if d := strings.TrimSpace(os.Getenv("COVE_DATA_DIR")); d != "" {
		return filepath.Abs(d)
	}
	if d := ReadHomePointer(); d != "" {
		return filepath.Abs(d)
	}
	return filepath.Abs(DefaultPortableDataDir())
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
	switch strings.ToLower(strings.TrimSpace(in.FontPreset)) {
	case "modern", "clean", "serif", "system":
		in.FontPreset = strings.ToLower(strings.TrimSpace(in.FontPreset))
	default:
		in.FontPreset = def.FontPreset
	}
	switch in.TimelineStyle {
	case "verbs", "compact", "counts":
	default:
		in.TimelineStyle = def.TimelineStyle
	}
	switch strings.ToLower(strings.TrimSpace(in.AccentPreset)) {
	case "indigo", "teal", "clay":
		in.AccentPreset = strings.ToLower(strings.TrimSpace(in.AccentPreset))
	default:
		in.AccentPreset = def.AccentPreset
	}
	switch strings.TrimSpace(in.ResponseLanguage) {
	case "zh-CN", "auto", "en":
		in.ResponseLanguage = strings.TrimSpace(in.ResponseLanguage)
	default:
		in.ResponseLanguage = def.ResponseLanguage
	}
	switch strings.ToLower(strings.TrimSpace(in.DefaultEditor)) {
	case "idea", "vscode", "explorer":
		in.DefaultEditor = strings.ToLower(strings.TrimSpace(in.DefaultEditor))
	default:
		in.DefaultEditor = def.DefaultEditor
	}
	switch strings.ToLower(strings.TrimSpace(in.WorkerModelStrategy)) {
	case "inherit", "fixed":
		in.WorkerModelStrategy = strings.ToLower(strings.TrimSpace(in.WorkerModelStrategy))
	default:
		in.WorkerModelStrategy = def.WorkerModelStrategy
	}
	in.WorkerDefaultAdapterID = strings.TrimSpace(in.WorkerDefaultAdapterID)
	in.WorkerDefaultModel = strings.TrimSpace(in.WorkerDefaultModel)
	switch strings.ToLower(strings.TrimSpace(in.WorkerDefaultEffort)) {
	case "low", "medium", "high":
		in.WorkerDefaultEffort = strings.ToLower(strings.TrimSpace(in.WorkerDefaultEffort))
	default:
		in.WorkerDefaultEffort = ""
	}
	if in.WorkerDefaultContextWindow < -1 {
		in.WorkerDefaultContextWindow = 0
	}
	switch strings.TrimSpace(in.WorkerDefaultPermissionMode) {
	case "plan", "default", "acceptEdits", "bypassPermissions":
		in.WorkerDefaultPermissionMode = strings.TrimSpace(in.WorkerDefaultPermissionMode)
	default:
		in.WorkerDefaultPermissionMode = ""
	}
	if in.DisabledSkills == nil {
		in.DisabledSkills = []string{}
	}
	in.LeadDisplayName = strings.TrimSpace(in.LeadDisplayName)
	if in.LeadDisplayName == "" {
		in.LeadDisplayName = def.LeadDisplayName
	}
	if len([]rune(in.LeadDisplayName)) > 24 {
		in.LeadDisplayName = string([]rune(in.LeadDisplayName)[:24])
	}
	if strings.TrimSpace(in.LeadAvatar) == "" {
		in.LeadAvatar = def.LeadAvatar
	}
	if strings.TrimSpace(in.UserAvatar) == "" {
		in.UserAvatar = def.UserAvatar
	}
	if strings.TrimSpace(in.WorkerAvatar) == "" {
		in.WorkerAvatar = def.WorkerAvatar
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
			in.Adapters[id] = stripLegacyPresets(id, existing)
		}
	}
	// Migrate legacy claude-deepseek adapter: no longer locked as builtin.
	// If it was never configured with a token or custom model, drop it automatically to avoid
	// duplicate "Claude Code" entries; otherwise keep it as a user-deletable custom profile.
	if ds, hasDS := in.Adapters["claude-deepseek"]; hasDS {
		ds = stripLegacyPresets("claude-deepseek", ds)
		ds.Builtin = false
		token := strings.TrimSpace(ds.Env["ANTHROPIC_AUTH_TOKEN"])
		apiKey := strings.TrimSpace(ds.Env["ANTHROPIC_API_KEY"])
		if token == "" && apiKey == "" && strings.TrimSpace(ds.DefaultModel) == "" && len(ds.Models) == 0 {
			delete(in.Adapters, "claude-deepseek")
		} else {
			in.Adapters["claude-deepseek"] = ds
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
		if _, isBuiltin := def.Adapters[id]; !isBuiltin {
			ad.Builtin = false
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
	out.DisabledSkills = slices.Clone(c.DisabledSkills)
	if out.DisabledSkills == nil {
		out.DisabledSkills = []string{}
	}
	out.Adapters = make(map[string]AdapterConfig, len(c.Adapters))
	for k, v := range c.Adapters {
		out.Adapters[k] = cloneAdapter(v)
	}
	return out
}

// DataDir returns the absolute path to the portable data directory.
func (m *Manager) DataDir() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.dataDir
}

// LogsDir returns the absolute path to the logs directory.
func (m *Manager) LogsDir() string {
	return filepath.Join(m.DataDir(), "logs")
}

// LeadsDir returns the absolute path to the isolated Lead coordinator homes directory.
func (m *Manager) LeadsDir() string {
	return filepath.Join(m.DataDir(), "leads")
}

// SkillsDir returns the absolute path to the portable skills directory.
func (m *Manager) SkillsDir() string {
	return filepath.Join(m.DataDir(), "skills")
}

// AppProfileDir returns the portable browser app profile directory (used by cove-app.exe).
func (m *Manager) AppProfileDir() string {
	return filepath.Join(m.DataDir(), "app-profile")
}

// AttachmentsDir returns the absolute path to the portable attachments directory.
func (m *Manager) AttachmentsDir() string {
	return filepath.Join(m.DataDir(), "attachments")
}

// AvatarsDir returns the absolute path to the portable custom avatars directory.
func (m *Manager) AvatarsDir() string {
	return filepath.Join(m.DataDir(), "avatars")
}

// DBPath returns the absolute path to cove.db.
func (m *Manager) DBPath() string {
	return filepath.Join(m.DataDir(), "cove.db")
}

// ConfigPath returns the absolute path to config.json.
func (m *Manager) ConfigPath() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfgPath
}

// WorkspacesDir resolves the effective workspaces root directory.
func (m *Manager) WorkspacesDir() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.workspacesDirLocked()
}

// Relocate switches the active portable data directory to newDataDir, creates its subdirectories,
// and saves the current config.json inside newDataDir.
func (m *Manager) Relocate(newDataDir string, markOnboarded bool) (string, error) {
	absNew, err := filepath.Abs(strings.TrimSpace(newDataDir))
	if err != nil {
		return "", fmt.Errorf("resolve new data dir: %w", err)
	}
	for _, sub := range []string{"", "logs", "leads", "skills", "attachments", "avatars"} {
		dir := absNew
		if sub != "" {
			dir = filepath.Join(absNew, sub)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("create %s: %w", dir, err)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.dataDir = absNew
	m.cfgPath = filepath.Join(absNew, "config.json")
	if markOnboarded {
		m.cfg.OnboardingCompleted = true
	}
	if err := os.MkdirAll(m.workspacesDirLocked(), 0o755); err != nil {
		return "", fmt.Errorf("create workspaces dir: %w", err)
	}
	if err := m.saveLocked(); err != nil {
		return "", fmt.Errorf("save relocated config: %w", err)
	}
	return absNew, nil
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
	if ws == "" ||
		ws == "./workspaces" || ws == `.\workspaces` || ws == "workspaces" ||
		ws == "./data/workspaces" || ws == `.\data\workspaces` || ws == "data/workspaces" {
		return filepath.Join(m.dataDir, "workspaces")
	}
	if filepath.IsAbs(ws) {
		return filepath.Clean(ws)
	}
	return filepath.Clean(filepath.Join(m.dataDir, ws))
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
