package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"forktail/internal/chat"
)

// NotificationItem describes an actionable AI attention alert (approval, question, error, or worker completion).
type NotificationItem struct {
	ID           string        `json:"id"`
	Kind         string        `json:"kind"` // permission | question | error | worker_done
	SessionID    string        `json:"sessionId"`
	WorktreeID   string        `json:"worktreeId"`
	RepoID       string        `json:"repoId,omitempty"`
	RepoName     string        `json:"repoName,omitempty"`
	Branch       string        `json:"branch,omitempty"`
	SessionTitle string        `json:"sessionTitle,omitempty"`
	SessionRole  string        `json:"sessionRole,omitempty"`
	MessageID    string        `json:"messageId,omitempty"`
	Summary      string        `json:"summary"`
	Actions      []chat.Action `json:"actions,omitempty"`
	Read         bool          `json:"read"`
	CreatedAt    int64         `json:"createdAt"`
}

type notificationStore struct {
	mu    sync.Mutex
	items []NotificationItem
}

func newNotificationStore() *notificationStore {
	return &notificationStore{items: []NotificationItem{}}
}

func (n *notificationStore) add(item NotificationItem) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if item.ID == "" {
		return
	}
	// Deduplicate by ID or replace any unread item of the same kind on the same session.
	filtered := make([]NotificationItem, 0, len(n.items)+1)
	filtered = append(filtered, item)
	for _, cur := range n.items {
		if cur.ID == item.ID {
			continue
		}
		if cur.SessionID == item.SessionID && !cur.Read && cur.Kind == item.Kind {
			continue
		}
		filtered = append(filtered, cur)
		if len(filtered) >= 60 {
			break
		}
	}
	n.items = filtered
}

func (n *notificationStore) resolveSession(sessionID string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for i := range n.items {
		if n.items[i].SessionID == sessionID && !n.items[i].Read {
			n.items[i].Read = true
		}
	}
}

func (n *notificationStore) markRead(id string) (NotificationItem, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for i := range n.items {
		if n.items[i].ID == id {
			n.items[i].Read = true
			return n.items[i], true
		}
	}
	return NotificationItem{}, false
}

func (n *notificationStore) markAllRead() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for i := range n.items {
		n.items[i].Read = true
	}
}

func (n *notificationStore) list() []NotificationItem {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]NotificationItem, len(n.items))
	copy(out, n.items)
	return out
}

func (s *Server) recordNotificationPayload(eventType string, payload any) {
	if s.notifs == nil {
		return
	}
	switch eventType {
	case "notification.created":
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		var item NotificationItem
		if err := json.Unmarshal(b, &item); err == nil && item.ID != "" {
			s.notifs.add(item)
		}
	case "notification.resolved":
		if m, ok := payload.(map[string]any); ok {
			if sid, ok := m["sessionId"].(string); ok && sid != "" {
				s.notifs.resolveSession(sid)
			}
		}
	case "worker.completed":
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		var p struct {
			SessionID     string `json:"sessionId"`
			WorktreeID    string `json:"worktreeId"`
			RepoID        string `json:"repoId"`
			Title         string `json:"title"`
			Branch        string `json:"branch"`
			Outcome       string `json:"outcome"`
			LatestSummary string `json:"latestSummary"`
		}
		if err := json.Unmarshal(b, &p); err == nil && p.SessionID != "" {
			repoName := ""
			if s.store != nil && p.RepoID != "" {
				if repo, rErr := s.store.GetRepo(context.Background(), p.RepoID); rErr == nil {
					repoName = repo.Name
				}
			}
			kind := "worker_done"
			if p.Outcome == "failed" {
				kind = "error"
			}
			s.notifs.add(NotificationItem{
				ID:           "notif_wd_" + p.SessionID + "_" + time.Now().Format("150405"),
				Kind:         kind,
				SessionID:    p.SessionID,
				WorktreeID:   p.WorktreeID,
				RepoID:       p.RepoID,
				RepoName:     repoName,
				Branch:       p.Branch,
				SessionTitle: p.Title,
				SessionRole:  "worker",
				Summary:      p.LatestSummary,
				Read:         false,
				CreatedAt:    time.Now().UnixMilli(),
			})
		}
	}
}

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	items := s.notifs.list()
	// Also hydrate any DB sessions still in "waiting" status (e.g. after server restart).
	seenSess := make(map[string]bool, len(items))
	for _, it := range items {
		if !it.Read {
			seenSess[it.SessionID] = true
		}
	}
	if sessions, err := s.store.ListSessions(r.Context(), ""); err == nil {
		for _, sess := range sessions {
			if sess.Status != "waiting" || seenSess[sess.ID] {
				continue
			}
			wt, wtErr := s.store.GetWorktree(r.Context(), sess.WorktreeID)
			var repoID, repoName, branch string
			if wtErr == nil {
				repoID = wt.RepoID
				branch = wt.Branch
				if repo, rErr := s.store.GetRepo(r.Context(), wt.RepoID); rErr == nil {
					repoName = repo.Name
				}
			}
			summary := "等待你的确认或回复"
			var actions []chat.Action
			var msgID string
			if msgs, mErr := s.store.ListMessages(r.Context(), sess.ID); mErr == nil {
				for i := len(msgs) - 1; i >= 0; i-- {
					if msgs[i].Role == "assistant" {
						msgID = msgs[i].ID
						if strings.TrimSpace(msgs[i].Content) != "" {
							summary = truncateSummary(msgs[i].Content, 200)
						}
						if msgs[i].ActionsJSON != "" && msgs[i].ActionsJSON != "[]" {
							_ = json.Unmarshal([]byte(msgs[i].ActionsJSON), &actions)
						}
						break
					}
				}
			}
			kind := "question"
			for _, a := range actions {
				if a.Kind == "set_permission_and_reply" {
					kind = "permission"
					break
				}
			}
			hydrated := NotificationItem{
				ID:           "notif_wait_" + sess.ID,
				Kind:         kind,
				SessionID:    sess.ID,
				WorktreeID:   sess.WorktreeID,
				RepoID:       repoID,
				RepoName:     repoName,
				Branch:       branch,
				SessionTitle: sess.Title,
				SessionRole:  sess.Role,
				MessageID:    msgID,
				Summary:      summary,
				Actions:      actions,
				Read:         false,
				CreatedAt:    sess.UpdatedAt,
			}
			s.notifs.add(hydrated)
			items = append([]NotificationItem{hydrated}, items...)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifications": items})
}

func (s *Server) handleReadNotification(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	item, ok := s.notifs.markRead(id)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	// If user manually dismissed a waiting session's alert, clear its waiting indicator back to idle.
	if item.SessionID != "" {
		if sess, err := s.store.GetSession(r.Context(), item.SessionID); err == nil && sess.Status == "waiting" {
			_ = s.store.UpdateSessionStatus(r.Context(), sess.ID, "idle", nil, nil)
			s.events.Publish("session.status", map[string]any{"sessionId": sess.ID, "status": "idle"})
		}
	}
	s.events.Publish("notification.read", map[string]any{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"notification": item})
}

func (s *Server) handleReadAllNotifications(w http.ResponseWriter, r *http.Request) {
	items := s.notifs.list()
	s.notifs.markAllRead()
	for _, it := range items {
		if it.SessionID != "" && !it.Read {
			if sess, err := s.store.GetSession(r.Context(), it.SessionID); err == nil && sess.Status == "waiting" {
				_ = s.store.UpdateSessionStatus(r.Context(), sess.ID, "idle", nil, nil)
				s.events.Publish("session.status", map[string]any{"sessionId": sess.ID, "status": "idle"})
			}
		}
	}
	s.events.Publish("notification.read_all", map[string]any{"ok": true})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
