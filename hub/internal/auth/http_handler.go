package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// RefreshCookieName is the HttpOnly cookie carrying the rotating Refresh Token on Web clients.
	RefreshCookieName = "fde_rt"
)

// AuthHTTPHandler exposes production-grade login, refresh rotation, device management,
// tenant invitations, developer tokens, and member access request APIs.
type AuthHTTPHandler struct {
	Accounts           *AccountService
	Sessions           *SessionManager
	RateLimiter        LoginRateLimiter
	OpsHubSharedSecret string
	// SecureCookies should be true behind HTTPS in production.
	SecureCookies bool
}

// NewAuthHTTPHandler creates an AuthHTTPHandler.
func NewAuthHTTPHandler(accounts *AccountService, sessions *SessionManager) *AuthHTTPHandler {
	return &AuthHTTPHandler{
		Accounts: accounts,
		Sessions: sessions,
	}
}

// RegisterPublicRoutes mounts /api/v1/auth/* endpoints onto mux.
func (h *AuthHTTPHandler) RegisterPublicRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/auth/invite/inspect", h.handleInspectInvite)
	mux.HandleFunc("POST /api/v1/auth/invite/accept", h.handleAcceptInvite)
	mux.HandleFunc("POST /api/v1/auth/login", h.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/refresh", h.handleRefresh)
	mux.HandleFunc("POST /api/v1/auth/logout", h.handleLogout)
	mux.HandleFunc("POST /api/v1/auth/password/change", h.handleChangePassword)
	mux.HandleFunc("GET /api/v1/auth/password/reset/inspect", h.handleInspectPasswordReset)
	mux.HandleFunc("POST /api/v1/auth/password/reset/confirm", h.handleConfirmPasswordReset)
	mux.HandleFunc("GET /api/v1/auth/me", h.handleMe)
	mux.HandleFunc("GET /api/v1/auth/sessions", h.handleListSessions)
	mux.HandleFunc("DELETE /api/v1/auth/sessions/{id}", h.handleRevokeSession)
	mux.HandleFunc("POST /api/v1/auth/sessions/revoke-all", h.handleRevokeAllSessions)
	mux.HandleFunc("POST /api/v1/auth/access-requests", h.handleSubmitAccessRequest)
	mux.HandleFunc("GET /api/v1/auth/access-requests/mine", h.handleListMyAccessRequests)
	mux.HandleFunc("POST /internal/v1/onboarding/admin-invite", h.handleInternalSyncAdminInvite)
	mux.HandleFunc("POST /internal/v1/onboarding/provision-admin", h.handleInternalProvisionAdmin)
}

// RegisterAdminRoutes mounts /control/v1/accounts/* governance endpoints onto mux.
func (h *AuthHTTPHandler) RegisterAdminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /control/v1/accounts/users", h.handleAdminListUsers)
	mux.HandleFunc("PATCH /control/v1/accounts/users/{id}", h.handleAdminUpdateUser)
	mux.HandleFunc("POST /control/v1/accounts/invites", h.handleAdminCreateInvite)
	mux.HandleFunc("GET /control/v1/accounts/invites", h.handleAdminListInvites)
	mux.HandleFunc("POST /control/v1/accounts/invites/{id}/revoke", h.handleAdminRevokeInvite)
	mux.HandleFunc("POST /control/v1/accounts/invites/{id}/resend", h.handleAdminResendInvite)
	mux.HandleFunc("POST /control/v1/accounts/users/{id}/disable", h.handleAdminDisableUser)
	mux.HandleFunc("POST /control/v1/accounts/users/{id}/password-reset", h.handleAdminIssuePasswordReset)
	mux.HandleFunc("POST /control/v1/accounts/users/{id}/developer-tokens", h.handleAdminIssueDevToken)
	mux.HandleFunc("GET /control/v1/accounts/developer-tokens", h.handleAdminListDevTokens)
	mux.HandleFunc("DELETE /control/v1/accounts/developer-tokens/{id}", h.handleAdminRevokeDevToken)
	mux.HandleFunc("GET /control/v1/accounts/access-requests", h.handleAdminListAccessRequests)
	mux.HandleFunc("POST /control/v1/accounts/access-requests/{id}/decide", h.handleAdminDecideAccessRequest)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": msg,
		},
	})
}

func (h *AuthHTTPHandler) setRefreshCookie(w http.ResponseWriter, rawRT string) {
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    rawRT,
		Path:     "/",
		HttpOnly: true,
		Secure:   h.SecureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(DefaultRefreshTokenTTL.Seconds()),
	})
}

func (h *AuthHTTPHandler) clearRefreshCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   h.SecureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (h *AuthHTTPHandler) extractClaims(r *http.Request) (*SessionClaims, error) {
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(strings.ToLower(authz), "bearer ") {
		return nil, ErrAccessTokenInvalid
	}
	raw := strings.TrimSpace(authz[7:])
	return h.Sessions.VerifyAccessToken(r.Context(), raw)
}

func (h *AuthHTTPHandler) requireTenantRoles(w http.ResponseWriter, r *http.Request, roles ...AccountRole) (*SessionClaims, bool) {
	claims, err := h.extractClaims(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return nil, false
	}
	for _, allowed := range roles {
		if claims.Role == allowed {
			return claims, true
		}
	}
	writeErr(w, http.StatusForbidden, "forbidden", "insufficient role permissions")
	return nil, false
}

func (h *AuthHTTPHandler) requireTenantAdmin(w http.ResponseWriter, r *http.Request) (*SessionClaims, bool) {
	return h.requireTenantRoles(w, r, RoleTenantAdmin)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (h *AuthHTTPHandler) handleInspectInvite(w http.ResponseWriter, r *http.Request) {
	inviteID := strings.TrimSpace(r.URL.Query().Get("invite_id"))
	rawToken := strings.TrimSpace(r.URL.Query().Get("token"))
	if inviteID == "" || rawToken == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "invite_id and token are required")
		return
	}
	preview, err := h.Accounts.InspectInvite(r.Context(), inviteID, rawToken)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "invite_invalid", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *AuthHTTPHandler) handleAcceptInvite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		InviteID    string `json:"invite_id"`
		Token       string `json:"token"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	user, err := h.Accounts.AcceptInvite(r.Context(), body.InviteID, body.Token, body.DisplayName, body.Password)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrInviteInvalid) {
			status = http.StatusUnauthorized
		} else if errors.Is(err, ErrAccountAlreadyExists) {
			status = http.StatusConflict
		}
		writeErr(w, status, "invite_accept_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": user})
}

func (h *AuthHTTPHandler) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TenantID   string `json:"tenant_id"`
		Email      string `json:"email"`
		Password   string `json:"password"`
		DeviceName string `json:"device_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	tenantID := strings.TrimSpace(body.TenantID)
	if tenantID == "" {
		resolved, err := h.Accounts.ResolveTenantForEmail(r.Context(), body.Email)
		if err != nil {
			if errors.Is(err, ErrTenantRequired) {
				writeErr(w, http.StatusConflict, "tenant_required", "该邮箱归属多个企业租户，请输入企业租户 ID")
				return
			}
			if h.RateLimiter != nil {
				_ = h.RateLimiter.RecordFailure(r.Context(), clientIP(r), "", body.Email)
			}
			writeErr(w, http.StatusUnauthorized, "invalid_credentials", "invalid email or password")
			return
		}
		tenantID = resolved
	}
	body.TenantID = tenantID
	ip := clientIP(r)
	if h.RateLimiter != nil {
		if blocked, err := h.RateLimiter.IsBlocked(r.Context(), ip, body.TenantID, body.Email); err == nil && blocked {
			writeErr(w, http.StatusTooManyRequests, "too_many_attempts", "too many failed login attempts; please try again later")
			return
		}
	}
	user, err := h.Accounts.AuthenticateLocal(r.Context(), body.TenantID, body.Email, body.Password)
	if err != nil {
		if errors.Is(err, ErrAccountDisabled) {
			writeErr(w, http.StatusForbidden, "account_disabled", "account has been disabled")
			return
		}
		if h.RateLimiter != nil {
			_ = h.RateLimiter.RecordFailure(r.Context(), ip, body.TenantID, body.Email)
		}
		// Generic message to prevent account enumeration.
		writeErr(w, http.StatusUnauthorized, "invalid_credentials", "invalid email or password")
		return
	}
	if h.RateLimiter != nil {
		_ = h.RateLimiter.Reset(r.Context(), ip, body.TenantID, body.Email)
	}

	pair, err := h.Sessions.CreateSession(r.Context(), user, DeviceMeta{
		DeviceName: body.DeviceName,
		UserAgent:  r.UserAgent(),
		IPAddr:     r.RemoteAddr,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "session_error", "failed to create session")
		return
	}
	h.setRefreshCookie(w, pair.RefreshToken)

	resp := map[string]any{
		"access_token": pair.AccessToken,
		"session_id":   pair.SessionID,
		"expires_at":   pair.ExpiresAt,
		"expires_in":   pair.ExpiresIn,
		"user":         user,
	}
	// Only return raw refresh_token in body for native/desktop clients (stored in OS Keychain).
	if strings.EqualFold(r.Header.Get("X-Client-Type"), "desktop") {
		resp["refresh_token"] = pair.RefreshToken
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *AuthHTTPHandler) handleRefresh(w http.ResponseWriter, r *http.Request) {
	rawRT := ""
	if c, err := r.Cookie(RefreshCookieName); err == nil && c.Value != "" {
		rawRT = c.Value
	}
	if rawRT == "" {
		var body struct {
			RefreshToken string `json:"refresh_token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		rawRT = strings.TrimSpace(body.RefreshToken)
	}
	if rawRT == "" {
		writeErr(w, http.StatusUnauthorized, "missing_refresh_token", "refresh token required")
		return
	}

	pair, err := h.Sessions.RefreshSession(r.Context(), rawRT, DeviceMeta{
		UserAgent: r.UserAgent(),
		IPAddr:    r.RemoteAddr,
	})
	if err != nil {
		h.clearRefreshCookie(w)
		if errors.Is(err, ErrRefreshTokenReused) {
			writeErr(w, http.StatusUnauthorized, "refresh_token_reused", "session family revoked due to token reuse")
			return
		}
		writeErr(w, http.StatusUnauthorized, "invalid_refresh_token", "refresh token invalid or expired")
		return
	}
	h.setRefreshCookie(w, pair.RefreshToken)

	resp := map[string]any{
		"access_token": pair.AccessToken,
		"session_id":   pair.SessionID,
		"expires_at":   pair.ExpiresAt,
		"expires_in":   pair.ExpiresIn,
	}
	if strings.EqualFold(r.Header.Get("X-Client-Type"), "desktop") {
		resp["refresh_token"] = pair.RefreshToken
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *AuthHTTPHandler) handleLogout(w http.ResponseWriter, r *http.Request) {
	if claims, err := h.extractClaims(r); err == nil && claims.SessionID != "" {
		_ = h.Sessions.RevokeSession(r.Context(), claims.SessionID)
	}
	h.clearRefreshCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"status": "logged_out"})
}

func (h *AuthHTTPHandler) handleMe(w http.ResponseWriter, r *http.Request) {
	claims, err := h.extractClaims(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	u, err := h.Accounts.accounts.GetUser(r.Context(), claims.Subject)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "account not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "session_id": claims.SessionID})
}

func (h *AuthHTTPHandler) handleListSessions(w http.ResponseWriter, r *http.Request) {
	claims, err := h.extractClaims(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	list, err := h.Sessions.ListActiveSessions(r.Context(), claims.Subject)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
}

func (h *AuthHTTPHandler) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	claims, err := h.extractClaims(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	sid := r.PathValue("id")
	sess, err := h.Sessions.sessions.GetSession(r.Context(), sid)
	if err != nil || (sess.UserID != claims.Subject && claims.Role != RoleTenantAdmin) {
		writeErr(w, http.StatusNotFound, "not_found", "session not found")
		return
	}
	if err := h.Sessions.RevokeSession(r.Context(), sid); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "revoked", "session_id": sid})
}

func (h *AuthHTTPHandler) handleRevokeAllSessions(w http.ResponseWriter, r *http.Request) {
	claims, err := h.extractClaims(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	newPE, err := h.Sessions.RevokeAllUserSessions(r.Context(), claims.Subject)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	h.clearRefreshCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"status": "all_revoked", "policy_epoch": newPE})
}

func (h *AuthHTTPHandler) handleSubmitAccessRequest(w http.ResponseWriter, r *http.Request) {
	claims, err := h.extractClaims(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	var body struct {
		ModuleID         string   `json:"module_id"`
		RequestedActions []string `json:"requested_actions"`
		Reason           string   `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	req, err := h.Accounts.SubmitAccessRequest(r.Context(), claims.Subject, body.ModuleID, body.RequestedActions, body.Reason)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"request": req})
}

func (h *AuthHTTPHandler) handleListMyAccessRequests(w http.ResponseWriter, r *http.Request) {
	claims, err := h.extractClaims(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	list, err := h.Accounts.ListMyAccessRequests(r.Context(), claims.TenantID, claims.Subject)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": list})
}

func (h *AuthHTTPHandler) handleInternalSyncAdminInvite(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(h.OpsHubSharedSecret) == "" {
		writeErr(w, http.StatusServiceUnavailable, "sync_not_configured", "ops-hub shared secret not configured")
		return
	}
	tsStr := strings.TrimSpace(r.Header.Get("X-Ops-Timestamp"))
	sigHex := strings.TrimSpace(r.Header.Get("X-Ops-Signature"))
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil || math.Abs(float64(time.Now().Unix()-ts)) > 300 {
		writeErr(w, http.StatusUnauthorized, "invalid_signature", "invalid or expired timestamp")
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "failed to read body")
		return
	}
	mac := hmac.New(sha256.New, []byte(h.OpsHubSharedSecret))
	mac.Write([]byte(tsStr + "."))
	mac.Write(rawBody)
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(sigHex)) {
		writeErr(w, http.StatusUnauthorized, "invalid_signature", "HMAC signature mismatch")
		return
	}
	var body struct {
		TenantID    string    `json:"tenant_id"`
		InviteID    string    `json:"invite_id"`
		Email       string    `json:"email"`
		DisplayName string    `json:"display_name"`
		TokenHash   string    `json:"token_hash"`
		ExpiresAt   time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(rawBody, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON payload")
		return
	}
	created, err := h.Accounts.SyncExternalAdminInvite(r.Context(), UserInvite{
		InviteID:    body.InviteID,
		TenantID:    body.TenantID,
		Email:       body.Email,
		DisplayName: body.DisplayName,
		Role:        RoleTenantAdmin,
		TokenHash:   body.TokenHash,
		InvitedBy:   "platform-ops",
		ExpiresAt:   body.ExpiresAt,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, "sync_failed", err.Error())
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"invite_id": body.InviteID, "created": created})
}

func (h *AuthHTTPHandler) verifyOpsHMAC(r *http.Request) ([]byte, bool) {
	if strings.TrimSpace(h.OpsHubSharedSecret) == "" {
		return nil, false
	}
	tsStr := strings.TrimSpace(r.Header.Get("X-Ops-Timestamp"))
	sigHex := strings.TrimSpace(r.Header.Get("X-Ops-Signature"))
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil || math.Abs(float64(time.Now().Unix()-ts)) > 300 {
		return nil, false
	}
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, false
	}
	mac := hmac.New(sha256.New, []byte(h.OpsHubSharedSecret))
	mac.Write([]byte(tsStr + "."))
	mac.Write(rawBody)
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(sigHex)) {
		return nil, false
	}
	return rawBody, true
}

func (h *AuthHTTPHandler) handleInternalProvisionAdmin(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(h.OpsHubSharedSecret) == "" {
		writeErr(w, http.StatusServiceUnavailable, "sync_not_configured", "ops-hub shared secret not configured")
		return
	}
	rawBody, ok := h.verifyOpsHMAC(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "invalid_signature", "HMAC signature mismatch or expired timestamp")
		return
	}
	var body struct {
		TenantID     string `json:"tenant_id"`
		Email        string `json:"email"`
		DisplayName  string `json:"display_name"`
		PasswordHash string `json:"password_hash"`
	}
	if err := json.Unmarshal(rawBody, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON payload")
		return
	}
	user, created, err := h.Accounts.ProvisionExternalAdmin(r.Context(), body.TenantID, body.Email, body.DisplayName, body.PasswordHash)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "provision_failed", err.Error())
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"user": user, "created": created})
}

func (h *AuthHTTPHandler) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantRoles(w, r, RoleTenantAdmin, RoleOperator, RoleAuditor)
	if !ok {
		return
	}
	role := AccountRole(r.URL.Query().Get("role"))
	status := AccountStatus(r.URL.Query().Get("status"))
	users, err := h.Accounts.accounts.ListUsers(r.Context(), claims.TenantID, role, status)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (h *AuthHTTPHandler) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		DisplayName *string        `json:"display_name"`
		Role        *AccountRole   `json:"role"`
		OrgNodeID   *string        `json:"org_node_id"`
		Status      *AccountStatus `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	u, newPE, err := h.Accounts.UpdateUser(r.Context(), claims.TenantID, r.PathValue("id"), claims.Subject, UpdateUserInput{
		DisplayName: body.DisplayName,
		Role:        body.Role,
		OrgNodeID:   body.OrgNodeID,
		Status:      body.Status,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrAccountNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, ErrSelfDisableForbidden) || errors.Is(err, ErrLastAdminForbidden) {
			status = http.StatusConflict
		}
		writeErr(w, status, "update_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "policy_epoch": newPE})
}

func (h *AuthHTTPHandler) handleAdminCreateInvite(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		Email       string      `json:"email"`
		DisplayName string      `json:"display_name"`
		Role        AccountRole `json:"role"`
		OrgNodeID   string      `json:"org_node_id"`
		TTLHours    int         `json:"ttl_hours"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	ttl := 72 * time.Hour
	if body.TTLHours > 0 {
		ttl = time.Duration(body.TTLHours) * time.Hour
	}
	res, err := h.Accounts.IssueInvite(r.Context(), IssueInviteInput{
		TenantID:    claims.TenantID,
		Email:       body.Email,
		DisplayName: body.DisplayName,
		Role:        body.Role,
		OrgNodeID:   body.OrgNodeID,
		InvitedBy:   claims.Subject,
		TTL:         ttl,
	})
	if err != nil {
		status := http.StatusBadRequest
		code := "bad_request"
		if errors.Is(err, ErrAccountAlreadyExists) {
			status = http.StatusConflict
			code = "account_exists"
		}
		writeErr(w, status, code, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (h *AuthHTTPHandler) handleAdminListInvites(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantAdmin(w, r)
	if !ok {
		return
	}
	list, err := h.Accounts.accounts.ListInvites(r.Context(), claims.TenantID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": list})
}

func (h *AuthHTTPHandler) handleAdminRevokeInvite(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantAdmin(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	inv, err := h.Accounts.accounts.GetInvite(r.Context(), id)
	if err != nil || inv.TenantID != claims.TenantID {
		writeErr(w, http.StatusNotFound, "not_found", "invite not found")
		return
	}
	if err := h.Accounts.RevokeInvite(r.Context(), id); err != nil {
		writeErr(w, http.StatusBadRequest, "revoke_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "revoked", "invite_id": id})
}

func (h *AuthHTTPHandler) handleAdminResendInvite(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		TTLHours int `json:"ttl_hours"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	ttl := 72 * time.Hour
	if body.TTLHours > 0 {
		ttl = time.Duration(body.TTLHours) * time.Hour
	}
	res, err := h.Accounts.ResendInvite(r.Context(), claims.TenantID, r.PathValue("id"), claims.Subject, ttl)
	if err != nil {
		status := http.StatusBadRequest
		code := "resend_failed"
		if errors.Is(err, ErrInviteNotFound) {
			status = http.StatusNotFound
			code = "not_found"
		} else if errors.Is(err, ErrInviteAlreadyAccepted) || errors.Is(err, ErrAccountAlreadyExists) {
			status = http.StatusConflict
			code = "conflict"
		}
		writeErr(w, status, code, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (h *AuthHTTPHandler) handleAdminDisableUser(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantAdmin(w, r)
	if !ok {
		return
	}
	userID := r.PathValue("id")
	target, err := h.Accounts.accounts.GetUser(r.Context(), userID)
	if err != nil || target.TenantID != claims.TenantID {
		writeErr(w, http.StatusNotFound, "not_found", "account not found")
		return
	}
	if target.UserID == claims.Subject {
		writeErr(w, http.StatusConflict, "self_disable_forbidden", ErrSelfDisableForbidden.Error())
		return
	}
	if target.Role == RoleTenantAdmin && h.Accounts.isLastActiveTenantAdmin(r.Context(), claims.TenantID, target.UserID) {
		writeErr(w, http.StatusConflict, "last_admin_forbidden", ErrLastAdminForbidden.Error())
		return
	}
	u, newPE, err := h.Accounts.DisableUser(r.Context(), userID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "policy_epoch": newPE})
}

func (h *AuthHTTPHandler) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	claims, err := h.extractClaims(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	newPE, err := h.Accounts.ChangePassword(r.Context(), claims.Subject, body.CurrentPassword, body.NewPassword)
	if err != nil {
		status := http.StatusBadRequest
		code := "change_failed"
		if errors.Is(err, ErrCurrentPasswordWrong) {
			status = http.StatusUnauthorized
			code = "invalid_current_password"
		} else if errors.Is(err, ErrAccountDisabled) {
			status = http.StatusForbidden
			code = "account_disabled"
		}
		writeErr(w, status, code, err.Error())
		return
	}
	h.clearRefreshCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"status": "password_changed", "policy_epoch": newPE})
}

func (h *AuthHTTPHandler) handleAdminIssuePasswordReset(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		TTLHours int `json:"ttl_hours"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	ttl := 24 * time.Hour
	if body.TTLHours > 0 {
		ttl = time.Duration(body.TTLHours) * time.Hour
	}
	res, err := h.Accounts.IssuePasswordReset(r.Context(), claims.TenantID, r.PathValue("id"), claims.Subject, ttl)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrAccountNotFound) {
			status = http.StatusNotFound
		}
		writeErr(w, status, "reset_issue_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (h *AuthHTTPHandler) handleInspectPasswordReset(w http.ResponseWriter, r *http.Request) {
	resetID := strings.TrimSpace(r.URL.Query().Get("reset_id"))
	rawToken := strings.TrimSpace(r.URL.Query().Get("token"))
	if resetID == "" || rawToken == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "reset_id and token are required")
		return
	}
	preview, err := h.Accounts.InspectPasswordReset(r.Context(), resetID, rawToken)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "reset_invalid", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *AuthHTTPHandler) handleConfirmPasswordReset(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ResetID     string `json:"reset_id"`
		Token       string `json:"token"`
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if err := h.Accounts.ConfirmPasswordReset(r.Context(), body.ResetID, body.Token, body.NewPassword); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrPasswordResetInvalid) {
			status = http.StatusUnauthorized
		}
		writeErr(w, status, "reset_confirm_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "password_reset"})
}

func (h *AuthHTTPHandler) handleAdminIssueDevToken(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantAdmin(w, r)
	if !ok {
		return
	}
	userID := r.PathValue("id")
	target, err := h.Accounts.accounts.GetUser(r.Context(), userID)
	if err != nil || target.TenantID != claims.TenantID {
		writeErr(w, http.StatusNotFound, "not_found", "account not found")
		return
	}
	var body struct {
		Name    string   `json:"name"`
		Scopes  []string `json:"scopes"`
		TTLDays int      `json:"ttl_days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	ttl := 30 * 24 * time.Hour
	if body.TTLDays > 0 {
		ttl = time.Duration(body.TTLDays) * 24 * time.Hour
	}
	res, err := h.Accounts.IssueDeveloperToken(r.Context(), userID, body.Name, body.Scopes, ttl)
	if err != nil {
		status := http.StatusBadRequest
		code := "bad_request"
		if errors.Is(err, ErrAccountAlreadyExists) {
			status = http.StatusConflict
			code = "account_exists"
		}
		writeErr(w, status, code, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (h *AuthHTTPHandler) handleAdminListDevTokens(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantAdmin(w, r)
	if !ok {
		return
	}
	userID := r.URL.Query().Get("user_id")
	list, err := h.Accounts.accounts.ListDeveloperTokens(r.Context(), claims.TenantID, userID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": list})
}

func (h *AuthHTTPHandler) handleAdminRevokeDevToken(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantAdmin(w, r)
	if !ok {
		return
	}
	tokenID := r.PathValue("id")
	if err := h.Accounts.RevokeDeveloperToken(r.Context(), claims.TenantID, tokenID); err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "developer token not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "revoked", "token_id": tokenID})
}

func (h *AuthHTTPHandler) handleAdminListAccessRequests(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantRoles(w, r, RoleTenantAdmin, RoleOperator, RoleAuditor)
	if !ok {
		return
	}
	status := AccessRequestStatus(r.URL.Query().Get("status"))
	list, err := h.Accounts.accounts.ListAccessRequests(r.Context(), claims.TenantID, status)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": list})
}

func (h *AuthHTTPHandler) handleAdminDecideAccessRequest(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireTenantAdmin(w, r)
	if !ok {
		return
	}
	reqID := r.PathValue("id")
	existing, err := h.Accounts.accounts.GetAccessRequest(r.Context(), reqID)
	if err != nil || existing.TenantID != claims.TenantID {
		writeErr(w, http.StatusNotFound, "not_found", "access request not found")
		return
	}
	var body struct {
		Approve bool `json:"approve"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	req, err := h.Accounts.DecideAccessRequest(r.Context(), reqID, claims.Subject, body.Approve)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "decide_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"request": req})
}
