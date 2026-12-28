package control

import (
	"net/http"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
)

// CompositeAuthenticator checks static platform tokens, Hub EdDSA Session JWTs,
// and revocable FDE Studio developer tokens (fdetok_*) in order.
type CompositeAuthenticator struct {
	Static   AdminAuthenticator
	Sessions *auth.SessionManager
	Accounts *auth.AccountService
}

// Authenticate resolves the AdminPrincipal from Authorization: Bearer or X-Admin-Token.
func (c *CompositeAuthenticator) Authenticate(r *http.Request) (*AdminPrincipal, error) {
	if r == nil {
		return nil, ErrUnauthorized
	}

	// 1. Static operator tokens (automation / CLI fallback).
	if c.Static != nil {
		if p, err := c.Static.Authenticate(r); err == nil && p != nil {
			cp := *p
			cp.TenantID = normalizeTenantID(cp.TenantID)
			return &cp, nil
		}
	}

	raw := strings.TrimSpace(r.Header.Get("X-Admin-Token"))
	if raw == "" {
		authz := strings.TrimSpace(r.Header.Get("Authorization"))
		if len(authz) >= 7 && strings.EqualFold(authz[:7], "Bearer ") {
			raw = strings.TrimSpace(authz[7:])
		}
	}
	if raw == "" {
		return nil, ErrUnauthorized
	}

	// 2. Revocable FDE Studio submit token (fdetok_*).
	if strings.HasPrefix(raw, "fdetok_") && c.Accounts != nil {
		tok, user, err := c.Accounts.VerifyDeveloperToken(r.Context(), raw)
		if err != nil {
			return nil, ErrUnauthorized
		}
		tenantID := strings.TrimSpace(user.TenantID)
		if tenantID == "" {
			tenantID = strings.TrimSpace(tok.TenantID)
		}
		return &AdminPrincipal{
			UserID:      user.UserID,
			TenantID:    normalizeTenantID(tenantID),
			Role:        RolePackSubmitter,
			DisplayName: user.DisplayName,
		}, nil
	}

	// 3. Hub EdDSA session Access Token (tenant_admin / operator / auditor / fde_developer / member).
	if c.Sessions != nil {
		claims, err := c.Sessions.VerifyAccessToken(r.Context(), raw)
		if err != nil {
			return nil, ErrUnauthorized
		}
		role, ok := mapAccountRoleToAdminRole(claims.Role)
		if !ok {
			return nil, ErrUnauthorized
		}
		return &AdminPrincipal{
			UserID:      claims.Subject,
			TenantID:    normalizeTenantID(claims.TenantID),
			Role:        role,
			DisplayName: claims.Subject,
		}, nil
	}

	return nil, ErrUnauthorized
}

func mapAccountRoleToAdminRole(r auth.AccountRole) (AdminRole, bool) {
	switch r {
	case auth.RoleTenantAdmin:
		return RolePlatformAdmin, true
	case auth.RoleOperator:
		return RoleOperator, true
	case auth.RoleAuditor:
		return RoleAuditor, true
	case auth.RoleFDEDeveloper:
		return RolePackSubmitter, true
	case auth.RoleMember:
		return RoleMember, true
	default:
		return "", false
	}
}
