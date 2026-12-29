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
	OpSwitch    StepOp = "switch"
	OpCall      StepOp = "call"
	OpTransform StepOp = "transform"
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
	ErrCodeQueryMutationForbidden      = "QUERY_MUTATION_FORBIDDEN"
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
	ConnectorKind      ConnectorKind           `yaml:"connector_kind,omitempty" json:"connector_kind,omitempty"`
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

// EndpointSpec defines an allowlisted relative HTTP endpoint under a SystemConnector.
type EndpointSpec struct {
	ID                  string                        `yaml:"id,omitempty" json:"id,omitempty"`
	Method              string                        `yaml:"method" json:"method"`
	Path                string                        `yaml:"path" json:"path"`
	Kind                EndpointKind                  `yaml:"kind" json:"kind"`
	ReadOnlyConfirmed   bool                          `yaml:"read_only_confirmed,omitempty" json:"read_only_confirmed,omitempty"`
	Idempotent          bool                          `yaml:"idempotent,omitempty" json:"idempotent,omitempty"`
	Timeout             string                        `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Headers             map[string]string             `yaml:"headers,omitempty" json:"headers,omitempty"`
	Description         string                        `yaml:"description,omitempty" json:"description,omitempty"`
	RequiredPermissions *PermissionRequirement        `yaml:"required_permissions,omitempty" json:"required_permissions,omitempty"`
	SuccessCodes        []any                         `yaml:"success_codes,omitempty" json:"success_codes,omitempty"`
	SuccessExpr         string                        `yaml:"success_expr,omitempty" json:"success_expr,omitempty"`
	BizCodeExpr         string                        `yaml:"biz_code_expr,omitempty" json:"biz_code_expr,omitempty"`
	BizMsgExpr          string                        `yaml:"biz_msg_expr,omitempty" json:"biz_msg_expr,omitempty"`
	ErrorCatalog        map[string]BusinessErrorEntry `yaml:"error_catalog,omitempty" json:"error_catalog,omitempty"`
}

// PermissionRequirement binds a capability, export, knowledge doc, or approval gate directly to federated permission keys.
type PermissionRequirement struct {
	ConnectorID  string                  `yaml:"connector_id,omitempty" json:"connector_id,omitempty"`
	Match        string                  `yaml:"match,omitempty" json:"match,omitempty"` // "ALL" (default) | "ANY"
	Keys         []string                `yaml:"keys,omitempty" json:"keys,omitempty"`
	Requirements []PermissionRequirement `yaml:"requirements,omitempty" json:"requirements,omitempty"`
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
	seen := make(map[string]struct{}, len(p.Keys))
	out := make([]string, 0, len(p.Keys))
	addKey := func(k string) {
		if k == "" {
			return
		}
		if _, dup := seen[k]; dup {
			return
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	conn := strings.TrimSpace(p.ConnectorID)
	for _, k := range p.Keys {
		trimmed := strings.TrimSpace(k)
		if trimmed == "" {
			continue
		}
		if conn != "" && !strings.Contains(trimmed, "::") {
			addKey(conn + "::" + trimmed)
		} else {
			addKey(trimmed)
		}
	}
	for _, sub := range p.Requirements {
		for _, k := range sub.QualifiedKeys() {
			addKey(k)
		}
	}
	return out
}

// EndpointRef references a single allowlisted (connector_id, endpoint_id) target and optional WriteCallSpec encoding.
type EndpointRef struct {
	ConnectorID   string            `yaml:"connector_id,omitempty" json:"connector_id,omitempty"`
	EndpointID    string            `yaml:"endpoint_id,omitempty" json:"endpoint_id,omitempty"`
	Call          string            `yaml:"call,omitempty" json:"call,omitempty"`
	PathParams    map[string]string `yaml:"path_params,omitempty" json:"path_params,omitempty"`
	QueryParams   map[string]string `yaml:"query_params,omitempty" json:"query_params,omitempty"`
	QueryEncoding string            `yaml:"query_encoding,omitempty" json:"query_encoding,omitempty"` // "" | "uri_component" | "form"
	BodyExpr      string            `yaml:"body_expr,omitempty" json:"body_expr,omitempty"`
	HeadersExpr   map[string]string `yaml:"headers_expr,omitempty" json:"headers_expr,omitempty"`
	Encoding      WriteEncoding     `yaml:"encoding,omitempty" json:"encoding,omitempty"` // "json" | "form" | "multipart" | "query"
	FieldMappings []FieldMapping    `yaml:"field_mappings,omitempty" json:"field_mappings,omitempty"`
}

// Capability is a single governed business unit inside a BusinessPack.
type Capability struct {
	ID                    string                `yaml:"id,omitempty" json:"id,omitempty"`
	Name                  string                `yaml:"name,omitempty" json:"name,omitempty"`
	Description           string                `yaml:"description,omitempty" json:"description,omitempty"`
	Domain                string                `yaml:"domain,omitempty" json:"domain,omitempty"`
	Entities              []string              `yaml:"entities,omitempty" json:"entities,omitempty"`
	ObjectRef             *ObjectRef            `yaml:"object_ref,omitempty" json:"object_ref,omitempty"`
	ExecutionMode         ExecutionMode         `yaml:"execution_mode,omitempty" json:"execution_mode,omitempty"`
	EvidenceTier          EvidenceTier          `yaml:"evidence_tier,omitempty" json:"evidence_tier,omitempty"`
	RequiredPermissions   PermissionRequirement `yaml:"required_permissions,omitempty" json:"required_permissions,omitempty"`
	ApprovalPermissions   PermissionRequirement `yaml:"approval_permissions,omitempty" json:"approval_permissions,omitempty"`
	ApprovalReview        *ApprovalReviewSpec   `yaml:"approval_review,omitempty" json:"approval_review,omitempty"`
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
	ReadbackSpec          *ReadbackSpec         `yaml:"readback_spec,omitempty" json:"readback_spec,omitempty"`
	BusinessObjectKeyExpr string                `yaml:"business_object_key_expr,omitempty" json:"business_object_key_expr,omitempty"`
	Idempotent            bool                  `yaml:"idempotent,omitempty" json:"idempotent,omitempty"`
	DLPRules              []DLPRule             `yaml:"dlp_rules,omitempty" json:"dlp_rules,omitempty"`
	WorkspaceTTLSeconds   int64                 `yaml:"workspace_ttl_seconds,omitempty" json:"workspace_ttl_seconds,omitempty"`
	DeepLinkURL           string                `yaml:"deep_link_url,omitempty" json:"deep_link_url,omitempty"`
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

// PipelineSpec defines a bounded deterministic async orchestration DAG.
type PipelineSpec struct {
	Timeout    string            `yaml:"timeout" json:"timeout"`
	Steps      []StepSpec        `yaml:"steps" json:"steps"`
	Output     map[string]string `yaml:"output,omitempty" json:"output,omitempty"`
	OutputPick []string          `yaml:"output_pick,omitempty" json:"output_pick,omitempty"`
}

// StepSpec defines a single node in a PipelineSpec.
type StepSpec struct {
	ID            string            `yaml:"id" json:"id"`
	Op            StepOp            `yaml:"op" json:"op"`
	ConnectorID   string            `yaml:"connector_id,omitempty" json:"connector_id,omitempty"`
	EndpointID    string            `yaml:"endpoint_id,omitempty" json:"endpoint_id,omitempty"`
	Call          string            `yaml:"call,omitempty" json:"call,omitempty"`
	PackRef       string            `yaml:"pack_ref,omitempty" json:"pack_ref,omitempty"`
	ExportID      string            `yaml:"export_id,omitempty" json:"export_id,omitempty"`
	Params        map[string]string `yaml:"params,omitempty" json:"params,omitempty"`
	BodyExpr      string            `yaml:"body_expr,omitempty" json:"body_expr,omitempty"`
	SourceExpr    string            `yaml:"source_expr,omitempty" json:"source_expr,omitempty"`
	FieldMappings []FieldMapping    `yaml:"field_mappings,omitempty" json:"field_mappings,omitempty"`
	OutputMap     map[string]string `yaml:"output_map,omitempty" json:"output_map,omitempty"`
	OutputPick    []string          `yaml:"output_pick,omitempty" json:"output_pick,omitempty"`
	Steps         []StepSpec        `yaml:"steps,omitempty" json:"steps,omitempty"`
	ItemsExpr     string            `yaml:"items_expr,omitempty" json:"items_expr,omitempty"`
	ItemVar       string            `yaml:"item_var,omitempty" json:"item_var,omitempty"`
	MaxItems      int               `yaml:"max_items,omitempty" json:"max_items,omitempty"`
	Concurrency   int               `yaml:"concurrency,omitempty" json:"concurrency,omitempty"`
	MaxPages      int               `yaml:"max_pages,omitempty" json:"max_pages,omitempty"`
	CursorExpr    string            `yaml:"cursor_expr,omitempty" json:"cursor_expr,omitempty"`
	CursorParam   string            `yaml:"cursor_param,omitempty" json:"cursor_param,omitempty"`
	ItemsPath     string            `yaml:"items_path,omitempty" json:"items_path,omitempty"`
	Cases         []SwitchCase      `yaml:"cases,omitempty" json:"cases,omitempty"`
	Default       []StepSpec        `yaml:"default,omitempty" json:"default,omitempty"`
	Timeout       string            `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Retry         int               `yaml:"retry,omitempty" json:"retry,omitempty"`
	OnError       string            `yaml:"on_error,omitempty" json:"on_error,omitempty"` // "" | "fail" | "fallback"
	Fallback      any               `yaml:"fallback,omitempty" json:"fallback,omitempty"`
}

// SwitchCase is a CEL-guarded branch inside an OpSwitch step.
type SwitchCase struct {
	When  string     `yaml:"when" json:"when"`
	Steps []StepSpec `yaml:"steps" json:"steps"`
}
