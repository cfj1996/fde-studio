package billing

import (
	"context"
	"sort"
	"time"
)

func (m *MemoryRepository) ApproveOrderAtomic(ctx context.Context, orderID, reviewer string, now time.Time) (BillingOrder, error) {
	m.mu.Lock()
	ord, ok := m.orders[orderID]
	if !ok {
		m.mu.Unlock()
		return BillingOrder{}, ErrNotFound
	}
	if ord.Status == OrderStatusPaid {
		m.mu.Unlock()
		return ord, nil
	}
	if ord.Status != OrderStatusPendingReview {
		m.mu.Unlock()
		return BillingOrder{}, ErrInvalidState
	}
	ord.Status = OrderStatusPaid
	ord.ReviewedBy = reviewer
	ord.ReviewedAt = &now
	ord.UpdatedAt = now
	m.orders[orderID] = ord
	m.mu.Unlock()

	var exp *time.Time
	if ord.ValidDays > 0 {
		t := now.AddDate(0, 0, ord.ValidDays)
		exp = &t
	}
	if _, _, err := m.AddGrantAndLedger(ctx, GrantInput{
		TenantID: ord.TenantID, Source: GrantSourcePackagePurchase, OrderID: ord.OrderID,
		AmountMicros: ord.GrantMicros, Priority: 100, Invoiceable: true, ExpiresAt: exp,
		Actor: reviewer, Reason: "订单对公到账确认：" + ord.PackageTitle, RequestID: "order_grant:" + ord.OrderID, Now: now,
	}); err != nil {
		return BillingOrder{}, err
	}
	if ord.BonusMicros > 0 {
		bonusExp := now.AddDate(0, 0, 90)
		if _, _, err := m.AddGrantAndLedger(ctx, GrantInput{
			TenantID: ord.TenantID, Source: GrantSourcePackageBonus, OrderID: ord.OrderID,
			AmountMicros: ord.BonusMicros, Priority: 20, Invoiceable: false, ExpiresAt: &bonusExp,
			Actor: reviewer, Reason: "套餐附赠额度：" + ord.PackageTitle, RequestID: "order_bonus:" + ord.OrderID, Now: now,
		}); err != nil {
			return BillingOrder{}, err
		}
	}
	return ord, nil
}

func (m *MemoryRepository) RejectOrder(_ context.Context, orderID, reviewer, reason string, now time.Time) (BillingOrder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ord, ok := m.orders[orderID]
	if !ok {
		return BillingOrder{}, ErrNotFound
	}
	if ord.Status != OrderStatusPendingReview {
		return BillingOrder{}, ErrInvalidState
	}
	ord.Status = OrderStatusRejected
	ord.ReviewedBy = reviewer
	ord.ReviewedAt = &now
	ord.RejectReason = reason
	ord.UpdatedAt = now
	m.orders[orderID] = ord
	return ord, nil
}

func (m *MemoryRepository) ListActiveGrants(_ context.Context, tenantID string, now time.Time) ([]CreditGrant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []CreditGrant
	for _, idx := range m.sortedDeductibleIndicesLocked(tenantID, now) {
		out = append(out, m.grants[idx])
	}
	return out, nil
}

func (m *MemoryRepository) ListLedgerEntries(_ context.Context, tenantID string, limit int) ([]LedgerEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []LedgerEntry
	for i := len(m.ledger) - 1; i >= 0; i-- {
		if tenantID != "" && m.ledger[i].TenantID != tenantID {
			continue
		}
		out = append(out, m.ledger[i])
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *MemoryRepository) ListUsageEvents(_ context.Context, tenantID string, since time.Time, limit int) ([]UsageEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []UsageEvent
	for i := len(m.usage) - 1; i >= 0; i-- {
		ev := m.usage[i]
		if tenantID != "" && ev.TenantID != tenantID {
			continue
		}
		if !since.IsZero() && ev.CreatedAt.Before(since) {
			continue
		}
		out = append(out, ev)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *MemoryRepository) SumActorDailyRetailMicros(_ context.Context, tenantID, actorID string, dayStart time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var sum int64
	for _, ev := range m.usage {
		if ev.TenantID == tenantID && ev.FDEUserID == actorID && !ev.CreatedAt.Before(dayStart) {
			sum += ev.RetailCostMicros
		}
	}
	return sum, nil
}

func (m *MemoryRepository) ListAllAccountIDs(_ context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.accounts))
	for id := range m.accounts {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
