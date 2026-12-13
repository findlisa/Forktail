package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"forktail/internal/api"
	"forktail/internal/chat"
	"forktail/internal/config"
	"forktail/internal/git"
	"forktail/internal/pty"
	"forktail/internal/store"
)

func TestWorkerCLISubcommands(t *testing.T) {
	dataDir := t.TempDir()
	cfgMgr, err := config.NewManager(dataDir)
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	st, err := store.Open(cfgMgr.DBPath())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	events := api.NewEventHub()
	ptyMgr := pty.NewManager(nil)
	defer ptyMgr.CloseAll()
	chatRun := chat.NewRunner(st, events.Publish)
	defer chatRun.CloseAll()
	gitMgr := git.NewManager(func() string { return cfgMgr.Get().GitPath })

	token, _ := api.GenerateAuthToken()
	srv := api.NewServer(api.Options{
		Version:   "0.3.0-test",
		AuthToken: token,
		Config:    cfgMgr,
		Store:     st,
		Git:       gitMgr,
		PTY:       ptyMgr,
		Chat:      chatRun,
		Events:    events,
	})
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Create a temp git repo
	repoDir := filepath.Join(t.TempDir(), "cli-repo")
	_ = os.MkdirAll(repoDir, 0o755)
	runGit := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = repoDir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "cove@test.local")
	runGit("config", "user.name", "Cove")
	_ = os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# CLI Test\n"), 0o644)
	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	// Register repo and create lead session
	doAPI := func(method, path string, body any) map[string]any {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, ts.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Cove-Token", token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}

	repoRes := doAPI(http.MethodPost, "/api/repos", map[string]any{"rootPath": repoDir})
	repoID := repoRes["repo"].(map[string]any)["id"].(string)
	leadRes := doAPI(http.MethodPost, "/api/repos/"+repoID+"/lead", map[string]any{"adapterId": "shell"})
	leadID := leadRes["session"].(map[string]any)["id"].(string)

	envMap := map[string]string{
		"FORKTAIL_URL":               ts.URL,
		"FORKTAIL_TOKEN":             token,
		"FORKTAIL_REPO_ID":           repoID,
		"FORKTAIL_PARENT_SESSION_ID": leadID,
	}
	getenv := func(k string) string { return envMap[k] }

	// 1. forktail worker start
	var stdout, stderr bytes.Buffer
	code := runWorkerCLI([]string{
		"start",
		"--name", "cli-worker-1",
		"--agent", "shell",
		"--prompt", "Write-Output 'CLI_WORKER_STARTED'",
		"--json",
	}, getenv, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("worker start failed (code=%d): stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	var startResp map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &startResp); err != nil {
		t.Fatalf("parse worker start json: %v (%s)", err, stdout.String())
	}
	workerID := startResp["session"].(map[string]any)["id"].(string)
	wtID := startResp["worktree"].(map[string]any)["id"].(string)

	// Wait briefly for initial shell turn to complete
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if s, err := st.GetSession(context.Background(), workerID); err == nil && s.Status == "idle" {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}

	// 2. forktail worker list
	stdout.Reset()
	stderr.Reset()
	code = runWorkerCLI([]string{"list"}, getenv, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), workerID) || !strings.Contains(stdout.String(), "cli-worker-1") {
		t.Fatalf("worker list unexpected (code=%d): stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	// 3. forktail worker read <sessionId> --tail 1
	stdout.Reset()
	stderr.Reset()
	code = runWorkerCLI([]string{"read", workerID, "--tail", "1"}, getenv, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "CLI_WORKER_STARTED") || !strings.Contains(stdout.String(), "Recent Messages (1)") {
		t.Fatalf("worker read --tail 1 unexpected (code=%d): stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	// 4. forktail worker send <sessionId> --prompt "..."
	stdout.Reset()
	stderr.Reset()
	code = runWorkerCLI([]string{"send", workerID, "--prompt", "Write-Output 'CLI_SEND_OK'"}, getenv, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), workerID) {
		t.Fatalf("worker send unexpected (code=%d): stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	// Wait for send turn to settle before cleaning up
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if s, err := st.GetSession(context.Background(), workerID); err == nil && s.Status == "idle" {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}

	doAPI(http.MethodDelete, "/api/worktrees/"+wtID+"?force=true", nil)
}
