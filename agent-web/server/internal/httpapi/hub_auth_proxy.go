package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultHubAuthTimeout   = 15 * time.Second
	maxHubAuthResponseBytes = 1 << 20 // 1 MiB
	hubRefreshCookieName    = "fde_refresh_token"
	defaultHubAccessTTL     = 14 * time.Minute
)

// HubLoginResult holds the authenticated employee profile and server-only Hub tokens.
type HubLoginResult struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
	UserID       string
	TenantID     string
	DisplayName  string
	Role         string
	Email        string
}

// HubRefreshResult holds rotated server-only Hub tokens from POST /api/v1/auth/refresh.
type HubRefreshResult struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
}

// HubAuthError wraps a structured upstream authentication failure from Enterprise Hub.
type HubAuthError struct {
	Status  int
	Code    string
	Message string
}

func (e *HubAuthError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("hub auth (%d %s): %s", e.Status, e.Code, e.Message)
}

// HubAuthClient proxies employee login and refresh rotation to Enterprise Hub.
type HubAuthClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewHubAuthClient constructs a redirect-hardened HubAuthClient targeting baseURL.
func NewHubAuthClient(baseURL string, hc *http.Client) *HubAuthClient {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return nil
	}
	if hc == nil {
		hc = &http.Client{
			Timeout: defaultHubAuthTimeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &HubAuthClient{baseURL: trimmed, httpClient: hc}
}

// Login authenticates an employee against Hub POST /api/v1/auth/login and captures both
// the short-lived access_token and the rotating refresh_token (via JSON or Set-Cookie).
func (c *HubAuthClient) Login(ctx context.Context, email, password, tenantID string) (*HubLoginResult, error) {
	email = strings.TrimSpace(email)
	if email == "" || strings.TrimSpace(password) == "" {
		return nil, &HubAuthError{Status: http.StatusBadRequest, Code: "ERR_INVALID_ARGUMENT", Message: "email and password are required"}
	}
	payload := map[string]string{
		"email":    email,
		"password": password,
	}
	if tid := strings.TrimSpace(tenantID); tid != "" {
		payload["tenant_id"] = tid
	}
	raw, cookies, err := c.doAuthPost(ctx, "/api/v1/auth/login", payload)
	if err != nil {
		return nil, err
	}
	return decodeHubLoginSuccess(raw, cookies, email, tenantID)
}

// Refresh rotates an employee's Hub access_token + refresh_token via POST /api/v1/auth/refresh.
func (c *HubAuthClient) Refresh(ctx context.Context, refreshToken string) (*HubRefreshResult, error) {
	rt := strings.TrimSpace(refreshToken)
	if rt == "" {
		return nil, &HubAuthError{Status: http.StatusUnauthorized, Code: "ERR_MISSING_REFRESH_TOKEN", Message: "hub refresh token is missing"}
	}
	raw, cookies, err := c.doAuthPost(ctx, "/api/v1/auth/refresh", map[string]string{"refresh_token": rt})
	if err != nil {
		return nil, err
	}
	return decodeHubRefreshSuccess(raw, cookies)
}

func (c *HubAuthClient) doAuthPost(ctx context.Context, path string, payload any) ([]byte, []*http.Cookie, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, &HubAuthError{Status: http.StatusBadRequest, Code: "ERR_INVALID_JSON", Message: "failed to encode auth request"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, nil, &HubAuthError{Status: http.StatusBadGateway, Code: "ERR_HUB_AUTH", Message: "failed to construct hub auth request"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, &HubAuthError{Status: http.StatusBadGateway, Code: "ERR_HUB_UNAVAILABLE", Message: "enterprise hub auth unavailable"}
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxHubAuthResponseBytes))
	if err != nil {
		return nil, nil, &HubAuthError{Status: http.StatusBadGateway, Code: "ERR_HUB_AUTH", Message: "failed to read hub auth response"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, parseHubAuthError(resp.StatusCode, raw)
	}
	return raw, resp.Cookies(), nil
}

func parseHubAuthError(status int, raw []byte) *HubAuthError {
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &env)
	code := firstNonEmpty(env.Error.Code, "ERR_HUB_AUTH_FAILED")
	msg := firstNonEmpty(env.Error.Message, fmt.Sprintf("hub authentication failed (HTTP %d)", status))
	return &HubAuthError{Status: status, Code: code, Message: msg}
}

func decodeHubLoginSuccess(raw []byte, cookies []*http.Cookie, fallbackEmail, fallbackTenant string) (*HubLoginResult, error) {
	var parsed struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresAt    string `json:"expires_at"`
		ExpiresIn    int64  `json:"expires_in"`
		User         struct {
			ID          string `json:"id"`
			UserID      string `json:"user_id"`
			TenantID    string `json:"tenant_id"`
			DisplayName string `json:"display_name"`
			Role        string `json:"role"`
			Email       string `json:"email"`
		} `json:"user"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, &HubAuthError{Status: http.StatusBadGateway, Code: "ERR_HUB_AUTH", Message: "invalid hub login response"}
	}
	tok := strings.TrimSpace(parsed.AccessToken)
	if tok == "" {
		return nil, &HubAuthError{Status: http.StatusBadGateway, Code: "ERR_HUB_AUTH", Message: "hub login response missing access_token"}
	}
	rt := extractRefreshToken(parsed.RefreshToken, cookies)
	uid := firstNonEmpty(parsed.User.UserID, parsed.User.ID, parsed.User.Email, fallbackEmail)
	email := firstNonEmpty(parsed.User.Email, fallbackEmail)
	return &HubLoginResult{
		AccessToken:  tok,
		RefreshToken: rt,
		ExpiresAt:    resolveHubTokenExpiry(parsed.ExpiresAt, parsed.ExpiresIn, time.Now().UTC()),
		UserID:       uid,
		TenantID:     firstNonEmpty(parsed.User.TenantID, fallbackTenant, "default"),
		DisplayName:  firstNonEmpty(parsed.User.DisplayName, email, uid),
		Role:         firstNonEmpty(parsed.User.Role, "operator"),
		Email:        email,
	}, nil
}

func decodeHubRefreshSuccess(raw []byte, cookies []*http.Cookie) (*HubRefreshResult, error) {
	var parsed struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresAt    string `json:"expires_at"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, &HubAuthError{Status: http.StatusBadGateway, Code: "ERR_HUB_AUTH", Message: "invalid hub refresh response"}
	}
	tok := strings.TrimSpace(parsed.AccessToken)
	if tok == "" {
		return nil, &HubAuthError{Status: http.StatusBadGateway, Code: "ERR_HUB_AUTH", Message: "hub refresh response missing access_token"}
	}
	return &HubRefreshResult{
		AccessToken:  tok,
		RefreshToken: extractRefreshToken(parsed.RefreshToken, cookies),
		ExpiresAt:    resolveHubTokenExpiry(parsed.ExpiresAt, parsed.ExpiresIn, time.Now().UTC()),
	}, nil
}

func extractRefreshToken(jsonToken string, cookies []*http.Cookie) string {
	if t := strings.TrimSpace(jsonToken); t != "" {
		return t
	}
	for _, ck := range cookies {
		if ck != nil && ck.Name == hubRefreshCookieName && strings.TrimSpace(ck.Value) != "" {
			return strings.TrimSpace(ck.Value)
		}
	}
	return ""
}

func resolveHubTokenExpiry(expiresAtStr string, expiresIn int64, now time.Time) time.Time {
	if s := strings.TrimSpace(expiresAtStr); s != "" {
		if ts, err := time.Parse(time.RFC3339, s); err == nil {
			return ts.UTC()
		}
	}
	if expiresIn > 0 {
		return now.UTC().Add(time.Duration(expiresIn) * time.Second)
	}
	return now.UTC().Add(defaultHubAccessTTL)
}

type loginPayload struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	UserID      string `json:"user_id"`
	UserIDCamel string `json:"userId"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	DisplayCam  string `json:"displayName"`
	Role        string `json:"role"`
	TenantID    string `json:"tenant_id"`
}

func (s *Server) resolveLoginUser(ctx context.Context, req loginPayload) (SessionUser, *HubAuthError) {
	if strings.TrimSpace(req.Password) != "" {
		if s.hubAuth == nil {
			return SessionUser{}, &HubAuthError{
				Status:  http.StatusServiceUnavailable,
				Code:    "ERR_HUB_AUTH_UNCONFIGURED",
				Message: "hub authentication proxy is not configured",
			}
		}
		email := firstNonEmpty(req.Email, req.Username, req.UserID, req.UserIDCamel)
		res, err := s.hubAuth.Login(ctx, email, req.Password, req.TenantID)
		if err != nil {
			if authErr, ok := err.(*HubAuthError); ok {
				return SessionUser{}, authErr
			}
			return SessionUser{}, &HubAuthError{Status: http.StatusBadGateway, Code: "ERR_HUB_AUTH", Message: err.Error()}
		}
		return SessionUser{
			UserID:            res.UserID,
			DisplayName:       res.DisplayName,
			Role:              res.Role,
			TenantID:          res.TenantID,
			HubToken:          res.AccessToken,
			HubRefreshToken:   res.RefreshToken,
			HubTokenExpiresAt: res.ExpiresAt,
		}, nil
	}

	if s.disableDevLogin {
		return SessionUser{}, &HubAuthError{
			Status:  http.StatusUnauthorized,
			Code:    "ERR_DEV_LOGIN_DISABLED",
			Message: "passwordless development login is disabled in production; email and password are required",
		}
	}

	userID := firstNonEmpty(req.UserID, req.UserIDCamel, req.Username, req.Email)
	if userID == "" {
		return SessionUser{}, &HubAuthError{
			Status:  http.StatusBadRequest,
			Code:    "ERR_INVALID_ARGUMENT",
			Message: "user_id is required",
		}
	}
	return SessionUser{
		UserID:      userID,
		DisplayName: firstNonEmpty(req.DisplayName, req.DisplayCam, userID),
		Role:        firstNonEmpty(req.Role, "operator"),
		TenantID:    firstNonEmpty(req.TenantID, "default"),
	}, nil
}
