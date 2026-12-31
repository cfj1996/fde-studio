package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresRepository is the production PostgreSQL implementation of Repository on fde_ops.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (p *PostgresRepository) ApplySchema(ctx context.Context) error {
	_, err := p.pool.Exec(ctx, SchemaSQL)
	if err != nil {
		return fmt.Errorf("billing: apply postgres schema: %w", err)
	}
	return nil
}

func (p *PostgresRepository) ListRetailPricingRules(ctx context.Context) ([]RetailPricingRule, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT scene_code, title, billing_unit, input_micros_per_1m, output_micros_per_1m,
		       unit_micros, markup_bps, enabled, updated_by, updated_at
		FROM retail_pricing_rules ORDER BY scene_code ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RetailPricingRule
	for rows.Next() {
		var r RetailPricingRule
		if err := rows.Scan(&r.SceneCode, &r.Title, &r.BillingUnit, &r.InputMicrosPer1M, &r.OutputMicrosPer1M, &r.UnitMicros, &r.MarkupBps, &r.Enabled, &r.UpdatedBy, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *PostgresRepository) UpsertRetailPricingRule(ctx context.Context, rule RetailPricingRule) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO retail_pricing_rules (scene_code, title, billing_unit, input_micros_per_1m, output_micros_per_1m, unit_micros, markup_bps, enabled, updated_by, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (scene_code) DO UPDATE SET
			title=EXCLUDED.title, billing_unit=EXCLUDED.billing_unit,
			input_micros_per_1m=EXCLUDED.input_micros_per_1m, output_micros_per_1m=EXCLUDED.output_micros_per_1m,
			unit_micros=EXCLUDED.unit_micros, markup_bps=EXCLUDED.markup_bps,
			enabled=EXCLUDED.enabled, updated_by=EXCLUDED.updated_by, updated_at=EXCLUDED.updated_at`,
		rule.SceneCode, rule.Title, rule.BillingUnit, rule.InputMicrosPer1M, rule.OutputMicrosPer1M,
		rule.UnitMicros, rule.MarkupBps, rule.Enabled, rule.UpdatedBy, rule.UpdatedAt)
	return err
}

func (p *PostgresRepository) GetRetailPricingRule(ctx context.Context, sceneCode string) (RetailPricingRule, error) {
	var r RetailPricingRule
	err := p.pool.QueryRow(ctx, `
		SELECT scene_code, title, billing_unit, input_micros_per_1m, output_micros_per_1m,
		       unit_micros, markup_bps, enabled, updated_by, updated_at
		FROM retail_pricing_rules WHERE scene_code=$1 AND enabled=TRUE`, sceneCode).
		Scan(&r.SceneCode, &r.Title, &r.BillingUnit, &r.InputMicrosPer1M, &r.OutputMicrosPer1M, &r.UnitMicros, &r.MarkupBps, &r.Enabled, &r.UpdatedBy, &r.UpdatedAt)
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return RetailPricingRule{}, err
	}
	err = p.pool.QueryRow(ctx, `
		SELECT scene_code, title, billing_unit, input_micros_per_1m, output_micros_per_1m,
		       unit_micros, markup_bps, enabled, updated_by, updated_at
		FROM retail_pricing_rules WHERE scene_code='default'`).
		Scan(&r.SceneCode, &r.Title, &r.BillingUnit, &r.InputMicrosPer1M, &r.OutputMicrosPer1M, &r.UnitMicros, &r.MarkupBps, &r.Enabled, &r.UpdatedBy, &r.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RetailPricingRule{SceneCode: "default", BillingUnit: "token", MarkupBps: 13_000, Enabled: true}, nil
	}
	return r, err
}

func (p *PostgresRepository) ListPackages(ctx context.Context, activeOnly bool) ([]BillingPackage, error) {
	q := `SELECT id, code, title, description, price_fen, grant_micros, bonus_micros, valid_days, status, sort_order, updated_at FROM billing_packages`
	if activeOnly {
		q += ` WHERE status='active'`
	}
	q += ` ORDER BY sort_order ASC, price_fen ASC`
	rows, err := p.pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BillingPackage
	for rows.Next() {
		var pkg BillingPackage
		if err := rows.Scan(&pkg.ID, &pkg.Code, &pkg.Title, &pkg.Description, &pkg.PriceFen, &pkg.GrantMicros, &pkg.BonusMicros, &pkg.ValidDays, &pkg.Status, &pkg.SortOrder, &pkg.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, pkg)
	}
	return out, rows.Err()
}

func (p *PostgresRepository) GetPackage(ctx context.Context, id string) (BillingPackage, error) {
	var pkg BillingPackage
	err := p.pool.QueryRow(ctx, `
		SELECT id, code, title, description, price_fen, grant_micros, bonus_micros, valid_days, status, sort_order, updated_at
		FROM billing_packages WHERE id=$1`, id).
		Scan(&pkg.ID, &pkg.Code, &pkg.Title, &pkg.Description, &pkg.PriceFen, &pkg.GrantMicros, &pkg.BonusMicros, &pkg.ValidDays, &pkg.Status, &pkg.SortOrder, &pkg.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return BillingPackage{}, ErrNotFound
	}
	return pkg, err
}

func (p *PostgresRepository) UpsertPackage(ctx context.Context, pkg BillingPackage) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO billing_packages (id, code, title, description, price_fen, grant_micros, bonus_micros, valid_days, status, sort_order, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (id) DO UPDATE SET
			code=EXCLUDED.code, title=EXCLUDED.title, description=EXCLUDED.description,
			price_fen=EXCLUDED.price_fen, grant_micros=EXCLUDED.grant_micros, bonus_micros=EXCLUDED.bonus_micros,
			valid_days=EXCLUDED.valid_days, status=EXCLUDED.status, sort_order=EXCLUDED.sort_order, updated_at=EXCLUDED.updated_at`,
		pkg.ID, pkg.Code, pkg.Title, pkg.Description, pkg.PriceFen, pkg.GrantMicros, pkg.BonusMicros,
		pkg.ValidDays, pkg.Status, pkg.SortOrder, pkg.UpdatedAt)
	return err
}

func (p *PostgresRepository) GetOrInitAccount(ctx context.Context, tenantID string) (TenantBillingAccount, error) {
	_, err := p.pool.Exec(ctx, `INSERT INTO tenant_billing_accounts (tenant_id) VALUES ($1) ON CONFLICT (tenant_id) DO NOTHING`, tenantID)
	if err != nil {
		return TenantBillingAccount{}, err
	}
	var acc TenantBillingAccount
	err = p.pool.QueryRow(ctx, `
		SELECT tenant_id, billing_mode, credit_limit_micros, credit_expires_at, overdraft_micros,
		       daily_alert_micros, actor_daily_limit_micros, onboarding_gift_granted, updated_at
		FROM tenant_billing_accounts WHERE tenant_id=$1`, tenantID).
		Scan(&acc.TenantID, &acc.BillingMode, &acc.CreditLimitMicros, &acc.CreditExpiresAt, &acc.OverdraftMicros,
			&acc.DailyAlertMicros, &acc.ActorDailyLimitMicros, &acc.OnboardingGiftGranted, &acc.UpdatedAt)
	return acc, err
}

func (p *PostgresRepository) UpsertAccount(ctx context.Context, acc TenantBillingAccount) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO tenant_billing_accounts (tenant_id, billing_mode, credit_limit_micros, credit_expires_at, overdraft_micros, daily_alert_micros, actor_daily_limit_micros, onboarding_gift_granted, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (tenant_id) DO UPDATE SET
			billing_mode=EXCLUDED.billing_mode, credit_limit_micros=EXCLUDED.credit_limit_micros,
			credit_expires_at=EXCLUDED.credit_expires_at, overdraft_micros=EXCLUDED.overdraft_micros,
			daily_alert_micros=EXCLUDED.daily_alert_micros, actor_daily_limit_micros=EXCLUDED.actor_daily_limit_micros,
			onboarding_gift_granted=EXCLUDED.onboarding_gift_granted, updated_at=EXCLUDED.updated_at`,
		acc.TenantID, acc.BillingMode, acc.CreditLimitMicros, acc.CreditExpiresAt, acc.OverdraftMicros,
		acc.DailyAlertMicros, acc.ActorDailyLimitMicros, acc.OnboardingGiftGranted, acc.UpdatedAt)
	return err
}

func (p *PostgresRepository) ListActiveGrants(ctx context.Context, tenantID string, now time.Time) ([]CreditGrant, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT id, tenant_id, source, order_id, initial_micros, remaining_micros, priority, invoiceable, expires_at, note, created_by, created_at
		FROM credit_grants
		WHERE tenant_id=$1 AND remaining_micros > 0 AND (expires_at IS NULL OR expires_at > $2)
		ORDER BY expires_at ASC NULLS LAST, priority ASC, id ASC`, tenantID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CreditGrant
	for rows.Next() {
		var g CreditGrant
		if err := rows.Scan(&g.ID, &g.TenantID, &g.Source, &g.OrderID, &g.InitialMicros, &g.RemainingMicros, &g.Priority, &g.Invoiceable, &g.ExpiresAt, &g.Note, &g.CreatedBy, &g.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (p *PostgresRepository) ListLedgerEntries(ctx context.Context, tenantID string, limit int) ([]LedgerEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	q := `SELECT id, tenant_id, request_id, grant_id, order_id, ref_ledger_id, entry_type, delta_micros, balance_after_micros, actor, reason, created_at FROM ledger_entries`
	var rows pgx.Rows
	var err error
	if tenantID != "" {
		rows, err = p.pool.Query(ctx, q+` WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT $2`, tenantID, limit)
	} else {
		rows, err = p.pool.Query(ctx, q+` ORDER BY created_at DESC LIMIT $1`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LedgerEntry
	for rows.Next() {
		var le LedgerEntry
		if err := rows.Scan(&le.ID, &le.TenantID, &le.RequestID, &le.GrantID, &le.OrderID, &le.RefLedgerID, &le.EntryType, &le.DeltaMicros, &le.BalanceAfterMicros, &le.Actor, &le.Reason, &le.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, le)
	}
	return out, rows.Err()
}

func (p *PostgresRepository) ListUsageEvents(ctx context.Context, tenantID string, since time.Time, limit int) ([]UsageEvent, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := p.pool.Query(ctx, `
		SELECT request_id, tenant_id, scene_code, fde_user_id, actor_name, pack_id, client_app,
		       prompt_tokens, completion_tokens, total_tokens, cost_cny_micros, retail_cost_micros,
		       fx_rate_snapshot_micros, grant_pool, ledger_entry_id, created_at
		FROM billing_usage_events
		WHERE ($1 = '' OR tenant_id=$1) AND created_at >= $2
		ORDER BY created_at DESC LIMIT $3`, tenantID, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsageEvent
	for rows.Next() {
		var ev UsageEvent
		if err := rows.Scan(&ev.RequestID, &ev.TenantID, &ev.SceneCode, &ev.FDEUserID, &ev.ActorName, &ev.PackID, &ev.ClientApp,
			&ev.PromptTokens, &ev.CompletionTokens, &ev.TotalTokens, &ev.CostCNYMicros, &ev.RetailCostMicros,
			&ev.FxRateSnapshotMicros, &ev.GrantPool, &ev.LedgerEntryID, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (p *PostgresRepository) SumActorDailyRetailMicros(ctx context.Context, tenantID, actorID string, dayStart time.Time) (int64, error) {
	var sum int64
	err := p.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(retail_cost_micros), 0)
		FROM billing_usage_events WHERE tenant_id=$1 AND fde_user_id=$2 AND created_at >= $3`,
		tenantID, actorID, dayStart).Scan(&sum)
	return sum, err
}

func (p *PostgresRepository) ListAllAccountIDs(ctx context.Context) ([]string, error) {
	rows, err := p.pool.Query(ctx, `SELECT tenant_id FROM tenant_billing_accounts ORDER BY tenant_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
