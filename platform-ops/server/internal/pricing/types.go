package pricing

import "time"

const (
	BaseCurrency = "CNY"

	CurrencyCNY = "CNY"
	CurrencyUSD = "USD"
	CurrencyEUR = "EUR"
	CurrencyGBP = "GBP"
	CurrencyJPY = "JPY"

	UnitToken       = "token"
	UnitImage       = "image"
	UnitVideoSecond = "video_second"
	UnitAudioSecond = "audio_second"
	UnitAudioChar   = "audio_char"
	UnitRequest     = "request"
)

// FxRate converts 1 unit of Currency into CNY (base ledger currency).
type FxRate struct {
	Currency  string    `json:"currency"`
	RateToCNY float64   `json:"rate_to_cny"`
	Source    string    `json:"source"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ContextTierRule overrides token rates when prompt tokens exceed GtTokens.
type ContextTierRule struct {
	GtTokens         int64   `json:"gt_tokens"`
	InputPer1M       float64 `json:"input_per_1m"`
	OutputPer1M      float64 `json:"output_per_1m"`
	CachedInputPer1M float64 `json:"cached_input_per_1m,omitempty"`
	ReasoningPer1M   float64 `json:"reasoning_per_1m,omitempty"`
}

// PricingRules configures tiered context pricing and variant matrices (resolution/quality).
type PricingRules struct {
	ContextTiers  []ContextTierRule  `json:"context_tiers,omitempty"`
	VariantPrices map[string]float64 `json:"variant_prices,omitempty"`
}

// PricingVersion represents an immutable pricing version for a ModelCatalogEntry.
type PricingVersion struct {
	ID                string       `json:"id"`
	ModelCatalogID    string       `json:"model_catalog_id"`
	Version           int          `json:"version"`
	Currency          string       `json:"currency"`
	BillingUnit       string       `json:"billing_unit"`
	InputPer1M        float64      `json:"input_per_1m"`
	OutputPer1M       float64      `json:"output_per_1m"`
	CachedInputPer1M  float64      `json:"cached_input_per_1m"`
	CacheWritePer1M   float64      `json:"cache_write_per_1m"`
	ReasoningPer1M    float64      `json:"reasoning_per_1m"`
	UnitPrice         float64      `json:"unit_price"`
	PricingRules      PricingRules `json:"pricing_rules"`
	Source            string       `json:"source"`
	EffectiveFrom     time.Time    `json:"effective_from"`
	EffectiveTo       *time.Time   `json:"effective_to,omitempty"`
	Notes             string       `json:"notes,omitempty"`
	CreatedBy         string       `json:"created_by,omitempty"`
	CreatedAt         time.Time    `json:"created_at"`
}

// NormalizedUsage captures billable usage across text, image, video, and audio modalities.
type NormalizedUsage struct {
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CachedTokens     int64   `json:"cached_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	ReasoningTokens  int64   `json:"reasoning_tokens"`
	MediaUnits       float64 `json:"media_units"`
	UnitType         string  `json:"unit_type"`
	VariantKey       string  `json:"variant_key,omitempty"`
}

// CostBreakdown is the immutable billing calculation result stored alongside a usage record.
type CostBreakdown struct {
	PricingVersionID string  `json:"pricing_version_id"`
	RawCurrency      string  `json:"raw_currency"`
	RawCost          float64 `json:"raw_cost"`
	FxRateToCNY      float64 `json:"fx_rate_to_cny"`
	CostCNY          float64 `json:"cost_cny"`
}
