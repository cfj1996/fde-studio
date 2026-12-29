package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/asset"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
)

func (a *App) handleApprovalConfirm(w http.ResponseWriter, r *http.Request) {
	changeID := strings.TrimSpace(r.PathValue("id"))
	if changeID == "" {
		writeAppError(w, http.StatusBadRequest, "INVALID_REQUEST", "change_id is required")
		return
	}

	var body struct {
		ApprovalToken string `json:"approval_token"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
	}
	token := strings.TrimSpace(body.ApprovalToken)
	if token == "" {
		if bearer, err := extractRequestBearer(r); err == nil {
			token = bearer
		}
	}
	if token == "" {
		a.Verifier.Challenge401(w)
		return
	}

	ctx := r.Context()
	if tid, tp := r.Header.Get(pipeline.HeaderHubTraceID), r.Header.Get(pipeline.HeaderTraceparent); tid != "" || tp != "" {
		ctx = pipeline.WithTraceContext(ctx, tid, tp)
	}

	plan, err := a.ApprovalEngine.Confirm(ctx, changeID, token, nil)
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	if plan.Status == approval.StatusManualReview {
		writeAppJSON(w, http.StatusAccepted, plan)
		return
	}
	writeAppJSON(w, http.StatusOK, plan)
}

func (a *App) handleApprovalReject(w http.ResponseWriter, r *http.Request) {
	changeID := strings.TrimSpace(r.PathValue("id"))
	if changeID == "" {
		writeAppError(w, http.StatusBadRequest, "INVALID_REQUEST", "change_id is required")
		return
	}
	plan, err := a.ApprovalEngine.GetPlan(r.Context(), changeID)
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	principal, ok := a.authenticateApprovalViewer(w, r, plan)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
	}
	updated, err := a.ApprovalEngine.Reject(r.Context(), changeID, body.Reason, principal)
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, updated)
}

func (a *App) handleApprovalSnapshot(w http.ResponseWriter, r *http.Request) {
	changeID := strings.TrimSpace(r.PathValue("id"))
	if changeID == "" {
		writeAppError(w, http.StatusBadRequest, "INVALID_REQUEST", "change_id is required")
		return
	}
	plan, err := a.ApprovalEngine.GetPlan(r.Context(), changeID)
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	viewer, ok := a.authenticateApprovalViewer(w, r, plan)
	if !ok {
		return
	}
	snapshot, err := a.ApprovalEngine.GetFrozenSnapshot(r.Context(), changeID, viewer)
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, map[string]any{
		"change_id":           plan.ChangeID,
		"workspace_id":        plan.WorkspaceID,
		"namespace":           plan.Namespace,
		"pack_id":             plan.PackID,
		"pack_version":        plan.PackVersion,
		"surface_id":          plan.SurfaceID,
		"surface_version":     plan.SurfaceVersion,
		"capability_id":       plan.CapabilityID,
		"actor_id":            plan.ActorID,
		"approver_route":      plan.ApproverRoute,
		"status":              plan.Status,
		"business_object_key": plan.BusinessObjectKey,
		"frozen_snapshot":     snapshot,
		"diff":                plan.Diff,
		"read_only":           true,
	})
}

func (a *App) authenticateApprovalViewer(w http.ResponseWriter, r *http.Request, plan *approval.ChangePlan) (*auth.Principal, bool) {
	bearer, err := extractRequestBearer(r)
	if err != nil {
		a.Verifier.Challenge401(w)
		return nil, false
	}
	principal, err := a.Verifier.VerifyMCPToken(r.Context(), bearer)
	if err == nil {
		return principal, true
	}
	if errors.Is(err, auth.ErrApproveScopeForbiddenOnMCP) {
		p2, err2 := a.Verifier.VerifyApprovalToken(r.Context(), bearer, plan.CapabilityID, plan.SiteID, plan.ChangeID)
		if err2 == nil {
			return p2, true
		}
		a.writeApprovalError(w, err2)
		return nil, false
	}
	if errors.Is(err, auth.ErrKillSwitchBlocked) {
		writeAppError(w, http.StatusForbidden, "KILL_SWITCH_BLOCKED", a.Sanitizer.SanitizeError(err))
		return nil, false
	}
	a.Verifier.Challenge401(w)
	return nil, false
}

func (a *App) handleInboxDrafts(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	drafts, err := a.WorkspaceBus.ListByOwner(r.Context(), principal.Sub)
	if err != nil {
		writeAppError(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.Sanitizer.SanitizeError(err))
		return
	}
	if drafts == nil {
		drafts = []workspace.WorkspaceSummary{}
	}
	writeAppJSON(w, http.StatusOK, map[string]any{"drafts": drafts})
}

func (a *App) handleInboxApprovals(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	var routes []string
	if raw := strings.TrimSpace(r.URL.Query().Get("routes")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if p := strings.TrimSpace(part); p != "" {
				routes = append(routes, p)
			}
		}
	}
	pending, err := a.ApprovalEngine.ListPendingForApprover(r.Context(), routes)
	if err != nil {
		writeAppError(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.Sanitizer.SanitizeError(err))
		return
	}
	visible := make([]*approval.ChangePlan, 0, len(pending))
	for _, pl := range pending {
		if _, err := a.ApprovalEngine.GetFrozenSnapshot(r.Context(), pl.ChangeID, principal); err == nil {
			visible = append(visible, pl)
		}
	}
	writeAppJSON(w, http.StatusOK, map[string]any{"approvals": visible})
}

func (a *App) handleInboxHistory(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	history, err := a.ApprovalEngine.ListHistoryByActor(r.Context(), principal.Sub, limit)
	if err != nil {
		writeAppError(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.Sanitizer.SanitizeError(err))
		return
	}
	if history == nil {
		history = []*approval.ChangePlan{}
	}
	writeAppJSON(w, http.StatusOK, map[string]any{"history": history})
}

func (a *App) handleSignedBlobPreview(blobs *asset.InMemoryBlobStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rawKey := strings.TrimLeft(r.PathValue("key"), "/")
		key, err := url.PathUnescape(rawKey)
		if err != nil || strings.TrimSpace(key) == "" {
			writeAppError(w, http.StatusBadRequest, "INVALID_KEY", "invalid object key")
			return
		}
		expUnix, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("exp")), 10, 64)
		if err != nil {
			writeAppError(w, http.StatusForbidden, "INVALID_SIGNATURE", "missing or invalid exp")
			return
		}
		sig := strings.TrimSpace(r.URL.Query().Get("sig"))
		if !blobs.VerifyPreviewSignature(key, expUnix, sig) {
			writeAppError(w, http.StatusForbidden, "INVALID_SIGNATURE", "preview URL signature invalid or expired")
			return
		}
		rc, mimeType, size, err := blobs.Open(r.Context(), key)
		if err != nil {
			writeAppError(w, http.StatusNotFound, "NOT_FOUND", "blob not found")
			return
		}
		defer rc.Close()
		if mimeType != "" {
			w.Header().Set("Content-Type", mimeType)
		}
		if size > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		}
		w.Header().Set("Cache-Control", "private, max-age=60")
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, rc)
	}
}

func (a *App) writeWorkspaceError(w http.ResponseWriter, err error) {
	var conflictErr *workspace.VersionConflictError
	if errors.As(err, &conflictErr) {
		writeAppJSON(w, http.StatusConflict, map[string]any{
			"code":             "VERSION_CONFLICT",
			"error":            conflictErr.Error(),
			"workspace_id":     conflictErr.WorkspaceID,
			"expected_version": conflictErr.ExpectedVersion,
			"current_version":  conflictErr.CurrentVersion,
			"latest":           conflictErr.Latest,
		})
		return
	}
	switch {
	case errors.Is(err, workspace.ErrWorkspaceNotFound):
		writeAppError(w, http.StatusNotFound, "NOT_FOUND", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, workspace.ErrForbiddenOwner), errors.Is(err, workspace.ErrNamespaceViolation):
		writeAppError(w, http.StatusForbidden, "FORBIDDEN", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, workspace.ErrRawMediaBlobForbidden):
		writeAppError(w, http.StatusBadRequest, "RAW_MEDIA_BLOB_FORBIDDEN", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, workspace.ErrArrayIndexPatchForbidden):
		writeAppError(w, http.StatusBadRequest, "ARRAY_INDEX_PATCH_FORBIDDEN", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, workspace.ErrWorkspaceArchived):
		writeAppError(w, http.StatusConflict, "WORKSPACE_ARCHIVED", a.Sanitizer.SanitizeError(err))
	default:
		writeAppError(w, http.StatusBadRequest, "INVALID_REQUEST", a.Sanitizer.SanitizeError(err))
	}
}

func (a *App) writeApprovalError(w http.ResponseWriter, err error) {
	var guardErr *approval.GuardrailBlockedError
	if errors.As(err, &guardErr) {
		writeAppJSON(w, http.StatusBadRequest, map[string]any{
			"code":    "GUARDRAIL_BLOCKED",
			"rule_id": guardErr.RuleID,
			"message": guardErr.Message,
			"error":   a.Sanitizer.SanitizeError(err),
		})
		return
	}
	switch {
	case errors.Is(err, auth.ErrMissingToken),
		errors.Is(err, auth.ErrInvalidToken),
		errors.Is(err, auth.ErrUnsupportedAlgorithm),
		errors.Is(err, auth.ErrInvalidAudience),
		errors.Is(err, auth.ErrTokenRevoked),
		errors.Is(err, auth.ErrInvalidTokenUse):
		writeAppError(w, http.StatusUnauthorized, "UNAUTHORIZED", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, auth.ErrPermissionDenied),
		errors.Is(err, auth.ErrKillSwitchBlocked),
		errors.Is(err, auth.ErrChangeIDMismatch),
		errors.Is(err, auth.ErrSiteMismatch),
		errors.Is(err, auth.ErrMissingApproveScope),
		errors.Is(err, approval.ErrForbidden):
		writeAppError(w, http.StatusForbidden, "FORBIDDEN", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, auth.ErrPermissionProviderFailed):
		writeAppError(w, http.StatusServiceUnavailable, "PERMISSION_PROVIDER_UNAVAILABLE", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrChangePlanNotFound):
		writeAppError(w, http.StatusNotFound, "NOT_FOUND", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrBusinessObjectLocked):
		writeAppError(w, http.StatusConflict, "BUSINESS_OBJECT_LOCKED", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrTokenAlreadyUsed):
		writeAppError(w, http.StatusConflict, "TOKEN_ALREADY_USED", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrAlreadyDispatched),
		errors.Is(err, approval.ErrInvalidStateTransition):
		writeAppError(w, http.StatusConflict, "INVALID_STATE_TRANSITION", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrPlanExpired):
		writeAppError(w, http.StatusGone, "PLAN_EXPIRED", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrInvalidRequest),
		errors.Is(err, approval.ErrMultipleWriteEndpoints),
		errors.Is(err, approval.ErrInvalidWriteEndpoint):
		writeAppError(w, http.StatusBadRequest, "INVALID_REQUEST", a.Sanitizer.SanitizeError(err))
	default:
		writeAppError(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.Sanitizer.SanitizeError(err))
	}
}

func extractRequestBearer(r *http.Request) (string, error) {
	if tok, err := auth.ExtractBearer(r); err == nil {
		return tok, nil
	}
	if qTok := strings.TrimSpace(r.URL.Query().Get("access_token")); qTok != "" {
		return qTok, nil
	}
	return "", auth.ErrMissingToken
}

func httpToWSBaseURL(baseURL string) string {
	switch {
	case strings.HasPrefix(baseURL, "https://"):
		return "wss://" + strings.TrimPrefix(baseURL, "https://")
	case strings.HasPrefix(baseURL, "http://"):
		return "ws://" + strings.TrimPrefix(baseURL, "http://")
	default:
		return baseURL
	}
}

func spaFileServer(dir string) http.Handler {
	cleanDir := filepath.Clean(dir)
	fs := http.FileServer(http.Dir(cleanDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), "/")
		target := filepath.Join(cleanDir, rel)
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}
		indexPath := filepath.Join(cleanDir, "index.html")
		if _, err := os.Stat(indexPath); err == nil {
			http.ServeFile(w, r, indexPath)
			return
		}
		http.NotFound(w, r)
	})
}

func writeAppJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeAppError(w http.ResponseWriter, status int, code, msg string) {
	writeAppJSON(w, status, map[string]any{
		"code":  code,
		"error": msg,
	})
}

func randomHexString(nBytes int) string {
	buf := make([]byte, nBytes)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
