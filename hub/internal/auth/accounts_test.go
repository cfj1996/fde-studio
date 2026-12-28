package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAccountLifecycle_InviteAcceptLoginDisable(t *testing.T) {
	ctx := context.Background()
	accStore := NewInMemoryAccountStore()
	authStore := NewInMemoryAuthStore()
	svc := NewAccountService(accStore, authStore)

	// 1. Issue invite for an FDE developer.
	invRes, err := svc.IssueInvite(ctx, IssueInviteInput{
		TenantID:    "ten-acme",
		Email:       "Dev@Acme.com",
		DisplayName: "Alice Dev",
		Role:        RoleFDEDeveloper,
		InvitedBy:   "admin-1",
		TTL:         time.Hour,
	})
	if err != nil {
		t.Fatalf("IssueInvite failed: %v", err)
	}
	if !strings.HasPrefix(invRes.InviteToken, "invtok_") {
		t.Fatalf("unexpected invite token prefix: %q", invRes.InviteToken)
	}
	if invRes.Invite.TokenHash == invRes.InviteToken {
		t.Fatal("invite token must not be stored in plaintext")
	}

	// 2. Reject wrong token.
	if _, err := svc.AcceptInvite(ctx, invRes.Invite.InviteID, "wrong", "Alice", "secret-1234"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("expected ErrInviteInvalid, got %v", err)
	}

	// 3. Accept invite with valid token and password.
	user, err := svc.AcceptInvite(ctx, invRes.Invite.InviteID, invRes.InviteToken, "", "secret-1234")
	if err != nil {
		t.Fatalf("AcceptInvite failed: %v", err)
	}
	if user.Email != "dev@acme.com" || user.Role != RoleFDEDeveloper || user.Status != AccountStatusActive {
		t.Fatalf("unexpected user: %+v", user)
	}

	// 4. Reusing invite must fail.
	if _, err := svc.AcceptInvite(ctx, invRes.Invite.InviteID, invRes.InviteToken, "", "another-1234"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("expected ErrInviteInvalid on reuse, got %v", err)
	}

	// 5. Authenticate locally.
	if _, err := svc.AuthenticateLocal(ctx, "ten-acme", "dev@acme.com", "bad-pass"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
	loggedIn, err := svc.AuthenticateLocal(ctx, "ten-acme", "DEV@acme.com", "secret-1234")
	if err != nil || loggedIn.LastLoginAt == nil {
		t.Fatalf("expected successful login with LastLoginAt, got err=%v user=%+v", err, loggedIn)
	}

	// 6. Issue and verify Studio developer token.
	dtRes, err := svc.IssueDeveloperToken(ctx, user.UserID, "MacBook Pro", nil, 24*time.Hour)
	if err != nil {
		t.Fatalf("IssueDeveloperToken failed: %v", err)
	}
	if !strings.HasPrefix(dtRes.PlaintextToken, "fdetok_") {
		t.Fatalf("unexpected dev token prefix: %q", dtRes.PlaintextToken)
	}
	if _, owner, err := svc.VerifyDeveloperToken(ctx, dtRes.PlaintextToken); err != nil || owner.UserID != user.UserID {
		t.Fatalf("VerifyDeveloperToken failed: err=%v owner=%+v", err, owner)
	}

	// 7. Disable user: revokes developer tokens AND bumps pe.
	disabled, newEpoch, err := svc.DisableUser(ctx, user.UserID)
	if err != nil {
		t.Fatalf("DisableUser failed: %v", err)
	}
	if disabled.Status != AccountStatusDisabled || newEpoch != 1 {
		t.Fatalf("expected disabled with pe=1, got status=%s pe=%d", disabled.Status, newEpoch)
	}
	if _, _, err := svc.VerifyDeveloperToken(ctx, dtRes.PlaintextToken); !errors.Is(err, ErrDeveloperTokenInvalid) {
		t.Fatalf("expected revoked dev token after disable, got %v", err)
	}
	if _, err := svc.AuthenticateLocal(ctx, "ten-acme", "dev@acme.com", "secret-1234"); !errors.Is(err, ErrAccountDisabled) {
		t.Fatalf("expected ErrAccountDisabled, got %v", err)
	}
}

func TestAccessRequestFlow(t *testing.T) {
	ctx := context.Background()
	accStore := NewInMemoryAccountStore()
	svc := NewAccountService(accStore, NewInMemoryAuthStore())

	inv, err := svc.IssueInvite(ctx, IssueInviteInput{
		TenantID:  "ten-acme",
		Email:     "member@acme.com",
		Role:      RoleMember,
		InvitedBy: "admin-1",
	})
	if err != nil {
		t.Fatalf("IssueInvite failed: %v", err)
	}
	member, err := svc.AcceptInvite(ctx, inv.Invite.InviteID, inv.InviteToken, "Bob", "password-123")
	if err != nil {
		t.Fatalf("AcceptInvite failed: %v", err)
	}

	req, err := svc.SubmitAccessRequest(ctx, member.UserID, "mall.orders.refund", []string{"read", "stage"}, "Need for store support")
	if err != nil {
		t.Fatalf("SubmitAccessRequest failed: %v", err)
	}
	if req.Status != AccessRequestPending {
		t.Fatalf("expected pending, got %s", req.Status)
	}

	approved, err := svc.DecideAccessRequest(ctx, req.RequestID, "admin-1", true)
	if err != nil {
		t.Fatalf("DecideAccessRequest failed: %v", err)
	}
	if approved.Status != AccessRequestApproved || approved.DecidedBy != "admin-1" || approved.DecidedAt == nil {
		t.Fatalf("unexpected approved request: %+v", approved)
	}
	if _, err := svc.DecideAccessRequest(ctx, req.RequestID, "admin-1", false); !errors.Is(err, ErrAccessRequestDecided) {
		t.Fatalf("expected ErrAccessRequestDecided, got %v", err)
	}
}
