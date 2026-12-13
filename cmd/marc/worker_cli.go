package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type workerCLIConfig struct {
	BaseURL         string
	Token           string
	RepoID          string
	ParentSessionID string
	HTTPClient      *http.Client
}

func runWorkerCLI(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printWorkerUsage(stderr)
		return 2
	}

	sub := strings.ToLower(strings.TrimSpace(args[0]))
	if sub == "-h" || sub == "--help" || sub == "help" {
		printWorkerUsage(stdout)
		return 0
	}

	cfg := workerCLIConfig{
		BaseURL:         strings.TrimRight(workerEnv(getenv, "MARC_URL"), "/"),
		Token:           workerEnv(getenv, "MARC_TOKEN"),
		RepoID:          workerEnv(getenv, "MARC_REPO_ID"),
		ParentSessionID: workerEnv(getenv, "MARC_PARENT_SESSION_ID"),
		HTTPClient:      &http.Client{Timeout: 30 * time.Second},
	}

	if cfg.BaseURL == "" {
		fmt.Fprintln(stderr, "error: MARC_URL environment variable is not set")
		return 1
	}

	switch sub {
	case "start":
		return runWorkerStart(cfg, args[1:], stdout, stderr)
	case "list", "ls":
		return runWorkerList(cfg, args[1:], stdout, stderr)
	case "read", "show":
		return runWorkerRead(cfg, args[1:], stdout, stderr)
	case "send":
		return runWorkerSend(cfg, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown worker subcommand %q\n\n", sub)
		printWorkerUsage(stderr)
		return 2
	}
}

func workerEnv(getenv func(string) string, key string) string {
	if value := strings.TrimSpace(getenv(key)); value != "" {
		return value
	}
	return strings.TrimSpace(getenv("COVE_" + strings.TrimPrefix(key, "MARC_")))
}

func printWorkerUsage(w io.Writer) {
	fmt.Fprintln(w, `Usage: marc worker <subcommand> [options]

Subcommands:
  start  --name <name> [--agent <adapterId>] [--model <model>] [--base <branch>] --prompt "<task>"
  list   [--repo <repoId>] [--parent <sessionId>] [--json]
  read   <sessionId> [--tail <n>] [--json]
  send   <sessionId> --prompt "<msg>"

Environment:
  MARC_URL                MArc server base URL (e.g. http://127.0.0.1:54321)
  MARC_TOKEN              MArc auth token
  MARC_REPO_ID            Default repository ID
  MARC_PARENT_SESSION_ID  Default Lead Agent parent session ID`)
}

func (c workerCLIConfig) doJSON(method, path string, payload any) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.BaseURL+path, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		req.Header.Set("X-Cove-Token", c.Token)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, err
}

func runWorkerStart(cfg workerCLIConfig, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("worker start", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		name       string
		agent      string
		model      string
		baseBranch string
		branch     string
		permMode   string
		prompt     string
		repoID     string
		parentID   string
		asJSON     bool
	)
	fs.StringVar(&name, "name", "", "Worker task / worktree name")
	fs.StringVar(&agent, "agent", "", "Adapter ID (e.g. claude-deepseek, claude, codebuddy, codex, gemini, trae)")
	fs.StringVar(&model, "model", "", "Model override")
	fs.StringVar(&baseBranch, "base", "", "Base Git branch")
	fs.StringVar(&branch, "branch", "", "Explicit target branch name")
	fs.StringVar(&permMode, "permission", "", "Permission mode (plan|default|acceptEdits|bypassPermissions)")
	fs.StringVar(&prompt, "prompt", "", "Initial prompt / task instructions")
	fs.StringVar(&repoID, "repo", cfg.RepoID, "Repository ID")
	fs.StringVar(&parentID, "parent", cfg.ParentSessionID, "Parent Lead session ID")
	fs.BoolVar(&asJSON, "json", false, "Print raw JSON response")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(name) == "" {
		fmt.Fprintln(stderr, "error: --name is required")
		return 2
	}
	if strings.TrimSpace(prompt) == "" {
		fmt.Fprintln(stderr, "error: --prompt is required")
		return 2
	}

	reqBody := map[string]any{
		"repoId":          repoID,
		"parentSessionId": parentID,
		"name":            name,
		"branch":          branch,
		"baseBranch":      baseBranch,
		"adapterId":       agent,
		"model":           model,
		"permissionMode":  permMode,
		"prompt":          prompt,
	}

	status, raw, err := cfg.doJSON(http.MethodPost, "/api/orchestration/workers", reqBody)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if status < 200 || status >= 300 {
		fmt.Fprintf(stderr, "error (HTTP %d): %s\n", status, strings.TrimSpace(string(raw)))
		return 1
	}

	if asJSON {
		fmt.Fprintln(stdout, strings.TrimSpace(string(raw)))
		return 0
	}

	var out struct {
		Session struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			AdapterID string `json:"adapterId"`
			Model     string `json:"model"`
			Status    string `json:"status"`
		} `json:"session"`
		Worktree struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Branch string `json:"branch"`
			Path   string `json:"path"`
		} `json:"worktree"`
		Warning string `json:"warning"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		fmt.Fprintln(stdout, strings.TrimSpace(string(raw)))
		return 0
	}
	fmt.Fprintf(stdout, "Started worker %s (%s)\n", out.Session.ID, out.Session.Title)
	fmt.Fprintf(stdout, "  Branch  : %s\n", out.Worktree.Branch)
	fmt.Fprintf(stdout, "  Path    : %s\n", out.Worktree.Path)
	fmt.Fprintf(stdout, "  Adapter : %s (%s)\n", out.Session.AdapterID, out.Session.Model)
	fmt.Fprintf(stdout, "  Status  : %s\n", out.Session.Status)
	if out.Warning != "" {
		fmt.Fprintf(stderr, "warning: %s\n", out.Warning)
	}
	return 0
}

func runWorkerList(cfg workerCLIConfig, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("worker list", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		repoID   string
		parentID string
		asJSON   bool
	)
	fs.StringVar(&repoID, "repo", cfg.RepoID, "Filter by repository ID")
	fs.StringVar(&parentID, "parent", cfg.ParentSessionID, "Filter by parent session ID")
	fs.BoolVar(&asJSON, "json", false, "Print raw JSON response")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if cfg.RepoID != "" && repoID != cfg.RepoID {
		fmt.Fprintln(stderr, "error: --repo cannot change the project bound to this Lead session")
		return 2
	}
	if cfg.ParentSessionID != "" && parentID != cfg.ParentSessionID {
		fmt.Fprintln(stderr, "error: --parent cannot change the Lead session bound to this process")
		return 2
	}

	params := url.Values{}
	if repoID != "" {
		params.Set("repoId", repoID)
	}
	if parentID != "" {
		params.Set("parentSessionId", parentID)
	}
	path := "/api/orchestration/workers"
	if enc := params.Encode(); enc != "" {
		path += "?" + enc
	}

	status, raw, err := cfg.doJSON(http.MethodGet, path, nil)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if status < 200 || status >= 300 {
		fmt.Fprintf(stderr, "error (HTTP %d): %s\n", status, strings.TrimSpace(string(raw)))
		return 1
	}

	if asJSON {
		fmt.Fprintln(stdout, strings.TrimSpace(string(raw)))
		return 0
	}

	var out struct {
		Workers []struct {
			Session struct {
				ID        string `json:"id"`
				Title     string `json:"title"`
				AdapterID string `json:"adapterId"`
				Model     string `json:"model"`
			} `json:"session"`
			Status        string `json:"status"`
			Branch        string `json:"branch"`
			ChangedFiles  int    `json:"changedFiles"`
			Additions     int    `json:"additions"`
			Deletions     int    `json:"deletions"`
			LatestSummary string `json:"latestSummary"`
		} `json:"workers"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		fmt.Fprintln(stdout, strings.TrimSpace(string(raw)))
		return 0
	}
	if len(out.Workers) == 0 {
		fmt.Fprintln(stdout, "No sub-workers found.")
		return 0
	}
	for _, w := range out.Workers {
		fmt.Fprintf(stdout, "%s  [%s]  %s  branch=%s  diff=%d (+%d/-%d)  (%s/%s)\n",
			w.Session.ID, w.Status, w.Session.Title, w.Branch,
			w.ChangedFiles, w.Additions, w.Deletions,
			w.Session.AdapterID, w.Session.Model,
		)
		if w.LatestSummary != "" {
			fmt.Fprintf(stdout, "    %s\n", w.LatestSummary)
		}
	}
	return 0
}

// extractPositionalAndFlags lets callers write either `read <id> --json` or `read --json <id>`.
func splitLeadingPositional(args []string) (positional string, rest []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return "", args
}

func runWorkerRead(cfg workerCLIConfig, args []string, stdout, stderr io.Writer) int {
	sessionID, flagArgs := splitLeadingPositional(args)

	fs := flag.NewFlagSet("worker read", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		tail   int
		asJSON bool
	)
	fs.IntVar(&tail, "tail", 10, "Number of recent messages to display")
	fs.BoolVar(&asJSON, "json", false, "Print raw JSON response")

	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if sessionID == "" && fs.NArg() > 0 {
		sessionID = fs.Arg(0)
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		fmt.Fprintln(stderr, "error: <sessionId> is required")
		return 2
	}

	readPath := "/api/orchestration/workers/" + url.PathEscape(sessionID)
	readQuery := url.Values{}
	if tail > 0 {
		readQuery.Set("tail", strconv.Itoa(tail))
	}
	if cfg.RepoID != "" {
		readQuery.Set("repoId", cfg.RepoID)
	}
	if cfg.ParentSessionID != "" {
		readQuery.Set("parentSessionId", cfg.ParentSessionID)
	}
	if encoded := readQuery.Encode(); encoded != "" {
		readPath += "?" + encoded
	}
	status, raw, err := cfg.doJSON(http.MethodGet, readPath, nil)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if status < 200 || status >= 300 {
		fmt.Fprintf(stderr, "error (HTTP %d): %s\n", status, strings.TrimSpace(string(raw)))
		return 1
	}

	if asJSON {
		fmt.Fprintln(stdout, strings.TrimSpace(string(raw)))
		return 0
	}

	var out struct {
		Session struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			Status    string `json:"status"`
			AdapterID string `json:"adapterId"`
			Model     string `json:"model"`
		} `json:"session"`
		Worktree struct {
			Branch string `json:"branch"`
			Path   string `json:"path"`
		} `json:"worktree"`
		ChangedFiles int `json:"changedFiles"`
		Additions    int `json:"additions"`
		Deletions    int `json:"deletions"`
		Files        []struct {
			Path      string `json:"path"`
			Status    string `json:"status"`
			Additions int    `json:"additions"`
			Deletions int    `json:"deletions"`
		} `json:"files"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		fmt.Fprintln(stdout, strings.TrimSpace(string(raw)))
		return 0
	}

	fmt.Fprintf(stdout, "Worker %s (%s) [%s]\n", out.Session.ID, out.Session.Title, out.Session.Status)
	fmt.Fprintf(stdout, "Branch: %s | Path: %s\n", out.Worktree.Branch, out.Worktree.Path)
	if out.Session.AdapterID != "" {
		fmt.Fprintf(stdout, "Adapter: %s (%s)\n", out.Session.AdapterID, out.Session.Model)
	}
	fmt.Fprintf(stdout, "Diff: %d files (+%d / -%d)\n", out.ChangedFiles, out.Additions, out.Deletions)
	for _, f := range out.Files {
		fmt.Fprintf(stdout, "  %s %s (+%d/-%d)\n", f.Status, f.Path, f.Additions, f.Deletions)
	}
	msgs := out.Messages
	if tail > 0 && len(msgs) > tail {
		msgs = msgs[len(msgs)-tail:]
	}
	fmt.Fprintf(stdout, "--- Recent Messages (%d) ---\n", len(msgs))
	for _, m := range msgs {
		fmt.Fprintf(stdout, "[%s] %s\n", m.Role, strings.TrimSpace(m.Content))
	}
	return 0
}

func runWorkerSend(cfg workerCLIConfig, args []string, stdout, stderr io.Writer) int {
	sessionID, flagArgs := splitLeadingPositional(args)

	fs := flag.NewFlagSet("worker send", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		prompt   string
		model    string
		permMode string
		asJSON   bool
	)
	fs.StringVar(&prompt, "prompt", "", "Follow-up instruction for the sub-worker")
	fs.StringVar(&model, "model", "", "Optional model override")
	fs.StringVar(&permMode, "permission", "", "Optional permission mode override")
	fs.BoolVar(&asJSON, "json", false, "Print raw JSON response")

	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if sessionID == "" && fs.NArg() > 0 {
		sessionID = fs.Arg(0)
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		fmt.Fprintln(stderr, "error: <sessionId> is required")
		return 2
	}
	if strings.TrimSpace(prompt) == "" {
		fmt.Fprintln(stderr, "error: --prompt is required")
		return 2
	}

	reqBody := map[string]any{
		"prompt":          prompt,
		"model":           model,
		"permissionMode":  permMode,
		"repoId":          cfg.RepoID,
		"parentSessionId": cfg.ParentSessionID,
	}

	status, raw, err := cfg.doJSON(http.MethodPost, "/api/orchestration/workers/"+url.PathEscape(sessionID)+"/send", reqBody)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if status < 200 || status >= 300 {
		fmt.Fprintf(stderr, "error (HTTP %d): %s\n", status, strings.TrimSpace(string(raw)))
		return 1
	}

	if asJSON {
		fmt.Fprintln(stdout, strings.TrimSpace(string(raw)))
		return 0
	}
	fmt.Fprintf(stdout, "Sent follow-up prompt to worker %s.\n", sessionID)
	return 0
}
