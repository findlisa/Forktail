package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManagerDefaultsAndPersistence(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		t.Fatalf("expected config.json to be created: %v", err)
	}
	if _, err := os.Stat(mgr.LogsDir()); err != nil {
		t.Fatalf("expected logs dir to be created: %v", err)
	}
	if _, err := os.Stat(mgr.WorkspacesDir()); err != nil {
		t.Fatalf("expected workspaces dir to be created: %v", err)
	}

	cfg := mgr.Get()
	if cfg.DefaultViewMode != "chat" {
		t.Fatalf("expected defaultViewMode=chat, got %q", cfg.DefaultViewMode)
	}
	if cfg.Theme != "light" {
		t.Fatalf("expected theme=light, got %q", cfg.Theme)
	}
	if !cfg.AutoOpenBrowser {
		t.Fatalf("expected autoOpenBrowser=true")
	}
	if cfg.DefaultPermissionMode != "bypassPermissions" {
		t.Fatalf("expected defaultPermissionMode=bypassPermissions, got %q", cfg.DefaultPermissionMode)
	}
	if !cfg.LeadStrictOrchestration {
		t.Fatalf("expected leadStrictOrchestration=true by default")
	}
	if !cfg.LeadAutoReport {
		t.Fatalf("expected leadAutoReport=true by default")
	}

	// Verify all built-in adapters exist and there is only 1 built-in Claude Code preset (no duplicate claude-deepseek).
	for _, id := range BuiltinOrder {
		ad, ok := cfg.Adapters[id]
		if !ok {
			t.Fatalf("missing built-in adapter %q", id)
		}
		if !ad.Builtin {
			t.Fatalf("adapter %q should be marked builtin", id)
		}
	}
	if _, dup := cfg.Adapters["claude-deepseek"]; dup {
		t.Fatalf("did not expect legacy duplicate built-in claude-deepseek in default adapters")
	}
	cl := cfg.Adapters["claude"]
	if cl.Command != "claude" || cl.Kind != "claude" {
		t.Fatalf("unexpected builtin claude adapter: %+v", cl)
	}
	if cfg.ResponseLanguage != "zh-CN" {
		t.Fatalf("expected default responseLanguage=zh-CN, got %q", cfg.ResponseLanguage)
	}
	if cfg.WorkerModelStrategy != "inherit" {
		t.Fatalf("expected default workerModelStrategy=inherit, got %q", cfg.WorkerModelStrategy)
	}

	// Custom adapter CRUD
	custom, err := mgr.UpsertAdapter(AdapterConfig{
		ID:      "corp-claude",
		Name:    "Corp Claude Gateway",
		Kind:    "claude-deepseek",
		Command: "claude",
		Models:  []string{"corp-model-1"},
		Env:     map[string]string{"ANTHROPIC_BASE_URL": "https://gateway.internal"},
	})
	if err != nil {
		t.Fatalf("UpsertAdapter failed: %v", err)
	}
	if custom.Builtin {
		t.Fatalf("custom adapter must not be marked builtin")
	}

	// Reload from disk to verify persistence.
	mgr2, err := NewManager(dir)
	if err != nil {
		t.Fatalf("reload NewManager failed: %v", err)
	}
	reloaded, ok := mgr2.GetAdapter("corp-claude")
	if !ok || reloaded.Env["ANTHROPIC_BASE_URL"] != "https://gateway.internal" {
		t.Fatalf("reloaded custom adapter mismatch: %+v", reloaded)
	}

	if err := mgr2.DeleteAdapter("trae"); err == nil {
		t.Fatalf("expected deleting built-in adapter to fail")
	}
	if err := mgr2.DeleteAdapter("corp-claude"); err != nil {
		t.Fatalf("expected deleting custom adapter to succeed: %v", err)
	}
}

func TestResolveDataDirEnvAndFlag(t *testing.T) {
	t.Setenv("COVE_DATA_DIR", filepath.Join(t.TempDir(), "from-env"))
	gotEnv, err := ResolveDataDir("")
	if err != nil {
		t.Fatalf("ResolveDataDir env failed: %v", err)
	}
	if filepath.Base(gotEnv) != "from-env" {
		t.Fatalf("expected from-env, got %s", gotEnv)
	}

	flagDir := filepath.Join(t.TempDir(), "from-flag")
	gotFlag, err := ResolveDataDir(flagDir)
	if err != nil {
		t.Fatalf("ResolveDataDir flag failed: %v", err)
	}
	if gotFlag != flagDir {
		t.Fatalf("expected %s, got %s", flagDir, gotFlag)
	}
}

func TestConfigLegacyUpgradeAndLeadStrictToggle(t *testing.T) {
	dir := t.TempDir()
	// Simulate an older v0.3 config.json lacking defaultPermissionMode and leadStrictOrchestration.
	legacyJSON := `{"port":0,"autoOpenBrowser":true,"gitPath":"","workspacesDir":"./data/workspaces","defaultViewMode":"chat","theme":"dark"}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := NewManager(dir)
	if err != nil {
		t.Fatalf("NewManager legacy: %v", err)
	}
	cfg := mgr.Get()
	if cfg.DefaultPermissionMode != "bypassPermissions" {
		t.Fatalf("expected legacy defaultPermissionMode=bypassPermissions, got %q", cfg.DefaultPermissionMode)
	}
	if !cfg.LeadStrictOrchestration {
		t.Fatalf("expected legacy leadStrictOrchestration=true")
	}
	if !cfg.LeadAutoReport {
		t.Fatalf("expected legacy leadAutoReport=true")
	}

	// Explicit toggle to false and plan must persist across reload.
	cfg.LeadStrictOrchestration = false
	cfg.LeadAutoReport = false
	cfg.DefaultPermissionMode = "plan"
	if _, err := mgr.Update(cfg); err != nil {
		t.Fatalf("Update: %v", err)
	}
	mgr2, err := NewManager(dir)
	if err != nil {
		t.Fatalf("reload NewManager: %v", err)
	}
	reloaded := mgr2.Get()
	if reloaded.LeadStrictOrchestration {
		t.Fatalf("expected persisted leadStrictOrchestration=false")
	}
	if reloaded.LeadAutoReport {
		t.Fatalf("expected persisted leadAutoReport=false")
	}
	if reloaded.DefaultPermissionMode != "plan" {
		t.Fatalf("expected persisted defaultPermissionMode=plan, got %q", reloaded.DefaultPermissionMode)
	}
}

func TestLegacyPresetModelsStrippedAndCodeBuddyBuiltin(t *testing.T) {
	dir := t.TempDir()
	// Simulate an older config.json containing old hardcoded preset models alongside a user-added custom model.
	oldCfg := `{
		"adapters": {
			"claude-deepseek": {
				"id": "claude-deepseek",
				"name": "Claude Code (DeepSeek)",
				"kind": "claude-deepseek",
				"command": "claude",
				"models": ["deepseek-chat", "deepseek-reasoner"],
				"defaultModel": "deepseek-chat",
				"env": {
					"ANTHROPIC_BASE_URL": "https://api.deepseek.com/anthropic",
					"ANTHROPIC_MODEL": "deepseek-chat",
					"ANTHROPIC_SMALL_FAST_MODEL": "deepseek-chat"
				}
			},
			"claude": {
				"id": "claude",
				"name": "Claude Code",
				"kind": "claude",
				"command": "claude",
				"models": ["my-custom-model"],
				"defaultModel": "my-custom-model"
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(oldCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := NewManager(dir)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	cfg := mgr.Get()

	// Unconfigured legacy claude-deepseek stub (no auth token / no custom model) must be auto-cleaned.
	if _, exists := cfg.Adapters["claude-deepseek"]; exists {
		t.Fatalf("expected unconfigured legacy claude-deepseek stub to be auto-removed, got %+v", cfg.Adapters["claude-deepseek"])
	}

	// Custom user-configured models on claude must be preserved intact.
	cl := cfg.Adapters["claude"]
	if len(cl.Models) != 1 || cl.Models[0] != "my-custom-model" || cl.DefaultModel != "my-custom-model" {
		t.Fatalf("expected custom user model preserved on claude, got models=%v default=%q", cl.Models, cl.DefaultModel)
	}

	// CodeBuddy built-in adapter must be auto-added on upgrade.
	cb, ok := cfg.Adapters["codebuddy"]
	if !ok || cb.Kind != "codebuddy" || cb.Command != "codebuddy" || !cb.Builtin {
		t.Fatalf("expected builtin codebuddy adapter, got ok=%v ad=%+v", ok, cb)
	}

	// Configured legacy claude-deepseek (with auth token) must be preserved as deletable (Builtin=false).
	dir2 := t.TempDir()
	configuredLegacy := `{
		"adapters": {
			"claude-deepseek": {
				"id": "claude-deepseek",
				"name": "Claude Code (DeepSeek)",
				"kind": "claude-deepseek",
				"command": "claude",
				"env": {
					"ANTHROPIC_BASE_URL": "https://api.deepseek.com/anthropic",
					"ANTHROPIC_AUTH_TOKEN": "sk-user-secret"
				}
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(dir2, "config.json"), []byte(configuredLegacy), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr2, err := NewManager(dir2)
	if err != nil {
		t.Fatalf("NewManager dir2: %v", err)
	}
	ds2, ok := mgr2.GetAdapter("claude-deepseek")
	if !ok || ds2.Builtin || ds2.Env["ANTHROPIC_AUTH_TOKEN"] != "sk-user-secret" {
		t.Fatalf("expected configured legacy claude-deepseek preserved as custom (Builtin=false), got ok=%v ad=%+v", ok, ds2)
	}
	if err := mgr2.DeleteAdapter("claude-deepseek"); err != nil {
		t.Fatalf("expected configured legacy claude-deepseek to be deletable: %v", err)
	}
}
