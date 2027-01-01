package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/automation"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/channels"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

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

	if _, err := automation.ParseCron(cronExpr); err != nil {
		writeError(w, http.StatusBadRequest, "ERR_INVALID_CRON", err.Error())
		return
	}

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

func isChannelAdminRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "tenant_admin", "operator":
		return true
	default:
		return false
	}
}

func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request, user SessionUser) {
	tenantID := strings.TrimSpace(user.TenantID)
	if tenantID == "" {
		writeError(w, http.StatusForbidden, "ERR_TENANT_REQUIRED", "authenticated tenant_id is required")
		return
	}
	cfgs, err := s.store.ListIMChannelConfigs(r.Context(), "", false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ERR_STORE", err.Error())
		return
	}
	redacted := make([]*store.IMChannelConfig, 0, len(cfgs))
	for _, c := range cfgs {
		if c.TenantID != "" && c.TenantID != tenantID {
			continue
		}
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
	if !isChannelAdminRole(user.Role) {
		writeError(w, http.StatusForbidden, "ERR_FORBIDDEN", "tenant_admin or operator role is required to manage IM channels")
		return
	}
	principalTenant := strings.TrimSpace(user.TenantID)
	if principalTenant == "" {
		writeError(w, http.StatusForbidden, "ERR_TENANT_REQUIRED", "authenticated tenant_id is required")
		return
	}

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

	if bodyTenant := strings.TrimSpace(req.TenantID); bodyTenant != "" && bodyTenant != principalTenant {
		writeError(w, http.StatusForbidden, "ERR_CROSS_TENANT_FORBIDDEN", "cannot modify IM channels for another tenant")
		return
	}

	ct := req.ChannelType
	if ct == "" {
		ct = req.TypeCamel
	}
	if !store.ValidIMChannelType(ct) {
		writeError(w, http.StatusBadRequest, "ERR_WEBHOOK_BOT_FORBIDDEN", channels.ErrUnsupportedChannelType.Error())
		return
	}

	id := firstNonEmpty(r.PathValue("id"), req.ID)
	appID := firstNonEmpty(req.AppID, req.BotID)
	cfg := &store.IMChannelConfig{
		ID:          id,
		TenantID:    principalTenant, // ALWAYS derived from authenticated Principal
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
	if !isChannelAdminRole(user.Role) {
		writeError(w, http.StatusForbidden, "ERR_FORBIDDEN", "tenant_admin or operator role is required to test IM channels")
		return
	}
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
