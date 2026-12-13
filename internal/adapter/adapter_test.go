package adapter

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"forktail/internal/config"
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

	claudeDS := config.AdapterConfig{
		ID:      "claude-deepseek",
		Name:    "Claude Code (DeepSeek Gateway)",
		Kind:    "claude-deepseek",
		Command: shellExe,
		Env: map[string]string{
			"ANTHROPIC_BASE_URL": "https://api.deepseek.com/anthropic",
		},
	}
	spec, err := BuildChatSpec(claudeDS, `C:\work`, "explain code", "deepseek-reasoner", "sess-prev-1")
	if err != nil {
		t.Fatalf("BuildChatSpec(claude-deepseek) failed: %v", err)
	}
	if !slices.Contains(spec.Args, "--output-format") || !slices.Contains(spec.Args, "stream-json") || !slices.Contains(spec.Args, "--resume") || !slices.Contains(spec.Args, "--include-partial-messages") {
		t.Fatalf("unexpected claude-deepseek args: %v", spec.Args)
	}
	if !slices.Contains(spec.Env, "ANTHROPIC_MODEL=deepseek-reasoner") {
		t.Fatalf("expected ANTHROPIC_MODEL=deepseek-reasoner in env")
	}

	trae := config.DefaultAdapters()["trae"]
	trae.Command = shellExe
	trae.DefaultArgs = []string{"interactive"} // legacy saved arg must be stripped automatically
	traeSpec, err := BuildChatSpec(trae, `C:\work`, "fix bug", "doubao-seed-code", "")
	if err != nil {
		t.Fatalf("BuildChatSpec(trae) failed: %v", err)
	}
	if traeSpec.Args[0] != "exec" || !slices.Contains(traeSpec.Args, "--json") || !slices.Contains(traeSpec.Args, "--skip-git-repo-check") || !slices.Contains(traeSpec.Args, "-C") || !slices.Contains(traeSpec.Args, "--model") {
		t.Fatalf("unexpected trae exec args: %v", traeSpec.Args)
	}
	if !slices.Contains(traeSpec.Args, "--dangerously-bypass-approvals-and-sandbox") {
		t.Fatalf("expected bypass flag for default trae bypassPermissions: %v", traeSpec.Args)
	}
	if slices.Contains(traeSpec.Args, "interactive") || slices.Contains(traeSpec.Args, "run") || slices.Contains(traeSpec.Args, "--working-dir") {
		t.Fatalf("legacy trae args should be stripped: %v", traeSpec.Args)
	}

	// Trae multi-turn resume must use `exec resume --json --skip-git-repo-check ... <session_id> <prompt>`
	traeResume, err := BuildChatSpec(trae, `C:\work`, "continue", "doubao-seed-code", "thread-42")
	if err != nil {
		t.Fatalf("BuildChatSpec(trae resume) failed: %v", err)
	}
	if len(traeResume.Args) < 4 || traeResume.Args[0] != "exec" || traeResume.Args[1] != "resume" || !slices.Contains(traeResume.Args, "--json") {
		t.Fatalf("unexpected trae resume args: %v", traeResume.Args)
	}
	if traeResume.Args[len(traeResume.Args)-2] != "thread-42" || traeResume.Args[len(traeResume.Args)-1] != "continue" {
		t.Fatalf("expected trailing <session_id> <prompt> in trae resume args: %v", traeResume.Args)
	}
}

func TestTraeModelDiscoveryParsers(t *testing.T) {
	b := newCatalogBuilder("trae")
	tomlSample := `
model = "corp-deepseek-v3"

[model_providers.intranet]
base_url = "http://llm.corp.internal/v1"
env_key = "CORP_LLM_KEY"
models = ["corp-deepseek-v3", "corp-qwen3-coder"]
`
	providers := parseTraeTOML(tomlSample, b)
	if b.cat.DefaultModel != "corp-deepseek-v3" {
		t.Fatalf("expected default model corp-deepseek-v3, got %q", b.cat.DefaultModel)
	}
	if !b.cat.Has("corp-qwen3-coder") {
		t.Fatalf("expected corp-qwen3-coder from TOML models array, got %+v", b.cat.Models)
	}
	if len(providers) != 1 || providers[0].baseURL != "http://llm.corp.internal/v1" || providers[0].envKey != "CORP_LLM_KEY" {
		t.Fatalf("unexpected parsed TOML providers: %+v", providers)
	}

	jsonModels, defID := parseTraeModelsJSON("warning: update available\n[{\"slug\":\"doubao-seed-code\",\"display_name\":\"Doubao Seed Code\",\"context_window\":200000,\"is_default\":true},{\"id\":\"deepseek-v3.2\"}]")
	if len(jsonModels) != 2 || defID != "doubao-seed-code" || jsonModels[0].ContextWindow != 200000 {
		t.Fatalf("unexpected parseTraeModelsJSON: models=%+v def=%q", jsonModels, defID)
	}

	textModels, textDef := parseTraeModelsText("Available models:\n* gpt-5.3-codex (default)\n  claude-sonnet-4-5   Anthropic\n")
	if len(textModels) != 2 || textDef != "gpt-5.3-codex" || textModels[1].ID != "claude-sonnet-4-5" {
		t.Fatalf("unexpected parseTraeModelsText: models=%+v def=%q", textModels, textDef)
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

	// 2. Claude DeepSeek: propagates --permission-mode and --autocompact, omits --effort for deepseek models
	claudeDS := config.AdapterConfig{
		ID:      "claude-deepseek",
		Kind:    "claude-deepseek",
		Command: shellExe,
	}
	dsSpec, err := BuildChatSpecWithOptions(claudeDS, `C:\work`, ChatOptions{
		Prompt:            "explain",
		Model:             "deepseek-chat",
		PermissionMode:    "plan",
		Effort:            "high",
		AutoCompactTokens: 200000,
	})
	if err != nil {
		t.Fatalf("BuildChatSpecWithOptions(claude-deepseek): %v", err)
	}
	assertFlagPair(t, dsSpec.Args, "--permission-mode", "plan")
	assertFlagPair(t, dsSpec.Args, "--autocompact", "200000")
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
	claudeDS := config.AdapterConfig{
		ID:      "claude-deepseek",
		Kind:    "claude-deepseek",
		Command: shellExe,
	}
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

	// CodeBuddy supports stream-json, --tools, --disallowedTools, --append-system-prompt, --effort, and --model.
	cb := config.DefaultAdapters()["codebuddy"]
	cb.Command = shellExe
	cbSpec, err := BuildChatSpecWithOptions(cb, `C:\work`, ChatOptions{
		Prompt:             "delegate task",
		Model:              "hy4flash-free",
		CLISession:         "cb-sess-9",
		PermissionMode:     "bypassPermissions",
		Effort:             "high",
		AppendSystemPrompt: "LEAD PROMPT",
		Tools:              []string{"Bash", "PowerShell", "Read", "Glob", "Grep"},
		DisallowedTools:    []string{"Edit", "Write"},
	})
	if err != nil {
		t.Fatalf("BuildChatSpecWithOptions(codebuddy): %v", err)
	}
	if cbSpec.Kind != "codebuddy" {
		t.Fatalf("codebuddy kind = %q, want codebuddy", cbSpec.Kind)
	}
	assertFlagPair(t, cbSpec.Args, "--model", "hy4flash-free")
	assertFlagPair(t, cbSpec.Args, "--resume", "cb-sess-9")
	assertFlagPair(t, cbSpec.Args, "--effort", "high")
	assertFlagPair(t, cbSpec.Args, "--tools", "Bash,PowerShell,Read,Glob,Grep")
	assertFlagPair(t, cbSpec.Args, "--disallowedTools", "Edit,Write")
	assertFlagPair(t, cbSpec.Args, "--append-system-prompt", "LEAD PROMPT")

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

func TestParseCmdShimUnwrapping(t *testing.T) {
	dir := t.TempDir()

	// 1. Native .exe shim (like npm @anthropic-ai/claude-code)
	exeTarget := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe")
	if err := os.MkdirAll(filepath.Dir(exeTarget), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exeTarget, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	claudeShim := "@ECHO off\r\nGOTO start\r\n:start\r\n\"%dp0%\\node_modules\\@anthropic-ai\\claude-code\\bin\\claude.exe\"   %*\r\n"
	inv, ok := parseCmdShim(filepath.Join(dir, "claude.cmd"), claudeShim)
	if !ok {
		t.Fatalf("expected claude.cmd shim to unwrap")
	}
	if !strings.EqualFold(inv.Executable, exeTarget) || len(inv.PrefixArgs) != 0 {
		t.Fatalf("unexpected claude unwrap: %+v (want exe=%s)", inv, exeTarget)
	}

	// 2. Node JS script shim (like npm @tencent-ai/codebuddy-code)
	jsTarget := filepath.Join(dir, "node_modules", "@tencent-ai", "codebuddy-code", "bin", "codebuddy")
	if err := os.MkdirAll(filepath.Dir(jsTarget), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jsTarget, []byte("#!/usr/bin/env node\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeNode := filepath.Join(dir, "node.exe")
	if err := os.WriteFile(fakeNode, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	cbShim := "@ECHO off\r\nendLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & \"%_prog%\"  \"%dp0%\\node_modules\\@tencent-ai\\codebuddy-code\\bin\\codebuddy\" %*\r\n"
	inv2, ok2 := parseCmdShim(filepath.Join(dir, "codebuddy.cmd"), cbShim)
	if !ok2 {
		t.Fatalf("expected codebuddy.cmd shim to unwrap")
	}
	if !strings.EqualFold(inv2.Executable, fakeNode) || len(inv2.PrefixArgs) != 1 || !strings.EqualFold(inv2.PrefixArgs[0], jsTarget) {
		t.Fatalf("unexpected codebuddy unwrap: %+v (want node=%s script=%s)", inv2, fakeNode, jsTarget)
	}

	// 3. Fallback batch arg sanitizer flattens newlines so cmd.exe cannot truncate trailing flags.
	san := sanitizeBatchArgs(`C:\tools\custom.cmd`, []string{"-p", "line1\r\nline2\nline3", "--flag"})
	if san[1] != "line1 line2 line3" {
		t.Fatalf("sanitizeBatchArgs = %q, want %q", san[1], "line1 line2 line3")
	}
}

func TestDynamicModelParsingHelpers(t *testing.T) {
	// 1. DeepSeek / OpenAI / Anthropic /models JSON
	dsJSON := []byte(`{"object":"list","data":[{"id":"deepseek-flash","name":"DeepSeek-V4.1-Flash","context_window":1048576},{"id":"deepseek-v4-pro","name":"DeepSeek-V4-Pro","context_window":1048576}]}`)
	models, err := parseModelListJSON(dsJSON)
	if err != nil {
		t.Fatalf("parseModelListJSON: %v", err)
	}
	if len(models) != 2 || models[0].ID != "deepseek-flash" || models[0].ContextWindow != 1048576 {
		t.Fatalf("unexpected parsed models: %+v", models)
	}

	// 2. CodeBuddy --help output parsing
	helpText := `Options:
  --model <model>   Model for the current session. Please provide the model ID. Currently supported: (hy4std, hy4flash-free, glm-5.4, deepseek-v4-pro)
  --effort <level>  Reasoning effort level`
	b := newCatalogBuilder("codebuddy")
	discoverFromHelpText(helpText, b)
	if len(b.cat.Models) != 4 || b.cat.Models[0].ID != "hy4std" || b.cat.Models[3].ID != "deepseek-v4-pro" {
		t.Fatalf("unexpected help models: %+v", b.cat.Models)
	}

	// 3. Anthropic-compatible base URL endpoint expansion
	eps := anthropicModelEndpoints("https://api.deepseek.com/anthropic")
	if !slices.Contains(eps, "https://api.deepseek.com/models") {
		t.Fatalf("expected https://api.deepseek.com/models in endpoints: %v", eps)
	}
}

func TestOpenCode2BuildChatSpec(t *testing.T) {
	shellExe, ok := ResolveCommand(config.DefaultAdapters()["shell"])
	if !ok {
		t.Skip("powershell not found")
	}
	oc := config.DefaultAdapters()["opencode"]
	oc.Command = shellExe

	spec, err := BuildChatSpecWithOptions(oc, `C:\work`, ChatOptions{
		Prompt:         "fix login timeout",
		Model:          "anthropic/claude-sonnet-4",
		CLISession:     "ses_abc123",
		PermissionMode: "plan",
	})
	if err != nil {
		t.Fatalf("BuildChatSpecWithOptions(opencode): %v", err)
	}
	if spec.Kind != "opencode" {
		t.Fatalf("opencode kind = %q, want opencode", spec.Kind)
	}
	if len(spec.Args) == 0 || spec.Args[0] != "run" {
		t.Fatalf("expected opencode run subcommand, got %v", spec.Args)
	}
	assertFlagPair(t, spec.Args, "--format", "json")
	assertFlagPair(t, spec.Args, "--session", "ses_abc123")
	assertFlagPair(t, spec.Args, "--model", "anthropic/claude-sonnet-4")
	assertFlagPair(t, spec.Args, "--agent", "plan")
	if spec.Args[len(spec.Args)-1] != "fix login timeout" {
		t.Fatalf("expected prompt as final arg, got %v", spec.Args)
	}
}

func TestCodexResumeAndTraeACPSpec(t *testing.T) {
	shellExe, ok := ResolveCommand(config.DefaultAdapters()["shell"])
	if !ok {
		t.Skip("powershell not found")
	}

	codex := config.DefaultAdapters()["codex"]
	codex.Command = shellExe

	// Turn 1: exec --json --skip-git-repo-check -C <cwd>
	t1, err := BuildChatSpecWithOptions(codex, `C:\proj`, ChatOptions{
		Prompt:         "inspect auth",
		Model:          "o3",
		PermissionMode: "acceptEdits",
	})
	if err != nil {
		t.Fatalf("codex turn1: %v", err)
	}
	if len(t1.Args) < 3 || t1.Args[0] != "exec" || !slices.Contains(t1.Args, "--skip-git-repo-check") {
		t.Fatalf("unexpected codex turn1 args: %v", t1.Args)
	}
	assertFlagPair(t, t1.Args, "-C", `C:\proj`)
	assertFlagPair(t, t1.Args, "--sandbox", "workspace-write")

	// Turn 2: exec resume --json --skip-git-repo-check --model o3 --full-auto <cliSession> <prompt>
	t2, err := BuildChatSpecWithOptions(codex, `C:\proj`, ChatOptions{
		Prompt:         "now add tests",
		Model:          "o3",
		CLISession:     "thread_xyz_42",
		PermissionMode: "bypassPermissions",
	})
	if err != nil {
		t.Fatalf("codex resume: %v", err)
	}
	if len(t2.Args) < 5 || t2.Args[0] != "exec" || t2.Args[1] != "resume" {
		t.Fatalf("expected codex exec resume, got %v", t2.Args)
	}
	if !slices.Contains(t2.Args, "--skip-git-repo-check") || !slices.Contains(t2.Args, "--full-auto") {
		t.Fatalf("expected --skip-git-repo-check and --full-auto on codex resume, got %v", t2.Args)
	}
	if slices.Contains(t2.Args, "--sandbox") {
		t.Fatalf("did not expect --sandbox on codex exec resume, got %v", t2.Args)
	}
	if t2.Args[len(t2.Args)-2] != "thread_xyz_42" || t2.Args[len(t2.Args)-1] != "now add tests" {
		t.Fatalf("expected trailing [sessionId, prompt], got %v", t2.Args)
	}

	// BuildTraeACPSpec produces `acp serve -c model="..." -y --disallowed-tool Edit`
	trae := config.DefaultAdapters()["trae"]
	trae.Command = shellExe
	acpSpec, err := BuildTraeACPSpec(trae, `C:\proj`, "doubao-seed", "bypassPermissions", []string{"Edit", "Write"})
	if err != nil {
		t.Fatalf("BuildTraeACPSpec: %v", err)
	}
	if len(acpSpec.Args) < 2 || acpSpec.Args[0] != "acp" || acpSpec.Args[1] != "serve" {
		t.Fatalf("expected acp serve args, got %v", acpSpec.Args)
	}
	if !slices.Contains(acpSpec.Args, "-y") {
		t.Fatalf("expected -y for bypassPermissions, got %v", acpSpec.Args)
	}
	assertFlagPair(t, acpSpec.Args, "-c", `model="doubao-seed"`)
}
