package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillsMaterializeListCustomAndPromptIndex(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills")
	if err := EnsureMaterialized(dir); err != nil {
		t.Fatalf("EnsureMaterialized: %v", err)
	}

	items, err := List(dir, []string{"security-audit"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) < 8 {
		t.Fatalf("expected >=8 built-in skills, got %d", len(items))
	}

	var foundDebug, foundAudit bool
	for _, it := range items {
		if it.ID == "systematic-debugging" {
			foundDebug = true
			if !it.Builtin || !it.Enabled {
				t.Fatalf("expected systematic-debugging builtin & enabled: %+v", it)
			}
			if _, statErr := os.Stat(it.FilePath); statErr != nil {
				t.Fatalf("expected materialized SKILL.md at %s: %v", it.FilePath, statErr)
			}
		}
		if it.ID == "security-audit" {
			foundAudit = true
			if it.Enabled {
				t.Fatalf("expected security-audit disabled via disabledIDs")
			}
		}
	}
	if !foundDebug || !foundAudit {
		t.Fatalf("missing expected builtin skills (debug=%v audit=%v)", foundDebug, foundAudit)
	}

	// BuildIndexPrompt must filter disabled skills and match role.
	workerIdx := BuildIndexPrompt(dir, []string{"security-audit"}, "worker", "zh-CN")
	if !strings.Contains(workerIdx, "systematic-debugging") {
		t.Fatalf("expected systematic-debugging in worker skill index: %s", workerIdx)
	}
	if strings.Contains(workerIdx, "security-audit") {
		t.Fatalf("disabled skill security-audit must not appear in prompt index: %s", workerIdx)
	}

	// Create custom skill and delete it.
	customContent := "---\nid: my-custom-flow\nname: 自定义流程\ndescription: 项目专属检查清单\nroles: [worker, lead]\n---\n\n# 自定义流程\n1. 先跑测试\n"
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
	if err := os.WriteFile(filepath.Join(dir, "systematic-debugging", "SKILL.md"), []byte("modified"), 0o644); err != nil {
		t.Fatal(err)
	}
	if wasReset, err := DeleteOrReset(dir, "systematic-debugging"); err != nil || !wasReset {
		t.Fatalf("DeleteOrReset builtin: wasReset=%v err=%v", wasReset, err)
	}
	restored, _ := os.ReadFile(filepath.Join(dir, "systematic-debugging", "SKILL.md"))
	if !strings.Contains(string(restored), "systematic-debugging") {
		t.Fatalf("expected builtin skill restored, got %q", string(restored))
	}
}
