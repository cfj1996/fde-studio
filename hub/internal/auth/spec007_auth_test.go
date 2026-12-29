package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/security"
)

func TestEncryptedSecretResolver_TenantEnvAADIsolation(t *testing.T) {
	kek := []byte("0123456789abcdef0123456789abcdef")
	cipher, err := security.NewEnvelopeCipher("v1", map[string][]byte{"v1": kek})
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}
	resolver := auth.NewEncryptedSecretResolver(cipher, nil)

	aadA := auth.ScopedSecretKey("tenant-a", "prod", "erp")
	envA, err := cipher.EncryptString("secret-for-tenant-a", aadA)
	if err != nil {
		t.Fatalf("EncryptString A: %v", err)
	}
	aadB := auth.ScopedSecretKey("tenant-b", "prod", "erp")
	envB, err := cipher.EncryptString("secret-for-tenant-b", aadB)
	if err != nil {
		t.Fatalf("EncryptString B: %v", err)
	}

	resolver.PutScopedEncrypted("tenant-a", "prod", "erp", envA)
	resolver.PutScopedEncrypted("tenant-b", "prod", "erp", envB)

	gotA, err := resolver.ResolveScopedSecret(context.Background(), "tenant-a", "prod", "erp")
	if err != nil || gotA != "secret-for-tenant-a" {
		t.Fatalf("tenant-a resolve failed: got=%q err=%v", gotA, err)
	}
	gotB, err := resolver.ResolveScopedSecret(context.Background(), "tenant-b", "prod", "erp")
	if err != nil || gotB != "secret-for-tenant-b" {
		t.Fatalf("tenant-b resolve failed: got=%q err=%v", gotB, err)
	}

	// Cross-env or unknown tenant MUST NOT see tenant-a's secret.
	if _, err := resolver.ResolveScopedSecret(context.Background(), "tenant-a", "staging", "erp"); !errors.Is(err, auth.ErrSecretNotFound) {
		t.Fatalf("expected ErrSecretNotFound across env, got %v", err)
	}
	if _, err := resolver.ResolveScopedSecret(context.Background(), "tenant-c", "prod", "erp"); !errors.Is(err, auth.ErrSecretNotFound) {
		t.Fatalf("expected ErrSecretNotFound for tenant-c, got %v", err)
	}

	// Tampering / copying tenant-a ciphertext into tenant-c slot MUST fail AES-GCM AAD verification!
	resolver.PutScopedEncrypted("tenant-c", "prod", "erp", envA)
	if _, err := resolver.ResolveScopedSecret(context.Background(), "tenant-c", "prod", "erp"); err == nil {
		t.Fatal("expected AES-GCM AAD verification error when tenant-a envelope is placed in tenant-c slot")
	}

	// DefaultDownstreamAuthProvider MUST apply tenant-isolated credentials for identical connector_id.
	provider := auth.NewDownstreamAuthProvider(auth.DownstreamAuthConfig{Secrets: resolver})
	conn := pack.Connector{ID: "erp", Env: "prod", AuthMode: pack.AuthModeServiceAccount}
	reqA, _ := http.NewRequest(http.MethodGet, "https://erp.example/items", nil)
	if err := provider.Apply(context.Background(), reqA, conn, &auth.Principal{Sub: "alice", TenantID: "tenant-a", Env: "prod"}); err != nil {
		t.Fatalf("Apply tenant-a: %v", err)
	}
	if got := reqA.Header.Get("Authorization"); got != "Bearer secret-for-tenant-a" {
		t.Fatalf("expected tenant-a secret, got %q", got)
	}

	reqB, _ := http.NewRequest(http.MethodGet, "https://erp.example/items", nil)
	if err := provider.Apply(context.Background(), reqB, conn, &auth.Principal{Sub: "bob", TenantID: "tenant-b", Env: "prod"}); err != nil {
		t.Fatalf("Apply tenant-b: %v", err)
	}
	if got := reqB.Header.Get("Authorization"); got != "Bearer secret-for-tenant-b" {
		t.Fatalf("expected tenant-b secret, got %q", got)
	}
}

func TestPermissionClient_CrossConnectorPermissionUnionMatchALL(t *testing.T) {
	erpPerms := []string{"goods:read"}
	mallPerms := []string{"retail:read"}

	erpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"perms": erpPerms})
	}))
	defer erpSrv.Close()

	mallSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"perms": mallPerms})
	}))
	defer mallSrv.Close()

	celEng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	pc := auth.NewPermissionClient(erpSrv.Client(), celEng, nil, auth.NewInMemoryPermissionCache())

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "goods", Namespace: "goods", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"micro": {
				ID: "micro", Env: pack.EnvProd, BaseURL: erpSrv.URL, AuthMode: pack.AuthModeServiceAccount,
				PermissionProvider: &pack.PermissionProviderSpec{EndpointID: "perms", PermissionsExpr: "resp.perms"},
				Endpoints: map[string]pack.EndpointSpec{
					"perms": {ID: "perms", Method: "GET", Path: "/perms", Kind: pack.EndpointKindQuery},
					"page": {
						ID: "page", Method: "POST", Path: "/goods/page", Kind: pack.EndpointKindQuery, ReadOnlyConfirmed: true,
						RequiredPermissions: &pack.PermissionRequirement{Keys: []string{"goods:read"}},
					},
				},
			},
			"mall": {
				ID: "mall", Env: pack.EnvProd, BaseURL: mallSrv.URL, AuthMode: pack.AuthModeServiceAccount,
				PermissionProvider: &pack.PermissionProviderSpec{EndpointID: "perms", PermissionsExpr: "resp.perms"},
				Endpoints: map[string]pack.EndpointSpec{
					"perms": {ID: "perms", Method: "GET", Path: "/perms", Kind: pack.EndpointKindQuery},
					"levels": {
						ID: "levels", Method: "GET", Path: "/levels", Kind: pack.EndpointKindQuery,
						RequiredPermissions: &pack.PermissionRequirement{Keys: []string{"retail:read"}},
					},
				},
			},
		},
		Capabilities: map[string]pack.Capability{
			"goods.combined": {
				ID: "goods.combined",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps: []pack.StepSpec{
						{ID: "s1", Op: pack.OpCall, Call: "micro.page"},
						{ID: "s2", Op: pack.OpCall, Call: "mall.levels"},
					},
				},
			},
		},
	}

	user := &auth.Principal{Sub: "u_alice", TenantID: "t1", Env: "prod"}
	pset, err := pc.CheckCapabilityAccess(context.Background(), p, "goods.combined", user, false, true)
	if err != nil {
		t.Fatalf("expected union check to pass when user has both connectors' permissions, got %v", err)
	}
	if !pset.Has("micro::goods:read") || !pset.Has("mall::retail:read") {
		t.Fatalf("expected merged permission set across connectors, got %+v", pset.Permissions)
	}

	// Revoke permission on second connector (mall) -> Match=ALL MUST fail closed!
	mallPerms = []string{}
	if _, err := pc.CheckCapabilityAccess(context.Background(), p, "goods.combined", user, false, true); !errors.Is(err, auth.ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied when second connector lacks permission, got %v", err)
	}
}
