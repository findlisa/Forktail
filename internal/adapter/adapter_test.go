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

func TestPermissionModeAndEffortPropagation(t *testing.T) {
	shellExe, ok := ResolveCommand(config.DefaultAdapters()["shell"])
	if !ok {
		t.Fatal("powershell not found")
	}

	// 1. Claude: propagates both --permission-mode and --effort
	claude := config.DefaultAdapters()["claude"]
	claude.Command = shellExe
	spec, err := BuildChatSpecWithOptions(claude, `C:\work`, ChatOptions{
		Prompt:         "audit code",
		Model:          "claude-sonnet-4-6",
		PermissionMode: "bypassPermissions",
		Effort:         "high",
	})
	if err != nil {
		t.Fatalf("BuildChatSpecWithOptions(claude): %v", err)
	}
	assertFlagPair(t, spec.Args, "--permission-mode", "bypassPermissions")
	if !slices.Contains(spec.Args, "--dangerously-skip-permissions") {
		t.Fatalf("expected --dangerously-skip-permissions for claude bypassPermissions, got %v", spec.Args)
	}
	assertFlagPair(t, spec.Args, "--effort", "high")

	// 2. Claude DeepSeek: propagates --permission-mode, omits --effort for deepseek models
	claudeDS := config.DefaultAdapters()["claude-deepseek"]
	claudeDS.Command = shellExe
	dsSpec, err := BuildChatSpecWithOptions(claudeDS, `C:\work`, ChatOptions{
		Prompt:         "explain",
		Model:          "deepseek-chat",
		PermissionMode: "plan",
		Effort:         "high",
	})
	if err != nil {
		t.Fatalf("BuildChatSpecWithOptions(claude-deepseek): %v", err)
	}
	assertFlagPair(t, dsSpec.Args, "--permission-mode", "plan")
	if slices.Contains(dsSpec.Args, "--effort") {
		t.Fatalf("expected --effort to be omitted for deepseek-chat, got %v", dsSpec.Args)
	}

	// 3. Codex: plan -> --sandbox read-only, acceptEdits -> --sandbox workspace-write, bypassPermissions -> --full-auto
	codex := config.DefaultAdapters()["codex"]
	codex.Command = shellExe
	codexPlan, err := BuildChatSpecWithOptions(codex, `C:\work`, ChatOptions{Prompt: "review", PermissionMode: "plan"})
	if err != nil {
		t.Fatalf("codex plan: %v", err)
	}
	assertFlagPair(t, codexPlan.Args, "--sandbox", "read-only")

	codexEdit, err := BuildChatSpecWithOptions(codex, `C:\work`, ChatOptions{Prompt: "edit", PermissionMode: "acceptEdits"})
	if err != nil {
		t.Fatalf("codex acceptEdits: %v", err)
	}
	assertFlagPair(t, codexEdit.Args, "--sandbox", "workspace-write")

	codexBypass, err := BuildChatSpecWithOptions(codex, `C:\work`, ChatOptions{Prompt: "run", PermissionMode: "bypassPermissions"})
	if err != nil {
		t.Fatalf("codex bypass: %v", err)
	}
	if !slices.Contains(codexBypass.Args, "--full-auto") {
		t.Fatalf("expected --full-auto for codex bypassPermissions, got %v", codexBypass.Args)
	}

	// 4. Gemini: bypassPermissions -> --yolo
	gemini := config.DefaultAdapters()["gemini"]
	gemini.Command = shellExe
	gemBypass, err := BuildChatSpecWithOptions(gemini, `C:\work`, ChatOptions{Prompt: "fix", PermissionMode: "bypassPermissions"})
	if err != nil {
		t.Fatalf("gemini bypass: %v", err)
	}
	if !slices.Contains(gemBypass.Args, "--yolo") {
		t.Fatalf("expected --yolo for gemini bypassPermissions, got %v", gemBypass.Args)
	}
	gemPlan, err := BuildChatSpecWithOptions(gemini, `C:\work`, ChatOptions{Prompt: "plan", PermissionMode: "plan"})
	if err != nil {
		t.Fatalf("gemini plan: %v", err)
	}
	if slices.Contains(gemPlan.Args, "--yolo") {
		t.Fatalf("did not expect --yolo for gemini plan, got %v", gemPlan.Args)
	}
}

func TestLeadSystemPromptAndDisallowedToolsPropagation(t *testing.T) {
	shellExe, ok := ResolveCommand(config.DefaultAdapters()["shell"])
	if !ok {
		t.Fatal("powershell not found")
	}

	// Claude-DeepSeek with --resume must still pass --append-system-prompt, --disallowedTools, and bypass flags.
	claudeDS := config.DefaultAdapters()["claude-deepseek"]
	claudeDS.Command = shellExe
	spec, err := BuildChatSpecWithOptions(claudeDS, `C:\work`, ChatOptions{
		Prompt:             "fix bug",
		Model:              "deepseek-chat",
		CLISession:         "sess-resume-1",
		PermissionMode:     "bypassPermissions",
		AppendSystemPrompt: "STRICT LEAD RULES",
		DisallowedTools:    []string{"Edit", "Write", "NotebookEdit"},
	})
	if err != nil {
		t.Fatalf("BuildChatSpecWithOptions(claude-deepseek): %v", err)
	}
	assertFlagPair(t, spec.Args, "--resume", "sess-resume-1")
	assertFlagPair(t, spec.Args, "--append-system-prompt", "STRICT LEAD RULES")
	assertFlagPair(t, spec.Args, "--disallowedTools", "Edit,Write,NotebookEdit")
	assertFlagPair(t, spec.Args, "--permission-mode", "bypassPermissions")
	if !slices.Contains(spec.Args, "--dangerously-skip-permissions") {
		t.Fatalf("expected --dangerously-skip-permissions, got %v", spec.Args)
	}

	// Non-Claude CLI (codex) prepends AppendSystemPrompt cleanly into the prompt argument.
	codex := config.DefaultAdapters()["codex"]
	codex.Command = shellExe
	codexSpec, err := BuildChatSpecWithOptions(codex, `C:\work`, ChatOptions{
		Prompt:             "implement feature",
		PermissionMode:     "bypassPermissions",
		AppendSystemPrompt: "STRICT LEAD RULES",
	})
	if err != nil {
		t.Fatalf("BuildChatSpecWithOptions(codex): %v", err)
	}
	lastArg := codexSpec.Args[len(codexSpec.Args)-1]
	if !strings.Contains(lastArg, "STRICT LEAD RULES") || !strings.Contains(lastArg, "implement feature") {
		t.Fatalf("expected codex prompt to include prepended system prompt, got %q", lastArg)
	}
}

func assertFlagPair(t *testing.T, args []string, flag, want string) {
	t.Helper()
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag {
			if args[i+1] != want {
				t.Fatalf("flag %s = %q, want %q (args: %v)", flag, args[i+1], want, args)
			}
			return
		}
	}
	t.Fatalf("flag %s %q not found in args %v", flag, want, args)
}
