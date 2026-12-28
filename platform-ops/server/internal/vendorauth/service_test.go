package vendorauth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
)

func newTestService(t *testing.T) (*Service, *store.InMemoryStore) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	st := store.NewInMemoryStore()
	svc, err := NewService(st, Config{
		PrivateKey: priv,
		Issuer:     "fde-ops-test",
		AccessTTL:  15 * time.Minute,
		RefreshTTL: 7 * 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc, st
}

func TestVendorAuth_LoginRotationReplayAndDisable(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestService(t)

	op, err := svc.EnsureBootstrapAdmin(ctx, "root", "root@ops.local", "SuperPass123!")
	if err != nil {
		t.Fatalf("EnsureBootstrapAdmin: %v", err)
	}
	if op.Role != "vendor_super_admin" {
		t.Fatalf("expected vendor_super_admin, got %q", op.Role)
	}
	// Idempotent second call must not fail.
	if _, err := svc.EnsureBootstrapAdmin(ctx, "root", "root@ops.local", "OtherPass!"); err != nil {
		t.Fatalf("EnsureBootstrapAdmin idempotent call failed: %v", err)
	}

	// Wrong password and unknown username return same generic ErrInvalidCredentials.
	if _, _, err := svc.Login(ctx, "root", "wrong", DeviceMeta{IPAddr: "127.0.0.1"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for wrong password, got %v", err)
	}
	if _, _, err := svc.Login(ctx, "no-such-user", "wrong", DeviceMeta{IPAddr: "127.0.0.1"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for unknown user, got %v", err)
	}

	// Valid login.
	gotOp, pair1, err := svc.Login(ctx, "root", "SuperPass123!", DeviceMeta{DeviceName: "Browser", IPAddr: "127.0.0.1"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if gotOp.OperatorID != op.OperatorID || pair1.AccessToken == "" || pair1.RefreshToken == "" {
		t.Fatalf("unexpected login result: op=%+v pair=%+v", gotOp, pair1)
	}

	// Verify AT.
	claims, err := svc.VerifyAccessToken(ctx, pair1.AccessToken)
	if err != nil || claims.Subject != op.OperatorID || claims.Role != "vendor_super_admin" {
		t.Fatalf("VerifyAccessToken: err=%v claims=%+v", err, claims)
	}

	// Rotate RT_1 -> RT_2.
	pair2, err := svc.Refresh(ctx, pair1.RefreshToken, DeviceMeta{IPAddr: "127.0.0.1"})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if pair2.RefreshToken == pair1.RefreshToken || pair2.SessionID == pair1.SessionID {
		t.Fatal("Refresh must rotate session ID and refresh token")
	}

	// Replaying RT_1 triggers full family revocation.
	if _, err := svc.Refresh(ctx, pair1.RefreshToken, DeviceMeta{IPAddr: "127.0.0.1"}); !errors.Is(err, ErrRefreshTokenReused) {
		t.Fatalf("expected ErrRefreshTokenReused, got %v", err)
	}
	if _, err := svc.VerifyAccessToken(ctx, pair2.AccessToken); err == nil {
		t.Fatal("expected pair2 AT revoked after replay detection")
	}

	// Disabling the ONLY active vendor_super_admin is forbidden.
	disabled := store.OperatorStatusDisabled
	if _, err := svc.UpdateOperator(ctx, op.OperatorID, UpdateOperatorInput{Status: &disabled}); !errors.Is(err, ErrLastSuperAdminForbidden) {
		t.Fatalf("expected ErrLastSuperAdminForbidden, got %v", err)
	}

	// Reset password revokes existing sessions and updates login password.
	_, pairReset, err := svc.Login(ctx, "root", "SuperPass123!", DeviceMeta{IPAddr: "127.0.0.1"})
	if err != nil {
		t.Fatalf("Login before reset: %v", err)
	}
	if err := svc.ResetOperatorPassword(ctx, op.OperatorID, "NewSuperPass456!"); err != nil {
		t.Fatalf("ResetOperatorPassword: %v", err)
	}
	if _, err := svc.VerifyAccessToken(ctx, pairReset.AccessToken); err == nil {
		t.Fatal("expected AT invalid after password reset")
	}

	// Create a second super admin, then disabling the first succeeds and revokes sessions.
	if _, err := svc.CreateOperator(ctx, CreateOperatorInput{
		Username: "root2", Role: "vendor_super_admin", Password: "SuperPass2!",
	}); err != nil {
		t.Fatalf("CreateOperator root2: %v", err)
	}
	_, pair3, err := svc.Login(ctx, "root", "NewSuperPass456!", DeviceMeta{IPAddr: "127.0.0.1"})
	if err != nil {
		t.Fatalf("Login 3: %v", err)
	}
	if _, err := svc.UpdateOperator(ctx, op.OperatorID, UpdateOperatorInput{Status: &disabled}); err != nil {
		t.Fatalf("UpdateOperator disable: %v", err)
	}
	if _, err := svc.VerifyAccessToken(ctx, pair3.AccessToken); err == nil {
		t.Fatal("expected AT invalid after operator disabled")
	}
	if _, _, err := svc.Login(ctx, "root", "NewSuperPass456!", DeviceMeta{IPAddr: "127.0.0.1"}); !errors.Is(err, ErrOperatorDisabled) {
		t.Fatalf("expected ErrOperatorDisabled, got %v", err)
	}
}
