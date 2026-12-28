package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"
)

func newTestSessionManager(t *testing.T) (*SessionManager, *InMemoryAuthStore) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey failed: %v", err)
	}
	epochs := NewInMemoryAuthStore()
	mgr, err := NewSessionManager(NewInMemorySessionStore(), epochs, SessionConfig{
		PrivateKey: priv,
		Issuer:     "fde-hub-test",
		AccessTTL:  15 * time.Minute,
		RefreshTTL: 7 * 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("NewSessionManager failed: %v", err)
	}
	return mgr, epochs
}

func TestSessionManager_RotationAndReplayDetection(t *testing.T) {
	ctx := context.Background()
	mgr, epochs := newTestSessionManager(t)

	user := UserAccount{
		UserID:   "usr_alice",
		TenantID: "ten-acme",
		Email:    "alice@acme.com",
		Role:     RoleTenantAdmin,
		Status:   AccountStatusActive,
	}

	// 1. Login creates initial AT + RT.
	pair1, err := mgr.CreateSession(ctx, user, DeviceMeta{DeviceName: "MacBook", IPAddr: "10.0.0.1"})
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	if !strings.HasPrefix(pair1.RefreshToken, "rt_") {
		t.Fatalf("unexpected refresh token format: %q", pair1.RefreshToken)
	}
	claims1, err := mgr.VerifyAccessToken(ctx, pair1.AccessToken)
	if err != nil || claims1.Subject != user.UserID || claims1.TenantID != user.TenantID || claims1.Role != RoleTenantAdmin {
		t.Fatalf("VerifyAccessToken failed: err=%v claims=%+v", err, claims1)
	}

	// 2. Refresh rotates RT_1 -> RT_2.
	pair2, err := mgr.RefreshSession(ctx, pair1.RefreshToken, DeviceMeta{})
	if err != nil {
		t.Fatalf("RefreshSession failed: %v", err)
	}
	if pair2.RefreshToken == pair1.RefreshToken || pair2.SessionID == pair1.SessionID {
		t.Fatal("refresh must rotate both session ID and refresh token")
	}

	// 3. Replaying rotated RT_1 triggers full family revocation + pe bump!
	if _, err := mgr.RefreshSession(ctx, pair1.RefreshToken, DeviceMeta{}); !errors.Is(err, ErrRefreshTokenReused) {
		t.Fatalf("expected ErrRefreshTokenReused, got %v", err)
	}
	pe, _ := epochs.GetPolicyEpoch(ctx, user.UserID)
	if pe != 1 {
		t.Fatalf("expected pe=1 after replay detection, got %d", pe)
	}
	// Latest AT (pair2) must now be rejected immediately.
	if _, err := mgr.VerifyAccessToken(ctx, pair2.AccessToken); err == nil {
		t.Fatal("expected pair2 access token to be revoked after family replay detection")
	}
	// Latest RT (pair2) must also be rejected.
	if _, err := mgr.RefreshSession(ctx, pair2.RefreshToken, DeviceMeta{}); !errors.Is(err, ErrRefreshTokenReused) {
		t.Fatalf("expected ErrRefreshTokenReused on revoked pair2 RT, got %v", err)
	}
}

func TestSessionManager_DeviceKickAndRevokeAll(t *testing.T) {
	ctx := context.Background()
	mgr, _ := newTestSessionManager(t)

	user := UserAccount{
		UserID:   "usr_bob",
		TenantID: "ten-acme",
		Role:     RoleMember,
		Status:   AccountStatusActive,
	}

	s1, err := mgr.CreateSession(ctx, user, DeviceMeta{DeviceName: "Laptop"})
	if err != nil {
		t.Fatalf("CreateSession s1 failed: %v", err)
	}
	s2, err := mgr.CreateSession(ctx, user, DeviceMeta{DeviceName: "Phone"})
	if err != nil {
		t.Fatalf("CreateSession s2 failed: %v", err)
	}

	active, err := mgr.ListActiveSessions(ctx, user.UserID)
	if err != nil || len(active) != 2 {
		t.Fatalf("expected 2 active sessions, got %d err=%v", len(active), err)
	}

	// Kick single device (s1).
	if err := mgr.RevokeSession(ctx, s1.SessionID); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}
	if _, err := mgr.VerifyAccessToken(ctx, s1.AccessToken); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("expected ErrSessionRevoked for s1, got %v", err)
	}
	if _, err := mgr.VerifyAccessToken(ctx, s2.AccessToken); err != nil {
		t.Fatalf("expected s2 to remain valid, got %v", err)
	}

	// Sign out everywhere.
	newPE, err := mgr.RevokeAllUserSessions(ctx, user.UserID)
	if err != nil || newPE != 1 {
		t.Fatalf("expected RevokeAllUserSessions pe=1, got %d err=%v", newPE, err)
	}
	if _, err := mgr.VerifyAccessToken(ctx, s2.AccessToken); err == nil {
		t.Fatal("expected s2 to be invalidated after RevokeAllUserSessions")
	}
}
