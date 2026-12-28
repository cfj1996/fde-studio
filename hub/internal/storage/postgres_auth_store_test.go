package storage

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
)

func TestPostgresAuthStores_PersistenceAndOrgGrants(t *testing.T) {
	dsn := os.Getenv("TEST_HUB_PG_DSN")
	if dsn == "" {
		t.Skip("TEST_HUB_PG_DSN not set; skipping live Postgres integration test")
	}
	ctx := context.Background()
	pool, err := OpenPool(ctx, dsn)
	if err != nil {
		t.Fatalf("OpenPool: %v", err)
	}
	if err := ApplySchema(ctx, pool); err != nil {
		pool.Close()
		t.Fatalf("ApplySchema: %v", err)
	}

	accStore := NewPostgresAccountStore(pool)
	sessStore := NewPostgresSessionStore(pool)
	now := time.Now().UTC().Truncate(time.Microsecond)
	sfx := now.Format("150405.000")
	tenID := "ten_hubtest_" + sfx
	usrID := "usr_hubtest_" + sfx
	invID := "inv_hubtest_" + sfx
	tokID := "dtok_hubtest_" + sfx
	reqID := "areq_hubtest_" + sfx
	sid := "sid_hubtest_" + sfx

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM org_grants WHERE org_node_id = $1`, usrID)
		_, _ = pool.Exec(ctx, `DELETE FROM org_nodes WHERE id IN ($1, $2)`, usrID, "tenant:"+tenID)
		_, _ = pool.Exec(ctx, `DELETE FROM user_sessions WHERE session_id = $1`, sid)
		_, _ = pool.Exec(ctx, `DELETE FROM access_requests WHERE request_id = $1`, reqID)
		_, _ = pool.Exec(ctx, `DELETE FROM developer_tokens WHERE token_id = $1`, tokID)
		_, _ = pool.Exec(ctx, `DELETE FROM user_invites WHERE invite_id = $1`, invID)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE user_id = $1`, usrID)
		pool.Close()
	})

	if err := accStore.EnsureTenantRootNode(ctx, tenID); err != nil {
		t.Fatalf("EnsureTenantRootNode: %v", err)
	}
	u := auth.UserAccount{
		UserID:       usrID,
		TenantID:     tenID,
		Email:        "alice@hubtest.local",
		DisplayName:  "Alice PG",
		PasswordHash: "$2a$10$dummyhashvaluefortestonly00000000000000000000000000",
		Role:         auth.RoleMember,
		Status:       auth.AccountStatusActive,
		AuthSource:   auth.AuthSourceLocal,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := accStore.CreateUser(ctx, u); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	inv := auth.UserInvite{
		InviteID:  invID,
		TenantID:  tenID,
		Email:     "bob@hubtest.local",
		Role:      auth.RoleFDEDeveloper,
		TokenHash: "th_" + sfx,
		InvitedBy: usrID,
		ExpiresAt: now.Add(24 * time.Hour),
		CreatedAt: now,
	}
	if err := accStore.CreateInvite(ctx, inv); err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}

	dt := auth.DeveloperToken{
		TokenID:   tokID,
		TenantID:  tenID,
		UserID:    usrID,
		Name:      "PG Token",
		TokenHash: "dth_" + sfx,
		Scopes:    []string{"pack:submit", "catalog:read"},
		ExpiresAt: now.Add(24 * time.Hour),
		CreatedAt: now,
	}
	if err := accStore.CreateDeveloperToken(ctx, dt); err != nil {
		t.Fatalf("CreateDeveloperToken: %v", err)
	}
	gotDT, err := accStore.GetDeveloperTokenByHash(ctx, dt.TokenHash)
	if err != nil || gotDT.TokenID != tokID || len(gotDT.Scopes) != 2 {
		t.Fatalf("GetDeveloperTokenByHash: err=%v got=%+v", err, gotDT)
	}

	sess := auth.UserSession{
		SessionID:        sid,
		FamilyID:         "fam_" + sfx,
		TenantID:         tenID,
		UserID:           usrID,
		Role:             auth.RoleMember,
		RefreshTokenHash: "rth_" + sfx,
		DeviceName:       "PG Laptop",
		LastActiveAt:     now,
		ExpiresAt:        now.Add(24 * time.Hour),
		CreatedAt:        now,
	}
	if err := sessStore.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	active, err := sessStore.ListActiveSessions(ctx, usrID, now)
	if err != nil || len(active) != 1 || active[0].Role != auth.RoleMember {
		t.Fatalf("ListActiveSessions: err=%v active=%+v", err, active)
	}

	// Access request approved writes org_grants atomically.
	ar := auth.AccessRequest{
		RequestID:        reqID,
		TenantID:         tenID,
		UserID:           usrID,
		ModuleID:         "mall.orders.refund",
		RequestedActions: []string{"read", "stage"},
		Reason:           "support duty",
		Status:           auth.AccessRequestPending,
		CreatedAt:        now,
	}
	if err := accStore.CreateAccessRequest(ctx, ar); err != nil {
		t.Fatalf("CreateAccessRequest: %v", err)
	}
	decidedAt := now.Add(time.Minute)
	ar.Status = auth.AccessRequestApproved
	ar.DecidedBy = "admin_1"
	ar.DecidedAt = &decidedAt
	if err := accStore.ApproveAccessRequestWithGrant(ctx, ar); err != nil {
		t.Fatalf("ApproveAccessRequestWithGrant: %v", err)
	}
	var grantCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM org_grants WHERE org_node_id = $1 AND module_id = $2`, usrID, ar.ModuleID).Scan(&grantCount); err != nil {
		t.Fatalf("count org_grants: %v", err)
	}
	if grantCount != 1 {
		t.Fatalf("expected 1 org_grant created, got %d", grantCount)
	}
}
