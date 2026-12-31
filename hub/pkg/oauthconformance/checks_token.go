package oauthconformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func runTokenExchangeCheck(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	state *probeState,
) CheckResult {
	start := time.Now()
	res := CheckResult{
		ID:    CheckTokenExchangeReplay,
		Title: "Token 交换 PKCE 校验、RFC 8707 resource 绑定与授权码单次消费防重放",
	}

	grant, err := acquireInitialOrFreshGrant(ctx, client, cfg, state)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("obtain authorization code: %v", err))
	}

	wrongVerifier, err := generateCodeVerifier()
	if err != nil {
		return finishCheck(res, start, StatusFailed, err.Error())
	}
	badStatus, badTok, err := exchangeAuthCode(ctx, client, cfg, state.meta.TokenEndpoint, grant.code, wrongVerifier)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("wrong verifier request failed: %v", err))
	}
	if (badStatus != http.StatusBadRequest && badStatus != http.StatusUnauthorized) || badTok.AccessToken != "" {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("wrong code_verifier not rejected properly (HTTP %d)", badStatus))
	}

	okStatus, tok, err := exchangeAuthCode(ctx, client, cfg, state.meta.TokenEndpoint, grant.code, grant.verifier)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("valid code exchange request failed: %v", err))
	}
	if okStatus != http.StatusOK && cfg.ObtainCode == nil {
		// Some strict servers burn the authorization code on a failed verifier probe; retry once with a fresh code.
		if fresh, ferr := obtainAuthCode(ctx, client, cfg, state.meta.AuthorizationEndpoint); ferr == nil {
			grant = fresh
			okStatus, tok, err = exchangeAuthCode(ctx, client, cfg, state.meta.TokenEndpoint, grant.code, grant.verifier)
			if err != nil {
				return finishCheck(res, start, StatusFailed, fmt.Sprintf("valid code exchange retry failed: %v", err))
			}
		}
	}
	if okStatus != http.StatusOK || tok.AccessToken == "" || tok.RefreshToken == "" {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("valid code exchange failed: HTTP %d error=%q", okStatus, tok.Error))
	}

	replayStatus, replayTok, err := exchangeAuthCode(ctx, client, cfg, state.meta.TokenEndpoint, grant.code, grant.verifier)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("code replay probe failed: %v", err))
	}
	if replayStatus == http.StatusOK || replayTok.AccessToken != "" {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("replayed authorization code was accepted (HTTP %d)", replayStatus))
	}
	if replayStatus != http.StatusBadRequest && replayStatus != http.StatusUnauthorized {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("replayed code returned HTTP %d (expected 400/401)", replayStatus))
	}

	return finishCheck(res, start, StatusPassed, "wrong code_verifier rejected; valid S256+resource exchange returned access+refresh tokens; code replay rejected")
}

func runRefreshRotationCheck(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	state *probeState,
) CheckResult {
	start := time.Now()
	res := CheckResult{
		ID:    CheckRefreshRotationReplay,
		Title: "Refresh Token 轮换与重放吊销整条 Family 校验",
	}

	_, rt1, err := obtainTokenPair(ctx, client, cfg, state.meta)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("obtain initial token pair: %v", err))
	}

	rotStatus, tok2, err := exchangeRefreshToken(ctx, client, cfg, state.meta.TokenEndpoint, rt1)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("refresh rotation request failed: %v", err))
	}
	if rotStatus != http.StatusOK || tok2.AccessToken == "" || tok2.RefreshToken == "" {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("refresh rotation failed: HTTP %d error=%q", rotStatus, tok2.Error))
	}
	if tok2.RefreshToken == rt1 {
		return finishCheck(res, start, StatusFailed, "refresh_token was not rotated (server returned identical refresh_token)")
	}

	permStatus, _, err := callPermissionKeys(ctx, client, state.permKeysURL, tok2.AccessToken)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("permission-keys check with rotated access_token_2 failed: %v", err))
	}
	if permStatus != http.StatusOK {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("rotated access_token_2 got HTTP %d on permission-keys (want 200)", permStatus))
	}

	repStatus, repTok, err := exchangeRefreshToken(ctx, client, cfg, state.meta.TokenEndpoint, rt1)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("stale refresh_token replay request failed: %v", err))
	}
	if (repStatus != http.StatusBadRequest && repStatus != http.StatusUnauthorized) || repTok.AccessToken != "" {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("stale refresh_token replay not rejected properly: HTTP %d", repStatus))
	}

	afterStatus, _, err := callPermissionKeys(ctx, client, state.permKeysURL, tok2.AccessToken)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("post-replay permission-keys check failed: %v", err))
	}
	if afterStatus != http.StatusUnauthorized {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("replaying stale refresh_token did not revoke access_token_2 (got HTTP %d, want 401)", afterStatus))
	}

	rt2Status, rt2Tok, err := exchangeRefreshToken(ctx, client, cfg, state.meta.TokenEndpoint, tok2.RefreshToken)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("post-replay refresh_token_2 check failed: %v", err))
	}
	if rt2Status == http.StatusOK || rt2Tok.AccessToken != "" {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("replaying stale refresh_token did not revoke refresh_token_2 (got HTTP %d)", rt2Status))
	}

	return finishCheck(res, start, StatusPassed, "refresh_token rotated, stale replay rejected, and entire token family (access_token_2 + refresh_token_2) revoked immediately")
}

func runRevokeCheck(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	state *probeState,
) CheckResult {
	start := time.Now()
	res := CheckResult{
		ID:    CheckRevokeRFC7009,
		Title: "RFC 7009 Token 吊销与即时失效校验",
	}

	at, rt, err := obtainTokenPair(ctx, client, cfg, state.meta)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("obtain token pair: %v", err))
	}

	preStatus, _, err := callPermissionKeys(ctx, client, state.permKeysURL, at)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("pre-revoke permission-keys failed: %v", err))
	}
	if preStatus != http.StatusOK {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("fresh access_token got HTTP %d before revoke (want 200)", preStatus))
	}

	form := url.Values{
		"token":           {at},
		"token_type_hint": {"access_token"},
	}
	revResp, err := client.postForm(ctx, state.meta.RevocationEndpoint, form, cfg)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("POST revocation_endpoint failed: %v", err))
	}
	if revResp.Status != http.StatusOK {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("revocation_endpoint returned HTTP %d (want 200)", revResp.Status))
	}

	postStatus, _, err := callPermissionKeys(ctx, client, state.permKeysURL, at)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("post-revoke permission-keys failed: %v", err))
	}
	if postStatus != http.StatusUnauthorized {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("revoked access_token still returned HTTP %d (want 401)", postStatus))
	}

	// Best-effort cleanup of the paired refresh_token.
	_, _ = client.postForm(ctx, state.meta.RevocationEndpoint, url.Values{
		"token":           {rt},
		"token_type_hint": {"refresh_token"},
	}, cfg)

	return finishCheck(res, start, StatusPassed, "revocation_endpoint returned 200 and revoked access_token immediately received 401")
}

func runPermissionKeysCheck(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	state *probeState,
) CheckResult {
	start := time.Now()
	res := CheckResult{
		ID:    CheckPermissionKeysContract,
		Title: "权限 Key 接口响应契约与未授权 401 校验",
	}

	unauthStatus, _, err := callPermissionKeys(ctx, client, state.permKeysURL, "")
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("unauthenticated GET permission-keys failed: %v", err))
	}
	if unauthStatus != http.StatusUnauthorized {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("unauthenticated permission-keys returned HTTP %d (want 401)", unauthStatus))
	}

	at, _, err := obtainTokenPair(ctx, client, cfg, state.meta)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("obtain token pair: %v", err))
	}
	status, body, err := callPermissionKeys(ctx, client, state.permKeysURL, at)
	if err != nil {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("authenticated GET permission-keys failed: %v", err))
	}
	if status != http.StatusOK {
		return finishCheck(res, start, StatusFailed, fmt.Sprintf("authenticated permission-keys returned HTTP %d (want 200)", status))
	}
	userID, keys, err := parsePermissionKeysBody(body)
	if err != nil {
		return finishCheck(res, start, StatusFailed, err.Error())
	}

	return finishCheck(res, start, StatusPassed, fmt.Sprintf("unauth=401; authenticated=200 user_id=%q keys=%d", userID, len(keys)))
}

func acquireInitialOrFreshGrant(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	state *probeState,
) (authGrant, error) {
	if state.initialGrant != nil {
		g := *state.initialGrant
		state.initialGrant = nil
		return g, nil
	}
	return obtainAuthCode(ctx, client, cfg, state.meta.AuthorizationEndpoint)
}

func obtainTokenPair(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	meta asMetadata,
) (string, string, error) {
	grant, err := obtainAuthCode(ctx, client, cfg, meta.AuthorizationEndpoint)
	if err != nil {
		return "", "", err
	}
	status, tok, err := exchangeAuthCode(ctx, client, cfg, meta.TokenEndpoint, grant.code, grant.verifier)
	if err != nil {
		return "", "", err
	}
	if status != http.StatusOK || tok.AccessToken == "" || tok.RefreshToken == "" {
		return "", "", fmt.Errorf("token exchange returned HTTP %d error=%q", status, tok.Error)
	}
	return tok.AccessToken, tok.RefreshToken, nil
}

func exchangeAuthCode(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	tokenEndpoint string,
	code string,
	verifier string,
) (int, tokenResponse, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {cfg.RedirectURI},
		"code_verifier": {verifier},
	}
	if cfg.Resource != "" {
		form.Set("resource", cfg.Resource)
	}
	return postTokenForm(ctx, client, tokenEndpoint, form, cfg)
}

func exchangeRefreshToken(
	ctx context.Context,
	client *probeClient,
	cfg TargetConfig,
	tokenEndpoint string,
	refreshToken string,
) (int, tokenResponse, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	}
	if cfg.Resource != "" {
		form.Set("resource", cfg.Resource)
	}
	return postTokenForm(ctx, client, tokenEndpoint, form, cfg)
}

func postTokenForm(
	ctx context.Context,
	client *probeClient,
	tokenEndpoint string,
	form url.Values,
	cfg TargetConfig,
) (int, tokenResponse, error) {
	resp, err := client.postForm(ctx, tokenEndpoint, form, cfg)
	if err != nil {
		return 0, tokenResponse{}, err
	}
	var tok tokenResponse
	if len(resp.Body) > 0 {
		_ = json.Unmarshal(resp.Body, &tok)
	}
	return resp.Status, tok, nil
}

func callPermissionKeys(
	ctx context.Context,
	client *probeClient,
	permURL string,
	bearerToken string,
) (int, []byte, error) {
	var headers map[string]string
	if bearerToken != "" {
		headers = map[string]string{"Authorization": "Bearer " + bearerToken}
	}
	resp, err := client.doRequest(ctx, http.MethodGet, permURL, nil, "", headers)
	if err != nil {
		return 0, nil, err
	}
	return resp.Status, resp.Body, nil
}

func parsePermissionKeysBody(body []byte) (string, []string, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return "", nil, fmt.Errorf("permission-keys response is not a JSON object: %w", err)
	}
	rawUID, ok := raw["user_id"]
	if !ok {
		return "", nil, fmt.Errorf("permission-keys response missing user_id field")
	}
	var userID string
	if err := json.Unmarshal(rawUID, &userID); err != nil || strings.TrimSpace(userID) == "" {
		return "", nil, fmt.Errorf("permission-keys user_id must be a non-empty string")
	}
	rawKeys, ok := raw["permission_keys"]
	if !ok {
		return "", nil, fmt.Errorf("permission-keys response missing permission_keys field")
	}
	trimmed := strings.TrimSpace(string(rawKeys))
	if trimmed == "" || trimmed == "null" {
		return "", nil, fmt.Errorf("permission-keys permission_keys must be a JSON string array, not null")
	}
	var keys []string
	if err := json.Unmarshal(rawKeys, &keys); err != nil {
		return "", nil, fmt.Errorf("permission-keys permission_keys must be []string: %w", err)
	}
	return userID, keys, nil
}
