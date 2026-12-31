package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/channels"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

type bindIMUserRequest struct {
	ChannelType      string `json:"channel_type"`
	ChannelTypeCamel string `json:"channelType"`
	ExternalUserID   string `json:"external_user_id"`
	ExternalUserCamel string `json:"externalUserId"`
}

func (s *Server) handleBindIMUser(w http.ResponseWriter, r *http.Request, user SessionUser) {
	if s.imBindings == nil {
		writeError(w, http.StatusServiceUnavailable, "ERR_UNAVAILABLE", "IM user binding store is not configured")
		return
	}

	var req bindIMUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_JSON", "invalid IM binding payload")
		return
	}

	chType := store.IMChannelType(strings.TrimSpace(firstNonEmpty(req.ChannelType, req.ChannelTypeCamel)))
	if err := channels.ValidateLongConnChannelType(chType); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_CHANNEL_TYPE", err.Error())
		return
	}

	extUserID := strings.TrimSpace(firstNonEmpty(req.ExternalUserID, req.ExternalUserCamel))
	if extUserID == "" {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_ARGUMENT", "external_user_id is required")
		return
	}

	binding, err := s.imBindings.UpsertBinding(r.Context(), channels.IMUserBinding{
		ChannelType:    chType,
		ExternalUserID: extUserID,
		TenantID:       firstNonEmpty(user.TenantID, "default"),
		FDEUserID:      user.UserID,
		DisplayName:    user.DisplayName,
	})
	if err != nil {
		status := http.StatusInternalServerError
		code := "ERR_STORE"
		if errors.Is(err, channels.ErrInvalidChannelConfig) || errors.Is(err, channels.ErrUnsupportedChannelType) {
			status = http.StatusBadRequest
			code = "ERR_INVALID_ARGUMENT"
		}
		writeError(w, status, code, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"binding": binding,
	})
}
