package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

func (s *Server) handleStartRun(w http.ResponseWriter, r *http.Request, user SessionUser) {
	var req struct {
		Text               string                      `json:"text"`
		Content            string                      `json:"content"`
		WorkspaceID        string                      `json:"workspace_id"`
		WorkspaceIDCamel   string                      `json:"workspaceId"`
		Domain             string                      `json:"domain"`
		WorkspaceTitle     string                      `json:"workspace_title"`
		CrossWorkspaceRefs []store.WorkspaceSummaryRef `json:"cross_workspace_refs"`
		CrossRefsCamel     []struct {
			WorkspaceID string `json:"workspaceId"`
			Title       string `json:"title"`
			Namespace   string `json:"namespace"`
			Summary     string `json:"summary"`
			Status      string `json:"status"`
		} `json:"crossWorkspaceRefs"`
		Scopes []string `json:"scopes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_JSON", "invalid assistant run request")
		return
	}

	text := firstNonEmpty(req.Text, req.Content)
	if text == "" {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_ARGUMENT", "text is required")
		return
	}
	if mcpclient.ContainsInlineBase64Blob(text) || mcpclient.ContainsInlineBase64Blob(req.CrossWorkspaceRefs) || mcpclient.ContainsInlineBase64Blob(req.CrossRefsCamel) {
		writeError(w, http.StatusBadRequest, "ERR_RAW_MEDIA_BLOB_FORBIDDEN", mcpclient.ErrRawMediaBlobForbidden.Error())
		return
	}

	safeScopes, err := mcpclient.ValidateScopes(req.Scopes)
	if err != nil {
		code := "ERR_INVALID_SCOPE"
		if errors.Is(err, mcpclient.ErrApproveScopeForbidden) {
			code = "ERR_APPROVE_SCOPE_FORBIDDEN"
		}
		writeError(w, http.StatusBadRequest, code, err.Error())
		return
	}

	crossRefs := append([]store.WorkspaceSummaryRef(nil), req.CrossWorkspaceRefs...)
	for _, cr := range req.CrossRefsCamel {
		if strings.TrimSpace(cr.WorkspaceID) == "" {
			continue
		}
		crossRefs = append(crossRefs, store.WorkspaceSummaryRef{
			WorkspaceID: strings.TrimSpace(cr.WorkspaceID),
			Title:       strings.TrimSpace(cr.Title),
			Domain:      strings.TrimSpace(cr.Namespace),
			Status:      strings.TrimSpace(cr.Status),
			Summary:     strings.TrimSpace(cr.Summary),
		})
	}

	wsID := firstNonEmpty(req.WorkspaceID, req.WorkspaceIDCamel)
	hubToken := user.HubToken
	if c, err := r.Cookie(SessionCookieName); err == nil && strings.TrimSpace(c.Value) != "" && s.hubAuth != nil {
		if fresh, ok := s.sessions.EnsureFreshHubToken(r.Context(), c.Value, s.hubAuth, false); ok && strings.TrimSpace(fresh.HubToken) != "" {
			hubToken = fresh.HubToken
		}
	}
	handle, err := s.assistant.StartRun(r.Context(), brain.AskRequest{
		UserID:             user.UserID,
		HubToken:           hubToken,
		WorkspaceID:        wsID,
		Domain:             strings.TrimSpace(req.Domain),
		WorkspaceTitle:     strings.TrimSpace(req.WorkspaceTitle),
		Text:               text,
		CrossWorkspaceRefs: crossRefs,
		Channel:            "web",
		HostLevel:          mcpclient.HostLevelL3Web,
		Scopes:             safeScopes,
	})
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, mcpclient.ErrApproveScopeForbidden) || errors.Is(err, mcpclient.ErrInvalidScope) || errors.Is(err, mcpclient.ErrRawMediaBlobForbidden) {
			status = http.StatusBadRequest
		}
		writeError(w, status, "ERR_START_RUN", err.Error())
		return
	}

	s.recordRunOwner(handle.RunID, user.UserID)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"run_id":       handle.RunID,
		"runId":        handle.RunID,
		"thread_id":    handle.ThreadID,
		"scope_kind":   handle.ScopeKind,
		"workspace_id": handle.WorkspaceID,
	})
}

func (s *Server) recordRunOwner(runID, userID string) {
	now := s.now().UTC()
	s.runOwnersMu.Lock()
	if len(s.runOwners) >= maxRunOwners {
		for k, entry := range s.runOwners {
			if !now.Before(entry.expiresAt) {
				delete(s.runOwners, k)
			}
		}
		if len(s.runOwners) >= maxRunOwners {
			drop := len(s.runOwners) / 4
			for k := range s.runOwners {
				delete(s.runOwners, k)
				drop--
				if drop <= 0 {
					break
				}
			}
		}
	}
	s.runOwners[runID] = runOwnerEntry{
		userID:    userID,
		expiresAt: now.Add(defaultRunOwnerTTL),
	}
	s.runOwnersMu.Unlock()
}

func (s *Server) lookupRunOwner(ctx context.Context, runID string) (string, bool) {
	now := s.now().UTC()
	s.runOwnersMu.RLock()
	entry, ok := s.runOwners[runID]
	s.runOwnersMu.RUnlock()
	if ok && entry.userID != "" && now.Before(entry.expiresAt) {
		return entry.userID, true
	}
	evts, err := s.store.ListStreamEvents(ctx, runID, 0)
	if err != nil || len(evts) == 0 || strings.TrimSpace(evts[0].ThreadID) == "" {
		return "", false
	}
	thread, err := s.store.GetThread(ctx, evts[0].ThreadID)
	if err != nil || thread == nil || strings.TrimSpace(thread.UserID) == "" {
		return "", false
	}
	s.recordRunOwner(runID, thread.UserID)
	return thread.UserID, true
}

func (s *Server) handleStreamRun(w http.ResponseWriter, r *http.Request, user SessionUser) {
	runID := strings.TrimSpace(r.PathValue("id"))
	if runID == "" {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_ARGUMENT", "run id is required")
		return
	}

	// Strict Fail-Closed ownership check: reject unknown runs (404) and cross-user runs (403).
	owner, ok := s.lookupRunOwner(r.Context(), runID)
	if !ok {
		writeError(w, http.StatusNotFound, "ERR_RUN_NOT_FOUND", "assistant run not found")
		return
	}
	if owner != user.UserID {
		writeError(w, http.StatusForbidden, "ERR_FORBIDDEN", "cannot subscribe to another user's assistant run")
		return
	}

	var lastEventID int64
	rawLast := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if rawLast == "" {
		rawLast = strings.TrimSpace(r.URL.Query().Get("last_event_id"))
	}
	if rawLast != "" {
		parsed, err := strconv.ParseInt(rawLast, 10, 64)
		if err != nil || parsed < 0 {
			writeError(w, http.StatusBadRequest, "ERR_INVALID_LAST_EVENT_ID", "Last-Event-ID must be a non-negative integer")
			return
		}
		lastEventID = parsed
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "ERR_STREAMING_UNSUPPORTED", "streaming unsupported by response writer")
		return
	}

	evCh, err := s.assistant.SubscribeRun(r.Context(), runID, lastEventID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "ERR_RUN_NOT_FOUND", "assistant run not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "ERR_SUBSCRIBE_FAILED", err.Error())
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case evt, open := <-evCh:
			if !open {
				return
			}
			payload, err := json.Marshal(evt)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", evt.ID, evt.Type, payload)
			flusher.Flush()
		}
	}
}

func (s *Server) handleGetThreads(w http.ResponseWriter, r *http.Request, user SessionUser) {
	globalThread, err := s.store.GetOrCreateGlobalThread(r.Context(), user.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	messages, err := s.store.ListMessages(r.Context(), globalThread.ID, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	allThreads, err := s.store.ListThreads(r.Context(), user.UserID, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"global_thread": globalThread,
		"messages":      messages,
		"threads":       allThreads,
	})
}

func (s *Server) handleGetWorkspaceThread(w http.ResponseWriter, r *http.Request, user SessionUser) {
	wsID := strings.TrimSpace(r.PathValue("id"))
	if wsID == "" {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_ARGUMENT", "workspace id is required")
		return
	}
	domain := strings.TrimSpace(r.URL.Query().Get("domain"))
	title := strings.TrimSpace(r.URL.Query().Get("title"))

	thread, err := s.store.GetOrCreateWorkspaceThread(r.Context(), user.UserID, wsID, domain, title)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	messages, err := s.store.ListMessages(r.Context(), thread.ID, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"thread":   thread,
		"messages": messages,
	})
}

func (s *Server) handleListInbox(w http.ResponseWriter, r *http.Request, user SessionUser) {
	statusFilter := store.InboxItemStatus(strings.TrimSpace(r.URL.Query().Get("status")))
	items, err := s.store.ListInboxItems(r.Context(), user.UserID, statusFilter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

func (s *Server) handlePatchInbox(w http.ResponseWriter, r *http.Request, user SessionUser) {
	itemID := strings.TrimSpace(r.PathValue("id"))
	if itemID == "" {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_ARGUMENT", "inbox item id is required")
		return
	}
	var req struct {
		Status store.InboxItemStatus `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_JSON", "invalid inbox patch payload")
		return
	}
	switch req.Status {
	case store.InboxStatusUnread, store.InboxStatusRead, store.InboxStatusArchived, store.InboxStatusActed:
	default:
		writeError(w, http.StatusBadRequest, "ERR_INVALID_STATUS", "status must be unread, read, archived, or acted")
		return
	}

	updated, err := s.store.UpdateInboxItemStatus(r.Context(), user.UserID, itemID, req.Status)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "ERR_NOT_FOUND", "inbox item not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}
