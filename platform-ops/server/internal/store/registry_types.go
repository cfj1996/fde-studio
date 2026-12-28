package store

import (
	"context"
	"time"
)

// ProviderAccount represents a configured upstream provider credential (platform pool or tenant BYO-Key).
// EncryptedAPIKey is strictly excluded from JSON serialization.
type ProviderAccount struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Vendor          string            `json:"vendor"`
	Protocol        string            `json:"protocol"`
	BaseURL         string            `json:"base_url"`
	Region          string            `json:"region,omitempty"`
	EncryptedAPIKey string            `json:"-"`
	MaskedAPIKey    string            `json:"masked_api_key"`
	KeyVersion      int               `json:"key_version"`
	ExtraHeaders    map[string]string `json:"extra_headers,omitempty"`
	TenantOwnerID   string            `json:"tenant_owner_id,omitempty"`
	Enabled         bool              `json:"enabled"`
	SyncStatus      string            `json:"sync_status"`
	LastSyncedAt    *time.Time        `json:"last_synced_at,omitempty"`
	LastSyncError   string            `json:"last_sync_error,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

// ModelCatalogEntry represents a remote-discovered or manually registered model.
type ModelCatalogEntry struct {
	ID                  string         `json:"id"`
	ProviderAccountID   string         `json:"provider_account_id"`
	RemoteModelID       string         `json:"remote_model_id"`
	DisplayName         string         `json:"display_name"`
	Modality            string         `json:"modality"`
	Source              string         `json:"source"`
	SyncStatus          string         `json:"sync_status"`
	Enabled             bool           `json:"enabled"`
	ContextWindow       int            `json:"context_window,omitempty"`
	MaxOutputTokens     int            `json:"max_output_tokens,omitempty"`
	AutoCapabilities    map[string]any `json:"auto_capabilities"`
	CapabilityOverrides map[string]any `json:"capability_overrides"`
	RawMetadata         map[string]any `json:"raw_metadata,omitempty"`
	LastSeenAt          *time.Time     `json:"last_seen_at,omitempty"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at"`
}

// FxRate converts 1 unit of Currency into CNY (base ledger currency).
type FxRate struct {
	Currency  string    `json:"currency"`
	RateToCNY float64   `json:"rate_to_cny"`
	Source    string    `json:"source"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ModelPricingVersion is an immutable pricing snapshot for a ModelCatalogEntry.
type ModelPricingVersion struct {
	ID               string         `json:"id"`
	ModelCatalogID   string         `json:"model_catalog_id"`
	Version          int            `json:"version"`
	Currency         string         `json:"currency"`
	BillingUnit      string         `json:"billing_unit"`
	InputPer1M       float64        `json:"input_per_1m"`
	OutputPer1M      float64        `json:"output_per_1m"`
	CachedInputPer1M float64        `json:"cached_input_per_1m"`
	CacheWritePer1M  float64        `json:"cache_write_per_1m"`
	ReasoningPer1M   float64        `json:"reasoning_per_1m"`
	UnitPrice        float64        `json:"unit_price"`
	PricingRules     map[string]any `json:"pricing_rules"`
	Source           string         `json:"source"`
	EffectiveFrom    time.Time      `json:"effective_from"`
	EffectiveTo      *time.Time     `json:"effective_to,omitempty"`
	Notes            string         `json:"notes,omitempty"`
	CreatedBy        string         `json:"created_by,omitempty"`
	CreatedAt        time.Time      `json:"created_at"`
}

// Scene defines a business-facing semantic routing contract aggregated over models.
type Scene struct {
	Code                  string         `json:"code"`
	Name                  string         `json:"name"`
	Description           string         `json:"description,omitempty"`
	Modality              string         `json:"modality"`
	DefaultParams         map[string]any `json:"default_params"`
	AllowThinkingOverride bool           `json:"allow_thinking_override"`
	AllowedThinkingLevels []string       `json:"allowed_thinking_levels"`
	TimeoutMs             int            `json:"timeout_ms"`
	FailoverOn429         bool           `json:"failover_on_429"`
	FailoverOn5xx         bool           `json:"failover_on_5xx"`
	Enabled               bool           `json:"enabled"`
	Bindings              []SceneBinding `json:"bindings,omitempty"`
	UpdatedAt             time.Time      `json:"updated_at"`
}

// SceneBinding attaches an enabled ModelCatalogEntry to a Scene with priority and weight.
type SceneBinding struct {
	ID             string         `json:"id"`
	SceneCode      string         `json:"scene_code"`
	ModelCatalogID string         `json:"model_catalog_id"`
	Priority       int            `json:"priority"`
	Weight         int            `json:"weight"`
	OverrideParams map[string]any `json:"override_params,omitempty"`
	Enabled        bool           `json:"enabled"`
	CreatedAt      time.Time      `json:"created_at"`
}

// CatalogRegistryStore persists provider accounts, remote-discovered models,
// CNY-based FX rates, immutable pricing versions, and scene routing bindings.
type CatalogRegistryStore interface {
	// Provider Accounts
	UpsertProviderAccount(ctx context.Context, acc ProviderAccount) error
	GetProviderAccount(ctx context.Context, id string) (ProviderAccount, error)
	DeleteProviderAccount(ctx context.Context, id string) error
	ListProviderAccounts(ctx context.Context) ([]ProviderAccount, error)

	// Model Catalog
	UpsertModelCatalogEntry(ctx context.Context, entry ModelCatalogEntry) error
	GetModelCatalogEntry(ctx context.Context, id string) (ModelCatalogEntry, error)
	GetModelCatalogByRemoteID(ctx context.Context, accountID, remoteModelID string) (ModelCatalogEntry, error)
	ListModelCatalog(ctx context.Context, accountID, modality, syncStatus string, enabledOnly bool) ([]ModelCatalogEntry, error)

	// FX Rates (CNY base)
	UpsertFxRate(ctx context.Context, rate FxRate) error
	ListFxRates(ctx context.Context) ([]FxRate, error)

	// Immutable Pricing Versions
	CreatePricingVersion(ctx context.Context, pv ModelPricingVersion) error
	ListPricingVersions(ctx context.Context, modelCatalogID string) ([]ModelPricingVersion, error)

	// Scenes & Bindings
	UpsertScene(ctx context.Context, sc Scene) error
	GetScene(ctx context.Context, code string) (Scene, error)
	ListScenes(ctx context.Context, modality string, enabledOnly bool) ([]Scene, error)
}
