package pack

// ResilienceConfig isolates downstream legacy systems from slowdowns or traffic spikes (spec §6.2).
type ResilienceConfig struct {
	CircuitBreaker CircuitBreakerConfig `yaml:"circuit_breaker,omitempty" json:"circuit_breaker,omitempty"`
	Bulkhead       BulkheadConfig       `yaml:"bulkhead,omitempty" json:"bulkhead,omitempty"`
	RateLimit      RateLimitConfig      `yaml:"rate_limit,omitempty" json:"rate_limit,omitempty"`
}

// CircuitBreakerConfig defines per-connector failure thresholds and half-open recovery.
type CircuitBreakerConfig struct {
	FailureThreshold    int `yaml:"failure_threshold,omitempty" json:"failure_threshold,omitempty"`
	OpenTimeoutSeconds  int `yaml:"open_timeout_seconds,omitempty" json:"open_timeout_seconds,omitempty"`
	HalfOpenMaxRequests int `yaml:"half_open_max_requests,omitempty" json:"half_open_max_requests,omitempty"`
}

// BulkheadConfig caps maximum concurrent in-flight requests to a single connector.
type BulkheadConfig struct {
	MaxConcurrent int `yaml:"max_concurrent,omitempty" json:"max_concurrent,omitempty"`
}

// RateLimitConfig configures a token-bucket rate limiter per connector.
type RateLimitConfig struct {
	RequestsPerSecond float64 `yaml:"requests_per_second,omitempty" json:"requests_per_second,omitempty"`
	Burst             int     `yaml:"burst,omitempty" json:"burst,omitempty"`
}

// AssetPolicy configures R1 Direct-to-OSS presign or R2 Hub ephemeral staging rules (spec §6.7).
type AssetPolicy struct {
	ID                string    `yaml:"id,omitempty" json:"id,omitempty"`
	Mode              AssetMode `yaml:"mode" json:"mode"`
	ConnectorID       string    `yaml:"connector_id,omitempty" json:"connector_id,omitempty"`
	PresignEndpointID string    `yaml:"presign_endpoint_id,omitempty" json:"presign_endpoint_id,omitempty"`
	StagingPrefix     string    `yaml:"staging_prefix,omitempty" json:"staging_prefix,omitempty"`
	DirectFinalBucket bool      `yaml:"direct_final_bucket,omitempty" json:"direct_final_bucket,omitempty"`
	AllowedMIMEs      []string  `yaml:"allowed_mimes" json:"allowed_mimes"`
	MaxSizeBytes      int64     `yaml:"max_size_bytes" json:"max_size_bytes"`
	MaxCount          int       `yaml:"max_count,omitempty" json:"max_count,omitempty"`
	TTLSeconds        int64     `yaml:"ttl_seconds,omitempty" json:"ttl_seconds,omitempty"`
}

// AtomicActionSpec declares a domain-level stable-ID workspace mutation (never raw array-index JSON Patch).
type AtomicActionSpec struct {
	ID           string         `yaml:"id" json:"id"`
	Description  string         `yaml:"description,omitempty" json:"description,omitempty"`
	TargetPath   string         `yaml:"target_path,omitempty" json:"target_path,omitempty"`
	ParamsSchema map[string]any `yaml:"params_schema,omitempty" json:"params_schema,omitempty"`
	UpdateExpr   string         `yaml:"update_expr,omitempty" json:"update_expr,omitempty"`
}

// GuardrailRule defines a deterministic CEL business hard guardrail evaluated before approval.
type GuardrailRule struct {
	ID           string `yaml:"id" json:"id"`
	Expr         string `yaml:"expr" json:"expr"`
	Message      string `yaml:"message" json:"message"`
	SourceDocRef string `yaml:"source_doc_ref,omitempty" json:"source_doc_ref,omitempty"`
}

// HandoffEdge declares an entity-driven next-step navigation edge to a local capability or cross-pack export.
type HandoffEdge struct {
	ID               string            `yaml:"id,omitempty" json:"id,omitempty"`
	Target           string            `yaml:"target" json:"target"` // capability_id or pack_ref::export_id
	Title            string            `yaml:"title,omitempty" json:"title,omitempty"`
	WhenExpr         string            `yaml:"when_expr,omitempty" json:"when_expr,omitempty"`
	ParamMapping     map[string]string `yaml:"param_mapping,omitempty" json:"param_mapping,omitempty"`
	IntentHints      []string          `yaml:"intent_hints,omitempty" json:"intent_hints,omitempty"`
	PreferenceWeight float64           `yaml:"preference_weight,omitempty" json:"preference_weight,omitempty"`
}
