package api

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

const maxAvatarBytes = 5 * 1024 * 1024 // 5 MB

var allowedAvatarExts = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".gif":  "image/gif",
}

func resolveAvatarExtAndMime(origName, declaredMime string, data []byte) (string, string, error) {
	if len(data) == 0 {
		return "", "", fmt.Errorf("empty avatar image")
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(origName)))
	cleanMime := strings.ToLower(strings.TrimSpace(strings.Split(declaredMime, ";")[0]))
	sniffed := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))

	if ext == "" {
		if e, ok := mimeToExt[cleanMime]; ok {
			ext = e
		} else if e, ok := mimeToExt[sniffed]; ok {
			ext = e
		}
	}
	canonicalMime, ok := allowedAvatarExts[ext]
	if !ok {
		return "", "", fmt.Errorf("unsupported avatar image type %q (allowed: PNG, JPEG, WebP, GIF)", ext)
	}
	if sniffed != "application/octet-stream" && !strings.HasPrefix(sniffed, "image/") {
		return "", "", fmt.Errorf("file content (%s) is not a valid image", sniffed)
	}
	return ext, canonicalMime, nil
}

func (s *Server) handleUploadAvatar(w http.ResponseWriter, r *http.Request) {
	role := strings.ToLower(strings.TrimSpace(r.PathValue("role")))
	switch role {
	case "lead", "user", "worker":
	default:
		writeError(w, http.StatusBadRequest, "avatar role must be lead, user, or worker")
		return
	}

	var (
		origName     string
		declaredMime string
		data         []byte
	)
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxAvatarBytes+256*1024)
		if err := r.ParseMultipartForm(maxAvatarBytes); err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "avatar image exceeds 5MB limit")
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "missing multipart 'file' field")
			return
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, maxAvatarBytes+1))
		if err != nil {
			writeError(w, http.StatusBadRequest, "failed to read uploaded file")
			return
		}
		if len(raw) > maxAvatarBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "avatar image exceeds 5MB limit")
			return
		}
		origName = header.Filename
		declaredMime = header.Header.Get("Content-Type")
		data = raw
	} else {
		var body struct {
			Name     string `json:"name"`
			MimeType string `json:"mimeType"`
			Data     string `json:"data"`
		}
		if err := decodeJSONLimited(w, r, &body, 8*1024*1024); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		rawStr := strings.TrimSpace(body.Data)
		if idx := strings.Index(rawStr, ","); strings.HasPrefix(rawStr, "data:") && idx > 0 {
			rawStr = rawStr[idx+1:]
		}
		decoded, err := base64.StdEncoding.DecodeString(rawStr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid base64 image data")
			return
		}
		if len(decoded) > maxAvatarBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "avatar image exceeds 5MB limit")
			return
		}
		origName = body.Name
		declaredMime = body.MimeType
		data = decoded
	}

	ext, _, err := resolveAvatarExtAndMime(origName, declaredMime, data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	avatarsDir := s.cfgMgr.AvatarsDir()
	if err := os.MkdirAll(avatarsDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("create avatars dir: %v", err))
		return
	}

	// Clean up previous custom avatar files for this role so portable data stays tidy.
	if entries, err := os.ReadDir(avatarsDir); err == nil {
		prefix := role + "_"
		for _, e := range entries {
			if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
				_ = os.Remove(filepath.Join(avatarsDir, e.Name()))
			}
		}
	}

	filename := fmt.Sprintf("%s_%s%s", role, uuid.NewString()[:8], ext)
	dst, err := safeJoinUnder(avatarsDir, filename)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("write avatar: %v", err))
		return
	}

	urlPath := "/api/avatars/" + filename
	cfg := s.cfgMgr.Get()
	switch role {
	case "lead":
		cfg.LeadAvatar = urlPath
	case "user":
		cfg.UserAvatar = urlPath
	case "worker":
		cfg.WorkerAvatar = urlPath
	}
	updated, err := s.cfgMgr.Update(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.events.Publish("config.updated", updated)
	writeJSON(w, http.StatusOK, map[string]any{
		"role":   role,
		"url":    urlPath,
		"config": updated,
	})
}

func (s *Server) handleServeAvatar(w http.ResponseWriter, r *http.Request) {
	filename := r.PathValue("filename")
	if !isSafePathSegment(filename) {
		writeError(w, http.StatusBadRequest, "invalid avatar filename")
		return
	}
	ext := strings.ToLower(filepath.Ext(filename))
	mimeType, ok := allowedAvatarExts[ext]
	if !ok {
		writeError(w, http.StatusNotFound, "avatar not found")
		return
	}
	fullPath, err := safeJoinUnder(s.cfgMgr.AvatarsDir(), filename)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	data, err := os.ReadFile(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "avatar not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
