package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	sessionBackendTimeout   = 5 * time.Second
	maxCachedSessions       = 4096
	hubRefreshLeeway        = 60 * time.Second
	distRefreshLockTTL      = 15 * time.Second
	distRefreshWaitMax      = 5 * time.Second
	distRefreshPollInterval = 40 * time.Millisecond
)

// DistributedLocker coordinates single-flight Hub token refreshes across multiple replicas.
type DistributedLocker interface {
	AcquireKey(ctx context.Context, key string, ttl time.Duration) (bool, error)
	ReleaseKey(ctx context.Context, key string) error
}

// SessionUser represents the authenticated BFF session identity stored strictly server-side.
// Long-lived OAuth and Hub bearer/refresh tokens are NEVER serialized or exposed to browser JS.
type SessionUser struct {
	UserID            string    `json:"user_id"`
	DisplayName       string    `json:"display_name"`
	Role              string    `json:"role"`
	TenantID          string    `json:"tenant_id,omitempty"`
	HubToken          string    `json:"-"`
	HubRefreshToken   string    `json:"-"`
	HubTokenExpiresAt time.Time `json:"-"`
	ExpiresAt         time.Time `json:"-"`
}

// SessionBackend defines an optional durable backing store for BFF sessions (e.g. PostgreSQL).
type SessionBackend interface {
	SaveSession(ctx context.Context, sid string, user SessionUser) error
	GetSession(ctx context.Context, sid string) (SessionUser, bool, error)
	DeleteSession(ctx context.Context, sid string) error
}

// SessionStore maintains server-side opaque session cookies for the Web BFF.
// When configured with a SessionBackend, sessions survive server restarts and replicate across nodes.
type SessionStore struct {
	mu            sync.RWMutex
	ttl           time.Duration
	now           func() time.Time
	sessions      map[string]SessionUser
	backend       SessionBackend
	refreshLocker DistributedLocker
	refreshLocks  sync.Map // sid -> *sync.Mutex (local fallback / in-process guard)
}

// SetRefreshLocker configures a distributed single-flight locker (e.g. PostgresLockStore/Redis)
// so concurrent token refreshes across multiple replicas never trigger refresh-token replay revocation.
func (s *SessionStore) SetRefreshLocker(locker DistributedLocker) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.refreshLocker = locker
	s.mu.Unlock()
}

// NewSessionStore creates a concurrency-safe in-memory BFF session store.
func NewSessionStore(ttl time.Duration, now func() time.Time) *SessionStore {
	return NewSessionStoreWithBackend(ttl, now, nil)
}

// NewSessionStoreWithBackend creates a BFF session store backed by an optional durable SessionBackend.
func NewSessionStoreWithBackend(ttl time.Duration, now func() time.Time, backend SessionBackend) *SessionStore {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	if now == nil {
		now = time.Now
	}
	return &SessionStore{
		ttl:      ttl,
		now:      now,
		sessions: make(map[string]SessionUser),
		backend:  backend,
	}
}

// Create issues a cryptographically random opaque session ID for user.
func (s *SessionStore) Create(user SessionUser) (string, SessionUser) {
	var b [24]byte
	_, _ = rand.Read(b[:])
	sid := hex.EncodeToString(b[:])
	user.ExpiresAt = s.now().UTC().Add(s.ttl)

	s.mu.Lock()
	s.evictIfNeededLocked(s.now().UTC())
	s.sessions[sid] = user
	s.mu.Unlock()

	if s.backend != nil {
		ctx, cancel := context.WithTimeout(context.Background(), sessionBackendTimeout)
		_ = s.backend.SaveSession(ctx, sid, user)
		cancel()
	}
	return sid, user
}

// Get retrieves an unexpired session by opaque ID, checking the durable backend on cache miss.
func (s *SessionStore) Get(sid string) (SessionUser, bool) {
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return SessionUser{}, false
	}
	now := s.now().UTC()
	s.mu.RLock()
	u, ok := s.sessions[sid]
	s.mu.RUnlock()
	if ok {
		if !now.Before(u.ExpiresAt) {
			s.Delete(sid)
			return SessionUser{}, false
		}
		return u, true
	}
	if s.backend == nil {
		return SessionUser{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), sessionBackendTimeout)
	loaded, found, err := s.backend.GetSession(ctx, sid)
	cancel()
	if err != nil || !found {
		return SessionUser{}, false
	}
	if !now.Before(loaded.ExpiresAt) {
		s.Delete(sid)
		return SessionUser{}, false
	}
	s.mu.Lock()
	s.evictIfNeededLocked(now)
	s.sessions[sid] = loaded
	s.mu.Unlock()
	return loaded, true
}

// UpdateHubTokens atomically persists rotated Hub access & refresh tokens for an active session.
func (s *SessionStore) UpdateHubTokens(sid, accessToken, refreshToken string, expiresAt time.Time) (SessionUser, bool) {
	sid = strings.TrimSpace(sid)
	u, ok := s.Get(sid)
	if !ok {
		return SessionUser{}, false
	}
	u.HubToken = strings.TrimSpace(accessToken)
	if strings.TrimSpace(refreshToken) != "" {
		u.HubRefreshToken = strings.TrimSpace(refreshToken)
	}
	u.HubTokenExpiresAt = expiresAt.UTC()

	s.mu.Lock()
	s.sessions[sid] = u
	s.mu.Unlock()

	if s.backend != nil {
		ctx, cancel := context.WithTimeout(context.Background(), sessionBackendTimeout)
		_ = s.backend.SaveSession(ctx, sid, u)
		cancel()
	}
	return u, true
}

// EnsureFreshHubToken proactively refreshes a near-expiry (or forced) Hub JWT under a distributed
// single-flight lock (falling back to local mutex in unit tests) so parallel replicas never submit
// the same rotating refresh token twice.
func (s *SessionStore) EnsureFreshHubToken(ctx context.Context, sid string, hubAuth *HubAuthClient, force bool) (SessionUser, bool) {
	u, ok := s.Get(sid)
	if !ok {
		return SessionUser{}, false
	}
	if hubAuth == nil || strings.TrimSpace(u.HubRefreshToken) == "" {
		return u, true
	}
	needsRefresh := force || (!u.HubTokenExpiresAt.IsZero() && !s.now().UTC().Add(hubRefreshLeeway).Before(u.HubTokenExpiresAt))
	if !needsRefresh {
		return u, true
	}

	lockVal, _ := s.refreshLocks.LoadOrStore(sid, &sync.Mutex{})
	mu := lockVal.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	s.mu.RLock()
	locker := s.refreshLocker
	s.mu.RUnlock()

	lockKey := "refresh:sess:" + hashSessionID(sid)
	acquiredDist := false
	if locker != nil {
		acquiredDist = s.acquireDistRefreshLock(ctx, locker, lockKey)
		if acquiredDist {
			defer func() {
				relCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_ = locker.ReleaseKey(relCtx, lockKey)
				cancel()
			}()
		}
	}

	// Double-check authoritative backend after acquiring (or waiting for) the lock:
	// another goroutine or replica may have just rotated the token!
	latest, ok := s.reloadAuthoritative(ctx, sid)
	if !ok {
		return SessionUser{}, false
	}
	if !force && latest.HubToken != u.HubToken && !latest.HubTokenExpiresAt.IsZero() && s.now().UTC().Add(hubRefreshLeeway).Before(latest.HubTokenExpiresAt) {
		return latest, true
	}
	if !force && latest.HubRefreshToken != u.HubRefreshToken && !latest.HubTokenExpiresAt.IsZero() && s.now().UTC().Add(hubRefreshLeeway).Before(latest.HubTokenExpiresAt) {
		return latest, true
	}
	if strings.TrimSpace(latest.HubRefreshToken) == "" {
		return latest, true
	}
	if locker != nil && !acquiredDist {
		// Another replica held the lock for the whole wait window; do not risk replay.
		return latest, true
	}

	res, err := hubAuth.Refresh(ctx, latest.HubRefreshToken)
	if err != nil {
		return latest, true
	}
	updated, ok := s.UpdateHubTokens(sid, res.AccessToken, res.RefreshToken, res.ExpiresAt)
	if !ok {
		return latest, false
	}
	return updated, true
}

func (s *SessionStore) acquireDistRefreshLock(ctx context.Context, locker DistributedLocker, key string) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(distRefreshWaitMax)
	for {
		won, err := locker.AcquireKey(ctx, key, distRefreshLockTTL)
		if err == nil && won {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(distRefreshPollInterval):
		}
	}
}

func (s *SessionStore) reloadAuthoritative(ctx context.Context, sid string) (SessionUser, bool) {
	if s.backend != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		bCtx, cancel := context.WithTimeout(ctx, sessionBackendTimeout)
		loaded, found, err := s.backend.GetSession(bCtx, sid)
		cancel()
		if err == nil && found {
			now := s.now().UTC()
			if !now.Before(loaded.ExpiresAt) {
				s.Delete(sid)
				return SessionUser{}, false
			}
			s.mu.Lock()
			s.sessions[sid] = loaded
			s.mu.Unlock()
			return loaded, true
		}
	}
	return s.Get(sid)
}

// FindLatestByUser returns the most recently expiring active cached session for userID (used by IM bridge).
func (s *SessionStore) FindLatestByUser(userID string) (SessionUser, bool) {
	uid := strings.TrimSpace(userID)
	if uid == "" {
		return SessionUser{}, false
	}
	now := s.now().UTC()
	s.mu.RLock()
	defer s.mu.RUnlock()
	var best SessionUser
	var found bool
	for _, u := range s.sessions {
		if u.UserID != uid || !now.Before(u.ExpiresAt) {
			continue
		}
		if !found || u.ExpiresAt.After(best.ExpiresAt) {
			best = u
			found = true
		}
	}
	return best, found
}

// Delete revokes an active session ID from both memory and the durable backend.
func (s *SessionStore) Delete(sid string) {
	sid = strings.TrimSpace(sid)
	s.mu.Lock()
	delete(s.sessions, sid)
	s.mu.Unlock()
	s.refreshLocks.Delete(sid)

	if s.backend != nil && sid != "" {
		ctx, cancel := context.WithTimeout(context.Background(), sessionBackendTimeout)
		_ = s.backend.DeleteSession(ctx, sid)
		cancel()
	}
}

func (s *SessionStore) evictIfNeededLocked(now time.Time) {
	if len(s.sessions) < maxCachedSessions {
		return
	}
	for k, v := range s.sessions {
		if !now.Before(v.ExpiresAt) {
			delete(s.sessions, k)
			s.refreshLocks.Delete(k)
		}
	}
	if len(s.sessions) >= maxCachedSessions {
		// Evict oldest quarter when still over cap; durable backend remains authoritative.
		drop := len(s.sessions) / 4
		for k := range s.sessions {
			delete(s.sessions, k)
			s.refreshLocks.Delete(k)
			drop--
			if drop <= 0 {
				break
			}
		}
	}
}

// PostgresSessionStore persists BFF sessions in the PostgreSQL bff_sessions table,
// storing SHA-256(sid) and AES-256-GCM encrypted Hub tokens when cipher is configured.
type PostgresSessionStore struct {
	pool   *pgxpool.Pool
	cipher *TokenCipher
}

var _ SessionBackend = (*PostgresSessionStore)(nil)

// NewPostgresSessionStore creates a PostgreSQL-backed SessionBackend without encryption (dev/test only).
func NewPostgresSessionStore(pool *pgxpool.Pool) *PostgresSessionStore {
	return NewPostgresSessionStoreWithCipher(pool, nil)
}

// NewPostgresSessionStoreWithCipher creates a PostgreSQL-backed SessionBackend with AES-256-GCM token encryption.
func NewPostgresSessionStoreWithCipher(pool *pgxpool.Pool, cipher *TokenCipher) *PostgresSessionStore {
	if pool == nil {
		return nil
	}
	return &PostgresSessionStore{pool: pool, cipher: cipher}
}

// SaveSession persists or refreshes a BFF session keyed by SHA-256(sid).
func (p *PostgresSessionStore) SaveSession(ctx context.Context, sid string, user SessionUser) error {
	hash := hashSessionID(sid)
	if hash == "" {
		return errors.New("httpapi: session id is required")
	}
	tenantID := strings.TrimSpace(user.TenantID)
	if tenantID == "" {
		tenantID = "default"
	}
	role := strings.TrimSpace(user.Role)
	if role == "" {
		role = "operator"
	}
	encToken, err := p.cipher.Encrypt(user.HubToken)
	if err != nil {
		return err
	}
	encRefresh, err := p.cipher.Encrypt(user.HubRefreshToken)
	if err != nil {
		return err
	}
	var tokenExp sql.NullTime
	if !user.HubTokenExpiresAt.IsZero() {
		tokenExp = sql.NullTime{Time: user.HubTokenExpiresAt.UTC(), Valid: true}
	}
	now := time.Now().UTC()
	_, err = p.pool.Exec(ctx, `
		INSERT INTO bff_sessions (session_id_hash, user_id, tenant_id, display_name, role, hub_token, hub_refresh_token, hub_token_expires_at, expires_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10)
		ON CONFLICT (session_id_hash) DO UPDATE SET
		    user_id = EXCLUDED.user_id,
		    tenant_id = EXCLUDED.tenant_id,
		    display_name = EXCLUDED.display_name,
		    role = EXCLUDED.role,
		    hub_token = EXCLUDED.hub_token,
		    hub_refresh_token = EXCLUDED.hub_refresh_token,
		    hub_token_expires_at = EXCLUDED.hub_token_expires_at,
		    expires_at = EXCLUDED.expires_at,
		    updated_at = EXCLUDED.updated_at`,
		hash, strings.TrimSpace(user.UserID), tenantID, strings.TrimSpace(user.DisplayName),
		role, encToken, encRefresh, tokenExp, user.ExpiresAt.UTC(), now,
	)
	return err
}

// GetSession loads and decrypts a BFF session by SHA-256(sid) from PostgreSQL.
func (p *PostgresSessionStore) GetSession(ctx context.Context, sid string) (SessionUser, bool, error) {
	hash := hashSessionID(sid)
	if hash == "" {
		return SessionUser{}, false, nil
	}
	var u SessionUser
	var storedTok, storedRefresh string
	var tokenExp sql.NullTime
	err := p.pool.QueryRow(ctx, `
		SELECT user_id, tenant_id, display_name, role, hub_token, hub_refresh_token, hub_token_expires_at, expires_at
		FROM bff_sessions WHERE session_id_hash = $1`, hash).
		Scan(&u.UserID, &u.TenantID, &u.DisplayName, &u.Role, &storedTok, &storedRefresh, &tokenExp, &u.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return SessionUser{}, false, nil
	}
	if err != nil {
		return SessionUser{}, false, err
	}
	u.HubToken, err = p.cipher.Decrypt(storedTok)
	if err != nil {
		return SessionUser{}, false, err
	}
	u.HubRefreshToken, err = p.cipher.Decrypt(storedRefresh)
	if err != nil {
		return SessionUser{}, false, err
	}
	if tokenExp.Valid {
		u.HubTokenExpiresAt = tokenExp.Time.UTC()
	}
	return u, true, nil
}

// DeleteSession removes a BFF session by SHA-256(sid) from PostgreSQL.
func (p *PostgresSessionStore) DeleteSession(ctx context.Context, sid string) error {
	hash := hashSessionID(sid)
	if hash == "" {
		return nil
	}
	_, err := p.pool.Exec(ctx, `DELETE FROM bff_sessions WHERE session_id_hash = $1`, hash)
	return err
}

func hashSessionID(sid string) string {
	trimmed := strings.TrimSpace(sid)
	if trimmed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:])
}
