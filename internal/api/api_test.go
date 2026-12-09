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

	"cove/internal/chat"
	"cove/internal/config"
	"cove/internal/git"
	"cove/internal/pty"
	"cove/internal/store"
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
