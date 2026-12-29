package auth

import (
	"errors"
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

func TestExtractTenantEnv_EnforcesRequiredAndValidEnum(t *testing.T) {
	t.Run("accepts valid tid and env", func(t *testing.T) {
		tid, env, err := ExtractTenantEnv(jwt.MapClaims{"tid": "tenant-a", "env": "staging"}, true)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if tid != "tenant-a" || env != "staging" {
			t.Fatalf("got (%q, %q), want (tenant-a, staging)", tid, env)
		}
	})

	t.Run("rejects missing tid when enforced", func(t *testing.T) {
		_, _, err := ExtractTenantEnv(jwt.MapClaims{"env": "prod"}, true)
		if !errors.Is(err, ErrMissingTenantOrEnv) {
			t.Fatalf("expected ErrMissingTenantOrEnv, got %v", err)
		}
	})

	t.Run("rejects missing env when enforced", func(t *testing.T) {
		_, _, err := ExtractTenantEnv(jwt.MapClaims{"tid": "tenant-a"}, true)
		if !errors.Is(err, ErrMissingTenantOrEnv) {
			t.Fatalf("expected ErrMissingTenantOrEnv, got %v", err)
		}
	})

	t.Run("rejects invalid env enum outside dev/staging/prod", func(t *testing.T) {
		_, _, err := ExtractTenantEnv(jwt.MapClaims{"tid": "tenant-a", "env": "qa"}, true)
		if !errors.Is(err, ErrMissingTenantOrEnv) {
			t.Fatalf("expected ErrMissingTenantOrEnv for invalid env, got %v", err)
		}
	})

	t.Run("rejects invalid env even when enforcement is legacy-relaxed", func(t *testing.T) {
		_, _, err := ExtractTenantEnv(jwt.MapClaims{"tid": "tenant-a", "env": "uat"}, false)
		if !errors.Is(err, ErrMissingTenantOrEnv) {
			t.Fatalf("expected ErrMissingTenantOrEnv for bogus env, got %v", err)
		}
	})
}

func TestRequirePrincipalTenantEnv(t *testing.T) {
	if _, _, err := RequirePrincipalTenantEnv(nil); !errors.Is(err, ErrMissingToken) {
		t.Fatalf("nil principal must fail with ErrMissingToken, got %v", err)
	}
	if _, _, err := RequirePrincipalTenantEnv(&Principal{TenantID: "t1", Env: "invalid"}); !errors.Is(err, ErrMissingTenantOrEnv) {
		t.Fatalf("invalid env must fail, got %v", err)
	}
	tid, env, err := RequirePrincipalTenantEnv(&Principal{TenantID: "t1", Env: "prod"})
	if err != nil || tid != "t1" || env != "prod" {
		t.Fatalf("unexpected result (%q, %q, %v)", tid, env, err)
	}
}
