package bizsession

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const (
	DefaultSessionCookieName = "fde_agent_session"
	maxRequestBodyBytes      = 2 << 20 // 2 MiB
)

// HandlerConfig wires the /api/v2/agent/* HTTP handler to RuntimeClient, Orchestrator, and caller auth.
type HandlerConfig struct {
	Client            RuntimeClient
	Orchestrator      *Orchestrator
	Timeline          *TimelineService
	Approvals         ApprovalClient
	AuthFunc          func(r *http.Request) (*CallerIdentity, error)
	SessionLookup     func(sessionID string) (*CallerIdentity, bool)
	SessionLookupCtx  func(ctx context.Context, sessionID string) (*CallerIdentity, bool)
	SessionCookieName string
	DefaultHubToken   string
	StrictAuth        bool
}

// Handler serves all /api/v2/agent/* REST endpoints for the Agent Web PWA and Hosted H5.
type Handler struct {
	client           RuntimeClient
	orch             *Orchestrator
	timeline         *TimelineService
	approvals        ApprovalClient
	authFunc         func(r *http.Request) (*CallerIdentity, error)
	sessionLookup    func(sessionID string) (*CallerIdentity, bool)
	sessionLookupCtx func(ctx context.Context, sessionID string) (*CallerIdentity, bool)
	cookieName       string
	defaultHubToken  string
	strictAuth       bool
}

type authedHandlerFunc func(w http.ResponseWriter, r *http.Request, caller CallerIdentity)

// NewHandler constructs a Handler for /api/v2/agent/* routes.
func NewHandler(cfg HandlerConfig) *Handler {
	cookieName := strings.TrimSpace(cfg.SessionCookieName)
	if cookieName == "" {
		cookieName = DefaultSessionCookieName
	}
	orch := cfg.Orchestrator
	if orch == nil && cfg.Client != nil {
		orch = NewOrchestrator(cfg.Client, nil, nil)
	}
	timeline := cfg.Timeline
	if timeline == nil && cfg.Client != nil {
		timeline = NewTimelineService(nil, cfg.Client, nil, nil, nil)
	}
	return &Handler{
		client:           cfg.Client,
		orch:             orch,
		timeline:         timeline,
		approvals:        cfg.Approvals,
		authFunc:         cfg.AuthFunc,
		sessionLookup:    cfg.SessionLookup,
		sessionLookupCtx: cfg.SessionLookupCtx,
		cookieName:       cookieName,
		defaultHubToken:  strings.TrimSpace(cfg.DefaultHubToken),
		strictAuth:       cfg.StrictAuth,
	}
}

// RegisterRoutes mounts all /api/v2/agent/* endpoints onto mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v2/agent/oauth/{packId}/status", h.withCaller(h.handleOAuthStatus))
	mux.HandleFunc("POST /api/v2/agent/oauth/{packId}/start", h.withCaller(h.handleOAuthStart))
	mux.HandleFunc("POST /api/v2/agent/oauth/{packId}/exchange", h.withCaller(h.handleOAuthExchange))
	mux.HandleFunc("POST /api/v2/agent/oauth/{packId}/disconnect", h.withCaller(h.handleOAuthDisconnect))
	mux.HandleFunc("GET /api/v2/agent/packs", h.withCaller(h.handleListPacks))
	mux.HandleFunc("GET /api/v2/agent/packs/{packId}/capabilities", h.withCaller(h.handleCapabilities))
	mux.HandleFunc("POST /api/v2/agent/sessions", h.withCaller(h.handleCreateSession))
	mux.HandleFunc("GET /api/v2/agent/sessions/{sessionId}", h.withCaller(h.handleGetSession))
	mux.HandleFunc("PATCH /api/v2/agent/sessions/{sessionId}/mode", h.withCaller(h.handlePatchMode))
	mux.HandleFunc("POST /api/v2/agent/sessions/{sessionId}/messages", h.withCaller(h.handlePostMessage))
	mux.HandleFunc("PATCH /api/v2/agent/sessions/{sessionId}/draft", h.withCaller(h.handlePatchDraft))
	mux.HandleFunc("POST /api/v2/agent/sessions/{sessionId}/draft/finish", h.withCaller(h.handleFinishDraft))
	mux.HandleFunc("POST /api/v2/agent/sessions/{sessionId}/confirm", h.withCaller(h.handleConfirm))
	mux.HandleFunc("GET /api/v2/agent/sessions/{sessionId}/value-sets/{valueSetId}", h.withCaller(h.handleSessionQueryValueSet))
	mux.HandleFunc("POST /api/v2/agent/sessions/{sessionId}/uploads/{channelId}", h.withCaller(h.handleSessionUploadAsset))

	// Spec 016 & 017: Stateless single-session persistent timeline & distributed SSE runs
	mux.HandleFunc("GET /api/v2/agent/timeline", h.withCaller(h.handleGetTimeline))
	mux.HandleFunc("POST /api/v2/agent/timeline/topic-reset", h.withCaller(h.handleTopicReset))
	mux.HandleFunc("POST /api/v2/agent/timeline/runs", h.withCaller(h.handleStartTimelineRun))
	mux.HandleFunc("GET /api/v2/agent/timeline/runs/{runId}/stream", h.withCaller(h.handleStreamTimelineRun))
	mux.HandleFunc("POST /api/v2/agent/timeline/runs/{runId}/cancel", h.withCaller(h.handleCancelTimelineRun))
	mux.HandleFunc("PATCH /api/v2/agent/timeline/draft", h.withCaller(h.handlePatchTimelineDraft))
	mux.HandleFunc("POST /api/v2/agent/timeline/draft/finish", h.withCaller(h.handleFinishTimelineDraft))
	mux.HandleFunc("POST /api/v2/agent/timeline/draft/confirm", h.withCaller(h.handleConfirmTimelineDraft))
	mux.HandleFunc("POST /api/v2/agent/timeline/draft/discard", h.withCaller(h.handleDiscardTimelineDraft))

	// Spec 016: Multi-actor CAP v1.5 approval & inbox proxy
	mux.HandleFunc("POST /api/v2/agent/approvals", h.withCaller(h.handleStageApproval))
	mux.HandleFunc("GET /api/v2/agent/approvals", h.withCaller(h.handleListApprovals))
	mux.HandleFunc("GET /api/v2/agent/approvals/{approvalId}", h.withCaller(h.handleGetApproval))
	mux.HandleFunc("POST /api/v2/agent/approvals/{approvalId}/approve", h.withCaller(h.handleApprovePlan))
	mux.HandleFunc("POST /api/v2/agent/approvals/{approvalId}/reject", h.withCaller(h.handleRejectPlan))
	mux.HandleFunc("POST /api/v2/agent/approvals/{approvalId}/revise", h.withCaller(h.handleRevisePlan))
	mux.HandleFunc("POST /api/v2/agent/approvals/{approvalId}/reconcile", h.withCaller(h.handleReconcilePlan))
	mux.HandleFunc("POST /api/v2/agent/approvals/{approvalId}/withdraw", h.withCaller(h.handleWithdrawPlan))
	mux.HandleFunc("POST /api/v2/agent/approvals/{approvalId}/resume-after-oauth", h.withCaller(h.handleResumeApprovalAfterOAuth))
}

func (h *Handler) withCaller(next authedHandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, err := h.authenticate(r)
		if err != nil || caller == nil || strings.TrimSpace(caller.UserID) == "" {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		next(w, r, *caller)
	}
}

func (h *Handler) authenticate(r *http.Request) (*CallerIdentity, error) {
	if h.authFunc != nil {
		return h.authFunc(r)
	}
	bearer := extractBearerToken(r.Header.Get("Authorization"))
	if h.sessionLookupCtx != nil || h.sessionLookup != nil {
		if c, err := r.Cookie(h.cookieName); err == nil && strings.TrimSpace(c.Value) != "" {
			sid := strings.TrimSpace(c.Value)
			var (
				caller *CallerIdentity
				ok     bool
			)
			if h.sessionLookupCtx != nil {
				caller, ok = h.sessionLookupCtx(r.Context(), sid)
			} else {
				caller, ok = h.sessionLookup(sid)
			}
			if ok && caller != nil {
				cp := *caller
				if bearer != "" && !h.strictAuth {
					cp.HubToken = bearer
				} else if cp.HubToken == "" {
					if h.strictAuth {
						return nil, ErrUnauthorized
					}
					cp.HubToken = h.defaultHubToken
				}
				return &cp, nil
			}
		}
	}
	if !h.strictAuth && bearer != "" {
		uid := resolveBearerUserID(bearer)
		return &CallerIdentity{UserID: uid, TenantID: "default", HubToken: bearer}, nil
	}
	return nil, ErrUnauthorized
}

func (h *Handler) handleOAuthStatus(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	st, err := h.client.GetOAuthStatus(r.Context(), caller.HubToken, strings.TrimSpace(r.PathValue("packId")))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *Handler) handleOAuthStart(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	var req struct {
		RedirectURI string `json:"redirect_uri"`
	}
	if err := decodeJSON(w, r, &req, true); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	res, err := h.client.StartOAuth(r.Context(), caller.HubToken, strings.TrimSpace(r.PathValue("packId")), req.RedirectURI)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleOAuthExchange(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	var req OAuthExchangeRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	st, err := h.client.ExchangeOAuth(r.Context(), caller.HubToken, strings.TrimSpace(r.PathValue("packId")), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *Handler) handleOAuthDisconnect(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	if err := h.client.DisconnectOAuth(r.Context(), caller.HubToken, strings.TrimSpace(r.PathValue("packId"))); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"disconnected": true})
}

func (h *Handler) handleCapabilities(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	caps, err := h.client.GetCapabilities(r.Context(), caller.HubToken, strings.TrimSpace(r.PathValue("packId")))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, caps)
}

func (h *Handler) handleCreateSession(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	var req struct {
		PackID   string `json:"pack_id"`
		Degraded bool   `json:"degraded"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	st, err := h.orch.CreateSession(r.Context(), caller, req.PackID, req.Degraded)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, st)
}

func (h *Handler) handleGetSession(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	st, err := h.orch.GetSession(r.Context(), caller, strings.TrimSpace(r.PathValue("sessionId")))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *Handler) handlePatchMode(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	var req struct {
		Degraded bool `json:"degraded"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	st, err := h.orch.SetDegradedMode(r.Context(), caller, strings.TrimSpace(r.PathValue("sessionId")), req.Degraded)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *Handler) handlePostMessage(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	var req SendMessageRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	st, err := h.orch.HandleMessage(r.Context(), caller, strings.TrimSpace(r.PathValue("sessionId")), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *Handler) handlePatchDraft(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	var req struct {
		ExpectedRevision int64          `json:"expected_revision"`
		SectionAspect    string         `json:"section_aspect"`
		Values           map[string]any `json:"values"`
		Patches          []DraftPatch   `json:"patches"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	sid := strings.TrimSpace(r.PathValue("sessionId"))
	var (
		st  *BizSessionState
		err error
	)
	if len(req.Patches) > 0 {
		st, err = h.orch.PatchDraftPatches(r.Context(), caller, sid, req.ExpectedRevision, req.Patches)
	} else {
		st, err = h.orch.PatchDraft(r.Context(), caller, sid, req.ExpectedRevision, req.SectionAspect, req.Values)
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *Handler) handleFinishDraft(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	st, err := h.orch.FinishDraft(r.Context(), caller, strings.TrimSpace(r.PathValue("sessionId")))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *Handler) handleConfirm(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	var req struct {
		ConfirmToken string `json:"confirm_token"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	st, err := h.orch.ConfirmExecute(r.Context(), caller, strings.TrimSpace(r.PathValue("sessionId")), req.ConfirmToken)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return fmt.Errorf("read request body: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		if allowEmpty {
			return nil
		}
		return errors.New("request body is required")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("invalid JSON payload: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": msg},
	})
}

func writeDomainError(w http.ResponseWriter, err error) {
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Code != "" {
		writeErr(w, apiErr.Status, apiErr.Code, apiErr.Message)
		return
	}
	msg := err.Error()
	switch {
	case errors.Is(err, ErrOAuthReconnectRequired):
		writeErr(w, http.StatusUnauthorized, "oauth_reconnect_required", msg)
	case errors.Is(err, ErrUnauthorized):
		writeErr(w, http.StatusUnauthorized, "unauthorized", msg)
	case errors.Is(err, ErrDraftRevisionConflict):
		writeErr(w, http.StatusConflict, "draft_revision_conflict", msg)
	case errors.Is(err, ErrSessionConflict):
		writeErr(w, http.StatusConflict, "session_conflict", msg)
	case errors.Is(err, ErrConfirmTokenReplayed):
		writeErr(w, http.StatusConflict, "confirm_token_replayed", msg)
	case errors.Is(err, ErrActiveDraftExists):
		writeErr(w, http.StatusConflict, "active_draft_exists", msg)
	case errors.Is(err, ErrCancelForbiddenDuringCommit):
		writeErr(w, http.StatusConflict, "cancel_forbidden_during_commit", msg)
	case errors.Is(err, ErrForbidden):
		writeErr(w, http.StatusForbidden, "forbidden", msg)
	case errors.Is(err, ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", msg)
	case errors.Is(err, ErrBadRequest):
		writeErr(w, http.StatusBadRequest, "bad_request", msg)
	default:
		writeErr(w, http.StatusBadGateway, "upstream_error", msg)
	}
}

func extractBearerToken(header string) string {
	trimmed := strings.TrimSpace(header)
	if len(trimmed) > 7 && strings.EqualFold(trimmed[:7], "Bearer ") {
		return strings.TrimSpace(trimmed[7:])
	}
	return ""
}

func resolveBearerUserID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return "bearer_" + hex.EncodeToString(sum[:16])
}
