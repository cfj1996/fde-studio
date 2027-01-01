package channels

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// IMUserBinding maps an external IM user (channel_type + external_user_id)
// to an authenticated FDE employee identity (tenant_id + fde_user_id + display_name).
type IMUserBinding struct {
	ChannelType    store.IMChannelType `json:"channel_type"`
	ExternalUserID string              `json:"external_user_id"`
	TenantID       string              `json:"tenant_id"`
	FDEUserID      string              `json:"fde_user_id"`
	DisplayName    string              `json:"display_name,omitempty"`
	CreatedAt      time.Time           `json:"created_at"`
	UpdatedAt      time.Time           `json:"updated_at"`
}

// IMUserBindingStore persists mappings between IM external user IDs and FDE employee identities.
type IMUserBindingStore interface {
	UpsertBinding(ctx context.Context, binding IMUserBinding) (*IMUserBinding, error)
	ClaimBinding(ctx context.Context, binding IMUserBinding) (*IMUserBinding, error)
	GetBinding(ctx context.Context, channelType store.IMChannelType, externalUserID string) (*IMUserBinding, bool, error)
	DeleteBinding(ctx context.Context, channelType store.IMChannelType, externalUserID string) error
}

func normalizeBinding(b IMUserBinding) (IMUserBinding, error) {
	if err := ValidateLongConnChannelType(b.ChannelType); err != nil {
		return IMUserBinding{}, err
	}
	b.ExternalUserID = strings.TrimSpace(b.ExternalUserID)
	if b.ExternalUserID == "" {
		return IMUserBinding{}, fmt.Errorf("%w: external_user_id is required", ErrInvalidChannelConfig)
	}
	b.FDEUserID = strings.TrimSpace(b.FDEUserID)
	if b.FDEUserID == "" {
		return IMUserBinding{}, fmt.Errorf("%w: fde_user_id is required", ErrInvalidChannelConfig)
	}
	if b.TenantID = strings.TrimSpace(b.TenantID); b.TenantID == "" {
		b.TenantID = "default"
	}
	b.DisplayName = strings.TrimSpace(b.DisplayName)
	return b, nil
}

func bindingMapKey(channelType store.IMChannelType, externalUserID string) string {
	return string(channelType) + "\x00" + strings.TrimSpace(externalUserID)
}

// MemoryIMUserBindingStore is a concurrency-safe in-memory IMUserBindingStore for dev and tests.
type MemoryIMUserBindingStore struct {
	mu    sync.RWMutex
	items map[string]IMUserBinding
	now   func() time.Time
}

// NewMemoryIMUserBindingStore creates an in-memory IMUserBindingStore.
func NewMemoryIMUserBindingStore() *MemoryIMUserBindingStore {
	return &MemoryIMUserBindingStore{items: make(map[string]IMUserBinding), now: time.Now}
}

func (s *MemoryIMUserBindingStore) UpsertBinding(_ context.Context, binding IMUserBinding) (*IMUserBinding, error) {
	norm, err := normalizeBinding(binding)
	if err != nil {
		return nil, err
	}
	key, now := bindingMapKey(norm.ChannelType, norm.ExternalUserID), s.now().UTC()
	s.mu.Lock()
	if existing, ok := s.items[key]; ok && !existing.CreatedAt.IsZero() {
		norm.CreatedAt = existing.CreatedAt
	} else {
		norm.CreatedAt = now
	}
	norm.UpdatedAt = now
	s.items[key] = norm
	s.mu.Unlock()
	cp := norm
	return &cp, nil
}

// ClaimBinding creates a binding or updates display metadata only if unbound or already owned by the same user.
// Refuses overwriting an existing binding owned by a different user with ErrBindingConflict.
func (s *MemoryIMUserBindingStore) ClaimBinding(_ context.Context, binding IMUserBinding) (*IMUserBinding, error) {
	norm, err := normalizeBinding(binding)
	if err != nil {
		return nil, err
	}
	key, now := bindingMapKey(norm.ChannelType, norm.ExternalUserID), s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.items[key]; ok {
		if existing.FDEUserID != norm.FDEUserID || existing.TenantID != norm.TenantID {
			return nil, ErrBindingConflict
		}
		norm.CreatedAt = existing.CreatedAt
	} else {
		norm.CreatedAt = now
	}
	norm.UpdatedAt = now
	s.items[key] = norm
	cp := norm
	return &cp, nil
}

func (s *MemoryIMUserBindingStore) GetBinding(_ context.Context, channelType store.IMChannelType, externalUserID string) (*IMUserBinding, bool, error) {
	extID := strings.TrimSpace(externalUserID)
	if extID == "" {
		return nil, false, nil
	}
	s.mu.RLock()
	item, ok := s.items[bindingMapKey(channelType, extID)]
	s.mu.RUnlock()
	if !ok {
		return nil, false, nil
	}
	cp := item
	return &cp, true, nil
}

func (s *MemoryIMUserBindingStore) DeleteBinding(_ context.Context, channelType store.IMChannelType, externalUserID string) error {
	extID := strings.TrimSpace(externalUserID)
	if extID == "" {
		return nil
	}
	s.mu.Lock()
	delete(s.items, bindingMapKey(channelType, extID))
	s.mu.Unlock()
	return nil
}

// PostgresIMUserBindingStore persists IM user bindings in the agent_db `im_user_bindings` table.
type PostgresIMUserBindingStore struct {
	pool *pgxpool.Pool
}

// NewPostgresIMUserBindingStore constructs a PostgreSQL-backed IMUserBindingStore.
func NewPostgresIMUserBindingStore(pool *pgxpool.Pool) *PostgresIMUserBindingStore {
	if pool == nil {
		return nil
	}
	return &PostgresIMUserBindingStore{pool: pool}
}

func (s *PostgresIMUserBindingStore) UpsertBinding(ctx context.Context, binding IMUserBinding) (*IMUserBinding, error) {
	if s == nil || s.pool == nil {
		return nil, fmt.Errorf("%w: postgres binding store unavailable", ErrInvalidChannelConfig)
	}
	norm, err := normalizeBinding(binding)
	if err != nil {
		return nil, err
	}
	const q = `INSERT INTO im_user_bindings (channel_type, external_user_id, tenant_id, fde_user_id, display_name, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, NOW(), NOW())
ON CONFLICT (channel_type, external_user_id) DO UPDATE SET
  tenant_id = EXCLUDED.tenant_id, fde_user_id = EXCLUDED.fde_user_id, display_name = EXCLUDED.display_name, updated_at = NOW()
RETURNING channel_type, external_user_id, tenant_id, fde_user_id, display_name, created_at, updated_at`
	var out IMUserBinding
	var chTypeDB string
	err = s.pool.QueryRow(ctx, q, string(norm.ChannelType), norm.ExternalUserID, norm.TenantID, norm.FDEUserID, norm.DisplayName).
		Scan(&chTypeDB, &out.ExternalUserID, &out.TenantID, &out.FDEUserID, &out.DisplayName, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("channels: upsert im_user_bindings: %w", err)
	}
	out.ChannelType = store.IMChannelType(chTypeDB)
	return &out, nil
}

// ClaimBinding atomically binds (channel_type, external_user_id) ONLY when unbound or owned by the same (tenant_id, fde_user_id).
func (s *PostgresIMUserBindingStore) ClaimBinding(ctx context.Context, binding IMUserBinding) (*IMUserBinding, error) {
	if s == nil || s.pool == nil {
		return nil, fmt.Errorf("%w: postgres binding store unavailable", ErrInvalidChannelConfig)
	}
	norm, err := normalizeBinding(binding)
	if err != nil {
		return nil, err
	}
	const q = `INSERT INTO im_user_bindings (channel_type, external_user_id, tenant_id, fde_user_id, display_name, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, NOW(), NOW())
ON CONFLICT (channel_type, external_user_id) DO UPDATE SET
  display_name = EXCLUDED.display_name, updated_at = NOW()
WHERE im_user_bindings.tenant_id = EXCLUDED.tenant_id AND im_user_bindings.fde_user_id = EXCLUDED.fde_user_id
RETURNING channel_type, external_user_id, tenant_id, fde_user_id, display_name, created_at, updated_at`
	var out IMUserBinding
	var chTypeDB string
	err = s.pool.QueryRow(ctx, q, string(norm.ChannelType), norm.ExternalUserID, norm.TenantID, norm.FDEUserID, norm.DisplayName).
		Scan(&chTypeDB, &out.ExternalUserID, &out.TenantID, &out.FDEUserID, &out.DisplayName, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBindingConflict
		}
		return nil, fmt.Errorf("channels: claim im_user_bindings: %w", err)
	}
	out.ChannelType = store.IMChannelType(chTypeDB)
	return &out, nil
}

func (s *PostgresIMUserBindingStore) GetBinding(ctx context.Context, channelType store.IMChannelType, externalUserID string) (*IMUserBinding, bool, error) {
	if s == nil || s.pool == nil {
		return nil, false, fmt.Errorf("%w: postgres binding store unavailable", ErrInvalidChannelConfig)
	}
	extID := strings.TrimSpace(externalUserID)
	if extID == "" {
		return nil, false, nil
	}
	const q = `SELECT channel_type, external_user_id, tenant_id, fde_user_id, display_name, created_at, updated_at
FROM im_user_bindings WHERE channel_type = $1 AND external_user_id = $2`
	var out IMUserBinding
	var chTypeDB string
	err := s.pool.QueryRow(ctx, q, string(channelType), extID).
		Scan(&chTypeDB, &out.ExternalUserID, &out.TenantID, &out.FDEUserID, &out.DisplayName, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("channels: get im_user_bindings: %w", err)
	}
	out.ChannelType = store.IMChannelType(chTypeDB)
	return &out, true, nil
}

func (s *PostgresIMUserBindingStore) DeleteBinding(ctx context.Context, channelType store.IMChannelType, externalUserID string) error {
	if s == nil || s.pool == nil {
		return fmt.Errorf("%w: postgres binding store unavailable", ErrInvalidChannelConfig)
	}
	extID := strings.TrimSpace(externalUserID)
	if extID == "" {
		return nil
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM im_user_bindings WHERE channel_type = $1 AND external_user_id = $2`, string(channelType), extID); err != nil {
		return fmt.Errorf("channels: delete im_user_bindings: %w", err)
	}
	return nil
}
