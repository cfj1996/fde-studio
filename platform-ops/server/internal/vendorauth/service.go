package vendorauth

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

const (
	DefaultAccessTokenTTL  = 15 * time.Minute
	DefaultRefreshTokenTTL = 14 * 24 * time.Hour

	maxLoginFailures = 10
	loginWindow      = 15 * time.Minute
)

var (
	ErrInvalidCredentials = errors.New("vendorauth: invalid username or password")
	ErrOperatorDisabled   = errors.New("vendorauth: operator account is disabled")
	ErrTooManyAttempts    = errors.New("vendorauth: too many failed login attempts")
	ErrAccessTokenInvalid = errors.New("vendorauth: access token invalid")
	ErrSessionRevoked     = errors.New("vendorauth: session revoked")
	ErrSessionExpired     = errors.New("vendorauth: session expired")
	ErrRefreshTokenReused      = errors.New("vendorauth: refresh token reuse detected; family revoked")
	ErrSelfDisableForbidden    = errors.New("vendorauth: cannot disable your own operator account")
	ErrLastSuperAdminForbidden = errors.New("vendorauth: cannot disable or demote the last active vendor_super_admin")
)

// Claims is the EdDSA JWT payload for FDE Ops vendor operators.
type Claims struct {
	Username  string `json:"username"`
	Role      string `json:"role"`
	SessionID string `json:"sid"`
	jwt.RegisteredClaims
}

// TokenPair holds a short-lived Access Token and opaque rotating Refresh Token.
type TokenPair struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	SessionID    string    `json:"session_id"`
	ExpiresAt    time.Time `json:"expires_at"`
	ExpiresIn    int64     `json:"expires_in"`
}

// DeviceMeta records optional request metadata for vendor sessions.
type DeviceMeta struct {
	DeviceName string
	UserAgent  string
	IPAddr     string
}

// Config configures the vendorauth Service.
type Config struct {
	PrivateKey ed25519.PrivateKey
	Issuer     string
	AccessTTL  time.Duration
	RefreshTTL time.Duration
}

// CreateOperatorInput creates a new vendor operator.
type CreateOperatorInput struct {
	Username    string
	Email       string
	DisplayName string
	Password    string
	Role        string
}

// UpdateOperatorInput patches an existing vendor operator.
type UpdateOperatorInput struct {
	Email       *string
	DisplayName *string
	Role        *string
	Status      *string
	Password    *string
}

// Service manages vendor operator authentication, rotation, replay detection, and rate limiting.
type Service struct {
	store      store.VendorAuthStore
	privateKey ed25519.PrivateKey
	publicKey  ed25519.PublicKey
	issuer     string
	accessTTL  time.Duration
	refreshTTL time.Duration
	now        func() time.Time

	rlMu     sync.Mutex
	attempts map[string][]time.Time
}

// NewService constructs a vendorauth Service.
func NewService(st store.VendorAuthStore, cfg Config) (*Service, error) {
	if st == nil {
		return nil, errors.New("vendorauth: store is required")
	}
	if len(cfg.PrivateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("vendorauth: valid ed25519 private key is required")
	}
	pub, ok := cfg.PrivateKey.Public().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("vendorauth: failed to derive ed25519 public key")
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
		issuer = "fde-ops"
	}
	return &Service{
		store:      st,
		privateKey: cfg.PrivateKey,
		publicKey:  pub,
		issuer:     issuer,
		accessTTL:  accessTTL,
		refreshTTL: refreshTTL,
		now:        func() time.Time { return time.Now().UTC() },
		attempts:   make(map[string][]time.Time),
	}, nil
}

// EnsureBootstrapAdmin idempotently creates the initial vendor_super_admin if it does not yet exist.
func (s *Service) EnsureBootstrapAdmin(ctx context.Context, username, email, password string) (store.VendorOperator, error) {
	username = strings.TrimSpace(username)
	if username == "" || len(password) < 8 {
		return store.VendorOperator{}, fmt.Errorf("%w: bootstrap username and >=8 char password required", store.ErrInvalidInput)
	}
	existing, err := s.store.GetOperatorByUsername(ctx, username)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.VendorOperator{}, err
	}
	return s.CreateOperator(ctx, CreateOperatorInput{
		Username:    username,
		Email:       email,
		DisplayName: "Super Admin",
		Password:    password,
		Role:        "vendor_super_admin",
	})
}

// CreateOperator creates a new vendor operator with bcrypt password hashing.
func (s *Service) CreateOperator(ctx context.Context, in CreateOperatorInput) (store.VendorOperator, error) {
	username := strings.TrimSpace(in.Username)
	if username == "" {
		return store.VendorOperator{}, fmt.Errorf("%w: username is required", store.ErrInvalidInput)
	}
	if !isValidRole(in.Role) {
		return store.VendorOperator{}, fmt.Errorf("%w: invalid vendor role %q", store.ErrInvalidInput, in.Role)
	}
	if len(in.Password) < 8 {
		return store.VendorOperator{}, fmt.Errorf("%w: password must be at least 8 characters", store.ErrInvalidInput)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return store.VendorOperator{}, err
	}
	id, err := crypto.GeneratePrefixedToken("vop_", 8)
	if err != nil {
		return store.VendorOperator{}, err
	}
	now := s.now()
	name := strings.TrimSpace(in.DisplayName)
	if name == "" {
		name = username
	}
	op := store.VendorOperator{
		OperatorID:   id,
		Username:     username,
		Email:        strings.TrimSpace(in.Email),
		DisplayName:  name,
		PasswordHash: string(hash),
		Role:         in.Role,
		Status:       store.OperatorStatusActive,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.store.CreateOperator(ctx, op); err != nil {
		return store.VendorOperator{}, err
	}
	return op, nil
}

// ListOperators returns all vendor operators.
func (s *Service) ListOperators(ctx context.Context) ([]store.VendorOperator, error) {
	return s.store.ListOperators(ctx)
}

// GetOperator fetches a vendor operator by ID.
func (s *Service) GetOperator(ctx context.Context, operatorID string) (store.VendorOperator, error) {
	return s.store.GetOperator(ctx, operatorID)
}

// UpdateOperator updates operator metadata, role, status, or password.
// Disabling an operator or changing role revokes all active sessions immediately.
func (s *Service) UpdateOperator(ctx context.Context, operatorID string, in UpdateOperatorInput) (store.VendorOperator, error) {
	op, err := s.store.GetOperator(ctx, operatorID)
	if err != nil {
		return store.VendorOperator{}, err
	}
	if in.Role != nil && *in.Role != "vendor_super_admin" && op.Role == "vendor_super_admin" && op.Status == store.OperatorStatusActive {
		if s.isLastActiveSuperAdmin(ctx, op.OperatorID) {
			return store.VendorOperator{}, ErrLastSuperAdminForbidden
		}
	}
	if in.Status != nil && *in.Status == store.OperatorStatusDisabled && op.Role == "vendor_super_admin" && op.Status == store.OperatorStatusActive {
		if s.isLastActiveSuperAdmin(ctx, op.OperatorID) {
			return store.VendorOperator{}, ErrLastSuperAdminForbidden
		}
	}
	revokeSessions := false
	if in.Email != nil {
		op.Email = strings.TrimSpace(*in.Email)
	}
	if in.DisplayName != nil {
		op.DisplayName = strings.TrimSpace(*in.DisplayName)
	}
	if in.Role != nil {
		if !isValidRole(*in.Role) {
			return store.VendorOperator{}, fmt.Errorf("%w: invalid vendor role %q", store.ErrInvalidInput, *in.Role)
		}
		if *in.Role != op.Role {
			op.Role = *in.Role
			revokeSessions = true
		}
	}
	if in.Status != nil {
		if *in.Status != store.OperatorStatusActive && *in.Status != store.OperatorStatusDisabled {
			return store.VendorOperator{}, fmt.Errorf("%w: invalid status %q", store.ErrInvalidInput, *in.Status)
		}
		op.Status = *in.Status
		if *in.Status == store.OperatorStatusDisabled {
			revokeSessions = true
		}
	}
	if in.Password != nil && *in.Password != "" {
		if len(*in.Password) < 8 {
			return store.VendorOperator{}, fmt.Errorf("%w: password must be at least 8 characters", store.ErrInvalidInput)
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(*in.Password), bcrypt.DefaultCost)
		if err != nil {
			return store.VendorOperator{}, err
		}
		op.PasswordHash = string(hash)
		revokeSessions = true
	}
	now := s.now()
	op.UpdatedAt = now
	if err := s.store.UpdateOperator(ctx, op); err != nil {
		return store.VendorOperator{}, err
	}
	if revokeSessions {
		_ = s.store.RevokeAllVendorSessions(ctx, op.OperatorID, now)
	}
	return op, nil
}

// ResetOperatorPassword updates an operator's password and revokes all their active sessions.
func (s *Service) ResetOperatorPassword(ctx context.Context, operatorID, newPassword string) error {
	if len(newPassword) < 8 {
		return fmt.Errorf("%w: password must be at least 8 characters", store.ErrInvalidInput)
	}
	_, err := s.UpdateOperator(ctx, operatorID, UpdateOperatorInput{Password: &newPassword})
	return err
}

func (s *Service) isLastActiveSuperAdmin(ctx context.Context, operatorID string) bool {
	ops, err := s.store.ListOperators(ctx)
	if err != nil {
		return false
	}
	for _, item := range ops {
		if item.OperatorID != operatorID && item.Role == "vendor_super_admin" && item.Status == store.OperatorStatusActive {
			return false
		}
	}
	return true
}

// Login authenticates a vendor operator with rate limiting and creates a rotating session family.
func (s *Service) Login(ctx context.Context, username, password string, meta DeviceMeta) (store.VendorOperator, TokenPair, error) {
	username = strings.TrimSpace(username)
	if s.isRateLimited(meta.IPAddr, username) {
		return store.VendorOperator{}, TokenPair{}, ErrTooManyAttempts
	}
	op, err := s.store.GetOperatorByUsername(ctx, username)
	if err != nil {
		s.recordFailure(meta.IPAddr, username)
		return store.VendorOperator{}, TokenPair{}, ErrInvalidCredentials
	}
	if op.Status == store.OperatorStatusDisabled {
		return store.VendorOperator{}, TokenPair{}, ErrOperatorDisabled
	}
	if err := bcrypt.CompareHashAndPassword([]byte(op.PasswordHash), []byte(password)); err != nil {
		s.recordFailure(meta.IPAddr, username)
		return store.VendorOperator{}, TokenPair{}, ErrInvalidCredentials
	}
	s.clearFailures(meta.IPAddr, username)

	now := s.now()
	op.LastLoginAt = &now
	op.UpdatedAt = now
	_ = s.store.UpdateOperator(ctx, op)

	familyID, err := crypto.GeneratePrefixedToken("vfam_", 8)
	if err != nil {
		return store.VendorOperator{}, TokenPair{}, err
	}
	pair, err := s.mintSession(ctx, familyID, op, meta)
	if err != nil {
		return store.VendorOperator{}, TokenPair{}, err
	}
	return op, pair, nil
}

// Refresh rotates a valid refresh token. Replaying a rotated/revoked token revokes the entire family.
func (s *Service) Refresh(ctx context.Context, rawRT string, meta DeviceMeta) (TokenPair, error) {
	sess, err := s.store.GetVendorSessionByRefreshHash(ctx, crypto.HashToken(rawRT))
	if err != nil {
		return TokenPair{}, ErrSessionRevoked
	}
	now := s.now()
	if sess.RotatedAt != nil || sess.RevokedAt != nil {
		_ = s.store.RevokeVendorSessionFamily(ctx, sess.FamilyID, now)
		return TokenPair{}, ErrRefreshTokenReused
	}
	if now.After(sess.ExpiresAt) {
		return TokenPair{}, ErrSessionExpired
	}
	op, err := s.store.GetOperator(ctx, sess.OperatorID)
	if err != nil || op.Status != store.OperatorStatusActive {
		_ = s.store.RevokeVendorSessionFamily(ctx, sess.FamilyID, now)
		return TokenPair{}, ErrOperatorDisabled
	}
	sess.RotatedAt = &now
	sess.LastActiveAt = now
	if err := s.store.UpdateVendorSession(ctx, sess); err != nil {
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
	return s.mintSession(ctx, sess.FamilyID, op, meta)
}

// VerifyAccessToken validates EdDSA signature, expiration, and active session state.
func (s *Service) VerifyAccessToken(ctx context.Context, rawAT string) (*Claims, error) {
	claims := &Claims{}
	parsed, err := jwt.ParseWithClaims(
		rawAT,
		claims,
		func(token *jwt.Token) (any, error) {
			if _, ok := token.Method.(*jwt.SigningMethodEd25519); !ok {
				return nil, ErrAccessTokenInvalid
			}
			return s.publicKey, nil
		},
		jwt.WithIssuer(s.issuer),
		jwt.WithTimeFunc(s.now),
	)
	if err != nil || !parsed.Valid {
		return nil, ErrAccessTokenInvalid
	}
	sess, err := s.store.GetVendorSession(ctx, claims.SessionID)
	if err != nil || sess.RevokedAt != nil {
		return nil, ErrSessionRevoked
	}
	return claims, nil
}

// Logout revokes a single vendor session.
func (s *Service) Logout(ctx context.Context, sessionID string) error {
	sess, err := s.store.GetVendorSession(ctx, sessionID)
	if err != nil {
		return nil
	}
	now := s.now()
	sess.RevokedAt = &now
	return s.store.UpdateVendorSession(ctx, sess)
}

func (s *Service) mintSession(ctx context.Context, familyID string, op store.VendorOperator, meta DeviceMeta) (TokenPair, error) {
	sid, err := crypto.GeneratePrefixedToken("vsid_", 10)
	if err != nil {
		return TokenPair{}, err
	}
	rawRT, err := crypto.GeneratePrefixedToken("vrt_", 32)
	if err != nil {
		return TokenPair{}, err
	}
	jti, err := crypto.GeneratePrefixedToken("vjti_", 8)
	if err != nil {
		return TokenPair{}, err
	}
	now := s.now()
	sess := store.VendorSession{
		SessionID:        sid,
		FamilyID:         familyID,
		OperatorID:       op.OperatorID,
		Role:             op.Role,
		RefreshTokenHash: crypto.HashToken(rawRT),
		DeviceName:       strings.TrimSpace(meta.DeviceName),
		UserAgent:        strings.TrimSpace(meta.UserAgent),
		IPAddr:           strings.TrimSpace(meta.IPAddr),
		LastActiveAt:     now,
		ExpiresAt:        now.Add(s.refreshTTL),
		CreatedAt:        now,
	}
	if err := s.store.CreateVendorSession(ctx, sess); err != nil {
		return TokenPair{}, err
	}
	exp := now.Add(s.accessTTL)
	claims := Claims{
		Username:  op.Username,
		Role:      op.Role,
		SessionID: sid,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    s.issuer,
			Subject:   op.OperatorID,
			ID:        jti,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(s.privateKey)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken:  signed,
		RefreshToken: rawRT,
		SessionID:    sid,
		ExpiresAt:    exp,
		ExpiresIn:    int64(s.accessTTL.Seconds()),
	}, nil
}

func (s *Service) isRateLimited(ip, username string) bool {
	s.rlMu.Lock()
	defer s.rlMu.Unlock()
	cutoff := s.now().Add(-loginWindow)
	for _, key := range []string{"ip:" + ip, "u:" + strings.ToLower(username)} {
		if key == "ip:" || key == "u:" {
			continue
		}
		valid := filterAfter(s.attempts[key], cutoff)
		s.attempts[key] = valid
		if len(valid) >= maxLoginFailures {
			return true
		}
	}
	return false
}

func (s *Service) recordFailure(ip, username string) {
	s.rlMu.Lock()
	defer s.rlMu.Unlock()
	now := s.now()
	cutoff := now.Add(-loginWindow)
	for _, key := range []string{"ip:" + ip, "u:" + strings.ToLower(username)} {
		if key == "ip:" || key == "u:" {
			continue
		}
		s.attempts[key] = append(filterAfter(s.attempts[key], cutoff), now)
	}
}

func (s *Service) clearFailures(ip, username string) {
	s.rlMu.Lock()
	defer s.rlMu.Unlock()
	delete(s.attempts, "ip:"+ip)
	delete(s.attempts, "u:"+strings.ToLower(username))
}

func filterAfter(ts []time.Time, cutoff time.Time) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if t.After(cutoff) {
			out = append(out, t)
		}
	}
	return out
}

func isValidRole(r string) bool {
	return r == "vendor_super_admin" || r == "vendor_ops" || r == "vendor_billing"
}
