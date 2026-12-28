package control

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
)

func TestCompositeAuthenticator_StaticJWTAndDevToken(t *testing.T) {
	ctx := context.Background()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	accStore := auth.NewInMemoryAccountStore()
	sessStore := auth.NewInMemorySessionStore()
	epochs := auth.NewInMemoryAuthStore()
	accSvc := auth.NewAccountService(accStore, epochs)
	sessMgr, _ := auth.NewSessionManager(sessStore, epochs, auth.SessionConfig{PrivateKey: priv, Issuer: "fde-hub"})

	invAdmin, _ := accSvc.IssueInvite(ctx, auth.IssueInviteInput{TenantID: "ten-1", Email: "admin@t.local", Role: auth.RoleTenantAdmin})
	adminUser, _ := accSvc.AcceptInvite(ctx, invAdmin.Invite.InviteID, invAdmin.InviteToken, "Admin", "StrongPass1!")
	adminPair, _ := sessMgr.CreateSession(ctx, adminUser, auth.DeviceMeta{})

	invDev, _ := accSvc.IssueInvite(ctx, auth.IssueInviteInput{TenantID: "ten-1", Email: "dev@t.local", Role: auth.RoleFDEDeveloper})
	devUser, _ := accSvc.AcceptInvite(ctx, invDev.Invite.InviteID, invDev.InviteToken, "Dev", "StrongPass1!")
	dtRes, _ := accSvc.IssueDeveloperToken(ctx, devUser.UserID, "Studio", []string{"pack:submit", "catalog:read"}, time.Hour)

	invTen2, _ := accSvc.IssueInvite(ctx, auth.IssueInviteInput{TenantID: "ten-2", Email: "admin2@t2.local", Role: auth.RoleTenantAdmin})
	adminUser2, _ := accSvc.AcceptInvite(ctx, invTen2.Invite.InviteID, invTen2.InviteToken, "Admin2", "StrongPass1!")
	adminPair2, _ := sessMgr.CreateSession(ctx, adminUser2, auth.DeviceMeta{})

	invMem, _ := accSvc.IssueInvite(ctx, auth.IssueInviteInput{TenantID: "ten-1", Email: "member@t.local", Role: auth.RoleMember})
	memUser, _ := accSvc.AcceptInvite(ctx, invMem.Invite.InviteID, invMem.InviteToken, "Member", "StrongPass1!")
	memPair, _ := sessMgr.CreateSession(ctx, memUser, auth.DeviceMeta{})

	comp := &CompositeAuthenticator{
		Static: NewStaticTokenAuthenticator(map[string]AdminPrincipal{
			"static-adm":        {UserID: "sys", Role: RolePlatformAdmin},
			"static-ten-scoped": {UserID: "sys2", TenantID: "ten-static", Role: RoleOperator},
		}),
		Sessions: sessMgr,
		Accounts: accSvc,
	}

	// 1a. Static token without explicit TenantID defaults to "default"
	r1 := httptest.NewRequest(http.MethodGet, "/control/v1/packs", nil)
	r1.Header.Set("Authorization", "Bearer static-adm")
	if p, err := comp.Authenticate(r1); err != nil || p.Role != RolePlatformAdmin || p.TenantID != "default" {
		t.Fatalf("static auth failed: err=%v p=%+v (want TenantID=default)", err, p)
	}

	// 1b. Static token with explicit TenantID preserves TenantID
	r1b := httptest.NewRequest(http.MethodGet, "/control/v1/packs", nil)
	r1b.Header.Set("Authorization", "Bearer static-ten-scoped")
	if p, err := comp.Authenticate(r1b); err != nil || p.Role != RoleOperator || p.TenantID != "ten-static" {
		t.Fatalf("static scoped auth failed: err=%v p=%+v (want TenantID=ten-static)", err, p)
	}

	// 2a. EdDSA JWT for tenant_admin in ten-1 -> RolePlatformAdmin + TenantID="ten-1"
	r2 := httptest.NewRequest(http.MethodGet, "/control/v1/packs", nil)
	r2.Header.Set("Authorization", "Bearer "+adminPair.AccessToken)
	if p, err := comp.Authenticate(r2); err != nil || p.Role != RolePlatformAdmin || p.TenantID != "ten-1" {
		t.Fatalf("jwt auth ten-1 failed: err=%v p=%+v", err, p)
	}

	// 2b. EdDSA JWT for tenant_admin in ten-2 -> RolePlatformAdmin + TenantID="ten-2"
	r2b := httptest.NewRequest(http.MethodGet, "/control/v1/packs", nil)
	r2b.Header.Set("Authorization", "Bearer "+adminPair2.AccessToken)
	if p, err := comp.Authenticate(r2b); err != nil || p.Role != RolePlatformAdmin || p.TenantID != "ten-2" {
		t.Fatalf("jwt auth ten-2 failed: err=%v p=%+v", err, p)
	}

	// 2c. EdDSA JWT for member -> RoleMember + TenantID="ten-1" (allowing control routes to respond 403 Forbidden)
	r2c := httptest.NewRequest(http.MethodPost, "/control/v1/knowledge/drafts", nil)
	r2c.Header.Set("Authorization", "Bearer "+memPair.AccessToken)
	if p, err := comp.Authenticate(r2c); err != nil || p.Role != RoleMember || p.TenantID != "ten-1" {
		t.Fatalf("jwt auth member failed: err=%v p=%+v", err, p)
	}

	// 3. Developer token -> RolePackSubmitter + TenantID="ten-1"
	r3 := httptest.NewRequest(http.MethodPost, "/control/v1/submissions", nil)
	r3.Header.Set("Authorization", "Bearer "+dtRes.PlaintextToken)
	if p, err := comp.Authenticate(r3); err != nil || p.Role != RolePackSubmitter || p.TenantID != "ten-1" {
		t.Fatalf("dev token auth failed: err=%v p=%+v", err, p)
	}

	// 4. Revoked developer token -> ErrUnauthorized
	if err := accSvc.RevokeDeveloperToken(ctx, "ten-1", dtRes.Token.TokenID); err != nil {
		t.Fatalf("RevokeDeveloperToken: %v", err)
	}
	if _, err := comp.Authenticate(r3); err == nil {
		t.Fatal("expected revoked developer token to fail authentication")
	}

	// 5. Disabled user increments policy_epoch -> existing JWT fails authentication
	disabled := auth.AccountStatusDisabled
	if _, _, err := accSvc.UpdateUser(ctx, "ten-1", memUser.UserID, adminUser.UserID, auth.UpdateUserInput{Status: &disabled}); err != nil {
		t.Fatalf("disable member: %v", err)
	}
	if _, err := comp.Authenticate(r2c); err == nil {
		t.Fatal("expected disabled user JWT with stale policy_epoch to fail authentication")
	}
}
