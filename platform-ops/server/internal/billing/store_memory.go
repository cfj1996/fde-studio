package billing

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// MemoryRepository is a concurrency-safe in-memory Repository for unit tests and dev fallback.
type MemoryRepository struct {
	mu       sync.Mutex
	rules    map[string]RetailPricingRule
	packages map[string]BillingPackage
	accounts map[string]TenantBillingAccount
	grants   []CreditGrant
	orders   map[string]BillingOrder
	ledger   []LedgerEntry
	usage    []UsageEvent
	seq      int64
}

func NewMemoryRepository() *MemoryRepository {
	now := time.Now().UTC()
	r := &MemoryRepository{
		rules:    make(map[string]RetailPricingRule),
		packages: make(map[string]BillingPackage),
		accounts: make(map[string]TenantBillingAccount),
		orders:   make(map[string]BillingOrder),
	}
	for _, rule := range defaultRetailRules(now) {
		r.rules[rule.SceneCode] = rule
	}
	for _, pkg := range defaultBillingPackages(now) {
		r.packages[pkg.ID] = pkg
	}
	return r
}

func (m *MemoryRepository) nextID(prefix string) string {
	m.seq++
	return fmt.Sprintf("%s_%d", prefix, m.seq)
}

func (m *MemoryRepository) ListRetailPricingRules(_ context.Context) ([]RetailPricingRule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RetailPricingRule, 0, len(m.rules))
	for _, r := range m.rules {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SceneCode < out[j].SceneCode })
	return out, nil
}

func (m *MemoryRepository) UpsertRetailPricingRule(_ context.Context, rule RetailPricingRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rules[rule.SceneCode] = rule
	return nil
}

func (m *MemoryRepository) GetRetailPricingRule(_ context.Context, sceneCode string) (RetailPricingRule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.rules[sceneCode]; ok && r.Enabled {
		return r, nil
	}
	if def, ok := m.rules["default"]; ok {
		return def, nil
	}
	return RetailPricingRule{SceneCode: "default", BillingUnit: "token", MarkupBps: 13_000, Enabled: true}, nil
}

func (m *MemoryRepository) ListPackages(_ context.Context, activeOnly bool) ([]BillingPackage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []BillingPackage
	for _, p := range m.packages {
		if activeOnly && p.Status != "active" {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].PriceFen < out[j].PriceFen
	})
	return out, nil
}

func (m *MemoryRepository) GetPackage(_ context.Context, id string) (BillingPackage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.packages[id]
	if !ok {
		return BillingPackage{}, ErrNotFound
	}
	return p, nil
}

func (m *MemoryRepository) UpsertPackage(_ context.Context, pkg BillingPackage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.packages[pkg.ID] = pkg
	return nil
}

func (m *MemoryRepository) getOrInitLocked(tenantID string) TenantBillingAccount {
	acc, ok := m.accounts[tenantID]
	if !ok {
		acc = TenantBillingAccount{
			TenantID:    tenantID,
			BillingMode: BillingModeCommercial,
			UpdatedAt:   time.Now().UTC(),
		}
		m.accounts[tenantID] = acc
	}
	return acc
}

func (m *MemoryRepository) GetOrInitAccount(_ context.Context, tenantID string) (TenantBillingAccount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.getOrInitLocked(tenantID), nil
}

func (m *MemoryRepository) UpsertAccount(_ context.Context, acc TenantBillingAccount) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.accounts[acc.TenantID] = acc
	return nil
}

func (m *MemoryRepository) sumAvailableLocked(tenantID string, now time.Time) int64 {
	var sum int64
	for _, g := range m.grants {
		if g.TenantID == tenantID && g.RemainingMicros > 0 && (g.ExpiresAt == nil || g.ExpiresAt.After(now)) {
			sum += g.RemainingMicros
		}
	}
	return sum - m.accounts[tenantID].OverdraftMicros
}

func (m *MemoryRepository) AddGrantAndLedger(_ context.Context, in GrantInput) (CreditGrant, LedgerEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	acc := m.getOrInitLocked(in.TenantID)
	if in.MarkOnboarding && acc.OnboardingGiftGranted {
		for _, g := range m.grants {
			if g.TenantID == in.TenantID && g.Source == GrantSourceOnboardingGift {
				return g, LedgerEntry{}, nil
			}
		}
		return CreditGrant{}, LedgerEntry{}, nil
	}
	if in.RequestID != "" {
		for _, le := range m.ledger {
			if le.TenantID == in.TenantID && le.RequestID == in.RequestID {
				return CreditGrant{ID: le.GrantID, TenantID: in.TenantID}, le, nil
			}
		}
	}
	rem := in.AmountMicros
	// Recover overdraft first before adding to remaining grant balance.
	if acc.OverdraftMicros > 0 {
		if rem >= acc.OverdraftMicros {
			rem -= acc.OverdraftMicros
			acc.OverdraftMicros = 0
		} else {
			acc.OverdraftMicros -= rem
			rem = 0
		}
	}
	if in.MarkOnboarding {
		acc.OnboardingGiftGranted = true
	}
	acc.UpdatedAt = in.Now
	m.accounts[in.TenantID] = acc

	grant := CreditGrant{
		ID: m.nextID("grt"), TenantID: in.TenantID, Source: in.Source, OrderID: in.OrderID,
		InitialMicros: in.AmountMicros, RemainingMicros: rem, Priority: in.Priority,
		Invoiceable: in.Invoiceable, ExpiresAt: in.ExpiresAt, Note: in.Reason,
		CreatedBy: in.Actor, CreatedAt: in.Now,
	}
	m.grants = append(m.grants, grant)
	entryType := LedgerTypeGrant
	if in.Source == GrantSourcePackagePurchase {
		entryType = LedgerTypePurchase
	}
	le := LedgerEntry{
		ID: m.nextID("ldg"), TenantID: in.TenantID, RequestID: in.RequestID,
		GrantID: grant.ID, OrderID: in.OrderID, EntryType: entryType,
		DeltaMicros: in.AmountMicros, BalanceAfterMicros: m.sumAvailableLocked(in.TenantID, in.Now),
		Actor: in.Actor, Reason: in.Reason, CreatedAt: in.Now,
	}
	m.ledger = append(m.ledger, le)
	return grant, le, nil
}

func (m *MemoryRepository) ApplyAdjustment(_ context.Context, in AdjustInput) (LedgerEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	acc := m.getOrInitLocked(in.TenantID)
	if in.DeltaMicros > 0 {
		m.grants = append(m.grants, CreditGrant{
			ID: m.nextID("grt"), TenantID: in.TenantID, Source: GrantSourceAdjustment,
			InitialMicros: in.DeltaMicros, RemainingMicros: in.DeltaMicros, Priority: 50,
			Invoiceable: false, Note: in.Reason, CreatedBy: in.Actor, CreatedAt: in.Now,
		})
	} else if in.DeltaMicros < 0 {
		left := -in.DeltaMicros
		idxs := m.sortedDeductibleIndicesLocked(in.TenantID, in.Now)
		for _, idx := range idxs {
			if left <= 0 {
				break
			}
			take := minInt64(m.grants[idx].RemainingMicros, left)
			m.grants[idx].RemainingMicros -= take
			left -= take
		}
		if left > 0 {
			acc.OverdraftMicros += left
			m.accounts[in.TenantID] = acc
		}
	}
	le := LedgerEntry{
		ID: m.nextID("ldg"), TenantID: in.TenantID, RequestID: in.RequestID,
		RefLedgerID: in.RefLedgerID, EntryType: in.EntryType, DeltaMicros: in.DeltaMicros,
		BalanceAfterMicros: m.sumAvailableLocked(in.TenantID, in.Now),
		Actor: in.Actor, Reason: in.Reason, CreatedAt: in.Now,
	}
	m.ledger = append(m.ledger, le)
	return le, nil
}

func (m *MemoryRepository) sortedDeductibleIndicesLocked(tenantID string, now time.Time) []int {
	var idxs []int
	for i, g := range m.grants {
		if g.TenantID == tenantID && g.RemainingMicros > 0 && (g.ExpiresAt == nil || g.ExpiresAt.After(now)) {
			idxs = append(idxs, i)
		}
	}
	sort.Slice(idxs, func(a, b int) bool {
		ga, gb := m.grants[idxs[a]], m.grants[idxs[b]]
		if (ga.ExpiresAt != nil) != (gb.ExpiresAt != nil) {
			return ga.ExpiresAt != nil
		}
		if ga.ExpiresAt != nil && gb.ExpiresAt != nil && !ga.ExpiresAt.Equal(*gb.ExpiresAt) {
			return ga.ExpiresAt.Before(*gb.ExpiresAt)
		}
		if ga.Priority != gb.Priority {
			return ga.Priority < gb.Priority
		}
		return ga.ID < gb.ID
	})
	return idxs
}

func (m *MemoryRepository) DebitUsageAtomic(_ context.Context, in DebitRequest) (DebitResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ev := range m.usage {
		if ev.RequestID == in.RequestID && in.RequestID != "" {
			return DebitResult{
				LedgerEntryID:      ev.LedgerEntryID,
				BalanceAfterMicros: m.sumAvailableLocked(in.TenantID, in.Now),
				GrantPool:          ev.GrantPool,
				IdempotentReplay:   true,
			}, nil
		}
	}
	acc := m.getOrInitLocked(in.TenantID)
	pool := "exempt"
	var ledgerID string
	if in.ChargeBalance && in.RetailCostMicros > 0 {
		left := in.RetailCostMicros
		usedGift, usedPurchased := false, false
		for _, idx := range m.sortedDeductibleIndicesLocked(in.TenantID, in.Now) {
			if left <= 0 {
				break
			}
			take := minInt64(m.grants[idx].RemainingMicros, left)
			m.grants[idx].RemainingMicros -= take
			left -= take
			if m.grants[idx].Invoiceable {
				usedPurchased = true
			} else {
				usedGift = true
			}
		}
		if left > 0 {
			acc.OverdraftMicros += left
			acc.UpdatedAt = in.Now
			m.accounts[in.TenantID] = acc
			pool = "credit_overdraft"
		} else if usedGift && usedPurchased {
			pool = "mixed"
		} else if usedGift {
			pool = "gift"
		} else {
			pool = "purchased"
		}
		le := LedgerEntry{
			ID: m.nextID("ldg"), TenantID: in.TenantID, RequestID: in.RequestID,
			EntryType: LedgerTypeConsume, DeltaMicros: -in.RetailCostMicros,
			BalanceAfterMicros: m.sumAvailableLocked(in.TenantID, in.Now),
			Actor: in.ActorName, Reason: "scene:" + in.SceneCode, CreatedAt: in.Now,
		}
		m.ledger = append(m.ledger, le)
		ledgerID = le.ID
	}
	m.usage = append(m.usage, UsageEvent{
		RequestID: in.RequestID, TenantID: in.TenantID, SceneCode: in.SceneCode,
		FDEUserID: in.FDEUserID, ActorName: in.ActorName, PackID: in.PackID, ClientApp: in.ClientApp,
		PromptTokens: in.PromptTokens, CompletionTokens: in.CompletionTokens, TotalTokens: in.TotalTokens,
		CostCNYMicros: in.CostCNYMicros, RetailCostMicros: in.RetailCostMicros,
		FxRateSnapshotMicros: in.FxRateSnapshotMicros, GrantPool: pool,
		LedgerEntryID: ledgerID, CreatedAt: in.Now,
	})
	return DebitResult{
		LedgerEntryID:      ledgerID,
		BalanceAfterMicros: m.sumAvailableLocked(in.TenantID, in.Now),
		GrantPool:          pool,
	}, nil
}

func (m *MemoryRepository) CreateOrder(_ context.Context, ord BillingOrder) (BillingOrder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ord.IdempotencyKey != "" {
		for _, existing := range m.orders {
			if existing.TenantID == ord.TenantID && existing.IdempotencyKey == ord.IdempotencyKey {
				return existing, nil
			}
		}
	}
	m.orders[ord.OrderID] = ord
	return ord, nil
}

func (m *MemoryRepository) ListOrders(_ context.Context, tenantID, status string) ([]BillingOrder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []BillingOrder
	for _, o := range m.orders {
		if tenantID != "" && o.TenantID != tenantID {
			continue
		}
		if status != "" && o.Status != status {
			continue
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}
