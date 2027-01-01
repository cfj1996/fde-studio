package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/automation"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/bizsession"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/channels"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

const (
	SessionCookieName  = "fde_agent_session"
	DefaultSessionTTL  = 12 * time.Hour
	defaultRunOwnerTTL = time.Hour
	maxRunOwners       = 4096
)

type runOwnerEntry struct {
	userID    string
	expiresAt time.Time
}

// ServerConfig configures the agent-web HTTP API & BFF Server.
type ServerConfig struct {
	Store            store.Store
	Assistant        *brain.Assistant
	Scheduler        *automation.Scheduler
	Channels         *channels.Manager
	IMBindings       channels.IMUserBindingStore
	IMBindChallenges channels.IMBindChallengeStore
	IMBindSigner     *channels.BindCodeSigner
	BizSession       *bizsession.Handler
	Sessions         *SessionStore
	HubAuth          *HubAuthClient
	SessionTTL       time.Duration
	SecureCookies    bool
	DisableDevLogin  bool
	StaticDir        string // Optional path to agent-web/web/dist for SPA serving
	Now              func() time.Time
}

// Server exposes the agent-web BFF REST + SSE HTTP API and optional static SPA files.
type Server struct {
	store            store.Store
	assistant        *brain.Assistant
	scheduler        *automation.Scheduler
	channels         *channels.Manager
	imBindings       channels.IMUserBindingStore
	imBindChallenges channels.IMBindChallengeStore
	imBindSigner     *channels.BindCodeSigner
	bizSession       *bizsession.Handler
	sessions         *SessionStore
	hubAuth          *HubAuthClient
	sessionTTL       time.Duration
	secureCookies    bool
	disableDevLogin  bool
	staticDir        string
	now              func() time.Time
	mux              *http.ServeMux

	runOwnersMu sync.RWMutex
	runOwners   map[string]runOwnerEntry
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
	chStore := cfg.IMBindChallenges
	if chStore == nil && cfg.IMBindings != nil {
		chStore = channels.NewMemoryIMBindChallengeStore()
	}
	signer := cfg.IMBindSigner
	if signer == nil && cfg.IMBindings != nil {
		signer = channels.NewBindCodeSigner(nil, channels.DefaultBindChallengeTTL, nowFn)
	}
	s := &Server{
		store:            cfg.Store,
		assistant:        cfg.Assistant,
		scheduler:        cfg.Scheduler,
		channels:         cfg.Channels,
		imBindings:       cfg.IMBindings,
		imBindChallenges: chStore,
		imBindSigner:     signer,
		bizSession:       cfg.BizSession,
		sessions:         sess,
		hubAuth:          cfg.HubAuth,
		sessionTTL:       ttl,
		secureCookies:    cfg.SecureCookies,
		disableDevLogin:  cfg.DisableDevLogin,
		staticDir:        strings.TrimSpace(cfg.StaticDir),
		now:              nowFn,
		mux:              http.NewServeMux(),
		runOwners:        make(map[string]runOwnerEntry),
	}
	s.registerRoutes()
	return s, nil
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)

	// BFF Session Auth (HttpOnly, SameSite=Lax cookie; no OAuth/Hub tokens exposed to JS)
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
	s.mux.HandleFunc("POST /api/v1/channels/bind", s.requireAuth(s.handleBindIMUser))
	s.mux.HandleFunc("POST /api/v1/im/bindings", s.requireAuth(s.handleBindIMUser))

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
	var req loginPayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_JSON", "invalid login payload")
		return
	}
	candidate, authErr := s.resolveLoginUser(r.Context(), req)
	if authErr != nil {
		writeError(w, authErr.Status, authErr.Code, authErr.Message)
		return
	}

	sid, user := s.sessions.Create(candidate)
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
