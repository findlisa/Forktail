package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillsMaterializeListCustomAndPromptIndex(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills")

	// Seed a legacy pre-v0.5 built-in skill to ensure EnsureMaterialized cleans it up cleanly.
	legacyDir := filepath.Join(dir, "doc-synthesis")
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "SKILL.md"), []byte("---\nid: doc-synthesis\nname: Old\nsource: antigravity\n---\nold\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := EnsureMaterialized(dir); err != nil {
		t.Fatalf("EnsureMaterialized: %v", err)
	}
	if _, statErr := os.Stat(legacyDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected legacy built-in dir removed, got err=%v", statErr)
	}

	items, err := List(dir, []string{"security-audit"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 8 {
		t.Fatalf("expected exact 8 curated built-in skills, got %d", len(items))
	}

	var foundDebug, foundAudit bool
	for _, it := range items {
		if it.ID == "systematic-debug" {
			foundDebug = true
			if !it.Builtin || !it.Enabled || it.Category != "engineering" {
				t.Fatalf("expected systematic-debug builtin & enabled: %+v", it)
			}
			if _, statErr := os.Stat(it.FilePath); statErr != nil {
				t.Fatalf("expected materialized SKILL.md at %s: %v", it.FilePath, statErr)
			}
		}
		if it.ID == "security-audit" {
			foundAudit = true
			if it.Enabled || it.Category != "review" {
				t.Fatalf("expected security-audit disabled via disabledIDs: %+v", it)
			}
		}
	}
	if !foundDebug || !foundAudit {
		t.Fatalf("missing expected builtin skills (debug=%v audit=%v)", foundDebug, foundAudit)
	}

	// BuildIndexPrompt must filter disabled skills and match role.
	workerIdx := BuildIndexPrompt(dir, []string{"security-audit"}, "worker", "zh-CN")
	if !strings.Contains(workerIdx, "systematic-debug") {
		t.Fatalf("expected systematic-debug in worker skill index: %s", workerIdx)
	}
	if strings.Contains(workerIdx, "security-audit") {
		t.Fatalf("disabled skill security-audit must not appear in prompt index: %s", workerIdx)
	}

	// Create custom skill and delete it.
	customContent := "---\nid: my-custom-flow\nname: 自定义流程\ndescription: 项目专属检查清单\ncategory: engineering\nroles: [worker, lead]\n---\n\n# 自定义流程\n1. 先跑测试\n"
	created, err := Save(dir, "my-custom-flow", customContent)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if created.Builtin || created.Name != "自定义流程" {
		t.Fatalf("unexpected custom skill: %+v", created)
	}
	if wasReset, err := DeleteOrReset(dir, "my-custom-flow"); err != nil || wasReset {
		t.Fatalf("DeleteOrReset custom: wasReset=%v err=%v", wasReset, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "my-custom-flow", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("expected custom skill removed, stat err=%v", err)
	}

	// Resetting built-in skill restores default content.
	if err := os.WriteFile(filepath.Join(dir, "systematic-debug", "SKILL.md"), []byte("modified"), 0o644); err != nil {
		t.Fatal(err)
	}
	if wasReset, err := DeleteOrReset(dir, "systematic-debug"); err != nil || !wasReset {
		t.Fatalf("DeleteOrReset builtin: wasReset=%v err=%v", wasReset, err)
	}
	restored, _ := os.ReadFile(filepath.Join(dir, "systematic-debug", "SKILL.md"))
	if !strings.Contains(string(restored), "systematic-debug") {
		t.Fatalf("expected builtin skill restored, got %q", string(restored))
	}
}
