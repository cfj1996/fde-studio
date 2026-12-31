package oauthconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

func runDiscoveryCheck(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	state *probeState,
) CheckResult {
	start := time.Now()
	res := CheckResult{
		ID:    CheckDiscoveryRFC8414,
		Title: "RFC 8414 授权服务器元数据发现与防 Mix-Up 校验",
	}

	discURL, err := buildWellKnownURL(cfg.Issuer, "/.well-known/oauth-authorization-server")
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("build discovery URL: %v", err))
	}
	resp, err := client.doRequest(ctx, http.MethodGet, discURL, nil, "", nil)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("GET %s failed: %v", discURL, err))
	}
	if resp.Status != http.StatusOK {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("GET %s returned HTTP %d (want 200)", discURL, resp.Status))
	}

	var meta asMetadata
	if err := json.Unmarshal(resp.Body, &meta); err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("decode RFC 8414 JSON: %v", err))
	}
	if err := validateASMetadata(meta, cfg, state.issuerURL); err != nil {
		return finishCheck(res, start, StatusFailed, err.Error())
	}

	state.meta = meta
	prmNote := probePRMNote(ctx, client, cfg)
	detail := fmt.Sprintf("issuer=%s S256=ok endpoints=valid (%s)", meta.Issuer, prmNote)
	return finishCheck(res, start, StatusPassed, detail)
}

func validateASMetadata(meta asMetadata, cfg TargetConfig, issuerURL *url.URL) error {
	if meta.Issuer != cfg.Issuer {
		return fmt.Errorf("issuer mix-up detected: metadata issuer %q != configured issuer %q", meta.Issuer, cfg.Issuer)
	}
	if !slices.Contains(meta.CodeChallengeMethodsSupported, "S256") {
		return fmt.Errorf("code_challenge_methods_supported %v must include \"S256\"", meta.CodeChallengeMethodsSupported)
	}
	endpoints := []struct {
		name string
		val  string
	}{
		{"authorization_endpoint", meta.AuthorizationEndpoint},
		{"token_endpoint", meta.TokenEndpoint},
		{"revocation_endpoint", meta.RevocationEndpoint},
	}
	for _, ep := range endpoints {
		if err := validateEndpointURL(ep.val, issuerURL, cfg.AllowPrivateNet); err != nil {
			return fmt.Errorf("invalid %s: %w", ep.name, err)
		}
	}
	if len(meta.ResponseTypesSupported) > 0 && !slices.Contains(meta.ResponseTypesSupported, "code") {
		return fmt.Errorf("response_types_supported %v must include \"code\"", meta.ResponseTypesSupported)
	}
	if len(meta.GrantTypesSupported) > 0 {
		if !slices.Contains(meta.GrantTypesSupported, "authorization_code") ||
			!slices.Contains(meta.GrantTypesSupported, "refresh_token") {
			return fmt.Errorf("grant_types_supported %v must include authorization_code and refresh_token", meta.GrantTypesSupported)
		}
	}
	return nil
}

func probePRMNote(ctx context.Context, client *probeClient, cfg TargetConfig) string {
	prmURL, err := buildWellKnownURL(cfg.Resource, "/.well-known/oauth-protected-resource")
	if err != nil {
		return "PRM=skipped"
	}
	resp, err := client.doRequest(ctx, http.MethodGet, prmURL, nil, "", nil)
	if err != nil || resp.Status != http.StatusOK {
		return "PRM=unavailable"
	}
	var prm prmMetadata
	if err := json.Unmarshal(resp.Body, &prm); err != nil {
		return "PRM=invalid_json"
	}
	if slices.Contains(prm.AuthorizationServers, cfg.Issuer) {
		return "PRM=available(issuer_matched)"
	}
	return "PRM=available(issuer_unlisted)"
}

func runAuthorizeCheck(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	state *probeState,
) CheckResult {
	start := time.Now()
	res := CheckResult{
		ID:    CheckAuthorizePKCERedirect,
		Title: "OAuth 2.1 授权端点 PKCE S256、redirect_uri 精确匹配与 RFC 9207 iss 校验",
	}

	var failures []string
	if err := probeMissingCodeChallenge(ctx, client, cfg, state.meta.AuthorizationEndpoint); err != nil {
		failures = append(failures, err.Error())
	}
	if err := probePlainPKCE(ctx, client, cfg, state.meta.AuthorizationEndpoint); err != nil {
		failures = append(failures, err.Error())
	}
	if err := probeTamperedRedirectURI(ctx, client, cfg, state.meta.AuthorizationEndpoint); err != nil {
		failures = append(failures, err.Error())
	}

	grant, err := obtainAuthCode(ctx, client, cfg, state.meta.AuthorizationEndpoint)
	if err != nil {
		failures = append(failures, fmt.Sprintf("positive S256 authorize failed: %v", err))
	} else {
		state.initialGrant = &grant
	}

	if len(failures) > 0 {
		return finishCheck(res, start, StatusFailed, strings.Join(failures, "; "))
	}
	return finishCheck(res, start, StatusPassed, "rejected missing/plain PKCE and tampered redirect_uri; positive S256 callback verified code, state, and RFC 9207 iss")
}

func probeMissingCodeChallenge(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	authEndpoint string,
) error {
	st, err := generateState()
	if err != nil {
		return err
	}
	u, err := buildAuthorizeURL(authEndpoint, cfg, cfg.RedirectURI, st, "", "")
	if err != nil {
		return err
	}
	resp, err := client.doRequest(ctx, http.MethodGet, u, nil, "", cfg.AuthorizeHeaders)
	if err != nil {
		return fmt.Errorf("missing code_challenge probe request error: %w", err)
	}
	return verifyAuthorizeRejected(resp, cfg.RedirectURI, "missing code_challenge")
}

func probePlainPKCE(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	authEndpoint string,
) error {
	st, err := generateState()
	if err != nil {
		return err
	}
	verifier, err := generateCodeVerifier()
	if err != nil {
		return err
	}
	u, err := buildAuthorizeURL(authEndpoint, cfg, cfg.RedirectURI, st, verifier, "plain")
	if err != nil {
		return err
	}
	resp, err := client.doRequest(ctx, http.MethodGet, u, nil, "", cfg.AuthorizeHeaders)
	if err != nil {
		return fmt.Errorf("plain PKCE probe request error: %w", err)
	}
	return verifyAuthorizeRejected(resp, cfg.RedirectURI, "code_challenge_method=plain")
}

func probeTamperedRedirectURI(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	authEndpoint string,
) error {
	tampered, err := tamperRedirectURI(cfg.RedirectURI)
	if err != nil {
		return err
	}
	st, err := generateState()
	if err != nil {
		return err
	}
	verifier, err := generateCodeVerifier()
	if err != nil {
		return err
	}
	challenge := computeS256Challenge(verifier)
	u, err := buildAuthorizeURL(authEndpoint, cfg, tampered, st, challenge, "S256")
	if err != nil {
		return err
	}
	resp, err := client.doRequest(ctx, http.MethodGet, u, nil, "", cfg.AuthorizeHeaders)
	if err != nil {
		return fmt.Errorf("tampered redirect_uri probe request error: %w", err)
	}
	if resp.Status >= 300 && resp.Status < 400 {
		return fmt.Errorf("tampered redirect_uri caused HTTP %d redirect to %q (open redirect risk)", resp.Status, resp.Headers.Get("Location"))
	}
	if resp.Status < 400 || resp.Status >= 500 {
		return fmt.Errorf("tampered redirect_uri returned HTTP %d (expected 4xx rejection)", resp.Status)
	}
	return nil
}

func verifyAuthorizeRejected(resp *probeResponse, expectedRedirect, probeName string) error {
	if resp.Status >= 400 && resp.Status < 500 {
		return nil
	}
	if resp.Status >= 300 && resp.Status < 400 {
		loc := resp.Headers.Get("Location")
		parsed, err := url.Parse(loc)
		if err != nil {
			return fmt.Errorf("%s probe returned malformed redirect Location %q", probeName, loc)
		}
		if parsed.Query().Get("code") != "" {
			return fmt.Errorf("server accepted %s and issued authorization code", probeName)
		}
		if !sameRedirectBase(parsed, expectedRedirect) || parsed.Query().Get("error") == "" {
			return fmt.Errorf("%s probe returned non-error redirect to %q", probeName, loc)
		}
		return nil
	}
	return fmt.Errorf("server did not reject %s (HTTP %d)", probeName, resp.Status)
}

func obtainAuthCode(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	authEndpoint string,
) (authGrant, error) {
	verifier, err := generateCodeVerifier()
	if err != nil {
		return authGrant{}, err
	}
	st, err := generateState()
	if err != nil {
		return authGrant{}, err
	}
	challenge := computeS256Challenge(verifier)
	authURL, err := buildAuthorizeURL(authEndpoint, cfg, cfg.RedirectURI, st, challenge, "S256")
	if err != nil {
		return authGrant{}, err
	}

	var callbackURL string
	if cfg.ObtainCode != nil {
		callbackURL, err = cfg.ObtainCode(ctx, authURL)
		if err != nil {
			return authGrant{}, fmt.Errorf("ObtainCode hook failed: %w", err)
		}
	} else {
		resp, reqErr := client.doRequest(ctx, http.MethodGet, authURL, nil, "", cfg.AuthorizeHeaders)
		if reqErr != nil {
			return authGrant{}, fmt.Errorf("GET authorize failed: %w", reqErr)
		}
		if resp.Status < 300 || resp.Status >= 400 {
			return authGrant{}, fmt.Errorf("authorize returned HTTP %d (expected 302 callback)", resp.Status)
		}
		callbackURL = resp.Headers.Get("Location")
	}

	code, err := validateCallbackURL(callbackURL, cfg.RedirectURI, st, cfg.Issuer)
	if err != nil {
		return authGrant{}, err
	}
	return authGrant{code: code, verifier: verifier}, nil
}

func validateCallbackURL(callbackRaw, expectedRedirect, expectedState, expectedIssuer string) (string, error) {
	if strings.TrimSpace(callbackRaw) == "" {
		return "", fmt.Errorf("callback Location is empty")
	}
	cb, err := url.Parse(callbackRaw)
	if err != nil {
		return "", fmt.Errorf("parse callback URL %q: %w", callbackRaw, err)
	}
	if !sameRedirectBase(cb, expectedRedirect) {
		return "", fmt.Errorf("callback URL %q does not match registered redirect_uri %q", callbackRaw, expectedRedirect)
	}
	q := cb.Query()
	if errCode := q.Get("error"); errCode != "" {
		return "", fmt.Errorf("authorize callback returned error=%q (%s)", errCode, q.Get("error_description"))
	}
	code := q.Get("code")
	if code == "" {
		return "", fmt.Errorf("authorize callback missing code parameter")
	}
	if gotState := q.Get("state"); gotState != expectedState {
		return "", fmt.Errorf("callback state mismatch: got %q, want %q", gotState, expectedState)
	}
	if gotIss := q.Get("iss"); gotIss != expectedIssuer {
		return "", fmt.Errorf("RFC 9207 callback iss mismatch: got %q, want %q", gotIss, expectedIssuer)
	}
	return code, nil
}

func buildAuthorizeURL(
	authEndpoint string,
	cfg TargetConfig,
	redirectURI string,
	state string,
	challenge string,
	challengeMethod string,
) (string, error) {
	u, err := url.Parse(authEndpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", cfg.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	if len(cfg.Scopes) > 0 {
		q.Set("scope", strings.Join(cfg.Scopes, " "))
	}
	if cfg.Resource != "" {
		q.Set("resource", cfg.Resource)
	}
	if challenge != "" {
		q.Set("code_challenge", challenge)
	}
	if challengeMethod != "" {
		q.Set("code_challenge_method", challengeMethod)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func tamperRedirectURI(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/evil"
	return u.String(), nil
}

func sameRedirectBase(actual *url.URL, expectedRaw string) bool {
	exp, err := url.Parse(expectedRaw)
	if err != nil || actual == nil {
		return false
	}
	return actual.Scheme == exp.Scheme &&
		actual.Host == exp.Host &&
		actual.Path == exp.Path
}
