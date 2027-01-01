package channels

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	DefaultBindChallengeTTL = 5 * time.Minute
	maxMemoryChallenges     = 4096
)

var (
	ErrBindCodeInvalid = errors.New("channels: invalid IM bind code")
	ErrBindCodeExpired = errors.New("channels: IM bind code expired")
	ErrBindCodeUsed    = errors.New("channels: IM bind code already consumed")
	ErrBindingConflict = errors.New("channels: IM account already bound to a different user")
)

// IMBindChallenge represents a short-lived single-use binding challenge for an external IM user.
type IMBindChallenge struct {
	CodeHash       string              `json:"code_hash"`
	ChannelType    store.IMChannelType `json:"channel_type"`
	ExternalUserID string              `json:"external_user_id"`
	TenantID       string              `json:"tenant_id"`
	ExpiresAt      time.Time           `json:"expires_at"`
	ConsumedAt     *time.Time          `json:"consumed_at,omitempty"`
	ConsumedBy     string              `json:"consumed_by,omitempty"`
	CreatedAt      time.Time           `json:"created_at"`
}

// IMBindChallengeStore persists and atomically consumes 5-minute single-use signed IM bind codes.
type IMBindChallengeStore interface {
	CreateChallenge(ctx context.Context, ch IMBindChallenge) error
	ConsumeChallenge(ctx context.Context, codeHash, consumedBy string, now time.Time) (*IMBindChallenge, error)
}

// BindCodeSigner issues and verifies 5-minute HMAC-SHA256 signed single-use bind codes.
type BindCodeSigner struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

// NewBindCodeSigner constructs a signer using secret (or an ephemeral random secret in dev/tests).
func NewBindCodeSigner(secret []byte, ttl time.Duration, now func() time.Time) *BindCodeSigner {
	sec := append([]byte(nil), secret...)
	if len(sec) < 16 {
		var rnd [32]byte
		_, _ = rand.Read(rnd[:])
		sec = rnd[:]
	}
	if ttl <= 0 {
		ttl = DefaultBindChallengeTTL
	}
	if now == nil {
		now = time.Now
	}
	return &BindCodeSigner{secret: sec, ttl: ttl, now: now}
}

// Issue creates a signed bind_code and persists its SHA-256 hash into challengeStore.
func (s *BindCodeSigner) Issue(
	ctx context.Context,
	challengeStore IMBindChallengeStore,
	channelType store.IMChannelType,
	externalUserID, tenantID string,
) (string, error) {
	if err := ValidateLongConnChannelType(channelType); err != nil {
		return "", err
	}
	extID := strings.TrimSpace(externalUserID)
	if extID == "" {
		return "", fmt.Errorf("%w: external_user_id is required", ErrInvalidChannelConfig)
	}
	if challengeStore == nil {
		return "", fmt.Errorf("%w: bind challenge store is required", ErrInvalidChannelConfig)
	}
	if tenantID = strings.TrimSpace(tenantID); tenantID == "" {
		tenantID = "default"
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	now := s.now().UTC()
	exp := now.Add(s.ttl)
	payload := fmt.Sprintf("v1|%s|%d", hex.EncodeToString(nonce[:]), exp.Unix())
	sig := s.computeMAC(payload)
	code := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(sig)

	ch := IMBindChallenge{
		CodeHash:       HashBindCode(code),
		ChannelType:    channelType,
		ExternalUserID: extID,
		TenantID:       tenantID,
		ExpiresAt:      exp,
		CreatedAt:      now,
	}
	if err := challengeStore.CreateChallenge(ctx, ch); err != nil {
		return "", err
	}
	return code, nil
}

// VerifyAndConsume checks HMAC signature and expiry, then atomically consumes the single-use challenge.
func (s *BindCodeSigner) VerifyAndConsume(
	ctx context.Context,
	challengeStore IMBindChallengeStore,
	code, consumedBy string,
) (*IMBindChallenge, error) {
	if challengeStore == nil {
		return nil, ErrBindCodeInvalid
	}
	trimmed := strings.TrimSpace(code)
	parts := strings.Split(trimmed, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, ErrBindCodeInvalid
	}
	rawPayload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, ErrBindCodeInvalid
	}
	rawSig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrBindCodeInvalid
	}
	expected := s.computeMAC(string(rawPayload))
	if !hmac.Equal(rawSig, expected) {
		return nil, ErrBindCodeInvalid
	}
	fields := strings.Split(string(rawPayload), "|")
	if len(fields) != 3 || fields[0] != "v1" {
		return nil, ErrBindCodeInvalid
	}
	expUnix, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil {
		return nil, ErrBindCodeInvalid
	}
	now := s.now().UTC()
	if now.Unix() > expUnix {
		return nil, ErrBindCodeExpired
	}
	return challengeStore.ConsumeChallenge(ctx, HashBindCode(trimmed), strings.TrimSpace(consumedBy), now)
}

func (s *BindCodeSigner) computeMAC(payload string) []byte {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte(payload))
	return mac.Sum(nil)
}

// HashBindCode returns the SHA-256 hex digest stored in im_bind_challenges.
func HashBindCode(code string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}

// MemoryIMBindChallengeStore is an in-memory IMBindChallengeStore for unit tests and local dev.
type MemoryIMBindChallengeStore struct {
	mu    sync.Mutex
	items map[string]IMBindChallenge
}

func NewMemoryIMBindChallengeStore() *MemoryIMBindChallengeStore {
	return &MemoryIMBindChallengeStore{items: make(map[string]IMBindChallenge)}
}

func (m *MemoryIMBindChallengeStore) CreateChallenge(_ context.Context, ch IMBindChallenge) error {
	if strings.TrimSpace(ch.CodeHash) == "" {
		return ErrBindCodeInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.items) >= maxMemoryChallenges {
		now := time.Now().UTC()
		for k, v := range m.items {
			if !now.Before(v.ExpiresAt) || v.ConsumedAt != nil {
				delete(m.items, k)
			}
		}
	}
	m.items[ch.CodeHash] = ch
	return nil
}

func (m *MemoryIMBindChallengeStore) ConsumeChallenge(_ context.Context, codeHash, consumedBy string, now time.Time) (*IMBindChallenge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch, ok := m.items[codeHash]
	if !ok {
		return nil, ErrBindCodeInvalid
	}
	if ch.ConsumedAt != nil {
		return nil, ErrBindCodeUsed
	}
	if !now.Before(ch.ExpiresAt) {
		return nil, ErrBindCodeExpired
	}
	ts := now.UTC()
	ch.ConsumedAt = &ts
	ch.ConsumedBy = consumedBy
	m.items[codeHash] = ch
	cp := ch
	return &cp, nil
}

// PostgresIMBindChallengeStore persists single-use IM bind challenges in PostgreSQL.
type PostgresIMBindChallengeStore struct {
	pool *pgxpool.Pool
}

func NewPostgresIMBindChallengeStore(pool *pgxpool.Pool) *PostgresIMBindChallengeStore {
	if pool == nil {
		return nil
	}
	return &PostgresIMBindChallengeStore{pool: pool}
}

func (p *PostgresIMBindChallengeStore) CreateChallenge(ctx context.Context, ch IMBindChallenge) error {
	if p == nil || p.pool == nil {
		return fmt.Errorf("%w: postgres bind challenge store unavailable", ErrInvalidChannelConfig)
	}
	_, err := p.pool.Exec(ctx, `
		INSERT INTO im_bind_challenges (code_hash, channel_type, external_user_id, tenant_id, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		ch.CodeHash, string(ch.ChannelType), ch.ExternalUserID, ch.TenantID, ch.ExpiresAt.UTC(), ch.CreatedAt.UTC(),
	)
	return err
}

func (p *PostgresIMBindChallengeStore) ConsumeChallenge(ctx context.Context, codeHash, consumedBy string, now time.Time) (*IMBindChallenge, error) {
	if p == nil || p.pool == nil {
		return nil, fmt.Errorf("%w: postgres bind challenge store unavailable", ErrInvalidChannelConfig)
	}
	const updateSQL = `
		UPDATE im_bind_challenges
		SET consumed_at = $2, consumed_by = $3
		WHERE code_hash = $1 AND consumed_at IS NULL AND expires_at > $2
		RETURNING code_hash, channel_type, external_user_id, tenant_id, expires_at, consumed_at, consumed_by, created_at`
	var out IMBindChallenge
	var chType string
	err := p.pool.QueryRow(ctx, updateSQL, codeHash, now.UTC(), consumedBy).Scan(
		&out.CodeHash, &chType, &out.ExternalUserID, &out.TenantID,
		&out.ExpiresAt, &out.ConsumedAt, &out.ConsumedBy, &out.CreatedAt,
	)
	if err == nil {
		out.ChannelType = store.IMChannelType(chType)
		return &out, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	// Distinguish between missing, already consumed, and expired for clear diagnostics.
	var exp time.Time
	var consumedAt *time.Time
	lookupErr := p.pool.QueryRow(ctx, `SELECT expires_at, consumed_at FROM im_bind_challenges WHERE code_hash = $1`, codeHash).Scan(&exp, &consumedAt)
	if errors.Is(lookupErr, pgx.ErrNoRows) {
		return nil, ErrBindCodeInvalid
	}
	if lookupErr != nil {
		return nil, lookupErr
	}
	if consumedAt != nil {
		return nil, ErrBindCodeUsed
	}
	return nil, ErrBindCodeExpired
}
