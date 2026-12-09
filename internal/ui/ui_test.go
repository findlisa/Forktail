package ui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandlerExplicitMIMETypesAndSPAFallback(t *testing.T) {
	mockFS := fstest.MapFS{
		"index.html":          {Data: []byte(`<!doctype html><html><body><div id="root"></div></body></html>`)},
		"assets/app.js":       {Data: []byte(`console.log("cove");`)},
		"assets/worker.mjs":   {Data: []byte(`export const x = 1;`)},
		"assets/styles.css":   {Data: []byte(`body { background: #fff; }`)},
		"logo.svg":            {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)},
		"manifest.json":       {Data: []byte(`{"name":"Cove"}`)},
		"assets/runtime.wasm": {Data: []byte{0x00, 0x61, 0x73, 0x6d}},
	}

	handler := HandlerWithFS(mockFS)

	cases := []struct {
		path            string
		wantContentType string
		wantCachePrefix string
	}{
		{"/", "text/html; charset=utf-8", "no-cache"},
		{"/assets/app.js", "application/javascript; charset=utf-8", "public, max-age=31536000"},
		{"/assets/worker.mjs", "application/javascript; charset=utf-8", "public, max-age=31536000"},
		{"/assets/styles.css", "text/css; charset=utf-8", "public, max-age=31536000"},
		{"/logo.svg", "image/svg+xml", "no-cache"},
		{"/manifest.json", "application/json; charset=utf-8", "no-cache"},
		{"/assets/runtime.wasm", "application/wasm", "public, max-age=31536000"},
		{"/workspace/unknown-client-route", "text/html; charset=utf-8", "no-cache"},
	}

	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: expected 200, got %d", tc.path, rec.Code)
			continue
		}
		gotCT := rec.Header().Get("Content-Type")
		if gotCT != tc.wantContentType {
			t.Errorf("GET %s: Content-Type = %q, want %q", tc.path, gotCT, tc.wantContentType)
		}
		gotCC := rec.Header().Get("Cache-Control")
		if !strings.HasPrefix(gotCC, tc.wantCachePrefix) {
			t.Errorf("GET %s: Cache-Control = %q, want prefix %q", tc.path, gotCC, tc.wantCachePrefix)
		}
	}

	// Non-GET/HEAD requests should return 404.
	reqPost := httptest.NewRequest(http.MethodPost, "/assets/app.js", nil)
	recPost := httptest.NewRecorder()
	handler.ServeHTTP(recPost, reqPost)
	if recPost.Code != http.StatusNotFound {
		t.Errorf("POST /assets/app.js: expected 404, got %d", recPost.Code)
	}
}
