package auth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var (
	// ErrMissingToken is returned when no Bearer token was supplied.
	ErrMissingToken = errors.New("auth: missing bearer token")
	// ErrInvalidToken is returned when JWT parsing or signature verification fails.
	ErrInvalidToken = errors.New("auth: invalid token")
	// ErrUnsupportedAlgorithm is returned for any non-RS256 JWT algorithm (blocks alg=none and HS256 downgrade).
	ErrUnsupportedAlgorithm = errors.New("auth: unsupported JWT algorithm (RS256 required)")
	// ErrInvalidAudience is returned when RFC 8707 aud does not bind to CanonicalResourceURI.
	ErrInvalidAudience = errors.New("auth: invalid token audience")
	// ErrApproveScopeForbiddenOnMCP is returned when a token carrying approve scope or approval_session hits MCP.
	ErrApproveScopeForbiddenOnMCP = errors.New("auth: approve scope is strictly forbidden on MCP endpoints")
	// ErrInvalidTokenUse is returned when an approval call receives a non-approval_session token.
	ErrInvalidTokenUse = errors.New("auth: token_use must be approval_session")
	// ErrChangeIDMismatch is returned when an approval token's change_id does not match the target ChangePlan.
	ErrChangeIDMismatch = errors.New("auth: approval token change_id mismatch")
	// ErrSiteMismatch is returned when an approval token's site does not authorize the target site.
	ErrSiteMismatch = errors.New("auth: approval token site mismatch")
	// ErrMissingApproveScope is returned when an approval token lacks the required :approve scope.
	ErrMissingApproveScope = errors.New("auth: missing required approve scope")
	// ErrTokenRevoked is returned when the user's policy epoch (pe) exceeds the token's pe claim.
	ErrTokenRevoked = errors.New("auth: token revoked by policy epoch")
	// ErrKillSwitchBlocked is returned when a matching global/pack/capability kill-switch blocks the operation.
	ErrKillSwitchBlocked = errors.New("auth: blocked by active kill-switch")
	// ErrUnknownKeyID is returned when the JWT kid is not found in the JWKS provider.
	ErrUnknownKeyID = errors.New("auth: unknown JWKS kid")
)

// Principal represents the verified caller identity extracted from an OAuth 2.1 RS256 JWT.
type Principal struct {
	Sub          string              `json:"sub"`
	ClientID     string              `json:"client_id"`
	TrustTier    string              `json:"trust_tier"`
	SiteID       string              `json:"site_id"`
	AllowedSites []string            `json:"allowed_sites,omitempty"`
	Scopes       []string            `json:"scopes,omitempty"`
	PolicyEpoch  int64               `json:"pe"`
	JTI          string              `json:"jti"`
	TokenUse     string              `json:"token_use,omitempty"`
	ChangeID     string              `json:"change_id,omitempty"`
	RawToken     string              `json:"-"` // NEVER forwarded downstream; stripped by DownstreamAuthProvider
	DataScopes   map[string][]string `json:"data_scopes,omitempty"`
}

// ProtectedResourceMetadata is the RFC 9728 discovery payload served at /.well-known/oauth-protected-resource.
type ProtectedResourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	ScopesSupported        []string `json:"scopes_supported,omitempty"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
}

// KeyProvider resolves RSA public keys by JWT "kid" header.
type KeyProvider interface {
	GetPublicKey(ctx context.Context, kid string) (*rsa.PublicKey, error)
}

// StaticJWKSProvider serves a fixed in-memory map of kid -> *rsa.PublicKey.
type StaticJWKSProvider struct {
	mu   sync.RWMutex
	keys map[string]*rsa.PublicKey
}

// NewStaticJWKSProvider constructs a StaticJWKSProvider from a key map.
func NewStaticJWKSProvider(keys map[string]*rsa.PublicKey) *StaticJWKSProvider {
	cp := make(map[string]*rsa.PublicKey, len(keys))
	for k, v := range keys {
		cp[k] = v
	}
	return &StaticJWKSProvider{keys: cp}
}

func (p *StaticJWKSProvider) GetPublicKey(_ context.Context, kid string) (*rsa.PublicKey, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if k, ok := p.keys[kid]; ok {
		return k, nil
	}
	if kid == "" && len(p.keys) == 1 {
		for _, k := range p.keys {
			return k, nil
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknownKeyID, kid)
}

// RemoteJWKSProvider fetches and caches RSA public keys from an OIDC/OAuth2 JWKS endpoint.
type RemoteJWKSProvider struct {
	jwksURL    string
	httpClient *http.Client
	ttl        time.Duration

	mu        sync.RWMutex
	keys      map[string]*rsa.PublicKey
	fetchedAt time.Time
}

// NewRemoteJWKSProvider creates a cached JWKS fetcher.
func NewRemoteJWKSProvider(jwksURL string, httpClient *http.Client, ttl time.Duration) *RemoteJWKSProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &RemoteJWKSProvider{
		jwksURL:    jwksURL,
		httpClient: httpClient,
		ttl:        ttl,
		keys:       make(map[string]*rsa.PublicKey),
	}
}

func (p *RemoteJWKSProvider) GetPublicKey(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	p.mu.RLock()
	if time.Since(p.fetchedAt) < p.ttl {
		if k, ok := p.keys[kid]; ok {
			p.mu.RUnlock()
			return k, nil
		}
	}
	p.mu.RUnlock()

	if err := p.refresh(ctx); err != nil {
		return nil, err
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	k, ok := p.keys[kid]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKeyID, kid)
	}
	return k, nil
}

func (p *RemoteJWKSProvider) refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.jwksURL, nil)
	if err != nil {
		return err
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("auth: jwks endpoint returned status %d", resp.StatusCode)
	}
	var doc struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return fmt.Errorf("auth: decode jwks: %w", err)
	}
	parsed := make(map[string]*rsa.PublicKey, len(doc.Keys))
	for _, jwk := range doc.Keys {
		if jwk.Kty != "RSA" || jwk.N == "" || jwk.E == "" {
			continue
		}
		nb, err := base64.RawURLEncoding.DecodeString(jwk.N)
		if err != nil {
			continue
		}
		eb, err := base64.RawURLEncoding.DecodeString(jwk.E)
		if err != nil {
			continue
		}
		var eInt int
		for _, b := range eb {
			eInt = eInt<<8 | int(b)
		}
		parsed[jwk.Kid] = &rsa.PublicKey{
			N: new(big.Int).SetBytes(nb),
			E: eInt,
		}
	}
	p.mu.Lock()
	p.keys = parsed
	p.fetchedAt = time.Now()
	p.mu.Unlock()
	return nil
}

// VerifierConfig configures the OAuth 2.1 Resource Server Verifier.
type VerifierConfig struct {
	CanonicalResourceURI string
	AuthorizationServers []string
	ScopesSupported      []string
	Issuer               string
	Keys                 KeyProvider
	Store                AuthStore
}

// Verifier validates RS256 OAuth 2.1 JWTs, RFC 8707 audiences, policy epochs, and 3-level kill-switches.
type Verifier struct {
	cfg VerifierConfig
}

// NewVerifier creates an OAuth 2.1 Resource Server Verifier.
func NewVerifier(cfg VerifierConfig) (*Verifier, error) {
	if strings.TrimSpace(cfg.CanonicalResourceURI) == "" {
		return nil, errors.New("auth: CanonicalResourceURI is required")
	}
	if cfg.Keys == nil {
		return nil, errors.New("auth: KeyProvider is required")
	}
	if cfg.Store == nil {
		cfg.Store = NewInMemoryAuthStore()
	}
	cfg.CanonicalResourceURI = strings.TrimRight(cfg.CanonicalResourceURI, "/")
	return &Verifier{cfg: cfg}, nil
}

// ProtectedResourceMetadataHandler serves RFC 9728 metadata at /.well-known/oauth-protected-resource.
func (v *Verifier) ProtectedResourceMetadataHandler() http.HandlerFunc {
	meta := ProtectedResourceMetadata{
		Resource:               v.cfg.CanonicalResourceURI,
		AuthorizationServers:   append([]string(nil), v.cfg.AuthorizationServers...),
		ScopesSupported:        append([]string(nil), v.cfg.ScopesSupported...),
		BearerMethodsSupported: []string{"header"},
	}
	payload, _ := json.Marshal(meta)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}
}

// Challenge401 writes an RFC 9728 HTTP 401 WWW-Authenticate challenge pointing to resource_metadata.
func (v *Verifier) Challenge401(w http.ResponseWriter) {
	metaURL := v.cfg.CanonicalResourceURI + "/.well-known/oauth-protected-resource"
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s"`, metaURL))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"unauthorized","error_description":"valid OAuth 2.1 Bearer token required"}`))
}

// ExtractBearer parses the Bearer token from an Authorization header.
func ExtractBearer(r *http.Request) (string, error) {
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if authz == "" {
		return "", ErrMissingToken
	}
	parts := strings.SplitN(authz, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
		return "", ErrInvalidToken
	}
	return strings.TrimSpace(parts[1]), nil
}

// VerifyMCPToken validates an inbound MCP Bearer JWT, rejecting any approve scope/session,
// enforcing RS256 + RFC 8707 aud + pe revocation + global kill-switch.
func (v *Verifier) VerifyMCPToken(ctx context.Context, bearer string) (*Principal, error) {
	principal, err := v.verifyBaseJWT(ctx, bearer)
	if err != nil {
		return nil, err
	}

	// Strictly enforce read/stage vs approve split: MCP tokens can NEVER carry approve scope or approval_session.
	if strings.EqualFold(principal.TokenUse, "approval_session") {
		return nil, ErrApproveScopeForbiddenOnMCP
	}
	for _, sc := range principal.Scopes {
		if isApproveScope(sc) {
			return nil, fmt.Errorf("%w: scope %q", ErrApproveScopeForbiddenOnMCP, sc)
		}
	}

	// Check global disabled kill-switch.
	if err := v.CheckKillSwitch(ctx, "", "", false); err != nil {
		return nil, err
	}
	return principal, nil
}

// VerifyApprovalToken validates a separate out-of-band human confirmation JWT.
func (v *Verifier) VerifyApprovalToken(ctx context.Context, bearer, expectedModule, expectedSite, expectedChangeID string) (*Principal, error) {
	principal, err := v.verifyBaseJWT(ctx, bearer)
	if err != nil {
		return nil, err
	}

	if principal.TokenUse != "approval_session" {
		return nil, fmt.Errorf("%w: got %q", ErrInvalidTokenUse, principal.TokenUse)
	}
	if expectedChangeID != "" && principal.ChangeID != expectedChangeID {
		return nil, fmt.Errorf("%w: token=%q expected=%q", ErrChangeIDMismatch, principal.ChangeID, expectedChangeID)
	}
	if expectedSite != "" && !principalAuthorizesSite(principal, expectedSite) {
		return nil, fmt.Errorf("%w: site=%q", ErrSiteMismatch, expectedSite)
	}
	if !principalHasApproveScope(principal, expectedModule) {
		return nil, fmt.Errorf("%w: module=%q", ErrMissingApproveScope, expectedModule)
	}

	packPrefix := expectedModule
	if idx := strings.IndexByte(expectedModule, '.'); idx > 0 {
		packPrefix = expectedModule[:idx]
	}
	if err := v.CheckKillSwitch(ctx, packPrefix, expectedModule, true); err != nil {
		return nil, err
	}

	return principal, nil
}

// CheckKillSwitch evaluates all 3 kill-switch levels (global, pack/module, capability).
// "disabled" blocks both reads and writes; "readonly" blocks writes (isWrite=true) only.
func (v *Verifier) CheckKillSwitch(ctx context.Context, packID, capabilityID string, isWrite bool) error {
	rules, err := v.cfg.Store.ListKillSwitches(ctx)
	if err != nil {
		return fmt.Errorf("auth: check kill-switch: %w", err)
	}
	for _, r := range rules {
		if !killSwitchMatches(r, packID, capabilityID) {
			continue
		}
		if r.Mode == KillSwitchModeDisabled {
			return fmt.Errorf("%w: %s (%s)", ErrKillSwitchBlocked, r.ID, r.Mode)
		}
		if r.Mode == KillSwitchModeReadonly && isWrite {
			return fmt.Errorf("%w: %s (%s)", ErrKillSwitchBlocked, r.ID, r.Mode)
		}
	}
	return nil
}

func killSwitchMatches(r KillSwitchRule, packID, capabilityID string) bool {
	switch r.Level {
	case KillSwitchLevelGlobal:
		return true
	case KillSwitchLevelPack, KillSwitchLevelModule:
		if r.Target == "" {
			return false
		}
		if packID != "" && r.Target == packID {
			return true
		}
		if capabilityID != "" && (capabilityID == r.Target || strings.HasPrefix(capabilityID, r.Target+".")) {
			return true
		}
		return false
	case KillSwitchLevelCapability:
		return capabilityID != "" && r.Target == capabilityID
	default:
		return false
	}
}

func (v *Verifier) verifyBaseJWT(ctx context.Context, bearer string) (*Principal, error) {
	raw := strings.TrimSpace(bearer)
	raw = strings.TrimPrefix(raw, "Bearer ")
	raw = strings.TrimPrefix(raw, "bearer ")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ErrMissingToken
	}

	claims := jwt.MapClaims{}
	var algErr error
	parsed, err := jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		// Strictly enforce RS256: reject alg=none, HS256, ES256, etc.
		if token.Method == nil || token.Method.Alg() != jwt.SigningMethodRS256.Alg() {
			algErr = ErrUnsupportedAlgorithm
			return nil, ErrUnsupportedAlgorithm
		}
		kid, _ := token.Header["kid"].(string)
		return v.cfg.Keys.GetPublicKey(ctx, kid)
	}, jwt.WithExpirationRequired())
	if algErr != nil {
		return nil, algErr
	}
	if err != nil || parsed == nil || !parsed.Valid {
		if errors.Is(err, ErrUnsupportedAlgorithm) {
			return nil, ErrUnsupportedAlgorithm
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}

	// Verify issuer if configured.
	if v.cfg.Issuer != "" {
		iss, _ := claims.GetIssuer()
		if iss != v.cfg.Issuer {
			return nil, fmt.Errorf("%w: issuer mismatch", ErrInvalidToken)
		}
	}

	// Verify RFC 8707 audience strictly binds to CanonicalResourceURI.
	audList, err := claims.GetAudience()
	if err != nil || !containsString(audList, v.cfg.CanonicalResourceURI) {
		return nil, fmt.Errorf("%w: expected %q", ErrInvalidAudience, v.cfg.CanonicalResourceURI)
	}

	sub, _ := claims.GetSubject()
	if strings.TrimSpace(sub) == "" {
		return nil, fmt.Errorf("%w: missing sub", ErrInvalidToken)
	}

	pe := claimInt64(claims, "pe")
	currentPE, err := v.cfg.Store.GetPolicyEpoch(ctx, sub)
	if err != nil {
		return nil, fmt.Errorf("auth: check policy epoch: %w", err)
	}
	if currentPE > pe {
		return nil, fmt.Errorf("%w: token pe=%d < current pe=%d", ErrTokenRevoked, pe, currentPE)
	}

	principal := &Principal{
		Sub:          sub,
		ClientID:     claimString(claims, "client_id"),
		TrustTier:    claimString(claims, "trust_tier"),
		SiteID:       claimString(claims, "site_id"),
		AllowedSites: claimStringSlice(claims, "allowed_sites"),
		Scopes:       extractScopes(claims),
		PolicyEpoch:  pe,
		JTI:          claimString(claims, "jti"),
		TokenUse:     claimString(claims, "token_use"),
		ChangeID:     claimString(claims, "change_id"),
		RawToken:     raw,
	}
	if principal.TrustTier == "" {
		principal.TrustTier = "EXTERNAL"
	}
	return principal, nil
}

func isApproveScope(sc string) bool {
	s := strings.ToLower(strings.TrimSpace(sc))
	return s == "approve" || strings.HasSuffix(s, ":approve")
}

func principalHasApproveScope(p *Principal, expectedModule string) bool {
	for _, sc := range p.Scopes {
		s := strings.TrimSpace(sc)
		if s == "approve" || s == "*:approve" {
			return true
		}
		if expectedModule == "" && isApproveScope(s) {
			return true
		}
		if expectedModule != "" && (s == "mod:"+expectedModule+":approve" || s == expectedModule+":approve") {
			return true
		}
	}
	return false
}

func principalAuthorizesSite(p *Principal, site string) bool {
	if p.SiteID == site {
		return true
	}
	return containsString(p.AllowedSites, site)
}

func containsString(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func claimString(m jwt.MapClaims, key string) string {
	v, _ := m[key].(string)
	return v
}

func claimInt64(m jwt.MapClaims, key string) int64 {
	switch v := m[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	default:
		return 0
	}
}

func claimStringSlice(m jwt.MapClaims, key string) []string {
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, elem := range v {
			if s, ok := elem.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func extractScopes(m jwt.MapClaims) []string {
	var out []string
	if sc, ok := m["scope"].(string); ok && strings.TrimSpace(sc) != "" {
		out = append(out, strings.Fields(sc)...)
	}
	if scList := claimStringSlice(m, "scp"); len(scList) > 0 {
		out = append(out, scList...)
	}
	if scList := claimStringSlice(m, "scopes"); len(scList) > 0 {
		out = append(out, scList...)
	}
	return out
}
