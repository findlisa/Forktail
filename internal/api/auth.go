package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
)

const sessionCookieName = "cove_session"

// GenerateAuthToken returns a 32-byte cryptographically random hex token.
func GenerateAuthToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Server) validToken(candidate string) bool {
	if s.authToken == "" || candidate == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(s.authToken)) == 1
}

func (s *Server) isAuthenticated(r *http.Request) bool {
	if tok := strings.TrimSpace(r.Header.Get("X-Cove-Token")); tok != "" {
		return s.validToken(tok)
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && c != nil {
		return s.validToken(c.Value)
	}
	return false
}

func (s *Server) isAllowedOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		// Same-origin non-CORS or CLI requests omit Origin.
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := u.Hostname()
	if host == "127.0.0.1" || strings.EqualFold(host, "localhost") || host == "::1" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if !s.isAllowedOrigin(r) {
				writeError(w, http.StatusForbidden, "origin not allowed")
				return
			}
		}
		if !s.isAuthenticated(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	if !s.isAllowedOrigin(r) {
		writeError(w, http.StatusForbidden, "origin not allowed")
		return
	}

	token := strings.TrimSpace(r.Header.Get("X-Cove-Token"))
	if token == "" {
		var body struct {
			Token string `json:"token"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
		token = strings.TrimSpace(body.Token)
	}

	if !s.validToken(token) {
		writeError(w, http.StatusUnauthorized, "invalid auth token")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    s.authToken,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true})
}
