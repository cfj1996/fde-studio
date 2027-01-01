package automation

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// UserTokenResolver returns a user's active Hub JWT for live policy_epoch verification.
type UserTokenResolver func(ctx context.Context, userID string) (string, bool)

// HubPolicyEpochChecker verifies against Enterprise Hub that a user's account and policy_epoch
// are still active before scheduled automations run (fail-closed on 401/403/disabled).
type HubPolicyEpochChecker struct {
	hubBaseURL    string
	httpClient    *http.Client
	resolveToken  UserTokenResolver
	staticOverlay *StaticUserActiveChecker
}

var _ UserActiveChecker = (*HubPolicyEpochChecker)(nil)

// NewHubPolicyEpochChecker creates a live Hub policy_epoch checker with an optional local revocation overlay.
func NewHubPolicyEpochChecker(hubBaseURL string, hc *http.Client, resolveToken UserTokenResolver, overlay *StaticUserActiveChecker) *HubPolicyEpochChecker {
	if hc == nil {
		hc = &http.Client{
			Timeout: 8 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &HubPolicyEpochChecker{
		hubBaseURL:    strings.TrimRight(strings.TrimSpace(hubBaseURL), "/"),
		httpClient:    hc,
		resolveToken:  resolveToken,
		staticOverlay: overlay,
	}
}

// IsUserActive verifies local revocations first, then checks live Hub auth/policy_epoch status.
func (c *HubPolicyEpochChecker) IsUserActive(ctx context.Context, userID string) (bool, string, error) {
	uid := strings.TrimSpace(userID)
	if uid == "" {
		return false, "missing user_id", nil
	}
	if c.staticOverlay != nil {
		active, reason, err := c.staticOverlay.IsUserActive(ctx, uid)
		if err != nil || !active {
			return active, reason, err
		}
	}
	if c.hubBaseURL == "" || c.resolveToken == nil {
		return false, "no live hub session available (policy_epoch unverified)", nil
	}
	token, ok := c.resolveToken(ctx, uid)
	if !ok || strings.TrimSpace(token) == "" {
		return false, "user session missing or revoked (policy_epoch invalidated)", nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.hubBaseURL+"/api/v1/auth/me", nil)
	if err != nil {
		return false, "", err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, "", fmt.Errorf("hub policy_epoch check failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return false, "user disabled or policy_epoch revoked by Hub", nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, "", fmt.Errorf("hub policy_epoch check returned HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Status   string `json:"status"`
		Disabled bool   `json:"disabled"`
		User     *struct {
			Status   string `json:"status"`
			Disabled bool   `json:"disabled"`
		} `json:"user"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		st := strings.ToLower(strings.TrimSpace(parsed.Status))
		if parsed.Disabled || st == "disabled" || st == "revoked" || st == "inactive" {
			return false, "user account disabled in Hub", nil
		}
		if parsed.User != nil {
			ust := strings.ToLower(strings.TrimSpace(parsed.User.Status))
			if parsed.User.Disabled || ust == "disabled" || ust == "revoked" || ust == "inactive" {
				return false, "user account disabled in Hub", nil
			}
		}
	}
	return true, "", nil
}
