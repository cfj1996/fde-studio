package billing

import (
	_ "embed"
	"errors"
	"time"
)

//go:embed schema.sql
var SchemaSQL string

const (
	MicrosPerCNY int64 = 1_000_000
	FenPerCNY    int64 = 100

	DefaultOnboardingGiftMicros int64 = 50 * MicrosPerCNY // ¥50.00 onboarding trial gift
	DefaultOnboardingGiftDays         = 30

	BillingModeCommercial = "commercial"
	BillingModeInternal   = "internal"
	BillingModeTest       = "test"

	GrantSourceOnboardingGift  = "onboarding_gift"
	GrantSourceManualGift      = "manual_gift"
	GrantSourcePackagePurchase = "package_purchase"
	GrantSourcePackageBonus    = "package_bonus"
	GrantSourceAdjustment      = "adjustment"

	OrderStatusPendingReview = "pending_review"
	OrderStatusPaid          = "paid"
	OrderStatusRejected      = "rejected"
	OrderStatusCancelled     = "cancelled"

	LedgerTypeGrant      = "grant"
	LedgerTypePurchase   = "purchase"
	LedgerTypeConsume    = "consume"
	LedgerTypeRefund     = "refund"
	LedgerTypeAdjustment = "adjustment"
	LedgerTypeExpire     = "expire"
)

var (
	ErrInsufficientBalance = errors.New("billing: insufficient balance")
	ErrActorQuotaExceeded  = errors.New("billing: actor daily quota exceeded")
	ErrNotFound            = errors.New("billing: not found")
	ErrInvalidInput        = errors.New("billing: invalid input")
	ErrInvalidState        = errors.New("billing: invalid order state")
)

type RetailPricingRule struct {
	SceneCode         string    `json:"scene_code"`
	Title             string    `json:"title"`
	BillingUnit       string    `json:"billing_unit"`
	InputMicrosPer1M  int64     `json:"input_micros_per_1m"`
	OutputMicrosPer1M int64     `json:"output_micros_per_1m"`
	UnitMicros        int64     `json:"unit_micros"`
	MarkupBps         int64     `json:"markup_bps"`
	Enabled           bool      `json:"enabled"`
	UpdatedBy         string    `json:"updated_by"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type BillingPackage struct {
	ID          string    `json:"id"`
	Code        string    `json:"code"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	PriceFen    int64     `json:"price_fen"`
	GrantMicros int64     `json:"grant_micros"`
	BonusMicros int64     `json:"bonus_micros"`
	ValidDays   int       `json:"valid_days"`
	Status      string    `json:"status"`
	SortOrder   int       `json:"sort_order"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type TenantBillingAccount struct {
	TenantID              string     `json:"tenant_id"`
	BillingMode           string     `json:"billing_mode"`
	CreditLimitMicros     int64      `json:"credit_limit_micros"`
	CreditExpiresAt       *time.Time `json:"credit_expires_at,omitempty"`
	OverdraftMicros       int64      `json:"overdraft_micros"`
	DailyAlertMicros      int64      `json:"daily_alert_micros"`
	ActorDailyLimitMicros int64      `json:"actor_daily_limit_micros"`
	OnboardingGiftGranted bool       `json:"onboarding_gift_granted"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

type CreditGrant struct {
	ID              string     `json:"id"`
	TenantID        string     `json:"tenant_id"`
	Source          string     `json:"source"`
	OrderID         string     `json:"order_id,omitempty"`
	InitialMicros   int64      `json:"initial_micros"`
	RemainingMicros int64      `json:"remaining_micros"`
	Priority        int        `json:"priority"`
	Invoiceable     bool       `json:"invoiceable"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	Note            string     `json:"note,omitempty"`
	CreatedBy       string     `json:"created_by,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

type BillingOrder struct {
	OrderID         string     `json:"order_id"`
	TenantID        string     `json:"tenant_id"`
	PackageID       string     `json:"package_id"`
	PackageTitle    string     `json:"package_title"`
	AmountFen       int64      `json:"amount_fen"`
	GrantMicros     int64      `json:"grant_micros"`
	BonusMicros     int64      `json:"bonus_micros"`
	ValidDays       int        `json:"valid_days"`
	Status          string     `json:"status"`
	TransferVoucher string     `json:"transfer_voucher,omitempty"`
	TransferNote    string     `json:"transfer_note,omitempty"`
	InvoiceTitle    string     `json:"invoice_title,omitempty"`
	CreatedBy       string     `json:"created_by,omitempty"`
	ReviewedBy      string     `json:"reviewed_by,omitempty"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	RejectReason    string     `json:"reject_reason,omitempty"`
	IdempotencyKey  string     `json:"idempotency_key,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type LedgerEntry struct {
	ID                 string    `json:"id"`
	TenantID           string    `json:"tenant_id"`
	RequestID          string    `json:"request_id,omitempty"`
	GrantID            string    `json:"grant_id,omitempty"`
	OrderID            string    `json:"order_id,omitempty"`
	RefLedgerID        string    `json:"ref_ledger_id,omitempty"`
	EntryType          string    `json:"entry_type"`
	DeltaMicros        int64     `json:"delta_micros"`
	BalanceAfterMicros int64     `json:"balance_after_micros"`
	Actor              string    `json:"actor,omitempty"`
	Reason             string    `json:"reason,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

type UsageEvent struct {
	RequestID            string    `json:"request_id"`
	TenantID             string    `json:"tenant_id"`
	SceneCode            string    `json:"scene_code"`
	FDEUserID            string    `json:"fde_user_id,omitempty"`
	ActorName            string    `json:"actor_name,omitempty"`
	PackID               string    `json:"pack_id,omitempty"`
	ClientApp            string    `json:"client_app,omitempty"`
	PromptTokens         int64     `json:"prompt_tokens"`
	CompletionTokens     int64     `json:"completion_tokens"`
	TotalTokens          int64     `json:"total_tokens"`
	CostCNYMicros        int64     `json:"cost_cny_micros,omitempty"`
	RetailCostMicros     int64     `json:"retail_cost_micros"`
	FxRateSnapshotMicros int64     `json:"fx_rate_snapshot_micros,omitempty"`
	GrantPool            string    `json:"grant_pool"`
	LedgerEntryID        string    `json:"ledger_entry_id,omitempty"`
	CreatedAt            time.Time `json:"created_at"`
}

// CustomerUsageEvent strips procurement cost and FX snapshot for Hub customer-facing APIs.
type CustomerUsageEvent struct {
	RequestID        string    `json:"request_id"`
	SceneCode        string    `json:"scene_code"`
	FDEUserID        string    `json:"fde_user_id,omitempty"`
	ActorName        string    `json:"actor_name,omitempty"`
	PackID           string    `json:"pack_id,omitempty"`
	ClientApp        string    `json:"client_app,omitempty"`
	PromptTokens     int64     `json:"prompt_tokens"`
	CompletionTokens int64     `json:"completion_tokens"`
	TotalTokens      int64     `json:"total_tokens"`
	RetailCostMicros int64     `json:"retail_cost_micros"`
	GrantPool        string    `json:"grant_pool"`
	CreatedAt        time.Time `json:"created_at"`
}

type TenantBalanceSummary struct {
	TenantID              string        `json:"tenant_id"`
	BillingMode           string        `json:"billing_mode"`
	PurchasedMicros       int64         `json:"purchased_micros"`
	GiftMicros            int64         `json:"gift_micros"`
	ExpiringSoonMicros    int64         `json:"expiring_soon_micros"`
	TotalAvailableMicros  int64         `json:"total_available_micros"`
	OverdraftMicros       int64         `json:"overdraft_micros"`
	CreditLimitMicros     int64         `json:"credit_limit_micros"`
	CreditExpiresAt       *time.Time    `json:"credit_expires_at,omitempty"`
	DailyAlertMicros      int64         `json:"daily_alert_micros"`
	ActorDailyLimitMicros int64         `json:"actor_daily_limit_micros"`
	ActiveGrants          []CreditGrant `json:"active_grants"`
}

type DimensionUsageStat struct {
	Key              string `json:"key"`
	Label            string `json:"label"`
	Requests         int64  `json:"requests"`
	TotalTokens      int64  `json:"total_tokens"`
	RetailCostMicros int64  `json:"retail_cost_micros"`
}

type TenantUsageAnalytics struct {
	Days                 int                  `json:"days"`
	TotalRequests        int64                `json:"total_requests"`
	TotalTokens          int64                `json:"total_tokens"`
	TotalRetailMicros    int64                `json:"total_retail_micros"`
	ByDay                []DimensionUsageStat `json:"by_day"`
	ByScene              []DimensionUsageStat `json:"by_scene"`
	ByActor              []DimensionUsageStat `json:"by_actor"`
	ByPack               []DimensionUsageStat `json:"by_pack"`
	RecentEvents         []CustomerUsageEvent `json:"recent_events"`
}

type OpsTenantProfitRow struct {
	TenantID             string `json:"tenant_id"`
	BillingMode          string `json:"billing_mode"`
	TotalAvailableMicros int64  `json:"total_available_micros"`
	GiftMicros           int64  `json:"gift_micros"`
	PurchasedMicros      int64  `json:"purchased_micros"`
	OverdraftMicros      int64  `json:"overdraft_micros"`
	CreditLimitMicros    int64  `json:"credit_limit_micros"`
	TotalRequests        int64  `json:"total_requests"`
	TotalTokens          int64  `json:"total_tokens"`
	CostCNYMicros        int64  `json:"cost_cny_micros"`
	RetailRevenueMicros  int64  `json:"retail_revenue_micros"`
	GrossProfitMicros    int64  `json:"gross_profit_micros"`
}
