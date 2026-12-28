package store

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed postgres_schema.sql
var EmbeddedSchemaSQL string

// OpenPool connects to PostgreSQL (fde_ops) and verifies connectivity.
func OpenPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("store: empty postgres dsn")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("store: parse postgres dsn: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: open postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: ping postgres: %w", err)
	}
	return pool, nil
}

// ApplySchema runs the embedded idempotent DDL against pool.
func ApplySchema(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return errors.New("store: nil postgres pool")
	}
	if _, err := pool.Exec(ctx, EmbeddedSchemaSQL); err != nil {
		return fmt.Errorf("store: apply postgres schema: %w", err)
	}
	return nil
}

// PostgresStore implements Store and VendorAuthStore backed by PostgreSQL (fde_ops).
// Live provider health counters are tracked in-memory alongside durable DB records.
type PostgresStore struct {
	pool     *pgxpool.Pool
	healthMu sync.RWMutex
	health   map[string]*healthAccumulator
}

var (
	_ Store           = (*PostgresStore)(nil)
	_ VendorAuthStore = (*PostgresStore)(nil)
)

// NewPostgresStore creates a PostgresStore backed by pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{
		pool:   pool,
		health: make(map[string]*healthAccumulator),
	}
}

func (s *PostgresStore) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func mapPgErr(err error) error {
	if isUniqueViolation(err) {
		return ErrAlreadyExists
	}
	return err
}

// --- Tenants ---

func (s *PostgresStore) CreateTenant(ctx context.Context, t Tenant) error {
	if t.ID == "" {
		return ErrInvalidInput
	}
	var exp *time.Time
	if !t.ExpiresAt.IsZero() {
		v := t.ExpiresAt.UTC()
		exp = &v
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO tenants (
			id, name, status, plan, seat_limit, active_seats, key_mode,
			daily_budget_usd, monthly_budget_usd, daily_token_limit,
			gateway_key_hash, gateway_key_masked, expires_at, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10,
			$11, $12, $13, $14, $15
		)
	`, t.ID, t.Name, t.Status, t.Plan, t.SeatLimit, t.ActiveSeats, t.KeyMode,
		t.DailyBudgetUSD, t.MonthlyBudgetUSD, t.DailyTokenLimit,
		t.GatewayKeyHash, t.GatewayKeyMasked, exp, t.CreatedAt.UTC(), t.UpdatedAt.UTC())
	if isUniqueViolation(err) {
		return ErrAlreadyExists
	}
	return err
}

func (s *PostgresStore) GetTenant(ctx context.Context, id string) (Tenant, error) {
	var t Tenant
	var exp *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, status, plan, seat_limit, active_seats, key_mode,
			daily_budget_usd, monthly_budget_usd, daily_token_limit,
			gateway_key_hash, gateway_key_masked, expires_at, created_at, updated_at
		FROM tenants WHERE id = $1
	`, id).Scan(
		&t.ID, &t.Name, &t.Status, &t.Plan, &t.SeatLimit, &t.ActiveSeats, &t.KeyMode,
		&t.DailyBudgetUSD, &t.MonthlyBudgetUSD, &t.DailyTokenLimit,
		&t.GatewayKeyHash, &t.GatewayKeyMasked, &exp, &t.CreatedAt, &t.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tenant{}, ErrNotFound
	}
	if err != nil {
		return Tenant{}, err
	}
	if exp != nil {
		t.ExpiresAt = *exp
	}
	return t, nil
}

func (s *PostgresStore) UpdateTenant(ctx context.Context, t Tenant) error {
	if t.ID == "" {
		return ErrInvalidInput
	}
	var exp *time.Time
	if !t.ExpiresAt.IsZero() {
		v := t.ExpiresAt.UTC()
		exp = &v
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE tenants SET
			name = $2, status = $3, plan = $4, seat_limit = $5, active_seats = $6, key_mode = $7,
			daily_budget_usd = $8, monthly_budget_usd = $9, daily_token_limit = $10,
			gateway_key_hash = $11, gateway_key_masked = $12, expires_at = $13, updated_at = $14
		WHERE id = $1
	`, t.ID, t.Name, t.Status, t.Plan, t.SeatLimit, t.ActiveSeats, t.KeyMode,
		t.DailyBudgetUSD, t.MonthlyBudgetUSD, t.DailyTokenLimit,
		t.GatewayKeyHash, t.GatewayKeyMasked, exp, t.UpdatedAt.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) ListTenants(ctx context.Context) ([]Tenant, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, status, plan, seat_limit, active_seats, key_mode,
			daily_budget_usd, monthly_budget_usd, daily_token_limit,
			gateway_key_hash, gateway_key_masked, expires_at, created_at, updated_at
		FROM tenants
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Tenant, 0)
	for rows.Next() {
		var t Tenant
		var exp *time.Time
		if err := rows.Scan(
			&t.ID, &t.Name, &t.Status, &t.Plan, &t.SeatLimit, &t.ActiveSeats, &t.KeyMode,
			&t.DailyBudgetUSD, &t.MonthlyBudgetUSD, &t.DailyTokenLimit,
			&t.GatewayKeyHash, &t.GatewayKeyMasked, &exp, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if exp != nil {
			t.ExpiresAt = *exp
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// --- Tenant Admin Invites ---

func (s *PostgresStore) CreateAdminInvite(ctx context.Context, inv TenantAdminInvite) error {
	if inv.InviteID == "" || inv.TenantID == "" {
		return ErrInvalidInput
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO tenant_admin_invites (invite_id, tenant_id, email, role, token_hash, status, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, inv.InviteID, inv.TenantID, inv.Email, inv.Role, inv.TokenHash, inv.Status, inv.ExpiresAt.UTC(), inv.CreatedAt.UTC())
	if isUniqueViolation(err) {
		return ErrAlreadyExists
	}
	return err
}

func (s *PostgresStore) ListAdminInvites(ctx context.Context, tenantID string) ([]TenantAdminInvite, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT invite_id, tenant_id, email, role, token_hash, status, expires_at, created_at
		FROM tenant_admin_invites
		WHERE tenant_id = $1
		ORDER BY created_at DESC
	`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TenantAdminInvite, 0)
	for rows.Next() {
		var inv TenantAdminInvite
		if err := rows.Scan(&inv.InviteID, &inv.TenantID, &inv.Email, &inv.Role, &inv.TokenHash, &inv.Status, &inv.ExpiresAt, &inv.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// --- LLM Providers ---

func (s *PostgresStore) UpsertProvider(ctx context.Context, p LLMProvider) error {
	if p.ID == "" {
		return ErrInvalidInput
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO llm_providers (
			id, name, vendor, base_url, model, tier, priority,
			encrypted_api_key, masked_api_key, key_version,
			input_cost_per1k, output_cost_per1k, enabled, tenant_owner_id, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10,
			$11, $12, $13, $14, $15, $16
		)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			vendor = EXCLUDED.vendor,
			base_url = EXCLUDED.base_url,
			model = EXCLUDED.model,
			tier = EXCLUDED.tier,
			priority = EXCLUDED.priority,
			encrypted_api_key = EXCLUDED.encrypted_api_key,
			masked_api_key = EXCLUDED.masked_api_key,
			key_version = EXCLUDED.key_version,
			input_cost_per1k = EXCLUDED.input_cost_per1k,
			output_cost_per1k = EXCLUDED.output_cost_per1k,
			enabled = EXCLUDED.enabled,
			tenant_owner_id = EXCLUDED.tenant_owner_id,
			updated_at = EXCLUDED.updated_at
	`, p.ID, p.Name, p.Vendor, p.BaseURL, p.Model, p.Tier, p.Priority,
		p.EncryptedAPIKey, p.MaskedAPIKey, p.KeyVersion,
		p.InputCostPer1K, p.OutputCostPer1K, p.Enabled, p.TenantOwnerID, p.CreatedAt.UTC(), p.UpdatedAt.UTC())
	return err
}

func (s *PostgresStore) GetProvider(ctx context.Context, id string) (LLMProvider, error) {
	var p LLMProvider
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, vendor, base_url, model, tier, priority,
			encrypted_api_key, masked_api_key, key_version,
			input_cost_per1k, output_cost_per1k, enabled, tenant_owner_id, created_at, updated_at
		FROM llm_providers WHERE id = $1
	`, id).Scan(
		&p.ID, &p.Name, &p.Vendor, &p.BaseURL, &p.Model, &p.Tier, &p.Priority,
		&p.EncryptedAPIKey, &p.MaskedAPIKey, &p.KeyVersion,
		&p.InputCostPer1K, &p.OutputCostPer1K, &p.Enabled, &p.TenantOwnerID, &p.CreatedAt, &p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return LLMProvider{}, ErrNotFound
	}
	return p, err
}

func (s *PostgresStore) ListProviders(ctx context.Context) ([]LLMProvider, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, vendor, base_url, model, tier, priority,
			encrypted_api_key, masked_api_key, key_version,
			input_cost_per1k, output_cost_per1k, enabled, tenant_owner_id, created_at, updated_at
		FROM llm_providers
		ORDER BY tier ASC, priority ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]LLMProvider, 0)
	for rows.Next() {
		var p LLMProvider
		if err := rows.Scan(
			&p.ID, &p.Name, &p.Vendor, &p.BaseURL, &p.Model, &p.Tier, &p.Priority,
			&p.EncryptedAPIKey, &p.MaskedAPIKey, &p.KeyVersion,
			&p.InputCostPer1K, &p.OutputCostPer1K, &p.Enabled, &p.TenantOwnerID, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// --- Provider Health ---

func (s *PostgresStore) RecordProviderHealth(_ context.Context, ev ProviderHealthEvent) error {
	if ev.ProviderID == "" {
		return ErrInvalidInput
	}
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	acc, ok := s.health[ev.ProviderID]
	if !ok {
		acc = &healthAccumulator{}
		s.health[ev.ProviderID] = acc
	}
	at := ev.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	acc.totalRequests++
	acc.totalLatencyMs += ev.LatencyMs
	if ev.FailoverOut {
		acc.failoverCount++
	}
	if ev.Success {
		acc.successCount++
		acc.consecutiveFails = 0
		tCopy := at
		acc.lastSuccessAt = &tCopy
	} else {
		acc.failureCount++
		acc.consecutiveFails++
		if ev.StatusCode == 429 {
			acc.rateLimit429Count++
		} else if ev.StatusCode >= 500 && ev.StatusCode <= 599 {
			acc.server5xxCount++
		}
		acc.lastError = ev.ErrorMessage
		tCopy := at
		acc.lastErrorAt = &tCopy
	}
	return nil
}

func (s *PostgresStore) ListProviderHealth(ctx context.Context) ([]ProviderHealth, error) {
	providers, err := s.ListProviders(ctx)
	if err != nil {
		return nil, err
	}
	s.healthMu.RLock()
	defer s.healthMu.RUnlock()
	out := make([]ProviderHealth, 0, len(providers))
	for _, p := range providers {
		acc := s.health[p.ID]
		h := ProviderHealth{
			ProviderID:    p.ID,
			Name:          p.Name,
			Vendor:        p.Vendor,
			Model:         p.Model,
			Tier:          p.Tier,
			Enabled:       p.Enabled,
			TenantOwnerID: p.TenantOwnerID,
			Status:        "healthy",
		}
		if acc != nil {
			h.TotalRequests = acc.totalRequests
			h.SuccessCount = acc.successCount
			h.FailureCount = acc.failureCount
			h.RateLimit429Count = acc.rateLimit429Count
			h.Server5xxCount = acc.server5xxCount
			h.FailoverCount = acc.failoverCount
			if acc.totalRequests > 0 {
				h.AvgLatencyMs = float64(acc.totalLatencyMs) / float64(acc.totalRequests)
			}
			h.LastError = acc.lastError
			if acc.lastErrorAt != nil {
				tCopy := *acc.lastErrorAt
				h.LastErrorAt = &tCopy
			}
			if acc.lastSuccessAt != nil {
				tCopy := *acc.lastSuccessAt
				h.LastSuccessAt = &tCopy
			}
			if acc.consecutiveFails >= 3 {
				h.Status = "down"
			} else if acc.consecutiveFails > 0 || acc.rateLimit429Count > 0 || acc.server5xxCount > 0 {
				h.Status = "degraded"
			}
		}
		out = append(out, h)
	}
	return out, nil
}

// --- Routing Policies ---

func (s *PostgresStore) UpsertRoutingPolicy(ctx context.Context, rp RoutingPolicy) error {
	if rp.Tier == "" {
		return ErrInvalidInput
	}
	orderJSON, err := json.Marshal(rp.ProviderOrder)
	if err != nil {
		return err
	}
	if rp.ProviderOrder == nil {
		orderJSON = []byte("[]")
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO routing_policies (id, tier, provider_order, timeout_ms, failover_on_429, failover_on_5xx, updated_at)
		VALUES ($1, $2, $3::jsonb, $4, $5, $6, $7)
		ON CONFLICT (tier) DO UPDATE SET
			provider_order = EXCLUDED.provider_order,
			timeout_ms = EXCLUDED.timeout_ms,
			failover_on_429 = EXCLUDED.failover_on_429,
			failover_on_5xx = EXCLUDED.failover_on_5xx,
			updated_at = EXCLUDED.updated_at
	`, rp.ID, rp.Tier, string(orderJSON), rp.TimeoutMs, rp.FailoverOn429, rp.FailoverOn5xx, rp.UpdatedAt.UTC())
	return err
}

func (s *PostgresStore) GetRoutingPolicyByTier(ctx context.Context, tier string) (RoutingPolicy, error) {
	var rp RoutingPolicy
	var orderRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, tier, provider_order, timeout_ms, failover_on_429, failover_on_5xx, updated_at
		FROM routing_policies WHERE tier = $1
	`, tier).Scan(&rp.ID, &rp.Tier, &orderRaw, &rp.TimeoutMs, &rp.FailoverOn429, &rp.FailoverOn5xx, &rp.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RoutingPolicy{}, ErrNotFound
	}
	if err != nil {
		return RoutingPolicy{}, err
	}
	_ = json.Unmarshal(orderRaw, &rp.ProviderOrder)
	return rp, nil
}

func (s *PostgresStore) ListRoutingPolicies(ctx context.Context) ([]RoutingPolicy, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, tier, provider_order, timeout_ms, failover_on_429, failover_on_5xx, updated_at
		FROM routing_policies ORDER BY tier ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RoutingPolicy, 0)
	for rows.Next() {
		var rp RoutingPolicy
		var orderRaw []byte
		if err := rows.Scan(&rp.ID, &rp.Tier, &orderRaw, &rp.TimeoutMs, &rp.FailoverOn429, &rp.FailoverOn5xx, &rp.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(orderRaw, &rp.ProviderOrder)
		out = append(out, rp)
	}
	return out, rows.Err()
}

// --- Usage Metering ---

func (s *PostgresStore) AppendUsageRecord(ctx context.Context, rec UsageRecord) error {
	if rec.TenantID == "" {
		return ErrInvalidInput
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO usage_records (
			id, tenant_id, provider_id, vendor, model, tier,
			prompt_tokens, completion_tokens, total_tokens, cost_usd, latency_ms, status_code, failover_used, created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12, $13, $14
		)
	`, rec.ID, rec.TenantID, rec.ProviderID, rec.Vendor, rec.Model, rec.Tier,
		rec.PromptTokens, rec.CompletionTokens, rec.TotalTokens, rec.CostUSD, rec.LatencyMs, rec.StatusCode, rec.FailoverUsed, rec.CreatedAt.UTC())
	return err
}

func (s *PostgresStore) ListUsageRecords(ctx context.Context, tenantID string) ([]UsageRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, tenant_id, provider_id, vendor, model, tier,
			prompt_tokens, completion_tokens, total_tokens, cost_usd, latency_ms, status_code, failover_used, created_at
		FROM usage_records
		WHERE ($1 = '' OR tenant_id = $1)
		ORDER BY created_at ASC
	`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]UsageRecord, 0)
	for rows.Next() {
		var r UsageRecord
		if err := rows.Scan(&r.ID, &r.TenantID, &r.ProviderID, &r.Vendor, &r.Model, &r.Tier,
			&r.PromptTokens, &r.CompletionTokens, &r.TotalTokens, &r.CostUSD, &r.LatencyMs, &r.StatusCode, &r.FailoverUsed, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) AggregateTenantUsage(ctx context.Context, tenantID string, dayStart, dayEnd, monthStart, monthEnd time.Time) (int64, float64, int64, float64, int64, int64, error) {
	var dailyTokens, monthlyTokens, totalReqs, failoverReqs int64
	var dailyCost, monthlyCost float64
	err := s.pool.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN created_at >= $2 AND created_at < $3 THEN total_tokens ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN created_at >= $2 AND created_at < $3 THEN cost_usd ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN created_at >= $4 AND created_at < $5 THEN total_tokens ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN created_at >= $4 AND created_at < $5 THEN cost_usd ELSE 0 END), 0),
			COALESCE(COUNT(*) FILTER (WHERE created_at >= $4 AND created_at < $5), 0),
			COALESCE(COUNT(*) FILTER (WHERE created_at >= $4 AND created_at < $5 AND failover_used), 0)
		FROM usage_records
		WHERE tenant_id = $1
	`, tenantID, dayStart.UTC(), dayEnd.UTC(), monthStart.UTC(), monthEnd.UTC()).Scan(
		&dailyTokens, &dailyCost, &monthlyTokens, &monthlyCost, &totalReqs, &failoverReqs,
	)
	return dailyTokens, dailyCost, monthlyTokens, monthlyCost, totalReqs, failoverReqs, err
}

// --- Official Pack Releases & Entitlements ---

func (s *PostgresStore) PublishPackRelease(ctx context.Context, rel OfficialPackRelease) error {
	if rel.PackID == "" || rel.Version == "" {
		return ErrInvalidInput
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO official_pack_releases (pack_id, version, name, description, sha256, min_hub_version, release_notes, published_by, published_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, rel.PackID, rel.Version, rel.Name, rel.Description, rel.SHA256, rel.MinHubVersion, rel.ReleaseNotes, rel.PublishedBy, rel.PublishedAt.UTC())
	if isUniqueViolation(err) {
		return ErrAlreadyExists
	}
	return err
}

func (s *PostgresStore) ListPackReleases(ctx context.Context) ([]OfficialPackRelease, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT pack_id, version, name, description, sha256, min_hub_version, release_notes, published_by, published_at
		FROM official_pack_releases
		ORDER BY pack_id ASC, version ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]OfficialPackRelease, 0)
	for rows.Next() {
		var r OfficialPackRelease
		if err := rows.Scan(&r.PackID, &r.Version, &r.Name, &r.Description, &r.SHA256, &r.MinHubVersion, &r.ReleaseNotes, &r.PublishedBy, &r.PublishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertTenantEntitlement(ctx context.Context, ent TenantPackEntitlement) error {
	if ent.TenantID == "" || ent.PackID == "" {
		return ErrInvalidInput
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO tenant_pack_entitlements (tenant_id, pack_id, enabled, granted_by, granted_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tenant_id, pack_id) DO UPDATE SET
			enabled = EXCLUDED.enabled,
			granted_by = EXCLUDED.granted_by,
			updated_at = EXCLUDED.updated_at
	`, ent.TenantID, ent.PackID, ent.Enabled, ent.GrantedBy, ent.GrantedAt.UTC(), ent.UpdatedAt.UTC())
	return err
}

func (s *PostgresStore) ListTenantEntitlements(ctx context.Context, tenantID string) ([]TenantPackEntitlement, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, pack_id, enabled, granted_by, granted_at, updated_at
		FROM tenant_pack_entitlements
		WHERE tenant_id = $1
		ORDER BY pack_id ASC
	`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TenantPackEntitlement, 0)
	for rows.Next() {
		var e TenantPackEntitlement
		if err := rows.Scan(&e.TenantID, &e.PackID, &e.Enabled, &e.GrantedBy, &e.GrantedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// --- Vendor Audit Logs ---

func (s *PostgresStore) AppendAuditLog(ctx context.Context, entry VendorAuditLog) error {
	if entry.ID == "" || entry.Action == "" {
		return ErrInvalidInput
	}
	metaJSON := []byte("{}")
	if entry.Metadata != nil {
		if b, err := json.Marshal(entry.Metadata); err == nil {
			metaJSON = b
		}
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO vendor_audit_logs (id, actor, role, action, resource_type, resource_id, summary, metadata, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9)
	`, entry.ID, entry.Actor, entry.Role, entry.Action, entry.ResourceType, entry.ResourceID, entry.Summary, string(metaJSON), entry.CreatedAt.UTC())
	return err
}

func (s *PostgresStore) ListAuditLogs(ctx context.Context, limit int) ([]VendorAuditLog, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, actor, role, action, resource_type, resource_id, summary, metadata, created_at
		FROM vendor_audit_logs
		ORDER BY created_at DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]VendorAuditLog, 0)
	for rows.Next() {
		var l VendorAuditLog
		var metaRaw []byte
		if err := rows.Scan(&l.ID, &l.Actor, &l.Role, &l.Action, &l.ResourceType, &l.ResourceID, &l.Summary, &metaRaw, &l.CreatedAt); err != nil {
			return nil, err
		}
		if len(metaRaw) > 0 {
			_ = json.Unmarshal(metaRaw, &l.Metadata)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// --- VendorAuthStore ---

func (s *PostgresStore) CreateOperator(ctx context.Context, op VendorOperator) error {
	if op.OperatorID == "" || op.Username == "" {
		return ErrInvalidInput
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO vendor_operators (operator_id, username, email, display_name, password_hash, role, status, last_login_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`, op.OperatorID, op.Username, op.Email, op.DisplayName, op.PasswordHash, op.Role, op.Status, op.LastLoginAt, op.CreatedAt.UTC(), op.UpdatedAt.UTC())
	if isUniqueViolation(err) {
		return ErrAlreadyExists
	}
	return err
}

func (s *PostgresStore) GetOperator(ctx context.Context, operatorID string) (VendorOperator, error) {
	var op VendorOperator
	err := s.pool.QueryRow(ctx, `
		SELECT operator_id, username, email, display_name, password_hash, role, status, last_login_at, created_at, updated_at
		FROM vendor_operators WHERE operator_id = $1
	`, operatorID).Scan(&op.OperatorID, &op.Username, &op.Email, &op.DisplayName, &op.PasswordHash, &op.Role, &op.Status, &op.LastLoginAt, &op.CreatedAt, &op.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return VendorOperator{}, ErrNotFound
	}
	return op, err
}

func (s *PostgresStore) GetOperatorByUsername(ctx context.Context, username string) (VendorOperator, error) {
	var op VendorOperator
	err := s.pool.QueryRow(ctx, `
		SELECT operator_id, username, email, display_name, password_hash, role, status, last_login_at, created_at, updated_at
		FROM vendor_operators WHERE username = $1
	`, username).Scan(&op.OperatorID, &op.Username, &op.Email, &op.DisplayName, &op.PasswordHash, &op.Role, &op.Status, &op.LastLoginAt, &op.CreatedAt, &op.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return VendorOperator{}, ErrNotFound
	}
	return op, err
}

func (s *PostgresStore) ListOperators(ctx context.Context) ([]VendorOperator, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT operator_id, username, email, display_name, password_hash, role, status, last_login_at, created_at, updated_at
		FROM vendor_operators ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]VendorOperator, 0)
	for rows.Next() {
		var op VendorOperator
		if err := rows.Scan(&op.OperatorID, &op.Username, &op.Email, &op.DisplayName, &op.PasswordHash, &op.Role, &op.Status, &op.LastLoginAt, &op.CreatedAt, &op.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, op)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpdateOperator(ctx context.Context, op VendorOperator) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE vendor_operators SET
			email = $2, display_name = $3, password_hash = $4, role = $5, status = $6, last_login_at = $7, updated_at = $8
		WHERE operator_id = $1
	`, op.OperatorID, op.Email, op.DisplayName, op.PasswordHash, op.Role, op.Status, op.LastLoginAt, op.UpdatedAt.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) CreateVendorSession(ctx context.Context, sess VendorSession) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO vendor_sessions (
			session_id, family_id, operator_id, role, refresh_token_hash,
			device_name, user_agent, ip_addr, last_active_at, expires_at, rotated_at, revoked_at, created_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8, $9, $10, $11, $12, $13
		)
	`, sess.SessionID, sess.FamilyID, sess.OperatorID, sess.Role, sess.RefreshTokenHash,
		sess.DeviceName, sess.UserAgent, sess.IPAddr, sess.LastActiveAt.UTC(), sess.ExpiresAt.UTC(), sess.RotatedAt, sess.RevokedAt, sess.CreatedAt.UTC())
	return err
}

func (s *PostgresStore) GetVendorSession(ctx context.Context, sessionID string) (VendorSession, error) {
	var sess VendorSession
	err := s.pool.QueryRow(ctx, `
		SELECT session_id, family_id, operator_id, role, refresh_token_hash,
			device_name, user_agent, ip_addr, last_active_at, expires_at, rotated_at, revoked_at, created_at
		FROM vendor_sessions WHERE session_id = $1
	`, sessionID).Scan(&sess.SessionID, &sess.FamilyID, &sess.OperatorID, &sess.Role, &sess.RefreshTokenHash,
		&sess.DeviceName, &sess.UserAgent, &sess.IPAddr, &sess.LastActiveAt, &sess.ExpiresAt, &sess.RotatedAt, &sess.RevokedAt, &sess.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return VendorSession{}, ErrNotFound
	}
	return sess, err
}

func (s *PostgresStore) GetVendorSessionByRefreshHash(ctx context.Context, hash string) (VendorSession, error) {
	var sess VendorSession
	err := s.pool.QueryRow(ctx, `
		SELECT session_id, family_id, operator_id, role, refresh_token_hash,
			device_name, user_agent, ip_addr, last_active_at, expires_at, rotated_at, revoked_at, created_at
		FROM vendor_sessions WHERE refresh_token_hash = $1
	`, hash).Scan(&sess.SessionID, &sess.FamilyID, &sess.OperatorID, &sess.Role, &sess.RefreshTokenHash,
		&sess.DeviceName, &sess.UserAgent, &sess.IPAddr, &sess.LastActiveAt, &sess.ExpiresAt, &sess.RotatedAt, &sess.RevokedAt, &sess.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return VendorSession{}, ErrNotFound
	}
	return sess, err
}

func (s *PostgresStore) UpdateVendorSession(ctx context.Context, sess VendorSession) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE vendor_sessions SET
			last_active_at = $2, rotated_at = $3, revoked_at = $4
		WHERE session_id = $1
	`, sess.SessionID, sess.LastActiveAt.UTC(), sess.RotatedAt, sess.RevokedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) RevokeVendorSessionFamily(ctx context.Context, familyID string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE vendor_sessions SET revoked_at = $2
		WHERE family_id = $1 AND revoked_at IS NULL
	`, familyID, now.UTC())
	return err
}

func (s *PostgresStore) RevokeAllVendorSessions(ctx context.Context, operatorID string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE vendor_sessions SET revoked_at = $2
		WHERE operator_id = $1 AND revoked_at IS NULL
	`, operatorID, now.UTC())
	return err
}

func (s *PostgresStore) CreateRegistration(ctx context.Context, reg EnterpriseRegistration) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO enterprise_registrations (
			reg_id, company_name, email, token_hash, source, status,
			display_name, password_hash, expires_at, registered_at,
			reviewed_by, reviewed_at, reject_reason, tenant_id, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
	`, reg.RegID, reg.CompanyName, reg.Email, reg.TokenHash, reg.Source, reg.Status,
		reg.DisplayName, reg.PasswordHash, reg.ExpiresAt.UTC(), reg.RegisteredAt,
		reg.ReviewedBy, reg.ReviewedAt, reg.RejectReason, reg.TenantID, reg.CreatedAt.UTC(), reg.UpdatedAt.UTC())
	return mapPgErr(err)
}

func (s *PostgresStore) GetRegistration(ctx context.Context, regID string) (EnterpriseRegistration, error) {
	var reg EnterpriseRegistration
	err := s.pool.QueryRow(ctx, `
		SELECT reg_id, company_name, email, token_hash, source, status,
			display_name, password_hash, expires_at, registered_at,
			reviewed_by, reviewed_at, reject_reason, tenant_id, created_at, updated_at
		FROM enterprise_registrations WHERE reg_id = $1
	`, regID).Scan(&reg.RegID, &reg.CompanyName, &reg.Email, &reg.TokenHash, &reg.Source, &reg.Status,
		&reg.DisplayName, &reg.PasswordHash, &reg.ExpiresAt, &reg.RegisteredAt,
		&reg.ReviewedBy, &reg.ReviewedAt, &reg.RejectReason, &reg.TenantID, &reg.CreatedAt, &reg.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return EnterpriseRegistration{}, ErrNotFound
	}
	return reg, err
}

func (s *PostgresStore) ListRegistrations(ctx context.Context, status string) ([]EnterpriseRegistration, error) {
	var rows pgx.Rows
	var err error
	if status != "" {
		rows, err = s.pool.Query(ctx, `
			SELECT reg_id, company_name, email, token_hash, source, status,
				display_name, password_hash, expires_at, registered_at,
				reviewed_by, reviewed_at, reject_reason, tenant_id, created_at, updated_at
			FROM enterprise_registrations WHERE status = $1 ORDER BY created_at DESC
		`, status)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT reg_id, company_name, email, token_hash, source, status,
				display_name, password_hash, expires_at, registered_at,
				reviewed_by, reviewed_at, reject_reason, tenant_id, created_at, updated_at
			FROM enterprise_registrations ORDER BY created_at DESC
		`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]EnterpriseRegistration, 0)
	for rows.Next() {
		var reg EnterpriseRegistration
		if err := rows.Scan(&reg.RegID, &reg.CompanyName, &reg.Email, &reg.TokenHash, &reg.Source, &reg.Status,
			&reg.DisplayName, &reg.PasswordHash, &reg.ExpiresAt, &reg.RegisteredAt,
			&reg.ReviewedBy, &reg.ReviewedAt, &reg.RejectReason, &reg.TenantID, &reg.CreatedAt, &reg.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, reg)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpdateRegistration(ctx context.Context, reg EnterpriseRegistration) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE enterprise_registrations SET
			company_name = $2, email = $3, token_hash = $4, source = $5, status = $6,
			display_name = $7, password_hash = $8, expires_at = $9, registered_at = $10,
			reviewed_by = $11, reviewed_at = $12, reject_reason = $13, tenant_id = $14, updated_at = $15
		WHERE reg_id = $1
	`, reg.RegID, reg.CompanyName, reg.Email, reg.TokenHash, reg.Source, reg.Status,
		reg.DisplayName, reg.PasswordHash, reg.ExpiresAt.UTC(), reg.RegisteredAt,
		reg.ReviewedBy, reg.ReviewedAt, reg.RejectReason, reg.TenantID, reg.UpdatedAt.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
