package bizruntime

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

const (
	maxControlJSONBytes  = 1 << 20 // 1 MiB
	maxMultipartOverhead = 1 << 20 // 1 MiB headroom for multipart framing
)

var (
	rolesPackUpload  = []control.AdminRole{control.RolePlatformAdmin, control.RoleOperator, control.RolePackSubmitter}
	rolesPackRead    = []control.AdminRole{control.RolePlatformAdmin, control.RoleOperator, control.RoleAuditor, control.RolePackSubmitter}
	rolesAdminMutate = []control.AdminRole{control.RolePlatformAdmin, control.RoleOperator}
	rolesAdminRead   = []control.AdminRole{control.RolePlatformAdmin, control.RoleOperator, control.RoleAuditor}
)

// ControlHandler serves the /control/v2/bizruntime/* HTTP control-plane endpoints.
type ControlHandler struct {
	packs          *PackService
	oauth          *OAuthService
	releases       *ReleaseService
	stores         *Stores
	auth           control.AdminAuthenticator
	strictProdSSRF bool
	now            func() time.Time
}

type controlAuthedFunc func(w http.ResponseWriter, r *http.Request, tenantID, actor string)

// NewControlHandler constructs a ControlHandler wired to BizPack services, stores, and admin auth.
func NewControlHandler(packs *PackService, oauth *OAuthService, stores *Stores, auth control.AdminAuthenticator) *ControlHandler {
	var relSvc *ReleaseService
	if stores != nil && stores.MultiEnv != nil && packs != nil {
		var cipher *security.EnvelopeCipher
		if oauth != nil {
			cipher = oauth.cipher
		}
		relSvc = NewReleaseService(stores, packs, cipher, true, nil)
	}
	return &ControlHandler{
		packs:    packs,
		oauth:    oauth,
		releases: relSvc,
		stores:   stores,
		auth:     auth,
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// SetReleaseService overrides the ReleaseService (e.g., to disable allowPrivateNonProd in prod).
func (h *ControlHandler) SetReleaseService(rel *ReleaseService) { h.releases = rel }

// SetStrictProdSSRF forbids tenant-controlled allow_private_net even on legacy /env endpoints.
func (h *ControlHandler) SetStrictProdSSRF(strict bool) { h.strictProdSSRF = strict }

// RegisterRoutes mounts all 13 /control/v2/bizruntime/* endpoints onto mux.
func (h *ControlHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.Handle("GET /control/v2/bizruntime/packs", h.withRoles(rolesPackRead, h.handleListPacks))
	mux.Handle("POST /control/v2/bizruntime/packs/upload", h.withRoles(rolesPackUpload, h.handleUploadPack))
	mux.Handle("GET /control/v2/bizruntime/packs/{packId}/diff", h.withRoles(rolesPackRead, h.handleDiffVersions))
	mux.Handle("PUT /control/v2/bizruntime/packs/{packId}/candidate", h.withRoles(rolesAdminMutate, h.handleAssignCandidate))
	mux.Handle("POST /control/v2/bizruntime/packs/{packId}/promote", h.withRoles(rolesAdminMutate, h.handlePromoteCandidate))
	mux.Handle("POST /control/v2/bizruntime/packs/{packId}/rollback", h.withRoles(rolesAdminMutate, h.handleRollbackProd))
	mux.Handle("GET /control/v2/bizruntime/packs/{packId}/env", h.withRoles(rolesAdminRead, h.handleGetProdEnv))
	mux.Handle("PUT /control/v2/bizruntime/packs/{packId}/env", h.withRoles(rolesAdminMutate, h.handleSaveProdEnv))
	mux.Handle("POST /control/v2/bizruntime/packs/{packId}/conformance", h.withRoles(rolesAdminMutate, h.handleRunConformance))
	mux.Handle("GET /control/v2/bizruntime/kill-switches", h.withRoles(rolesAdminRead, h.handleListKillSwitches))
	mux.Handle("PUT /control/v2/bizruntime/kill-switches", h.withRoles(rolesAdminMutate, h.handleUpsertKillSwitch))
	mux.Handle("DELETE /control/v2/bizruntime/kill-switches", h.withRoles(rolesAdminMutate, h.handleDeleteKillSwitch))
	mux.Handle("GET /control/v2/bizruntime/audit", h.withRoles(rolesAdminRead, h.handleQueryAudit))
	h.registerMultiEnvRoutes(mux)
}

func (h *ControlHandler) withRoles(allowed []control.AdminRole, next controlAuthedFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.auth == nil {
			writeControlError(w, http.StatusUnauthorized, "unauthorized", "control authenticator not configured")
			return
		}
		principal, err := h.auth.Authenticate(r)
		if err != nil || principal == nil {
			writeControlError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		if !slices.Contains(allowed, principal.Role) {
			writeControlError(w, http.StatusForbidden, "forbidden", "insufficient platform role")
			return
		}
		tenantID := strings.TrimSpace(principal.TenantID)
		if tenantID == "" {
			tenantID = control.DefaultTenantID
		}
		actor := firstNonBlank(principal.UserID, principal.DisplayName, string(principal.Role))
		next(w, r, tenantID, actor)
	})
}

func (h *ControlHandler) handleListPacks(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	items, err := h.packs.ListPacks(r.Context(), tenantID)
	if err != nil {
		writeControlDomainError(w, err)
		return
	}
	if items == nil {
		items = []PackSummaryItem{}
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *ControlHandler) handleUploadPack(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	targetEnv := strings.TrimSpace(r.URL.Query().Get("target_env"))
	autoDeploy := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("auto_deploy")), "true")
	releaseNotes := strings.TrimSpace(r.URL.Query().Get("release_notes"))
	if targetEnv != "" {
		normEnv, envClass, err := NormalizeEnvIDAndClass(targetEnv, "")
		if err != nil {
			writeReleaseDomainError(w, err)
			return
		}
		targetEnv = normEnv
		if autoDeploy && envClass == EnvClassProd {
			writeReleaseDomainError(w, ErrProdAutoDeployForbidden)
			return
		}
	}
	archiveBytes, status, code, msg := readPackUploadBytes(w, r)
	if status != 0 {
		writeControlError(w, status, code, msg)
		return
	}
	summary, err := h.packs.UploadAndVerifyPackWithNotes(r.Context(), tenantID, archiveBytes, releaseNotes, actor)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	if autoDeploy && targetEnv != "" && h.releases != nil {
		if _, depErr := h.releases.DeployToEnv(r.Context(), tenantID, summary.PackID, targetEnv, DeployEnvRequest{
			Version: summary.Version, ReleaseNotes: releaseNotes, ConfirmBreaking: true,
		}, actor); depErr != nil {
			writeReleaseDomainError(w, depErr)
			return
		}
	}
	writeControlJSON(w, http.StatusCreated, summary)
}

func (h *ControlHandler) handleDiffVersions(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	fromVer := strings.TrimSpace(r.URL.Query().Get("from"))
	toVer := strings.TrimSpace(r.URL.Query().Get("to"))
	if packID == "" || fromVer == "" || toVer == "" {
		writeControlError(w, http.StatusBadRequest, "invalid_input", "packId, from, and to query parameters are required")
		return
	}
	changes, err := h.packs.DiffVersions(r.Context(), tenantID, packID, fromVer, toVer)
	if err != nil {
		writeControlDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{
		"pack_id":      packID,
		"from_version": fromVer,
		"to_version":   toVer,
		"changes":      changes,
	})
}

func (h *ControlHandler) handleAssignCandidate(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	var body struct {
		Version string   `json:"version"`
		Testers []string `json:"testers"`
	}
	if err := decodeControlJSON(w, r, &body, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	slot, err := h.packs.AssignCandidate(r.Context(), tenantID, packID, body.Version, body.Testers, actor)
	if err != nil {
		writeControlDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"slot": slot})
}

func (h *ControlHandler) handlePromoteCandidate(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	slot, err := h.packs.PromoteCandidate(r.Context(), tenantID, packID, actor)
	if err != nil {
		writeControlDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"slot": slot})
}

func (h *ControlHandler) handleRollbackProd(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	slot, err := h.packs.RollbackProd(r.Context(), tenantID, packID, actor)
	if err != nil {
		writeControlDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"slot": slot})
}

func (h *ControlHandler) handleGetProdEnv(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	view, err := h.oauth.GetProdEnvConfigView(r.Context(), tenantID, packID)
	if err != nil {
		writeControlDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, view)
}

func (h *ControlHandler) handleSaveProdEnv(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	rawBytes, err := readControlBodyBytes(w, r)
	if err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	var rawMap map[string]any
	if err := json.Unmarshal(rawBytes, &rawMap); err != nil || rawMap == nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", "request body must be a JSON object")
		return
	}
	if err := RejectManualTokenKeys(rawMap); err != nil {
		writeControlDomainError(w, err)
		return
	}
	var req SaveProdEnvRequest
	if err := json.Unmarshal(rawBytes, &req); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", "invalid environment config payload")
		return
	}
	if h.strictProdSSRF && req.AllowPrivateNet {
		writeReleaseDomainError(w, ErrPrivateNetForbidden)
		return
	}
	view, err := h.oauth.SaveProdEnvConfig(r.Context(), tenantID, packID, req, actor)
	if err != nil {
		writeControlDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, view)
}

func (h *ControlHandler) handleRunConformance(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	var req ConformanceCheckRequest
	if err := decodeControlJSON(w, r, &req, true); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	report, err := h.oauth.RunConformanceCheck(r.Context(), tenantID, packID, req)
	if err != nil {
		writeControlDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, report)
}

func (h *ControlHandler) handleListKillSwitches(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	packID := strings.TrimSpace(r.URL.Query().Get("pack_id"))
	rules, err := h.stores.KillSwitches.ListRules(r.Context(), tenantID, packID)
	if err != nil {
		writeControlDomainError(w, err)
		return
	}
	if rules == nil {
		rules = []KillSwitchRule{}
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"items": rules})
}

func (h *ControlHandler) handleUpsertKillSwitch(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	var body struct {
		PackID string                `json:"pack_id"`
		OpID   string                `json:"op_id"`
		Mode   engine.KillSwitchMode `json:"mode"`
		Reason string                `json:"reason"`
	}
	if err := decodeControlJSON(w, r, &body, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	rule := KillSwitchRule{
		TenantID:  tenantID,
		PackID:    strings.TrimSpace(body.PackID),
		OpID:      strings.TrimSpace(body.OpID),
		Mode:      body.Mode,
		Source:    KillSwitchSourceManual,
		Reason:    strings.TrimSpace(body.Reason),
		UpdatedBy: actor,
		UpdatedAt: h.now().UTC(),
	}
	if err := h.stores.KillSwitches.UpsertRule(r.Context(), rule); err != nil {
		writeControlDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"rule": rule})
}

func (h *ControlHandler) handleDeleteKillSwitch(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	packID := strings.TrimSpace(r.URL.Query().Get("pack_id"))
	opID := strings.TrimSpace(r.URL.Query().Get("op_id"))
	if packID == "" {
		writeControlError(w, http.StatusBadRequest, "invalid_input", "pack_id query parameter is required")
		return
	}
	if err := h.stores.KillSwitches.DeleteRule(r.Context(), tenantID, packID, opID); err != nil {
		writeControlDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (h *ControlHandler) handleQueryAudit(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	q, err := parseAuditQuery(r, tenantID)
	if err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	items, total, err := h.stores.Audits.QueryAudits(r.Context(), q)
	if err != nil {
		writeControlDomainError(w, err)
		return
	}
	if items == nil {
		items = []BizAuditRecord{}
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func parseAuditQuery(r *http.Request, tenantID string) (AuditQuery, error) {
	vals := r.URL.Query()
	q := AuditQuery{
		TenantID:       tenantID,
		PackID:         strings.TrimSpace(vals.Get("pack_id")),
		FDEUserID:      strings.TrimSpace(vals.Get("fde_user_id")),
		OpID:           strings.TrimSpace(vals.Get("op_id")),
		ConfirmTokenID: strings.TrimSpace(vals.Get("confirm_token_id")),
	}
	if rawKind := strings.TrimSpace(vals.Get("kind")); rawKind != "" {
		k := engine.AuditEventKind(rawKind)
		if k != engine.AuditWriteIntent && k != engine.AuditWriteResult && k != engine.AuditReadback {
			return AuditQuery{}, fmt.Errorf("unsupported audit kind %q", rawKind)
		}
		q.Kind = k
	}
	if rawLimit := strings.TrimSpace(vals.Get("limit")); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n < 0 {
			return AuditQuery{}, fmt.Errorf("invalid limit %q", rawLimit)
		}
		q.Limit = n
	}
	if rawOffset := strings.TrimSpace(vals.Get("offset")); rawOffset != "" {
		n, err := strconv.Atoi(rawOffset)
		if err != nil || n < 0 {
			return AuditQuery{}, fmt.Errorf("invalid offset %q", rawOffset)
		}
		q.Offset = n
	}
	return q, nil
}

func readPackUploadBytes(w http.ResponseWriter, r *http.Request) ([]byte, int, string, string) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, MaxPackArchiveBytes+maxMultipartOverhead)
		if err := r.ParseMultipartForm(MaxPackArchiveBytes); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return nil, http.StatusRequestEntityTooLarge, "payload_too_large", "pack archive exceeds 20 MiB limit"
			}
			return nil, http.StatusBadRequest, "invalid_input", "invalid multipart upload body"
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			return nil, http.StatusBadRequest, "invalid_input", "missing multipart form field \"file\""
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, MaxPackArchiveBytes+1))
		if err != nil {
			return nil, http.StatusBadRequest, "invalid_input", "failed to read uploaded file"
		}
		if len(data) > MaxPackArchiveBytes {
			return nil, http.StatusRequestEntityTooLarge, "payload_too_large", "pack archive exceeds 20 MiB limit"
		}
		return data, 0, "", ""
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxPackArchiveBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, http.StatusRequestEntityTooLarge, "payload_too_large", "pack archive exceeds 20 MiB limit"
		}
		return nil, http.StatusBadRequest, "invalid_input", "failed to read archive payload"
	}
	return data, 0, "", ""
}

func readControlBodyBytes(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxControlJSONBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("read request body: %w", err)
	}
	return data, nil
}

func decodeControlJSON(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) error {
	raw, err := readControlBodyBytes(w, r)
	if err != nil {
		return err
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

func writeControlDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrManualTokenForbidden):
		writeControlError(w, http.StatusBadRequest, "manual_token_forbidden", err.Error())
	case errors.Is(err, ErrVersionImmutable):
		writeControlError(w, http.StatusConflict, "version_immutable", err.Error())
	case errors.Is(err, ErrDraftRevisionConflict):
		writeControlError(w, http.StatusConflict, "revision_conflict", err.Error())
	case errors.Is(err, ErrNotFound):
		writeControlError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrNoActiveVersion):
		writeControlError(w, http.StatusNotFound, "no_active_version", err.Error())
	case errors.Is(err, ErrNoPreviousVersion):
		writeControlError(w, http.StatusBadRequest, "no_previous_version", err.Error())
	case errors.Is(err, ErrInvalidInput):
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, ErrOAuthReconnectRequired):
		writeControlError(w, http.StatusUnauthorized, "oauth_reconnect_required", err.Error())
	case errors.Is(err, ErrIssuerMismatch):
		writeControlError(w, http.StatusBadRequest, "issuer_mismatch", err.Error())
	case errors.Is(err, ErrCSRFStateMismatch):
		writeControlError(w, http.StatusBadRequest, "csrf_state_mismatch", err.Error())
	default:
		writeControlError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

func writeControlJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeControlError(w http.ResponseWriter, status int, code, message string) {
	writeControlJSON(w, status, map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}
