package auth

import (
	"errors"
	"fmt"
	"strings"

	"github.com/golang-jwt/jwt/v5"
)

// ErrMissingTenantOrEnv is returned when strict multi-tenant mode requires tid and env claims.
var ErrMissingTenantOrEnv = errors.New("auth: TOKEN_MISSING_TENANT_OR_ENV")

// IsValidEnv reports whether env is one of the three isolated runtime environments.
func IsValidEnv(env string) bool {
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "dev", "staging", "prod":
		return true
	default:
		return false
	}
}

// ExtractTenantEnv extracts (tenant_id, env) from JWT claims (`tid` / `tenant_id` and `env`).
// When strict is true, missing tid/env or invalid env values return ErrMissingTenantOrEnv.
func ExtractTenantEnv(claims jwt.MapClaims, strict bool) (string, string, error) {
	tid := strings.TrimSpace(claimString(claims, "tid"))
	if tid == "" {
		tid = strings.TrimSpace(claimString(claims, "tenant_id"))
	}
	env := strings.ToLower(strings.TrimSpace(claimString(claims, "env")))

	if env != "" && !IsValidEnv(env) {
		return "", "", fmt.Errorf("%w: invalid env %q", ErrMissingTenantOrEnv, env)
	}
	if strict && (tid == "" || env == "") {
		return "", "", fmt.Errorf("%w: tid and env claims are required", ErrMissingTenantOrEnv)
	}
	return tid, env, nil
}

// RequirePrincipalTenantEnv enforces non-empty valid (TenantID, Env) on a verified Principal.
func RequirePrincipalTenantEnv(p *Principal) (string, string, error) {
	if p == nil {
		return "", "", ErrMissingToken
	}
	tid := strings.TrimSpace(p.TenantID)
	env := strings.ToLower(strings.TrimSpace(p.Env))
	if tid == "" || !IsValidEnv(env) {
		return "", "", fmt.Errorf("%w: principal missing valid tenant_id or env", ErrMissingTenantOrEnv)
	}
	return tid, env, nil
}

// EffectiveTenantEnv returns normalized (tenant_id, env) with fallback defaults for legacy callers.
func EffectiveTenantEnv(p *Principal) (string, string) {
	if p == nil {
		return "default", "prod"
	}
	tid := strings.TrimSpace(p.TenantID)
	if tid == "" {
		tid = "default"
	}
	env := strings.ToLower(strings.TrimSpace(p.Env))
	if !IsValidEnv(env) {
		env = "prod"
	}
	return tid, env
}

// TenantEnvScope identifies a hard-isolated (tenant_id, env) execution and storage boundary.
type TenantEnvScope struct {
	TenantID string
	Env      string
}

// NewTenantEnvScope validates and normalizes an explicit (tenant_id, env) boundary.
func NewTenantEnvScope(tenantID, env string) (TenantEnvScope, error) {
	tid := strings.TrimSpace(tenantID)
	e := strings.ToLower(strings.TrimSpace(env))
	if tid == "" || strings.Contains(tid, ":") || !IsValidEnv(e) {
		return TenantEnvScope{}, fmt.Errorf("%w: tenant_id=%q env=%q", ErrMissingTenantOrEnv, tid, e)
	}
	return TenantEnvScope{TenantID: tid, Env: e}, nil
}

// ScopeFromPrincipal extracts a strict TenantEnvScope from a Principal (fails closed if missing).
func ScopeFromPrincipal(p *Principal) (TenantEnvScope, error) {
	tid, env, err := RequirePrincipalTenantEnv(p)
	if err != nil {
		return TenantEnvScope{}, err
	}
	return NewTenantEnvScope(tid, env)
}

// BucketKey builds a canonical in-memory map partition key "<tenant_id>::<env>".
func (s TenantEnvScope) BucketKey() string {
	return s.TenantID + "::" + s.Env
}

// RedisKey builds a hard-isolated Redis key "fde:{tenant_id}:{env}:{subspace}:{key}" (data-model.md §4).
func (s TenantEnvScope) RedisKey(subspace, key string) string {
	sub := strings.Trim(strings.TrimSpace(subspace), ":")
	k := strings.Trim(strings.TrimSpace(key), ":")
	return fmt.Sprintf("fde:%s:%s:%s:%s", s.TenantID, s.Env, sub, k)
}

// ScopedLockKey builds a tenant+env scoped business object lock key.
func (s TenantEnvScope) ScopedLockKey(businessObjectKey string) string {
	return fmt.Sprintf("%s::%s::%s", s.TenantID, s.Env, strings.TrimSpace(businessObjectKey))
}
