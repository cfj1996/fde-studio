package auth

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// DefaultAccessTokenTTL is a short-lived 15-minute JWT window.
	DefaultAccessTokenTTL = 15 * time.Minute
	// DefaultRefreshTokenTTL is a 14-day rotating refresh session window.
	DefaultRefreshTokenTTL = 14 * 24 * time.Hour
)

var (
	ErrSessionNotFound     = errors.New("auth: session not found")
	ErrSessionRevoked      = errors.New("auth: session has been revoked")
	ErrSessionExpired      = errors.New("auth: session has expired")
	ErrRefreshTokenReused  = errors.New("auth: refresh token reuse detected; session family revoked")
	ErrAccessTokenInvalid  = errors.New("auth: access token is invalid")
	ErrPolicyEpochMismatch = errors.New("auth: access token policy epoch revoked")
)

// UserSession represents a single logged-in device session belonging to a rotation family.
type UserSession struct {
	SessionID        string     `json:"session_id"`
	FamilyID         string     `json:"family_id"`
	TenantID         string     `json:"tenant_id"`
	UserID           string     `json:"user_id"`
	Role             AccountRole `json:"role"`
	RefreshTokenHash string     `json:"-"`
	DeviceName       string     `json:"device_name,omitempty"`
	UserAgent        string     `json:"user_agent,omitempty"`
	IPAddr           string     `json:"ip_addr,omitempty"`
	LastActiveAt     time.Time  `json:"last_active_at"`
	ExpiresAt        time.Time  `json:"expires_at"`
	RotatedAt        *time.Time `json:"rotated_at,omitempty"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}

// SessionClaims is the minimal JWT payload embedded in Access Tokens.
type SessionClaims struct {
	TenantID    string      `json:"tid"`
	Role        AccountRole `json:"role"`
	SessionID   string      `json:"sid"`
	PolicyEpoch int64       `json:"pe"`
	jwt.RegisteredClaims
}

// TokenPair is returned on login and refresh rotation.
type TokenPair struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"` // Set in HttpOnly Cookie on Web; OS Keychain on Desktop.
	SessionID    string    `json:"session_id"`
	ExpiresAt    time.Time `json:"expires_at"`
	ExpiresIn    int64     `json:"expires_in"`
}

// DeviceMeta captures optional client metadata for session auditing and device management.
type DeviceMeta struct {
	DeviceName string
	UserAgent  string
	IPAddr     string
}

// SessionStore abstracts persistence for user_sessions and refresh token families.
type SessionStore interface {
	CreateSession(ctx context.Context, s UserSession) error
	GetSession(ctx context.Context, sessionID string) (UserSession, error)
	GetSessionByRefreshHash(ctx context.Context, hash string) (UserSession, error)
	UpdateSession(ctx context.Context, s UserSession) error
	RevokeFamily(ctx context.Context, familyID string, now time.Time) error
	RevokeAllForUser(ctx context.Context, userID string, now time.Time) error
	ListActiveSessions(ctx context.Context, userID string, now time.Time) ([]UserSession, error)
}

// InMemorySessionStore is a thread-safe in-memory SessionStore for tests and local dev.
type InMemorySessionStore struct {
	mu       sync.RWMutex
	sessions map[string]UserSession
}

// NewInMemorySessionStore creates an empty InMemorySessionStore.
func NewInMemorySessionStore() *InMemorySessionStore {
	return &InMemorySessionStore{
		sessions: make(map[string]UserSession),
	}
}

func (s *InMemorySessionStore) CreateSession(_ context.Context, sess UserSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[sess.SessionID] = sess
	return nil
}

func (s *InMemorySessionStore) GetSession(_ context.Context, sessionID string) (UserSession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, ok := s.sessions[sessionID]
	if !ok {
		return UserSession{}, ErrSessionNotFound
	}
	return sess, nil
}

func (s *InMemorySessionStore) GetSessionByRefreshHash(_ context.Context, hash string) (UserSession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sess := range s.sessions {
		if sess.RefreshTokenHash == hash {
			return sess, nil
		}
	}
	return UserSession{}, ErrSessionNotFound
}

func (s *InMemorySessionStore) UpdateSession(_ context.Context, sess UserSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[sess.SessionID]; !ok {
		return ErrSessionNotFound
	}
	s.sessions[sess.SessionID] = sess
	return nil
}

func (s *InMemorySessionStore) RevokeFamily(_ context.Context, familyID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sess := range s.sessions {
		if sess.FamilyID == familyID && sess.RevokedAt == nil {
			t := now
			sess.RevokedAt = &t
			s.sessions[id] = sess
		}
	}
	return nil
}

func (s *InMemorySessionStore) RevokeAllForUser(_ context.Context, userID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sess := range s.sessions {
		if sess.UserID == userID && sess.RevokedAt == nil {
			t := now
			sess.RevokedAt = &t
			s.sessions[id] = sess
		}
	}
	return nil
}

func (s *InMemorySessionStore) ListActiveSessions(_ context.Context, userID string, now time.Time) ([]UserSession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]UserSession, 0)
	for _, sess := range s.sessions {
		if sess.UserID != userID {
			continue
		}
		if sess.RevokedAt != nil || sess.RotatedAt != nil || now.After(sess.ExpiresAt) {
			continue
		}
		out = append(out, sess)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastActiveAt.After(out[j].LastActiveAt) })
	return out, nil
}

// SessionManager issues EdDSA Access Tokens, rotates opaque Refresh Tokens,
// detects refresh token replay attacks, and integrates with policy epochs (pe).
type SessionManager struct {
	sessions   SessionStore
	epochs     AuthStore
	privateKey ed25519.PrivateKey
	publicKey  ed25519.PublicKey
	issuer     string
	accessTTL  time.Duration
	refreshTTL time.Duration
	now        func() time.Time
}

// SessionConfig configures SessionManager.
type SessionConfig struct {
	PrivateKey ed25519.PrivateKey
	Issuer     string
	AccessTTL  time.Duration
	RefreshTTL time.Duration
}

// NewSessionManager creates a SessionManager using an Ed25519 signing key.
func NewSessionManager(sessions SessionStore, epochs AuthStore, cfg SessionConfig) (*SessionManager, error) {
	if len(cfg.PrivateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("auth: valid ed25519 private key is required")
	}
	pub, ok := cfg.PrivateKey.Public().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("auth: failed to derive ed25519 public key")
	}
	accessTTL := cfg.AccessTTL
	if accessTTL <= 0 {
		accessTTL = DefaultAccessTokenTTL
	}
	refreshTTL := cfg.RefreshTTL
	if refreshTTL <= 0 {
		refreshTTL = DefaultRefreshTokenTTL
	}
	issuer := strings.TrimSpace(cfg.Issuer)
	if issuer == "" {
		issuer = "fde-hub"
	}
	return &SessionManager{
		sessions:   sessions,
		epochs:     epochs,
		privateKey: cfg.PrivateKey,
		publicKey:  pub,
		issuer:     issuer,
		accessTTL:  accessTTL,
		refreshTTL: refreshTTL,
		now:        func() time.Time { return time.Now().UTC() },
	}, nil
}

// CreateSession starts a new device session family and returns an AT + RT pair.
func (m *SessionManager) CreateSession(ctx context.Context, user UserAccount, meta DeviceMeta) (TokenPair, error) {
	familyID, err := generatePrefixedToken("fam_", 8)
	if err != nil {
		return TokenPair{}, err
	}
	return m.mintSession(ctx, familyID, user.TenantID, user.UserID, user.Role, meta)
}

func (m *SessionManager) mintSession(ctx context.Context, familyID, tenantID, userID string, role AccountRole, meta DeviceMeta) (TokenPair, error) {
	sessionID, err := generatePrefixedToken("sid_", 10)
	if err != nil {
		return TokenPair{}, err
	}
	rawRT, err := generatePrefixedToken("rt_", 32)
	if err != nil {
		return TokenPair{}, err
	}
	jti, err := generatePrefixedToken("jti_", 8)
	if err != nil {
		return TokenPair{}, err
	}

	var pe int64
	if m.epochs != nil {
		pe, err = m.epochs.GetPolicyEpoch(ctx, userID)
		if err != nil {
			return TokenPair{}, fmt.Errorf("auth: read policy epoch: %w", err)
		}
	}

	now := m.now()
	sess := UserSession{
		SessionID:        sessionID,
		FamilyID:         familyID,
		TenantID:         tenantID,
		UserID:           userID,
		Role:             role,
		RefreshTokenHash: HashToken(rawRT),
		DeviceName:       strings.TrimSpace(meta.DeviceName),
		UserAgent:        strings.TrimSpace(meta.UserAgent),
		IPAddr:           strings.TrimSpace(meta.IPAddr),
		LastActiveAt:     now,
		ExpiresAt:        now.Add(m.refreshTTL),
		CreatedAt:        now,
	}
	if err := m.sessions.CreateSession(ctx, sess); err != nil {
		return TokenPair{}, err
	}

	accessExp := now.Add(m.accessTTL)
	claims := SessionClaims{
		TenantID:    tenantID,
		Role:        role,
		SessionID:   sessionID,
		PolicyEpoch: pe,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    m.issuer,
			Subject:   userID,
			ID:        jti,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(accessExp),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	signedAT, err := token.SignedString(m.privateKey)
	if err != nil {
		return TokenPair{}, fmt.Errorf("auth: sign access token: %w", err)
	}

	return TokenPair{
		AccessToken:  signedAT,
		RefreshToken: rawRT,
		SessionID:    sessionID,
		ExpiresAt:    accessExp,
		ExpiresIn:    int64(m.accessTTL.Seconds()),
	}, nil
}

// RefreshSession rotates a valid Refresh Token into a fresh AT + RT pair.
// If a previously rotated or revoked Refresh Token is presented (replay attack),
// the entire session family is immediately revoked and policy epoch is incremented.
func (m *SessionManager) RefreshSession(ctx context.Context, rawRefreshToken string, meta DeviceMeta) (TokenPair, error) {
	sess, err := m.sessions.GetSessionByRefreshHash(ctx, HashToken(rawRefreshToken))
	if err != nil {
		return TokenPair{}, ErrSessionNotFound
	}
	now := m.now()

	// Replay detection: presenting a rotated or revoked RT compromises the entire family.
	if sess.RotatedAt != nil || sess.RevokedAt != nil {
		_ = m.sessions.RevokeFamily(ctx, sess.FamilyID, now)
		if m.epochs != nil {
			_, _ = m.epochs.IncrementPolicyEpoch(ctx, sess.UserID)
		}
		return TokenPair{}, ErrRefreshTokenReused
	}

	if now.After(sess.ExpiresAt) {
		return TokenPair{}, ErrSessionExpired
	}

	// Mark the old RT rotated before minting the replacement.
	sess.RotatedAt = &now
	sess.LastActiveAt = now
	if err := m.sessions.UpdateSession(ctx, sess); err != nil {
		return TokenPair{}, err
	}

	if meta.DeviceName == "" {
		meta.DeviceName = sess.DeviceName
	}
	if meta.UserAgent == "" {
		meta.UserAgent = sess.UserAgent
	}
	if meta.IPAddr == "" {
		meta.IPAddr = sess.IPAddr
	}
	return m.mintSession(ctx, sess.FamilyID, sess.TenantID, sess.UserID, sess.Role, meta)
}

// VerifyAccessToken validates Ed25519 signature, expiration, active session state, and policy epoch.
func (m *SessionManager) VerifyAccessToken(ctx context.Context, rawAccessToken string) (*SessionClaims, error) {
	claims := &SessionClaims{}
	parsed, err := jwt.ParseWithClaims(
		rawAccessToken,
		claims,
		func(token *jwt.Token) (any, error) {
			if _, ok := token.Method.(*jwt.SigningMethodEd25519); !ok {
				return nil, ErrAccessTokenInvalid
			}
			return m.publicKey, nil
		},
		jwt.WithIssuer(m.issuer),
		jwt.WithTimeFunc(m.now),
	)
	if err != nil || !parsed.Valid {
		return nil, ErrAccessTokenInvalid
	}

	if claims.SessionID != "" {
		sess, err := m.sessions.GetSession(ctx, claims.SessionID)
		if err != nil || sess.RevokedAt != nil {
			return nil, ErrSessionRevoked
		}
	}

	if m.epochs != nil {
		currentPE, err := m.epochs.GetPolicyEpoch(ctx, claims.Subject)
		if err != nil {
			return nil, err
		}
		if claims.PolicyEpoch < currentPE {
			return nil, ErrPolicyEpochMismatch
		}
	}
	return claims, nil
}

// RevokeSession signs out a single device session.
func (m *SessionManager) RevokeSession(ctx context.Context, sessionID string) error {
	sess, err := m.sessions.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	now := m.now()
	sess.RevokedAt = &now
	return m.sessions.UpdateSession(ctx, sess)
}

// RevokeAllUserSessions signs out every device for a user and increments pe immediately.
func (m *SessionManager) RevokeAllUserSessions(ctx context.Context, userID string) (int64, error) {
	if err := m.sessions.RevokeAllForUser(ctx, userID, m.now()); err != nil {
		return 0, err
	}
	if m.epochs != nil {
		return m.epochs.IncrementPolicyEpoch(ctx, userID)
	}
	return 0, nil
}

// ListActiveSessions returns non-revoked, non-rotated, non-expired device sessions for a user.
func (m *SessionManager) ListActiveSessions(ctx context.Context, userID string) ([]UserSession, error) {
	return m.sessions.ListActiveSessions(ctx, userID, m.now())
}
