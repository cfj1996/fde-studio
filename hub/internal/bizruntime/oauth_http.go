package bizruntime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
)

const (
	wellKnownASMetadataPath = "/.well-known/oauth-authorization-server"
	maxOAuthResponseBytes   = 1 << 20 // 1 MiB
)

type asDiscoveryMetadata struct {
	Issuer                        string   `json:"issuer"`
	AuthorizationEndpoint         string   `json:"authorization_endpoint"`
	TokenEndpoint                 string   `json:"token_endpoint"`
	RevocationEndpoint            string   `json:"revocation_endpoint"`
	ResponseTypesSupported        []string `json:"response_types_supported"`
	GrantTypesSupported           []string `json:"grant_types_supported"`
	CodeChallengeMethodsSupported []string `json:"code_challenge_methods_supported"`
}

type oauthTokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int64  `json:"expires_in"`
	Scope            string `json:"scope"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type permissionKeysPayload struct {
	UserID         string   `json:"user_id"`
	PermissionKeys []string `json:"permission_keys"`
}

func (s *OAuthService) httpClientFor(allowPrivate bool) *http.Client {
	if s.customHTTP != nil {
		return s.customHTTP
	}
	if allowPrivate {
		return s.privateClient
	}
	return s.publicClient
}

func (s *OAuthService) doBoundedRequest(ctx context.Context, allowPrivate bool, method, rawURL string, body io.Reader, headers map[string]string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return 0, nil, fmt.Errorf("bizruntime: build %s %s: %w", method, rawURL, err)
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.httpClientFor(allowPrivate).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	data, err := readBoundedBody(resp.Body, maxOAuthResponseBytes)
	return resp.StatusCode, data, err
}

func resolveDiscoveryAndIssuer(rawDiscoveryURL string) (discoveryURL, expectedIssuer string, err error) {
	raw := strings.TrimSpace(rawDiscoveryURL)
	if raw == "" {
		return "", "", fmt.Errorf("%w: oauth_discovery_url is required", ErrInvalidInput)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", fmt.Errorf("%w: invalid oauth_discovery_url %q", ErrInvalidInput, raw)
	}
	cleanPath := strings.TrimSuffix(u.Path, "/")
	origin := u.Scheme + "://" + u.Host

	if strings.HasPrefix(cleanPath, wellKnownASMetadataPath) {
		suffix := strings.TrimPrefix(cleanPath, wellKnownASMetadataPath)
		return origin + cleanPath, strings.TrimRight(origin+suffix, "/"), nil
	}
	if strings.HasSuffix(cleanPath, wellKnownASMetadataPath) {
		prefix := strings.TrimSuffix(cleanPath, wellKnownASMetadataPath)
		return origin + cleanPath, strings.TrimRight(origin+prefix, "/"), nil
	}
	return origin + wellKnownASMetadataPath + cleanPath, strings.TrimRight(origin+cleanPath, "/"), nil
}

func validateOAuthEndpointURL(raw string, issuerURL *url.URL, allowPrivate bool) error {
	if err := validateEndpointURL(raw, allowPrivate, "oauth endpoint"); err != nil {
		return err
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Fragment != "" {
		return fmt.Errorf("%w: invalid oauth endpoint %q", ErrInvalidInput, raw)
	}
	if issuerURL != nil && issuerURL.Scheme == "https" && u.Scheme != "https" {
		return fmt.Errorf("%w: oauth endpoint %q downgrades https scheme", ErrInvalidInput, raw)
	}
	if issuerURL != nil && u.Scheme == "http" && !strings.EqualFold(u.Host, issuerURL.Host) {
		return fmt.Errorf("%w: plaintext http oauth endpoint %q must match issuer host", ErrInvalidInput, raw)
	}
	return nil
}

func validateRedirectURI(raw string) error {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if trimmed == "" || err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("%w: invalid redirect_uri %q", ErrInvalidInput, raw)
	}
	return nil
}

func (s *OAuthService) discoverMetadata(ctx context.Context, cfg *ProdEnvConfig) (*asDiscoveryMetadata, error) {
	discURL, expectedIssuer, err := resolveDiscoveryAndIssuer(cfg.OAuthDiscoveryURL)
	if err != nil {
		return nil, err
	}
	if err := validateOAuthEndpointURL(discURL, nil, cfg.AllowPrivateNet); err != nil {
		return nil, err
	}
	issuerURL, err := url.Parse(expectedIssuer)
	if err != nil {
		return nil, fmt.Errorf("%w: parse issuer %q: %v", ErrInvalidInput, expectedIssuer, err)
	}
	status, body, err := s.doBoundedRequest(ctx, cfg.AllowPrivateNet, http.MethodGet, discURL, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("bizruntime: fetch RFC 8414 metadata: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("bizruntime: discovery %s returned HTTP %d", discURL, status)
	}
	var meta asDiscoveryMetadata
	if err := json.Unmarshal(body, &meta); err != nil {
		return nil, fmt.Errorf("bizruntime: decode RFC 8414 metadata: %w", err)
	}
	if err := validateDiscoveredMetadata(&meta, expectedIssuer, issuerURL, cfg.AllowPrivateNet); err != nil {
		return nil, err
	}
	return &meta, nil
}

func validateDiscoveredMetadata(meta *asDiscoveryMetadata, expectedIssuer string, issuerURL *url.URL, allowPrivate bool) error {
	if meta.Issuer != expectedIssuer {
		return fmt.Errorf("%w: metadata issuer %q != configured %q", ErrIssuerMismatch, meta.Issuer, expectedIssuer)
	}
	if !slices.Contains(meta.CodeChallengeMethodsSupported, "S256") {
		return fmt.Errorf("%w: authorization server must support PKCE S256", ErrInvalidInput)
	}
	for _, ep := range []struct {
		name, val string
		optional  bool
	}{
		{"authorization_endpoint", meta.AuthorizationEndpoint, false},
		{"token_endpoint", meta.TokenEndpoint, false},
		{"revocation_endpoint", meta.RevocationEndpoint, true},
	} {
		if ep.optional && strings.TrimSpace(ep.val) == "" {
			continue
		}
		if err := validateOAuthEndpointURL(ep.val, issuerURL, allowPrivate); err != nil {
			return fmt.Errorf("invalid %s: %w", ep.name, err)
		}
	}
	return nil
}

func (s *OAuthService) postTokenEndpoint(ctx context.Context, cfg *ProdEnvConfig, tokenEndpoint string, form url.Values, clientSecret string) (int, oauthTokenResponse, error) {
	vals := make(url.Values, len(form)+2)
	for k, v := range form {
		vals[k] = append([]string(nil), v...)
	}
	vals.Set("client_id", cfg.OAuthClientID)
	if clientSecret != "" {
		vals.Set("client_secret", clientSecret)
	}
	headers := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	status, body, err := s.doBoundedRequest(ctx, cfg.AllowPrivateNet, http.MethodPost, tokenEndpoint, strings.NewReader(vals.Encode()), headers)
	if err != nil {
		return status, oauthTokenResponse{}, fmt.Errorf("bizruntime: token endpoint request: %w", err)
	}
	var tok oauthTokenResponse
	if len(body) > 0 {
		_ = json.Unmarshal(body, &tok)
	}
	return status, tok, nil
}

func (s *OAuthService) exchangeAuthCode(ctx context.Context, cfg *ProdEnvConfig, tokenEndpoint string, st *OAuthStateRecord, code string) (oauthTokenResponse, error) {
	verifierBytes, err := s.cipher.Decrypt(&st.CodeVerifierEnv, pkceVerifierAAD(st.TenantID, st.FDEUserID, st.PackID))
	if err != nil {
		return oauthTokenResponse{}, fmt.Errorf("bizruntime: decrypt pkce verifier: %w", err)
	}
	defer zeroBytes(verifierBytes)

	secretBytes, err := s.decryptClientSecret(cfg)
	if err != nil {
		return oauthTokenResponse{}, err
	}
	defer zeroBytes(secretBytes)

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {st.RedirectURI},
		"code_verifier": {string(verifierBytes)},
	}
	if res := strings.TrimSpace(st.Resource); res != "" {
		form.Set("resource", res)
	}
	status, tok, err := s.postTokenEndpoint(ctx, cfg, tokenEndpoint, form, string(secretBytes))
	if err != nil {
		return oauthTokenResponse{}, err
	}
	if status != http.StatusOK || strings.TrimSpace(tok.AccessToken) == "" {
		return oauthTokenResponse{}, fmt.Errorf("bizruntime: token exchange failed (HTTP %d, error=%q)", status, tok.Error)
	}
	return tok, nil
}

func (s *OAuthService) exchangeRefreshGrant(ctx context.Context, cfg *ProdEnvConfig, tokenEndpoint, refreshToken, resource string) (int, oauthTokenResponse, error) {
	secretBytes, err := s.decryptClientSecret(cfg)
	if err != nil {
		return 0, oauthTokenResponse{}, err
	}
	defer zeroBytes(secretBytes)

	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}}
	if res := strings.TrimSpace(resource); res != "" {
		form.Set("resource", res)
	}
	return s.postTokenEndpoint(ctx, cfg, tokenEndpoint, form, string(secretBytes))
}

func (s *OAuthService) bestEffortUpstreamRevoke(ctx context.Context, tenantID, fdeUserID, packID string, b *EmployeeOAuthBinding) {
	cfg, err := s.stores.EnvConfigs.GetEnvConfig(ctx, tenantID, packID)
	if err != nil || strings.TrimSpace(cfg.OAuthDiscoveryURL) == "" {
		return
	}
	meta, err := s.discoverMetadata(ctx, cfg)
	if err != nil || strings.TrimSpace(meta.RevocationEndpoint) == "" {
		return
	}
	secretBytes, err := s.decryptClientSecret(cfg)
	if err != nil {
		return
	}
	defer zeroBytes(secretBytes)
	secret := string(secretBytes)
	aad := oauthTokenAAD(tenantID, fdeUserID, packID)

	for _, item := range []struct {
		env  *security.EncryptedEnvelope
		hint string
	}{{b.RefreshTokenEnv, "refresh_token"}, {b.AccessTokenEnv, "access_token"}} {
		if item.env == nil {
			continue
		}
		if plain, decErr := s.cipher.Decrypt(item.env, aad); decErr == nil {
			s.revokeUpstreamToken(ctx, cfg, meta.RevocationEndpoint, string(plain), item.hint, secret)
			zeroBytes(plain)
		}
	}
}

func (s *OAuthService) revokeUpstreamToken(ctx context.Context, cfg *ProdEnvConfig, revokeEndpoint, token, hint, clientSecret string) {
	if strings.TrimSpace(revokeEndpoint) == "" || strings.TrimSpace(token) == "" {
		return
	}
	vals := url.Values{"token": {token}, "token_type_hint": {hint}, "client_id": {cfg.OAuthClientID}}
	if clientSecret != "" {
		vals.Set("client_secret", clientSecret)
	}
	headers := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	_, _, _ = s.doBoundedRequest(ctx, cfg.AllowPrivateNet, http.MethodPost, revokeEndpoint, strings.NewReader(vals.Encode()), headers)
}

func (s *OAuthService) fetchUpstreamUserID(ctx context.Context, cfg *ProdEnvConfig, accessToken string) (string, error) {
	permURL, err := joinURLPath(cfg.BaseURL, normalizePermissionKeysPath(cfg.PermissionKeysPath))
	if err != nil {
		return "", err
	}
	if err := validateOAuthEndpointURL(permURL, nil, cfg.AllowPrivateNet); err != nil {
		return "", err
	}
	headers := map[string]string{"Authorization": "Bearer " + accessToken}
	status, body, err := s.doBoundedRequest(ctx, cfg.AllowPrivateNet, http.MethodGet, permURL, nil, headers)
	if err != nil {
		return "", fmt.Errorf("bizruntime: call permission-keys: %w", err)
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("bizruntime: permission-keys returned HTTP %d", status)
	}
	var payload permissionKeysPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("bizruntime: decode permission-keys response: %w", err)
	}
	if uid := strings.TrimSpace(payload.UserID); uid != "" {
		return uid, nil
	}
	return "", errors.New("bizruntime: permission-keys response missing user_id")
}

func (s *OAuthService) resolveClientSecretEnvelope(ctx context.Context, tenantID, packID, plainSecret string) (*security.EncryptedEnvelope, error) {
	if trimmed := strings.TrimSpace(plainSecret); trimmed != "" {
		env, err := s.cipher.Encrypt([]byte(trimmed), clientSecretAAD(tenantID, packID))
		if err != nil {
			return nil, fmt.Errorf("bizruntime: encrypt oauth_client_secret: %w", err)
		}
		return env, nil
	}
	prev, err := s.stores.EnvConfigs.GetEnvConfig(ctx, tenantID, packID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return prev.OAuthClientSecretEnv, nil
}

func (s *OAuthService) decryptClientSecret(cfg *ProdEnvConfig) ([]byte, error) {
	if cfg == nil || cfg.OAuthClientSecretEnv == nil {
		return nil, nil
	}
	plain, err := s.cipher.Decrypt(cfg.OAuthClientSecretEnv, clientSecretAAD(cfg.TenantID, cfg.PackID))
	if err != nil {
		return nil, fmt.Errorf("bizruntime: decrypt oauth_client_secret: %w", err)
	}
	return plain, nil
}

func (s *OAuthService) decryptAccessToken(env *security.EncryptedEnvelope, aad []byte) (string, error) {
	plain, err := s.cipher.Decrypt(env, aad)
	if err != nil {
		return "", fmt.Errorf("bizruntime: decrypt access token: %w", err)
	}
	defer zeroBytes(plain)
	return string(plain), nil
}

func (s *OAuthService) encryptBindingTokens(tenantID, fdeUserID, packID, accessToken, refreshToken string) (*security.EncryptedEnvelope, *security.EncryptedEnvelope, error) {
	aad := oauthTokenAAD(tenantID, fdeUserID, packID)
	accessEnv, err := s.cipher.Encrypt([]byte(accessToken), aad)
	if err != nil {
		return nil, nil, fmt.Errorf("bizruntime: encrypt access token: %w", err)
	}
	var refreshEnv *security.EncryptedEnvelope
	if strings.TrimSpace(refreshToken) != "" {
		refreshEnv, err = s.cipher.Encrypt([]byte(refreshToken), aad)
		if err != nil {
			return nil, nil, fmt.Errorf("bizruntime: encrypt refresh token: %w", err)
		}
	}
	return accessEnv, refreshEnv, nil
}

func buildAuthorizeRedirectURL(authEndpoint string, cfg *ProdEnvConfig, redirectURI, challenge, state string) (string, error) {
	u, err := url.Parse(authEndpoint)
	if err != nil {
		return "", fmt.Errorf("bizruntime: parse authorization_endpoint: %w", err)
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", cfg.OAuthClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("state", state)
	if res := strings.TrimSpace(cfg.BaseURL); res != "" {
		q.Set("resource", res)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func joinURLPath(baseRaw, relPath string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(baseRaw))
	if err != nil {
		return "", fmt.Errorf("%w: invalid base_url %q", ErrInvalidInput, baseRaw)
	}
	out := *u
	out.Path = strings.TrimSuffix(u.Path, "/") + relPath
	out.RawPath, out.RawQuery, out.Fragment = "", "", ""
	return out.String(), nil
}

func generateRandomBase64URL(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("bizruntime: crypto/rand failure: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func computePKCES256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func readBoundedBody(r io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("bizruntime: read response body: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("bizruntime: response body exceeds %d bytes", maxBytes)
	}
	return data, nil
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func clientSecretAAD(tenantID, packID string) []byte {
	return []byte(tenantID + "|" + packID + "|oauth_client_secret")
}

func pkceVerifierAAD(tenantID, fdeUserID, packID string) []byte {
	return []byte(tenantID + "|" + fdeUserID + "|" + packID + "|pkce_verifier")
}

func oauthTokenAAD(tenantID, fdeUserID, packID string) []byte {
	return []byte(tenantID + "|" + fdeUserID + "|" + packID + "|oauth_token")
}

func bindingLockKey(tenantID, fdeUserID, packID string) string {
	return tenantID + "|" + fdeUserID + "|" + packID
}

func normalizePermissionKeysPath(p string) string {
	if trimmed := strings.TrimSpace(p); trimmed != "" {
		return trimmed
	}
	return defaultPermissionKeysPath
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func firstNonBlank(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func tokenExpiresAt(now time.Time, expiresInSec int64) time.Time {
	if expiresInSec > 0 {
		return now.Add(time.Duration(expiresInSec) * time.Second)
	}
	return now.Add(defaultTokenFallbackTTL)
}
