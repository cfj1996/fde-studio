package bizruntime

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

func (h *ControlHandler) registerMultiEnvRoutes(mux *http.ServeMux) {
	mux.Handle("GET /control/v2/bizruntime/packs/{packId}/envs", h.withRoles(rolesPackRead, h.handleListPackEnvs))
	mux.Handle("PUT /control/v2/bizruntime/packs/{packId}/envs/{envId}", h.withRoles(rolesAdminMutate, h.handleSavePackEnv))
	mux.Handle("POST /control/v2/bizruntime/packs/{packId}/envs/{envId}/deploy", h.withRoles(rolesAdminMutate, h.handleDeployPackEnv))
	mux.Handle("POST /control/v2/bizruntime/packs/{packId}/envs/{envId}/rollback", h.withRoles(rolesAdminMutate, h.handleRollbackPackEnv))
}

func (h *ControlHandler) handleListPackEnvs(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	if h.releases == nil {
		writeControlError(w, http.StatusServiceUnavailable, "release_service_unavailable", "multi-env release service not configured")
		return
	}
	packID := strings.TrimSpace(r.PathValue("packId"))
	envs, err := h.releases.ListPackEnvs(r.Context(), tenantID, packID)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"pack_id": packID, "envs": envs})
}

func (h *ControlHandler) handleSavePackEnv(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	if h.releases == nil {
		writeControlError(w, http.StatusServiceUnavailable, "release_service_unavailable", "multi-env release service not configured")
		return
	}
	packID := strings.TrimSpace(r.PathValue("packId"))
	envID := strings.TrimSpace(r.PathValue("envId"))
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
		writeReleaseDomainError(w, err)
		return
	}
	var req SavePackEnvRequest
	if err := json.Unmarshal(rawBytes, &req); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", "invalid environment payload")
		return
	}
	view, err := h.releases.SavePackEnvConfig(r.Context(), tenantID, packID, envID, req, actor)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, view)
}

func (h *ControlHandler) handleDeployPackEnv(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	if h.releases == nil {
		writeControlError(w, http.StatusServiceUnavailable, "release_service_unavailable", "multi-env release service not configured")
		return
	}
	packID := strings.TrimSpace(r.PathValue("packId"))
	envID := strings.TrimSpace(r.PathValue("envId"))
	var req DeployEnvRequest
	if err := decodeControlJSON(w, r, &req, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	rel, err := h.releases.DeployToEnv(r.Context(), tenantID, packID, envID, req, actor)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"release": rel})
}

func (h *ControlHandler) handleRollbackPackEnv(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	if h.releases == nil {
		writeControlError(w, http.StatusServiceUnavailable, "release_service_unavailable", "multi-env release service not configured")
		return
	}
	packID := strings.TrimSpace(r.PathValue("packId"))
	envID := strings.TrimSpace(r.PathValue("envId"))
	var req RollbackEnvRequest
	if err := decodeControlJSON(w, r, &req, true); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	rel, err := h.releases.RollbackEnvToVersion(r.Context(), tenantID, packID, envID, req.TargetVersion, actor)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"release": rel})
}

func writeReleaseDomainError(w http.ResponseWriter, err error) {
	if writeReleaseApprovalError(w, err) {
		return
	}
	var gateErr *BreakingChangeGateError
	if errors.As(err, &gateErr) {
		writeControlJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]any{
				"code":             "breaking_change_confirm_required",
				"message":          gateErr.Error(),
				"from_version":     gateErr.FromVersion,
				"to_version":       gateErr.ToVersion,
				"breaking_changes": gateErr.Changes,
			},
		})
		return
	}
	switch {
	case errors.Is(err, ErrPrereleaseForbiddenInProd):
		writeControlError(w, http.StatusBadRequest, "prerelease_forbidden_in_prod", err.Error())
	case errors.Is(err, ErrPrivateNetForbidden):
		writeControlError(w, http.StatusBadRequest, "private_net_forbidden_in_prod", err.Error())
	case errors.Is(err, ErrLocalEnvForbidden):
		writeControlError(w, http.StatusBadRequest, "local_env_forbidden", err.Error())
	case errors.Is(err, ErrProdAutoDeployForbidden):
		writeControlError(w, http.StatusForbidden, "prod_auto_deploy_forbidden", err.Error())
	default:
		writeControlDomainError(w, err)
	}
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


