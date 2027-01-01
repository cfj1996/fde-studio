package bizruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// --- MemoryStore: CapabilityGrantStore ---

func (m *MemoryStore) CreateGrant(_ context.Context, grant CapabilityGrant) error {
	if anyBlank(grant.ID, grant.TenantID, grant.ConsumerPackID, grant.ProviderPackID, grant.GrantedBy) {
		return fmt.Errorf("%w: id, tenant_id, consumer_pack_id, provider_pack_id, and granted_by are required", ErrInvalidInput)
	}
	grant.GrantedAt = nowOrUTC(grant.GrantedAt)
	grant.AllowedExports = nonNilSlice(grant.AllowedExports)
	cp, err := jsonClone(grant)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.capabilityGrants == nil {
		m.capabilityGrants = make(map[string]CapabilityGrant)
	}
	m.capabilityGrants[grant.ID] = cp
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) GetGrant(_ context.Context, tenantID, id string) (*CapabilityGrant, error) {
	m.mu.RLock()
	g, ok := m.capabilityGrants[id]
	m.mu.RUnlock()
	if !ok || g.TenantID != tenantID {
		return nil, ErrNotFound
	}
	return clonePtr(g)
}

func (m *MemoryStore) ListGrants(_ context.Context, filter CapabilityGrantFilter) ([]CapabilityGrant, error) {
	m.mu.RLock()
	out, err := collectCloned(m.capabilityGrants, func(g CapabilityGrant) bool {
		if g.TenantID != filter.TenantID {
			return false
		}
		if filter.ConsumerPackID != "" && g.ConsumerPackID != filter.ConsumerPackID {
			return false
		}
		if filter.ProviderPackID != "" && g.ProviderPackID != filter.ProviderPackID {
			return false
		}
		if !filter.IncludeRevoked && g.RevokedAt != nil {
			return false
		}
		return true
	})
	m.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].GrantedAt.Equal(out[j].GrantedAt) {
			return out[i].GrantedAt.After(out[j].GrantedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

func (m *MemoryStore) RevokeGrant(_ context.Context, tenantID, id, actor, reason string, revokedAt time.Time) error {
	ts := nowOrUTC(revokedAt)
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.capabilityGrants[id]
	if !ok || g.TenantID != tenantID {
		return ErrNotFound
	}
	g.RevokedAt = &ts
	g.RevokedBy = strings.TrimSpace(actor)
	g.RevokedReason = strings.TrimSpace(reason)
	m.capabilityGrants[id] = g
	return nil
}

// --- PostgresStore: CapabilityGrantStore ---

func (s *PostgresStore) CreateGrant(ctx context.Context, grant CapabilityGrant) error {
	if anyBlank(grant.ID, grant.TenantID, grant.ConsumerPackID, grant.ProviderPackID, grant.GrantedBy) {
		return fmt.Errorf("%w: id, tenant_id, consumer_pack_id, provider_pack_id, and granted_by are required", ErrInvalidInput)
	}
	exportsJSON, err := json.Marshal(nonNilSlice(grant.AllowedExports))
	if err != nil {
		return fmt.Errorf("bizruntime: marshal allowed_exports: %w", err)
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO biz_pack_capability_grants (
			id, tenant_id, consumer_pack_id, provider_pack_id, provider_version,
			allowed_exports_json, granted_by, granted_at, revoked_at, revoked_by, revoked_reason
		) VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7,$8,$9,$10,$11)
	`, grant.ID, grant.TenantID, grant.ConsumerPackID, grant.ProviderPackID, grant.ProviderVersion,
		string(exportsJSON), grant.GrantedBy, nowOrUTC(grant.GrantedAt),
		grant.RevokedAt, grant.RevokedBy, grant.RevokedReason)
	return err
}

func (s *PostgresStore) GetGrant(ctx context.Context, tenantID, id string) (*CapabilityGrant, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, tenant_id, consumer_pack_id, provider_pack_id, provider_version,
		       allowed_exports_json, granted_by, granted_at, revoked_at, revoked_by, revoked_reason
		  FROM biz_pack_capability_grants
		 WHERE tenant_id = $1 AND id = $2
	`, tenantID, id)
	g, err := scanCapabilityGrant(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &g, err
}

func (s *PostgresStore) ListGrants(ctx context.Context, filter CapabilityGrantFilter) ([]CapabilityGrant, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, tenant_id, consumer_pack_id, provider_pack_id, provider_version,
		       allowed_exports_json, granted_by, granted_at, revoked_at, revoked_by, revoked_reason
		  FROM biz_pack_capability_grants
		 WHERE tenant_id = $1
		   AND ($2 = '' OR consumer_pack_id = $2)
		   AND ($3 = '' OR provider_pack_id = $3)
		   AND ($4 OR revoked_at IS NULL)
		 ORDER BY granted_at DESC, id DESC
	`, filter.TenantID, filter.ConsumerPackID, filter.ProviderPackID, filter.IncludeRevoked)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CapabilityGrant, 0)
	for rows.Next() {
		g, err := scanCapabilityGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *PostgresStore) RevokeGrant(ctx context.Context, tenantID, id, actor, reason string, revokedAt time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE biz_pack_capability_grants
		   SET revoked_at = $3, revoked_by = $4, revoked_reason = $5
		 WHERE tenant_id = $1 AND id = $2
	`, tenantID, id, nowOrUTC(revokedAt), strings.TrimSpace(actor), strings.TrimSpace(reason))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func scanCapabilityGrant(sc pgRowScanner) (CapabilityGrant, error) {
	var (
		g          CapabilityGrant
		exportsRaw []byte
	)
	err := sc.Scan(
		&g.ID, &g.TenantID, &g.ConsumerPackID, &g.ProviderPackID, &g.ProviderVersion,
		&exportsRaw, &g.GrantedBy, &g.GrantedAt, &g.RevokedAt, &g.RevokedBy, &g.RevokedReason,
	)
	if err != nil {
		return CapabilityGrant{}, err
	}
	_ = json.Unmarshal(exportsRaw, &g.AllowedExports)
	if g.AllowedExports == nil {
		g.AllowedExports = []string{}
	}
	return g, nil
}
