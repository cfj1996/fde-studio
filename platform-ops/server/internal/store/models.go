package store

import (
	"errors"
	"time"
)

var (
	ErrNotFound      = errors.New("store: not found")
	ErrAlreadyExists = errors.New("store: already exists")
	ErrInvalidInput  = errors.New("store: invalid input")
)

const (
	TenantStatusActive    = "active"
	TenantStatusSuspended = "suspended"
	TenantStatusExpired   = "expired"

	PlanStarter    = "starter"
	PlanPro        = "pro"
	PlanEnterprise = "enterprise"

	KeyModePlatformManaged = "platform_managed"
	KeyModeBYOKey          = "byo_key"

	VendorOpenAI      = "openai"
	VendorGemini      = "gemini"
	VendorQwen        = "qwen"
	VendorDeepSeek    = "deepseek"
	VendorVLLMPrivate = "vllm_private"

	TierStrong  = "strong"
	TierFast    = "fast"
	TierPrivate = "private"

	BudgetStatusOK                = "OK"
	BudgetStatusNearLimit         = "NEAR_LIMIT"
	BudgetStatusTrippedHardCutoff = "TRIPPED_HARD_CUTOFF"

	InviteStatusPending  = "pending"
	InviteStatusAccepted = "accepted"
	InviteStatusExpired  = "expired"
	InviteStatusRevoked  = "revoked"

	OperatorStatusActive   = "active"
	OperatorStatusDisabled = "disabled"

	RegistrationStatusLinkIssued    = "link_issued"
	RegistrationStatusPendingReview = "pending_review"
	RegistrationStatusApproved      = "approved"
	RegistrationStatusRejected      = "rejected"
	RegistrationStatusRevoked       = "revoked"

	RegistrationSourceSelfService = "self_service"
	RegistrationSourceOpsAssisted = "ops_assisted"
)

// EnterpriseRegistration tracks the redesigned enterprise onboarding lifecycle:
//
//	register (company + email) -> registration link -> complete registration -> ops review -> login.
//
// Security invariants:
//   - TokenHash stores ONLY the SHA-256 hex digest of the one-time registration token.
//   - PasswordHash stores ONLY the bcrypt digest chosen during registration completion.
type EnterpriseRegistration struct {
	RegID        string     `json:"reg_id"`
	CompanyName  string     `json:"company_name"`
	Email        string     `json:"email"`
	TokenHash    string     `json:"-"`
	Source       string     `json:"source"`
	Status       string     `json:"status"`
	DisplayName  string     `json:"display_name,omitempty"`
	PasswordHash string     `json:"-"`
	ExpiresAt    time.Time  `json:"expires_at"`
	RegisteredAt *time.Time `json:"registered_at,omitempty"`
	ReviewedBy   string     `json:"reviewed_by,omitempty"`
	ReviewedAt   *time.Time `json:"reviewed_at,omitempty"`
	RejectReason string     `json:"reject_reason,omitempty"`
	TenantID     string     `json:"tenant_id,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// VendorOperator represents a platform vendor operator account in fde_ops.
// Strictly isolated from customer enterprise accounts.
type VendorOperator struct {
	OperatorID   string     `json:"operator_id"`
	Username     string     `json:"username"`
	Email        string     `json:"email,omitempty"`
	DisplayName  string     `json:"display_name,omitempty"`
	PasswordHash string     `json:"-"`
	Role         string     `json:"role"`
	Status       string     `json:"status"`
	LastLoginAt  *time.Time `json:"last_login_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// VendorSession represents a rotating refresh token session for a vendor operator.
type VendorSession struct {
	SessionID        string     `json:"session_id"`
	FamilyID         string     `json:"family_id"`
	OperatorID       string     `json:"operator_id"`
	Role             string     `json:"role"`
	RefreshTokenHash string     `json:"-"`
	DeviceName       string     `json:"device_name,omitempty"`
	UserAgent        string     `json:"user_agent,omitempty"`
	IPAddr           string     `json:"ip_addr,omitempty"`
	LastActiveAt     time.Time  `json:"last_active_at"`
	ExpiresAt        time.Time  `json:"expires_at"`
	RotatedAt        *time.Time `json:"rotated_at,omitempty"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}

// Tenant represents an enterprise customer or subsidiary provisioned in the Vendor Control Plane.
type Tenant struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Status           string    `json:"status"`
	Plan             string    `json:"plan"`
	SeatLimit        int       `json:"seat_limit"`
	ActiveSeats      int       `json:"active_seats"`
	KeyMode          string    `json:"key_mode"`
	DailyBudgetUSD   float64   `json:"daily_budget_usd"`
	MonthlyBudgetUSD float64   `json:"monthly_budget_usd"`
	DailyTokenLimit  int64     `json:"daily_token_limit"`
	GatewayKeyHash   string    `json:"-"`
	GatewayKeyMasked string    `json:"gateway_key_masked,omitempty"`
	ExpiresAt        time.Time `json:"expires_at"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// TenantAdminInvite records an initial enterprise customer admin invite without any plaintext password.
type TenantAdminInvite struct {
	InviteID  string    `json:"invite_id"`
	TenantID  string    `json:"tenant_id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	TokenHash string    `json:"-"`
	Status    string    `json:"status"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

// LLMProvider configures an upstream model endpoint in either the platform pool or a tenant's BYO-Key vault.
// EncryptedAPIKey is strictly excluded from JSON serialization; only MaskedAPIKey is returned to callers.
type LLMProvider struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Vendor          string    `json:"vendor"`
	BaseURL         string    `json:"base_url"`
	Model           string    `json:"model"`
	Tier            string    `json:"tier"`
	Priority        int       `json:"priority"`
	EncryptedAPIKey string    `json:"-"`
	MaskedAPIKey    string    `json:"masked_api_key"`
	KeyVersion      int       `json:"key_version"`
	InputCostPer1K  float64   `json:"input_cost_per_1k"`
	OutputCostPer1K float64   `json:"output_cost_per_1k"`
	Enabled         bool      `json:"enabled"`
	TenantOwnerID   string    `json:"tenant_owner_id,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// RoutingPolicy defines ordered failover routing for a logical model tier.
type RoutingPolicy struct {
	ID            string    `json:"id"`
	Tier          string    `json:"tier"`
	ProviderOrder []string  `json:"provider_order"`
	TimeoutMs     int       `json:"timeout_ms"`
	FailoverOn429 bool      `json:"failover_on_429"`
	FailoverOn5xx bool      `json:"failover_on_5xx"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// UsageRecord stores strictly aggregated token and USD cost metering per LLM request.
// It intentionally contains ZERO raw user prompts, messages, or completion text.
type UsageRecord struct {
	ID               string    `json:"id"`
	TenantID         string    `json:"tenant_id"`
	ProviderID       string    `json:"provider_id"`
	Vendor           string    `json:"vendor"`
	Model            string    `json:"model"`
	Tier             string    `json:"tier"`
	PromptTokens     int64     `json:"prompt_tokens"`
	CompletionTokens int64     `json:"completion_tokens"`
	TotalTokens      int64     `json:"total_tokens"`
	CostUSD          float64   `json:"cost_usd"`
	LatencyMs        int64     `json:"latency_ms"`
	StatusCode       int       `json:"status_code"`
	FailoverUsed     bool      `json:"failover_used"`
	CreatedAt        time.Time `json:"created_at"`
}

// TenantUsageSummary aggregates daily and monthly token/USD consumption for a tenant.
type TenantUsageSummary struct {
	TenantID              string  `json:"tenant_id"`
	TenantName            string  `json:"tenant_name"`
	Status                string  `json:"status"`
	Plan                  string  `json:"plan"`
	DailyTokens           int64   `json:"daily_tokens"`
	DailyTokenLimit       int64   `json:"daily_token_limit"`
	DailyCostUSD          float64 `json:"daily_cost_usd"`
	DailyBudgetUSD        float64 `json:"daily_budget_usd"`
	MonthlyTokens         int64   `json:"monthly_tokens"`
	MonthlyCostUSD        float64 `json:"monthly_cost_usd"`
	MonthlyBudgetUSD      float64 `json:"monthly_budget_usd"`
	TotalRequests         int64   `json:"total_requests"`
	FailoverRequests      int64   `json:"failover_requests"`
	BudgetStatus          string  `json:"budget_status"`
	DailyUtilizationPct   float64 `json:"daily_utilization_pct"`
	MonthlyUtilizationPct float64 `json:"monthly_utilization_pct"`
}

// ProviderHealth captures real-time health, latency, error, and failover counters for an LLM provider.
type ProviderHealth struct {
	ProviderID        string     `json:"provider_id"`
	Name              string     `json:"name"`
	Vendor            string     `json:"vendor"`
	Model             string     `json:"model"`
	Tier              string     `json:"tier"`
	Enabled           bool       `json:"enabled"`
	TenantOwnerID     string     `json:"tenant_owner_id,omitempty"`
	Status            string     `json:"status"`
	TotalRequests     int64      `json:"total_requests"`
	SuccessCount      int64      `json:"success_count"`
	FailureCount      int64      `json:"failure_count"`
	RateLimit429Count int64      `json:"rate_limit_429_count"`
	Server5xxCount    int64      `json:"server_5xx_count"`
	FailoverCount     int64      `json:"failover_count"`
	AvgLatencyMs      float64    `json:"avg_latency_ms"`
	LastError         string     `json:"last_error,omitempty"`
	LastErrorAt       *time.Time `json:"last_error_at,omitempty"`
	LastSuccessAt     *time.Time `json:"last_success_at,omitempty"`
}

// OfficialPackRelease represents a vendor-published FDE pack release.
type OfficialPackRelease struct {
	PackID        string    `json:"pack_id"`
	Version       string    `json:"version"`
	Name          string    `json:"name,omitempty"`
	Description   string    `json:"description,omitempty"`
	SHA256        string    `json:"sha256"`
	MinHubVersion string    `json:"min_hub_version"`
	ReleaseNotes  string    `json:"release_notes,omitempty"`
	PublishedBy   string    `json:"published_by,omitempty"`
	PublishedAt   time.Time `json:"published_at"`
}

// TenantPackEntitlement controls whether a tenant is entitled to pull an official pack.
type TenantPackEntitlement struct {
	TenantID  string    `json:"tenant_id"`
	PackID    string    `json:"pack_id"`
	Enabled   bool      `json:"enabled"`
	GrantedBy string    `json:"granted_by,omitempty"`
	GrantedAt time.Time `json:"granted_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// VendorAuditLog is an immutable, append-only record of a vendor operator control-plane action.
type VendorAuditLog struct {
	ID           string            `json:"id"`
	Actor        string            `json:"actor"`
	Role         string            `json:"role"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resource_type"`
	ResourceID   string            `json:"resource_id"`
	Summary      string            `json:"summary"`
	Metadata     map[string]string `json:"metadata,omitempty"`
	CreatedAt    time.Time         `json:"created_at"`
}
