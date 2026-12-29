package storage

import "testing"

func TestTenantEnvScope_NormalizationAndRedisPrefix(t *testing.T) {
	sc, err := NewTenantEnvScope("tenant-alpha", "staging")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if got := sc.RedisKey("jti", "tok_123"); got != "fde:tenant-alpha:staging:jti:tok_123" {
		t.Fatalf("unexpected redis key: %s", got)
	}
	if got := sc.ScopedLockKey("order:1001"); got != "tenant-alpha::staging::order:1001" {
		t.Fatalf("unexpected lock key: %s", got)
	}
	if got := sc.BucketKey(); got != "tenant-alpha::staging" {
		t.Fatalf("unexpected bucket key: %s", got)
	}
}

func TestTenantEnvScope_RejectsInvalidTenantOrEnv(t *testing.T) {
	if _, err := NewTenantEnvScope("", "prod"); err == nil {
		t.Fatal("expected error for empty tenant_id")
	}
	if _, err := NewTenantEnvScope("t1", "qa"); err == nil {
		t.Fatal("expected error for invalid env")
	}
	if _, err := NewTenantEnvScope("t1:bad", "prod"); err == nil {
		t.Fatal("expected error for colon injection in tenant_id")
	}
}
