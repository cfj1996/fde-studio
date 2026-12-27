package wecomapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// OAuthCodeResolver resolves a WeCom OAuth2 code to a corp UserIdentity.
type OAuthCodeResolver interface {
	GetUserInfoByCode(ctx context.Context, code string) (*UserIdentity, error)
}

// WorkspaceOwnerLookup queries the authoritative ownerId of a Workspace in Enterprise Hub.
type WorkspaceOwnerLookup interface {
	GetWorkspaceOwner(ctx context.Context, workspaceID, traceID string) (ownerID string, err error)
}

// HubWorkspaceLookup calls Enterprise Hub's workspace metadata endpoint to verify workspace.ownerId.
type HubWorkspaceLookup struct {
	HubBaseURL  string
	ServiceAuth string // Optional internal service token or header value
	HTTPClient  *http.Client
}

func (l *HubWorkspaceLookup) GetWorkspaceOwner(ctx context.Context, workspaceID, traceID string) (string, error) {
	if l == nil || strings.TrimSpace(l.HubBaseURL) == "" {
		return "", errors.New("wecomapi: hub workspace lookup not configured")
	}
	client := l.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	endpoint := fmt.Sprintf("%s/api/v1/workspaces/%s/owner",
		strings.TrimRight(l.HubBaseURL, "/"), url.PathEscape(workspaceID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	if l.ServiceAuth != "" {
		req.Header.Set("Authorization", "Bearer "+l.ServiceAuth)
	}
	if traceID != "" {
		req.Header.Set("X-Hub-Trace-Id", traceID)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("wecomapi: workspace owner lookup: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("wecomapi: workspace owner lookup http %d", resp.StatusCode)
	}
	var out struct {
		WorkspaceID string `json:"workspace_id"`
		OwnerID     string `json:"owner_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.OwnerID == "" {
		return "", errors.New("wecomapi: workspace owner_id empty")
	}
	return out.OwnerID, nil
}

// SilentLoginHandler implements WeCom WebView OAuth2 silent login (code -> userid)
// and strictly enforces `userid == workspace.ownerId` (spec §6.6 anti-hijacking check).
type SilentLoginHandler struct {
	Resolver OAuthCodeResolver
	Lookup   WorkspaceOwnerLookup
	Signer   *HostedURLSigner
}

// SilentLoginResponse is returned as JSON when mode!=redirect.
type SilentLoginResponse struct {
	UserID        string `json:"userid"`
	WorkspaceID   string `json:"workspace_id,omitempty"`
	OwnerVerified bool   `json:"owner_verified"`
	SignedH5URL   string `json:"signed_h5_url"`
}

func (h *SilentLoginHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	q := r.URL.Query()
	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		writeJSONError(w, http.StatusBadRequest, "ERR_MISSING_CODE", "oauth2 code is required")
		return
	}
	if h.Resolver == nil || h.Signer == nil {
		writeJSONError(w, http.StatusInternalServerError, "ERR_NOT_CONFIGURED", "silent login handler not configured")
		return
	}

	identity, err := h.Resolver.GetUserInfoByCode(r.Context(), code)
	if err != nil {
		writeJSONError(w, http.StatusUnauthorized, "ERR_OAUTH_EXCHANGE_FAILED", err.Error())
		return
	}

	workspaceID := strings.TrimSpace(q.Get("workspace_id"))
	tab := strings.TrimSpace(q.Get("tab"))
	signedTarget := strings.TrimSpace(q.Get("target"))
	if signedTarget == "" {
		signedTarget = strings.TrimSpace(q.Get("state"))
	}
	traceID := strings.TrimSpace(r.Header.Get("X-Hub-Trace-Id"))

	var expectedOwnerFromURL string
	if signedTarget != "" {
		claims, err := h.Signer.VerifyURL(signedTarget)
		if err != nil {
			writeJSONError(w, http.StatusForbidden, "ERR_INVALID_TARGET_URL", err.Error())
			return
		}
		if claims.WorkspaceID != "" {
			workspaceID = claims.WorkspaceID
		}
		if claims.Tab != "" && tab == "" {
			tab = claims.Tab
		}
		expectedOwnerFromURL = claims.OwnerID
	}

	if workspaceID != "" {
		// Enforce authoritative workspace.ownerId check (Fail-Closed: if Lookup is configured, verify against Hub;
		// if signed target URL carried owner_id, also verify against it; if neither exists, deny access).
		var authoritativeOwner string
		if h.Lookup != nil {
			owner, err := h.Lookup.GetWorkspaceOwner(r.Context(), workspaceID, traceID)
			if err != nil {
				writeJSONError(w, http.StatusForbidden, "ERR_OWNER_LOOKUP_FAILED", "unable to verify workspace owner (fail-closed)")
				return
			}
			authoritativeOwner = owner
		}

		if authoritativeOwner == "" && expectedOwnerFromURL == "" {
			writeJSONError(w, http.StatusForbidden, "ERR_OWNER_UNVERIFIED", "no workspace owner verification source available")
			return
		}
		if expectedOwnerFromURL != "" && identity.UserID != expectedOwnerFromURL {
			writeJSONError(w, http.StatusForbidden, "ERR_OWNER_MISMATCH", ErrOwnerMismatch.Error())
			return
		}
		if authoritativeOwner != "" && identity.UserID != authoritativeOwner {
			writeJSONError(w, http.StatusForbidden, "ERR_OWNER_MISMATCH", ErrOwnerMismatch.Error())
			return
		}

		freshURL := h.Signer.SignWorkspaceURL(workspaceID, identity.UserID)
		if q.Get("mode") == "redirect" {
			http.Redirect(w, r, freshURL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(SilentLoginResponse{
			UserID:        identity.UserID,
			WorkspaceID:   workspaceID,
			OwnerVerified: true,
			SignedH5URL:   freshURL,
		})
		return
	}

	// No workspace_id -> open user's own Actionable Inbox (drafts / approvals / alerts).
	if expectedOwnerFromURL != "" && identity.UserID != expectedOwnerFromURL {
		writeJSONError(w, http.StatusForbidden, "ERR_OWNER_MISMATCH", ErrOwnerMismatch.Error())
		return
	}
	inboxURL := h.Signer.SignInboxURL(identity.UserID, tab)
	if q.Get("mode") == "redirect" {
		http.Redirect(w, r, inboxURL, http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(SilentLoginResponse{
		UserID:        identity.UserID,
		OwnerVerified: true,
		SignedH5URL:   inboxURL,
	})
}

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":   code,
		"message": msg,
	})
}
