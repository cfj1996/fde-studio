package modelregistry

import "time"

const (
	ProtocolGeminiNative    = "gemini_native"
	ProtocolOpenAICompat    = "openai_compat"
	ProtocolAnthropicNative = "anthropic_native"
	ProtocolOpenRouter      = "openrouter"
	ProtocolCustomHTTP      = "custom_http"

	ModalityChat      = "chat"
	ModalityImage     = "image"
	ModalityVideo     = "video"
	ModalityAudioTTS  = "audio_tts"
	ModalityAudioASR  = "audio_asr"
	ModalityEmbedding = "embedding"
	ModalityRerank    = "rerank"

	SourceRemoteSync = "remote_sync"
	SourceManual     = "manual"

	SyncNever   = "never"
	SyncSyncing = "syncing"
	SyncOK      = "ok"
	SyncFailed  = "failed"

	ModelSyncDiscovered = "discovered"
	ModelSyncActive     = "active"
	ModelSyncDeprecated = "deprecated"
	ModelSyncRemoved    = "removed"

	ThinkingModeLevel  = "level"
	ThinkingModeBudget = "budget"
	ThinkingModeEffort = "effort"
)

// ProviderAccount holds non-secret connection metadata for an upstream provider.
// EncryptedAPIKey is strictly excluded from JSON output.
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

// Capabilities describes normalized multimodal and reasoning capabilities of a model.
type Capabilities struct {
	SupportsThinking   *bool    `json:"supports_thinking,omitempty"`
	ThinkingLevels     []string `json:"thinking_levels,omitempty"`
	ThinkingParamMode  string   `json:"thinking_param_mode,omitempty"`
	SupportsTools      *bool    `json:"supports_tools,omitempty"`
	SupportsVision     *bool    `json:"supports_vision,omitempty"`
	SupportsAudioInput *bool    `json:"supports_audio_input,omitempty"`
	SupportsJSONSchema *bool    `json:"supports_json_schema,omitempty"`
	SupportsStreaming  *bool    `json:"supports_streaming,omitempty"`
	ImageSizes         []string `json:"image_sizes,omitempty"`
	VideoResolutions   []string `json:"video_resolutions,omitempty"`
	VideoDurations     []int    `json:"video_durations,omitempty"`
	Voices             []string `json:"voices,omitempty"`
}

// PricingHint carries optional pricing discovered directly from an upstream catalog (e.g., OpenRouter).
type PricingHint struct {
	Currency      string  `json:"currency"`
	InputPer1M    float64 `json:"input_per_1m,omitempty"`
	OutputPer1M   float64 `json:"output_per_1m,omitempty"`
	CachedPer1M   float64 `json:"cached_per_1m,omitempty"`
	UnitPrice     float64 `json:"unit_price,omitempty"`
	BillingUnit   string  `json:"billing_unit,omitempty"`
	SourceRawHint string  `json:"source_raw_hint,omitempty"`
}

// DiscoveredModel is the normalized output returned by a ModelDiscoverer.
type DiscoveredModel struct {
	RemoteModelID    string         `json:"remote_model_id"`
	DisplayName      string         `json:"display_name"`
	Modality         string         `json:"modality"`
	ContextWindow    int            `json:"context_window,omitempty"`
	MaxOutputTokens  int            `json:"max_output_tokens,omitempty"`
	AutoCapabilities Capabilities   `json:"auto_capabilities"`
	PricingHint      *PricingHint   `json:"pricing_hint,omitempty"`
	RawMetadata      map[string]any `json:"raw_metadata,omitempty"`
}

// ModelCatalogEntry is the persisted catalog entry for a model belonging to a ProviderAccount.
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
	AutoCapabilities    Capabilities   `json:"auto_capabilities"`
	CapabilityOverrides Capabilities   `json:"capability_overrides"`
	RawMetadata         map[string]any `json:"raw_metadata,omitempty"`
	LastSeenAt          *time.Time     `json:"last_seen_at,omitempty"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at"`
}

// EffectiveCapabilities merges auto-inferred capabilities with Ops manual overrides.
func (m ModelCatalogEntry) EffectiveCapabilities() Capabilities {
	return MergeCapabilities(m.AutoCapabilities, m.CapabilityOverrides)
}

func boolPtr(v bool) *bool { return &v }
