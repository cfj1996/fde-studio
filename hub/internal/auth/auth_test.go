package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/golang-jwt/jwt/v5"
)

const testCanonicalResourceURI = "https://hub.enterprise.internal/mcp"

type testKeyPair struct {
	kid  string
	priv *rsa.PrivateKey
	pub  *rsa.PublicKey
}

func newTestKeyPair(t *testing.T, kid string) testKeyPair {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey error = %v", err)
	}
	return testKeyPair{kid: kid, priv: priv, pub: &priv.PublicKey}
}

func signRS256(t *testing.T, kp testKeyPair, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = kp.kid
	s, err := tok.SignedString(kp.priv)
	if err != nil {
		t.Fatalf("SignedString error = %v", err)
	}
	return s
}

func newTestVerifier(t *testing.T, kp testKeyPair) (*Verifier, *InMemoryAuthStore) {
	t.Helper()
	store := NewInMemoryAuthStore()
	v, err := NewVerifier(VerifierConfig{
		CanonicalResourceURI: testCanonicalResourceURI,
		AuthorizationServers: []string{"https://sso.enterprise.internal/realms/fde"},
		ScopesSupported:      []string{"mcp:read", "mcp:stage"},
		Issuer:               "https://sso.enterprise.internal/realms/fde",
		Keys:                 NewStaticJWKSProvider(map[string]*rsa.PublicKey{kp.kid: kp.pub}),
		Store:                store,
	})
	if err != nil {
		t.Fatalf("NewVerifier error = %v", err)
	}
	return v, store
}

func TestProtectedResourceMetadata_RFC9728(t *testing.T) {
	kp := newTestKeyPair(t, "k1")
	v, _ := newTestVerifier(t, kp)

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil)
	rec := httptest.NewRecorder()
	v.ProtectedResourceMetadataHandler()(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var meta ProtectedResourceMetadata
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("unmarshal metadata error = %v", err)
	}
	if meta.Resource != testCanonicalResourceURI {
		t.Fatalf("expected resource %q, got %q", testCanonicalResourceURI, meta.Resource)
	}
	if len(meta.AuthorizationServers) != 1 || meta.AuthorizationServers[0] != "https://sso.enterprise.internal/realms/fde" {
		t.Fatalf("unexpected authorization_servers: %+v", meta.AuthorizationServers)
	}
	if len(meta.ScopesSupported) != 2 {
		t.Fatalf("unexpected scopes_supported: %+v", meta.ScopesSupported)
	}

	// Verify 401 WWW-Authenticate challenge.
	rec401 := httptest.NewRecorder()
	v.Challenge401(rec401)
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec401.Code)
	}
	wwwAuth := rec401.Header().Get("WWW-Authenticate")
	expectedMetaURL := testCanonicalResourceURI + "/.well-known/oauth-protected-resource"
	if !strings.Contains(wwwAuth, `Bearer resource_metadata="`+expectedMetaURL+`"`) {
		t.Fatalf("unexpected WWW-Authenticate header: %q", wwwAuth)
	}
}

func TestVerifyMCPToken_RejectsApproveScopeAndWrongAud(t *testing.T) {
	ctx := context.Background()
	kp := newTestKeyPair(t, "k1")
	v, _ := newTestVerifier(t, kp)
	now := time.Now()

	// 1. Valid read/stage MCP token succeeds.
	validTok := signRS256(t, kp, jwt.MapClaims{
		"iss":        "https://sso.enterprise.internal/realms/fde",
		"sub":        "emp-1001",
		"aud":        testCanonicalResourceURI,
		"client_id":  "codex-desktop",
		"trust_tier": "INTERNAL",
		"site_id":    "SITE-01",
		"scope":      "mcp:read mod:store.replenish:stage",
		"pe":         1,
		"jti":        "jti-valid-1",
		"exp":        now.Add(5 * time.Minute).Unix(),
		"iat":        now.Unix(),
	})
	principal, err := v.VerifyMCPToken(ctx, validTok)
	if err != nil {
		t.Fatalf("VerifyMCPToken(valid) error = %v", err)
	}
	if principal.Sub != "emp-1001" || principal.SiteID != "SITE-01" || principal.TrustTier != "INTERNAL" {
		t.Fatalf("unexpected principal: %+v", principal)
	}

	// 2. Approve scope on MCP endpoint MUST be rejected.
	approveTok := signRS256(t, kp, jwt.MapClaims{
		"iss":   "https://sso.enterprise.internal/realms/fde",
		"sub":   "emp-1001",
		"aud":   testCanonicalResourceURI,
		"scope": "mcp:read mod:store.price.discount:approve",
		"pe":    1,
		"exp":   now.Add(5 * time.Minute).Unix(),
	})
	if _, err := v.VerifyMCPToken(ctx, approveTok); !errors.Is(err, ErrApproveScopeForbiddenOnMCP) {
		t.Fatalf("expected ErrApproveScopeForbiddenOnMCP, got %v", err)
	}

	// 3. Wrong audience MUST be rejected (RFC 8707).
	wrongAudTok := signRS256(t, kp, jwt.MapClaims{
		"iss":   "https://sso.enterprise.internal/realms/fde",
		"sub":   "emp-1001",
		"aud":   "https://other-service.internal/mcp",
		"scope": "mcp:read",
		"pe":    1,
		"exp":   now.Add(5 * time.Minute).Unix(),
	})
	if _, err := v.VerifyMCPToken(ctx, wrongAudTok); !errors.Is(err, ErrInvalidAudience) {
		t.Fatalf("expected ErrInvalidAudience, got %v", err)
	}

	// 4. HS256 algorithm downgrade MUST be rejected.
	hsTok, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":   "emp-1001",
		"aud":   testCanonicalResourceURI,
		"scope": "mcp:read",
		"exp":   now.Add(5 * time.Minute).Unix(),
	}).SignedString([]byte("hmac-secret"))
	if _, err := v.VerifyMCPToken(ctx, hsTok); !errors.Is(err, ErrUnsupportedAlgorithm) {
		t.Fatalf("expected ErrUnsupportedAlgorithm for HS256, got %v", err)
	}
}

func TestVerifyMCPToken_PolicyEpochRevocationAndKillSwitch(t *testing.T) {
	ctx := context.Background()
	kp := newTestKeyPair(t, "k1")
	v, store := newTestVerifier(t, kp)
	now := time.Now()

	tok := signRS256(t, kp, jwt.MapClaims{
		"iss":   "https://sso.enterprise.internal/realms/fde",
		"sub":   "emp-revoked",
		"aud":   testCanonicalResourceURI,
		"scope": "mcp:read",
		"pe":    1,
		"exp":   now.Add(5 * time.Minute).Unix(),
	})

	if _, err := v.VerifyMCPToken(ctx, tok); err != nil {
		t.Fatalf("expected initial token valid, got %v", err)
	}

	// Increment user pe twice (0 -> 1 -> 2): token with pe=1 must now be revoked immediately.
	_, _ = store.IncrementPolicyEpoch(ctx, "emp-revoked")
	_, _ = store.IncrementPolicyEpoch(ctx, "emp-revoked")
	if _, err := v.VerifyMCPToken(ctx, tok); !errors.Is(err, ErrTokenRevoked) {
		t.Fatalf("expected ErrTokenRevoked after pe bump, got %v", err)
	}

	// 3-level kill-switches: pack readonly vs capability disabled vs global disabled.
	if err := store.PutKillSwitch(ctx, KillSwitchRule{
		ID:     "ks-pack-ro",
		Level:  KillSwitchLevelPack,
		Target: "store",
		Mode:   KillSwitchModeReadonly,
	}); err != nil {
		t.Fatalf("PutKillSwitch error = %v", err)
	}
	if err := v.CheckKillSwitch(ctx, "store", "store.replenish.submit", false); err != nil {
		t.Fatalf("pack readonly should allow reads, got %v", err)
	}
	if err := v.CheckKillSwitch(ctx, "store", "store.replenish.submit", true); !errors.Is(err, ErrKillSwitchBlocked) {
		t.Fatalf("pack readonly should block writes, got %v", err)
	}

	if err := store.PutKillSwitch(ctx, KillSwitchRule{
		ID:     "ks-cap-disabled",
		Level:  KillSwitchLevelCapability,
		Target: "mall.product.publish",
		Mode:   KillSwitchModeDisabled,
	}); err != nil {
		t.Fatalf("PutKillSwitch error = %v", err)
	}
	if err := v.CheckKillSwitch(ctx, "mall", "mall.product.publish", false); !errors.Is(err, ErrKillSwitchBlocked) {
		t.Fatalf("capability disabled should block reads, got %v", err)
	}
	if err := v.CheckKillSwitch(ctx, "mall", "mall.product.list", false); err != nil {
		t.Fatalf("unrelated capability should remain open, got %v", err)
	}

	// Global disabled blocks even MCP token verification.
	if err := store.PutKillSwitch(ctx, KillSwitchRule{
		ID:    "ks-global",
		Level: KillSwitchLevelGlobal,
		Mode:  KillSwitchModeDisabled,
	}); err != nil {
		t.Fatalf("PutKillSwitch(global) error = %v", err)
	}
	freshTok := signRS256(t, kp, jwt.MapClaims{
		"iss":   "https://sso.enterprise.internal/realms/fde",
		"sub":   "emp-active",
		"aud":   testCanonicalResourceURI,
		"scope": "mcp:read",
		"pe":    1,
		"exp":   now.Add(5 * time.Minute).Unix(),
	})
	if _, err := v.VerifyMCPToken(ctx, freshTok); !errors.Is(err, ErrKillSwitchBlocked) {
		t.Fatalf("expected ErrKillSwitchBlocked under global disabled, got %v", err)
	}
}

func TestVerifyApprovalToken_RequiresMatchingChangeIDAndApproveScope(t *testing.T) {
	ctx := context.Background()
	kp := newTestKeyPair(t, "k1")
	v, store := newTestVerifier(t, kp)
	now := time.Now()

	approvalTok := signRS256(t, kp, jwt.MapClaims{
		"iss":       "https://sso.enterprise.internal/realms/fde",
		"sub":       "mgr-2001",
		"aud":       testCanonicalResourceURI,
		"site_id":   "SITE-01",
		"scope":     "mod:store.replenish.submit:approve",
		"token_use": "approval_session",
		"change_id": "chg-9988",
		"pe":        1,
		"jti":       "jti-approve-1",
		"exp":       now.Add(2 * time.Minute).Unix(),
	})

	p, err := v.VerifyApprovalToken(ctx, approvalTok, "store.replenish.submit", "SITE-01", "chg-9988")
	if err != nil {
		t.Fatalf("VerifyApprovalToken(valid) error = %v", err)
	}
	if p.Sub != "mgr-2001" || p.ChangeID != "chg-9988" {
		t.Fatalf("unexpected principal: %+v", p)
	}

	// Mismatched change_id fails.
	if _, err := v.VerifyApprovalToken(ctx, approvalTok, "store.replenish.submit", "SITE-01", "chg-other"); !errors.Is(err, ErrChangeIDMismatch) {
		t.Fatalf("expected ErrChangeIDMismatch, got %v", err)
	}

	// Missing token_use == approval_session fails.
	wrongUseTok := signRS256(t, kp, jwt.MapClaims{
		"iss":       "https://sso.enterprise.internal/realms/fde",
		"sub":       "mgr-2001",
		"aud":       testCanonicalResourceURI,
		"site_id":   "SITE-01",
		"scope":     "mod:store.replenish.submit:approve",
		"token_use": "mcp",
		"change_id": "chg-9988",
		"pe":        1,
		"exp":       now.Add(2 * time.Minute).Unix(),
	})
	if _, err := v.VerifyApprovalToken(ctx, wrongUseTok, "store.replenish.submit", "SITE-01", "chg-9988"); !errors.Is(err, ErrInvalidTokenUse) {
		t.Fatalf("expected ErrInvalidTokenUse, got %v", err)
	}

	// Missing approve scope fails.
	noApproveScope := signRS256(t, kp, jwt.MapClaims{
		"iss":       "https://sso.enterprise.internal/realms/fde",
		"sub":       "mgr-2001",
		"aud":       testCanonicalResourceURI,
		"site_id":   "SITE-01",
		"scope":     "mod:store.replenish.submit:stage",
		"token_use": "approval_session",
		"change_id": "chg-9988",
		"pe":        1,
		"exp":       now.Add(2 * time.Minute).Unix(),
	})
	if _, err := v.VerifyApprovalToken(ctx, noApproveScope, "store.replenish.submit", "SITE-01", "chg-9988"); !errors.Is(err, ErrMissingApproveScope) {
		t.Fatalf("expected ErrMissingApproveScope, got %v", err)
	}

	// Revoked pe fails.
	_, _ = store.IncrementPolicyEpoch(ctx, "mgr-2001")
	_, _ = store.IncrementPolicyEpoch(ctx, "mgr-2001")
	if _, err := v.VerifyApprovalToken(ctx, approvalTok, "store.replenish.submit", "SITE-01", "chg-9988"); !errors.Is(err, ErrTokenRevoked) {
		t.Fatalf("expected ErrTokenRevoked, got %v", err)
	}
}

func TestDownstreamAuth_NeverPassesThroughInboundToken(t *testing.T) {
	ctx := context.Background()
	store := NewInMemoryAuthStore()
	_ = store.SetUserMapping(ctx, "emp-1001", "wms-api", "LEGACY_WMS_8842")

	// Encrypt secrets via EnvelopeCipher to verify zero-plaintext integration.
	kek := make([]byte, 32)
	_, _ = rand.Read(kek)
	cipher, err := security.NewEnvelopeCipher("v1", map[string][]byte{"v1": kek})
	if err != nil {
		t.Fatalf("NewEnvelopeCipher error = %v", err)
	}
	encHMAC, _ := cipher.EncryptString("hmac-signing-secret-xyz", "connector:wms-api")
	encSvc, _ := cipher.EncryptString("svc-token-999", "connector:finance-api")

	secrets := NewEncryptedSecretResolver(cipher, map[string]string{
		"wms-api":     encHMAC,
		"finance-api": encSvc,
	})

	oboExchanger := OBOTokenExchangerFunc(func(ctx context.Context, conn pack.Connector, principal *Principal) (string, error) {
		return "downstream-obo-token-for-" + conn.ID + "-" + principal.Sub, nil
	})

	provider := NewDownstreamAuthProvider(DownstreamAuthConfig{
		Store:        store,
		Secrets:      secrets,
		OBOExchanger: oboExchanger,
	})

	inboundMCPToken := "eyJ-INBOUND-MCP-BEARER-MUST-NEVER-LEAK"
	principal := &Principal{
		Sub:      "emp-1001",
		SiteID:   "SITE-SH-01",
		RawToken: inboundMCPToken,
	}

	// Mode 1: oauth_obo
	reqOBO := httptest.NewRequest(http.MethodGet, "http://mall.internal/api/items", nil)
	reqOBO.Header.Set("Authorization", "Bearer "+inboundMCPToken)
	err = provider.Apply(ctx, reqOBO, pack.Connector{ID: "mall-api", AuthMode: pack.AuthModeOAuthOBO}, principal)
	if err != nil {
		t.Fatalf("Apply(oauth_obo) error = %v", err)
	}
	if strings.Contains(reqOBO.Header.Get("Authorization"), inboundMCPToken) {
		t.Fatalf("inbound MCP token leaked in oauth_obo mode")
	}
	if reqOBO.Header.Get("Authorization") != "Bearer downstream-obo-token-for-mall-api-emp-1001" {
		t.Fatalf("unexpected OBO Authorization header: %q", reqOBO.Header.Get("Authorization"))
	}

	// Mode 2: hub_signed_header
	reqSig := httptest.NewRequest(http.MethodPost, "http://wms.internal/api/orders", nil)
	reqSig.Header.Set("Authorization", "Bearer "+inboundMCPToken)
	err = provider.Apply(ctx, reqSig, pack.Connector{ID: "wms-api", AuthMode: pack.AuthModeHubSignedHeader}, principal)
	if err != nil {
		t.Fatalf("Apply(hub_signed_header) error = %v", err)
	}
	if reqSig.Header.Get("Authorization") != "" {
		t.Fatalf("Authorization header must be stripped in hub_signed_header mode, got %q", reqSig.Header.Get("Authorization"))
	}
	if reqSig.Header.Get("X-Act-As-User") != "LEGACY_WMS_8842" {
		t.Fatalf("expected mapped legacy user LEGACY_WMS_8842, got %q", reqSig.Header.Get("X-Act-As-User"))
	}
	if reqSig.Header.Get("X-Site-Id") != "SITE-SH-01" {
		t.Fatalf("expected X-Site-Id SITE-SH-01, got %q", reqSig.Header.Get("X-Site-Id"))
	}
	if !VerifyHubSignature(reqSig, "hmac-signing-secret-xyz") {
		t.Fatalf("X-Hub-Sig verification failed: sig=%q ts=%q", reqSig.Header.Get("X-Hub-Sig"), reqSig.Header.Get("X-Hub-Timestamp"))
	}

	// Mode 3: service_account
	reqSvc := httptest.NewRequest(http.MethodGet, "http://finance.internal/api/cost", nil)
	reqSvc.Header.Set("Authorization", "Bearer "+inboundMCPToken)
	err = provider.Apply(ctx, reqSvc, pack.Connector{ID: "finance-api", AuthMode: pack.AuthModeServiceAccount}, principal)
	if err != nil {
		t.Fatalf("Apply(service_account) error = %v", err)
	}
	if strings.Contains(reqSvc.Header.Get("Authorization"), inboundMCPToken) {
		t.Fatalf("inbound MCP token leaked in service_account mode")
	}
	if reqSvc.Header.Get("Authorization") != "Bearer svc-token-999" {
		t.Fatalf("unexpected service_account Authorization header: %q", reqSvc.Header.Get("Authorization"))
	}
}

func TestPermissionClient_LazyCacheBypassNamespaceIsolationAndFailClosed(t *testing.T) {
	ctx := context.Background()
	eng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("NewEngine error = %v", err)
	}

	var calls atomic.Int32
	var revokeApprove atomic.Bool
	var failUpstream atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if failUpstream.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		perms := []string{"order:edit", "sku:publish"}
		if !revokeApprove.Load() {
			perms = append(perms, "sku:approve")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"permissions": perms,
				"scopes": map[string]any{
					"store_ids": []string{"STORE-01", "STORE-02"},
				},
			},
		})
	}))
	defer srv.Close()

	mallConn := pack.Connector{
		ID:       "mall-api",
		Env:      pack.EnvDev,
		BaseURL:  srv.URL,
		AuthMode: pack.AuthModeServiceAccount,
		PermissionProvider: &pack.PermissionProviderSpec{
			EndpointID:      "get_user_permissions",
			PermissionsExpr: "resp.data.permissions",
			DataScopesExpr:  "resp.data.scopes",
			CacheTTLSeconds: 180,
		},
		Endpoints: map[string]pack.EndpointSpec{
			"get_user_permissions": {
				ID:     "get_user_permissions",
				Method: http.MethodGet,
				Path:   "/api/v1/permissions",
				Kind:   pack.EndpointKindQuery,
			},
		},
	}

	p := &pack.Pack{
		Manifest:   pack.Manifest{ID: "mall", Namespace: "mall", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{"mall-api": mallConn},
		Capabilities: map[string]pack.Capability{
			"mall.sku.publish": {
				ID: "mall.sku.publish",
				RequiredPermissions: pack.PermissionRequirement{
					ConnectorID: "mall-api",
					Match:       "ALL",
					Keys:        []string{"order:edit", "sku:publish"},
				},
				ApprovalPermissions: pack.PermissionRequirement{
					ConnectorID: "mall-api",
					Match:       "ALL",
					Keys:        []string{"sku:approve"},
				},
			},
		},
	}

	downstream := NewDownstreamAuthProvider(DownstreamAuthConfig{
		Secrets: NewStaticSecretResolver(map[string]string{"mall-api": "svc-mall-secret"}),
	})
	cache := NewInMemoryPermissionCache()
	permClient := NewPermissionClient(srv.Client(), eng, downstream, cache)
	principal := &Principal{Sub: "emp-42", SiteID: "SITE-01"}

	// 1. First read hits upstream lazily (calls == 1) and isolates namespace with <connector_id>::<perm_key>.
	pset, err := permClient.CheckCapabilityAccess(ctx, p, "mall.sku.publish", principal, false, false)
	if err != nil {
		t.Fatalf("CheckCapabilityAccess(initial) error = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 upstream call, got %d", calls.Load())
	}
	if !pset.Has("mall-api::order:edit") {
		t.Fatalf("expected qualified key mall-api::order:edit, got %+v", pset.Permissions)
	}
	// Namespace isolation: mall-api::order:edit MUST NOT satisfy wms-api::order:edit.
	if pset.Has("wms-api::order:edit") {
		t.Fatalf("namespace isolation violated: mall-api permission matched wms-api")
	}
	if len(pset.DataScopes["store_ids"]) != 2 || pset.DataScopes["store_ids"][0] != "STORE-01" {
		t.Fatalf("unexpected extracted data_scopes: %+v", pset.DataScopes)
	}

	// 2. Second non-approval read hits cache (calls stays 1).
	if _, err := permClient.CheckCapabilityAccess(ctx, p, "mall.sku.publish", principal, false, false); err != nil {
		t.Fatalf("CheckCapabilityAccess(cached) error = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected cached read (1 upstream call), got %d", calls.Load())
	}

	// 3. Revoke sku:approve upstream; high-risk write confirmation (forApproval=true) MUST bypass cache live!
	revokeApprove.Store(true)
	if _, err := permClient.CheckCapabilityAccess(ctx, p, "mall.sku.publish", principal, true, false); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied on live approval re-check, got %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected approval check to bypass cache (2 upstream calls), got %d", calls.Load())
	}

	// 4. Fail-Closed: upstream 500 during live re-check MUST fail closed (never fall back to stale cache).
	failUpstream.Store(true)
	if _, err := permClient.FetchPermissions(ctx, mallConn, principal, true); !errors.Is(err, ErrPermissionProviderFailed) {
		t.Fatalf("expected ErrPermissionProviderFailed (Fail-Closed), got %v", err)
	}

	// 5. Webhook invalidation clears cache, so even non-bypass read fails closed when upstream is down.
	if err := permClient.InvalidateCache(ctx, "mall-api", "emp-42"); err != nil {
		t.Fatalf("InvalidateCache error = %v", err)
	}
	if _, err := permClient.FetchPermissions(ctx, mallConn, principal, false); !errors.Is(err, ErrPermissionProviderFailed) {
		t.Fatalf("expected Fail-Closed after cache invalidation, got %v", err)
	}
}
