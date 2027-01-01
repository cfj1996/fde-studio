package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/channels"
)

type bindIMUserRequest struct {
	BindCode      string `json:"bind_code"`
	BindCodeCamel string `json:"bindCode"`
}

func (s *Server) handleBindIMUser(w http.ResponseWriter, r *http.Request, user SessionUser) {
	if s.imBindings == nil || s.imBindChallenges == nil || s.imBindSigner == nil {
		writeError(w, http.StatusServiceUnavailable, "ERR_UNAVAILABLE", "IM user binding store is not configured")
		return
	}

	var req bindIMUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_JSON", "invalid IM binding payload")
		return
	}

	bindCode := strings.TrimSpace(firstNonEmpty(req.BindCode, req.BindCodeCamel))
	if bindCode == "" {
		writeError(w, http.StatusBadRequest, "ERR_BIND_CODE_REQUIRED", "signed single-use bind_code is required")
		return
	}

	ch, err := s.imBindSigner.VerifyAndConsume(r.Context(), s.imBindChallenges, bindCode, user.UserID)
	if err != nil {
		switch {
		case errors.Is(err, channels.ErrBindCodeExpired):
			writeError(w, http.StatusBadRequest, "ERR_BIND_CODE_EXPIRED", "IM bind code has expired; please request a new link in IM")
		case errors.Is(err, channels.ErrBindCodeUsed):
			writeError(w, http.StatusBadRequest, "ERR_BIND_CODE_USED", "IM bind code has already been used")
		default:
			writeError(w, http.StatusBadRequest, "ERR_BIND_CODE_INVALID", "invalid or tampered IM bind code")
		}
		return
	}

	tenantID := strings.TrimSpace(user.TenantID)
	if tenantID == "" {
		writeError(w, http.StatusForbidden, "ERR_TENANT_REQUIRED", "authenticated tenant_id is required")
		return
	}

	binding, err := s.imBindings.ClaimBinding(r.Context(), channels.IMUserBinding{
		ChannelType:    ch.ChannelType,
		ExternalUserID: ch.ExternalUserID,
		TenantID:       tenantID,
		FDEUserID:      user.UserID,
		DisplayName:    user.DisplayName,
	})
	if err != nil {
		switch {
		case errors.Is(err, channels.ErrBindingConflict):
			writeError(w, http.StatusConflict, "ERR_BINDING_CONFLICT", "this IM account is already bound to a different user")
		case errors.Is(err, channels.ErrInvalidChannelConfig) || errors.Is(err, channels.ErrUnsupportedChannelType):
			writeError(w, http.StatusBadRequest, "ERR_INVALID_ARGUMENT", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		}
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"binding": binding,
	})
}
