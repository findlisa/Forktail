package adapter

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"forktail/internal/config"
)

// AdapterStatus enriches AdapterConfig with runtime detection and discovered models.
type AdapterStatus struct {
	config.AdapterConfig
	Available        bool        `json:"available"`
	ResolvedPath     string      `json:"resolvedPath,omitempty"`
	DiscoveredModels []ModelInfo `json:"discoveredModels,omitempty"`
	DetectedDefault  string      `json:"detectedDefault,omitempty"`
	ModelSources     []string    `json:"modelSources,omitempty"`
	ModelErrors      []string    `json:"modelErrors,omitempty"`
	ModelsFetchedAt  int64       `json:"modelsFetchedAt,omitempty"`
}

// CommandSpec describes an isolated child process invocation.
type CommandSpec struct {
	Executable string
	Args       []string
	Env        []string
	Cwd        string
	Kind       string
}

// ChatOptions configures one structured Chat turn invocation.
type ChatOptions struct {
	Prompt             string
	Model              string
	CLISession         string
	PermissionMode     string   // plan | default | acceptEdits | bypassPermissions
	Effort             string   // low | medium | high
	AutoCompactTokens  int      // Optional context auto-compact threshold (e.g. 128000) for Claude/CodeBuddy
	AppendSystemPrompt string   // Appended to Claude/CodeBuddy system prompt; prepended for non-Claude CLIs
	Tools              []string // Built-in tool allowlist for Claude/CodeBuddy (--tools Bash,PowerShell,Read,Glob,Grep)
	DisallowedTools    []string // Claude/CodeBuddy --disallowedTools list (e.g. Edit,Write,NotebookEdit)
}

// InteractiveOptions configures an interactive ConPTY session invocation.
type InteractiveOptions struct {
	Model          string
	PermissionMode string
	Effort         string
}

// NormalizePermissionMode validates and defaults permission mode to "bypassPermissions".
func NormalizePermissionMode(mode string) string {
	switch strings.TrimSpace(mode) {
	case "plan", "default", "acceptEdits", "bypassPermissions":
		return strings.TrimSpace(mode)
	default:
		return "bypassPermissions"
	}
}

// NormalizeEffort validates and defaults effort level to "medium".
func NormalizeEffort(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low", "medium", "high":
		return strings.ToLower(strings.TrimSpace(effort))
	default:
		return "medium"
	}
}

// DetectAll probes all configured adapters and returns them in stable order.
func DetectAll(adapters map[string]config.AdapterConfig) []AdapterStatus {
	seen := make(map[string]bool, len(adapters))
	orderedIDs := make([]string, 0, len(adapters))

	for _, id := range config.BuiltinOrder {
		if _, ok := adapters[id]; ok {
			orderedIDs = append(orderedIDs, id)
			seen[id] = true
		}
	}

	customIDs := make([]string, 0, len(adapters))
	for id := range adapters {
		if !seen[id] {
			customIDs = append(customIDs, id)
		}
	}
	sort.Strings(customIDs)
	orderedIDs = append(orderedIDs, customIDs...)

	result := make([]AdapterStatus, 0, len(orderedIDs))
	for _, id := range orderedIDs {
		ad := adapters[id]
		if ad.DefaultArgs == nil {
			ad.DefaultArgs = []string{}
		}
		if ad.Models == nil {
			ad.Models = []string{}
		}
		if ad.Env == nil {
			ad.Env = map[string]string{}
		}
		resolved, ok := ResolveCommand(ad)
		st := AdapterStatus{
			AdapterConfig: ad,
			Available:     ok,
			ResolvedPath:  resolved,
		}
		if cat, cached := CachedModels(ad); cached {
			applyModelCatalog(&st, cat)
		}
		result = append(result, st)
	}
	return result
}

// DetectAllWithModels probes all adapters and discovers their live model catalogs in parallel.
func DetectAllWithModels(ctx context.Context, adapters map[string]config.AdapterConfig, refresh bool) []AdapterStatus {
	statuses := DetectAll(adapters)
	var wg sync.WaitGroup
	for i := range statuses {
		kind := effectiveKind(statuses[i].AdapterConfig)
		if kind == "shell" {
			continue
		}
		// Skip shelling out to uninstalled CLI-only adapters.
		if !statuses[i].Available && kind != "claude" && kind != "claude-deepseek" && kind != "codex" && kind != "gemini" && kind != "trae" {
			continue
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cat := DiscoverModels(ctx, statuses[idx].AdapterConfig, refresh)
			applyModelCatalog(&statuses[idx], cat)
		}(i)
	}
	wg.Wait()
	return statuses
}

// WarmupModels populates the in-memory model catalog cache asynchronously.
func WarmupModels(adapters map[string]config.AdapterConfig) {
	copied := make(map[string]config.AdapterConfig, len(adapters))
	for k, v := range adapters {
		copied[k] = v
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		_ = DetectAllWithModels(ctx, copied, false)
	}()
}

func applyModelCatalog(st *AdapterStatus, cat ModelCatalog) {
	st.DiscoveredModels = cat.Models
	st.DetectedDefault = cat.DefaultModel
	st.ModelSources = cat.Sources
	st.ModelErrors = cat.Errors
	st.ModelsFetchedAt = cat.FetchedAt
}

// ResolveCommand finds the executable path for an adapter.
func ResolveCommand(ad config.AdapterConfig) (string, bool) {
	cmd := strings.TrimSpace(ad.Command)
	candidates := make([]string, 0, 3)
	if cmd != "" {
		candidates = append(candidates, cmd)
	}
	kind := effectiveKind(ad)
	if kind == "shell" {
		lower := strings.ToLower(cmd)
		if lower == "" || lower == "pwsh" || lower == "pwsh.exe" {
			if lower == "" {
				candidates = append(candidates, "pwsh.exe")
			}
			candidates = append(candidates, "powershell.exe")
		}
	} else if kind == "trae" {
		for _, alt := range []string{"trae-cli", "traecli", "trae-agent", "traex"} {
			if !strings.EqualFold(cmd, alt) {
				candidates = append(candidates, alt)
			}
		}
	} else if kind == "opencode" {
		for _, alt := range []string{"opencode", "opencode2"} {
			if !strings.EqualFold(cmd, alt) {
				candidates = append(candidates, alt)
			}
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			candidates = append(candidates, filepath.Join(home, ".opencode", "bin", "opencode.exe"))
		}
	}

	for _, candidate := range candidates {
		if resolved, ok := probeExecutable(candidate); ok {
			return resolved, true
		}
	}
	return "", false
}

func probeExecutable(cmd string) (string, bool) {
	if cmd == "" {
		return "", false
	}
	if filepath.IsAbs(cmd) || strings.ContainsAny(cmd, `/\`) {
		if info, err := os.Stat(cmd); err == nil && !info.IsDir() {
			abs, err := filepath.Abs(cmd)
			if err == nil {
				return abs, true
			}
			return cmd, true
		}
		if p, err := exec.LookPath(cmd); err == nil {
			return p, true
		}
		return "", false
	}
	p, err := exec.LookPath(cmd)
	if err != nil {
		return "", false
	}
	return p, true
}

// EffectiveKind determines the CLI execution strategy for an adapter profile.
func EffectiveKind(ad config.AdapterConfig) string {
	return effectiveKind(ad)
}

func effectiveKind(ad config.AdapterConfig) string {
	k := strings.ToLower(strings.TrimSpace(ad.Kind))
	if k != "" && k != "custom" {
		return k
	}
	switch strings.ToLower(ad.ID) {
	case "trae", "claude", "claude-deepseek", "codex", "gemini", "codebuddy", "opencode", "opencode2", "shell":
		if strings.ToLower(ad.ID) == "opencode2" {
			return "opencode"
		}
		return strings.ToLower(ad.ID)
	}
	base := strings.ToLower(filepath.Base(ad.Command))
	base = strings.TrimSuffix(base, ".exe")
	base = strings.TrimSuffix(base, ".cmd")
	switch base {
	case "trae", "trae-cli", "traecli", "trae-agent", "traex":
		return "trae"
	case "claude":
		if strings.Contains(strings.ToLower(ad.ID), "deepseek") {
			return "claude-deepseek"
		}
		return "claude"
	case "codex":
		return "codex"
	case "gemini":
		return "gemini"
	case "codebuddy", "cbc":
		return "codebuddy"
	case "opencode", "opencode2":
		return "opencode"
	case "pwsh", "powershell":
		return "shell"
	default:
		return "custom"
	}
}

// BuildEnv merges base OS environment variables with profile-specific overrides
// without mutating the current process environment.
func BuildEnv(base []string, overrides map[string]string, extra map[string]string) []string {
	type entry struct {
		key string
		val string
	}
	index := make(map[string]int, len(base)+len(overrides)+len(extra))
	entries := make([]entry, 0, len(base)+len(overrides)+len(extra))

	set := func(k, v string) {
		k = strings.TrimSpace(k)
		if k == "" {
			return
		}
		upper := strings.ToUpper(k)
		if idx, exists := index[upper]; exists {
			entries[idx].val = v
			return
		}
		index[upper] = len(entries)
		entries = append(entries, entry{key: k, val: v})
	}

	for _, kv := range base {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		set(k, v)
	}

	// Deterministic application order.
	applyMap := func(m map[string]string) {
		if len(m) == 0 {
			return
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := m[k]
			if v == "" {
				continue
			}
			set(k, v)
		}
	}
	applyMap(overrides)
	applyMap(extra)

	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.key+"="+e.val)
	}
	return out
}

// BuildInteractiveSpec builds the command spec for ConPTY interactive terminal mode.
func BuildInteractiveSpec(ad config.AdapterConfig, cwd, model string) (CommandSpec, error) {
	return BuildInteractiveSpecWithOptions(ad, cwd, InteractiveOptions{Model: model})
}

// BuildInteractiveSpecWithOptions builds the command spec for ConPTY interactive mode
// with permission mode and effort propagation.
func BuildInteractiveSpecWithOptions(ad config.AdapterConfig, cwd string, opts InteractiveOptions) (CommandSpec, error) {
	inv, ok := ResolveInvocation(ad)
	if !ok {
		return CommandSpec{}, fmt.Errorf("executable %q for adapter %q was not found in PATH", ad.Command, ad.Name)
	}
	kind := effectiveKind(ad)
	model := strings.TrimSpace(opts.Model)
	perm := NormalizePermissionMode(opts.PermissionMode)
	effort := NormalizeEffort(opts.Effort)
	args := slices.Clone(ad.DefaultArgs)
	extraEnv := map[string]string{}

	switch kind {
	case "trae":
		args = filterExtraArgs(args, []string{"interactive", "run", "--working-dir"})
		if cwd != "" && !containsArg(args, "-C") && !containsArg(args, "--cd") {
			args = append(args, "-C", cwd)
		}
		if model != "" && !containsArg(args, "--model") && !containsArg(args, "-m") {
			args = append(args, "--model", model)
		}
		if opts.PermissionMode != "" {
			args = appendTraePermissionArgs(args, perm, true)
		}
	case "claude", "codebuddy":
		if model != "" && !containsArg(args, "--model") {
			args = append(args, "--model", model)
		}
		if opts.PermissionMode != "" && !containsArg(args, "--permission-mode") {
			args = append(args, "--permission-mode", perm)
		}
		if opts.PermissionMode != "" && perm == "bypassPermissions" && !containsArg(args, "--dangerously-skip-permissions") {
			args = append(args, "--dangerously-skip-permissions")
		}
		if opts.Effort != "" && !containsArg(args, "--effort") {
			args = append(args, "--effort", effort)
		}
	case "claude-deepseek":
		if model != "" {
			extraEnv["ANTHROPIC_MODEL"] = model
			extraEnv["ANTHROPIC_SMALL_FAST_MODEL"] = model
			// ~/.claude/settings.json "env" overrides process env, so the flag is the only
			// reliable way to make the selected model actually take effect.
			if !containsArg(args, "--model") {
				args = append(args, "--model", model)
			}
		}
		if opts.PermissionMode != "" && !containsArg(args, "--permission-mode") {
			args = append(args, "--permission-mode", perm)
		}
		if opts.PermissionMode != "" && perm == "bypassPermissions" && !containsArg(args, "--dangerously-skip-permissions") {
			args = append(args, "--dangerously-skip-permissions")
		}
		if opts.Effort != "" && supportsClaudeEffort(kind, model) && !containsArg(args, "--effort") {
			args = append(args, "--effort", effort)
		}
	case "codex":
		if model != "" && !containsArg(args, "--model") {
			args = append(args, "--model", model)
		}
		if opts.PermissionMode != "" {
			args = appendCodexPermissionArgs(args, perm, true)
		}
	case "gemini":
		if model != "" && !containsArg(args, "--model") {
			args = append(args, "--model", model)
		}
		if perm == "bypassPermissions" && !containsArg(args, "--yolo") {
			args = append(args, "--yolo")
		}
	case "opencode":
		if model != "" && !containsArg(args, "--model") && !containsArg(args, "-m") {
			args = append(args, "--model", model)
		}
	case "shell":
		if len(args) == 0 {
			args = []string{"-NoLogo"}
		}
	}

	return CommandSpec{
		Executable: inv.Executable,
		Args:       sanitizeBatchArgs(inv.Executable, append(slices.Clone(inv.PrefixArgs), args...)),
		Env:        BuildEnv(os.Environ(), ad.Env, extraEnv),
		Cwd:        cwd,
		Kind:       kind,
	}, nil
}

// BuildChatSpec builds the command spec for one structured Chat turn using default permission & effort.
func BuildChatSpec(ad config.AdapterConfig, cwd, prompt, model, cliSession string) (CommandSpec, error) {
	return BuildChatSpecWithOptions(ad, cwd, ChatOptions{
		Prompt:         prompt,
		Model:          model,
		CLISession:     cliSession,
		PermissionMode: "bypassPermissions",
		Effort:         "medium",
	})
}

// BuildChatSpecWithOptions builds the command spec for one structured Chat turn with full
// permission mode, effort, system prompt, and tool-guardrail propagation.
func BuildChatSpecWithOptions(ad config.AdapterConfig, cwd string, opts ChatOptions) (CommandSpec, error) {
	inv, ok := ResolveInvocation(ad)
	if !ok {
		return CommandSpec{}, fmt.Errorf("executable %q for adapter %q was not found in PATH", ad.Command, ad.Name)
	}
	kind := effectiveKind(ad)
	prompt := opts.Prompt
	model := strings.TrimSpace(opts.Model)
	cliSession := strings.TrimSpace(opts.CLISession)
	perm := NormalizePermissionMode(opts.PermissionMode)
	effort := NormalizeEffort(opts.Effort)
	sysPrompt := strings.TrimSpace(opts.AppendSystemPrompt)
	allowedTools := cleanToolList(opts.Tools)
	disallowed := cleanToolList(opts.DisallowedTools)
	extraEnv := map[string]string{}
	var args []string

	// For non-Claude CLIs (except raw shell), prepend system prompt cleanly to the prompt.
	effectivePrompt := prompt
	if sysPrompt != "" && !IsClaudeFamily(kind) && kind != "shell" {
		effectivePrompt = "[System Instructions]\n" + sysPrompt + "\n\n[User Request]\n" + prompt
	}

	switch kind {
	case "claude", "claude-deepseek", "codebuddy":
		args = append(args, "-p", prompt, "--output-format", "stream-json", "--verbose", "--include-partial-messages")
		if cliSession != "" {
			args = append(args, "--resume", cliSession)
		}
		if model != "" {
			// Always pass --model: ~/.claude/settings.json "env" overrides process env, so
			// ANTHROPIC_MODEL alone is silently ignored when the user has settings configured.
			args = append(args, "--model", model)
			if kind == "claude-deepseek" {
				extraEnv["ANTHROPIC_MODEL"] = model
				extraEnv["ANTHROPIC_SMALL_FAST_MODEL"] = model
			}
		}
		args = append(args, "--permission-mode", perm)
		if perm == "bypassPermissions" {
			args = append(args, "--dangerously-skip-permissions")
		}
		if sysPrompt != "" {
			args = append(args, "--append-system-prompt", sysPrompt)
		}
		if len(allowedTools) > 0 {
			args = append(args, "--tools", strings.Join(allowedTools, ","))
		}
		if len(disallowed) > 0 {
			args = append(args, "--disallowedTools", strings.Join(disallowed, ","))
		}
		if supportsClaudeEffort(kind, model) {
			args = append(args, "--effort", effort)
		}
		if opts.AutoCompactTokens > 0 {
			clamped := opts.AutoCompactTokens
			if clamped < 100_000 {
				clamped = 100_000
			}
			if clamped > 1_000_000 {
				clamped = 1_000_000
			}
			args = append(args, "--autocompact", strconv.Itoa(clamped))
		}
		args = append(args, filterExtraArgs(ad.DefaultArgs, []string{
			"-p", "--output-format", "--verbose", "--include-partial-messages", "--resume", "--model",
			"--permission-mode", "--dangerously-skip-permissions", "--autocompact",
			"--append-system-prompt", "--tools", "--disallowedTools", "--disallowed-tools", "--effort",
		})...)
	case "trae":
		// Modern TRAE CLI (traecli / traex) uses the Codex-derived `exec --json` / `exec resume --json` protocol.
		if cliSession != "" {
			args = append(args, "exec", "resume", "--json", "--skip-git-repo-check")
			if model != "" {
				args = append(args, "--model", model)
			}
			args = appendTraePermissionArgs(args, perm, false)
			args = append(args, filterExtraArgs(ad.DefaultArgs, []string{
				"interactive", "run", "exec", "resume", "--working-dir", "-C", "--cd",
				"--json", "--skip-git-repo-check", "--model", "-m", "--sandbox", "-s",
				"--permission-mode", "-y", "--dangerously-bypass-approvals-and-sandbox", "--full-auto",
			})...)
			args = append(args, cliSession, effectivePrompt)
		} else {
			args = append(args, "exec", "--json", "--skip-git-repo-check")
			if cwd != "" {
				args = append(args, "-C", cwd)
			}
			if model != "" {
				args = append(args, "--model", model)
			}
			args = appendTraePermissionArgs(args, perm, true)
			args = append(args, filterExtraArgs(ad.DefaultArgs, []string{
				"interactive", "run", "exec", "resume", "--working-dir", "-C", "--cd",
				"--json", "--skip-git-repo-check", "--model", "-m", "--sandbox", "-s",
				"--permission-mode", "-y", "--dangerously-bypass-approvals-and-sandbox", "--full-auto",
			})...)
			args = append(args, effectivePrompt)
		}
	case "codex":
		if cliSession != "" {
			args = append(args, "exec", "resume", "--json", "--skip-git-repo-check")
			if model != "" {
				args = append(args, "--model", model)
			}
			args = appendCodexPermissionArgs(args, perm, false)
			args = append(args, filterExtraArgs(ad.DefaultArgs, []string{
				"exec", "resume", "--json", "--skip-git-repo-check", "-C", "--cd",
				"--model", "-m", "--sandbox", "-s", "--full-auto",
				"--dangerously-bypass-approvals-and-sandbox",
			})...)
			args = append(args, cliSession, effectivePrompt)
		} else {
			args = append(args, "exec", "--json", "--skip-git-repo-check")
			if cwd != "" {
				args = append(args, "-C", cwd)
			}
			if model != "" {
				args = append(args, "--model", model)
			}
			args = appendCodexPermissionArgs(args, perm, true)
			args = append(args, filterExtraArgs(ad.DefaultArgs, []string{
				"exec", "resume", "--json", "--skip-git-repo-check", "-C", "--cd",
				"--model", "-m", "--sandbox", "-s", "--full-auto",
				"--dangerously-bypass-approvals-and-sandbox",
			})...)
			args = append(args, effectivePrompt)
		}
	case "gemini":
		args = append(args, "-p", effectivePrompt, "--output-format", "stream-json")
		if model != "" {
			args = append(args, "--model", model)
		}
		if perm == "bypassPermissions" {
			args = append(args, "--yolo")
		}
		args = append(args, filterExtraArgs(ad.DefaultArgs, []string{"-p", "--output-format", "--model", "--yolo"})...)
	case "opencode":
		args = append(args, "run", "--format", "json")
		if cliSession != "" {
			args = append(args, "--session", cliSession)
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		if perm == "plan" {
			args = append(args, "--agent", "plan")
		}
		args = append(args, filterExtraArgs(ad.DefaultArgs, []string{
			"run", "--format", "--session", "-s", "--model", "-m", "--agent",
		})...)
		args = append(args, effectivePrompt)
	case "shell":
		args = append(args, "-NoLogo", "-NoProfile", "-Command", prompt)
	default:
		args = append(args, ad.DefaultArgs...)
		if model != "" && !containsArg(args, "--model") {
			args = append(args, "--model", model)
		}
		args = append(args, effectivePrompt)
	}

	return CommandSpec{
		Executable: inv.Executable,
		Args:       sanitizeBatchArgs(inv.Executable, append(slices.Clone(inv.PrefixArgs), args...)),
		Env:        BuildEnv(os.Environ(), ad.Env, extraEnv),
		Cwd:        cwd,
		Kind:       kind,
	}, nil
}

// IsClaudeFamily reports whether a kind speaks the Claude Code CLI protocol
// (-p/stream-json/--append-system-prompt/--disallowedTools/--resume).
func IsClaudeFamily(kind string) bool {
	switch kind {
	case "claude", "claude-deepseek", "codebuddy":
		return true
	}
	return false
}

func cleanToolList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, item := range in {
		for _, part := range strings.Split(item, ",") {
			t := strings.TrimSpace(part)
			if t != "" && !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out
}

func supportsClaudeEffort(kind, model string) bool {
	if kind == "codebuddy" {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	if kind == "claude-deepseek" {
		// DeepSeek's Anthropic compatibility endpoint does not use Anthropic effort tiers;
		// only pass --effort if the user explicitly picked a Claude model on this profile.
		return strings.HasPrefix(lower, "claude-") || lower == "sonnet" || lower == "opus" || lower == "haiku"
	}
	if strings.Contains(lower, "deepseek") {
		return false
	}
	return true
}

func appendTraePermissionArgs(args []string, perm string, allowSandbox bool) []string {
	switch perm {
	case "plan":
		if allowSandbox && !containsArg(args, "--sandbox") && !containsArg(args, "-s") {
			args = append(args, "--sandbox", "read-only")
		}
	case "acceptEdits":
		if allowSandbox && !containsArg(args, "--sandbox") && !containsArg(args, "-s") {
			args = append(args, "--sandbox", "workspace-write")
		}
	case "bypassPermissions":
		if !containsArg(args, "--dangerously-bypass-approvals-and-sandbox") && !containsArg(args, "-y") {
			args = append(args, "--dangerously-bypass-approvals-and-sandbox")
		}
	}
	return args
}

func appendCodexPermissionArgs(args []string, perm string, allowSandbox bool) []string {
	switch perm {
	case "plan":
		if allowSandbox && !containsArg(args, "--sandbox") && !containsArg(args, "-s") {
			args = append(args, "--sandbox", "read-only")
		}
	case "acceptEdits":
		if allowSandbox && !containsArg(args, "--sandbox") && !containsArg(args, "-s") {
			args = append(args, "--sandbox", "workspace-write")
		}
	case "bypassPermissions":
		if !containsArg(args, "--full-auto") && !containsArg(args, "--dangerously-bypass-approvals-and-sandbox") {
			args = append(args, "--full-auto")
		}
	}
	return args
}

// BuildTraeACPSpec builds a CommandSpec to launch a resident `traecli acp serve` process over stdio.
// When the resolved command is a Windows `.cmd` wrapper with a sibling `traex.exe`, it invokes
// `traex.exe` directly to eliminate cmd.exe overhead and ensure clean stdio + Job Object lifecycle.
func BuildTraeACPSpec(ad config.AdapterConfig, cwd, model, permMode string, disallowedTools []string) (CommandSpec, error) {
	inv, ok := ResolveInvocation(ad)
	if !ok {
		return CommandSpec{}, fmt.Errorf("executable %q for adapter %q was not found in PATH", ad.Command, ad.Name)
	}
	exe := inv.Executable
	prefix := slices.Clone(inv.PrefixArgs)

	// Unwrap traecli.cmd / trae-cli.cmd -> sibling traex.exe when present for faster spawn & clean stdio.
	if len(prefix) >= 2 && strings.EqualFold(filepath.Base(exe), "cmd.exe") {
		wrapped := prefix[len(prefix)-1]
		ext := strings.ToLower(filepath.Ext(wrapped))
		if ext == ".cmd" || ext == ".bat" {
			sibling := filepath.Join(filepath.Dir(wrapped), "traex.exe")
			if fi, err := os.Stat(sibling); err == nil && !fi.IsDir() {
				exe = sibling
				prefix = nil
			}
		}
	}

	perm := NormalizePermissionMode(permMode)
	args := []string{"acp", "serve"}
	if m := strings.TrimSpace(model); m != "" {
		// Pass model via TOML override (-c model="...") supported natively by `traecli acp serve`.
		args = append(args, "-c", fmt.Sprintf("model=%q", m))
	}
	if perm == "bypassPermissions" {
		args = append(args, "-y")
	}
	for _, dt := range cleanToolList(disallowedTools) {
		args = append(args, "--disallowed-tool", dt)
	}

	return CommandSpec{
		Executable: exe,
		Args:       append(prefix, args...),
		Env:        BuildEnv(os.Environ(), ad.Env, nil),
		Cwd:        cwd,
		Kind:       "trae",
	}, nil
}

func containsArg(args []string, flag string) bool {
	for _, a := range args {
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return true
		}
	}
	return false
}

func filterExtraArgs(args []string, skipFlags []string) []string {
	out := make([]string, 0, len(args))
	valueFlags := map[string]bool{
		"-p": true, "--output-format": true, "--resume": true, "--model": true, "-m": true,
		"--permission-mode": true, "--effort": true, "--autocompact": true, "--sandbox": true, "-s": true,
		"--working-dir": true, "-C": true, "--cd": true,
		"--format": true, "--session": true, "--agent": true,
		"--append-system-prompt": true, "--tools": true, "--disallowedTools": true, "--disallowed-tools": true,
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		skip := false
		for _, f := range skipFlags {
			if a == f {
				skip = true
				if valueFlags[f] && i+1 < len(args) {
					i++
				}
				break
			}
			if strings.HasPrefix(a, f+"=") {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, a)
		}
	}
	return out
}
