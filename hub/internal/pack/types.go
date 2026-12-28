package pack

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"gopkg.in/yaml.v3"
)

// Hard static safety ceilings enforced by ValidatePack.
const (
	MaxForEachItems       = 50
	MaxForEachConcurrency = 5
	MaxPaginatePages      = 10
	MaxPipelineTimeout    = 30 * time.Second
	MaxAssetSizeBytes     = 20 * 1024 * 1024 // 20 MiB
	MaxReadOnlyRetries    = 3

	// DraftVersionSentinel is the default version marker allowed only in Studio authoring/draft mode.
	DraftVersionSentinel = "0.0.0-draft"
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
	ErrCodeInvalidManifest             = "INVALID_MANIFEST"
	ErrCodeNamespaceViolation          = "NAMESPACE_VIOLATION"
	ErrCodeInvalidEnv                  = "INVALID_ENV"
	ErrCodeInvalidAuthMode             = "INVALID_AUTH_MODE"
	ErrCodeInvalidConnector            = "INVALID_CONNECTOR"
	ErrCodeInvalidAssetPolicy          = "INVALID_ASSET_POLICY"
	ErrCodeUndeclaredEndpoint          = "UNDECLARED_ENDPOINT"
	ErrCodeMissingTimeout              = "MISSING_TIMEOUT"
	ErrCodeCapExceeded                 = "CAP_EXCEEDED"
	ErrCodeInvalidOp                   = "INVALID_OP"
	ErrCodeMutationInLoopOrRetry       = "MUTATION_NOT_ALLOWED_IN_LOOP_OR_RETRY"
	ErrCodeMultipleWriteEndpoints      = "MULTIPLE_WRITE_ENDPOINTS"
	ErrCodeInvalidWriteEndpoint        = "INVALID_WRITE_ENDPOINT"
	ErrCodeInvalidPermissionProvider   = "INVALID_PERMISSION_PROVIDER"
	ErrCodeUnknownSurface              = "UNKNOWN_SURFACE"
	ErrCodeUnknownAssetPolicy          = "UNKNOWN_ASSET_POLICY"
	ErrCodeCrossPackCycle              = "CROSS_PACK_CYCLE"
	ErrCodeUndeclaredExport            = "UNDECLARED_EXPORT"
	ErrCodeExportMutationForbidden     = "EXPORT_MUTATION_FORBIDDEN"
	ErrCodeKnowledgeMissingPermissions = "KNOWLEDGE_MISSING_PERMISSIONS"
	ErrCodeInvalidHandoffEdge          = "INVALID_HANDOFF_EDGE"
	ErrCodeInvalidGlobalKBRef          = "INVALID_GLOBAL_KB_REF"
	ErrCodeInvalidSourceDocRef         = "INVALID_SOURCE_DOC_REF"
)

// GlobalKBOverridePolicy controls whether a tenant-level global rule doc is a mandatory redline or overridable default.
type GlobalKBOverridePolicy string

const (
	GlobalKBPolicyLocked      GlobalKBOverridePolicy = "locked"
	GlobalKBPolicyOverridable GlobalKBOverridePolicy = "overridable"
)

// GlobalKBRef declares a BusinessPack reference to a tenant-level Global Knowledge Document (data-model.md §6).
type GlobalKBRef struct {
	DocID              string                 `yaml:"doc_id" json:"doc_id"`
	BaseRevision       int                    `yaml:"base_revision" json:"base_revision"`
	OverridePolicy     GlobalKBOverridePolicy `yaml:"override_policy,omitempty" json:"override_policy,omitempty"`
	LinkedCapabilities []string               `yaml:"linked_capabilities,omitempty" json:"linked_capabilities,omitempty"`
}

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
	Manifest      Manifest                    `yaml:"manifest" json:"manifest"`
	ConnectorRefs []string                    `yaml:"connector_refs,omitempty" json:"connector_refs,omitempty"`
	PackRefs      []PackRef                   `yaml:"pack_refs,omitempty" json:"pack_refs,omitempty"`
	GlobalKBRefs  []GlobalKBRef               `yaml:"global_kb_refs,omitempty" json:"global_kb_refs,omitempty"`
	Connectors    map[string]SystemConnector  `yaml:"connectors,omitempty" json:"connectors,omitempty"`
	AssetPolicies map[string]AssetPolicy      `yaml:"asset_policies,omitempty" json:"asset_policies,omitempty"`
	Capabilities  map[string]Capability       `yaml:"capabilities" json:"capabilities"`
	Exports       map[string]ExportedNode     `yaml:"exports,omitempty" json:"exports,omitempty"`
	Surfaces      map[string]A2UISurface      `yaml:"surfaces,omitempty" json:"surfaces,omitempty"`
	KnowledgeDocs map[string]KnowledgeDocSpec `yaml:"knowledge_docs,omitempty" json:"knowledge_docs,omitempty"`
	Triggers      []TriggerSpec               `yaml:"triggers,omitempty" json:"triggers,omitempty"`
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

// PermissionRequirement binds a capability, export, knowledge doc, or approval gate directly to federated permission keys.
type PermissionRequirement struct {
	ConnectorID string   `yaml:"connector_id,omitempty" json:"connector_id,omitempty"`
	Match       string   `yaml:"match,omitempty" json:"match,omitempty"` // "ALL" (default) | "ANY"
	Keys        []string `yaml:"keys,omitempty" json:"keys,omitempty"`
}

// UnmarshalYAML accepts either a structured PermissionRequirement mapping or a shorthand list of permission keys.
func (p *PermissionRequirement) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.SequenceNode {
		var keys []string
		if err := value.Decode(&keys); err != nil {
			return err
		}
		p.Keys = keys
		if p.Match == "" {
			p.Match = "ALL"
		}
		return nil
	}
	type plain PermissionRequirement
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	*p = PermissionRequirement(decoded)
	return nil
}

// UnmarshalJSON accepts either a structured PermissionRequirement object or a shorthand JSON array of permission keys.
func (p *PermissionRequirement) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var keys []string
		if err := json.Unmarshal(trimmed, &keys); err != nil {
			return err
		}
		p.Keys = keys
		if p.Match == "" {
			p.Match = "ALL"
		}
		return nil
	}
	type plain PermissionRequirement
	var decoded plain
	if err := json.Unmarshal(trimmed, &decoded); err != nil {
		return err
	}
	*p = PermissionRequirement(decoded)
	return nil
}

// QualifiedKeys returns every permission key normalized as "<connector_id>::<key>" when ConnectorID is set
// and the key does not already include "::".
func (p PermissionRequirement) QualifiedKeys() []string {
	out := make([]string, 0, len(p.Keys))
	conn := strings.TrimSpace(p.ConnectorID)
	for _, k := range p.Keys {
		trimmed := strings.TrimSpace(k)
		if trimmed == "" {
			continue
		}
		if conn != "" && !strings.Contains(trimmed, "::") {
			out = append(out, conn+"::"+trimmed)
		} else {
			out = append(out, trimmed)
		}
	}
	return out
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
	Entities              []string              `yaml:"entities,omitempty" json:"entities,omitempty"`
	RequiredPermissions   PermissionRequirement `yaml:"required_permissions,omitempty" json:"required_permissions,omitempty"`
	ApprovalPermissions   PermissionRequirement `yaml:"approval_permissions,omitempty" json:"approval_permissions,omitempty"`
	InputSchema           map[string]any        `yaml:"input_schema,omitempty" json:"input_schema,omitempty"`
	QueryPipeline         *PipelineSpec         `yaml:"query_pipeline,omitempty" json:"query_pipeline,omitempty"`
	SurfaceID             string                `yaml:"surface_id,omitempty" json:"surface_id,omitempty"`
	AssetPolicy           string                `yaml:"asset_policy,omitempty" json:"asset_policy,omitempty"`
	AtomicActions         []AtomicActionSpec    `yaml:"atomic_actions,omitempty" json:"atomic_actions,omitempty"`
	Guardrails            []GuardrailRule       `yaml:"guardrails,omitempty" json:"guardrails,omitempty"`
	HandoffEdges          []HandoffEdge         `yaml:"handoff_edges,omitempty" json:"handoff_edges,omitempty"`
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

// PackRef declares a cross-pack dependency on another BusinessPack with a semver range constraint.
type PackRef struct {
	PackID      string `yaml:"pack_id" json:"pack_id"`
	Version     string `yaml:"version,omitempty" json:"version,omitempty"`
	SemverRange string `yaml:"semver_range,omitempty" json:"semver_range,omitempty"`
	Alias       string `yaml:"alias,omitempty" json:"alias,omitempty"`
}

// Constraint returns the configured semver range constraint (preferring SemverRange over Version).
func (r PackRef) Constraint() string {
	if s := strings.TrimSpace(r.SemverRange); s != "" {
		return s
	}
	return strings.TrimSpace(r.Version)
}

// RefName returns the local reference identifier (Alias if set, otherwise PackID).
func (r PackRef) RefName() string {
	if a := strings.TrimSpace(r.Alias); a != "" {
		return a
	}
	return strings.TrimSpace(r.PackID)
}

// ExportedNode declares a named read-only PipelineSpec contract exposed by this pack for cross-pack reuse.
type ExportedNode struct {
	ID                  string                `yaml:"id,omitempty" json:"id,omitempty"`
	Name                string                `yaml:"name,omitempty" json:"name,omitempty"`
	Description         string                `yaml:"description,omitempty" json:"description,omitempty"`
	InputSchema         map[string]any        `yaml:"input_schema,omitempty" json:"input_schema,omitempty"`
	OutputSchema        map[string]any        `yaml:"output_schema,omitempty" json:"output_schema,omitempty"`
	RequiredPermissions PermissionRequirement `yaml:"required_permissions,omitempty" json:"required_permissions,omitempty"`
	Pipeline            *PipelineSpec         `yaml:"pipeline,omitempty" json:"pipeline,omitempty"`
	CapabilityID        string                `yaml:"capability_id,omitempty" json:"capability_id,omitempty"`
	SampleResponse      map[string]any        `yaml:"sample_response,omitempty" json:"sample_response,omitempty"`
}

// KnowledgeDocSpec defines a permission-governed Rule KB Markdown document bundled in knowledge/*.md.
type KnowledgeDocSpec struct {
	DocID               string                `yaml:"doc_id" json:"doc_id"`
	Title               string                `yaml:"title,omitempty" json:"title,omitempty"`
	BaseRevision        int                   `yaml:"base_revision,omitempty" json:"base_revision,omitempty"`
	RequiredPermissions PermissionRequirement `yaml:"required_permissions" json:"required_permissions"`
	DataScopes          []string              `yaml:"data_scopes,omitempty" json:"data_scopes,omitempty"`
	LinkedEntities      []string              `yaml:"linked_entities,omitempty" json:"linked_entities,omitempty"`
	LinkedCapabilities  []string              `yaml:"linked_capabilities,omitempty" json:"linked_capabilities,omitempty"`
	Anchors             []string              `yaml:"anchors,omitempty" json:"anchors,omitempty"`
	Content             string                `yaml:"content,omitempty" json:"content,omitempty"`
	SourcePath          string                `yaml:"source_path,omitempty" json:"source_path,omitempty"`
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
	PackRef     string            `yaml:"pack_ref,omitempty" json:"pack_ref,omitempty"`
	ExportID    string            `yaml:"export_id,omitempty" json:"export_id,omitempty"`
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

// A2UIComponentNode represents a tree node inside a frozen A2UISurface template.
type A2UIComponentNode struct {
	ID       string              `yaml:"id" json:"id"`
	Type     string              `yaml:"type" json:"type"`
	Props    map[string]any      `yaml:"props,omitempty" json:"props,omitempty"`
	Bind     string              `yaml:"bind,omitempty" json:"bind,omitempty"`
	Children []A2UIComponentNode `yaml:"children,omitempty" json:"children,omitempty"`
}

// A2UISurfaceAction declares an interactive action button on an A2UISurface template.
type A2UISurfaceAction struct {
	ID              string `yaml:"id" json:"id"`
	Label           string `yaml:"label" json:"label"`
	Variant         string `yaml:"variant,omitempty" json:"variant,omitempty"`
	ActionType      string `yaml:"action_type" json:"action_type"`
	RequiresConfirm bool   `yaml:"requires_confirm,omitempty" json:"requires_confirm,omitempty"`
	ConfirmTitle    string `yaml:"confirm_title,omitempty" json:"confirm_title,omitempty"`
	ConfirmMessage  string `yaml:"confirm_message,omitempty" json:"confirm_message,omitempty"`
}

// A2UISurface defines a frozen declarative UI template whose DataModel is updated at runtime.
type A2UISurface struct {
	ID           string              `yaml:"id,omitempty" json:"id,omitempty"`
	Version      string              `yaml:"version,omitempty" json:"version,omitempty"`
	Title        string              `yaml:"title,omitempty" json:"title,omitempty"`
	Catalog      string              `yaml:"catalog,omitempty" json:"catalog,omitempty"`
	Root         *A2UIComponentNode  `yaml:"root,omitempty" json:"root,omitempty"`
	Actions      []A2UISurfaceAction `yaml:"actions,omitempty" json:"actions,omitempty"`
	Components   []map[string]any    `yaml:"components,omitempty" json:"components,omitempty"`
	CustomWidget *CustomWidgetSpec   `yaml:"custom_widget,omitempty" json:"custom_widget,omitempty"`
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

// PackDepsLock is stored in pack-deps.lock.yaml to support offline cross-pack contract & cycle verification.
type PackDepsLock struct {
	LockVersion int                     `yaml:"lock_version,omitempty" json:"lock_version,omitempty"`
	GeneratedAt string                  `yaml:"generated_at,omitempty" json:"generated_at,omitempty"`
	Packs       map[string]LockedPack   `yaml:"packs,omitempty" json:"packs,omitempty"`
	Exports     map[string]LockedExport `yaml:"exports,omitempty" json:"exports,omitempty"`
}

// LockedPack snapshots a resolved external pack's version, transitive dependencies, and exported nodes.
type LockedPack struct {
	PackID       string                  `yaml:"pack_id,omitempty" json:"pack_id,omitempty"`
	Version      string                  `yaml:"version,omitempty" json:"version,omitempty"`
	Dependencies []string                `yaml:"dependencies,omitempty" json:"dependencies,omitempty"`
	PackRefs     []PackRef               `yaml:"pack_refs,omitempty" json:"pack_refs,omitempty"`
	Exports      map[string]LockedExport `yaml:"exports,omitempty" json:"exports,omitempty"`
}

// LockedExport snapshots an external ExportedNode's contract, permissions, and sample response.
type LockedExport struct {
	PackID              string                `yaml:"pack_id,omitempty" json:"pack_id,omitempty"`
	ExportID            string                `yaml:"export_id,omitempty" json:"export_id,omitempty"`
	Version             string                `yaml:"version,omitempty" json:"version,omitempty"`
	Name                string                `yaml:"name,omitempty" json:"name,omitempty"`
	Description         string                `yaml:"description,omitempty" json:"description,omitempty"`
	InputSchema         map[string]any        `yaml:"input_schema,omitempty" json:"input_schema,omitempty"`
	OutputSchema        map[string]any        `yaml:"output_schema,omitempty" json:"output_schema,omitempty"`
	RequiredPermissions PermissionRequirement `yaml:"required_permissions,omitempty" json:"required_permissions,omitempty"`
	SampleResponse      map[string]any        `yaml:"sample_response,omitempty" json:"sample_response,omitempty"`
	Dependencies        []string              `yaml:"dependencies,omitempty" json:"dependencies,omitempty"`
}

// ValidateOptions configures static pack validation behavior.
type ValidateOptions struct {
	// DraftMode allows omitted or 0.0.0-draft manifest.version during Studio authoring.
	DraftMode bool
	// DepsLock supplies offline cross-pack export contracts and transitive dependency edges.
	DepsLock *PackDepsLock
}
