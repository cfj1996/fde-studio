package oauthconformance

import (
	"context"
	"time"
)

// Run executes all six OAuth 2.1 + PKCE + permission-keys conformance checks against cfg
// and returns a deterministic Report. Configuration validation errors return (nil, err).
func Run(ctx context.Context, cfg TargetConfig) (*Report, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	normCfg, issuerURL, permKeysURL, err := cfg.normalize()
	if err != nil {
		return nil, err
	}

	client := newProbeClient(normCfg)
	state := &probeState{
		issuerURL:   issuerURL,
		permKeysURL: permKeysURL,
	}

	checks := make([]CheckResult, 0, 6)
	c1 := runDiscoveryCheck(ctx, client, normCfg, state)
	checks = append(checks, c1)

	if c1.Status != StatusPassed {
		checks = append(checks, skippedDependentChecks("skipped: discovery_rfc8414 did not pass")...)
		return &Report{Passed: false, Checks: checks}, nil
	}

	checks = append(checks,
		runAuthorizeCheck(ctx, client, normCfg, state),
		runTokenExchangeCheck(ctx, client, normCfg, state),
		runRefreshRotationCheck(ctx, client, normCfg, state),
		runRevokeCheck(ctx, client, normCfg, state),
		runPermissionKeysCheck(ctx, client, normCfg, state),
	)

	passed := true
	for _, c := range checks {
		if c.Status != StatusPassed {
			passed = false
			break
		}
	}
	return &Report{
		Passed: passed,
		Checks: checks,
	}, nil
}

func finishCheck(res CheckResult, start time.Time, status CheckStatus, detail string) CheckResult {
	res.Status = status
	res.Duration = time.Since(start)
	res.Detail = detail
	return res
}

func skippedDependentChecks(reason string) []CheckResult {
	defs := []struct {
		id    string
		title string
	}{
		{CheckAuthorizePKCERedirect, "OAuth 2.1 授权端点 PKCE S256、redirect_uri 精确匹配与 RFC 9207 iss 校验"},
		{CheckTokenExchangeReplay, "Token 交换 PKCE 校验、RFC 8707 resource 绑定与授权码单次消费防重放"},
		{CheckRefreshRotationReplay, "Refresh Token 轮换与重放吊销整条 Family 校验"},
		{CheckRevokeRFC7009, "RFC 7009 Token 吊销与即时失效校验"},
		{CheckPermissionKeysContract, "权限 Key 接口响应契约与未授权 401 校验"},
	}
	out := make([]CheckResult, 0, len(defs))
	for _, d := range defs {
		out = append(out, CheckResult{
			ID:     d.id,
			Title:  d.title,
			Status: StatusSkipped,
			Detail: reason,
		})
	}
	return out
}
