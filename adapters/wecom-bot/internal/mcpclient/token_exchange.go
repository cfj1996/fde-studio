package mcpclient

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	GrantTypeRFC8693       = "urn:ietf:params:oauth:grant-type:token-exchange"
	GrantTypeTrustedUserID = "urn:fde:params:oauth:grant-type:trusted-userid"
	DefaultSubjectTokType  = "urn:ietf:params:oauth:token-type:access_token"
	DefaultClientTier      = "L2_WECOM"
)

var (
	ErrForbiddenScope     = errors.New("mcpclient: MCP token scope must be capped to read/stage (approve is forbidden)")
	ErrMissingUserID      = errors.New("mcpclient: user_id is required")
	ErrTokenExchangeFail  = errors.New("mcpclient: token exchange failed")
	ErrBase64Forbidden    = errors.New("mcpclient: inline base64 data URI is forbidden in MCP tool arguments")
)

// HubToken represents a short-lived Enterprise Hub JWT strictly scoped to read/stage.
type HubToken struct {
	AccessToken string
	TokenType   string
	Scope       string
	ExpiresAt   time.Time
}

// TokenExchangeConfig configures RFC 8693 or trusted-userid token exchange against SSO/Hub IdP.
type TokenExchangeConfig struct {
	TokenEndpoint    string
	ClientID         string
	ClientSecret     string
	Audience         string   // RFC 8707 resource indicator (e.g. https://hub.corp.internal/mcp)
	Scopes           []string // Must be subset of {"read", "stage"}
	Mode             string   // "rfc8693" or "trusted_userid" (default "trusted_userid")
	SubjectTokenType string
	RefreshSkew      time.Duration
	HTTPClient       *http.Client
}

// TokenProvider supplies short-lived Hub JWTs for a given WeCom userid.
type TokenProvider interface {
	ExchangeForUser(ctx context.Context, userID, subjectToken, traceID string) (*HubToken, error)
	Invalidate(userID string)
}

// TokenExchanger exchanges a WeCom user identity/subject token for a short-lived Hub JWT
// scoped strictly to read/stage (No Token Passthrough; approve scope is strictly rejected).
type TokenExchanger struct {
	cfg     TokenExchangeConfig
	client  *http.Client
	mu      sync.RWMutex
	cache   map[string]*HubToken
	nowFunc func() time.Time
}

// NewTokenExchanger constructs a validated TokenExchanger.
func NewTokenExchanger(cfg TokenExchangeConfig) (*TokenExchanger, error) {
	if strings.TrimSpace(cfg.TokenEndpoint) == "" {
		return nil, errors.New("mcpclient: token_endpoint is required")
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{"read", "stage"}
	}
	if err := validateReadStageScopes(cfg.Scopes); err != nil {
		return nil, err
	}
	if cfg.Mode == "" {
		cfg.Mode = "trusted_userid"
	}
	if cfg.Mode != "rfc8693" && cfg.Mode != "trusted_userid" {
		return nil, fmt.Errorf("mcpclient: unsupported token exchange mode %q", cfg.Mode)
	}
	if cfg.SubjectTokenType == "" {
		cfg.SubjectTokenType = DefaultSubjectTokType
	}
	if cfg.RefreshSkew <= 0 {
		cfg.RefreshSkew = 30 * time.Second
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &TokenExchanger{
		cfg:     cfg,
		client:  client,
		cache:   make(map[string]*HubToken),
		nowFunc: time.Now,
	}, nil
}

// validateReadStageScopes enforces spec §3.5 & §6.5: MCP tokens are strictly capped at read/stage.
func validateReadStageScopes(scopes []string) error {
	for _, raw := range scopes {
		for _, tok := range strings.Fields(raw) {
			s := strings.ToLower(strings.TrimSpace(tok))
			if s == "" {
				continue
			}
			if s != "read" && s != "stage" {
				return fmt.Errorf("%w: disallowed scope %q", ErrForbiddenScope, tok)
			}
		}
	}
	return nil
}

// Invalidate removes a cached token for userID (e.g. after 401 or pe revocation).
func (e *TokenExchanger) Invalidate(userID string) {
	e.mu.Lock()
	delete(e.cache, userID)
	e.mu.Unlock()
}

// ExchangeForUser returns a cached valid Hub JWT or executes token exchange for userID.
func (e *TokenExchanger) ExchangeForUser(ctx context.Context, userID, subjectToken, traceID string) (*HubToken, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, ErrMissingUserID
	}

	now := e.nowFunc()
	e.mu.RLock()
	if cached, ok := e.cache[userID]; ok && now.Add(e.cfg.RefreshSkew).Before(cached.ExpiresAt) {
		tokCopy := *cached
		e.mu.RUnlock()
		return &tokCopy, nil
	}
	e.mu.RUnlock()

	form := url.Values{}
	scopeStr := strings.Join(e.cfg.Scopes, " ")
	form.Set("scope", scopeStr)
	if e.cfg.Audience != "" {
		form.Set("resource", e.cfg.Audience)
		form.Set("audience", e.cfg.Audience)
	}

	if e.cfg.Mode == "rfc8693" {
		if strings.TrimSpace(subjectToken) == "" {
			return nil, fmt.Errorf("%w: subject_token required for rfc8693 mode", ErrTokenExchangeFail)
		}
		form.Set("grant_type", GrantTypeRFC8693)
		form.Set("subject_token", subjectToken)
		form.Set("subject_token_type", e.cfg.SubjectTokenType)
		form.Set("requested_token_type", "urn:ietf:params:oauth:token-type:jwt")
		form.Set("wecom_userid", userID)
	} else {
		form.Set("grant_type", GrantTypeTrustedUserID)
		form.Set("wecom_userid", userID)
	}

	if e.cfg.ClientID != "" {
		form.Set("client_id", e.cfg.ClientID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.cfg.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if e.cfg.ClientID != "" && e.cfg.ClientSecret != "" {
		req.SetBasicAuth(e.cfg.ClientID, e.cfg.ClientSecret)
	}
	if traceID != "" {
		req.Header.Set("X-Hub-Trace-Id", traceID)
		req.Header.Set("traceparent", BuildTraceparent(traceID))
	}

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTokenExchangeFail, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("%w: status=%d body=%s", ErrTokenExchangeFail, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int64  `json:"expires_in"`
		Scope       string `json:"scope"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("%w: decode response: %v", ErrTokenExchangeFail, err)
	}
	if payload.AccessToken == "" {
		return nil, fmt.Errorf("%w: empty access_token", ErrTokenExchangeFail)
	}
	if payload.Scope != "" {
		if err := validateReadStageScopes([]string{payload.Scope}); err != nil {
			return nil, fmt.Errorf("%w: server returned disallowed scope: %v", ErrForbiddenScope, err)
		}
	} else {
		payload.Scope = scopeStr
	}

	ttl := time.Duration(payload.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	tok := &HubToken{
		AccessToken: payload.AccessToken,
		TokenType:   payload.TokenType,
		Scope:       payload.Scope,
		ExpiresAt:   e.nowFunc().Add(ttl),
	}

	e.mu.Lock()
	e.cache[userID] = tok
	e.mu.Unlock()

	tokCopy := *tok
	return &tokCopy, nil
}

// BuildTraceparent formats a valid W3C traceparent header from a trace ID.
func BuildTraceparent(traceID string) string {
	clean := strings.ToLower(strings.TrimSpace(traceID))
	clean = strings.ReplaceAll(clean, "-", "")
	var hexOnly strings.Builder
	for _, ch := range clean {
		if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') {
			hexOnly.WriteRune(ch)
		}
	}
	tid := hexOnly.String()
	if len(tid) < 32 {
		var pad [16]byte
		_, _ = rand.Read(pad[:])
		tid = (tid + hex.EncodeToString(pad[:]))[:32]
	} else if len(tid) > 32 {
		tid = tid[:32]
	}
	var span [8]byte
	_, _ = rand.Read(span[:])
	return fmt.Sprintf("00-%s-%s-01", tid, hex.EncodeToString(span[:]))
}
