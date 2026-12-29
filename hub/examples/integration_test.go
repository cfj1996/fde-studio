package examples_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/mcp"
	"github.com/cfj1996/fde-studio/hub/internal/notify"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/golang-jwt/jwt/v5"
)

var (
	e2eHubBin string
	e2eCLIBin string
)

func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "fde-hub-e2e-bins-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create temp dir: %v\n", err)
		os.Exit(1)
	}

	binSuffix := ""
	if runtime.GOOS == "windows" {
		binSuffix = ".exe"
	}
	e2eHubBin = filepath.Join(tmpDir, "fde-hub"+binSuffix)
	e2eCLIBin = filepath.Join(tmpDir, "fde-cli"+binSuffix)

	hubRoot, err := filepath.Abs("..")
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve hub root: %v\n", err)
		_ = os.RemoveAll(tmpDir)
		os.Exit(1)
	}

	buildBin := func(outPath, pkg string) {
		cmd := exec.Command("go", "build", "-o", outPath, pkg)
		cmd.Dir = hubRoot
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "build %s failed: %v\n%s\n", pkg, err, string(out))
			_ = os.RemoveAll(tmpDir)
			os.Exit(1)
		}
	}

	buildBin(e2eHubBin, "./cmd/hub")
	buildBin(e2eCLIBin, "./cmd/fde-cli")

	code := m.Run()
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}

type testJWKS struct {
	priv *rsa.PrivateKey
	kid  string
	srv  *httptest.Server
}

func newTestJWKS(t *testing.T) *testJWKS {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	kid := "e2e-k1"
	nB64 := base64.RawURLEncoding.EncodeToString(priv.PublicKey.N.Bytes())
	eBytes := make([]byte, 4)
	binary.BigEndian.PutUint32(eBytes, uint32(priv.PublicKey.E))
	eBytes = bytes.TrimLeft(eBytes, "\x00")
	eB64 := base64.RawURLEncoding.EncodeToString(eBytes)

	jwksDoc, _ := json.Marshal(map[string]any{
		"keys": []map[string]any{
			{
				"kty": "RSA",
				"kid": kid,
				"use": "sig",
				"alg": "RS256",
				"n":   nB64,
				"e":   eB64,
			},
		},
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(jwksDoc)
	}))
	t.Cleanup(srv.Close)

	return &testJWKS{priv: priv, kid: kid, srv: srv}
}

func (j *testJWKS) sign(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	if _, ok := claims["exp"]; !ok {
		claims["exp"] = time.Now().Add(time.Hour).Unix()
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = j.kid
	s, err := tok.SignedString(j.priv)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return s
}

func (j *testJWKS) mcpToken(t *testing.T, aud, sub, trustTier, siteID string, pe int64, scope string) string {
	t.Helper()
	if scope == "" {
		scope = "read stage"
	}
	return j.sign(t, jwt.MapClaims{
		"sub":        sub,
		"aud":        aud,
		"client_id":  "test-agent",
		"trust_tier": trustTier,
		"site_id":    siteID,
		"scope":      scope,
		"pe":         pe,
	})
}

func (j *testJWKS) approvalToken(t *testing.T, aud, sub, siteID, changeID, capabilityID string, pe int64, jti string) string {
	t.Helper()
	return j.sign(t, jwt.MapClaims{
		"sub":           sub,
		"aud":           aud,
		"client_id":     "hub-approval-ui",
		"trust_tier":    "INTERNAL",
		"site_id":       siteID,
		"allowed_sites": []string{siteID},
		"token_use":     "approval_session",
		"change_id":     changeID,
		"scope":         "mod:" + capabilityID + ":approve",
		"pe":            pe,
		"jti":           jti,
	})
}

type runningHub struct {
	URL        string
	AdminToken string
	cmd        *exec.Cmd
	logs       *bytes.Buffer
}

func startHubProcess(t *testing.T, hubEnv string, jwksURL string, extraEnv map[string]string) *runningHub {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pick free port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	baseURL := "http://" + addr
	adminTok := "e2e-admin-token-999"

	env := append([]string{}, os.Environ()...)
	env = append(env,
		"HUB_ENV="+hubEnv,
		"HUB_LISTEN_ADDR="+addr,
		"HUB_BASE_URL="+baseURL,
		"HUB_RESOURCE_URI="+baseURL,
		"HUB_ADMIN_TOKEN="+adminTok,
		"HUB_SIGNING_SECRET=e2e-signing-secret-abcdef",
		"HUB_KEK_VERSION=v1",
	)
	if jwksURL != "" {
		env = append(env, "HUB_JWKS_URL="+jwksURL)
	}
	for k, v := range extraEnv {
		env = append(env, k+"="+v)
	}

	var logBuf bytes.Buffer
	cmd := exec.Command(e2eHubBin)
	cmd.Env = env
	cmd.Stdout = &logBuf
	cmd.Stderr = &logBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fde-hub: %v", err)
	}

	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		}
	})

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(baseURL + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return &runningHub{URL: baseURL, AdminToken: adminTok, cmd: cmd, logs: &logBuf}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("fde-hub did not become healthy at %s; logs:\n%s", baseURL, logBuf.String())
	return nil
}

func loadPackYAMLRewritten(t *testing.T, packRelPath string, replacements map[string]string) string {
	t.Helper()
	raw, err := os.ReadFile(packRelPath)
	if err != nil {
		t.Fatalf("read pack %s: %v", packRelPath, err)
	}
	s := string(raw)
	for old, nw := range replacements {
		s = strings.ReplaceAll(s, old, nw)
	}
	p, err := pack.LoadPackFromBytes([]byte(s))
	if err != nil {
		t.Fatalf("parse rewritten pack %s: %v", packRelPath, err)
	}
	if errs := pack.ValidatePack(p); len(errs) > 0 {
		t.Fatalf("rewritten pack %s failed validation: %v", packRelPath, errs)
	}
	return s
}

func doJSONReq(t *testing.T, method, targetURL string, headers map[string]string, body any) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			reader = strings.NewReader(b)
		case []byte:
			reader = bytes.NewReader(b)
		default:
			raw, err := json.Marshal(b)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			reader = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequest(method, targetURL, reader)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, targetURL, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, targetURL, err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, data
}

func callMCP(t *testing.T, hubURL, bearer, sessionID string, extraHeaders map[string]string, method string, params any) (int, http.Header, mcp.RPCResponse) {
	t.Helper()
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
	}
	if params != nil {
		payload["params"] = params
	}
	headers := map[string]string{}
	if bearer != "" {
		headers["Authorization"] = "Bearer " + bearer
	}
	if sessionID != "" {
		headers[mcp.HeaderMCPSessionID] = sessionID
	}
	for k, v := range extraHeaders {
		headers[k] = v
	}
	resp, raw := doJSONReq(t, http.MethodPost, hubURL+"/mcp", headers, payload)
	var rpc mcp.RPCResponse
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(raw, &rpc); err != nil {
			t.Fatalf("decode MCP RPC response (body=%s): %v", string(raw), err)
		}
	}
	return resp.StatusCode, resp.Header, rpc
}

func decodeToolCallResult(t *testing.T, rpc mcp.RPCResponse) (mcp.ToolCallResult, map[string]any) {
	t.Helper()
	rawRes, _ := json.Marshal(rpc.Result)
	var tr mcp.ToolCallResult
	if err := json.Unmarshal(rawRes, &tr); err != nil {
		t.Fatalf("decode ToolCallResult: %v (raw=%s)", err, string(rawRes))
	}
	var textPayload map[string]any
	if len(tr.Content) > 0 && tr.Content[0].Text != "" {
		_ = json.Unmarshal([]byte(tr.Content[0].Text), &textPayload)
	}
	return tr, textPayload
}

func installPackViaControl(t *testing.T, hub *runningHub, packYAML string) {
	t.Helper()
	resp, body := doJSONReq(t, http.MethodPost, hub.URL+"/control/v1/packs/install",
		map[string]string{"X-Admin-Token": hub.AdminToken},
		map[string]any{"pack_yaml": packYAML, "activate": true},
	)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("install pack failed status=%d body=%s", resp.StatusCode, string(body))
	}
}

func upsertConnectorSecret(t *testing.T, hub *runningHub, connID, env, baseURL, secret string) {
	t.Helper()
	resp, body := doJSONReq(t, http.MethodPut, hub.URL+"/control/v1/connectors",
		map[string]string{"X-Admin-Token": hub.AdminToken},
		map[string]any{
			"connector": map[string]any{
				"id":        connID,
				"env":       env,
				"base_url":  baseURL,
				"auth_mode": "hub_signed_header",
				"endpoints": map[string]any{},
			},
			"secret": secret,
		},
	)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upsert connector %s failed status=%d body=%s", connID, resp.StatusCode, string(body))
	}
}

// ============================================================================
// Scenario 1: Benchmark A — Store Morning Replenishment & Near-Expiry Discount
// ============================================================================
func TestE2E_BenchmarkA_StoreReplenishAndDiscountApproval(t *testing.T) {
	jwks := newTestJWKS(t)

	const (
		posSecret     = "pos-hmac-secret-dev"
		wmsSecret     = "wms-hmac-secret-dev"
		financeSecret = "fin-hmac-secret-dev"
	)

	var (
		saveCount          atomic.Int32
		readbackCount      atomic.Int32
		financePermHits    atomic.Int32
		financePermRevoked atomic.Bool
		sawBearerLeak      atomic.Bool
		sawInvalidHubSig   atomic.Bool
		sawMissingTrace    atomic.Bool
		lastActAsUser      atomic.Value
		savedPayloadMu     sync.Mutex
		savedPayload       map[string]any
	)

	var inboundMCPToken string

	mockJava := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify No Token Passthrough!
		if authz := r.Header.Get("Authorization"); authz != "" && inboundMCPToken != "" && strings.Contains(authz, inboundMCPToken) {
			sawBearerLeak.Store(true)
		}

		// Verify HMAC signature per connector path
		secret := wmsSecret
		if strings.HasPrefix(r.URL.Path, "/api/pos/") {
			secret = posSecret
		} else if strings.HasPrefix(r.URL.Path, "/api/finance/") {
			secret = financeSecret
		}
		if !auth.VerifyHubSignature(r, secret) {
			sawInvalidHubSig.Store(true)
		}
		if strings.HasPrefix(r.URL.Path, "/api/wms/stock") || strings.HasPrefix(r.URL.Path, "/api/wms/replenish") {
			if r.Header.Get(pipeline.HeaderTraceparent) == "" || r.Header.Get(pipeline.HeaderHubTraceID) == "" {
				sawMissingTrace.Store(true)
			}
			lastActAsUser.Store(r.Header.Get(auth.HeaderActAsUser))
		}

		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/wms/permissions":
			uid := r.URL.Query().Get("user_id")
			if uid == "store-mgr-01" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"permissions": []string{"store:replenish:edit"},
					"data_scopes": map[string]any{"store_ids": []string{"STORE-001"}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"permissions": []string{}})

		case r.URL.Path == "/api/finance/permissions":
			financePermHits.Add(1)
			uid := r.URL.Query().Get("user_id")
			if uid == "fin-mgr-01" && !financePermRevoked.Load() {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"permissions": []string{"finance:discount:approve"},
					"data_scopes": map[string]any{"store_ids": []string{"STORE-001"}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"permissions": []string{}})

		case strings.HasPrefix(r.URL.Path, "/api/pos/sales/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"store_id":      "STORE-001",
				"daily_revenue": 42800.5,
				"manager_phone": "13800138000",
			})

		case strings.HasPrefix(r.URL.Path, "/api/wms/stock/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"store_id":         "STORE-001",
				"default_discount": 0.90,
				"items": []map[string]any{
					{"sku_id": "SKU-MILK-01", "name": "Fresh Milk 1L", "stock": 4, "cost_price": 100.0, "sale_price": 95.0, "replenish_qty": 20},
					{"sku_id": "SKU-BREAD-02", "name": "Sourdough Loaf", "stock": 6, "cost_price": 50.0, "sale_price": 48.0, "replenish_qty": 15},
				},
			})

		case strings.HasPrefix(r.URL.Path, "/api/finance/cost/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"costs": map[string]any{"SKU-MILK-01": 100.0, "SKU-BREAD-02": 50.0},
			})

		case r.URL.Path == "/api/wms/replenish/save":
			saveCount.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			savedPayloadMu.Lock()
			savedPayload = body
			savedPayloadMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"order_id": "REP-20261227-001",
				"status":   "SAVED",
			})

		case r.URL.Path == "/api/wms/replenish/readback":
			readbackCount.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"found":    true,
				"order_id": "REP-20261227-001",
				"status":   "COMMITTED",
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer mockJava.Close()

	hub := startHubProcess(t, pack.EnvDev, jwks.srv.URL, nil)

	// Upsert KMS-encrypted secrets & legacy Mode-2 user mapping via Control Plane API
	upsertConnectorSecret(t, hub, "pos-api", pack.EnvDev, mockJava.URL, posSecret)
	upsertConnectorSecret(t, hub, "wms-api", pack.EnvDev, mockJava.URL, wmsSecret)
	upsertConnectorSecret(t, hub, "finance-api", pack.EnvDev, mockJava.URL, financeSecret)

	umResp, umBody := doJSONReq(t, http.MethodPut, hub.URL+"/control/v1/user-mappings",
		map[string]string{"X-Admin-Token": hub.AdminToken},
		map[string]any{"user_id": "store-mgr-01", "system_id": "wms-api", "legacy_user_id": "EMP_LEGACY_8801", "site_id": "STORE-001"},
	)
	if umResp.StatusCode != http.StatusOK {
		t.Fatalf("user mapping failed status=%d body=%s", umResp.StatusCode, string(umBody))
	}

	// Install Benchmark A pack via Control Plane API
	packA := loadPackYAMLRewritten(t, "packs/store-replenish/pack.yaml", map[string]string{
		"http://pos-api.dev.internal":     mockJava.URL,
		"http://wms-api.dev.internal":     mockJava.URL,
		"http://finance-api.dev.internal": mockJava.URL,
	})
	installPackViaControl(t, hub, packA)

	// 1. Verify RFC 9728 metadata + 401 challenge + approve-scope rejection on MCP
	metaResp, metaBody := doJSONReq(t, http.MethodGet, hub.URL+"/.well-known/oauth-protected-resource", nil, nil)
	if metaResp.StatusCode != http.StatusOK || !strings.Contains(string(metaBody), hub.URL) {
		t.Fatalf("RFC 9728 metadata failed: status=%d body=%s", metaResp.StatusCode, string(metaBody))
	}
	unauthStatus, unauthHdr, _ := callMCP(t, hub.URL, "", "", nil, "tools/list", nil)
	if unauthStatus != http.StatusUnauthorized || !strings.Contains(unauthHdr.Get("WWW-Authenticate"), "resource_metadata=") {
		t.Fatalf("expected 401 RFC 9728 challenge, got status=%d hdr=%q", unauthStatus, unauthHdr.Get("WWW-Authenticate"))
	}
	badApproveTok := jwks.mcpToken(t, hub.URL, "store-mgr-01", "INTERNAL", "STORE-001", 0, "read mod:store.replenish.discount:approve")
	forbidStatus, _, _ := callMCP(t, hub.URL, badApproveTok, "", nil, "tools/list", nil)
	if forbidStatus != http.StatusForbidden {
		t.Fatalf("expected 403 when MCP token carries :approve scope, got %d", forbidStatus)
	}

	// 2. MCP hierarchical discovery + federated permission-key filtering
	mgrToken := jwks.mcpToken(t, hub.URL, "store-mgr-01", "INTERNAL", "STORE-001", 0, "read stage")
	inboundMCPToken = mgrToken
	unauthUserToken := jwks.mcpToken(t, hub.URL, "intern-02", "INTERNAL", "STORE-001", 0, "read stage")

	status, hdr, initRPC := callMCP(t, hub.URL, mgrToken, "", nil, "initialize", map[string]any{
		"protocolVersion": mcp.DefaultProtocolVersion,
		"capabilities":    map[string]any{mcp.MCPAppsExtensionKey: map[string]any{}},
	})
	if status != http.StatusOK || initRPC.Error != nil {
		t.Fatalf("initialize failed: status=%d err=%+v", status, initRPC.Error)
	}
	sessID := hdr.Get(mcp.HeaderMCPSessionID)

	// Stage 1: tools/list must ONLY return hub.discover_domain
	_, _, listRPC := callMCP(t, hub.URL, mgrToken, sessID, nil, "tools/list", nil)
	listRaw, _ := json.Marshal(listRPC.Result)
	if !strings.Contains(string(listRaw), mcp.ToolDiscoverDomain) || strings.Contains(string(listRaw), "store.replenish.discount") {
		t.Fatalf("expected hierarchical discovery (only hub.discover_domain), got: %s", string(listRaw))
	}

	// Stage 2: hub.discover_domain(domain="store") authorized for store-mgr-01, filtered out for intern-02
	_, _, discRPC := callMCP(t, hub.URL, mgrToken, sessID, nil, "tools/call", map[string]any{
		"name":      mcp.ToolDiscoverDomain,
		"arguments": map[string]any{"domain": "store"},
	})
	discTR, discPayload := decodeToolCallResult(t, discRPC)
	if discTR.IsError || discPayload["count"] != float64(1) {
		t.Fatalf("expected 1 authorized store tool for store-mgr-01, got err=%v payload=%+v", discTR.IsError, discPayload)
	}

	_, _, discDeniedRPC := callMCP(t, hub.URL, unauthUserToken, "", nil, "tools/call", map[string]any{
		"name":      mcp.ToolDiscoverDomain,
		"arguments": map[string]any{"domain": "store"},
	})
	_, discDeniedPayload := decodeToolCallResult(t, discDeniedRPC)
	if discDeniedPayload["count"] != float64(0) {
		t.Fatalf("expected 0 store tools for unauthorized intern-02, got %+v", discDeniedPayload)
	}

	// 3. Invoke store.replenish.discount -> parallel pipeline (POS + WMS + Finance) -> opens workspace draft
	_, _, callRPC := callMCP(t, hub.URL, mgrToken, sessID, nil, "tools/call", map[string]any{
		"name":      "store.replenish.discount",
		"arguments": map[string]any{"store_id": "STORE-001", "batch_id": "AM-001"},
	})
	callTR, callPayload := decodeToolCallResult(t, callRPC)
	if callTR.IsError {
		t.Fatalf("store.replenish.discount failed: %+v", callPayload)
	}
	wsID, _ := callPayload["workspace_id"].(string)
	if wsID == "" {
		t.Fatalf("expected workspace_id from store.replenish.discount, got %+v", callPayload)
	}
	if sawBearerLeak.Load() {
		t.Fatal("CRITICAL: inbound MCP Bearer token leaked to downstream Java service!")
	}
	if sawInvalidHubSig.Load() {
		t.Fatal("CRITICAL: downstream request carried invalid X-Hub-Sig HMAC signature!")
	}
	if sawMissingTrace.Load() {
		t.Fatal("expected W3C traceparent and X-Hub-Trace-Id on outbound Java calls")
	}
	if gotActAs, _ := lastActAsUser.Load().(string); gotActAs != "EMP_LEGACY_8801" {
		t.Fatalf("expected mapped legacy X-Act-As-User=EMP_LEGACY_8801, got %q", gotActAs)
	}

	// 4. R2 evidence photo upload + MIME check + <=60s signed preview URL
	jpegBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte("NEAR_EXPIRY_PHOTO"), 64)...)

	// 4a. Disallowed MIME must be rejected
	badUploadReq, _ := http.NewRequest(http.MethodPost, hub.URL+"/api/v1/assets/upload?pack_id=store-replenish&policy_id=near_expiry_evidence&workspace_id="+wsID+"&mime=application/x-sh", bytes.NewReader([]byte("#!/bin/sh\nrm -rf /")))
	badUploadReq.Header.Set("Authorization", "Bearer "+mgrToken)
	badUploadResp, err := http.DefaultClient.Do(badUploadReq)
	if err != nil {
		t.Fatalf("bad upload req: %v", err)
	}
	badUploadResp.Body.Close()
	if badUploadResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for disallowed MIME application/x-sh, got %d", badUploadResp.StatusCode)
	}

	// 4b. Valid R2 multipart JPEG upload
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	_ = mw.WriteField("pack_id", "store-replenish")
	_ = mw.WriteField("policy_id", "near_expiry_evidence")
	_ = mw.WriteField("workspace_id", wsID)
	ph := make(textproto.MIMEHeader)
	ph.Set("Content-Disposition", `form-data; name="file"; filename="milk-expiry.jpg"`)
	ph.Set("Content-Type", "image/jpeg")
	pw, _ := mw.CreatePart(ph)
	_, _ = pw.Write(jpegBytes)
	_ = mw.Close()

	upReq, _ := http.NewRequest(http.MethodPost, hub.URL+"/api/v1/assets/upload", &mpBuf)
	upReq.Header.Set("Authorization", "Bearer "+mgrToken)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upResp, err := http.DefaultClient.Do(upReq)
	if err != nil {
		t.Fatalf("R2 upload failed: %v", err)
	}
	upBody, _ := io.ReadAll(upResp.Body)
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK {
		t.Fatalf("R2 upload status=%d body=%s", upResp.StatusCode, string(upBody))
	}
	var assetRef map[string]any
	if err := json.Unmarshal(upBody, &assetRef); err != nil {
		t.Fatalf("decode R2 AssetRef: %v", err)
	}
	assetID, _ := assetRef["asset_id"].(string)
	if assetID == "" || !strings.HasPrefix(fmt.Sprint(assetRef["object_key"]), "staging/store/") {
		t.Fatalf("unexpected R2 AssetRef: %+v", assetRef)
	}

	// 4c. <=60s signed preview URL works for owner and returns exact JPEG bytes; forbidden (403) for unrelated user
	prevResp, prevBody := doJSONReq(t, http.MethodGet, hub.URL+"/api/v1/assets/"+assetID+"/preview",
		map[string]string{"Authorization": "Bearer " + mgrToken}, nil)
	if prevResp.StatusCode != http.StatusOK {
		t.Fatalf("preview failed status=%d body=%s", prevResp.StatusCode, string(prevBody))
	}
	var prevOut struct {
		PreviewURL       string `json:"preview_url"`
		ExpiresInSeconds int64  `json:"expires_in_seconds"`
	}
	_ = json.Unmarshal(prevBody, &prevOut)
	if prevOut.ExpiresInSeconds <= 0 || prevOut.ExpiresInSeconds > 60 || prevOut.PreviewURL == "" {
		t.Fatalf("expected <=60s preview URL, got %+v", prevOut)
	}
	dlResp, dlBytes := doJSONReq(t, http.MethodGet, prevOut.PreviewURL, nil, nil)
	if dlResp.StatusCode != http.StatusOK || !bytes.Equal(dlBytes, jpegBytes) {
		t.Fatalf("signed preview download mismatch: status=%d len=%d want=%d", dlResp.StatusCode, len(dlBytes), len(jpegBytes))
	}
	forbidPrevResp, _ := doJSONReq(t, http.MethodGet, hub.URL+"/api/v1/assets/"+assetID+"/preview",
		map[string]string{"Authorization": "Bearer " + unauthUserToken}, nil)
	if forbidPrevResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unrelated user previewing R2 asset, got %d", forbidPrevResp.StatusCode)
	}

	// Attach confirmed AssetRef to workspace draft (version 1 -> 2)
	_, _, attachRPC := callMCP(t, hub.URL, mgrToken, sessID, nil, "tools/call", map[string]any{
		"name": mcp.ToolWorkspaceApplyAction,
		"arguments": map[string]any{
			"workspace_id": wsID,
			"action_id":    "attach_evidence_photo",
			"base_version": 1,
			"params":       map[string]any{"evidence_photo": assetRef},
		},
	})
	attachTR, _ := decodeToolCallResult(t, attachRPC)
	if attachTR.IsError {
		t.Fatalf("attach_evidence_photo failed: %+v", attachTR)
	}

	// 5. Illegal 5-折 discount (sale_price=50 < cost_price*0.8=80) -> CEL guardrail blocks staging!
	_, _, badDiscRPC := callMCP(t, hub.URL, mgrToken, sessID, nil, "tools/call", map[string]any{
		"name": mcp.ToolWorkspaceApplyAction,
		"arguments": map[string]any{
			"workspace_id": wsID,
			"action_id":    "update_item_discount",
			"base_version": 2,
			"params":       map[string]any{"sku_id": "SKU-MILK-01", "sale_price": 50.0, "replenish_qty": 25},
		},
	})
	if tr, _ := decodeToolCallResult(t, badDiscRPC); tr.IsError {
		t.Fatalf("update_item_discount (illegal price draft) failed: %+v", tr)
	}

	_, _, blockedStageRPC := callMCP(t, hub.URL, mgrToken, sessID, nil, "tools/call", map[string]any{
		"name":      mcp.ToolWorkspaceStage,
		"arguments": map[string]any{"workspace_id": wsID},
	})
	blockedTR, blockedPayload := decodeToolCallResult(t, blockedStageRPC)
	if !blockedTR.IsError || blockedPayload["reason"] != mcp.ReasonGuardrailBlocked {
		t.Fatalf("expected CEL guardrail to block 5-折 discount, got isError=%v payload=%+v", blockedTR.IsError, blockedPayload)
	}

	// 6. Valid 7-折 discount (sale_price=85 >= 80, discount=0.70 < 0.75) -> routes to ROUTE_FINANCE_MANAGER!
	_, _, fixPriceRPC := callMCP(t, hub.URL, mgrToken, sessID, nil, "tools/call", map[string]any{
		"name": mcp.ToolWorkspaceApplyAction,
		"arguments": map[string]any{
			"workspace_id": wsID,
			"action_id":    "update_item_discount",
			"base_version": 3,
			"params":       map[string]any{"sku_id": "SKU-MILK-01", "sale_price": 85.0, "replenish_qty": 25},
		},
	})
	if tr, _ := decodeToolCallResult(t, fixPriceRPC); tr.IsError {
		t.Fatalf("update_item_discount (valid price) failed: %+v", tr)
	}
	_, _, setDiscRPC := callMCP(t, hub.URL, mgrToken, sessID, nil, "tools/call", map[string]any{
		"name": mcp.ToolWorkspaceApplyAction,
		"arguments": map[string]any{
			"workspace_id": wsID,
			"action_id":    "set_batch_discount",
			"base_version": 4,
			"params":       map[string]any{"discount": 0.70},
		},
	})
	if tr, _ := decodeToolCallResult(t, setDiscRPC); tr.IsError {
		t.Fatalf("set_batch_discount failed: %+v", tr)
	}

	_, _, stageRPC := callMCP(t, hub.URL, mgrToken, sessID, nil, "tools/call", map[string]any{
		"name":      mcp.ToolWorkspaceStage,
		"arguments": map[string]any{"workspace_id": wsID},
	})
	stageTR, stagePayload := decodeToolCallResult(t, stageRPC)
	if stageTR.IsError {
		t.Fatalf("stage valid 7-折 draft failed: %+v", stagePayload)
	}
	changeID, _ := stagePayload["change_id"].(string)
	if changeID == "" || stagePayload["approver_route"] != "ROUTE_FINANCE_MANAGER" {
		t.Fatalf("expected change_id and ROUTE_FINANCE_MANAGER, got %+v", stagePayload)
	}

	// Verify Actionable Inbox endpoints (/api/v1/inbox/drafts, /approvals, /history)
	draftsResp, draftsBody := doJSONReq(t, http.MethodGet, hub.URL+"/api/v1/inbox/drafts", map[string]string{"Authorization": "Bearer " + mgrToken}, nil)
	if draftsResp.StatusCode != http.StatusOK || !strings.Contains(string(draftsBody), wsID) {
		t.Fatalf("inbox drafts failed: status=%d body=%s", draftsResp.StatusCode, string(draftsBody))
	}
	finMCPToken := jwks.mcpToken(t, hub.URL, "fin-mgr-01", "INTERNAL", "STORE-001", 0, "read stage")
	approvalsResp, approvalsBody := doJSONReq(t, http.MethodGet, hub.URL+"/api/v1/inbox/approvals?routes=ROUTE_FINANCE_MANAGER", map[string]string{"Authorization": "Bearer " + finMCPToken}, nil)
	if approvalsResp.StatusCode != http.StatusOK || !strings.Contains(string(approvalsBody), changeID) {
		t.Fatalf("inbox approvals failed: status=%d body=%s", approvalsResp.StatusCode, string(approvalsBody))
	}

	// 7. Human confirmation with MANDATORY live bypass-cache permission re-check!
	// 7a. Simulate live revocation in finance-api even though fin-mgr-01 was just queried -> Confirm MUST bypass cache and reject (403)!
	financePermRevoked.Store(true)
	hitsBeforeRevokedConfirm := financePermHits.Load()
	revokedApproveTok := jwks.approvalToken(t, hub.URL, "fin-mgr-01", "STORE-001", changeID, "store.replenish.discount", 0, "jti-confirm-revoked-1")
	revResp, revBody := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/approvals/"+changeID+"/confirm",
		map[string]string{"Authorization": "Bearer " + revokedApproveTok}, nil)
	if revResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when finance approval permission revoked live, got status=%d body=%s", revResp.StatusCode, string(revBody))
	}
	if financePermHits.Load() <= hitsBeforeRevokedConfirm {
		t.Fatal("expected live bypass-cache call to finance-api permission provider during confirm")
	}
	if saveCount.Load() != 0 {
		t.Fatalf("expected 0 Java save calls when live permission check failed, got %d", saveCount.Load())
	}

	// 7b. Restore finance permission -> fresh approval token executes Java save EXACTLY ONCE + readback + PII-sanitized audit!
	financePermRevoked.Store(false)
	hitsBeforeGoodConfirm := financePermHits.Load()
	approveTok := jwks.approvalToken(t, hub.URL, "fin-mgr-01", "STORE-001", changeID, "store.replenish.discount", 0, "jti-confirm-ok-2")
	confResp, confBody := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/approvals/"+changeID+"/confirm",
		map[string]string{"Authorization": "Bearer " + approveTok}, nil)
	if confResp.StatusCode != http.StatusOK {
		t.Fatalf("confirm failed: status=%d body=%s", confResp.StatusCode, string(confBody))
	}
	if financePermHits.Load() <= hitsBeforeGoodConfirm {
		t.Fatal("expected live bypass-cache permission re-check on confirm")
	}
	if saveCount.Load() != 1 || readbackCount.Load() != 1 {
		t.Fatalf("expected saveCount=1 readbackCount=1, got save=%d readback=%d", saveCount.Load(), readbackCount.Load())
	}

	var confPlan map[string]any
	_ = json.Unmarshal(confBody, &confPlan)
	if confPlan["status"] != "executed" || confPlan["readback"] == nil {
		t.Fatalf("expected executed plan with readback, got %+v", confPlan)
	}
	savedPayloadMu.Lock()
	if savedPayload["store_id"] != "STORE-001" {
		t.Fatalf("expected saved payload store_id=STORE-001, got %+v", savedPayload)
	}
	savedPayloadMu.Unlock()

	// Verify single-use JTI replay is rejected (409)
	replayResp, _ := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/approvals/"+changeID+"/confirm",
		map[string]string{"Authorization": "Bearer " + approveTok}, nil)
	if replayResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on approval replay, got %d", replayResp.StatusCode)
	}

	// Verify inbox history + PII-sanitized audit log (phone number must be redacted!)
	histResp, histBody := doJSONReq(t, http.MethodGet, hub.URL+"/api/v1/inbox/history", map[string]string{"Authorization": "Bearer " + mgrToken}, nil)
	if histResp.StatusCode != http.StatusOK || !strings.Contains(string(histBody), changeID) {
		t.Fatalf("inbox history missing changeID: status=%d body=%s", histResp.StatusCode, string(histBody))
	}

	auditResp, auditBody := doJSONReq(t, http.MethodGet, hub.URL+"/control/v1/audit?change_id="+changeID,
		map[string]string{"X-Admin-Token": hub.AdminToken}, nil)
	if auditResp.StatusCode != http.StatusOK {
		t.Fatalf("audit query failed: status=%d body=%s", auditResp.StatusCode, string(auditBody))
	}
	auditStr := string(auditBody)
	if !strings.Contains(auditStr, "confirm_execute") {
		t.Fatalf("expected confirm_execute audit record, got: %s", auditStr)
	}
	if strings.Contains(auditStr, "13800138000") {
		t.Fatalf("expected PII buyer_phone 13800138000 to be redacted in audit log, got: %s", auditStr)
	}
}

// ============================================================================
// Scenario 2: Benchmark B — Multi-Tab, R1 Direct-to-OSS, Live WS, 409, Snapshot, L3/L2, DLP
// ============================================================================
func TestE2E_BenchmarkB_MallListingMultiTabR1OSSAndLiveWS(t *testing.T) {
	jwks := newTestJWKS(t)

	const (
		mallSecret = "mall-hmac-secret-dev"
		wmsSecret  = "wms-hmac-secret-dev"
	)

	var (
		inFlight       atomic.Int32
		maxInFlight    atomic.Int32
		ossUploadedMu  sync.Mutex
		ossUploadedKey string
		ossUploadedRaw []byte
	)

	// Separate mock Business OSS server (R1 Direct-to-OSS target; zero media bytes touch Hub!)
	mockOSS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		data, _ := io.ReadAll(r.Body)
		ossUploadedMu.Lock()
		ossUploadedKey = strings.TrimPrefix(r.URL.Path, "/oss/")
		ossUploadedRaw = data
		ossUploadedMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer mockOSS.Close()

	mockJava := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/mall/permissions":
			uid := r.URL.Query().Get("user_id")
			switch uid {
			case "mall-ops-01":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"permissions": []string{"mall:sku:publish", "mall:floor:edit"},
				})
			case "mall-lead-01":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"permissions": []string{"mall:sku:approve", "mall:floor:approve"},
				})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"permissions": []string{}})
			}

		case r.URL.Path == "/api/mall/candidates":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"listing_id": "LST-SUMMER-01",
				"title":      "Summer New Arrivals",
				"cost_price": 128.5,
				"sku_ids":    []string{"SKU-101", "SKU-102", "SKU-103", "SKU-104", "SKU-105", "SKU-106"},
			})

		case strings.HasPrefix(r.URL.Path, "/api/wms/skus/"):
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
			inFlight.Add(-1)
			skuID := strings.TrimPrefix(r.URL.Path, "/api/wms/skus/")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sku_id":     skuID,
				"name":       "Product " + skuID,
				"cost_price": 88.0,
				"sale_price": 199.0,
				"stock":      120,
			})

		case r.URL.Path == "/api/mall/oss/presign":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			objKey := fmt.Sprint(req["object_key"])
			_ = json.NewEncoder(w).Encode(map[string]any{
				"upload_url":         mockOSS.URL + "/oss/" + objKey,
				"method":             "PUT",
				"object_key":         objKey,
				"bucket":             "biz-mall-assets",
				"provider":           "aliyun-oss",
				"expires_in_seconds": 300,
			})

		case strings.HasPrefix(r.URL.Path, "/api/mall/floors/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"floor_id":   "floor-home-01",
				"title":      "Spring Highlights",
				"cost_price": 99.0,
				"slots": []map[string]any{
					{"slot_id": "slot-hero-1", "sku_id": "SKU-OLD-1", "sku_name": "Old Jacket", "cost_price": 60.0},
					{"slot_id": "slot-hero-2", "sku_id": "SKU-OLD-2", "sku_name": "Old Sneakers", "cost_price": 75.0},
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer mockJava.Close()

	hub := startHubProcess(t, pack.EnvDev, jwks.srv.URL, nil)
	upsertConnectorSecret(t, hub, "mall-api", pack.EnvDev, mockJava.URL, mallSecret)
	upsertConnectorSecret(t, hub, "wms-api", pack.EnvDev, mockJava.URL, wmsSecret)

	packB := loadPackYAMLRewritten(t, "packs/mall-listing/pack.yaml", map[string]string{
		"http://mall-api.dev.internal": mockJava.URL,
		"http://wms-api.dev.internal":  mockJava.URL,
	})
	installPackViaControl(t, hub, packB)

	opsExternalTok := jwks.mcpToken(t, hub.URL, "mall-ops-01", "EXTERNAL", "MALL-HQ", 0, "read stage")
	opsInternalTok := jwks.mcpToken(t, hub.URL, "mall-ops-01", "INTERNAL", "MALL-HQ", 0, "read stage")
	leadTok := jwks.mcpToken(t, hub.URL, "mall-lead-01", "INTERNAL", "MALL-HQ", 0, "read stage")
	strangerTok := jwks.mcpToken(t, hub.URL, "random-user", "INTERNAL", "MALL-HQ", 0, "read stage")

	// 1. Initialize L3 MCP Apps session and open BOTH listing + floor workspaces in the same conversation
	_, initHdr, _ := callMCP(t, hub.URL, opsExternalTok, "", nil, "initialize", map[string]any{
		"protocolVersion": mcp.DefaultProtocolVersion,
		"capabilities":    map[string]any{"extensions": map[string]any{mcp.MCPAppsExtensionKey: map[string]any{}}},
	})
	sessID := initHdr.Get(mcp.HeaderMCPSessionID)

	// 1a. Open listing workspace with EXTERNAL host -> verify for_each concurrency <= 3, L3 ui:// resource, and DLP masks cost_price!
	_, _, listCallRPC := callMCP(t, hub.URL, opsExternalTok, sessID, nil, "tools/call", map[string]any{
		"name":      "mall.product.listing",
		"arguments": map[string]any{"category": "summer"},
	})
	listTR, listPayload := decodeToolCallResult(t, listCallRPC)
	if listTR.IsError {
		t.Fatalf("mall.product.listing failed: %+v", listPayload)
	}
	if maxInFlight.Load() > 3 {
		t.Fatalf("for_each concurrency exceeded pack limit 3: observed max=%d", maxInFlight.Load())
	}
	listingWsID, _ := listPayload["workspace_id"].(string)
	if listingWsID == "" {
		t.Fatalf("expected listing workspace_id, got %+v", listPayload)
	}

	// Verify DLP masked cost_price for EXTERNAL host!
	listData, _ := listPayload["data"].(map[string]any)
	if listData["cost_price"] != celengine.DefaultMaskValue {
		t.Fatalf("expected EXTERNAL DLP to mask top-level cost_price, got %v", listData["cost_price"])
	}
	if items, ok := listData["items"].([]any); ok && len(items) > 0 {
		firstItem, _ := items[0].(map[string]any)
		if firstItem["cost_price"] != celengine.DefaultMaskValue {
			t.Fatalf("expected EXTERNAL DLP to mask items.*.cost_price, got %v", firstItem["cost_price"])
		}
	}

	// Verify INTERNAL host sees unmasked cost_price AND L2_WECOM returns wecom_card + hosted_h5_url!
	_, _, l2RPC := callMCP(t, hub.URL, opsInternalTok, "", map[string]string{mcp.HeaderHostLevel: "L2_WECOM"}, "tools/call", map[string]any{
		"name":      "mall.product.listing",
		"arguments": map[string]any{"category": "summer"},
	})
	_, l2Payload := decodeToolCallResult(t, l2RPC)
	l2Data, _ := l2Payload["data"].(map[string]any)
	if l2Data["cost_price"] != float64(128.5) {
		t.Fatalf("expected INTERNAL host to see raw cost_price 128.5, got %v", l2Data["cost_price"])
	}
	if l2Payload["wecom_card"] == nil || !strings.Contains(fmt.Sprint(l2Payload["hosted_h5_url"]), "/h5/workspaces/") {
		t.Fatalf("expected L2_WECOM response to include wecom_card and signed hosted_h5_url, got %+v", l2Payload)
	}

	// Verify L3 MCP Apps returned ui:// resource link and resources/read returns text/html;profile=mcp-app
	expectedURI := mcp.MCPAppsURIPrefix + listingWsID
	foundUILink := false
	for _, ci := range listTR.Content {
		if ci.Type == "resource_link" && ci.URI == expectedURI && ci.MIMEType == mcp.MCPAppsMIMEType {
			foundUILink = true
		}
	}
	if !foundUILink {
		t.Fatalf("expected L3 resource_link %q in tool call content, got %+v", expectedURI, listTR.Content)
	}
	_, _, readResRPC := callMCP(t, hub.URL, opsExternalTok, sessID, nil, "resources/read", map[string]any{"uri": expectedURI})
	readRaw, _ := json.Marshal(readResRPC.Result)
	if !strings.Contains(string(readRaw), mcp.MCPAppsMIMEType) || !strings.Contains(string(readRaw), "fde-a2ui-bootstrap") {
		t.Fatalf("expected MCP Apps HTML bootstrap from resources/read, got %s", string(readRaw))
	}

	// 1b. Open floor workspace in the SAME conversation -> verify multi-tab unique isActive focus!
	_, _, floorCallRPC := callMCP(t, hub.URL, opsExternalTok, sessID, nil, "tools/call", map[string]any{
		"name":      "mall.floor.edit",
		"arguments": map[string]any{"floor_id": "floor-home-01"},
	})
	floorTR, floorPayload := decodeToolCallResult(t, floorCallRPC)
	if floorTR.IsError {
		t.Fatalf("mall.floor.edit failed: %+v", floorPayload)
	}
	floorWsID, _ := floorPayload["workspace_id"].(string)
	if floorWsID == "" || floorWsID == listingWsID {
		t.Fatalf("expected distinct floor workspace_id, got %q", floorWsID)
	}

	draftsResp, draftsBody := doJSONReq(t, http.MethodGet, hub.URL+"/api/v1/inbox/drafts",
		map[string]string{"Authorization": "Bearer " + opsExternalTok}, nil)
	if draftsResp.StatusCode != http.StatusOK {
		t.Fatalf("inbox drafts failed: status=%d", draftsResp.StatusCode)
	}
	var draftsOut struct {
		Drafts []workspace.WorkspaceSummary `json:"drafts"`
	}
	_ = json.Unmarshal(draftsBody, &draftsOut)
	var listingActive, floorActive bool
	var foundListing, foundFloor bool
	for _, d := range draftsOut.Drafts {
		if d.ID == listingWsID {
			foundListing = true
			listingActive = d.IsActive
		}
		if d.ID == floorWsID {
			foundFloor = true
			floorActive = d.IsActive
		}
	}
	if !foundListing || !foundFloor || listingActive || !floorActive {
		t.Fatalf("expected multi-tab focus: listing(found=%v,active=%v) floor(found=%v,active=%v)", foundListing, listingActive, foundFloor, floorActive)
	}

	// 2. R1 Direct-to-OSS presign -> PUT directly to mock OSS -> confirm AssetRef -> reject inline Base64 -> attach AssetRef
	imgBytes := []byte("PNG_PRODUCT_MAIN_IMAGE_BINARY_DATA_0123456789")
	imgHash := sha256.Sum256(imgBytes)
	imgSHA := hex.EncodeToString(imgHash[:])

	presignResp, presignBody := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/assets/presign",
		map[string]string{"Authorization": "Bearer " + opsExternalTok},
		map[string]any{
			"pack_id":      "mall-listing",
			"policy_id":    "product_main_image_r1",
			"workspace_id": floorWsID,
			"file_name":    "hero-banner.png",
			"mime":         "image/png",
			"size_bytes":   len(imgBytes),
		},
	)
	if presignResp.StatusCode != http.StatusOK {
		t.Fatalf("R1 presign failed: status=%d body=%s", presignResp.StatusCode, string(presignBody))
	}
	var presignOut struct {
		AssetID   string            `json:"asset_id"`
		UploadURL string            `json:"upload_url"`
		Method    string            `json:"method"`
		Headers   map[string]string `json:"headers"`
		ObjectKey string            `json:"object_key"`
	}
	_ = json.Unmarshal(presignBody, &presignOut)
	if presignOut.AssetID == "" || !strings.HasPrefix(presignOut.UploadURL, mockOSS.URL) {
		t.Fatalf("unexpected R1 presign response: %+v", presignOut)
	}

	// Direct PUT to mock Business OSS (never touches Hub!)
	putReq, _ := http.NewRequest(presignOut.Method, presignOut.UploadURL, bytes.NewReader(imgBytes))
	for k, v := range presignOut.Headers {
		putReq.Header.Set(k, v)
	}
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusOK {
		t.Fatalf("direct PUT to mock OSS failed: err=%v resp=%v", err, putResp)
	}
	putResp.Body.Close()

	ossUploadedMu.Lock()
	if !bytes.Equal(ossUploadedRaw, imgBytes) || ossUploadedKey != presignOut.ObjectKey {
		t.Fatalf("mock OSS upload mismatch: key=%q want=%q", ossUploadedKey, presignOut.ObjectKey)
	}
	ossUploadedMu.Unlock()

	confirmResp, confirmBody := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/assets/confirm",
		map[string]string{"Authorization": "Bearer " + opsExternalTok},
		map[string]any{"asset_id": presignOut.AssetID, "sha256": imgSHA, "size_bytes": len(imgBytes)},
	)
	if confirmResp.StatusCode != http.StatusOK {
		t.Fatalf("R1 confirm failed: status=%d body=%s", confirmResp.StatusCode, string(confirmBody))
	}
	var r1AssetRef map[string]any
	_ = json.Unmarshal(confirmBody, &r1AssetRef)

	// Verify inline Base64 injection is strictly REJECTED!
	b64Resp, b64Body := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/workspaces/"+floorWsID+"/actions",
		map[string]string{"Authorization": "Bearer " + opsExternalTok},
		map[string]any{
			"action_id":    "attach_product_image",
			"base_version": 1,
			"params":       map[string]any{"main_image": "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAAB"},
		},
	)
	if b64Resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(b64Body), "RAW_MEDIA_BLOB_FORBIDDEN") {
		t.Fatalf("expected 400 RAW_MEDIA_BLOB_FORBIDDEN for inline Base64, got status=%d body=%s", b64Resp.StatusCode, string(b64Body))
	}

	// 3. Connect live WebSocket client to floor workspace, apply stable-ID atomic actions, assert live WS push!
	wsURL := "ws://" + strings.TrimPrefix(hub.URL, "http://") + "/api/v1/workspaces/" + floorWsID + "/ws?last_version=1"
	wsCtx, wsCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wsCancel()
	wsConn, _, err := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + opsExternalTok}},
	})
	if err != nil {
		t.Fatalf("dial workspace WS: %v", err)
	}
	defer wsConn.Close(websocket.StatusNormalClosure, "")

	wsEventCh := make(chan workspace.StateEvent, 4)
	go func() {
		for {
			var ev workspace.StateEvent
			if err := wsjson.Read(wsCtx, wsConn, &ev); err != nil {
				return
			}
			wsEventCh <- ev
		}
	}()

	// Apply stable-ID action: attach_product_image (v1 -> v2)
	act1Resp, act1Body := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/workspaces/"+floorWsID+"/actions",
		map[string]string{"Authorization": "Bearer " + opsExternalTok},
		map[string]any{"action_id": "attach_product_image", "base_version": 1, "params": map[string]any{"main_image": r1AssetRef}},
	)
	if act1Resp.StatusCode != http.StatusOK {
		t.Fatalf("attach_product_image failed: status=%d body=%s", act1Resp.StatusCode, string(act1Body))
	}
	// Apply stable-ID action: replace_slot_sku on slot-hero-1 (v2 -> v3)
	act2Resp, act2Body := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/workspaces/"+floorWsID+"/actions",
		map[string]string{"Authorization": "Bearer " + opsExternalTok},
		map[string]any{
			"action_id":    "replace_slot_sku",
			"base_version": 2,
			"params":       map[string]any{"slot_id": "slot-hero-1", "sku_id": "SKU-101", "sku_name": "Summer Linen Shirt"},
		},
	)
	if act2Resp.StatusCode != http.StatusOK {
		t.Fatalf("replace_slot_sku failed: status=%d body=%s", act2Resp.StatusCode, string(act2Body))
	}
	// Apply stable-ID action: update_floor_title (v3 -> v4)
	act3Resp, act3Body := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/workspaces/"+floorWsID+"/actions",
		map[string]string{"Authorization": "Bearer " + opsExternalTok},
		map[string]any{
			"action_id":    "update_floor_title",
			"base_version": 3,
			"params":       map[string]any{"title": "Summer Flash Deals"},
		},
	)
	if act3Resp.StatusCode != http.StatusOK {
		t.Fatalf("update_floor_title failed: status=%d body=%s", act3Resp.StatusCode, string(act3Body))
	}

	// Assert WS client received live state_updated events up to v4!
	var gotV4 bool
	deadline := time.After(3 * time.Second)
	for !gotV4 {
		select {
		case ev := <-wsEventCh:
			if ev.Type == workspace.EventTypeStateUpdated && ev.Version == 4 && ev.Workspace != nil && ev.Workspace.DataModel["title"] == "Summer Flash Deals" {
				gotV4 = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for live WS state_updated v4 event")
		}
	}

	// 4. Stale base_version rejected with HTTP 409 Conflict embedding latest workspace state
	staleResp, staleBody := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/workspaces/"+floorWsID+"/actions",
		map[string]string{"Authorization": "Bearer " + opsExternalTok},
		map[string]any{"action_id": "update_floor_title", "base_version": 2, "params": map[string]any{"title": "Stale Title"}},
	)
	if staleResp.StatusCode != http.StatusConflict || !strings.Contains(string(staleBody), "VERSION_CONFLICT") {
		t.Fatalf("expected 409 VERSION_CONFLICT for stale base_version=2, got status=%d body=%s", staleResp.StatusCode, string(staleBody))
	}

	// 5. Stage floor workspace -> approver reads frozen snapshot read-only; unrelated user gets 403!
	stResp, stBody := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/workspaces/"+floorWsID+"/stage",
		map[string]string{"Authorization": "Bearer " + opsExternalTok},
		map[string]any{"capability_id": "mall.floor.edit"},
	)
	if stResp.StatusCode != http.StatusCreated {
		t.Fatalf("stage floor failed: status=%d body=%s", stResp.StatusCode, string(stBody))
	}
	var floorPlan map[string]any
	_ = json.Unmarshal(stBody, &floorPlan)
	floorChangeID, _ := floorPlan["change_id"].(string)

	snapResp, snapBody := doJSONReq(t, http.MethodGet, hub.URL+"/api/v1/approvals/"+floorChangeID+"/snapshot",
		map[string]string{"Authorization": "Bearer " + leadTok}, nil)
	if snapResp.StatusCode != http.StatusOK {
		t.Fatalf("approver snapshot read failed: status=%d body=%s", snapResp.StatusCode, string(snapBody))
	}
	var snapOut map[string]any
	_ = json.Unmarshal(snapBody, &snapOut)
	frozen, _ := snapOut["frozen_snapshot"].(map[string]any)
	if snapOut["read_only"] != true || frozen["title"] != "Summer Flash Deals" {
		t.Fatalf("unexpected frozen snapshot: %+v", snapOut)
	}

	forbidSnapResp, _ := doJSONReq(t, http.MethodGet, hub.URL+"/api/v1/approvals/"+floorChangeID+"/snapshot",
		map[string]string{"Authorization": "Bearer " + strangerTok}, nil)
	if forbidSnapResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unrelated user reading frozen snapshot, got %d", forbidSnapResp.StatusCode)
	}
}

// ============================================================================
// Scenario 3: Non-Idempotent Timeout -> manual_review + Object Lock + Resolve
// ============================================================================
func TestE2E_NonIdempotentTimeoutManualReviewFlow(t *testing.T) {
	jwks := newTestJWKS(t)
	const secret = "timeout-test-hmac"

	var saveCalls atomic.Int32
	mockJava := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/wms/permissions":
			_ = json.NewEncoder(w).Encode(map[string]any{"permissions": []string{"store:replenish:edit"}})
		case r.URL.Path == "/api/finance/permissions":
			_ = json.NewEncoder(w).Encode(map[string]any{"permissions": []string{"finance:discount:approve"}})
		case strings.HasPrefix(r.URL.Path, "/api/pos/sales/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"store_id": "STORE-T1", "manager_phone": "13900001111"})
		case strings.HasPrefix(r.URL.Path, "/api/wms/stock/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"store_id":         "STORE-T1",
				"default_discount": 0.85,
				"items":            []map[string]any{{"sku_id": "SKU-1", "cost_price": 100.0, "sale_price": 90.0}},
			})
		case strings.HasPrefix(r.URL.Path, "/api/finance/cost/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"costs": map[string]any{"SKU-1": 100.0}})
		case r.URL.Path == "/api/wms/replenish/save":
			saveCalls.Add(1)
			// Hang until client timeout fires!
			select {
			case <-time.After(2 * time.Second):
			case <-r.Context().Done():
			}
		case r.URL.Path == "/api/wms/replenish/readback":
			// Inconclusive readback
			_ = json.NewEncoder(w).Encode(map[string]any{"found": false})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockJava.Close()

	hub := startHubProcess(t, pack.EnvDev, jwks.srv.URL, nil)
	upsertConnectorSecret(t, hub, "pos-api", pack.EnvDev, mockJava.URL, secret)
	upsertConnectorSecret(t, hub, "wms-api", pack.EnvDev, mockJava.URL, secret)
	upsertConnectorSecret(t, hub, "finance-api", pack.EnvDev, mockJava.URL, secret)

	// Use short 250ms timeout on save_replenish_order so timeout triggers fast & deterministically
	packYAML := loadPackYAMLRewritten(t, "packs/store-replenish/pack.yaml", map[string]string{
		"http://pos-api.dev.internal":     mockJava.URL,
		"http://wms-api.dev.internal":     mockJava.URL,
		"http://finance-api.dev.internal": mockJava.URL,
		"timeout: 10s":                    "timeout: 250ms",
	})
	installPackViaControl(t, hub, packYAML)

	actorTok := jwks.mcpToken(t, hub.URL, "mgr-timeout", "INTERNAL", "STORE-T1", 0, "read stage")

	// Open workspace & stage change
	_, _, callRPC := callMCP(t, hub.URL, actorTok, "", nil, "tools/call", map[string]any{
		"name":      "store.replenish.discount",
		"arguments": map[string]any{"store_id": "STORE-T1", "batch_id": "LOCK-BATCH-01"},
	})
	_, callPayload := decodeToolCallResult(t, callRPC)
	wsID, _ := callPayload["workspace_id"].(string)

	stResp, stBody := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/workspaces/"+wsID+"/stage",
		map[string]string{"Authorization": "Bearer " + actorTok},
		map[string]any{"capability_id": "store.replenish.discount"},
	)
	if stResp.StatusCode != http.StatusCreated {
		t.Fatalf("stage failed: status=%d body=%s", stResp.StatusCode, string(stBody))
	}
	var plan map[string]any
	_ = json.Unmarshal(stBody, &plan)
	changeID := fmt.Sprint(plan["change_id"])

	// Confirm -> timeout + inconclusive readback -> HTTP 202 manual_review, ZERO retry, object locked!
	approveTok := jwks.approvalToken(t, hub.URL, "fin-approver", "STORE-T1", changeID, "store.replenish.discount", 0, "jti-timeout-1")
	confResp, confBody := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/approvals/"+changeID+"/confirm",
		map[string]string{"Authorization": "Bearer " + approveTok}, nil)
	if confResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for manual_review, got status=%d body=%s", confResp.StatusCode, string(confBody))
	}
	var manualPlan map[string]any
	_ = json.Unmarshal(confBody, &manualPlan)
	if manualPlan["status"] != "manual_review" {
		t.Fatalf("expected status=manual_review, got %+v", manualPlan)
	}
	if saveCalls.Load() != 1 {
		t.Fatalf("non-idempotent write MUST NOT retry; expected 1 save call, got %d", saveCalls.Load())
	}

	// Attempt duplicate stage on the SAME business_object_key -> MUST be blocked with 409 BUSINESS_OBJECT_LOCKED!
	dupResp, dupBody := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/workspaces/"+wsID+"/stage",
		map[string]string{"Authorization": "Bearer " + actorTok},
		map[string]any{"capability_id": "store.replenish.discount"},
	)
	if dupResp.StatusCode != http.StatusConflict || !strings.Contains(string(dupBody), "BUSINESS_OBJECT_LOCKED") {
		t.Fatalf("expected 409 BUSINESS_OBJECT_LOCKED, got status=%d body=%s", dupResp.StatusCode, string(dupBody))
	}

	// Resolve & unlock via Control Plane API /control/v1/changes/{id}/resolve-manual
	resResp, resBody := doJSONReq(t, http.MethodPost, hub.URL+"/control/v1/changes/"+changeID+"/resolve-manual",
		map[string]string{"X-Admin-Token": hub.AdminToken},
		map[string]any{
			"resolution": "confirmed_not_executed",
			"reason":     "verified in Java DB that transaction rolled back",
			"readback":   map[string]any{"found": false},
		},
	)
	if resResp.StatusCode != http.StatusOK {
		t.Fatalf("resolve-manual failed: status=%d body=%s", resResp.StatusCode, string(resBody))
	}
	var resolved map[string]any
	_ = json.Unmarshal(resBody, &resolved)
	if resolved["status"] != "resolved" {
		t.Fatalf("expected status=resolved, got %+v", resolved)
	}

	// Subsequent stage on the unlocked business_object_key MUST now succeed!
	reStageResp, reStageBody := doJSONReq(t, http.MethodPost, hub.URL+"/api/v1/workspaces/"+wsID+"/stage",
		map[string]string{"Authorization": "Bearer " + actorTok},
		map[string]any{"capability_id": "store.replenish.discount"},
	)
	if reStageResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected re-stage after manual unlock to succeed (201), got status=%d body=%s", reStageResp.StatusCode, string(reStageBody))
	}
}

// ============================================================================
// Scenario 4: Proactive Morning Stock Alert + 3 Concurrent Scheduler Replicas
// ============================================================================
type recordingDispatcher struct {
	mu    sync.Mutex
	cards []notify.NotificationCard
}

func (d *recordingDispatcher) SendCard(_ context.Context, msg notify.NotificationCard) error {
	d.mu.Lock()
	d.cards = append(d.cards, msg)
	d.mu.Unlock()
	return nil
}

func TestE2E_ProactiveMorningStockAlertMultiReplicaLock(t *testing.T) {
	mockWMS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/wms/low-stock" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"store_id":         "STORE-001",
				"batch_id":         "CRON-AM-0700",
				"min_stock":        3,
				"default_discount": 0.90,
				"items": []map[string]any{
					{"sku_id": "SKU-MILK-01", "name": "Fresh Milk 1L", "stock": 3, "cost_price": 100.0, "sale_price": 95.0, "suggested_qty": 30},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer mockWMS.Close()

	packYAML := loadPackYAMLRewritten(t, "packs/store-replenish/pack.yaml", map[string]string{
		"http://pos-api.dev.internal":     mockWMS.URL,
		"http://wms-api.dev.internal":     mockWMS.URL,
		"http://finance-api.dev.internal": mockWMS.URL,
	})
	p, err := pack.LoadPackFromBytes([]byte(packYAML))
	if err != nil {
		t.Fatalf("load pack: %v", err)
	}

	celEng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("cel engine: %v", err)
	}
	reg := mcp.NewInMemoryPackRegistry(p)
	sharedWSStore := workspace.NewInMemoryWorkspaceStore()
	sharedWSBus := workspace.NewStateBus(sharedWSStore, workspace.NewInMemoryBroadcaster(), celEng)
	sharedLockStore := notify.NewInMemoryCronLockStore()
	dispatcher := &recordingDispatcher{}
	downstream := auth.NewDownstreamAuthProvider(auth.DownstreamAuthConfig{
		Secrets: auth.NewStaticSecretResolver(map[string]string{"wms-api": "cron-secret"}),
	})
	exec := pipeline.NewExecutor(celEng, mockWMS.Client(), downstream)

	// Construct 3 independent scheduler replicas sharing the distributed CronLockStore.
	replicas := make([]*notify.Scheduler, 3)
	for i := range replicas {
		sched, err := notify.NewScheduler(notify.SchedulerConfig{
			Packs:            reg,
			Executor:         exec,
			CEL:              celEng,
			WorkspaceBus:     sharedWSBus,
			Dispatcher:       dispatcher,
			LockStore:        sharedLockStore,
			WorkspaceBaseURL: "https://hub.example/h5",
		})
		if err != nil {
			t.Fatalf("new scheduler replica %d: %v", i, err)
		}
		replicas[i] = sched
	}

	startCh := make(chan struct{})
	var wg sync.WaitGroup
	var winners atomic.Int32
	errs := make(chan error, 3)

	for _, sched := range replicas {
		wg.Add(1)
		go func(s *notify.Scheduler) {
			defer wg.Done()
			<-startCh
			alerted, err := s.EvaluateTrigger(context.Background(), "store-replenish", "morning_low_stock_alert", "2026-12-27T07:00Z", map[string]any{"store_id": "STORE-001"})
			if err != nil {
				errs <- err
				return
			}
			if alerted {
				winners.Add(1)
			}
		}(sched)
	}
	close(startCh)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("replica error: %v", err)
	}

	if winners.Load() != 1 {
		t.Fatalf("expected exactly 1 winning replica, got %d", winners.Load())
	}
	dispatcher.mu.Lock()
	defer dispatcher.mu.Unlock()
	if len(dispatcher.cards) != 1 {
		t.Fatalf("expected exactly 1 alert card dispatched across 3 replicas, got %d", len(dispatcher.cards))
	}
	card := dispatcher.cards[0]
	if card.WorkspaceID == "" || !strings.Contains(card.WorkspaceURL, card.WorkspaceID) {
		t.Fatalf("expected card with pre-opened workspace URL, got %+v", card)
	}
	drafts, err := sharedWSBus.ListByOwner(context.Background(), "store-manager-01")
	if err != nil || len(drafts) != 1 {
		t.Fatalf("expected exactly 1 pre-opened draft workspace for store-manager-01, got %d (err=%v)", len(drafts), err)
	}
}

// ============================================================================
// Scenario 5: 3-Second Kill-Switch, pe Revocation, and Permission Fail-Closed
// ============================================================================
func TestE2E_KillSwitchAndRevocationAndPermissionFailClosed(t *testing.T) {
	jwks := newTestJWKS(t)
	const secret = "sec-hmac"

	var permOutage atomic.Bool
	mockJava := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/wms/permissions":
			if permOutage.Load() {
				http.Error(w, "permission db down", http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"permissions": []string{"store:replenish:edit"}})
		case strings.HasPrefix(r.URL.Path, "/api/pos/sales/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"store_id": "S1", "manager_phone": "13800000001"})
		case strings.HasPrefix(r.URL.Path, "/api/wms/stock/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"store_id":         "S1",
				"default_discount": 0.9,
				"items":            []map[string]any{{"sku_id": "SKU-1", "cost_price": 100.0, "sale_price": 95.0}},
			})
		case strings.HasPrefix(r.URL.Path, "/api/finance/cost/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"costs": map[string]any{"SKU-1": 100.0}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockJava.Close()

	hub := startHubProcess(t, pack.EnvDev, jwks.srv.URL, nil)
	upsertConnectorSecret(t, hub, "pos-api", pack.EnvDev, mockJava.URL, secret)
	upsertConnectorSecret(t, hub, "wms-api", pack.EnvDev, mockJava.URL, secret)
	upsertConnectorSecret(t, hub, "finance-api", pack.EnvDev, mockJava.URL, secret)

	packYAML := loadPackYAMLRewritten(t, "packs/store-replenish/pack.yaml", map[string]string{
		"http://pos-api.dev.internal":     mockJava.URL,
		"http://wms-api.dev.internal":     mockJava.URL,
		"http://finance-api.dev.internal": mockJava.URL,
	})
	installPackViaControl(t, hub, packYAML)

	userTok := jwks.mcpToken(t, hub.URL, "ops-user-1", "INTERNAL", "S1", 0, "read stage")

	// Open a draft before applying kill-switch
	_, _, openRPC := callMCP(t, hub.URL, userTok, "", nil, "tools/call", map[string]any{
		"name":      "store.replenish.discount",
		"arguments": map[string]any{"store_id": "S1"},
	})
	openTR, openPayload := decodeToolCallResult(t, openRPC)
	if openTR.IsError {
		t.Fatalf("initial call failed: %+v", openPayload)
	}
	wsID := fmt.Sprint(openPayload["workspace_id"])

	// 1. Readonly kill-switch blocks staging immediately while reads continue
	ksResp, ksBody := doJSONReq(t, http.MethodPost, hub.URL+"/control/v1/kill-switches",
		map[string]string{"X-Admin-Token": hub.AdminToken},
		map[string]any{"id": "ks-store-ro", "level": "pack", "target": "store-replenish", "mode": "readonly", "reason": "incident"},
	)
	if ksResp.StatusCode != http.StatusCreated {
		t.Fatalf("create kill-switch failed: status=%d body=%s", ksResp.StatusCode, string(ksBody))
	}

	_, _, stageBlockedRPC := callMCP(t, hub.URL, userTok, "", nil, "tools/call", map[string]any{
		"name":      mcp.ToolWorkspaceStage,
		"arguments": map[string]any{"workspace_id": wsID},
	})
	sbTR, sbPayload := decodeToolCallResult(t, stageBlockedRPC)
	if !sbTR.IsError || sbPayload["reason"] != mcp.ReasonKillSwitchBlocked {
		t.Fatalf("expected readonly kill-switch to block stage, got isError=%v payload=%+v", sbTR.IsError, sbPayload)
	}

	// Delete readonly kill-switch and install disabled kill-switch -> blocks reads too!
	doJSONReq(t, http.MethodDelete, hub.URL+"/control/v1/kill-switches/ks-store-ro", map[string]string{"X-Admin-Token": hub.AdminToken}, nil)
	doJSONReq(t, http.MethodPost, hub.URL+"/control/v1/kill-switches",
		map[string]string{"X-Admin-Token": hub.AdminToken},
		map[string]any{"id": "ks-store-dis", "level": "pack", "target": "store-replenish", "mode": "disabled"},
	)
	_, _, readBlockedRPC := callMCP(t, hub.URL, userTok, "", nil, "tools/call", map[string]any{
		"name":      "store.replenish.discount",
		"arguments": map[string]any{"store_id": "S1"},
	})
	rbTR, rbPayload := decodeToolCallResult(t, readBlockedRPC)
	if !rbTR.IsError || rbPayload["reason"] != mcp.ReasonKillSwitchBlocked {
		t.Fatalf("expected disabled kill-switch to block read, got isError=%v payload=%+v", rbTR.IsError, rbPayload)
	}
	doJSONReq(t, http.MethodDelete, hub.URL+"/control/v1/kill-switches/ks-store-dis", map[string]string{"X-Admin-Token": hub.AdminToken}, nil)

	// 2. Policy Epoch (pe) revocation immediately invalidates existing token (401)!
	revResp, revBody := doJSONReq(t, http.MethodPost, hub.URL+"/control/v1/users/ops-user-1/revoke",
		map[string]string{"X-Admin-Token": hub.AdminToken}, nil)
	if revResp.StatusCode != http.StatusOK {
		t.Fatalf("revoke user failed: status=%d body=%s", revResp.StatusCode, string(revBody))
	}
	revokedStatus, _, _ := callMCP(t, hub.URL, userTok, "", nil, "tools/list", nil)
	if revokedStatus != http.StatusUnauthorized {
		t.Fatalf("expected 401 immediately after pe revocation, got %d", revokedStatus)
	}

	// 3. Permission provider outage -> Fail-Closed (NEVER fails open!)
	permOutage.Store(true)
	freshUserTok := jwks.mcpToken(t, hub.URL, "uncached-user-2", "INTERNAL", "S1", 0, "read stage")
	_, _, failClosedRPC := callMCP(t, hub.URL, freshUserTok, "", nil, "tools/call", map[string]any{
		"name":      mcp.ToolDiscoverDomain,
		"arguments": map[string]any{"domain": "store"},
	})
	fcTR, fcPayload := decodeToolCallResult(t, failClosedRPC)
	if !fcTR.IsError || fcPayload["code"] != mcp.SemanticCodeUpstreamDown || fcPayload["reason"] != mcp.ReasonPermissionProviderFailed {
		t.Fatalf("expected Fail-Closed UPSTREAM_DOWN on permission provider outage, got isError=%v payload=%+v", fcTR.IsError, fcPayload)
	}
	_, _, directCallRPC := callMCP(t, hub.URL, freshUserTok, "", nil, "tools/call", map[string]any{
		"name":      "store.replenish.discount",
		"arguments": map[string]any{"store_id": "S1"},
	})
	dcTR, dcPayload := decodeToolCallResult(t, directCallRPC)
	if !dcTR.IsError || dcPayload["reason"] != mcp.ReasonPermissionProviderFailed {
		t.Fatalf("expected Fail-Closed on direct capability call during permission outage, got isError=%v payload=%+v", dcTR.IsError, dcPayload)
	}
}

// ============================================================================
// Scenario 6: fde-cli validate, run-pipeline --trace, and Prod Write Block
// ============================================================================
func TestE2E_FdeCliValidateStepTraceAndProdWriteBlock(t *testing.T) {
	// 1. Validate both real benchmark packs directly
	for _, packDir := range []string{"packs/store-replenish", "packs/mall-listing"} {
		cmd := exec.Command(e2eCLIBin, "validate", packDir, "--format", "json")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("fde-cli validate %s failed: %v\n%s", packDir, err, string(out))
		}
		var rep struct {
			Valid      bool `json:"valid"`
			ErrorCount int  `json:"error_count"`
		}
		if err := json.Unmarshal(out, &rep); err != nil {
			t.Fatalf("decode validate JSON for %s: %v\n%s", packDir, err, string(out))
		}
		if !rep.Valid || rep.ErrorCount != 0 {
			t.Fatalf("expected 0 validation errors for %s, got %+v", packDir, rep)
		}
	}

	// 2. Run fde-cli run-pipeline --trace against both benchmark packs backed by mock server
	var prodWriteHits atomic.Int32
	mockBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/pos/sales/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"daily_revenue": 12000, "manager_phone": "13800001234"})
		case strings.HasPrefix(r.URL.Path, "/api/wms/stock/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"default_discount": 0.88,
				"items":            []map[string]any{{"sku_id": "SKU-1", "cost_price": 40.0, "sale_price": 45.0}},
			})
		case strings.HasPrefix(r.URL.Path, "/api/finance/cost/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"costs": map[string]any{"SKU-1": 40.0}})
		case r.URL.Path == "/api/mall/candidates":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"listing_id": "LST-1",
				"title":      "CLI Test Listing",
				"cost_price": 50.0,
				"sku_ids":    []string{"SKU-A", "SKU-B"},
			})
		case strings.HasPrefix(r.URL.Path, "/api/wms/skus/"):
			sku := strings.TrimPrefix(r.URL.Path, "/api/wms/skus/")
			_ = json.NewEncoder(w).Encode(map[string]any{"sku_id": sku, "cost_price": 20.0, "sale_price": 39.0})
		case r.URL.Path == "/api/prod/write":
			prodWriteHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockBackend.Close()

	// Temp dir for store-replenish with mock URLs
	tmpStoreDir := t.TempDir()
	storeYAML := loadPackYAMLRewritten(t, "packs/store-replenish/pack.yaml", map[string]string{
		"http://pos-api.dev.internal":     mockBackend.URL,
		"http://wms-api.dev.internal":     mockBackend.URL,
		"http://finance-api.dev.internal": mockBackend.URL,
	})
	_ = os.WriteFile(filepath.Join(tmpStoreDir, "pack.yaml"), []byte(storeYAML), 0o644)

	cmdA := exec.Command(e2eCLIBin, "run-pipeline", tmpStoreDir, "store.replenish.discount", "--input", `{"store_id":"S001"}`, "--trace")
	outA, err := cmdA.CombinedOutput()
	if err != nil {
		t.Fatalf("fde-cli run-pipeline store-replenish failed: %v\n%s", err, string(outA))
	}
	var resA pipeline.ExecutionResult
	if err := json.Unmarshal(outA, &resA); err != nil {
		t.Fatalf("decode store ExecutionResult: %v\n%s", err, string(outA))
	}
	if len(resA.Traces) < 4 || resA.Output["store_id"] != "S001" {
		t.Fatalf("expected complete StepTrace (>=4 steps) for store-replenish, got traces=%d output=%+v", len(resA.Traces), resA.Output)
	}

	// Temp dir for mall-listing with mock URLs
	tmpMallDir := t.TempDir()
	mallYAML := loadPackYAMLRewritten(t, "packs/mall-listing/pack.yaml", map[string]string{
		"http://mall-api.dev.internal": mockBackend.URL,
		"http://wms-api.dev.internal":  mockBackend.URL,
	})
	_ = os.WriteFile(filepath.Join(tmpMallDir, "pack.yaml"), []byte(mallYAML), 0o644)

	cmdB := exec.Command(e2eCLIBin, "run-pipeline", tmpMallDir, "mall.product.listing", "--input", `{"category":"summer"}`, "--trace")
	outB, err := cmdB.CombinedOutput()
	if err != nil {
		t.Fatalf("fde-cli run-pipeline mall-listing failed: %v\n%s", err, string(outB))
	}
	var resB pipeline.ExecutionResult
	if err := json.Unmarshal(outB, &resB); err != nil {
		t.Fatalf("decode mall ExecutionResult: %v\n%s", err, string(outB))
	}
	if len(resB.Traces) < 4 || resB.Output["listing_id"] != "LST-1" {
		t.Fatalf("expected complete StepTrace (>=4 steps) for mall-listing, got traces=%d output=%+v", len(resB.Traces), resB.Output)
	}

	// 3. Verify calling a prod mutation connector physically fails with ErrProdWriteForbiddenInLocalMode!
	tmpProdDir := t.TempDir()
	prodPackYAML := fmt.Sprintf(`manifest:
  id: prod-guard-pack
  namespace: prodguard
  version: 1.0.0
connectors:
  erp-prod:
    env: prod
    base_url: %s
    auth_mode: service_account
    endpoints:
      write_order:
        method: POST
        path: /api/prod/write
        kind: mutation
capabilities:
  prodguard.write:
    name: Prod Write Test
    save_endpoint:
      connector_id: erp-prod
      endpoint_id: write_order
`, mockBackend.URL)
	_ = os.WriteFile(filepath.Join(tmpProdDir, "pack.yaml"), []byte(prodPackYAML), 0o644)

	cmdProd := exec.Command(e2eCLIBin, "run-pipeline", tmpProdDir, "prodguard.write", "--save", "--allow-prod-readonly")
	outProd, err := cmdProd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected fde-cli to block prod mutation, but it succeeded:\n%s", string(outProd))
	}
	if !strings.Contains(string(outProd), pack.ErrProdWriteForbiddenInLocalMode.Error()) {
		t.Fatalf("expected ErrProdWriteForbiddenInLocalMode in output, got:\n%s", string(outProd))
	}
	if prodWriteHits.Load() != 0 {
		t.Fatalf("prod mutation server must NEVER be contacted by local fde-cli, got %d hits", prodWriteHits.Load())
	}
}

// ============================================================================
// Scenario 7: Control Plane Env Lock (prod rejects dev) & KMS Key Rotation
// ============================================================================
func TestE2E_ControlPlaneEnvLockAndKMSRotation(t *testing.T) {
	jwks := newTestJWKS(t)
	const plaintextSecret = "ultra-secret-prod-hmac-key-2026"

	var sigVerifiedAfterRotation atomic.Bool
	mockProdJava := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth.VerifyHubSignature(r, plaintextSecret) {
			sigVerifiedAfterRotation.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "prod-ok"})
	}))
	defer mockProdJava.Close()

	// Start Enterprise Hub in PROD env (explicit HUB_DEMO_MODE=true for zero-DB in-memory KMS rotation test).
	hub := startHubProcess(t, pack.EnvProd, jwks.srv.URL, map[string]string{"HUB_DEMO_MODE": "true"})

	// 1. Attempting to install dev Benchmark A pack into prod Hub MUST fail with 400 ENV_MISMATCH!
	devPackBytes, err := os.ReadFile("packs/store-replenish/pack.yaml")
	if err != nil {
		t.Fatalf("read dev pack: %v", err)
	}
	mismatchResp, mismatchBody := doJSONReq(t, http.MethodPost, hub.URL+"/control/v1/packs/install",
		map[string]string{"X-Admin-Token": hub.AdminToken},
		map[string]any{"pack_yaml": string(devPackBytes)},
	)
	if mismatchResp.StatusCode != http.StatusBadRequest || !strings.Contains(string(mismatchBody), "ENV_MISMATCH") {
		t.Fatalf("expected 400 ENV_MISMATCH installing dev pack into prod Hub, got status=%d body=%s", mismatchResp.StatusCode, string(mismatchBody))
	}

	// 2. Upsert encrypted connector secret -> NEVER leaked in PUT or GET responses!
	putResp, putBody := doJSONReq(t, http.MethodPut, hub.URL+"/control/v1/connectors",
		map[string]string{"X-Admin-Token": hub.AdminToken},
		map[string]any{
			"connector": map[string]any{
				"id":        "erp-prod",
				"env":       "prod",
				"base_url":  mockProdJava.URL,
				"auth_mode": "hub_signed_header",
				"endpoints": map[string]any{
					"ping": map[string]any{"method": "GET", "path": "/api/prod/ping", "kind": "query"},
				},
			},
			"secret": plaintextSecret,
		},
	)
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("upsert prod connector failed: status=%d body=%s", putResp.StatusCode, string(putBody))
	}
	if strings.Contains(string(putBody), plaintextSecret) || !strings.Contains(string(putBody), `"has_secret":true`) || !strings.Contains(string(putBody), `"key_version":"v1"`) {
		t.Fatalf("unexpected PUT connector view (secret leak or missing metadata): %s", string(putBody))
	}

	getResp, getBody := doJSONReq(t, http.MethodGet, hub.URL+"/control/v1/connectors",
		map[string]string{"X-Admin-Token": hub.AdminToken}, nil)
	if getResp.StatusCode != http.StatusOK || strings.Contains(string(getBody), plaintextSecret) {
		t.Fatalf("GET /control/v1/connectors failed or leaked secret: status=%d body=%s", getResp.StatusCode, string(getBody))
	}

	// 3. Rotate KMS key_version from v1 -> v2 and retire v1 cleanly!
	rotResp, rotBody := doJSONReq(t, http.MethodPost, hub.URL+"/control/v1/connectors/rotate-key",
		map[string]string{"X-Admin-Token": hub.AdminToken},
		map[string]any{"new_version": "v2", "retire_old_version": "v1"},
	)
	if rotResp.StatusCode != http.StatusOK {
		t.Fatalf("rotate-key failed: status=%d body=%s", rotResp.StatusCode, string(rotBody))
	}
	var rotOut map[string]any
	_ = json.Unmarshal(rotBody, &rotOut)
	if rotOut["active_key_version"] != "v2" || rotOut["rewrapped_count"] != float64(1) || rotOut["retired_version"] != "v1" {
		t.Fatalf("unexpected rotate-key response: %+v", rotOut)
	}

	// Verify connector metadata now shows key_version=v2 and still NEVER leaks secret
	getResp2, getBody2 := doJSONReq(t, http.MethodGet, hub.URL+"/control/v1/connectors",
		map[string]string{"X-Admin-Token": hub.AdminToken}, nil)
	if getResp2.StatusCode != http.StatusOK || !strings.Contains(string(getBody2), `"key_version":"v2"`) || strings.Contains(string(getBody2), plaintextSecret) {
		t.Fatalf("unexpected GET connectors after rotation: %s", string(getBody2))
	}

	// Install matching prod pack and invoke capability to prove rotated v2 secret decrypts & signs live requests!
	prodPackYAML := fmt.Sprintf(`manifest:
  id: prod-erp-pack
  namespace: erp
  version: 1.0.0
connectors:
  erp-prod:
    env: prod
    base_url: %s
    auth_mode: hub_signed_header
    endpoints:
      ping:
        method: GET
        path: /api/prod/ping
        kind: query
capabilities:
  erp.ping:
    name: Prod Ping
    domain: erp
    query_pipeline:
      timeout: 5s
      steps:
        - id: call_ping
          op: call
          connector_id: erp-prod
          endpoint_id: ping
      output:
        status: steps.call_ping.status
`, mockProdJava.URL)
	installPackViaControl(t, hub, prodPackYAML)

	tok := jwks.mcpToken(t, hub.URL, "prod-user", "INTERNAL", "HQ", 0, "read")
	_, _, rpc := callMCP(t, hub.URL, tok, "", nil, "tools/call", map[string]any{
		"name":      "erp.ping",
		"arguments": map[string]any{},
	})
	tr, payload := decodeToolCallResult(t, rpc)
	if tr.IsError || !sigVerifiedAfterRotation.Load() {
		t.Fatalf("expected rotated KMS key v2 to decrypt and sign live request; isError=%v sigOK=%v payload=%+v", tr.IsError, sigVerifiedAfterRotation.Load(), payload)
	}
}

// ============================================================================
// Scenario 8: Payload Budget (>16KB Truncation) & Session Loop Guard
// ============================================================================
func TestE2E_PayloadBudgetAndLoopGuard(t *testing.T) {
	jwks := newTestJWKS(t)
	const secret = "budget-hmac"

	// Mock Java returning >20KB payload (15 SKUs x ~1.5KB description each)
	mockJava := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/mall/permissions":
			_ = json.NewEncoder(w).Encode(map[string]any{"permissions": []string{"mall:sku:publish"}})
		case r.URL.Path == "/api/mall/candidates":
			ids := make([]string, 15)
			for i := range ids {
				ids[i] = fmt.Sprintf("SKU-BULK-%02d", i+1)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"listing_id": "LST-HUGE-01",
				"title":      "Oversized Seasonal Catalog",
				"cost_price": 45.0,
				"sku_ids":    ids,
			})
		case strings.HasPrefix(r.URL.Path, "/api/wms/skus/"):
			sku := strings.TrimPrefix(r.URL.Path, "/api/wms/skus/")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sku_id":      sku,
				"name":        "Bulk SKU " + sku,
				"cost_price":  45.0,
				"sale_price":  99.0,
				"description": strings.Repeat("DETAILED_MERCHANDISE_SPECIFICATION_", 45),
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockJava.Close()

	hub := startHubProcess(t, pack.EnvDev, jwks.srv.URL, nil)
	upsertConnectorSecret(t, hub, "mall-api", pack.EnvDev, mockJava.URL, secret)
	upsertConnectorSecret(t, hub, "wms-api", pack.EnvDev, mockJava.URL, secret)

	packB := loadPackYAMLRewritten(t, "packs/mall-listing/pack.yaml", map[string]string{
		"http://mall-api.dev.internal": mockJava.URL,
		"http://wms-api.dev.internal":  mockJava.URL,
	})
	installPackViaControl(t, hub, packB)

	tok := jwks.mcpToken(t, hub.URL, "ops-bulk", "INTERNAL", "MALL-HQ", 0, "read stage")
	sessID := "sess-budget-loop-01"

	// 1. Oversized >16KB tool result MUST be truncated with summary + workspace_id!
	_, _, call1RPC := callMCP(t, hub.URL, tok, sessID, nil, "tools/call", map[string]any{
		"name":      "mall.product.listing",
		"arguments": map[string]any{"category": "oversized"},
	})
	tr1, payload1 := decodeToolCallResult(t, call1RPC)
	if tr1.IsError {
		t.Fatalf("first oversized call failed: %+v", payload1)
	}
	if len(tr1.Content[0].Text) > mcp.DefaultMaxPayloadBytes {
		t.Fatalf("expected truncated MCP text <= %d bytes, got %d", mcp.DefaultMaxPayloadBytes, len(tr1.Content[0].Text))
	}
	if payload1["truncated"] != true || fmt.Sprint(payload1["workspace_id"]) == "" || payload1["summary"] == nil {
		t.Fatalf("expected truncated=true with summary and workspace_id, got %+v", payload1)
	}

	// 2. Repeating identical tool call within 60s hits Session Loop Guard on the 3rd invocation!
	_, _, call2RPC := callMCP(t, hub.URL, tok, sessID, nil, "tools/call", map[string]any{
		"name":      "mall.product.listing",
		"arguments": map[string]any{"category": "oversized"},
	})
	if tr2, p2 := decodeToolCallResult(t, call2RPC); tr2.IsError {
		t.Fatalf("2nd call should still be allowed before hitting maxRepeats=3, got err: %+v", p2)
	}

	_, _, call3RPC := callMCP(t, hub.URL, tok, sessID, nil, "tools/call", map[string]any{
		"name":      "mall.product.listing",
		"arguments": map[string]any{"category": "oversized"},
	})
	tr3, payload3 := decodeToolCallResult(t, call3RPC)
	if !tr3.IsError || payload3["code"] != mcp.SemanticCodeNonRetryableBusiness || payload3["reason"] != mcp.ReasonLoopDetected {
		t.Fatalf("expected 3rd identical call to hit Loop Guard (LOOP_DETECTED), got isError=%v payload=%+v", tr3.IsError, payload3)
	}
}
