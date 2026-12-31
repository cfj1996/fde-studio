package billing

import (
	"context"
	"errors"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/jackc/pgx/v5"
)

func sumAvailableTx(ctx context.Context, tx pgx.Tx, tenantID string, now time.Time) (int64, error) {
	var grantsSum, overdraft int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(remaining_micros), 0) FROM credit_grants
		WHERE tenant_id=$1 AND remaining_micros > 0 AND (expires_at IS NULL OR expires_at > $2)`,
		tenantID, now).Scan(&grantsSum); err != nil {
		return 0, err
	}
	if err := tx.QueryRow(ctx, `SELECT COALESCE(overdraft_micros, 0) FROM tenant_billing_accounts WHERE tenant_id=$1`, tenantID).Scan(&overdraft); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	return grantsSum - overdraft, nil
}

func addGrantTx(ctx context.Context, tx pgx.Tx, in GrantInput) (CreditGrant, LedgerEntry, error) {
	if _, err := tx.Exec(ctx, `INSERT INTO tenant_billing_accounts (tenant_id) VALUES ($1) ON CONFLICT (tenant_id) DO NOTHING`, in.TenantID); err != nil {
		return CreditGrant{}, LedgerEntry{}, err
	}
	var overdraft int64
	var onboarded bool
	if err := tx.QueryRow(ctx, `SELECT overdraft_micros, onboarding_gift_granted FROM tenant_billing_accounts WHERE tenant_id=$1 FOR UPDATE`, in.TenantID).Scan(&overdraft, &onboarded); err != nil {
		return CreditGrant{}, LedgerEntry{}, err
	}
	if in.MarkOnboarding && onboarded {
		return CreditGrant{}, LedgerEntry{}, nil
	}
	if in.RequestID != "" {
		var existing LedgerEntry
		err := tx.QueryRow(ctx, `SELECT id, tenant_id, request_id, grant_id, order_id, entry_type, delta_micros, balance_after_micros, actor, reason, created_at FROM ledger_entries WHERE tenant_id=$1 AND request_id=$2 LIMIT 1`, in.TenantID, in.RequestID).
			Scan(&existing.ID, &existing.TenantID, &existing.RequestID, &existing.GrantID, &existing.OrderID, &existing.EntryType, &existing.DeltaMicros, &existing.BalanceAfterMicros, &existing.Actor, &existing.Reason, &existing.CreatedAt)
		if err == nil {
			return CreditGrant{ID: existing.GrantID, TenantID: in.TenantID}, existing, nil
		}
	}
	rem := in.AmountMicros
	if overdraft > 0 {
		if rem >= overdraft {
			rem -= overdraft
			overdraft = 0
		} else {
			overdraft -= rem
			rem = 0
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE tenant_billing_accounts SET overdraft_micros=$2, onboarding_gift_granted = onboarding_gift_granted OR $3, updated_at=$4 WHERE tenant_id=$1`,
		in.TenantID, overdraft, in.MarkOnboarding, in.Now); err != nil {
		return CreditGrant{}, LedgerEntry{}, err
	}
	gid, _ := crypto.GeneratePrefixedToken("grt_", 8)
	grant := CreditGrant{
		ID: gid, TenantID: in.TenantID, Source: in.Source, OrderID: in.OrderID,
		InitialMicros: in.AmountMicros, RemainingMicros: rem, Priority: in.Priority,
		Invoiceable: in.Invoiceable, ExpiresAt: in.ExpiresAt, Note: in.Reason, CreatedBy: in.Actor, CreatedAt: in.Now,
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO credit_grants (id, tenant_id, source, order_id, initial_micros, remaining_micros, priority, invoiceable, expires_at, note, created_by, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		grant.ID, grant.TenantID, grant.Source, grant.OrderID, grant.InitialMicros, grant.RemainingMicros,
		grant.Priority, grant.Invoiceable, grant.ExpiresAt, grant.Note, grant.CreatedBy, grant.CreatedAt); err != nil {
		return CreditGrant{}, LedgerEntry{}, err
	}
	balAfter, err := sumAvailableTx(ctx, tx, in.TenantID, in.Now)
	if err != nil {
		return CreditGrant{}, LedgerEntry{}, err
	}
	entryType := LedgerTypeGrant
	if in.Source == GrantSourcePackagePurchase {
		entryType = LedgerTypePurchase
	}
	lid, _ := crypto.GeneratePrefixedToken("ldg_", 8)
	le := LedgerEntry{
		ID: lid, TenantID: in.TenantID, RequestID: in.RequestID, GrantID: grant.ID, OrderID: in.OrderID,
		EntryType: entryType, DeltaMicros: in.AmountMicros, BalanceAfterMicros: balAfter,
		Actor: in.Actor, Reason: in.Reason, CreatedAt: in.Now,
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO ledger_entries (id, tenant_id, request_id, grant_id, order_id, ref_ledger_id, entry_type, delta_micros, balance_after_micros, actor, reason, created_at)
		VALUES ($1,$2,$3,$4,$5,'',$6,$7,$8,$9,$10,$11)`,
		le.ID, le.TenantID, le.RequestID, le.GrantID, le.OrderID, le.EntryType, le.DeltaMicros, le.BalanceAfterMicros, le.Actor, le.Reason, le.CreatedAt); err != nil {
		return CreditGrant{}, LedgerEntry{}, err
	}
	return grant, le, nil
}

func (p *PostgresRepository) AddGrantAndLedger(ctx context.Context, in GrantInput) (CreditGrant, LedgerEntry, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return CreditGrant{}, LedgerEntry{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	g, le, err := addGrantTx(ctx, tx, in)
	if err != nil {
		return CreditGrant{}, LedgerEntry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CreditGrant{}, LedgerEntry{}, err
	}
	return g, le, nil
}

func (p *PostgresRepository) ApplyAdjustment(ctx context.Context, in AdjustInput) (LedgerEntry, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return LedgerEntry{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO tenant_billing_accounts (tenant_id) VALUES ($1) ON CONFLICT (tenant_id) DO NOTHING`, in.TenantID); err != nil {
		return LedgerEntry{}, err
	}
	var overdraft int64
	if err := tx.QueryRow(ctx, `SELECT overdraft_micros FROM tenant_billing_accounts WHERE tenant_id=$1 FOR UPDATE`, in.TenantID).Scan(&overdraft); err != nil {
		return LedgerEntry{}, err
	}
	if in.DeltaMicros > 0 {
		gid, _ := crypto.GeneratePrefixedToken("grt_", 8)
		if _, err := tx.Exec(ctx, `INSERT INTO credit_grants (id, tenant_id, source, order_id, initial_micros, remaining_micros, priority, invoiceable, note, created_by, created_at) VALUES ($1,$2,$3,'',$4,$4,50,FALSE,$5,$6,$7)`,
			gid, in.TenantID, GrantSourceAdjustment, in.DeltaMicros, in.Reason, in.Actor, in.Now); err != nil {
			return LedgerEntry{}, err
		}
	} else if in.DeltaMicros < 0 {
		left, _, _, err := deductBucketsTx(ctx, tx, in.TenantID, -in.DeltaMicros, in.Now)
		if err != nil {
			return LedgerEntry{}, err
		}
		if left > 0 {
			if _, err := tx.Exec(ctx, `UPDATE tenant_billing_accounts SET overdraft_micros=overdraft_micros+$2, updated_at=$3 WHERE tenant_id=$1`, in.TenantID, left, in.Now); err != nil {
				return LedgerEntry{}, err
			}
		}
	}
	balAfter, err := sumAvailableTx(ctx, tx, in.TenantID, in.Now)
	if err != nil {
		return LedgerEntry{}, err
	}
	lid, _ := crypto.GeneratePrefixedToken("ldg_", 8)
	le := LedgerEntry{
		ID: lid, TenantID: in.TenantID, RequestID: in.RequestID, RefLedgerID: in.RefLedgerID,
		EntryType: in.EntryType, DeltaMicros: in.DeltaMicros, BalanceAfterMicros: balAfter,
		Actor: in.Actor, Reason: in.Reason, CreatedAt: in.Now,
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries (id, tenant_id, request_id, grant_id, order_id, ref_ledger_id, entry_type, delta_micros, balance_after_micros, actor, reason, created_at) VALUES ($1,$2,$3,'','',$4,$5,$6,$7,$8,$9,$10)`,
		le.ID, le.TenantID, le.RequestID, le.RefLedgerID, le.EntryType, le.DeltaMicros, le.BalanceAfterMicros, le.Actor, le.Reason, le.CreatedAt); err != nil {
		return LedgerEntry{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return LedgerEntry{}, err
	}
	return le, nil
}

func deductBucketsTx(ctx context.Context, tx pgx.Tx, tenantID string, amount int64, now time.Time) (remaining int64, usedGift, usedPurchased bool, err error) {
	rows, err := tx.Query(ctx, `
		SELECT id, remaining_micros, invoiceable FROM credit_grants
		WHERE tenant_id=$1 AND remaining_micros > 0 AND (expires_at IS NULL OR expires_at > $2)
		ORDER BY expires_at ASC NULLS LAST, priority ASC, id ASC
		FOR UPDATE`, tenantID, now)
	if err != nil {
		return amount, false, false, err
	}
	type bucket struct {
		id          string
		rem         int64
		invoiceable bool
	}
	var buckets []bucket
	for rows.Next() {
		var b bucket
		if err := rows.Scan(&b.id, &b.rem, &b.invoiceable); err != nil {
			rows.Close()
			return amount, false, false, err
		}
		buckets = append(buckets, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return amount, false, false, err
	}
	left := amount
	for _, b := range buckets {
		if left <= 0 {
			break
		}
		take := minInt64(b.rem, left)
		if _, err := tx.Exec(ctx, `UPDATE credit_grants SET remaining_micros = remaining_micros - $2 WHERE id=$1`, b.id, take); err != nil {
			return left, usedGift, usedPurchased, err
		}
		left -= take
		if b.invoiceable {
			usedPurchased = true
		} else {
			usedGift = true
		}
	}
	return left, usedGift, usedPurchased, nil
}

func (p *PostgresRepository) DebitUsageAtomic(ctx context.Context, in DebitRequest) (DebitResult, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return DebitResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO tenant_billing_accounts (tenant_id) VALUES ($1) ON CONFLICT (tenant_id) DO NOTHING`, in.TenantID); err != nil {
		return DebitResult{}, err
	}
	if in.RequestID != "" {
		var existingLedger, existingPool string
		err := tx.QueryRow(ctx, `SELECT ledger_entry_id, grant_pool FROM billing_usage_events WHERE request_id=$1`, in.RequestID).Scan(&existingLedger, &existingPool)
		if err == nil {
			bal, _ := sumAvailableTx(ctx, tx, in.TenantID, in.Now)
			return DebitResult{LedgerEntryID: existingLedger, BalanceAfterMicros: bal, GrantPool: existingPool, IdempotentReplay: true}, nil
		}
	}
	pool := "exempt"
	var ledgerID string
	if in.ChargeBalance && in.RetailCostMicros > 0 {
		left, usedGift, usedPurchased, err := deductBucketsTx(ctx, tx, in.TenantID, in.RetailCostMicros, in.Now)
		if err != nil {
			return DebitResult{}, err
		}
		if left > 0 {
			if _, err := tx.Exec(ctx, `UPDATE tenant_billing_accounts SET overdraft_micros = overdraft_micros + $2, updated_at=$3 WHERE tenant_id=$1`, in.TenantID, left, in.Now); err != nil {
				return DebitResult{}, err
			}
			pool = "credit_overdraft"
		} else if usedGift && usedPurchased {
			pool = "mixed"
		} else if usedGift {
			pool = "gift"
		} else {
			pool = "purchased"
		}
		balAfter, err := sumAvailableTx(ctx, tx, in.TenantID, in.Now)
		if err != nil {
			return DebitResult{}, err
		}
		ledgerID, _ = crypto.GeneratePrefixedToken("ldg_", 8)
		if _, err := tx.Exec(ctx, `
			INSERT INTO ledger_entries (id, tenant_id, request_id, grant_id, order_id, ref_ledger_id, entry_type, delta_micros, balance_after_micros, actor, reason, created_at)
			VALUES ($1,$2,$3,'','','',$4,$5,$6,$7,$8,$9)`,
			ledgerID, in.TenantID, in.RequestID, LedgerTypeConsume, -in.RetailCostMicros, balAfter, in.ActorName, "scene:"+in.SceneCode, in.Now); err != nil {
			return DebitResult{}, err
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO billing_usage_events (request_id, tenant_id, scene_code, fde_user_id, actor_name, pack_id, client_app, prompt_tokens, completion_tokens, total_tokens, cost_cny_micros, retail_cost_micros, fx_rate_snapshot_micros, grant_pool, ledger_entry_id, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		in.RequestID, in.TenantID, in.SceneCode, in.FDEUserID, in.ActorName, in.PackID, in.ClientApp,
		in.PromptTokens, in.CompletionTokens, in.TotalTokens, in.CostCNYMicros, in.RetailCostMicros,
		in.FxRateSnapshotMicros, pool, ledgerID, in.Now); err != nil {
		return DebitResult{}, err
	}
	balAfter, err := sumAvailableTx(ctx, tx, in.TenantID, in.Now)
	if err != nil {
		return DebitResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return DebitResult{}, err
	}
	return DebitResult{LedgerEntryID: ledgerID, BalanceAfterMicros: balAfter, GrantPool: pool}, nil
}

func (p *PostgresRepository) CreateOrder(ctx context.Context, ord BillingOrder) (BillingOrder, error) {
	if ord.IdempotencyKey != "" {
		var existing BillingOrder
		err := p.pool.QueryRow(ctx, `
			SELECT order_id, tenant_id, package_id, package_title, amount_fen, grant_micros, bonus_micros, valid_days,
			       status, transfer_voucher, transfer_note, invoice_title, created_by, reviewed_by, reviewed_at, reject_reason, idempotency_key, created_at, updated_at
			FROM billing_orders WHERE tenant_id=$1 AND idempotency_key=$2`, ord.TenantID, ord.IdempotencyKey).
			Scan(&existing.OrderID, &existing.TenantID, &existing.PackageID, &existing.PackageTitle, &existing.AmountFen,
				&existing.GrantMicros, &existing.BonusMicros, &existing.ValidDays, &existing.Status, &existing.TransferVoucher,
				&existing.TransferNote, &existing.InvoiceTitle, &existing.CreatedBy, &existing.ReviewedBy, &existing.ReviewedAt,
				&existing.RejectReason, &existing.IdempotencyKey, &existing.CreatedAt, &existing.UpdatedAt)
		if err == nil {
			return existing, nil
		}
	}
	_, err := p.pool.Exec(ctx, `
		INSERT INTO billing_orders (order_id, tenant_id, package_id, package_title, amount_fen, grant_micros, bonus_micros, valid_days, status, transfer_voucher, transfer_note, invoice_title, created_by, idempotency_key, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		ord.OrderID, ord.TenantID, ord.PackageID, ord.PackageTitle, ord.AmountFen, ord.GrantMicros, ord.BonusMicros,
		ord.ValidDays, ord.Status, ord.TransferVoucher, ord.TransferNote, ord.InvoiceTitle, ord.CreatedBy,
		ord.IdempotencyKey, ord.CreatedAt, ord.UpdatedAt)
	return ord, err
}

func (p *PostgresRepository) ListOrders(ctx context.Context, tenantID, status string) ([]BillingOrder, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT order_id, tenant_id, package_id, package_title, amount_fen, grant_micros, bonus_micros, valid_days,
		       status, transfer_voucher, transfer_note, invoice_title, created_by, reviewed_by, reviewed_at, reject_reason, idempotency_key, created_at, updated_at
		FROM billing_orders
		WHERE ($1 = '' OR tenant_id=$1) AND ($2 = '' OR status=$2)
		ORDER BY created_at DESC LIMIT 200`, tenantID, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BillingOrder
	for rows.Next() {
		var o BillingOrder
		if err := rows.Scan(&o.OrderID, &o.TenantID, &o.PackageID, &o.PackageTitle, &o.AmountFen, &o.GrantMicros,
			&o.BonusMicros, &o.ValidDays, &o.Status, &o.TransferVoucher, &o.TransferNote, &o.InvoiceTitle,
			&o.CreatedBy, &o.ReviewedBy, &o.ReviewedAt, &o.RejectReason, &o.IdempotencyKey, &o.CreatedAt, &o.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (p *PostgresRepository) ApproveOrderAtomic(ctx context.Context, orderID, reviewer string, now time.Time) (BillingOrder, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return BillingOrder{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var o BillingOrder
	err = tx.QueryRow(ctx, `
		SELECT order_id, tenant_id, package_id, package_title, amount_fen, grant_micros, bonus_micros, valid_days,
		       status, transfer_voucher, transfer_note, invoice_title, created_by, reviewed_by, reviewed_at, reject_reason, idempotency_key, created_at, updated_at
		FROM billing_orders WHERE order_id=$1 FOR UPDATE`, orderID).
		Scan(&o.OrderID, &o.TenantID, &o.PackageID, &o.PackageTitle, &o.AmountFen, &o.GrantMicros, &o.BonusMicros,
			&o.ValidDays, &o.Status, &o.TransferVoucher, &o.TransferNote, &o.InvoiceTitle, &o.CreatedBy,
			&o.ReviewedBy, &o.ReviewedAt, &o.RejectReason, &o.IdempotencyKey, &o.CreatedAt, &o.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return BillingOrder{}, ErrNotFound
	}
	if err != nil {
		return BillingOrder{}, err
	}
	if o.Status == OrderStatusPaid {
		return o, nil
	}
	if o.Status != OrderStatusPendingReview {
		return BillingOrder{}, ErrInvalidState
	}
	if _, err := tx.Exec(ctx, `UPDATE billing_orders SET status=$2, reviewed_by=$3, reviewed_at=$4, updated_at=$4 WHERE order_id=$1`,
		orderID, OrderStatusPaid, reviewer, now); err != nil {
		return BillingOrder{}, err
	}
	var exp *time.Time
	if o.ValidDays > 0 {
		t := now.AddDate(0, 0, o.ValidDays)
		exp = &t
	}
	if _, _, err := addGrantTx(ctx, tx, GrantInput{
		TenantID: o.TenantID, Source: GrantSourcePackagePurchase, OrderID: o.OrderID,
		AmountMicros: o.GrantMicros, Priority: 100, Invoiceable: true, ExpiresAt: exp,
		Actor: reviewer, Reason: "订单对公到账确认：" + o.PackageTitle, RequestID: "order_grant:" + o.OrderID, Now: now,
	}); err != nil {
		return BillingOrder{}, err
	}
	if o.BonusMicros > 0 {
		bonusExp := now.AddDate(0, 0, 90)
		if _, _, err := addGrantTx(ctx, tx, GrantInput{
			TenantID: o.TenantID, Source: GrantSourcePackageBonus, OrderID: o.OrderID,
			AmountMicros: o.BonusMicros, Priority: 20, Invoiceable: false, ExpiresAt: &bonusExp,
			Actor: reviewer, Reason: "套餐附赠额度：" + o.PackageTitle, RequestID: "order_bonus:" + o.OrderID, Now: now,
		}); err != nil {
			return BillingOrder{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return BillingOrder{}, err
	}
	o.Status = OrderStatusPaid
	o.ReviewedBy = reviewer
	o.ReviewedAt = &now
	o.UpdatedAt = now
	return o, nil
}

func (p *PostgresRepository) RejectOrder(ctx context.Context, orderID, reviewer, reason string, now time.Time) (BillingOrder, error) {
	tag, err := p.pool.Exec(ctx, `UPDATE billing_orders SET status=$2, reviewed_by=$3, reviewed_at=$4, reject_reason=$5, updated_at=$4 WHERE order_id=$1 AND status=$6`,
		orderID, OrderStatusRejected, reviewer, now, reason, OrderStatusPendingReview)
	if err != nil {
		return BillingOrder{}, err
	}
	if tag.RowsAffected() == 0 {
		return BillingOrder{}, ErrInvalidState
	}
	orders, err := p.ListOrders(ctx, "", "")
	if err != nil {
		return BillingOrder{}, err
	}
	for _, o := range orders {
		if o.OrderID == orderID {
			return o, nil
		}
	}
	return BillingOrder{}, ErrNotFound
}
