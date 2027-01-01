package bizruntime

import (
	"errors"
	"net/http"
	"strings"
)

func (h *ControlHandler) registerCapabilityRoutes(mux *http.ServeMux) {
	mux.Handle("GET /control/v2/bizruntime/packs/{packId}/versions/{version}/contract-stub", h.withRoles(rolesPackRead, h.handleGetContractStub))
	mux.Handle("GET /control/v2/bizruntime/capability-grants", h.withRoles(rolesPackRead, h.handleListCapabilityGrants))
	mux.Handle("POST /control/v2/bizruntime/capability-grants", h.withRoles(rolesAdminMutate, h.handleCreateCapabilityGrant))
	mux.Handle("DELETE /control/v2/bizruntime/capability-grants/{id}", h.withRoles(rolesAdminMutate, h.handleRevokeCapabilityGrant))
}

func (h *ControlHandler) handleGetContractStub(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	if h.capabilities == nil {
		writeControlError(w, http.StatusServiceUnavailable, "capability_service_unavailable", "capability service not configured")
		return
	}
	packID := strings.TrimSpace(r.PathValue("packId"))
	version := strings.TrimSpace(r.PathValue("version"))
	stub, err := h.capabilities.GetContractStub(r.Context(), tenantID, packID, version)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, stub)
}

func (h *ControlHandler) handleListCapabilityGrants(w http.ResponseWriter, r *http.Request, tenantID, _ string) {
	if h.capabilities == nil {
		writeControlError(w, http.StatusServiceUnavailable, "capability_service_unavailable", "capability service not configured")
		return
	}
	q := r.URL.Query()
	includeRevoked := strings.EqualFold(strings.TrimSpace(q.Get("include_revoked")), "true")
	items, err := h.capabilities.ListGrants(r.Context(), CapabilityGrantFilter{
		TenantID:       tenantID,
		ConsumerPackID: strings.TrimSpace(q.Get("consumer_pack_id")),
		ProviderPackID: strings.TrimSpace(q.Get("provider_pack_id")),
		IncludeRevoked: includeRevoked,
	})
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *ControlHandler) handleCreateCapabilityGrant(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	if h.capabilities == nil {
		writeControlError(w, http.StatusServiceUnavailable, "capability_service_unavailable", "capability service not configured")
		return
	}
	var in CreateCapabilityGrantInput
	if err := decodeControlJSON(w, r, &in, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	grant, err := h.capabilities.CreateGrant(r.Context(), tenantID, in, actor)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusCreated, map[string]any{"grant": grant})
}

func (h *ControlHandler) handleRevokeCapabilityGrant(w http.ResponseWriter, r *http.Request, tenantID, actor string) {
	if h.capabilities == nil {
		writeControlError(w, http.StatusServiceUnavailable, "capability_service_unavailable", "capability service not configured")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var in RevokeCapabilityGrantInput
	if err := decodeControlJSON(w, r, &in, true); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	grant, err := h.capabilities.RevokeGrant(r.Context(), tenantID, id, in.Reason, actor)
	if err != nil {
		writeReleaseDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"grant": grant})
}

func (h *RuntimeHandler) registerCapabilityPreviewRoute(mux *http.ServeMux) {
	mux.Handle("POST /api/v2/bizruntime/capability-preview", h.withEmployee(h.handleCapabilityPreview))
}

func (h *RuntimeHandler) handleCapabilityPreview(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	capSvc := h.capabilityService()
	if capSvc == nil {
		writeControlError(w, http.StatusServiceUnavailable, "capability_service_unavailable", "capability service not configured")
		return
	}
	var req CapabilityPreviewRequest
	if err := decodeControlJSON(w, r, &req, false); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := capSvc.PreviewCapability(r.Context(), tenantID, userID, req)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, resp)
}

func (h *RuntimeHandler) capabilityService() *CapabilityGrantService {
	if h == nil {
		return nil
	}
	if h.capabilities != nil {
		return h.capabilities
	}
	if h.runtime != nil {
		return h.runtime.CapabilityService()
	}
	return nil
}

func writeCapabilityDomainError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, ErrProdPreviewForbidden):
		writeControlError(w, http.StatusForbidden, "prod_preview_forbidden", err.Error())
		return true
	case errors.Is(err, ErrCapabilityNotGranted):
		writeControlError(w, http.StatusForbidden, "capability_not_granted", err.Error())
		return true
	case errors.Is(err, ErrCapabilityDepUnsatisfied):
		writeControlError(w, http.StatusConflict, "capability_dependency_unsatisfied", err.Error())
		return true
	case errors.Is(err, ErrCapabilityExportNotReadOnly):
		writeControlError(w, http.StatusForbidden, "capability_write_forbidden", err.Error())
		return true
	default:
		return false
	}
}
