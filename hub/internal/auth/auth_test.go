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
	"testing"
	"time"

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
