package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestBrowserProxyInjectsRuntimeAndStripsFrameBlockers(t *testing.T) {
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/page", http.StatusFound)
		case "/plain":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("X-Frame-Options", "DENY")
			_, _ = io.WriteString(w, "plain-body")
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
			w.Header().Set("Set-Cookie", "sid=secret; Path=/")
			_, _ = io.WriteString(w, `<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="script-src 'self'"><title>Example</title></head><body><a href="/next">next</a></body></html>`)
		}
	}))
	defer target.Close()

	fetch := func(rawURL string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/browser/proxy?url="+url.QueryEscape(rawURL), nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("X-Cove-Token", token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("proxy request: %v", err)
		}
		return resp
	}

	resp := fetch(target.URL + "/redirect")
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, string(body))
	}
	if got := resp.Header.Get("X-Frame-Options"); got != "" {
		t.Fatalf("expected X-Frame-Options stripped, got %q", got)
	}
	if got := resp.Header.Get("Content-Security-Policy"); got != "sandbox allow-scripts" {
		t.Fatalf("expected upstream CSP replaced with sandbox policy, got %q", got)
	}
	if got := len(resp.Header.Values("Set-Cookie")); got != 0 {
		t.Fatalf("expected Set-Cookie stripped, got %d", got)
	}
	text := string(body)
	if !strings.Contains(text, `<base href="`+target.URL+`/page" target="_self">`) {
		t.Fatalf("expected base tag pointing at final redirect URL, got:\n%s", text)
	}
	if !strings.Contains(text, "data-cove-browser-runtime") {
		t.Fatalf("expected injected browser runtime, got:\n%s", text)
	}
	if !strings.Contains(text, "<title>Example</title>") {
		t.Fatalf("expected original document preserved, got:\n%s", text)
	}
	if strings.Contains(strings.ToLower(text), "http-equiv=\"content-security-policy\"") {
		t.Fatalf("expected meta CSP stripped so the runtime can run, got:\n%s", text)
	}

	plainResp := fetch(target.URL + "/plain")
	defer plainResp.Body.Close()
	plainBody, _ := io.ReadAll(plainResp.Body)
	if string(plainBody) != "plain-body" {
		t.Fatalf("expected non-HTML body untouched, got %q", string(plainBody))
	}
	if got := plainResp.Header.Get("X-Frame-Options"); got != "" {
		t.Fatalf("expected frame blocker stripped on non-HTML too, got %q", got)
	}
}

func TestBrowserProxyValidationAndAuth(t *testing.T) {
	ts, token, cleanup := setupTestServer(t)
	defer cleanup()

	// Unauthenticated requests must not reach the proxy.
	resp, err := http.Get(ts.URL + "/api/browser/proxy?url=" + url.QueryEscape("https://example.com"))
	if err != nil {
		t.Fatalf("unauthenticated request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	cases := []string{
		"",
		"javascript:alert(1)",
		"file:///C:/Windows/win.ini",
		"data:text/html,<h1>x</h1>",
	}
	for _, raw := range cases {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/browser/proxy?url="+url.QueryEscape(raw), nil)
		req.Header.Set("X-Cove-Token", token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("bad url %q: %v", raw, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for url %q, got %d", raw, resp.StatusCode)
		}
	}
}
