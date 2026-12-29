package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnforceLiveTarget_AllowlistBareIPAndMethod(t *testing.T) {
	cfg := LiveGuardConfig{
		Env:              "staging",
		AllowedTestHosts: []string{"test-wms.internal", "*.staging.corp.internal"},
	}

	if err := cfg.EnforceLiveTarget("https://test-wms.internal/api/stock", http.MethodGet, "query"); err != nil {
		t.Fatalf("expected allowed host GET to pass, got %v", err)
	}

	if err := cfg.EnforceLiveTarget("https://prod-wms.corp.com/api/stock", http.MethodPost, "mutation"); err == nil || !strings.Contains(err.Error(), "HOST_NOT_IN_ALLOWLIST") {
		t.Fatalf("expected HOST_NOT_IN_ALLOWLIST, got %v", err)
	}

	if err := cfg.EnforceLiveTarget("http://169.254.169.254/latest/meta-data/", http.MethodGet, "query"); err == nil || !strings.Contains(err.Error(), "BARE_IP_FORBIDDEN") {
		t.Fatalf("expected BARE_IP_FORBIDDEN for metadata IP, got %v", err)
	}

	if err := cfg.EnforceLiveTarget("https://test-wms.internal/api/stock/adjust", http.MethodPost, "query"); err == nil || !strings.Contains(err.Error(), "DISGUISED_MUTATION_BLOCKED") {
		t.Fatalf("expected DISGUISED_MUTATION_BLOCKED for POST declared as query, got %v", err)
	}

	prodCfg := LiveGuardConfig{Env: "prod", AllowedTestHosts: []string{"test-wms.internal"}}
	if err := prodCfg.EnforceLiveTarget("https://test-wms.internal/api/stock", http.MethodGet, "query"); err == nil || !strings.Contains(err.Error(), "PROD_ENV_FORBIDDEN") {
		t.Fatalf("expected PROD_ENV_FORBIDDEN, got %v", err)
	}
}

func TestGuardedHTTPClient_BlocksCrossOrigin302And307WriteRedirects(t *testing.T) {
	var downstreamHit bool
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downstreamHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer downstream.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, downstream.URL+"/mutate", http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	cfg := LiveGuardConfig{
		Env:                  "dev",
		AllowedTestHosts:     []string{"127.0.0.1"},
		AllowLoopbackForTest: true,
	}
	client := NewGuardedHTTPClient(cfg)

	req, err := http.NewRequest(http.MethodPost, redirector.URL+"/start", strings.NewReader(`{"delta":-5}`))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "CROSS_ORIGIN_WRITE_REDIRECT_BLOCKED") {
		t.Fatalf("expected CROSS_ORIGIN_WRITE_REDIRECT_BLOCKED, got resp=%v err=%v", resp, err)
	}
	if downstreamHit {
		t.Fatal("cross-origin redirect target must NEVER be contacted on write")
	}
}

func TestBuildScrubbedTrace_StripsAuthorizationAndSecrets(t *testing.T) {
	trace := BuildScrubbedTrace(http.MethodPost, "https://test-wms.internal/api/adjust?sign=SECRET_SIG", 200, map[string]any{
		"code":  "0000",
		"phone": "13800138000",
		"token": "SUPER_SECRET_TOK",
	})
	raw := trace.JSON()
	for _, secret := range []string{"SECRET_SIG", "13800138000", "SUPER_SECRET_TOK"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("scrubbed trace leaked secret %q: %s", secret, raw)
		}
	}
	if len(trace.TraceDigest) != 64 {
		t.Fatalf("expected 64-hex trace digest, got %q", trace.TraceDigest)
	}
}

func TestRunCLI_LiveVerifySubcommand_EndToEndAndGuards(t *testing.T) {
	var writeCalled, readbackCalled bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/inventory/adjust":
			writeCalled = true
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":          "0000",
				"available_qty": 95,
				"phone":         "13800138000",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/inventory/detail":
			readbackCalled = true
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":          "0000",
				"available_qty": 95,
				"secret_token":  "TOP_SECRET_123",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. Happy path: staging POST mutation + authoritative GET readback with expected key match.
	var out, errBuf bytes.Buffer
	code := RunCLI([]string{
		"live-verify",
		"--env", "staging",
		"--allowed-test-hosts", "127.0.0.1",
		"--allow-loopback-for-test",
		"--method", "POST",
		"--kind", "mutation",
		"--url", srv.URL + "/api/inventory/adjust",
		"--body", `{"sku":"SKU-1","delta":-5}`,
		"--readback-url", srv.URL + "/api/inventory/detail?sku=SKU-1",
		"--expect-keys", "available_qty",
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d; stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}
	if !writeCalled || !readbackCalled {
		t.Fatalf("expected both write and readback endpoints to be hit (write=%v readback=%v)", writeCalled, readbackCalled)
	}
	rawOut := out.String()
	for _, secret := range []string{"13800138000", "TOP_SECRET_123"} {
		if strings.Contains(rawOut, secret) {
			t.Fatalf("live-verify leaked PII/secret %q: %s", secret, rawOut)
		}
	}
	var rep LiveVerifyReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("decode LiveVerifyReport: %v (raw=%s)", err, rawOut)
	}
	if !rep.Verified || !rep.ReadbackMatched || rep.EvidenceTier != "runtime_validated" {
		t.Fatalf("expected verified runtime_validated receipt, got %+v", rep)
	}

	// 2. Guard path: prod env is physically blocked with non-zero exit code.
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{
		"live-verify",
		"--env", "prod",
		"--allowed-test-hosts", "test-wms.internal",
		"--method", "GET",
		"--url", "https://test-wms.internal/api/inventory/detail",
	}, &out, &errBuf)
	if code == 0 || !strings.Contains(out.String(), "PROD_ENV_FORBIDDEN") {
		t.Fatalf("expected PROD_ENV_FORBIDDEN block, got code=%d out=%s", code, out.String())
	}

	// 3. Guard path: bare IP blocked when --allow-loopback-for-test is NOT set.
	out.Reset()
	errBuf.Reset()
	code = RunCLI([]string{
		"live-verify",
		"--env", "staging",
		"--allowed-test-hosts", "127.0.0.1",
		"--method", "GET",
		"--url", srv.URL + "/api/inventory/detail",
	}, &out, &errBuf)
	if code == 0 || !strings.Contains(out.String(), "BARE_IP_FORBIDDEN") {
		t.Fatalf("expected BARE_IP_FORBIDDEN block, got code=%d out=%s", code, out.String())
	}
}

