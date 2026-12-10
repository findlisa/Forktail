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

	// Verify all 6 built-in adapters exist with expected settings.
	for _, id := range BuiltinOrder {
		ad, ok := cfg.Adapters[id]
		if !ok {
			t.Fatalf("missing built-in adapter %q", id)
		}
		if !ad.Builtin {
			t.Fatalf("adapter %q should be marked builtin", id)
		}
	}

	ds := cfg.Adapters["claude-deepseek"]
	if ds.Env["ANTHROPIC_BASE_URL"] != "https://api.deepseek.com/anthropic" {
		t.Fatalf("unexpected deepseek base url: %q", ds.Env["ANTHROPIC_BASE_URL"])
	}
	if ds.Env["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] != "1" {
		t.Fatalf("expected CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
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
