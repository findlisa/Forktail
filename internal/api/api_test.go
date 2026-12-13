package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"forktail/internal/chat"
	"forktail/internal/config"
	"forktail/internal/git"
	"forktail/internal/pty"
	"forktail/internal/store"
)

func setupTestServer(t *testing.T) (*httptest.Server, string, func()) {
	t.Helper()
	dataDir := t.TempDir()
	cfgMgr, err := config.NewManager(dataDir)
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	st, err := store.Open(cfgMgr.DBPath())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	events := NewEventHub()
	ptyMgr := pty.NewManager(func(sessionID, status string, pid *int, exitCode *int) {
		_ = st.UpdateSessionStatus(context.Background(), sessionID, status, pid, exitCode)
		events.Publish("session.status", map[string]any{"sessionId": sessionID, "status": status})
	})
	chatRun := chat.NewRunner(st, events.Publish)
	gitMgr := git.NewManager(func() string { return cfgMgr.Get().GitPath })

	token, err := GenerateAuthToken()
	if err != nil {
		t.Fatalf("GenerateAuthToken: %v", err)
	}
	srv := NewServer(Options{
		Version:   "0.1.0-test",
		AuthToken: token,
		Config:    cfgMgr,
		Store:     st,
		Git:       gitMgr,
		PTY:       ptyMgr,
		Chat:      chatRun,
		Events:    events,
	})

	ts := httptest.NewServer(srv)
	cleanup := func() {
		chatRun.CloseAll()
		ptyMgr.CloseAll()
		ts.Close()
		_ = st.Close()
	}
	return ts, token, cleanup
}

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "testrepo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	run("init")
	run("config", "user.email", "cove@test.local")
	run("config", "user.name", "Cove")
	if err := os.WriteFile(filepath.Join(dir, "main.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "main.txt")
	run("commit", "-m", "init")
	return dir
}

func TestAPIAuthOriginAndEndpoints(t *testing.T) {
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	// 1. /api/health accessible
	resp, err := http.Get(ts.URL + "/api/health")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("health check failed: err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	// 2. Unauthenticated protected endpoint -> 401
	resp, err = http.Get(ts.URL + "/api/repos")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got err=%v status=%d", err, resp.StatusCode)
	}
	resp.Body.Close()

	// 3. Cross-origin POST -> 403
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/session", strings.NewReader(`{"token":"`+token+`"}`))
	req.Header.Set("Origin", "https://evil.example.com")
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign origin, got err=%v status=%d", err, resp.StatusCode)
	}
	resp.Body.Close()

	// 4. Valid auth session sets HttpOnly SameSite=Strict cookie
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/auth/session", strings.NewReader(`{"token":"`+token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("auth session failed: err=%v status=%d", err, resp.StatusCode)
	}
	cookies := resp.Cookies()
	resp.Body.Close()
	if len(cookies) == 0 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected HttpOnly SameSite=Strict cookie, got %+v", cookies)
	}
	authCookie := cookies[0]

	doJSON := func(method, path string, body any) (*http.Response, map[string]any) {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		rq, _ := http.NewRequest(method, ts.URL+path, rdr)
		rq.Header.Set("Content-Type", "application/json")
		rq.AddCookie(authCookie)
		rs, err := http.DefaultClient.Do(rq)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		defer rs.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(rs.Body).Decode(&out)
		return rs, out
	}

	// 5. Add repo & create worktree
	repoDir := initTempGitRepo(t)
	rs, repoOut := doJSON(http.MethodPost, "/api/repos", map[string]any{"rootPath": repoDir})
	if rs.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/repos failed: %d %+v", rs.StatusCode, repoOut)
	}
	repoID := repoOut["repo"].(map[string]any)["id"].(string)

	rs, wtOut := doJSON(http.MethodPost, "/api/worktrees", map[string]any{
		"repoId": repoID,
		"name":   "api-smoke",
	})
	if rs.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/worktrees failed: %d %+v", rs.StatusCode, wtOut)
	}
	wtID := wtOut["worktree"].(map[string]any)["id"].(string)

	// 6. Start a terminal PowerShell session and verify WS output
	rs, sessOut := doJSON(http.MethodPost, "/api/sessions", map[string]any{
		"worktreeId": wtID,
		"adapterId":  "shell",
		"mode":       "terminal",
	})
	if rs.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/sessions failed: %d %+v", rs.StatusCode, sessOut)
	}
	sessID := sessOut["session"].(map[string]any)["id"].(string)

	wsEndpoint := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/sessions/" + sessID
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsEndpoint, &websocket.DialOptions{
		HTTPHeader: http.Header{"X-Cove-Token": []string{token}},
	})
	if err != nil {
		t.Fatalf("WS dial failed: %v", err)
	}
	defer conn.CloseNow()

	// Send echo command into ConPTY
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","data":"Write-Output 'COVE_WS_HELLO'\r"}`))

	var output strings.Builder
	for !strings.Contains(output.String(), "COVE_WS_HELLO") {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("WS read error before marker: %v (got %q)", err, output.String())
		}
		var frame map[string]any
		_ = json.Unmarshal(raw, &frame)
		if d, ok := frame["data"].(string); ok {
			output.WriteString(d)
		}
	}
	_ = conn.Close(websocket.StatusNormalClosure, "done")

	// 7. Stop and remove worktree cleanly
	rs, _ = doJSON(http.MethodDelete, "/api/worktrees/"+wtID+"?force=true", nil)
	if rs.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /api/worktrees failed: %d", rs.StatusCode)
	}
}

func TestAttachmentsAndSessionPermissionPatchAPI(t *testing.T) {
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	doReq := func(method, path string, body []byte, contentType string, authed bool) *http.Response {
		req, err := http.NewRequest(method, ts.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatalf("new req: %v", err)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if authed {
			req.Header.Set("X-Cove-Token", token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp
	}

	// Setup repo + worktree + chat session
	repoDir := initTempGitRepo(t)
	rRepo := doReq(http.MethodPost, "/api/repos", []byte(`{"rootPath":`+mustJSON(repoDir)+`}`), "application/json", true)
	var repoOut map[string]any
	_ = json.NewDecoder(rRepo.Body).Decode(&repoOut)
	rRepo.Body.Close()
	repoID := repoOut["repo"].(map[string]any)["id"].(string)

	rWt := doReq(http.MethodPost, "/api/worktrees", []byte(`{"repoId":"`+repoID+`","name":"att-test"}`), "application/json", true)
	var wtOut map[string]any
	_ = json.NewDecoder(rWt.Body).Decode(&wtOut)
	rWt.Body.Close()
	wtID := wtOut["worktree"].(map[string]any)["id"].(string)

	rSess := doReq(http.MethodPost, "/api/sessions", []byte(`{"worktreeId":"`+wtID+`","adapterId":"shell","mode":"chat","permissionMode":"plan","effort":"high"}`), "application/json", true)
	var sessOut map[string]any
	_ = json.NewDecoder(rSess.Body).Decode(&sessOut)
	rSess.Body.Close()
	if rSess.StatusCode != http.StatusCreated {
		t.Fatalf("create session status=%d body=%+v", rSess.StatusCode, sessOut)
	}
	sessObj := sessOut["session"].(map[string]any)
	sessID := sessObj["id"].(string)
	if sessObj["permissionMode"] != "plan" || sessObj["effort"] != "high" {
		t.Fatalf("expected plan/high on created session, got %+v", sessObj)
	}

	// PATCH permissionMode and effort
	rPatch := doReq(http.MethodPatch, "/api/sessions/"+sessID, []byte(`{"permissionMode":"bypassPermissions","effort":"low"}`), "application/json", true)
	var patchOut map[string]any
	_ = json.NewDecoder(rPatch.Body).Decode(&patchOut)
	rPatch.Body.Close()
	if rPatch.StatusCode != http.StatusOK {
		t.Fatalf("patch session status=%d body=%+v", rPatch.StatusCode, patchOut)
	}
	patched := patchOut["session"].(map[string]any)
	if patched["permissionMode"] != "bypassPermissions" || patched["effort"] != "low" {
		t.Fatalf("unexpected patched session: %+v", patched)
	}

	// 1x1 valid PNG bytes
	pngBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")

	// Upload via multipart/form-data
	var mpBuf bytes.Buffer
	mpWriter := multipart.NewWriter(&mpBuf)
	part, err := mpWriter.CreateFormFile("file", "screen.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(pngBytes)
	_ = mpWriter.Close()

	rUp := doReq(http.MethodPost, "/api/sessions/"+sessID+"/attachments", mpBuf.Bytes(), mpWriter.FormDataContentType(), true)
	var upOut map[string]any
	_ = json.NewDecoder(rUp.Body).Decode(&upOut)
	rUp.Body.Close()
	if rUp.StatusCode != http.StatusCreated {
		t.Fatalf("multipart upload status=%d body=%+v", rUp.StatusCode, upOut)
	}
	att := upOut["attachment"].(map[string]any)
	attURL := att["url"].(string)
	if !strings.HasPrefix(attURL, "/api/attachments/"+sessID+"/") {
		t.Fatalf("unexpected attachment url: %s", attURL)
	}

	// Unauthenticated GET -> 401
	rUnauth := doReq(http.MethodGet, attURL, nil, "", false)
	rUnauth.Body.Close()
	if rUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated attachment fetch, got %d", rUnauth.StatusCode)
	}

	// Authenticated GET -> 200 with exact PNG bytes
	rGet := doReq(http.MethodGet, attURL, nil, "", true)
	gotBytes, _ := io.ReadAll(rGet.Body)
	rGet.Body.Close()
	if rGet.StatusCode != http.StatusOK || !bytes.Equal(gotBytes, pngBytes) {
		t.Fatalf("expected exact PNG bytes (status %d, len %d)", rGet.StatusCode, len(gotBytes))
	}

	// Base64 JSON upload for .txt attachment
	b64Txt := base64.StdEncoding.EncodeToString([]byte("hello attachment"))
	rJsonUp := doReq(http.MethodPost, "/api/sessions/"+sessID+"/attachments", []byte(`{"name":"notes.txt","mimeType":"text/plain","data":"`+b64Txt+`"}`), "application/json", true)
	rJsonUp.Body.Close()
	if rJsonUp.StatusCode != http.StatusCreated {
		t.Fatalf("base64 txt upload failed with status %d", rJsonUp.StatusCode)
	}

	// Reject unsupported extension (.exe)
	rBad := doReq(http.MethodPost, "/api/sessions/"+sessID+"/attachments", []byte(`{"name":"evil.exe","data":"`+b64Txt+`"}`), "application/json", true)
	rBad.Body.Close()
	if rBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for .exe upload, got %d", rBad.StatusCode)
	}

	// Reject path traversal
	rTrav := doReq(http.MethodGet, "/api/attachments/"+sessID+"/..%2Fcove.db", nil, "", true)
	rTrav.Body.Close()
	if rTrav.StatusCode != http.StatusBadRequest && rTrav.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 400/404 for traversal, got %d", rTrav.StatusCode)
	}

	// Cleanup worktree
	rDel := doReq(http.MethodDelete, "/api/worktrees/"+wtID+"?force=true", nil, "", true)
	rDel.Body.Close()
}

func TestListEndpointsSerializeEmptyArraysNotNull(t *testing.T) {
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/session", strings.NewReader(`{"token":"`+token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("auth session failed: err=%v status=%v", err, resp)
	}
	cookies := resp.Cookies()
	resp.Body.Close()

	getBody := func(path string) string {
		r, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, res.StatusCode, string(b))
		}
		return string(b)
	}

	checks := []struct {
		path string
		want string
	}{
		{"/api/repos", `"repos":[]`},
		{"/api/worktrees", `"worktrees":[]`},
		{"/api/sessions", `"sessions":[]`},
	}
	for _, c := range checks {
		body := getBody(c.path)
		if !strings.Contains(body, c.want) {
			t.Errorf("GET %s expected %s, got %s", c.path, c.want, body)
		}
	}

	// Adapters should never serialize null for models or defaultArgs.
	adBody := getBody("/api/adapters")
	if strings.Contains(adBody, `"models":null`) || strings.Contains(adBody, `"defaultArgs":null`) || strings.Contains(adBody, `"env":null`) {
		t.Errorf("GET /api/adapters serialized null slice/map: %s", adBody)
	}
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestWorkspaceFileSearchAndPathTraversalGuard(t *testing.T) {
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	doReq := func(method, path string, body any) (*http.Response, map[string]any) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Cove-Token", token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp, out
	}

	repoDir := initTempGitRepo(t)
	// Seed files including ignored directories and docs
	_ = os.MkdirAll(filepath.Join(repoDir, "docs"), 0o755)
	_ = os.MkdirAll(filepath.Join(repoDir, "src", "components"), 0o755)
	_ = os.MkdirAll(filepath.Join(repoDir, "node_modules", "pkg"), 0o755)
	_ = os.MkdirAll(filepath.Join(repoDir, "dist"), 0o755)
	_ = os.WriteFile(filepath.Join(repoDir, "docs", "DESIGN.md"), []byte("# Design Doc\n\nHello Cove v0.3\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repoDir, "src", "components", "ChatPane.tsx"), []byte("export const ChatPane = () => null;\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repoDir, "node_modules", "pkg", "ignored.js"), []byte("ignored"), 0o644)
	_ = os.WriteFile(filepath.Join(repoDir, "dist", "bundle.js"), []byte("ignored"), 0o644)

	cmd := exec.Command("git", "add", "docs/DESIGN.md", "src/components/ChatPane.tsx")
	cmd.Dir = repoDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v %s", err, string(out))
	}
	cmd = exec.Command("git", "commit", "-m", "add docs and src")
	cmd.Dir = repoDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v %s", err, string(out))
	}

	rs, repoOut := doReq(http.MethodPost, "/api/repos", map[string]any{"rootPath": repoDir})
	if rs.StatusCode != http.StatusCreated {
		t.Fatalf("create repo: %d %+v", rs.StatusCode, repoOut)
	}
	repoID := repoOut["repo"].(map[string]any)["id"].(string)

	// Repo-level file search should find DESIGN.md and skip node_modules/dist
	rs, filesOut := doReq(http.MethodGet, "/api/repos/"+repoID+"/files?q=design", nil)
	if rs.StatusCode != http.StatusOK {
		t.Fatalf("GET repo files: %d %+v", rs.StatusCode, filesOut)
	}
	files := filesOut["files"].([]any)
	if len(files) != 1 || files[0].(map[string]any)["path"] != "docs/DESIGN.md" {
		t.Fatalf("expected docs/DESIGN.md, got %+v", files)
	}

	// Verify node_modules & dist are skipped even on empty query
	rs, allOut := doReq(http.MethodGet, "/api/repos/"+repoID+"/files", nil)
	if rs.StatusCode != http.StatusOK {
		t.Fatalf("GET repo all files: %d", rs.StatusCode)
	}
	for _, rawF := range allOut["files"].([]any) {
		p := rawF.(map[string]any)["path"].(string)
		if strings.HasPrefix(p, "node_modules/") || strings.HasPrefix(p, "dist/") || strings.HasPrefix(p, ".git/") {
			t.Fatalf("expected ignored dir skipped, but got %q", p)
		}
	}

	// Fuzzy match on worktree files
	rs, wtOut := doReq(http.MethodPost, "/api/worktrees", map[string]any{"repoId": repoID, "name": "file-search"})
	if rs.StatusCode != http.StatusCreated {
		t.Fatalf("create worktree: %d %+v", rs.StatusCode, wtOut)
	}
	wtID := wtOut["worktree"].(map[string]any)["id"].(string)

	rs, fuzzyOut := doReq(http.MethodGet, "/api/worktrees/"+wtID+"/files?q=cp.tsx", nil)
	if rs.StatusCode != http.StatusOK {
		t.Fatalf("GET worktree files fuzzy: %d", rs.StatusCode)
	}
	fuzzyFiles := fuzzyOut["files"].([]any)
	if len(fuzzyFiles) == 0 || fuzzyFiles[0].(map[string]any)["path"] != "src/components/ChatPane.tsx" {
		t.Fatalf("expected fuzzy match for ChatPane.tsx, got %+v", fuzzyFiles)
	}

	// Preview file content
	rs, previewOut := doReq(http.MethodGet, "/api/worktrees/"+wtID+"/file?path=docs/DESIGN.md", nil)
	if rs.StatusCode != http.StatusOK {
		t.Fatalf("GET worktree file: %d %+v", rs.StatusCode, previewOut)
	}
	if !strings.Contains(previewOut["content"].(string), "Hello Cove v0.3") {
		t.Fatalf("unexpected file content: %+v", previewOut)
	}

	// Path traversal attempts must be rejected with 400
	for _, bad := range []string{"../secret.txt", `..\..\Windows\win.ini`, "/etc/passwd", `C:\Windows\win.ini`} {
		rs, _ = doReq(http.MethodGet, "/api/worktrees/"+wtID+"/file?path="+bad, nil)
		if rs.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for traversal path %q, got %d", bad, rs.StatusCode)
		}
	}

	// Cleanup
	doReq(http.MethodDelete, "/api/worktrees/"+wtID+"?force=true", nil)
}

func TestLeadAgentContextWindowAndOrchestrationAPI(t *testing.T) {
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	doReq := func(method, path string, body any) (*http.Response, map[string]any) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Cove-Token", token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp, out
	}

	repoDir := initTempGitRepo(t)
	rs, repoOut := doReq(http.MethodPost, "/api/repos", map[string]any{"rootPath": repoDir})
	if rs.StatusCode != http.StatusCreated {
		t.Fatalf("create repo: %d", rs.StatusCode)
	}
	repoID := repoOut["repo"].(map[string]any)["id"].(string)

	// Configure Lead Agent adapter/model via PATCH /api/repos/{id}
	rs, patchRepoOut := doReq(http.MethodPatch, "/api/repos/"+repoID, map[string]any{
		"leadAdapterId": "shell",
		"leadModel":     "",
	})
	if rs.StatusCode != http.StatusOK || patchRepoOut["repo"].(map[string]any)["leadAdapterId"] != "shell" {
		t.Fatalf("PATCH repo lead: %d %+v", rs.StatusCode, patchRepoOut)
	}

	// Ensure Lead Agent session via POST /api/repos/{id}/lead
	rs, leadOut := doReq(http.MethodPost, "/api/repos/"+repoID+"/lead", map[string]any{})
	if rs.StatusCode != http.StatusCreated {
		t.Fatalf("POST lead: %d %+v", rs.StatusCode, leadOut)
	}
	leadSess := leadOut["session"].(map[string]any)
	leadSessID := leadSess["id"].(string)
	if leadSess["role"] != "lead" {
		t.Fatalf("expected role=lead, got %+v", leadSess)
	}
	if leadSess["permissionMode"] != "bypassPermissions" {
		t.Fatalf("expected lead session permissionMode=bypassPermissions, got %+v", leadSess["permissionMode"])
	}

	// Calling POST /api/repos/{id}/lead again should reuse existing lead session (200)
	rs, leadOut2 := doReq(http.MethodPost, "/api/repos/"+repoID+"/lead", map[string]any{})
	if rs.StatusCode != http.StatusOK || leadOut2["session"].(map[string]any)["id"] != leadSessID {
		t.Fatalf("expected idempotent lead session, got %d %+v", rs.StatusCode, leadOut2)
	}

	// PATCH session contextWindow
	rs, cwOut := doReq(http.MethodPatch, "/api/sessions/"+leadSessID, map[string]any{"contextWindow": 200000})
	if rs.StatusCode != http.StatusOK || int(cwOut["session"].(map[string]any)["contextWindow"].(float64)) != 200000 {
		t.Fatalf("PATCH contextWindow: %d %+v", rs.StatusCode, cwOut)
	}

	// Spawn a sub-worker via POST /api/orchestration/workers
	rs, workerOut := doReq(http.MethodPost, "/api/orchestration/workers", map[string]any{
		"repoId":          repoID,
		"parentSessionId": leadSessID,
		"name":            "worker-alpha",
		"adapterId":       "shell",
		"prompt":          "Write-Output 'ALPHA_WORKER_READY'",
	})
	if rs.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/orchestration/workers: %d %+v", rs.StatusCode, workerOut)
	}
	workerSess := workerOut["session"].(map[string]any)
	workerID := workerSess["id"].(string)
	workerWtID := workerOut["worktree"].(map[string]any)["id"].(string)
	if workerSess["parentSessionId"] != leadSessID || workerSess["role"] != "worker" {
		t.Fatalf("unexpected worker session metadata: %+v", workerSess)
	}
	if workerSess["permissionMode"] != "bypassPermissions" {
		t.Fatalf("expected sub-worker permissionMode=bypassPermissions, got %+v", workerSess["permissionMode"])
	}

	// Wait briefly for shell turn to finish
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, readOut := doReq(http.MethodGet, "/api/orchestration/workers/"+workerID, nil)
		s := readOut["session"].(map[string]any)
		if s["status"] == "idle" {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}

	// List sub-workers
	rs, listOut := doReq(http.MethodGet, "/api/orchestration/workers?repoId="+repoID+"&parentSessionId="+leadSessID, nil)
	if rs.StatusCode != http.StatusOK {
		t.Fatalf("GET workers: %d %+v", rs.StatusCode, listOut)
	}
	workers := listOut["workers"].([]any)
	if len(workers) != 1 {
		t.Fatalf("expected 1 worker, got %+v", workers)
	}
	w0 := workers[0].(map[string]any)
	if !strings.Contains(w0["latestSummary"].(string), "ALPHA_WORKER_READY") {
		t.Fatalf("expected worker summary to contain ALPHA_WORKER_READY, got %+v", w0["latestSummary"])
	}

	// Send follow-up instruction to worker
	rs, sendOut := doReq(http.MethodPost, "/api/orchestration/workers/"+workerID+"/send", map[string]any{
		"prompt": "Write-Output 'ALPHA_FOLLOWUP_OK'",
	})
	if rs.StatusCode != http.StatusAccepted {
		t.Fatalf("POST worker send: %d %+v", rs.StatusCode, sendOut)
	}

	// Wait for follow-up to complete and read messages
	deadline = time.Now().Add(10 * time.Second)
	foundFollowup := false
	for time.Now().Before(deadline) {
		_, readOut := doReq(http.MethodGet, "/api/orchestration/workers/"+workerID, nil)
		msgs := readOut["messages"].([]any)
		for _, rawM := range msgs {
			if strings.Contains(rawM.(map[string]any)["content"].(string), "ALPHA_FOLLOWUP_OK") {
				foundFollowup = true
			}
		}
		if foundFollowup && readOut["session"].(map[string]any)["status"] == "idle" {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !foundFollowup {
		t.Fatalf("expected follow-up output ALPHA_FOLLOWUP_OK in worker messages")
	}

	// Cleanup child worktree
	rs, _ = doReq(http.MethodDelete, "/api/worktrees/"+workerWtID+"?force=true", nil)
	if rs.StatusCode != http.StatusOK {
		t.Fatalf("delete worker worktree: %d", rs.StatusCode)
	}
}

func TestAvatarUploadServeAndLeadNameConfig(t *testing.T) {
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/session", strings.NewReader(`{"token":"`+token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("auth session failed: err=%v resp=%v", err, resp)
	}
	authCookie := resp.Cookies()[0]
	resp.Body.Close()

	// 1. Default config should have leadDisplayName="Lead" and built-in avatar presets.
	cfgReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/config", nil)
	cfgReq.AddCookie(authCookie)
	cfgResp, err := http.DefaultClient.Do(cfgReq)
	if err != nil || cfgResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/config failed: err=%v status=%v", err, cfgResp)
	}
	var cfgPayload struct {
		Config config.Config `json:"config"`
	}
	_ = json.NewDecoder(cfgResp.Body).Decode(&cfgPayload)
	cfgResp.Body.Close()
	if cfgPayload.Config.LeadDisplayName != "Lead" || cfgPayload.Config.LeadAvatar == "" || cfgPayload.Config.UserAvatar == "" || cfgPayload.Config.WorkerAvatar == "" {
		t.Fatalf("unexpected default lead name/avatars: %+v", cfgPayload.Config)
	}

	// 2. Upload a minimal 1x1 PNG custom avatar for lead via multipart form.
	png1x1, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	var mbuf bytes.Buffer
	mw := multipart.NewWriter(&mbuf)
	fw, _ := mw.CreateFormFile("file", "my-lead.png")
	_, _ = fw.Write(png1x1)
	_ = mw.Close()

	upReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/avatars/lead", &mbuf)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.AddCookie(authCookie)
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil || upResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/avatars/lead failed: err=%v status=%v", err, upResp)
	}
	var upOut struct {
		URL    string        `json:"url"`
		Config config.Config `json:"config"`
	}
	_ = json.NewDecoder(upResp.Body).Decode(&upOut)
	upResp.Body.Close()
	if !strings.HasPrefix(upOut.URL, "/api/avatars/lead_") || upOut.Config.LeadAvatar != upOut.URL {
		t.Fatalf("unexpected avatar upload response: %+v", upOut)
	}

	// 3. Fetch the served avatar image back.
	getReq, _ := http.NewRequest(http.MethodGet, ts.URL+upOut.URL, nil)
	getReq.AddCookie(authCookie)
	getResp, err := http.DefaultClient.Do(getReq)
	if err != nil || getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s failed: err=%v status=%v", upOut.URL, err, getResp)
	}
	gotBytes, _ := io.ReadAll(getResp.Body)
	getResp.Body.Close()
	if !bytes.Equal(gotBytes, png1x1) {
		t.Fatalf("served avatar bytes mismatch: got %d bytes", len(gotBytes))
	}

	// 4. Reject invalid role.
	badReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/avatars/admin", strings.NewReader(`{}`))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.AddCookie(authCookie)
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil || badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid avatar role, got err=%v status=%v", err, badResp)
	}
	badResp.Body.Close()
}

func TestNotificationsAndFontPresetConfig(t *testing.T) {
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/session", strings.NewReader(`{"token":"`+token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("auth session failed: err=%v resp=%v", err, resp)
	}
	authCookie := resp.Cookies()[0]
	resp.Body.Close()

	// 1. Default config includes fontPreset="modern" and notification preferences.
	getCfg := func() config.Config {
		r, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/config", nil)
		r.AddCookie(authCookie)
		res, err := http.DefaultClient.Do(r)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/config failed: err=%v status=%v", err, res)
		}
		defer res.Body.Close()
		var payload struct {
			Config config.Config `json:"config"`
		}
		_ = json.NewDecoder(res.Body).Decode(&payload)
		return payload.Config
	}

	cfg := getCfg()
	if cfg.FontPreset != "modern" || !cfg.NotifyDesktop || cfg.NotifySound || cfg.NotifyWorkerDone {
		t.Fatalf("unexpected default font/notify config: %+v", cfg)
	}

	// 2. Update fontPreset and notification toggles via PUT /api/config.
	cfg.FontPreset = "clean"
	cfg.NotifySound = true
	cfg.NotifyWorkerDone = true
	cfgBytes, _ := json.Marshal(cfg)
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/config", bytes.NewReader(cfgBytes))
	putReq.Header.Set("Content-Type", "application/json")
	putReq.AddCookie(authCookie)
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/config failed: err=%v status=%v", err, putResp)
	}
	putResp.Body.Close()

	cfg2 := getCfg()
	if cfg2.FontPreset != "clean" || !cfg2.NotifySound || !cfg2.NotifyWorkerDone {
		t.Fatalf("font/notify config did not persist: %+v", cfg2)
	}

	// 3. Notifications endpoint starts empty and supports read / read-all cleanly.
	listNotifs := func() []NotificationItem {
		r, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/notifications", nil)
		r.AddCookie(authCookie)
		res, err := http.DefaultClient.Do(r)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/notifications failed: err=%v status=%v", err, res)
		}
		defer res.Body.Close()
		var out struct {
			Notifications []NotificationItem `json:"notifications"`
		}
		_ = json.NewDecoder(res.Body).Decode(&out)
		return out.Notifications
	}
	if items := listNotifs(); len(items) != 0 {
		t.Fatalf("expected 0 initial notifications, got %+v", items)
	}

	raReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/notifications/read-all", nil)
	raReq.AddCookie(authCookie)
	raResp, err := http.DefaultClient.Do(raReq)
	if err != nil || raResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/notifications/read-all failed: err=%v status=%v", err, raResp)
	}
	raResp.Body.Close()
}

func TestFSListAndWorkspaceCleanupAPI(t *testing.T) {
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/session", strings.NewReader(`{"token":"`+token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("auth session failed: err=%v resp=%v", err, resp)
	}
	authCookie := resp.Cookies()[0]
	resp.Body.Close()

	// 1. Create a temp folder with a .git subfolder and verify GET /api/fs/list marks it isGit=true.
	tmpParent := t.TempDir()
	gitSub := filepath.Join(tmpParent, "alpha-git-repo")
	plainSub := filepath.Join(tmpParent, "plain-dir")
	_ = os.MkdirAll(filepath.Join(gitSub, ".git"), 0o755)
	_ = os.MkdirAll(plainSub, 0o755)

	fsReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/fs/list?path="+strings.ReplaceAll(tmpParent, `\`, `/`), nil)
	fsReq.AddCookie(authCookie)
	fsResp, err := http.DefaultClient.Do(fsReq)
	if err != nil || fsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/fs/list failed: err=%v status=%v", err, fsResp)
	}
	var fsOut struct {
		Entries []DirEntry `json:"entries"`
	}
	_ = json.NewDecoder(fsResp.Body).Decode(&fsOut)
	fsResp.Body.Close()
	if len(fsOut.Entries) != 2 || fsOut.Entries[0].Name != "alpha-git-repo" || !fsOut.Entries[0].IsGit {
		t.Fatalf("expected git repo first with isGit=true, got %+v", fsOut.Entries)
	}

	// 2. Verify drives root listing succeeds on Windows.
	rootReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/fs/list", nil)
	rootReq.AddCookie(authCookie)
	rootResp, err := http.DefaultClient.Do(rootReq)
	if err != nil || rootResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/fs/list (root) failed: err=%v status=%v", err, rootResp)
	}
	rootResp.Body.Close()
}

func TestCleanGeneratedTitleAndSubWorkerFilePreview(t *testing.T) {
	// 1. cleanGeneratedTitle trims markdown, quotes, labels, and punctuation cleanly.
	cases := map[string]string{
		"标题：「修复登录 500 报错」。":   "修复登录 500 报错",
		"**优化侧边栏布局**\n更多说明":   "优化侧边栏布局",
		"`Add OpenCode 2 CLI`": "Add OpenCode 2 CLI",
	}
	for in, want := range cases {
		if got := cleanGeneratedTitle(in); got != want {
			t.Fatalf("cleanGeneratedTitle(%q) = %q, want %q", in, got, want)
		}
	}

	// 2. GET /api/repos/{id}/file resolves files created inside a child sub-worker worktree
	//    (both relative path and absolute path) while still rejecting outside paths.
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/session", strings.NewReader(`{"token":"`+token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("auth session failed: err=%v resp=%v", err, resp)
	}
	authCookie := resp.Cookies()[0]
	resp.Body.Close()

	// Create a real temp git repo and a child worktree.
	repoDir := initTempGitRepo(t)
	addReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/repos", strings.NewReader(`{"rootPath":`+mustJSONStr(repoDir)+`}`))
	addReq.Header.Set("Content-Type", "application/json")
	addReq.AddCookie(authCookie)
	addResp, err := http.DefaultClient.Do(addReq)
	if err != nil || addResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/repos failed: err=%v status=%v", err, addResp)
	}
	var addOut struct {
		Repo store.Repo `json:"repo"`
	}
	_ = json.NewDecoder(addResp.Body).Decode(&addOut)
	addResp.Body.Close()

	wtReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/worktrees", strings.NewReader(`{"repoId":"`+addOut.Repo.ID+`","name":"worker-docs"}`))
	wtReq.Header.Set("Content-Type", "application/json")
	wtReq.AddCookie(authCookie)
	wtResp, err := http.DefaultClient.Do(wtReq)
	if err != nil || wtResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/worktrees failed: err=%v status=%v", err, wtResp)
	}
	var wtOut struct {
		Worktree store.Worktree `json:"worktree"`
	}
	_ = json.NewDecoder(wtResp.Body).Decode(&wtOut)
	wtResp.Body.Close()

	// Write a new file ONLY inside the child worktree (not in main repoDir).
	workerFile := filepath.Join(wtOut.Worktree.Path, "docs", "worker-report.md")
	_ = os.MkdirAll(filepath.Dir(workerFile), 0o755)
	_ = os.WriteFile(workerFile, []byte("# Sub-Worker Report\nHello from child worktree!"), 0o644)

	// 2a. Relative path via /api/repos/{id}/file resolves to child worktree!
	r1, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/repos/"+addOut.Repo.ID+"/file?path=docs/worker-report.md", nil)
	r1.AddCookie(authCookie)
	res1, err := http.DefaultClient.Do(r1)
	if err != nil || res1.StatusCode != http.StatusOK {
		t.Fatalf("GET repo file (relative child worker file) failed: err=%v status=%v", err, res1)
	}
	var fc1 WorkspaceFileContent
	_ = json.NewDecoder(res1.Body).Decode(&fc1)
	res1.Body.Close()
	if !strings.Contains(fc1.Content, "Hello from child worktree!") || fc1.SourceWorktree != "worker-docs" {
		t.Fatalf("unexpected child worktree relative preview: %+v", fc1)
	}

	// 2b. Absolute path inside child worktree also resolves safely!
	r2, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/repos/"+addOut.Repo.ID+"/file?path="+strings.ReplaceAll(workerFile, `\`, `/`), nil)
	r2.AddCookie(authCookie)
	res2, err := http.DefaultClient.Do(r2)
	if err != nil || res2.StatusCode != http.StatusOK {
		t.Fatalf("GET repo file (abs child worker file) failed: err=%v status=%v", err, res2)
	}
	res2.Body.Close()

	// 2c. Arbitrary host file outside repo & worktrees MUST still be rejected.
	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outsideFile, []byte("top-secret"), 0o644)
	r3, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/repos/"+addOut.Repo.ID+"/file?path="+strings.ReplaceAll(outsideFile, `\`, `/`), nil)
	r3.AddCookie(authCookie)
	res3, err := http.DefaultClient.Do(r3)
	if err != nil || res3.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for outside path, got err=%v status=%v", err, res3)
	}
	res3.Body.Close()

	// 2d. Bare filename (e.g. `worker-report.md` or with `#L1-L5` anchor) resolves into nested worktree dir!
	r4, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/repos/"+addOut.Repo.ID+"/file?path=worker-report.md%23L1-L5", nil)
	r4.AddCookie(authCookie)
	res4, err := http.DefaultClient.Do(r4)
	if err != nil || res4.StatusCode != http.StatusOK {
		t.Fatalf("GET repo file (bare filename + anchor) failed: err=%v status=%v", err, res4)
	}
	var fc4 WorkspaceFileContent
	_ = json.NewDecoder(res4.Body).Decode(&fc4)
	res4.Body.Close()
	if fc4.Path != "docs/worker-report.md" || fc4.SourceWorktree != "worker-docs" {
		t.Fatalf("unexpected bare filename preview result: %+v", fc4)
	}

	// 2e. Leading-slash absolute-looking non-existent path like `/etc/passwd` still returns 400.
	r5, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/repos/"+addOut.Repo.ID+"/file?path=/etc/passwd", nil)
	r5.AddCookie(authCookie)
	res5, err := http.DefaultClient.Do(r5)
	if err != nil || res5.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for /etc/passwd, got err=%v status=%v", err, res5)
	}
	res5.Body.Close()
}

func TestV04SkillsCompactMemoryAndDataDirRelocationAPI(t *testing.T) {
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/session", strings.NewReader(`{"token":"`+token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("auth session failed: err=%v resp=%v", err, resp)
	}
	authCookie := resp.Cookies()[0]
	resp.Body.Close()

	// 1. Skills list + custom create + disable + delete
	skReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/skills", nil)
	skReq.AddCookie(authCookie)
	skResp, err := http.DefaultClient.Do(skReq)
	if err != nil || skResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/skills failed: err=%v status=%v", err, skResp)
	}
	var skList struct {
		Skills    []map[string]any `json:"skills"`
		Templates []map[string]any `json:"templates"`
	}
	_ = json.NewDecoder(skResp.Body).Decode(&skList)
	skResp.Body.Close()
	if len(skList.Skills) != 8 {
		t.Fatalf("expected 8 curated builtin skills, got skills=%d", len(skList.Skills))
	}

	// Verify non-Git plain local directory can be added as a project seamlessly.
	plainDir := filepath.Join(t.TempDir(), "plain-notes")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	plainReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/repos", strings.NewReader(`{"rootPath":`+mustJSONStr(plainDir)+`}`))
	plainReq.Header.Set("Content-Type", "application/json")
	plainReq.AddCookie(authCookie)
	plainResp, err := http.DefaultClient.Do(plainReq)
	if err != nil || plainResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/repos (non-git) failed: err=%v status=%v", err, plainResp)
	}
	var plainOut struct {
		Repo store.Repo `json:"repo"`
	}
	_ = json.NewDecoder(plainResp.Body).Decode(&plainOut)
	plainResp.Body.Close()
	if plainOut.Repo.IsGit || plainOut.Repo.DefaultBranch != "" {
		t.Fatalf("expected non-git repo metadata, got %+v", plainOut.Repo)
	}
	brReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/repos/"+plainOut.Repo.ID+"/branches", nil)
	brReq.AddCookie(authCookie)
	brResp, err := http.DefaultClient.Do(brReq)
	if err != nil || brResp.StatusCode != http.StatusOK {
		t.Fatalf("GET branches for non-git repo failed: err=%v status=%v", err, brResp)
	}
	brResp.Body.Close()

	createSkillReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/skills", strings.NewReader(`{"id":"custom-check","content":"---\nname: 自定义检查\ndescription: 测试技能\n---\n\n内容"}`))
	createSkillReq.Header.Set("Content-Type", "application/json")
	createSkillReq.AddCookie(authCookie)
	createSkillResp, err := http.DefaultClient.Do(createSkillReq)
	if err != nil || createSkillResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/skills failed: err=%v status=%v", err, createSkillResp)
	}
	createSkillResp.Body.Close()

	delSkillReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/skills/custom-check", nil)
	delSkillReq.AddCookie(authCookie)
	delSkillResp, err := http.DefaultClient.Do(delSkillReq)
	if err != nil || delSkillResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /api/skills/custom-check failed: err=%v status=%v", err, delSkillResp)
	}
	delSkillResp.Body.Close()

	// 2. Lead session compact + Lead MEMORY.md read/write
	repoDir := initTempGitRepo(t)
	addReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/repos", strings.NewReader(`{"rootPath":`+mustJSONStr(repoDir)+`}`))
	addReq.Header.Set("Content-Type", "application/json")
	addReq.AddCookie(authCookie)
	addResp, err := http.DefaultClient.Do(addReq)
	if err != nil || addResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/repos failed: err=%v status=%v", err, addResp)
	}
	var addOut struct {
		Repo store.Repo `json:"repo"`
	}
	_ = json.NewDecoder(addResp.Body).Decode(&addOut)
	addResp.Body.Close()

	leadReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/repos/"+addOut.Repo.ID+"/lead", nil)
	leadReq.AddCookie(authCookie)
	leadResp, err := http.DefaultClient.Do(leadReq)
	if err != nil || (leadResp.StatusCode != http.StatusOK && leadResp.StatusCode != http.StatusCreated) {
		t.Fatalf("POST /api/repos/{id}/lead failed: err=%v status=%v", err, leadResp)
	}
	var leadOut struct {
		Session store.Session `json:"session"`
	}
	_ = json.NewDecoder(leadResp.Body).Decode(&leadOut)
	leadResp.Body.Close()

	compactReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions/"+leadOut.Session.ID+"/compact", nil)
	compactReq.AddCookie(authCookie)
	compactResp, err := http.DefaultClient.Do(compactReq)
	if err != nil || compactResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/sessions/{id}/compact failed: err=%v status=%v", err, compactResp)
	}
	var compactOut struct {
		Session store.Session `json:"session"`
		Memory  string        `json:"memory"`
	}
	_ = json.NewDecoder(compactResp.Body).Decode(&compactOut)
	compactResp.Body.Close()
	if compactOut.Session.CLISession != "" || compactOut.Session.ContextTokens != 0 || compactOut.Memory == "" {
		t.Fatalf("unexpected compact output: %+v", compactOut)
	}

	putMemReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/repos/"+addOut.Repo.ID+"/lead/memory", strings.NewReader(`{"memory":"# 项目记忆\n- 已完成核心模块"}`))
	putMemReq.Header.Set("Content-Type", "application/json")
	putMemReq.AddCookie(authCookie)
	putMemResp, err := http.DefaultClient.Do(putMemReq)
	if err != nil || putMemResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/repos/{id}/lead/memory failed: err=%v status=%v", err, putMemResp)
	}
	putMemResp.Body.Close()

	getMemReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/repos/"+addOut.Repo.ID+"/lead/memory", nil)
	getMemReq.AddCookie(authCookie)
	getMemResp, err := http.DefaultClient.Do(getMemReq)
	if err != nil || getMemResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/repos/{id}/lead/memory failed: err=%v status=%v", err, getMemResp)
	}
	var memOut struct {
		Memory string `json:"memory"`
	}
	_ = json.NewDecoder(getMemResp.Body).Decode(&memOut)
	getMemResp.Body.Close()
	if !strings.Contains(memOut.Memory, "已完成核心模块") {
		t.Fatalf("unexpected lead memory: %+v", memOut)
	}

	// 2b. Verify sub-worker inherits ALL Lead settings (adapterId, model, contextWindow, effort, permissionMode)
	patchLeadReq, _ := http.NewRequest(http.MethodPatch, ts.URL+"/api/sessions/"+leadOut.Session.ID, strings.NewReader(`{"model":"claude-opus-4-6","contextWindow":1000000,"effort":"high","permissionMode":"acceptEdits"}`))
	patchLeadReq.Header.Set("Content-Type", "application/json")
	patchLeadReq.AddCookie(authCookie)
	patchLeadResp, err := http.DefaultClient.Do(patchLeadReq)
	if err != nil || patchLeadResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH lead session failed: err=%v status=%v", err, patchLeadResp)
	}
	patchLeadResp.Body.Close()

	w1Req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/orchestration/workers", strings.NewReader(`{"repoId":"`+addOut.Repo.ID+`","parentSessionId":"`+leadOut.Session.ID+`","name":"inherit-check"}`))
	w1Req.Header.Set("Content-Type", "application/json")
	w1Req.AddCookie(authCookie)
	w1Resp, err := http.DefaultClient.Do(w1Req)
	if err != nil || w1Resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/orchestration/workers (inherit) failed: err=%v status=%v", err, w1Resp)
	}
	var w1Out struct {
		Session store.Session `json:"session"`
	}
	_ = json.NewDecoder(w1Resp.Body).Decode(&w1Out)
	w1Resp.Body.Close()
	if w1Out.Session.Model != "claude-opus-4-6" || w1Out.Session.ContextWindow != 1000000 || w1Out.Session.Effort != "high" || w1Out.Session.PermissionMode != "acceptEdits" {
		t.Fatalf("expected worker to inherit full Lead settings, got %+v", w1Out.Session)
	}

	// 2c. Verify fixed worker strategy applies configured engine, model, contextWindow, effort & permissionMode
	getCfgReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/config", nil)
	getCfgReq.AddCookie(authCookie)
	getCfgResp, _ := http.DefaultClient.Do(getCfgReq)
	var curCfg struct {
		Config config.Config `json:"config"`
	}
	_ = json.NewDecoder(getCfgResp.Body).Decode(&curCfg)
	getCfgResp.Body.Close()
	curCfg.Config.WorkerModelStrategy = "fixed"
	curCfg.Config.WorkerDefaultAdapterID = "codebuddy"
	curCfg.Config.WorkerDefaultModel = "hy4flash-free"
	curCfg.Config.WorkerDefaultContextWindow = 200000
	curCfg.Config.WorkerDefaultEffort = "low"
	curCfg.Config.WorkerDefaultPermissionMode = "plan"
	cfgJSON, _ := json.Marshal(curCfg.Config)
	putCfgReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/config", bytes.NewReader(cfgJSON))
	putCfgReq.Header.Set("Content-Type", "application/json")
	putCfgReq.AddCookie(authCookie)
	putCfgResp, err := http.DefaultClient.Do(putCfgReq)
	if err != nil || putCfgResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/config (fixed worker) failed: err=%v status=%v", err, putCfgResp)
	}
	putCfgResp.Body.Close()

	w2Req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/orchestration/workers", strings.NewReader(`{"repoId":"`+addOut.Repo.ID+`","name":"fixed-check"}`))
	w2Req.Header.Set("Content-Type", "application/json")
	w2Req.AddCookie(authCookie)
	w2Resp, err := http.DefaultClient.Do(w2Req)
	if err != nil || w2Resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/orchestration/workers (fixed) failed: err=%v status=%v", err, w2Resp)
	}
	var w2Out struct {
		Session store.Session `json:"session"`
	}
	_ = json.NewDecoder(w2Resp.Body).Decode(&w2Out)
	w2Resp.Body.Close()
	if w2Out.Session.AdapterID != "codebuddy" || w2Out.Session.Model != "hy4flash-free" || w2Out.Session.ContextWindow != 200000 || w2Out.Session.Effort != "low" || w2Out.Session.PermissionMode != "plan" {
		t.Fatalf("expected worker to use fixed settings, got %+v", w2Out.Session)
	}

	// 3. Relocate dataDir via POST /api/system/data-dir and verify onboardingCompleted=true & DB persisted.
	newDataDir := filepath.Join(t.TempDir(), "custom-cove-home")
	relocReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/system/data-dir", strings.NewReader(`{"dataDir":`+mustJSONStr(newDataDir)+`,"markOnboarded":true}`))
	relocReq.Header.Set("Content-Type", "application/json")
	relocReq.AddCookie(authCookie)
	relocResp, err := http.DefaultClient.Do(relocReq)
	if err != nil || relocResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/system/data-dir failed: err=%v status=%v", err, relocResp)
	}
	var relocOut struct {
		Config    config.Config `json:"config"`
		DataDir   string        `json:"dataDir"`
		Relocated bool          `json:"relocated"`
	}
	_ = json.NewDecoder(relocResp.Body).Decode(&relocOut)
	relocResp.Body.Close()
	if !relocOut.Relocated || !relocOut.Config.OnboardingCompleted || !strings.EqualFold(filepath.Clean(relocOut.DataDir), filepath.Clean(newDataDir)) {
		t.Fatalf("unexpected relocate response: %+v", relocOut)
	}
	// Verify repo still readable after SQLite relocation!
	reposReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/repos", nil)
	reposReq.AddCookie(authCookie)
	reposResp, err := http.DefaultClient.Do(reposReq)
	if err != nil || reposResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/repos after relocate failed: err=%v status=%v", err, reposResp)
	}
	reposResp.Body.Close()
}

func mustJSONStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestRecallMessageAPI(t *testing.T) {
	ctx := context.Background()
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

	events := NewEventHub()
	ptyMgr := pty.NewManager(nil)
	chatRun := chat.NewRunner(st, events.Publish)
	defer chatRun.CloseAll()
	gitMgr := git.NewManager(func() string { return cfgMgr.Get().GitPath })

	token, _ := GenerateAuthToken()
	srv := NewServer(Options{
		Version:   "0.5.0-test",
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

	// Auth cookie
	authReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/session", strings.NewReader(`{"token":"`+token+`"}`))
	authReq.Header.Set("Content-Type", "application/json")
	authResp, err := http.DefaultClient.Do(authReq)
	if err != nil || authResp.StatusCode != http.StatusOK {
		t.Fatalf("auth failed: err=%v resp=%v", err, authResp)
	}
	authCookie := authResp.Cookies()[0]
	authResp.Body.Close()

	// Seed repo, worktree, session with CLISession + todos, and 2 conversation turns.
	projDir := t.TempDir()
	_ = st.CreateRepo(ctx, store.Repo{ID: "repo_rc", Name: "rc-demo", RootPath: projDir, DefaultBranch: "main"})
	_ = st.CreateWorktree(ctx, store.Worktree{ID: "wt_rc", RepoID: "repo_rc", Name: "main", Branch: "main", Path: projDir})
	_ = st.CreateSession(ctx, store.Session{
		ID:            "sess_rc",
		WorktreeID:    "wt_rc",
		AdapterID:     "claude",
		Title:         "Recall Test",
		Status:        "waiting",
		Mode:          "chat",
		CLISession:    "cli-session-xyz",
		ContextTokens: 9000,
		TodosJSON:     `[{"id":"t1","content":"do x","status":"in_progress"}]`,
	})
	_ = st.CreateMessage(ctx, store.Message{ID: "u1", SessionID: "sess_rc", Role: "user", Content: "第一轮需求", CreatedAt: 1000})
	_ = st.CreateMessage(ctx, store.Message{ID: "a1", SessionID: "sess_rc", Role: "assistant", Content: "第一轮回复", CreatedAt: 1001})
	_ = st.CreateMessage(ctx, store.Message{ID: "u2", SessionID: "sess_rc", Role: "user", Content: "第二轮打错字了", CreatedAt: 2000})
	_ = st.CreateMessage(ctx, store.Message{ID: "a2", SessionID: "sess_rc", Role: "assistant", Content: "第二轮错误回复", CreatedAt: 2001})

	// 1. Recall latest user turn with empty body.
	rc1Req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions/sess_rc/recall", strings.NewReader(`{}`))
	rc1Req.Header.Set("Content-Type", "application/json")
	rc1Req.AddCookie(authCookie)
	rc1Resp, err := http.DefaultClient.Do(rc1Req)
	if err != nil || rc1Resp.StatusCode != http.StatusOK {
		t.Fatalf("recall latest failed: err=%v status=%v", err, rc1Resp)
	}
	var rc1 struct {
		Recalled     store.Message   `json:"recalled"`
		Messages     []store.Message `json:"messages"`
		Session      store.Session   `json:"session"`
		DeletedCount int             `json:"deletedCount"`
	}
	_ = json.NewDecoder(rc1Resp.Body).Decode(&rc1)
	rc1Resp.Body.Close()

	if rc1.Recalled.ID != "u2" || rc1.Recalled.Content != "第二轮打错字了" {
		t.Fatalf("unexpected recalled message: %+v", rc1.Recalled)
	}
	if rc1.DeletedCount != 2 || len(rc1.Messages) != 2 || rc1.Messages[0].ID != "u1" || rc1.Messages[1].ID != "a1" {
		t.Fatalf("unexpected remaining messages: deleted=%d msgs=%+v", rc1.DeletedCount, rc1.Messages)
	}
	if rc1.Session.CLISession != "" || rc1.Session.Status != "idle" {
		t.Fatalf("expected cleared CLISession and idle status, got %+v", rc1.Session)
	}

	// 2. Recall earlier turn by explicit messageId (empties entire session and resets todos/tokens).
	rc2Req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions/sess_rc/recall", strings.NewReader(`{"messageId":"u1"}`))
	rc2Req.Header.Set("Content-Type", "application/json")
	rc2Req.AddCookie(authCookie)
	rc2Resp, err := http.DefaultClient.Do(rc2Req)
	if err != nil || rc2Resp.StatusCode != http.StatusOK {
		t.Fatalf("recall u1 failed: err=%v status=%v", err, rc2Resp)
	}
	var rc2 struct {
		Recalled     store.Message   `json:"recalled"`
		Messages     []store.Message `json:"messages"`
		Session      store.Session   `json:"session"`
		DeletedCount int             `json:"deletedCount"`
	}
	_ = json.NewDecoder(rc2Resp.Body).Decode(&rc2)
	rc2Resp.Body.Close()

	if rc2.Recalled.ID != "u1" || rc2.DeletedCount != 2 || len(rc2.Messages) != 0 {
		t.Fatalf("unexpected rc2 result: %+v", rc2)
	}
	if rc2.Session.ContextTokens != 0 || rc2.Session.TodosJSON != "[]" {
		t.Fatalf("expected reset contextTokens=0 and todosJson=[], got %+v", rc2.Session)
	}

	// 3. Recalling on an empty session returns 404.
	rc3Req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions/sess_rc/recall", strings.NewReader(`{}`))
	rc3Req.Header.Set("Content-Type", "application/json")
	rc3Req.AddCookie(authCookie)
	rc3Resp, err := http.DefaultClient.Do(rc3Req)
	if err != nil {
		t.Fatalf("recall empty request error: %v", err)
	}
	rc3Resp.Body.Close()
	if rc3Resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on empty session recall, got %d", rc3Resp.StatusCode)
	}
}
