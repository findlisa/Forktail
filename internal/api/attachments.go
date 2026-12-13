package api

import (
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"forktail/internal/chat"
)

const maxAttachmentBytes = 10 * 1024 * 1024 // 10 MB

var allowedAttachmentExts = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".gif":  "image/gif",
	".txt":  "text/plain; charset=utf-8",
	".md":   "text/markdown; charset=utf-8",
	".json": "application/json; charset=utf-8",
}

var mimeToExt = map[string]string{
	"image/png":        ".png",
	"image/jpeg":       ".jpg",
	"image/jpg":        ".jpg",
	"image/webp":       ".webp",
	"image/gif":        ".gif",
	"text/plain":       ".txt",
	"text/markdown":    ".md",
	"text/x-markdown":  ".md",
	"application/json": ".json",
}

func isSafePathSegment(seg string) bool {
	if seg == "" || seg == "." || seg == ".." {
		return false
	}
	if strings.ContainsAny(seg, `/\:*?"<>|`) {
		return false
	}
	return filepath.Base(seg) == seg
}

func safeJoinUnder(baseDir string, parts ...string) (string, error) {
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	elems := append([]string{absBase}, parts...)
	joined := filepath.Clean(filepath.Join(elems...))
	rel, err := filepath.Rel(absBase, joined)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("path escapes portable data directory")
	}
	return joined, nil
}

func resolveAttachmentExtAndMime(origName, declaredMime string, data []byte) (string, string, error) {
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

	canonicalMime, ok := allowedAttachmentExts[ext]
	if !ok {
		return "", "", fmt.Errorf("unsupported attachment type %q (allowed: PNG, JPEG, WebP, GIF, TXT, MD, JSON)", ext)
	}

	// Verify binary image signatures loosely so disguised files are rejected.
	if strings.HasPrefix(canonicalMime, "image/") {
		if len(data) == 0 {
			return "", "", errors.New("empty image attachment")
		}
		if sniffed != "application/octet-stream" && !strings.HasPrefix(sniffed, "image/") {
			return "", "", fmt.Errorf("file content (%s) does not match image extension %s", sniffed, ext)
		}
	}
	return ext, strings.Split(canonicalMime, ";")[0], nil
}

func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if !isSafePathSegment(sessionID) {
		writeError(w, http.StatusBadRequest, "invalid session id")
		return
	}
	if _, err := s.store.GetSession(r.Context(), sessionID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var (
		origName     string
		declaredMime string
		data         []byte
	)

	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxAttachmentBytes+512*1024)
		if err := r.ParseMultipartForm(maxAttachmentBytes); err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "attachment exceeds 10MB limit")
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "missing multipart 'file' field")
			return
		}
		defer file.Close()

		limited := io.LimitReader(file, maxAttachmentBytes+1)
		raw, err := io.ReadAll(limited)
		if err != nil {
			writeError(w, http.StatusBadRequest, "failed to read uploaded file")
			return
		}
		if len(raw) > maxAttachmentBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "attachment exceeds 10MB limit")
			return
		}
		origName = header.Filename
		declaredMime = header.Header.Get("Content-Type")
		data = raw
	} else {
		// Base64 JSON upload: { "name": "...", "mimeType": "...", "data": "..." }
		// 10MB raw bytes is ~13.34MB base64; allow up to 15MB JSON envelope.
		r.Body = http.MaxBytesReader(w, r.Body, 15*1024*1024)
		var body struct {
			Name     string `json:"name"`
			MimeType string `json:"mimeType"`
			Data     string `json:"data"`
		}
		if err := decodeJSONLimited(w, r, &body, 15*1024*1024); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		rawB64 := strings.TrimSpace(body.Data)
		if rawB64 == "" {
			writeError(w, http.StatusBadRequest, "missing base64 attachment data")
			return
		}
		// Strip optional data URL prefix (e.g. data:image/png;base64,...)
		if strings.HasPrefix(rawB64, "data:") {
			if meta, rest, ok := strings.Cut(rawB64, ","); ok {
				if body.MimeType == "" {
					meta = strings.TrimPrefix(meta, "data:")
					body.MimeType = strings.Split(meta, ";")[0]
				}
				rawB64 = rest
			}
		}
		decoded, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(rawB64)
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid base64 attachment payload")
				return
			}
		}
		if len(decoded) > maxAttachmentBytes {
			writeError(w, http.StatusRequestEntityTooLarge, "attachment exceeds 10MB limit")
			return
		}
		origName = body.Name
		declaredMime = body.MimeType
		data = decoded
	}

	if len(data) == 0 {
		writeError(w, http.StatusBadRequest, "attachment is empty")
		return
	}

	ext, mimeType, err := resolveAttachmentExtAndMime(origName, declaredMime, data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if strings.TrimSpace(origName) == "" {
		origName = "attachment" + ext
	} else {
		origName = filepath.Base(strings.TrimSpace(origName))
	}

	attUUID := uuid.NewString()
	filename := attUUID + ext
	sessionDir, err := safeJoinUnder(s.cfgMgr.AttachmentsDir(), sessionID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	destPath, err := safeJoinUnder(sessionDir, filename)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := os.WriteFile(destPath, data, 0o600); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save attachment: %v", err))
		return
	}

	attType := "file"
	if strings.HasPrefix(mimeType, "image/") {
		attType = "image"
	}
	att := chat.Attachment{
		ID:        "att_" + attUUID[:12],
		Type:      attType,
		SessionID: sessionID,
		Name:      origName,
		Filename:  filename,
		MimeType:  mimeType,
		Size:      int64(len(data)),
		URL:       fmt.Sprintf("/api/attachments/%s/%s", sessionID, filename),
	}
	writeJSON(w, http.StatusCreated, map[string]any{"attachment": att})
}

func (s *Server) handleServeAttachment(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionId")
	filename := r.PathValue("filename")
	if !isSafePathSegment(sessionID) || !isSafePathSegment(filename) {
		writeError(w, http.StatusBadRequest, "invalid attachment path")
		return
	}

	ext := strings.ToLower(filepath.Ext(filename))
	contentType, ok := allowedAttachmentExts[ext]
	if !ok {
		writeError(w, http.StatusNotFound, "attachment not found")
		return
	}

	fullPath, err := safeJoinUnder(s.cfgMgr.AttachmentsDir(), sessionID, filename)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid attachment path")
		return
	}
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		writeError(w, http.StatusNotFound, "attachment not found")
		return
	}

	data, err := os.ReadFile(fullPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read attachment")
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) resolveSessionAttachments(sessionID, workspaceDir string, inputs []chat.Attachment) ([]chat.Attachment, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	if !isSafePathSegment(sessionID) {
		return nil, errors.New("invalid session id")
	}
	out := make([]chat.Attachment, 0, len(inputs))
	for _, in := range inputs {
		if in.Type == "file_ref" {
			refPath := strings.TrimSpace(in.Path)
			if refPath == "" {
				refPath = strings.TrimSpace(in.Name)
			}
			absPath, cleanRel, err := safeResolveWorkspaceFile(workspaceDir, refPath)
			if err != nil {
				return nil, fmt.Errorf("invalid file reference %q: %w", refPath, err)
			}
			info, err := os.Stat(absPath)
			if err != nil || info.IsDir() {
				return nil, fmt.Errorf("referenced file %q not found", cleanRel)
			}
			id := strings.TrimSpace(in.ID)
			if id == "" {
				id = "ref_" + uuid.NewString()[:8]
			}
			out = append(out, chat.Attachment{
				ID:        id,
				Type:      "file_ref",
				SessionID: sessionID,
				Name:      filepath.Base(cleanRel),
				Path:      cleanRel,
				MimeType:  "text/plain",
				Size:      info.Size(),
				LocalPath: absPath,
			})
			continue
		}

		fn := strings.TrimSpace(in.Filename)
		if !isSafePathSegment(fn) {
			return nil, fmt.Errorf("invalid attachment filename %q", in.Filename)
		}
		ext := strings.ToLower(filepath.Ext(fn))
		mimeType, ok := allowedAttachmentExts[ext]
		if !ok {
			return nil, fmt.Errorf("unsupported attachment extension %q", ext)
		}
		absPath, err := safeJoinUnder(s.cfgMgr.AttachmentsDir(), sessionID, fn)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(absPath)
		if err != nil || info.IsDir() {
			return nil, fmt.Errorf("attachment %q not found", fn)
		}
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = fn
		}
		id := strings.TrimSpace(in.ID)
		if id == "" {
			id = "att_" + strings.TrimSuffix(fn, ext)
		}
		cleanMime := strings.Split(mimeType, ";")[0]
		attType := "file"
		if strings.HasPrefix(cleanMime, "image/") {
			attType = "image"
		}
		out = append(out, chat.Attachment{
			ID:        id,
			Type:      attType,
			SessionID: sessionID,
			Name:      filepath.Base(name),
			Filename:  fn,
			MimeType:  cleanMime,
			Size:      info.Size(),
			URL:       fmt.Sprintf("/api/attachments/%s/%s", sessionID, fn),
			LocalPath: absPath,
		})
	}
	return out, nil
}
