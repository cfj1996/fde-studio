package billing

import (
	"context"
	"time"
)

type DebitRequest struct {
	TenantID             string
	RequestID            string
	SceneCode            string
	FDEUserID            string
	ActorName            string
	PackID               string
	ClientApp            string
	PromptTokens         int64
	CompletionTokens     int64
	TotalTokens          int64
	CostCNYMicros        int64
	RetailCostMicros     int64
	FxRateSnapshotMicros int64
	ChargeBalance        bool // false for byo_key / internal / test exempt modes
	Now                  time.Time
}

type DebitResult struct {
	LedgerEntryID      string
	BalanceAfterMicros int64
	GrantPool          string
	IdempotentReplay   bool
}

type GrantInput struct {
	TenantID        string
	Source          string
	OrderID         string
	AmountMicros    int64
	Priority        int
	Invoiceable     bool
	ExpiresAt       *time.Time
	Actor           string
	Reason          string
	RequestID       string
	MarkOnboarding  bool
	Now             time.Time
}

type AdjustInput struct {
	TenantID    string
	EntryType   string // "refund" | "adjustment"
	DeltaMicros int64  // positive = credit, negative = debit
	RefLedgerID string
	Actor       string
	Reason      string
	RequestID   string
	Now         time.Time
}

// Repository defines transactional persistence for the Ops commercial billing ledger.
type Repository interface {
	ListRetailPricingRules(ctx context.Context) ([]RetailPricingRule, error)
	UpsertRetailPricingRule(ctx context.Context, rule RetailPricingRule) error
	GetRetailPricingRule(ctx context.Context, sceneCode string) (RetailPricingRule, error)

	ListPackages(ctx context.Context, activeOnly bool) ([]BillingPackage, error)
	GetPackage(ctx context.Context, id string) (BillingPackage, error)
	UpsertPackage(ctx context.Context, pkg BillingPackage) error

	GetOrInitAccount(ctx context.Context, tenantID string) (TenantBillingAccount, error)
	UpsertAccount(ctx context.Context, acc TenantBillingAccount) error

	AddGrantAndLedger(ctx context.Context, in GrantInput) (CreditGrant, LedgerEntry, error)
	ApplyAdjustment(ctx context.Context, in AdjustInput) (LedgerEntry, error)
	DebitUsageAtomic(ctx context.Context, in DebitRequest) (DebitResult, error)

	CreateOrder(ctx context.Context, ord BillingOrder) (BillingOrder, error)
	ListOrders(ctx context.Context, tenantID, status string) ([]BillingOrder, error)
	ApproveOrderAtomic(ctx context.Context, orderID, reviewer string, now time.Time) (BillingOrder, error)
	RejectOrder(ctx context.Context, orderID, reviewer, reason string, now time.Time) (BillingOrder, error)

	ListActiveGrants(ctx context.Context, tenantID string, now time.Time) ([]CreditGrant, error)
	ListLedgerEntries(ctx context.Context, tenantID string, limit int) ([]LedgerEntry, error)
	ListUsageEvents(ctx context.Context, tenantID string, since time.Time, limit int) ([]UsageEvent, error)
	SumActorDailyRetailMicros(ctx context.Context, tenantID, actorID string, dayStart time.Time) (int64, error)
	ListAllAccountIDs(ctx context.Context) ([]string, error)
}
