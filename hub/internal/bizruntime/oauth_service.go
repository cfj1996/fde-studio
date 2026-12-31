package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/fde-studio/hub/pkg/oauthconformance"
)

const (
	defaultOAuthRefreshSkew   = 60 * time.Second
	defaultOAuthStateTTL      = 10 * time.Minute
	defaultOAuthHTTPTimeout   = 15 * time.Second
	defaultTokenFallbackTTL   = 10 * time.Minute
	defaultPermissionKeysPath = "/api/permission-keys"
	bindingStatusDisconnected = "disconnected"
)

// SaveProdEnvRequest is the control-plane request payload for saving production OAuth 2.1 settings.
type SaveProdEnvRequest = ProdEnvConfigInput

// EmployeeOAuthStatus is the token-free projection of an employee's OAuth binding status.
type EmployeeOAuthStatus = EmployeeOAuthBindingView

// ConformanceCheckRequest configures an in-process 6-check OAuth 2.1 conformance run.
type ConformanceCheckRequest struct {
	RedirectURI      string                                                         `json:"redirect_uri,omitempty"`
	Scopes           []string                                                       `json:"scopes,omitempty"`
	TestUsername     string                                                         `json:"test_username,omitempty"`
	AuthorizeHeaders map[string]string                                              `json:"authorize_headers,omitempty"`
	ObtainCode       func(ctx context.Context, authorizeURL string) (string, error) `json:"-"`
	HTTPTimeout      time.Duration                                                  `json:"-"`
}

// AuthorizeStartResult contains the OAuth 2.1 PKCE authorize URL and metadata for browser redirect.
type AuthorizeStartResult struct {
	AuthorizeURL string    `json:"authorize_url"`
	State        string    `json:"state"`
	Issuer       string    `json:"issuer"`
	Resource     string    `json:"resource"`
	RedirectURI  string    `json:"redirect_uri"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// OAuthServiceOptions configures clocks, HTTP clients, and refresh/state lifetimes for OAuthService.
type OAuthServiceOptions struct {
	HTTPClient         *http.Client
	Now                func() time.Time
	DefaultRedirectURI string
	RefreshSkew        time.Duration
	StateTTL           time.Duration
}

type keyedLockEntry struct {
	mu   sync.Mutex
	refs int
}

// OAuthService manages production OAuth 2.1 configs, conformance checks, PKCE employee bindings,
// and single-flight refresh token rotation. It satisfies engine.TokenProvider.
type OAuthService struct {
	stores             *Stores
	cipher             *security.EnvelopeCipher
	customHTTP         *http.Client
	publicClient       *http.Client
	privateClient      *http.Client
	now                func() time.Time
	defaultRedirectURI string
	refreshSkew        time.Duration
	stateTTL           time.Duration

	locksMu      sync.Mutex
	bindingLocks map[string]*keyedLockEntry
}

var _ engine.TokenProvider = (*OAuthService)(nil)

// NewOAuthService constructs an OAuthService backed by stores and cipher.
func NewOAuthService(stores *Stores, cipher *security.EnvelopeCipher, opts OAuthServiceOptions) *OAuthService {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	skew := opts.RefreshSkew
	if skew <= 0 {
		skew = defaultOAuthRefreshSkew
	}
	stateTTL := opts.StateTTL
	if stateTTL <= 0 {
		stateTTL = defaultOAuthStateTTL
	}
	return &OAuthService{
		stores: stores, cipher: cipher, customHTTP: opts.HTTPClient,
		publicClient:       security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{Timeout: defaultOAuthHTTPTimeout, AllowPrivateForTests: false}),
		privateClient:      security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{Timeout: defaultOAuthHTTPTimeout, AllowPrivateForTests: true}),
		now:                nowFn,
		defaultRedirectURI: strings.TrimSpace(opts.DefaultRedirectURI),
		refreshSkew:        skew,
		stateTTL:           stateTTL,
		bindingLocks:       make(map[string]*keyedLockEntry),
	}
}

// SaveProdEnvConfig validates and persists a tenant's production OAuth 2.1 config with AES-256-GCM secret encryption.
func (s *OAuthService) SaveProdEnvConfig(ctx context.Context, tenantID, packID string, req SaveProdEnvRequest, actor string) (*ProdEnvConfigView, error) {
	tid, pid, err := s.requireTenantPack(tenantID, packID)
	if err != nil {
		return nil, err
	}
	if err := ValidateProdEnvInput(req); err != nil {
		return nil, err
	}
	secretEnv, err := s.resolveClientSecretEnvelope(ctx, tid, pid, req.OAuthClientSecret)
	if err != nil {
		return nil, err
	}
	cfg := ProdEnvConfig{
		TenantID: tid, PackID: pid,
		BaseURL:              strings.TrimRight(strings.TrimSpace(req.BaseURL), "/"),
		AllowedHosts:         NormalizeStringSlice(req.AllowedHosts),
		OAuthDiscoveryURL:    strings.TrimSpace(req.OAuthDiscoveryURL),
		OAuthClientID:        strings.TrimSpace(req.OAuthClientID),
		OAuthClientSecretEnv: secretEnv,
		PermissionKeysPath:   normalizePermissionKeysPath(req.PermissionKeysPath),
		ContextDefaults:      cloneStringMap(req.ContextDefaults),
		AllowPrivateNet:      req.AllowPrivateNet,
		UpdatedBy:            strings.TrimSpace(actor),
		UpdatedAt:            s.now().UTC(),
	}
	if err := s.stores.EnvConfigs.SaveEnvConfig(ctx, cfg); err != nil {
		return nil, err
	}
	view := cfg.View()
	return &view, nil
}

// GetProdEnvConfigView returns the secret-free production environment configuration view.
func (s *OAuthService) GetProdEnvConfigView(ctx context.Context, tenantID, packID string) (*ProdEnvConfigView, error) {
	tid, pid, err := s.requireTenantPack(tenantID, packID)
	if err != nil {
		return nil, err
	}
	cfg, err := s.stores.EnvConfigs.GetEnvConfig(ctx, tid, pid)
	if err != nil {
		return nil, err
	}
	view := cfg.View()
	return &view, nil
}

// RunConformanceCheck decrypts client_secret in memory and runs the 6-check OAuth 2.1 conformance suite.
func (s *OAuthService) RunConformanceCheck(ctx context.Context, tenantID, packID string, req ConformanceCheckRequest) (*oauthconformance.Report, error) {
	tid, pid, err := s.requireTenantPack(tenantID, packID)
	if err != nil {
		return nil, err
	}
	cfg, redirectURI, err := s.loadOAuthConfig(ctx, tid, pid, req.RedirectURI)
	if err != nil {
		return nil, err
	}
	_, expectedIssuer, err := resolveDiscoveryAndIssuer(cfg.OAuthDiscoveryURL)
	if err != nil {
		return nil, err
	}
	secretBytes, err := s.decryptClientSecret(cfg)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(secretBytes)

	headers := cloneStringMap(req.AuthorizeHeaders)
	if user := strings.TrimSpace(req.TestUsername); user != "" && headers["X-Mock-Auto-Approve-User"] == "" {
		headers["X-Mock-Auto-Approve-User"] = user
	}
	return oauthconformance.Run(ctx, oauthconformance.TargetConfig{
		Issuer: expectedIssuer, Resource: cfg.BaseURL, ClientID: cfg.OAuthClientID, ClientSecret: string(secretBytes),
		RedirectURI: redirectURI, Scopes: append([]string(nil), req.Scopes...),
		PermissionKeysPath: normalizePermissionKeysPath(cfg.PermissionKeysPath),
		AuthorizeHeaders:   headers, ObtainCode: req.ObtainCode, AllowPrivateNet: cfg.AllowPrivateNet, HTTPTimeout: req.HTTPTimeout,
	})
}

// StartAuthorize fetches RFC 8414 metadata, persists encrypted PKCE verifier and hashed state, and builds the authorize URL.
func (s *OAuthService) StartAuthorize(ctx context.Context, tenantID, fdeUserID, packID, redirectURI string) (*AuthorizeStartResult, error) {
	tid, uid, pid, err := s.requireUserPack(tenantID, fdeUserID, packID)
	if err != nil {
		return nil, err
	}
	cfg, resolvedRedirect, err := s.loadOAuthConfig(ctx, tid, pid, redirectURI)
	if err != nil {
		return nil, err
	}
	meta, err := s.discoverMetadata(ctx, cfg)
	if err != nil {
		return nil, err
	}
	verifier, err := generateRandomBase64URL(32)
	if err != nil {
		return nil, err
	}
	state, err := generateRandomBase64URL(32)
	if err != nil {
		return nil, err
	}
	verifierEnv, err := s.cipher.Encrypt([]byte(verifier), pkceVerifierAAD(tid, uid, pid))
	if err != nil {
		return nil, fmt.Errorf("bizruntime: encrypt pkce verifier: %w", err)
	}
	expiresAt := s.now().UTC().Add(s.stateTTL)
	if err := s.stores.OAuth.SaveOAuthState(ctx, OAuthStateRecord{
		StateHash: sha256Hex(state), TenantID: tid, FDEUserID: uid, PackID: pid,
		CodeVerifierEnv: *verifierEnv, RedirectURI: resolvedRedirect, Issuer: meta.Issuer, Resource: cfg.BaseURL, ExpiresAt: expiresAt,
	}); err != nil {
		return nil, err
	}
	authURL, err := buildAuthorizeRedirectURL(meta.AuthorizationEndpoint, cfg, resolvedRedirect, computePKCES256(verifier), state)
	if err != nil {
		return nil, err
	}
	return &AuthorizeStartResult{
		AuthorizeURL: authURL, State: state, Issuer: meta.Issuer,
		Resource: cfg.BaseURL, RedirectURI: resolvedRedirect, ExpiresAt: expiresAt,
	}, nil
}

func (s *OAuthService) loadOAuthConfig(ctx context.Context, tenantID, packID, redirectURI string) (*ProdEnvConfig, string, error) {
	cfg, err := s.stores.EnvConfigs.GetEnvConfig(ctx, tenantID, packID)
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(cfg.OAuthClientID) == "" {
		return nil, "", fmt.Errorf("%w: oauth_client_id is required", ErrInvalidInput)
	}
	resolved := firstNonBlank(redirectURI, s.defaultRedirectURI)
	if err := validateRedirectURI(resolved); err != nil {
		return nil, "", err
	}
	return cfg, resolved, nil
}

// CompleteCallback validates CSRF state & RFC 9207 iss, exchanges the authorization code, binds upstream_user_id, and stores encrypted tokens.
func (s *OAuthService) CompleteCallback(ctx context.Context, tenantID, fdeUserID, packID, code, state, iss string) (*EmployeeOAuthStatus, error) {
	tid, uid, pid, err := s.requireUserPack(tenantID, fdeUserID, packID)
	if err != nil {
		return nil, err
	}
	if anyBlank(code, state) {
		return nil, fmt.Errorf("%w: code and state are required", ErrInvalidInput)
	}
	st, err := s.consumeAndVerifyState(ctx, tid, uid, pid, state, iss)
	if err != nil {
		return nil, err
	}
	cfg, err := s.stores.EnvConfigs.GetEnvConfig(ctx, tid, pid)
	if err != nil {
		return nil, err
	}
	meta, err := s.discoverMetadata(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if meta.Issuer != st.Issuer {
		return nil, fmt.Errorf("%w: discovery issuer %q != state issuer %q", ErrIssuerMismatch, meta.Issuer, st.Issuer)
	}
	tok, err := s.exchangeAuthCode(ctx, cfg, meta.TokenEndpoint, st, code)
	if err != nil {
		return nil, err
	}
	upstreamUID, err := s.fetchUpstreamUserID(ctx, cfg, tok.AccessToken)
	if err != nil {
		return nil, err
	}
	accessEnv, refreshEnv, err := s.encryptBindingTokens(tid, uid, pid, tok.AccessToken, tok.RefreshToken)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	binding := EmployeeOAuthBinding{
		TenantID: tid, FDEUserID: uid, PackID: pid, UpstreamUserID: upstreamUID,
		Issuer: st.Issuer, Resource: st.Resource, AccessTokenEnv: accessEnv, RefreshTokenEnv: refreshEnv,
		ExpiresAt: tokenExpiresAt(now, tok.ExpiresIn), Status: BindingStatusActive, UpdatedAt: now,
	}
	if err := s.stores.OAuth.SaveBinding(ctx, binding); err != nil {
		return nil, err
	}
	view := binding.View()
	return &view, nil
}

// GetStatus returns the token-free OAuth connection status for an employee and pack.
func (s *OAuthService) GetStatus(ctx context.Context, tenantID, fdeUserID, packID string) (*EmployeeOAuthStatus, error) {
	tid, uid, pid, err := s.requireUserPack(tenantID, fdeUserID, packID)
	if err != nil {
		return nil, err
	}
	b, err := s.stores.OAuth.GetBinding(ctx, tid, uid, pid)
	if errors.Is(err, ErrNotFound) {
		return &EmployeeOAuthStatus{PackID: pid, FDEUserID: uid, Status: bindingStatusDisconnected, Connected: false}, nil
	}
	if err != nil {
		return nil, err
	}
	view := b.View()
	return &view, nil
}

// AccessToken returns a valid upstream Bearer token for p and packID, performing single-flight refresh rotation when near expiry.
func (s *OAuthService) AccessToken(ctx context.Context, p engine.Principal, packID string) (string, error) {
	tid, uid, pid, err := s.requireUserPack(p.TenantID, p.FDEUserID, packID)
	if err != nil {
		return "", err
	}
	b, err := s.stores.OAuth.GetBinding(ctx, tid, uid, pid)
	if errors.Is(err, ErrNotFound) {
		return "", ErrOAuthReconnectRequired
	}
	if err != nil {
		return "", err
	}
	if b.Status != BindingStatusActive || b.AccessTokenEnv == nil {
		return "", ErrOAuthReconnectRequired
	}
	aad := oauthTokenAAD(tid, uid, pid)
	if s.now().UTC().Add(s.refreshSkew).Before(b.ExpiresAt) {
		return s.decryptAccessToken(b.AccessTokenEnv, aad)
	}
	unlock := s.lockBinding(bindingLockKey(tid, uid, pid))
	defer unlock()
	return s.refreshBindingLocked(ctx, tid, uid, pid, aad)
}

// MarkBindingExpired marks an employee binding as expired so the next AccessToken call forces re-authorization.
func (s *OAuthService) MarkBindingExpired(ctx context.Context, tenantID, fdeUserID, packID string) error {
	tid, uid, pid, err := s.requireUserPack(tenantID, fdeUserID, packID)
	if err != nil {
		return err
	}
	unlock := s.lockBinding(bindingLockKey(tid, uid, pid))
	defer unlock()
	if err := s.stores.OAuth.MarkBindingStatus(ctx, tid, uid, pid, BindingStatusExpired, s.now().UTC()); !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}

// Disconnect performs best-effort RFC 7009 token revocation upstream and wipes local encrypted tokens.
func (s *OAuthService) Disconnect(ctx context.Context, tenantID, fdeUserID, packID string) error {
	tid, uid, pid, err := s.requireUserPack(tenantID, fdeUserID, packID)
	if err != nil {
		return err
	}
	unlock := s.lockBinding(bindingLockKey(tid, uid, pid))
	defer unlock()
	b, err := s.stores.OAuth.GetBinding(ctx, tid, uid, pid)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	s.bestEffortUpstreamRevoke(ctx, tid, uid, pid, b)
	return s.stores.OAuth.RevokeBinding(ctx, tid, uid, pid, s.now().UTC())
}

func (s *OAuthService) consumeAndVerifyState(ctx context.Context, tenantID, fdeUserID, packID, state, iss string) (*OAuthStateRecord, error) {
	st, err := s.stores.OAuth.ConsumeOAuthState(ctx, sha256Hex(state), s.now().UTC())
	if errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("%w: unknown oauth state", ErrCSRFStateMismatch)
	}
	if err != nil {
		return nil, err
	}
	if st.TenantID != tenantID || st.FDEUserID != fdeUserID || st.PackID != packID {
		return nil, fmt.Errorf("%w: state binding does not match caller", ErrCSRFStateMismatch)
	}
	if strings.TrimSpace(iss) == "" || iss != st.Issuer {
		return nil, fmt.Errorf("%w: callback iss %q != expected %q", ErrIssuerMismatch, iss, st.Issuer)
	}
	return st, nil
}

func (s *OAuthService) refreshBindingLocked(ctx context.Context, tenantID, fdeUserID, packID string, aad []byte) (string, error) {
	b, err := s.stores.OAuth.GetBinding(ctx, tenantID, fdeUserID, packID)
	if errors.Is(err, ErrNotFound) {
		return "", ErrOAuthReconnectRequired
	}
	if err != nil {
		return "", err
	}
	if b.Status != BindingStatusActive {
		return "", ErrOAuthReconnectRequired
	}
	now := s.now().UTC()
	if b.AccessTokenEnv != nil && now.Add(s.refreshSkew).Before(b.ExpiresAt) {
		return s.decryptAccessToken(b.AccessTokenEnv, aad)
	}
	if b.RefreshTokenEnv == nil {
		_ = s.stores.OAuth.RevokeBinding(ctx, tenantID, fdeUserID, packID, now)
		return "", ErrOAuthReconnectRequired
	}
	refreshBytes, err := s.cipher.Decrypt(b.RefreshTokenEnv, aad)
	if err != nil {
		return "", fmt.Errorf("bizruntime: decrypt refresh token: %w", err)
	}
	defer zeroBytes(refreshBytes)

	cfg, err := s.stores.EnvConfigs.GetEnvConfig(ctx, tenantID, packID)
	if err != nil {
		return "", err
	}
	meta, err := s.discoverMetadata(ctx, cfg)
	if err != nil {
		return "", err
	}
	if b.Issuer != "" && meta.Issuer != b.Issuer {
		return "", fmt.Errorf("%w: refresh discovery issuer %q != binding issuer %q", ErrIssuerMismatch, meta.Issuer, b.Issuer)
	}
	status, tok, err := s.exchangeRefreshGrant(ctx, cfg, meta.TokenEndpoint, string(refreshBytes), b.Resource)
	if err != nil {
		return "", err
	}
	if status == http.StatusBadRequest || status == http.StatusUnauthorized {
		_ = s.stores.OAuth.RevokeBinding(ctx, tenantID, fdeUserID, packID, s.now().UTC())
		return "", ErrOAuthReconnectRequired
	}
	if status != http.StatusOK || strings.TrimSpace(tok.AccessToken) == "" {
		return "", fmt.Errorf("bizruntime: refresh token failed (HTTP %d, error=%q)", status, tok.Error)
	}
	return s.persistRotatedTokens(ctx, b, tok)
}

func (s *OAuthService) persistRotatedTokens(ctx context.Context, b *EmployeeOAuthBinding, tok oauthTokenResponse) (string, error) {
	accessEnv, refreshEnv, err := s.encryptBindingTokens(b.TenantID, b.FDEUserID, b.PackID, tok.AccessToken, tok.RefreshToken)
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	b.AccessTokenEnv = accessEnv
	if refreshEnv != nil {
		b.RefreshTokenEnv = refreshEnv
	}
	b.ExpiresAt, b.Status, b.UpdatedAt = tokenExpiresAt(now, tok.ExpiresIn), BindingStatusActive, now
	if err := s.stores.OAuth.SaveBinding(ctx, *b); err != nil {
		return "", err
	}
	return tok.AccessToken, nil
}

func (s *OAuthService) lockBinding(key string) func() {
	s.locksMu.Lock()
	entry, ok := s.bindingLocks[key]
	if !ok {
		entry = &keyedLockEntry{}
		s.bindingLocks[key] = entry
	}
	entry.refs++
	s.locksMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		s.locksMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(s.bindingLocks, key)
		}
		s.locksMu.Unlock()
	}
}

func (s *OAuthService) requireTenantPack(tenantID, packID string) (string, string, error) {
	tid, pid := strings.TrimSpace(tenantID), strings.TrimSpace(packID)
	if tid == "" || pid == "" {
		return "", "", fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	if s.stores == nil || s.stores.EnvConfigs == nil || s.stores.OAuth == nil || s.cipher == nil {
		return "", "", fmt.Errorf("%w: oauth service dependencies are not configured", ErrInvalidInput)
	}
	return tid, pid, nil
}

func (s *OAuthService) requireUserPack(tenantID, fdeUserID, packID string) (string, string, string, error) {
	tid, pid, err := s.requireTenantPack(tenantID, packID)
	if err != nil {
		return "", "", "", err
	}
	uid := strings.TrimSpace(fdeUserID)
	if uid == "" {
		return "", "", "", fmt.Errorf("%w: fde_user_id is required", ErrInvalidInput)
	}
	return tid, uid, pid, nil
}
