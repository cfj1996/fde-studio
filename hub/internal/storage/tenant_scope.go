package storage

import "github.com/cfj1996/fde-studio/hub/internal/auth"

// TenantEnvScope aliases auth.TenantEnvScope so storage and domain layers share one canonical boundary type.
type TenantEnvScope = auth.TenantEnvScope

// NewTenantEnvScope validates and normalizes an explicit (tenant_id, env) boundary.
func NewTenantEnvScope(tenantID, env string) (TenantEnvScope, error) {
	return auth.NewTenantEnvScope(tenantID, env)
}

// ScopeFromPrincipal extracts a strict TenantEnvScope from a Principal (fails closed if missing).
func ScopeFromPrincipal(p *auth.Principal) (TenantEnvScope, error) {
	return auth.ScopeFromPrincipal(p)
}

// EffectiveScopeFromPrincipal extracts (tenant_id, env) with fallback defaults for legacy callers.
func EffectiveScopeFromPrincipal(p *auth.Principal) TenantEnvScope {
	tid, env := auth.EffectiveTenantEnv(p)
	return TenantEnvScope{TenantID: tid, Env: env}
}
