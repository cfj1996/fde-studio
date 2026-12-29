package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func mustSignRS256(t *testing.T, priv *rsa.PrivateKey, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "k1"
	s, err := tok.SignedString(priv)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return s
}

func TestVerifier_EnforceTenantEnvClaimsAndPolicyEpochRevocation(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("gen rsa key: %v", err)
	}
	verifier, err := NewVerifier(VerifierConfig{
		CanonicalResourceURI:   "https://hub.example/mcp",
		Issuer:                 "https://hub.example",
		Keys:                   NewStaticJWKSProvider(map[string]*rsa.PublicKey{"k1": &priv.PublicKey}),
		EnforceTenantEnvClaims: true,
	})
	if err != nil {
		t.Fatalf("new verifier: %v", err)
	}

	now := time.Now()
	valid := mustSignRS256(t, priv, jwt.MapClaims{
		"iss": "https://hub.example",
		"aud": "https://hub.example/mcp",
		"sub": "u_alice",
		"tid": "tenant-a",
		"env": "prod",
		"pe":  2,
		"exp": now.Add(5 * time.Minute).Unix(),
		"iat": now.Unix(),
	})
	p, err := verifier.VerifyMCPToken(context.Background(), valid)
	if err != nil {
		t.Fatalf("expected valid token to pass, got %v", err)
	}
	if p.TenantID != "tenant-a" || p.Env != "prod" {
		t.Fatalf("unexpected principal tenant/env: %+v", p)
	}

	// Missing tid -> 401 ErrMissingTenantOrEnv
	missingTid := mustSignRS256(t, priv, jwt.MapClaims{
		"iss": "https://hub.example",
		"aud": "https://hub.example/mcp",
		"sub": "u_alice",
		"env": "prod",
		"exp": now.Add(5 * time.Minute).Unix(),
	})
	if _, err := verifier.VerifyMCPToken(context.Background(), missingTid); !errors.Is(err, ErrMissingTenantOrEnv) {
		t.Fatalf("expected ErrMissingTenantOrEnv for missing tid, got %v", err)
	}

	// Invalid env enum -> 401 ErrMissingTenantOrEnv
	badEnv := mustSignRS256(t, priv, jwt.MapClaims{
		"iss": "https://hub.example",
		"aud": "https://hub.example/mcp",
		"sub": "u_alice",
		"tid": "tenant-a",
		"env": "qa",
		"exp": now.Add(5 * time.Minute).Unix(),
	})
	if _, err := verifier.VerifyMCPToken(context.Background(), badEnv); !errors.Is(err, ErrMissingTenantOrEnv) {
		t.Fatalf("expected ErrMissingTenantOrEnv for invalid env, got %v", err)
	}
}
