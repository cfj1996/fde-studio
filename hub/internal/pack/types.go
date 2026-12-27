package pack

import (
	"errors"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/celengine"
)

// Hard static safety ceilings enforced by ValidatePack.
const (
	MaxForEachItems       = 50
	MaxForEachConcurrency = 5
	MaxPaginatePages      = 10
	MaxPipelineTimeout    = 30 * time.Second
	MaxAssetSizeBytes     = 20 * 1024 * 1024 // 20 MiB
	MaxReadOnlyRetries    = 3
)

// Environment identifiers for physical isolation (spec §6.8).
const (
	EnvDev     = "dev"
	EnvStaging = "staging"
	EnvProd    = "prod"
)

// ConnectorAuthMode specifies how the Enterprise Hub authenticates to a downstream system.
type ConnectorAuthMode string

const (
	AuthModeOAuthOBO        ConnectorAuthMode = "oauth_obo"
	AuthModeHubSignedHeader ConnectorAuthMode = "hub_signed_header"
	AuthModeServiceAccount  ConnectorAuthMode = "service_account"
)

// EndpointKind distinguishes read-only query endpoints from state-changing mutation endpoints.
type EndpointKind string

const (
	EndpointKindQuery    EndpointKind = "query"
	EndpointKindMutation EndpointKind = "mutation"
)

// AssetMode defines the dual-mode media/resource storage channel (spec §6.7).
type AssetMode string

const (
	AssetModeR1DirectOSS  AssetMode = "r1_direct_oss"
	AssetModeR2HubStaging AssetMode = "r2_hub_staging"
)

// StepOp enumerates the 6 bounded deterministic pipeline operators (spec §6.2).
type StepOp string

const (
	OpSequence StepOp = "sequence"
	OpParallel StepOp = "parallel"
	OpForEach  StepOp = "for_each"
	OpPaginate StepOp = "paginate"
	OpSwitch   StepOp = "switch"
	OpCall     StepOp = "call"
)

// Static validation error codes.
const (
	ErrCodeInvalidManifest           = "INVALID_MANIFEST"
	ErrCodeNamespaceViolation        = "NAMESPACE_VIOLATION"
	ErrCodeInvalidEnv                = "INVALID_ENV"
	ErrCodeInvalidAuthMode           = "INVALID_AUTH_MODE"
	ErrCodeInvalidConnector          = "INVALID_CONNECTOR"
	ErrCodeInvalidAssetPolicy        = "INVALID_ASSET_POLICY"
	ErrCodeUndeclaredEndpoint        = "UNDECLARED_ENDPOINT"
	ErrCodeMissingTimeout            = "MISSING_TIMEOUT"
	ErrCodeCapExceeded               = "CAP_EXCEEDED"
	ErrCodeInvalidOp                 = "INVALID_OP"
	ErrCodeMutationInLoopOrRetry     = "MUTATION_NOT_ALLOWED_IN_LOOP_OR_RETRY"
	ErrCodeMultipleWriteEndpoints    = "MULTIPLE_WRITE_ENDPOINTS"
	ErrCodeInvalidWriteEndpoint      = "INVALID_WRITE_ENDPOINT"
	ErrCodeInvalidPermissionProvider = "INVALID_PERMISSION_PROVIDER"
	ErrCodeUnknownSurface            = "UNKNOWN_SURFACE"
	ErrCodeUnknownAssetPolicy        = "UNKNOWN_ASSET_POLICY"
)

// Sentinel runtime environment-lock errors.
var (
	// ErrEnvMismatch is returned when a pack connector's env does not match hub.env.
	ErrEnvMismatch = errors.New("pack: connector env does not match hub env")
	// ErrProdWriteForbiddenInLocalMode is returned when local fde-cli / Studio tries to invoke a prod mutation.
	ErrProdWriteForbiddenInLocalMode = errors.New("pack: prod mutation endpoints are physically forbidden in local mode")
)

// DLPRule aliases celengine.DLPRule so packs can pass rules directly to celengine.ApplyDLP.
type DLPRule = celengine.DLPRule

// ValidationError represents a single static validation failure with machine-readable Code and Path.
type ValidationError struct {
	Code    string `json:"code"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (e ValidationError) Error() string {
	return e.Code + " (" + e.Path + "): " + e.Message
}

// BusinessPack is the Layer-2 business delivery asset encapsulating a scenario domain.
type BusinessPack struct {
	Manifest      Manifest                   `yaml:"manifest" json:"manifest"`
	ConnectorRefs []string                   `yaml:"connector_refs,omitempty" json:"connector_refs,omitempty"`
	Connectors    map[string]SystemConnector `yaml:"connectors,omitempty" json:"connectors,omitempty"`
	AssetPolicies map[string]AssetPolicy     `yaml:"asset_policies,omitempty" json:"asset_policies,omitempty"`
	Capabilities  map[string]Capability      `yaml:"capabilities" json:"capabilities"`
	Surfaces      map[string]A2UISurface     `yaml:"surfaces,omitempty" json:"surfaces,omitempty"`
	Triggers      []TriggerSpec              `yaml:"triggers,omitempty" json:"triggers,omitempty"`
}

// Pack aliases BusinessPack for concise usage across runtime packages.
type Pack = BusinessPack

// Manifest identifies a BusinessPack, its isolated workspace namespace, and version.
type Manifest struct {
	ID          string `yaml:"id" json:"id"`
	Name        string `yaml:"name,omitempty" json:"name,omitempty"`
	Namespace   string `yaml:"namespace" json:"namespace"`
	Version     string `yaml:"version" json:"version"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	Owner       string `yaml:"owner,omitempty" json:"owner,omitempty"`
}

// SystemConnector is the Layer-1 reusable integration descriptor for a legacy enterprise system.
type SystemConnector struct {
	ID                 string                  `yaml:"id,omitempty" json:"id,omitempty"`
	Name               string                  `yaml:"name,omitempty" json:"name,omitempty"`
	Env                string                  `yaml:"env" json:"env"`
	BaseURL            string                  `yaml:"base_url" json:"base_url"`
	AuthMode           ConnectorAuthMode       `yaml:"auth_mode" json:"auth_mode"`
	AuthConfig         map[string]string       `yaml:"auth_config,omitempty" json:"auth_config,omitempty"`
	PermissionProvider *PermissionProviderSpec `yaml:"permission_provider,omitempty" json:"permission_provider,omitempty"`
	Resilience         ResilienceConfig        `yaml:"resilience,omitempty" json:"resilience,omitempty"`
	Endpoints          map[string]EndpointSpec `yaml:"endpoints" json:"endpoints"`
}

// Connector aliases SystemConnector for concise usage across runtime packages.
type Connector = SystemConnector

// PermissionProviderSpec declares how Hub queries a system's existing getUserPermissions API
// and extracts functional permission keys (and optional data_scopes) via CEL.
type PermissionProviderSpec struct {
	EndpointID      string `yaml:"endpoint_id" json:"endpoint_id"`
	PermissionsExpr string `yaml:"permissions_expr" json:"permissions_expr"`
	DataScopesExpr  string `yaml:"data_scopes_expr,omitempty" json:"data_scopes_expr,omitempty"`
	CacheTTLSeconds int    `yaml:"cache_ttl_seconds,omitempty" json:"cache_ttl_seconds,omitempty"`
}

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

// EndpointSpec defines an allowlisted relative HTTP endpoint under a SystemConnector.
type EndpointSpec struct {
	ID          string            `yaml:"id,omitempty" json:"id,omitempty"`
	Method      string            `yaml:"method" json:"method"`
	Path        string            `yaml:"path" json:"path"`
	Kind        EndpointKind      `yaml:"kind" json:"kind"`
	Idempotent  bool              `yaml:"idempotent,omitempty" json:"idempotent,omitempty"`
	Timeout     string            `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Headers     map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	Description string            `yaml:"description,omitempty" json:"description,omitempty"`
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

// PermissionRequirement binds a capability or approval gate directly to federated permission keys.
type PermissionRequirement struct {
	ConnectorID string   `yaml:"connector_id,omitempty" json:"connector_id,omitempty"`
	Match       string   `yaml:"match,omitempty" json:"match,omitempty"` // "ALL" (default) | "ANY"
	Keys        []string `yaml:"keys,omitempty" json:"keys,omitempty"`
}

// EndpointRef references a single allowlisted (connector_id, endpoint_id) target.
type EndpointRef struct {
	ConnectorID string `yaml:"connector_id,omitempty" json:"connector_id,omitempty"`
	EndpointID  string `yaml:"endpoint_id,omitempty" json:"endpoint_id,omitempty"`
	Call        string `yaml:"call,omitempty" json:"call,omitempty"`
}

// Capability is a single governed business unit inside a BusinessPack.
type Capability struct {
	ID                    string                `yaml:"id,omitempty" json:"id,omitempty"`
	Name                  string                `yaml:"name,omitempty" json:"name,omitempty"`
	Description           string                `yaml:"description,omitempty" json:"description,omitempty"`
	Domain                string                `yaml:"domain,omitempty" json:"domain,omitempty"`
	RequiredPermissions   PermissionRequirement `yaml:"required_permissions,omitempty" json:"required_permissions,omitempty"`
	ApprovalPermissions   PermissionRequirement `yaml:"approval_permissions,omitempty" json:"approval_permissions,omitempty"`
	InputSchema           map[string]any        `yaml:"input_schema,omitempty" json:"input_schema,omitempty"`
	QueryPipeline         *PipelineSpec         `yaml:"query_pipeline,omitempty" json:"query_pipeline,omitempty"`
	SurfaceID             string                `yaml:"surface_id,omitempty" json:"surface_id,omitempty"`
	AssetPolicy           string                `yaml:"asset_policy,omitempty" json:"asset_policy,omitempty"`
	AtomicActions         []AtomicActionSpec    `yaml:"atomic_actions,omitempty" json:"atomic_actions,omitempty"`
	Guardrails            []GuardrailRule       `yaml:"guardrails,omitempty" json:"guardrails,omitempty"`
	ApprovalRouteExpr     string                `yaml:"approval_route_expr,omitempty" json:"approval_route_expr,omitempty"`
	SaveEndpoint          *EndpointRef          `yaml:"save_endpoint,omitempty" json:"save_endpoint,omitempty"`
	SaveEndpoints         []EndpointRef         `yaml:"save_endpoints,omitempty" json:"save_endpoints,omitempty"`
	ReadbackEndpoint      *EndpointRef          `yaml:"readback_endpoint,omitempty" json:"readback_endpoint,omitempty"`
	BusinessObjectKeyExpr string                `yaml:"business_object_key_expr,omitempty" json:"business_object_key_expr,omitempty"`
	Idempotent            bool                  `yaml:"idempotent,omitempty" json:"idempotent,omitempty"`
	DLPRules              []DLPRule             `yaml:"dlp_rules,omitempty" json:"dlp_rules,omitempty"`
	WorkspaceTTLSeconds   int64                 `yaml:"workspace_ttl_seconds,omitempty" json:"workspace_ttl_seconds,omitempty"`
	DeepLinkURL           string                `yaml:"deep_link_url,omitempty" json:"deep_link_url,omitempty"`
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
	ID      string `yaml:"id" json:"id"`
	Expr    string `yaml:"expr" json:"expr"`
	Message string `yaml:"message" json:"message"`
}

// PipelineSpec defines a bounded 6-operator async orchestration DAG.
type PipelineSpec struct {
	Timeout string            `yaml:"timeout" json:"timeout"`
	Steps   []StepSpec        `yaml:"steps" json:"steps"`
	Output  map[string]string `yaml:"output,omitempty" json:"output,omitempty"`
}

// StepSpec defines a single node in a PipelineSpec.
type StepSpec struct {
	ID          string            `yaml:"id" json:"id"`
	Op          StepOp            `yaml:"op" json:"op"`
	ConnectorID string            `yaml:"connector_id,omitempty" json:"connector_id,omitempty"`
	EndpointID  string            `yaml:"endpoint_id,omitempty" json:"endpoint_id,omitempty"`
	Call        string            `yaml:"call,omitempty" json:"call,omitempty"`
	Params      map[string]string `yaml:"params,omitempty" json:"params,omitempty"`
	BodyExpr    string            `yaml:"body_expr,omitempty" json:"body_expr,omitempty"`
	Steps       []StepSpec        `yaml:"steps,omitempty" json:"steps,omitempty"`
	ItemsExpr   string            `yaml:"items_expr,omitempty" json:"items_expr,omitempty"`
	ItemVar     string            `yaml:"item_var,omitempty" json:"item_var,omitempty"`
	MaxItems    int               `yaml:"max_items,omitempty" json:"max_items,omitempty"`
	Concurrency int               `yaml:"concurrency,omitempty" json:"concurrency,omitempty"`
	MaxPages    int               `yaml:"max_pages,omitempty" json:"max_pages,omitempty"`
	CursorExpr  string            `yaml:"cursor_expr,omitempty" json:"cursor_expr,omitempty"`
	CursorParam string            `yaml:"cursor_param,omitempty" json:"cursor_param,omitempty"`
	ItemsPath   string            `yaml:"items_path,omitempty" json:"items_path,omitempty"`
	Cases       []SwitchCase      `yaml:"cases,omitempty" json:"cases,omitempty"`
	Default     []StepSpec        `yaml:"default,omitempty" json:"default,omitempty"`
	Timeout     string            `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Retry       int               `yaml:"retry,omitempty" json:"retry,omitempty"`
	OnError     string            `yaml:"on_error,omitempty" json:"on_error,omitempty"` // "" | "fail" | "fallback"
	Fallback    any               `yaml:"fallback,omitempty" json:"fallback,omitempty"`
}

// SwitchCase is a CEL-guarded branch inside an OpSwitch step.
type SwitchCase struct {
	When  string     `yaml:"when" json:"when"`
	Steps []StepSpec `yaml:"steps" json:"steps"`
}

// A2UISurface defines a frozen declarative UI template whose DataModel is updated at runtime.
type A2UISurface struct {
	ID           string            `yaml:"id,omitempty" json:"id,omitempty"`
	Version      string            `yaml:"version,omitempty" json:"version,omitempty"`
	Title        string            `yaml:"title,omitempty" json:"title,omitempty"`
	Catalog      string            `yaml:"catalog,omitempty" json:"catalog,omitempty"`
	Components   []map[string]any  `yaml:"components,omitempty" json:"components,omitempty"`
	CustomWidget *CustomWidgetSpec `yaml:"custom_widget,omitempty" json:"custom_widget,omitempty"`
}

// CustomWidgetSpec configures a sandboxed CustomWidgetSlot bundle with SRI verification.
type CustomWidgetSpec struct {
	URL          string `yaml:"url" json:"url"`
	SRIHash      string `yaml:"sri_hash" json:"sri_hash"`
	MaxGzipBytes int64  `yaml:"max_gzip_bytes,omitempty" json:"max_gzip_bytes,omitempty"`
}

// TriggerSpec defines a proactive Cron or Webhook inspection trigger.
type TriggerSpec struct {
	ID              string       `yaml:"id" json:"id"`
	Type            string       `yaml:"type" json:"type"` // "cron" | "webhook"
	Schedule        string       `yaml:"schedule,omitempty" json:"schedule,omitempty"`
	Pipeline        PipelineSpec `yaml:"pipeline" json:"pipeline"`
	AlertCondition  string       `yaml:"alert_condition" json:"alert_condition"`
	CapabilityID    string       `yaml:"capability_id,omitempty" json:"capability_id,omitempty"`
	Channel         string       `yaml:"channel,omitempty" json:"channel,omitempty"`
	CardTitleExpr   string       `yaml:"card_title_expr,omitempty" json:"card_title_expr,omitempty"`
	CardSummaryExpr string       `yaml:"card_summary_expr,omitempty" json:"card_summary_expr,omitempty"`
	Recipients      []string     `yaml:"recipients,omitempty" json:"recipients,omitempty"`
}
