package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/automation"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/bizsession"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/channels"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

const (
	SessionCookieName = "fde_agent_session"
	DefaultSessionTTL = 12 * time.Hour
)

// SessionUser represents the authenticated BFF session identity stored strictly server-side.
// Long-lived OAuth tokens are never serialized or exposed to browser JS.
type SessionUser struct {
	UserID      string    `json:"user_id"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	TenantID    string    `json:"tenant_id,omitempty"`
	ExpiresAt   time.Time `json:"-"`
}

// SessionStore maintains server-side opaque session cookies for the Web BFF.
type SessionStore struct {
	mu       sync.RWMutex
	ttl      time.Duration
	now      func() time.Time
	sessions map[string]SessionUser
}

// NewSessionStore creates a concurrency-safe in-memory BFF session store.
func NewSessionStore(ttl time.Duration, now func() time.Time) *SessionStore {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	if now == nil {
		now = time.Now
	}
	return &SessionStore{
		ttl:      ttl,
		now:      now,
		sessions: make(map[string]SessionUser),
	}
}

// Create issues a cryptographically random opaque session ID for user.
func (s *SessionStore) Create(user SessionUser) (string, SessionUser) {
	var b [24]byte
	_, _ = rand.Read(b[:])
	sid := hex.EncodeToString(b[:])
	user.ExpiresAt = s.now().UTC().Add(s.ttl)

	s.mu.Lock()
	s.sessions[sid] = user
	s.mu.Unlock()
	return sid, user
}

// Get retrieves an unexpired session by opaque ID.
func (s *SessionStore) Get(sid string) (SessionUser, bool) {
	if strings.TrimSpace(sid) == "" {
		return SessionUser{}, false
	}
	now := s.now().UTC()
	s.mu.RLock()
	u, ok := s.sessions[sid]
	s.mu.RUnlock()
	if !ok {
		return SessionUser{}, false
	}
	if !now.Before(u.ExpiresAt) {
		s.Delete(sid)
		return SessionUser{}, false
	}
	return u, true
}

// Delete revokes an active session ID.
func (s *SessionStore) Delete(sid string) {
	s.mu.Lock()
	delete(s.sessions, sid)
	s.mu.Unlock()
}

// ServerConfig configures the agent-web HTTP API & BFF Server.
type ServerConfig struct {
	Store         store.Store
	Assistant     *brain.Assistant
	Scheduler     *automation.Scheduler
	Channels      *channels.Manager
	BizSession    *bizsession.Handler
	Sessions      *SessionStore
	SessionTTL    time.Duration
	SecureCookies bool
	StaticDir     string // Optional path to agent-web/web/dist for SPA serving
	Now           func() time.Time
}

// Server exposes the agent-web BFF REST + SSE HTTP API and optional static SPA files.
type Server struct {
	store         store.Store
	assistant     *brain.Assistant
	scheduler     *automation.Scheduler
	channels      *channels.Manager
	bizSession    *bizsession.Handler
	sessions      *SessionStore
	sessionTTL    time.Duration
	secureCookies bool
	staticDir     string
	now           func() time.Time
	mux           *http.ServeMux

	runOwnersMu sync.RWMutex
	runOwners   map[string]string
}

// NewServer constructs an HTTP API Server wired to store, brain, automation, and channels.
func NewServer(cfg ServerConfig) (*Server, error) {
	if cfg.Store == nil {
		return nil, errors.New("httpapi: Store is required")
	}
	if cfg.Assistant == nil {
		return nil, errors.New("httpapi: Assistant is required")
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	ttl := cfg.SessionTTL
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	sess := cfg.Sessions
	if sess == nil {
		sess = NewSessionStore(ttl, nowFn)
	}
	s := &Server{
		store:         cfg.Store,
		assistant:     cfg.Assistant,
		scheduler:     cfg.Scheduler,
		channels:      cfg.Channels,
		bizSession:    cfg.BizSession,
		sessions:      sess,
		sessionTTL:    ttl,
		secureCookies: cfg.SecureCookies,
		staticDir:     strings.TrimSpace(cfg.StaticDir),
		now:           nowFn,
		mux:           http.NewServeMux(),
		runOwners:     make(map[string]string),
	}
	s.registerRoutes()
	return s, nil
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	// Health probe
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)

	// BFF Session Auth (HttpOnly, SameSite=Lax cookie; no OAuth tokens exposed to JS)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	s.mux.HandleFunc("GET /api/v1/me", s.requireAuth(s.handleMe))

	// Assistant detached runs & incremental SSE streaming with Last-Event-ID catch-up
	s.mux.HandleFunc("POST /api/v1/assistant/runs", s.requireAuth(s.handleStartRun))
	s.mux.HandleFunc("POST /api/v1/assistant/messages", s.requireAuth(s.handleStartRun))
	s.mux.HandleFunc("GET /api/v1/assistant/runs/{id}/stream", s.requireAuth(s.handleStreamRun))

	// Threads: single rolling global thread + isolated per-workspace sub-threads
	s.mux.HandleFunc("GET /api/v1/threads", s.requireAuth(s.handleGetThreads))
	s.mux.HandleFunc("GET /api/v1/workspaces/{id}/thread", s.requireAuth(s.handleGetWorkspaceThread))

	// Triage Inbox
	s.mux.HandleFunc("GET /api/v1/inbox", s.requireAuth(s.handleListInbox))
	s.mux.HandleFunc("PATCH /api/v1/inbox/{id}", s.requireAuth(s.handlePatchInbox))

	// Cloud Scheduled Automations (strictly rejecting approve scope with 400)
	s.mux.HandleFunc("GET /api/v1/automations", s.requireAuth(s.handleListAutomations))
	s.mux.HandleFunc("POST /api/v1/automations", s.requireAuth(s.handleCreateAutomation))
	s.mux.HandleFunc("PATCH /api/v1/automations/{id}", s.requireAuth(s.handlePatchAutomation))
	s.mux.HandleFunc("PATCH /api/v1/automations/{id}/status", s.requireAuth(s.handlePatchAutomation))
	s.mux.HandleFunc("POST /api/v1/automations/{id}/run", s.requireAuth(s.handleRunAutomationNow))
	s.mux.HandleFunc("POST /api/v1/automations/{id}/run-now", s.requireAuth(s.handleRunAutomationNow))

	// Two-way IM Long-Connection Channels (strictly wecom_ws | dingtalk_stream | feishu_ws ONLY)
	s.mux.HandleFunc("GET /api/v1/channels", s.requireAuth(s.handleListChannels))
	s.mux.HandleFunc("GET /api/v1/im/channels", s.requireAuth(s.handleListChannels))
	s.mux.HandleFunc("PUT /api/v1/channels", s.requireAuth(s.handleUpsertChannel))
	s.mux.HandleFunc("PUT /api/v1/channels/{id}", s.requireAuth(s.handleUpsertChannel))
	s.mux.HandleFunc("POST /api/v1/channels/test", s.requireAuth(s.handleTestChannel))
	s.mux.HandleFunc("POST /api/v1/channels/{id}/test", s.requireAuth(s.handleTestChannel))
	s.mux.HandleFunc("POST /api/v1/im/channels/{id}/test", s.requireAuth(s.handleTestChannel))

	// Optional BizPack v0.2 session-first & A2UI routes (/api/v2/agent/*)
	if s.bizSession != nil {
		s.bizSession.RegisterRoutes(s.mux)
	}

	// Optional static SPA serving for agent-web/web/dist
	if s.staticDir != "" {
		s.mux.HandleFunc("/", s.handleStaticSPA)
	}
}

type authHandler func(w http.ResponseWriter, r *http.Request, user SessionUser)

func (s *Server) requireAuth(next authHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(SessionCookieName)
		if err != nil || strings.TrimSpace(c.Value) == "" {
			writeError(w, http.StatusUnauthorized, "ERR_UNAUTHORIZED", "authentication required")
			return
		}
		user, ok := s.sessions.Get(c.Value)
		if !ok {
			writeError(w, http.StatusUnauthorized, "ERR_SESSION_EXPIRED", "invalid or expired session")
			return
		}
		next(w, r, user)
	}
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"time":   s.now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID      string `json:"user_id"`
		UserIDCamel string `json:"userId"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		DisplayCam  string `json:"displayName"`
		Role        string `json:"role"`
		TenantID    string `json:"tenant_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_JSON", "invalid login payload")
		return
	}
	userID := firstNonEmpty(req.UserID, req.UserIDCamel, req.Username)
	if userID == "" {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_ARGUMENT", "user_id is required")
		return
	}
	displayName := firstNonEmpty(req.DisplayName, req.DisplayCam, userID)
	role := firstNonEmpty(req.Role, "operator")
	tenantID := firstNonEmpty(req.TenantID, "default")

	sid, user := s.sessions.Create(SessionUser{
		UserID:      userID,
		DisplayName: displayName,
		Role:        role,
		TenantID:    tenantID,
	})

	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secureCookies || r.TLS != nil,
		MaxAge:   int(s.sessionTTL.Seconds()),
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"user": map[string]any{
			"user_id":       user.UserID,
			"display_name":  user.DisplayName,
			"role":          user.Role,
			"tenant_id":     user.TenantID,
			"authenticated": true,
		},
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		s.sessions.Delete(c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secureCookies || r.TLS != nil,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, _ *http.Request, user SessionUser) {
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":       user.UserID,
		"display_name":  user.DisplayName,
		"role":          user.Role,
		"tenant_id":     user.TenantID,
		"authenticated": true,
	})
}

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
	handle, err := s.assistant.StartRun(r.Context(), brain.AskRequest{
		UserID:             user.UserID,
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
	s.runOwnersMu.Lock()
	s.runOwners[runID] = userID
	s.runOwnersMu.Unlock()
}

func (s *Server) lookupRunOwner(ctx context.Context, runID string) (string, bool) {
	s.runOwnersMu.RLock()
	owner, ok := s.runOwners[runID]
	s.runOwnersMu.RUnlock()
	if ok && owner != "" {
		return owner, true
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

	if owner, ok := s.lookupRunOwner(r.Context(), runID); ok && owner != user.UserID {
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

func (s *Server) handleListAutomations(w http.ResponseWriter, r *http.Request, user SessionUser) {
	autos, err := s.store.ListAutomations(r.Context(), user.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	type autoWithRuns struct {
		*store.Automation
		Runs []*store.AutomationRun `json:"runs"`
	}
	out := make([]autoWithRuns, 0, len(autos))
	for _, a := range autos {
		runs, _ := s.store.ListAutomationRuns(r.Context(), a.ID, 10)
		out = append(out, autoWithRuns{
			Automation: a,
			Runs:       runs,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"automations": out,
	})
}

func (s *Server) handleCreateAutomation(w http.ResponseWriter, r *http.Request, user SessionUser) {
	var req struct {
		Name            string              `json:"name"`
		Description     string              `json:"description"`
		CronExpr        string              `json:"cron_expr"`
		CronExprCamel   string              `json:"cronExpression"`
		Timezone        string              `json:"timezone"`
		Domain          string              `json:"domain"`
		Namespace       string              `json:"namespace"`
		Prompt          string              `json:"prompt"`
		CapabilityHint  string              `json:"capability_hint"`
		CapabilityScope string              `json:"capabilityScope"`
		Scopes          []string            `json:"scopes"`
		NotifyChannel   store.IMChannelType `json:"notify_channel"`
		NotifyImChannel store.IMChannelType `json:"notifyImChannel"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_JSON", "invalid automation payload")
		return
	}

	name := strings.TrimSpace(req.Name)
	cronExpr := firstNonEmpty(req.CronExpr, req.CronExprCamel)
	prompt := strings.TrimSpace(req.Prompt)
	if name == "" || cronExpr == "" || prompt == "" {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_ARGUMENT", "name, cron_expr, and prompt are required")
		return
	}

	// Strictly validate Cron expression.
	if _, err := automation.ParseCron(cronExpr); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_CRON", err.Error())
		return
	}

	// Strictly enforce read/stage scope cap — NEVER allow approve on Cloud Automations.
	var requestedScopes []string
	requestedScopes = append(requestedScopes, req.Scopes...)
	if hint := strings.TrimSpace(req.CapabilityHint); hint != "" {
		requestedScopes = append(requestedScopes, hint)
	}
	if capScope := strings.TrimSpace(req.CapabilityScope); capScope != "" {
		requestedScopes = append(requestedScopes, capScope)
	}
	safeScopes, err := mcpclient.ValidateScopes(requestedScopes)
	if err != nil {
		code := "ERR_INVALID_SCOPE"
		if errors.Is(err, mcpclient.ErrApproveScopeForbidden) {
			code = "ERR_AUTOMATION_WRITE_FORBIDDEN"
		}
		writeError(w, http.StatusBadRequest, code, err.Error())
		return
	}

	notifyChan := req.NotifyChannel
	if notifyChan == "" {
		notifyChan = req.NotifyImChannel
	}
	if notifyChan != "" && !store.ValidIMChannelType(notifyChan) {
		writeError(w, http.StatusBadRequest, "ERR_WEBHOOK_BOT_FORBIDDEN", store.ErrInvalidIMChannelType.Error())
		return
	}

	capHint := strings.Join(safeScopes, ",")
	saved, err := s.store.SaveAutomation(r.Context(), &store.Automation{
		UserID:         user.UserID,
		Name:           name,
		Description:    strings.TrimSpace(req.Description),
		CronExpr:       cronExpr,
		Timezone:       firstNonEmpty(req.Timezone, "UTC"),
		Domain:         firstNonEmpty(req.Domain, req.Namespace),
		Prompt:         prompt,
		CapabilityHint: capHint,
		Status:         store.AutomationStatusActive,
		NotifyChannel:  notifyChan,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "ERR_SAVE_AUTOMATION", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (s *Server) handlePatchAutomation(w http.ResponseWriter, r *http.Request, user SessionUser) {
	autoID := strings.TrimSpace(r.PathValue("id"))
	if autoID == "" {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_ARGUMENT", "automation id is required")
		return
	}
	existing, err := s.store.GetAutomation(r.Context(), autoID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "ERR_NOT_FOUND", "automation not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	if existing.UserID != user.UserID {
		writeError(w, http.StatusForbidden, "ERR_FORBIDDEN", "cannot modify another user's automation")
		return
	}

	var req struct {
		Status      store.AutomationStatus `json:"status"`
		PauseReason string                 `json:"pause_reason"`
		Scopes      []string               `json:"scopes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_JSON", "invalid automation patch payload")
		return
	}
	if len(req.Scopes) > 0 {
		if _, err := mcpclient.ValidateScopes(req.Scopes); err != nil {
			writeError(w, http.StatusBadRequest, "ERR_AUTOMATION_WRITE_FORBIDDEN", err.Error())
			return
		}
	}
	if req.Status != store.AutomationStatusActive && req.Status != store.AutomationStatusPaused {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_STATUS", "status must be active or paused")
		return
	}
	if existing.Status == store.AutomationStatusPausedRevoked && req.Status == store.AutomationStatusActive {
		writeError(w, http.StatusConflict, "ERR_USER_REVOKED", "automation was auto-paused due to user revocation")
		return
	}

	updated, err := s.store.UpdateAutomationStatus(r.Context(), autoID, req.Status, strings.TrimSpace(req.PauseReason))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRunAutomationNow(w http.ResponseWriter, r *http.Request, user SessionUser) {
	if s.scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "ERR_SCHEDULER_UNAVAILABLE", "automation scheduler not configured")
		return
	}
	autoID := strings.TrimSpace(r.PathValue("id"))
	existing, err := s.store.GetAutomation(r.Context(), autoID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "ERR_NOT_FOUND", "automation not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	if existing.UserID != user.UserID {
		writeError(w, http.StatusForbidden, "ERR_FORBIDDEN", "cannot run another user's automation")
		return
	}

	timeSlot := fmt.Sprintf("manual:%d", s.now().UTC().UnixNano())
	run, _, evalErr := s.scheduler.EvaluateAutomation(r.Context(), existing, timeSlot)
	updated, _ := s.store.GetAutomation(r.Context(), autoID)
	var inboxItem *store.InboxItem
	if run != nil && run.InboxItemID != "" {
		inboxItem, _ = s.store.GetInboxItem(r.Context(), run.InboxItemID)
	}
	if evalErr != nil && run == nil {
		writeError(w, http.StatusInternalServerError, "ERR_AUTOMATION_RUN", evalErr.Error())
		return
	}
	resp := map[string]any{
		"automation": updated,
		"run":        run,
		"inbox_item": inboxItem,
	}
	if evalErr != nil {
		resp["warning"] = evalErr.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request, _ SessionUser) {
	cfgs, err := s.store.ListIMChannelConfigs(r.Context(), "", false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	redacted := make([]*store.IMChannelConfig, 0, len(cfgs))
	for _, c := range cfgs {
		cp := *c
		if cp.SecretRef != "" {
			cp.SecretRef = "***"
		}
		redacted = append(redacted, &cp)
	}
	var statuses []channels.ChannelStatus
	if s.channels != nil {
		statuses = s.channels.ListStatuses()
	} else {
		statuses = []channels.ChannelStatus{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"channels": redacted,
		"statuses": statuses,
	})
}

func (s *Server) handleUpsertChannel(w http.ResponseWriter, r *http.Request, user SessionUser) {
	var req struct {
		ID          string              `json:"id"`
		TenantID    string              `json:"tenant_id"`
		ChannelType store.IMChannelType `json:"channel_type"`
		TypeCamel   store.IMChannelType `json:"channelType"`
		Name        string              `json:"name"`
		Enabled     bool                `json:"enabled"`
		AppID       string              `json:"app_id"`
		BotID       string              `json:"bot_id"`
		SecretRef   string              `json:"secret_ref"`
		WSEndpoint  string              `json:"ws_endpoint"`
		Options     map[string]any      `json:"options"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_JSON", "invalid channel config payload")
		return
	}

	ct := req.ChannelType
	if ct == "" {
		ct = req.TypeCamel
	}
	// Strictly permit ONLY two-way WebSocket long-connection protocols (wecom_ws, dingtalk_stream, feishu_ws).
	if !store.ValidIMChannelType(ct) {
		writeError(w, http.StatusBadRequest, "ERR_WEBHOOK_BOT_FORBIDDEN", channels.ErrUnsupportedChannelType.Error())
		return
	}

	id := firstNonEmpty(r.PathValue("id"), req.ID)
	appID := firstNonEmpty(req.AppID, req.BotID)
	cfg := &store.IMChannelConfig{
		ID:          id,
		TenantID:    firstNonEmpty(req.TenantID, user.TenantID, "default"),
		ChannelType: ct,
		Name:        firstNonEmpty(req.Name, string(ct)),
		Enabled:     req.Enabled,
		AppID:       appID,
		BotID:       strings.TrimSpace(req.BotID),
		SecretRef:   strings.TrimSpace(req.SecretRef),
		WSEndpoint:  strings.TrimSpace(req.WSEndpoint),
		Options:     req.Options,
	}

	var (
		saved  *store.IMChannelConfig
		status channels.ChannelStatus
		err    error
	)
	if s.channels != nil {
		saved, status, err = s.channels.UpsertChannel(r.Context(), cfg)
	} else {
		saved, err = s.store.SaveIMChannelConfig(r.Context(), cfg)
		if err == nil && saved != nil {
			status = channels.ChannelStatus{
				ChannelID:   saved.ID,
				ChannelType: saved.ChannelType,
				State:       channels.StateDisconnected,
			}
		}
	}
	if err != nil {
		code := http.StatusInternalServerError
		errCode := "ERR_UPSERT_CHANNEL"
		if errors.Is(err, store.ErrInvalidIMChannelType) {
			code = http.StatusBadRequest
			errCode = "ERR_WEBHOOK_BOT_FORBIDDEN"
		} else if errors.Is(err, store.ErrInvalidArgument) || errors.Is(err, channels.ErrInvalidChannelConfig) {
			code = http.StatusBadRequest
			errCode = "ERR_INVALID_ARGUMENT"
		}
		writeError(w, code, errCode, err.Error())
		return
	}

	redacted := *saved
	if redacted.SecretRef != "" {
		redacted.SecretRef = "***"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"channel": &redacted,
		"status":  status,
	})
}

func (s *Server) handleTestChannel(w http.ResponseWriter, r *http.Request, user SessionUser) {
	if s.channels == nil {
		writeError(w, http.StatusServiceUnavailable, "ERR_CHANNELS_UNAVAILABLE", "channels manager not configured")
		return
	}
	var req struct {
		ChannelID   string              `json:"channel_id"`
		ChannelType store.IMChannelType `json:"channel_type"`
		TypeCamel   store.IMChannelType `json:"channelType"`
		Mode        string              `json:"mode"`
		Text        string              `json:"text"`
		WorkspaceID string              `json:"workspace_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_JSON", "invalid channel test payload")
		return
	}

	pathID := strings.TrimSpace(r.PathValue("id"))
	ct := req.ChannelType
	if ct == "" {
		ct = req.TypeCamel
	}
	if ct == "" && pathID != "" {
		// Allow path parameter to be either a channel_id or a channel_type.
		if cfg, err := s.store.GetIMChannelConfig(r.Context(), pathID); err == nil {
			ct = cfg.ChannelType
		} else {
			ct = store.IMChannelType(pathID)
		}
	}
	if !store.ValidIMChannelType(ct) {
		writeError(w, http.StatusBadRequest, "ERR_WEBHOOK_BOT_FORBIDDEN", channels.ErrUnsupportedChannelType.Error())
		return
	}

	res, err := s.channels.SendTestMessage(r.Context(), channels.TestMessageRequest{
		ChannelID:   firstNonEmpty(req.ChannelID, pathID),
		ChannelType: ct,
		UserID:      user.UserID,
		Mode:        req.Mode,
		Text:        req.Text,
		WorkspaceID: req.WorkspaceID,
	})
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, store.ErrInvalidIMChannelType) || errors.Is(err, channels.ErrInvalidChannelConfig) {
			status = http.StatusBadRequest
		}
		writeError(w, status, "ERR_CHANNEL_TEST", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleStaticSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "ERR_NOT_FOUND", "API endpoint not found")
		return
	}
	cleanPath := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
	if cleanPath == "." {
		cleanPath = "index.html"
	}
	fullPath := filepath.Join(s.staticDir, cleanPath)
	// Prevent path traversal outside StaticDir.
	absBase, err1 := filepath.Abs(s.staticDir)
	absTarget, err2 := filepath.Abs(fullPath)
	if err1 != nil || err2 != nil || (!strings.HasPrefix(absTarget, absBase+string(filepath.Separator)) && absTarget != absBase) {
		http.NotFound(w, r)
		return
	}

	if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
		http.ServeFile(w, r, fullPath)
		return
	}
	indexPath := filepath.Join(s.staticDir, "index.html")
	if _, err := os.Stat(indexPath); err == nil {
		http.ServeFile(w, r, indexPath)
		return
	}
	http.NotFound(w, r)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": msg,
		},
	})
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
