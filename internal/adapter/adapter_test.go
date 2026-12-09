package adapter

import (
	"os"
	"slices"
	"strings"
	"testing"

	"cove/internal/config"
)

func TestDetectAllAndEnvIsolation(t *testing.T) {
	defaults := config.DefaultAdapters()
	statuses := DetectAll(defaults)
	if len(statuses) != len(config.BuiltinOrder) {
		t.Fatalf("expected %d adapters, got %d", len(config.BuiltinOrder), len(statuses))
	}

	// On Windows, shell (pwsh.exe fallback powershell.exe) must be detected.
	var foundShell bool
	for _, s := range statuses {
		if s.ID == "shell" {
			foundShell = true
			if !s.Available || s.ResolvedPath == "" {
				t.Fatalf("expected PowerShell to be available on Windows, got %+v", s)
			}
		}
	}
	if !foundShell {
		t.Fatalf("shell adapter missing")
	}

	// Ensure BuildEnv does not mutate global OS env and deduplicates Windows keys case-insensitively.
	const sentinel = "COVE_TEST_ISOLATED_VAR"
	env := BuildEnv(
		[]string{"Path=C:\\Windows", "ANTHROPIC_MODEL=old"},
		map[string]string{sentinel: "secret123", "anthropic_model": "deepseek-chat", "EMPTY_SKIP": ""},
		map[string]string{"ANTHROPIC_MODEL": "deepseek-reasoner"},
	)
	if os.Getenv(sentinel) != "" {
		t.Fatalf("global process env was mutated")
	}
	if !slices.Contains(env, sentinel+"=secret123") {
		t.Fatalf("expected %s in merged env", sentinel)
	}
	modelCount := 0
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "ANTHROPIC_MODEL=") {
			modelCount++
			if kv != "ANTHROPIC_MODEL=deepseek-reasoner" {
				t.Fatalf("expected extra override deepseek-reasoner, got %s", kv)
			}
		}
		if strings.HasPrefix(kv, "EMPTY_SKIP=") {
			t.Fatalf("empty override should not be injected")
		}
	}
	if modelCount != 1 {
		t.Fatalf("expected single case-folded ANTHROPIC_MODEL entry, got %d", modelCount)
	}
}

func TestBuildChatSpecs(t *testing.T) {
	// Use existing PowerShell executable as dummy binary path so ResolveCommand succeeds in tests.
	shellExe, ok := ResolveCommand(config.DefaultAdapters()["shell"])
	if !ok {
		t.Fatal("powershell not found")
	}

	claudeDS := config.DefaultAdapters()["claude-deepseek"]
	claudeDS.Command = shellExe
	spec, err := BuildChatSpec(claudeDS, `C:\work`, "explain code", "deepseek-reasoner", "sess-prev-1")
	if err != nil {
		t.Fatalf("BuildChatSpec(claude-deepseek) failed: %v", err)
	}
	if !slices.Contains(spec.Args, "--output-format") || !slices.Contains(spec.Args, "stream-json") || !slices.Contains(spec.Args, "--resume") {
		t.Fatalf("unexpected claude-deepseek args: %v", spec.Args)
	}
	if !slices.Contains(spec.Env, "ANTHROPIC_MODEL=deepseek-reasoner") {
		t.Fatalf("expected ANTHROPIC_MODEL=deepseek-reasoner in env")
	}

	trae := config.DefaultAdapters()["trae"]
	trae.Command = shellExe
	traeSpec, err := BuildChatSpec(trae, `C:\work`, "fix bug", "doubao-seed-code", "")
	if err != nil {
		t.Fatalf("BuildChatSpec(trae) failed: %v", err)
	}
	if traeSpec.Args[0] != "run" || !slices.Contains(traeSpec.Args, "--working-dir") || !slices.Contains(traeSpec.Args, "--model") {
		t.Fatalf("unexpected trae args: %v", traeSpec.Args)
	}
	if slices.Contains(traeSpec.Args, "interactive") {
		t.Fatalf("interactive arg should be excluded in trae run mode: %v", traeSpec.Args)
	}
}
