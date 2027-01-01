package bizruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

type countingDistributedLocker struct {
	inner     DistributedLocker
	lockCalls atomic.Int32
}

func (c *countingDistributedLocker) Lock(ctx context.Context, key string) (func(), error) {
	c.lockCalls.Add(1)
	return c.inner.Lock(ctx, key)
}

func TestOAuthService_DistributedLockerPreventsMultiReplicaRefreshReplay(t *testing.T) {
	ctx := context.Background()
	var refreshCalls atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                           srvURL,
				"authorization_endpoint":           srvURL + "/authorize",
				"token_endpoint":                   srvURL + "/token",
				"code_challenge_methods_supported": []string{"S256"},
			})
		case "/token":
			n := refreshCalls.Add(1)
			// Simulate network latency so both replicas overlap if not serialized by the distributed lock.
			time.Sleep(60 * time.Millisecond)
			if n > 1 {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant", "error_description": "refresh token replay detected"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "rotated-access-token-v2",
				"refresh_token": "rotated-refresh-token-v2",
				"token_type":    "Bearer",
				"expires_in":    3600,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	stores := NewMemoryStores()
	cipher, err := security.NewEnvelopeCipher("test-key-v1", map[string][]byte{
		"test-key-v1": []byte("0123456789abcdef0123456789abcdef"),
	})
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	// Seed env config & an expiring OAuth binding in the shared store.
	if err := stores.EnvConfigs.SaveEnvConfig(ctx, ProdEnvConfig{
		TenantID:          "ten-dist",
		PackID:            "kp-mall",
		BaseURL:           srvURL,
		AllowPrivateNet:   true,
		OAuthDiscoveryURL: srvURL + "/.well-known/oauth-authorization-server",
		OAuthClientID:     "hub-client",
	}); err != nil {
		t.Fatalf("SaveEnvConfig: %v", err)
	}

	aad := oauthTokenAAD("ten-dist", "fde_alice", "kp-mall")
	accEnv, err := cipher.Encrypt([]byte("expired-access-v1"), aad)
	if err != nil {
		t.Fatal(err)
	}
	refEnv, err := cipher.Encrypt([]byte("single-use-refresh-v1"), aad)
	if err != nil {
		t.Fatal(err)
	}
	if err := stores.OAuth.SaveBinding(ctx, EmployeeOAuthBinding{
		TenantID:        "ten-dist",
		FDEUserID:       "fde_alice",
		PackID:          "kp-mall",
		Issuer:          srvURL,
		Resource:        srvURL,
		AccessTokenEnv:  accEnv,
		RefreshTokenEnv: refEnv,
		ExpiresAt:       now.Add(10 * time.Second), // inside 60s refreshSkew
		Status:          BindingStatusActive,
		UpdatedAt:       now,
	}); err != nil {
		t.Fatalf("SaveBinding: %v", err)
	}

	// Create TWO separate OAuthService instances (simulating 2 Hub replicas) sharing ONE DistributedLocker.
	sharedLocker := &countingDistributedLocker{inner: NewLocalKeyedLocker()}
	replicaA := NewOAuthService(stores, cipher, OAuthServiceOptions{Now: clock, Locker: sharedLocker})
	replicaB := NewOAuthService(stores, cipher, OAuthServiceOptions{Now: clock, Locker: sharedLocker})

	principal := engine.Principal{TenantID: "ten-dist", FDEUserID: "fde_alice"}
	var wg sync.WaitGroup
	results := make([]string, 6)
	errs := make([]error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		svc := replicaA
		if i%2 == 1 {
			svc = replicaB
		}
		go func(idx int, s *OAuthService) {
			defer wg.Done()
			results[idx], errs[idx] = s.AccessToken(ctx, principal, "kp-mall")
		}(i, svc)
	}
	wg.Wait()

	for i := range results {
		if errs[i] != nil {
			t.Fatalf("replica call %d failed: %v", i, errs[i])
		}
		if results[i] != "rotated-access-token-v2" {
			t.Fatalf("replica call %d got token %q, want rotated-access-token-v2", i, results[i])
		}
	}
	if got := refreshCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 upstream refresh across both replicas, got %d", got)
	}
	if sharedLocker.lockCalls.Load() < 2 {
		t.Fatalf("expected distributed locker to be invoked by concurrent replicas, got %d", sharedLocker.lockCalls.Load())
	}
}
