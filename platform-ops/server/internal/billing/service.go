package billing

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/pricing"
)

func defaultRetailRules(now time.Time) []RetailPricingRule {
	return []RetailPricingRule{
		{SceneCode: "studio_map_plan", Title: "Studio 全能规划与建模", BillingUnit: "token", InputMicrosPer1M: 12_000_000, OutputMicrosPer1M: 36_000_000, MarkupBps: 13_000, Enabled: true, UpdatedBy: "system", UpdatedAt: now},
		{SceneCode: "studio_edge_verify", Title: "Studio 代码边复核", BillingUnit: "token", InputMicrosPer1M: 4_000_000, OutputMicrosPer1M: 12_000_000, MarkupBps: 13_000, Enabled: true, UpdatedBy: "system", UpdatedAt: now},
		{SceneCode: "studio_vision_extract", Title: "Studio 原型与架构图解析", BillingUnit: "token", InputMicrosPer1M: 8_000_000, OutputMicrosPer1M: 24_000_000, MarkupBps: 13_000, Enabled: true, UpdatedBy: "system", UpdatedAt: now},
		{SceneCode: "agent_reasoning", Title: "Agent 业务推理", BillingUnit: "token", InputMicrosPer1M: 10_000_000, OutputMicrosPer1M: 30_000_000, MarkupBps: 13_000, Enabled: true, UpdatedBy: "system", UpdatedAt: now},
		{SceneCode: "default", Title: "默认模型调用场景", BillingUnit: "token", InputMicrosPer1M: 8_000_000, OutputMicrosPer1M: 24_000_000, MarkupBps: 13_000, Enabled: true, UpdatedBy: "system", UpdatedAt: now},
	}
}

func defaultBillingPackages(now time.Time) []BillingPackage {
	return []BillingPackage{
		{ID: "pkg_starter_99", Code: "starter-99", Title: "入门体验包", Description: "适合小团队快速试用：¥99 实充 + ¥10 赠金", PriceFen: 9900, GrantMicros: 99_000_000, BonusMicros: 10_000_000, ValidDays: 365, Status: "active", SortOrder: 10, UpdatedAt: now},
		{ID: "pkg_pro_499", Code: "pro-499", Title: "团队标准包", Description: "推荐成长团队：¥499 实充 + ¥80 赠金（永不过期本金）", PriceFen: 49900, GrantMicros: 499_000_000, BonusMicros: 80_000_000, ValidDays: 0, Status: "active", SortOrder: 20, UpdatedAt: now},
		{ID: "pkg_enterprise_1999", Code: "enterprise-1999", Title: "企业尊享包", Description: "高频业务首选：¥1999 实充 + ¥400 赠金，支持对公开票", PriceFen: 199900, GrantMicros: 1_999_000_000, BonusMicros: 400_000_000, ValidDays: 0, Status: "active", SortOrder: 30, UpdatedAt: now},
	}
}

// Service orchestrates commercial pricing, credit grants, corporate orders, and immutable ledger debits.
type Service struct {
	repo                  Repository
	now                   func() time.Time
	onboardingGiftMicros  int64
	onboardingGiftDays    int
}

func NewService(repo Repository) *Service {
	return &Service{
		repo:                 repo,
		now:                  time.Now,
		onboardingGiftMicros: DefaultOnboardingGiftMicros,
		onboardingGiftDays:   DefaultOnboardingGiftDays,
	}
}

func (s *Service) WithNow(fn func() time.Time) *Service {
	if fn != nil {
		s.now = fn
	}
	return s
}

func (s *Service) Repo() Repository { return s.repo }

// EnsureOnboardingGift grants the one-time onboarding trial credit (default ¥50 / 30 days) idempotently.
func (s *Service) EnsureOnboardingGift(ctx context.Context, tenantID, actor string) (CreditGrant, error) {
	if strings.TrimSpace(tenantID) == "" || s.onboardingGiftMicros <= 0 {
		return CreditGrant{}, nil
	}
	now := s.now().UTC()
	exp := now.AddDate(0, 0, s.onboardingGiftDays)
	grant, _, err := s.repo.AddGrantAndLedger(ctx, GrantInput{
		TenantID: tenantID, Source: GrantSourceOnboardingGift,
		AmountMicros: s.onboardingGiftMicros, Priority: 10, Invoiceable: false,
		ExpiresAt: &exp, Actor: actor, Reason: "新企业开通自动赠送体验金",
		RequestID: "onboarding_gift:" + tenantID, MarkOnboarding: true, Now: now,
	})
	return grant, err
}

// CheckCanConsume verifies balance, temporary credit line, and optional actor daily limit BEFORE upstream call.
func (s *Service) CheckCanConsume(ctx context.Context, tenantID, keyMode, actorID string) error {
	if strings.EqualFold(strings.TrimSpace(keyMode), "byo_key") {
		return nil
	}
	acc, err := s.repo.GetOrInitAccount(ctx, tenantID)
	if err != nil {
		return err
	}
	if acc.BillingMode == BillingModeInternal || acc.BillingMode == BillingModeTest {
		return nil
	}
	now := s.now().UTC()
	grants, err := s.repo.ListActiveGrants(ctx, tenantID, now)
	if err != nil {
		return err
	}
	var avail int64
	for _, g := range grants {
		avail += g.RemainingMicros
	}
	effectiveCredit := int64(0)
	if acc.CreditLimitMicros > 0 && (acc.CreditExpiresAt == nil || acc.CreditExpiresAt.After(now)) {
		effectiveCredit = acc.CreditLimitMicros
	}
	netSpendable := avail - acc.OverdraftMicros + effectiveCredit
	if netSpendable <= 0 {
		return ErrInsufficientBalance
	}
	if acc.ActorDailyLimitMicros > 0 && strings.TrimSpace(actorID) != "" {
		dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		spent, err := s.repo.SumActorDailyRetailMicros(ctx, tenantID, actorID, dayStart)
		if err != nil {
			return err
		}
		if spent >= acc.ActorDailyLimitMicros {
			return ErrActorQuotaExceeded
		}
	}
	return nil
}

// CalculateRetailCharge resolves the scene's retail pricing rule and computes integer micro-CNY charge.
func (s *Service) CalculateRetailCharge(ctx context.Context, sceneCode string, costCNYMicros int64, usage pricing.NormalizedUsage) (int64, error) {
	rule, err := s.repo.GetRetailPricingRule(ctx, strings.TrimSpace(sceneCode))
	if err != nil {
		return 0, err
	}
	return pricing.CalculateRetailMicros(pricing.RetailPriceRule{
		SceneCode: rule.SceneCode, BillingUnit: rule.BillingUnit,
		InputMicrosPer1M: rule.InputMicrosPer1M, OutputMicrosPer1M: rule.OutputMicrosPer1M,
		UnitMicros: rule.UnitMicros, MarkupBps: rule.MarkupBps,
	}, costCNYMicros, usage), nil
}

// RecordAndDebitUsage meters usage and atomically debits credits (exempting byo_key / internal / test modes).
func (s *Service) RecordAndDebitUsage(ctx context.Context, keyMode string, req DebitRequest) (DebitResult, error) {
	if req.Now.IsZero() {
		req.Now = s.now().UTC()
	}
	if req.RequestID == "" {
		req.RequestID, _ = crypto.GeneratePrefixedToken("req_", 8)
	}
	acc, err := s.repo.GetOrInitAccount(ctx, req.TenantID)
	if err != nil {
		return DebitResult{}, err
	}
	req.ChargeBalance = !strings.EqualFold(keyMode, "byo_key") && acc.BillingMode == BillingModeCommercial
	return s.repo.DebitUsageAtomic(ctx, req)
}

func (s *Service) GrantManualCredits(ctx context.Context, tenantID string, amountMicros int64, validDays int, actor, reason string) (CreditGrant, LedgerEntry, error) {
	if strings.TrimSpace(tenantID) == "" || amountMicros <= 0 || strings.TrimSpace(reason) == "" {
		return CreditGrant{}, LedgerEntry{}, ErrInvalidInput
	}
	now := s.now().UTC()
	var exp *time.Time
	if validDays > 0 {
		t := now.AddDate(0, 0, validDays)
		exp = &t
	}
	return s.repo.AddGrantAndLedger(ctx, GrantInput{
		TenantID: tenantID, Source: GrantSourceManualGift, AmountMicros: amountMicros,
		Priority: 20, Invoiceable: false, ExpiresAt: exp, Actor: actor, Reason: reason, Now: now,
	})
}

func (s *Service) AdjustTenantBalance(ctx context.Context, tenantID, entryType string, deltaMicros int64, refLedgerID, actor, reason string) (LedgerEntry, error) {
	if strings.TrimSpace(tenantID) == "" || deltaMicros == 0 || strings.TrimSpace(reason) == "" {
		return LedgerEntry{}, ErrInvalidInput
	}
	if entryType != LedgerTypeRefund && entryType != LedgerTypeAdjustment {
		return LedgerEntry{}, ErrInvalidInput
	}
	return s.repo.ApplyAdjustment(ctx, AdjustInput{
		TenantID: tenantID, EntryType: entryType, DeltaMicros: deltaMicros,
		RefLedgerID: refLedgerID, Actor: actor, Reason: reason, Now: s.now().UTC(),
	})
}

func (s *Service) UpdateTenantAccountControl(ctx context.Context, tenantID, billingMode string, creditLimitMicros int64, creditExpiresAt *time.Time, dailyAlertMicros, actorDailyLimitMicros int64) (TenantBillingAccount, error) {
	acc, err := s.repo.GetOrInitAccount(ctx, tenantID)
	if err != nil {
		return TenantBillingAccount{}, err
	}
	if billingMode != "" {
		if billingMode != BillingModeCommercial && billingMode != BillingModeInternal && billingMode != BillingModeTest {
			return TenantBillingAccount{}, ErrInvalidInput
		}
		acc.BillingMode = billingMode
	}
	if creditLimitMicros >= 0 {
		acc.CreditLimitMicros = creditLimitMicros
		acc.CreditExpiresAt = creditExpiresAt
	}
	if dailyAlertMicros >= 0 {
		acc.DailyAlertMicros = dailyAlertMicros
	}
	if actorDailyLimitMicros >= 0 {
		acc.ActorDailyLimitMicros = actorDailyLimitMicros
	}
	acc.UpdatedAt = s.now().UTC()
	if err := s.repo.UpsertAccount(ctx, acc); err != nil {
		return TenantBillingAccount{}, err
	}
	return acc, nil
}

// CreateCorporateOrder creates a pending_review order priced strictly by Ops SKU (never trusts client price).
func (s *Service) CreateCorporateOrder(ctx context.Context, tenantID, packageID, transferVoucher, transferNote, invoiceTitle, actor, idempotencyKey string) (BillingOrder, error) {
	pkg, err := s.repo.GetPackage(ctx, strings.TrimSpace(packageID))
	if err != nil {
		return BillingOrder{}, err
	}
	if pkg.Status != "active" {
		return BillingOrder{}, fmt.Errorf("%w: package is not active", ErrInvalidInput)
	}
	now := s.now().UTC()
	oid, _ := crypto.GeneratePrefixedToken("ord_", 8)
	return s.repo.CreateOrder(ctx, BillingOrder{
		OrderID: oid, TenantID: tenantID, PackageID: pkg.ID, PackageTitle: pkg.Title,
		AmountFen: pkg.PriceFen, GrantMicros: pkg.GrantMicros, BonusMicros: pkg.BonusMicros,
		ValidDays: pkg.ValidDays, Status: OrderStatusPendingReview,
		TransferVoucher: strings.TrimSpace(transferVoucher), TransferNote: strings.TrimSpace(transferNote),
		InvoiceTitle: strings.TrimSpace(invoiceTitle), CreatedBy: actor,
		IdempotencyKey: strings.TrimSpace(idempotencyKey), CreatedAt: now, UpdatedAt: now,
	})
}

func (s *Service) ApproveOrder(ctx context.Context, orderID, reviewer string) (BillingOrder, error) {
	return s.repo.ApproveOrderAtomic(ctx, orderID, reviewer, s.now().UTC())
}

func (s *Service) RejectOrder(ctx context.Context, orderID, reviewer, reason string) (BillingOrder, error) {
	if strings.TrimSpace(reason) == "" {
		return BillingOrder{}, ErrInvalidInput
	}
	return s.repo.RejectOrder(ctx, orderID, reviewer, reason, s.now().UTC())
}

func (s *Service) GetTenantBalanceSummary(ctx context.Context, tenantID string) (TenantBalanceSummary, error) {
	now := s.now().UTC()
	acc, err := s.repo.GetOrInitAccount(ctx, tenantID)
	if err != nil {
		return TenantBalanceSummary{}, err
	}
	grants, err := s.repo.ListActiveGrants(ctx, tenantID, now)
	if err != nil {
		return TenantBalanceSummary{}, err
	}
	var purchased, gift, expiringSoon int64
	soonCutoff := now.AddDate(0, 0, 7)
	for _, g := range grants {
		if g.Invoiceable {
			purchased += g.RemainingMicros
		} else {
			gift += g.RemainingMicros
		}
		if g.ExpiresAt != nil && !g.ExpiresAt.After(soonCutoff) {
			expiringSoon += g.RemainingMicros
		}
	}
	totalAvail := purchased + gift - acc.OverdraftMicros
	if totalAvail < 0 {
		totalAvail = 0
	}
	return TenantBalanceSummary{
		TenantID: tenantID, BillingMode: acc.BillingMode,
		PurchasedMicros: purchased, GiftMicros: gift, ExpiringSoonMicros: expiringSoon,
		TotalAvailableMicros: totalAvail, OverdraftMicros: acc.OverdraftMicros,
		CreditLimitMicros: acc.CreditLimitMicros, CreditExpiresAt: acc.CreditExpiresAt,
		DailyAlertMicros: acc.DailyAlertMicros, ActorDailyLimitMicros: acc.ActorDailyLimitMicros,
		ActiveGrants: grants,
	}, nil
}

func (s *Service) GetTenantUsageAnalytics(ctx context.Context, tenantID string, days int) (TenantUsageAnalytics, error) {
	if days <= 0 || days > 90 {
		days = 30
	}
	since := s.now().UTC().AddDate(0, 0, -days)
	events, err := s.repo.ListUsageEvents(ctx, tenantID, since, 500)
	if err != nil {
		return TenantUsageAnalytics{}, err
	}
	byDay, byScene, byActor, byPack := map[string]*DimensionUsageStat{}, map[string]*DimensionUsageStat{}, map[string]*DimensionUsageStat{}, map[string]*DimensionUsageStat{}
	res := TenantUsageAnalytics{Days: days}
	for _, ev := range events {
		res.TotalRequests++
		res.TotalTokens += ev.TotalTokens
		res.TotalRetailMicros += ev.RetailCostMicros
		addDim(byDay, ev.CreatedAt.UTC().Format("2006-01-02"), ev.CreatedAt.UTC().Format("2006-01-02"), ev)
		addDim(byScene, ev.SceneCode, ev.SceneCode, ev)
		actorKey := ev.FDEUserID
		if actorKey == "" {
			actorKey = "system"
		}
		actorLabel := ev.ActorName
		if actorLabel == "" {
			actorLabel = actorKey
		}
		addDim(byActor, actorKey, actorLabel, ev)
		packKey := ev.PackID
		if packKey == "" {
			packKey = "workbench"
		}
		addDim(byPack, packKey, packKey, ev)
		if len(res.RecentEvents) < 50 {
			res.RecentEvents = append(res.RecentEvents, CustomerUsageEvent{
				RequestID: ev.RequestID, SceneCode: ev.SceneCode, FDEUserID: ev.FDEUserID,
				ActorName: ev.ActorName, PackID: ev.PackID, ClientApp: ev.ClientApp,
				PromptTokens: ev.PromptTokens, CompletionTokens: ev.CompletionTokens,
				TotalTokens: ev.TotalTokens, RetailCostMicros: ev.RetailCostMicros,
				GrantPool: ev.GrantPool, CreatedAt: ev.CreatedAt,
			})
		}
	}
	res.ByDay = sortedDims(byDay, true)
	res.ByScene = sortedDims(byScene, false)
	res.ByActor = sortedDims(byActor, false)
	res.ByPack = sortedDims(byPack, false)
	return res, nil
}

func (s *Service) GetOpsProfitSummary(ctx context.Context, tenantIDs []string, days int) ([]OpsTenantProfitRow, error) {
	if days <= 0 {
		days = 30
	}
	since := s.now().UTC().AddDate(0, 0, -days)
	seen := make(map[string]bool, len(tenantIDs))
	allIDs := append([]string(nil), tenantIDs...)
	for _, id := range allIDs {
		seen[id] = true
	}
	if extra, err := s.repo.ListAllAccountIDs(ctx); err == nil {
		for _, id := range extra {
			if !seen[id] {
				allIDs = append(allIDs, id)
				seen[id] = true
			}
		}
	}
	rows := make([]OpsTenantProfitRow, 0, len(allIDs))
	for _, tid := range allIDs {
		bal, err := s.GetTenantBalanceSummary(ctx, tid)
		if err != nil {
			return nil, err
		}
		evs, err := s.repo.ListUsageEvents(ctx, tid, since, 2000)
		if err != nil {
			return nil, err
		}
		var reqs, toks, cost, rev int64
		for _, ev := range evs {
			reqs++
			toks += ev.TotalTokens
			if bal.BillingMode == BillingModeCommercial && ev.GrantPool != "exempt" {
				cost += ev.CostCNYMicros
				rev += ev.RetailCostMicros
			}
		}
		rows = append(rows, OpsTenantProfitRow{
			TenantID: tid, BillingMode: bal.BillingMode,
			TotalAvailableMicros: bal.TotalAvailableMicros, GiftMicros: bal.GiftMicros,
			PurchasedMicros: bal.PurchasedMicros, OverdraftMicros: bal.OverdraftMicros,
			CreditLimitMicros: bal.CreditLimitMicros, TotalRequests: reqs, TotalTokens: toks,
			CostCNYMicros: cost, RetailRevenueMicros: rev, GrossProfitMicros: rev - cost,
		})
	}
	return rows, nil
}

func addDim(m map[string]*DimensionUsageStat, key, label string, ev UsageEvent) {
	st, ok := m[key]
	if !ok {
		st = &DimensionUsageStat{Key: key, Label: label}
		m[key] = st
	}
	st.Requests++
	st.TotalTokens += ev.TotalTokens
	st.RetailCostMicros += ev.RetailCostMicros
}

func sortedDims(m map[string]*DimensionUsageStat, byKeyAsc bool) []DimensionUsageStat {
	out := make([]DimensionUsageStat, 0, len(m))
	for _, v := range m {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		if byKeyAsc {
			return out[i].Key < out[j].Key
		}
		if out[i].RetailCostMicros != out[j].RetailCostMicros {
			return out[i].RetailCostMicros > out[j].RetailCostMicros
		}
		return out[i].Key < out[j].Key
	})
	return out
}
