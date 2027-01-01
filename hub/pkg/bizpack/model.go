package bizpack

import (
	"strings"

	"github.com/cfj1996/flowlang"
)

const APIVersionV02 = "bizpack.fde.dev/v0.2"

const (
	KindPack          = "pack"
	KindShared        = "shared"
	KindRequest       = "request"
	KindUploadChannel = "upload_channel"
	KindValueSet      = "value_set"
	KindObject        = "object"
	KindMapping       = "mapping"
	KindOperation     = "operation"
	KindUISection     = "ui_section"
	KindUIView        = "ui_view"
	KindEvidence      = "evidence"
	KindConflict      = "conflict"
	KindExport        = "export"
	KindDependency    = "dependency"
	KindPackLock      = "pack_lock"
)

// SharedCanonicalID resolves a sub-item key defined inside a `kind: shared` resource
// into its canonical `<ns>.<subKey>` identifier. If subKey already contains '.',
// it is returned unchanged; otherwise `<ns>` is the prefix before the last '.' of sharedID.
func SharedCanonicalID(sharedID, subKey string) string {
	if strings.Contains(subKey, ".") {
		return subKey
	}
	if idx := strings.LastIndex(sharedID, "."); idx > 0 {
		return sharedID[:idx] + "." + subKey
	}
	if sharedID != "" {
		return sharedID + "." + subKey
	}
	return subKey
}

// Pack holds all 6 layers of a BizPack v0.2 specification plus its manifest.
type Pack struct {
	Manifest        Manifest                                  `yaml:"manifest" json:"manifest"`
	Shared          []Shared                                  `yaml:"shared,omitempty" json:"shared"`
	Requests        []Request                                 `yaml:"requests,omitempty" json:"requests"`
	UploadChannels  []UploadChannel                           `yaml:"upload_channels,omitempty" json:"upload_channels"`
	ValueSets       []ValueSet                                `yaml:"value_sets,omitempty" json:"value_sets"`
	Objects         []Object                                  `yaml:"objects,omitempty" json:"objects"`
	Mappings        []Mapping                                 `yaml:"mappings,omitempty" json:"mappings"`
	Operations      []Operation                               `yaml:"operations,omitempty" json:"operations"`
	UISections      []UISection                               `yaml:"ui_sections,omitempty" json:"ui_sections"`
	UIViews         []UIView                                  `yaml:"ui_views,omitempty" json:"ui_views,omitempty"`
	Evidence        []Evidence                                `yaml:"evidence,omitempty" json:"evidence"`
	Conflicts       []Conflict                                `yaml:"conflicts,omitempty" json:"conflicts"`
	APIFiles        map[string]string                         `yaml:"-" json:"api_files,omitempty"`
	FnFiles         map[string]string                         `yaml:"-" json:"fn_files,omitempty"`
	FlowFiles       map[string]string                         `yaml:"-" json:"flow_files,omitempty"`
	VendorFiles     map[string]string                         `yaml:"-" json:"vendor_files,omitempty"`
	Lock            *PackLock                                 `yaml:"-" json:"lock,omitempty"`
	CapabilityStubs map[string]flowlang.CapabilityPackageStub `yaml:"-" json:"capability_stubs,omitempty"`
	Sources         map[string]string                         `yaml:"-" json:"-"`
}

func (p *Pack) recordSource(kind, id, sourcePath string) {
	if p.Sources == nil {
		p.Sources = make(map[string]string)
	}
	key := kind + ":" + id
	if _, exists := p.Sources[key]; !exists {
		p.Sources[key] = sourcePath
	}
}

// Manifest represents `pack.yaml` (`kind: pack`).
type Manifest struct {
	APIVersion    string       `yaml:"apiVersion" json:"apiVersion"`
	Kind          string       `yaml:"kind" json:"kind"`
	ID            string       `yaml:"id" json:"id"`
	Version       string       `yaml:"version" json:"version"`
	SecurityEpoch int          `yaml:"security_epoch" json:"security_epoch"`
	Title         string       `yaml:"title,omitempty" json:"title,omitempty"`
	Description   string       `yaml:"description,omitempty" json:"description,omitempty"`
	Includes      []string     `yaml:"includes,omitempty" json:"includes,omitempty"`
	Scope         []ScopeItem  `yaml:"scope,omitempty" json:"scope,omitempty"`
	Auth          AuthConfig   `yaml:"auth" json:"auth"`
	Defaults      PackDefaults            `yaml:"defaults,omitempty" json:"defaults,omitempty"`
	Connectors    map[string]ConnectorDef    `yaml:"connectors,omitempty" json:"connectors,omitempty"`
	Limits        PackLimits                 `yaml:"limits,omitempty" json:"limits,omitempty"`
	FlowLang      *FlowLangWorkspaceConfig   `yaml:"flowlang,omitempty" json:"flowlang,omitempty"`
	Dependencies  map[string]PackDependency  `yaml:"dependencies,omitempty" json:"dependencies,omitempty"`
	Exports       map[string]PackExportEntry `yaml:"exports,omitempty" json:"exports,omitempty"`
}

// AuthBinding declares structured credential delivery (NEVER evaluated as a general expression).
// Strictly separates per-user OAuth tokens (`user_oauth`) from shared tenant secrets (`tenant_secret`).
type AuthBinding struct {
	Source string `yaml:"source" json:"source"`                     // "user_oauth" | "tenant_secret"
	Key    string `yaml:"key,omitempty" json:"key,omitempty"`       // credential slot key, defaults to "token"
	In     string `yaml:"in" json:"in"`                             // "header" | "query" | "body" ("path" forbidden)
	Name   string `yaml:"name" json:"name"`                         // header name, query param, or JSON body field
	Prefix string `yaml:"prefix,omitempty" json:"prefix,omitempty"` // optional prefix such as "Bearer " or ""
}

// ConnectorDef groups an upstream system's base URL slot, default headers, and credential delivery.
type ConnectorDef struct {
	BaseURLSlot    string            `yaml:"base_url_slot,omitempty" json:"base_url_slot,omitempty"`
	HeadersProfile string            `yaml:"headers_profile,omitempty" json:"headers_profile,omitempty"`
	Headers        map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	AuthBinding    *AuthBinding      `yaml:"auth_binding,omitempty" json:"auth_binding,omitempty"`
}

type ScopeItem struct {
	ID     string `yaml:"id" json:"id"`
	Menu   string `yaml:"menu" json:"menu"`
	Status string `yaml:"status" json:"status"`
	Phase  int    `yaml:"phase,omitempty" json:"phase,omitempty"`
	Note   string `yaml:"note,omitempty" json:"note,omitempty"`
}

type AuthConfig struct {
	Type                  string       `yaml:"type" json:"type"`
	RequiredScopes        []string     `yaml:"required_scopes,omitempty" json:"required_scopes,omitempty"`
	PermissionKeysRequest string       `yaml:"permission_keys_request,omitempty" json:"permission_keys_request,omitempty"`
	UserIDExpr            string       `yaml:"user_id_expr,omitempty" json:"user_id_expr,omitempty"`
	KeysExpr              string       `yaml:"keys_expr,omitempty" json:"keys_expr,omitempty"`
	PermissionCacheTTLS   int          `yaml:"permission_cache_ttl_s,omitempty" json:"permission_cache_ttl_s,omitempty"`
	AuthBinding           *AuthBinding `yaml:"auth_binding,omitempty" json:"auth_binding,omitempty"`
}

type PackDefaults struct {
	Envelope       string `yaml:"envelope,omitempty" json:"envelope,omitempty"`
	HeadersProfile string `yaml:"headers_profile,omitempty" json:"headers_profile,omitempty"`
}

type PackLimits struct {
	ComposeMaxDepth     int `yaml:"compose_max_depth,omitempty" json:"compose_max_depth,omitempty"`
	ForeachMax          int `yaml:"foreach_max,omitempty" json:"foreach_max,omitempty"`
	MaxWritesPerConfirm int `yaml:"max_writes_per_confirm,omitempty" json:"max_writes_per_confirm,omitempty"`
	QueryPageMax        int `yaml:"query_page_max,omitempty" json:"query_page_max,omitempty"`
	MaxResponseBytes    int `yaml:"max_response_bytes,omitempty" json:"max_response_bytes,omitempty"`
	LLMMaxBytes         int `yaml:"llm_max_bytes,omitempty" json:"llm_max_bytes,omitempty"`
	LLMMaxRows          int `yaml:"llm_max_rows,omitempty" json:"llm_max_rows,omitempty"`
}

// SchemaDef represents the JSON Schema 2020-12 subset plus BizPack decimal/UI/context extensions.
type SchemaDef struct {
	Ref                  string               `yaml:"$ref,omitempty" json:"$ref,omitempty"`
	Type                 string               `yaml:"type,omitempty" json:"type,omitempty"`
	Title                string               `yaml:"title,omitempty" json:"title,omitempty"`
	Description          string               `yaml:"description,omitempty" json:"description,omitempty"`
	Format               string               `yaml:"format,omitempty" json:"format,omitempty"`
	Pattern              string               `yaml:"pattern,omitempty" json:"pattern,omitempty"`
	Default              any                  `yaml:"default,omitempty" json:"default,omitempty"`
	Scale                *int                 `yaml:"scale,omitempty" json:"scale,omitempty"`
	Min                  string               `yaml:"min,omitempty" json:"min,omitempty"`
	Max                  string               `yaml:"max,omitempty" json:"max,omitempty"`
	Minimum              *float64             `yaml:"minimum,omitempty" json:"minimum,omitempty"`
	Maximum              *float64             `yaml:"maximum,omitempty" json:"maximum,omitempty"`
	MinLength            *int                 `yaml:"minLength,omitempty" json:"minLength,omitempty"`
	MaxLength            *int                 `yaml:"maxLength,omitempty" json:"maxLength,omitempty"`
	MinItems             *int                 `yaml:"minItems,omitempty" json:"minItems,omitempty"`
	MaxItems             *int                 `yaml:"maxItems,omitempty" json:"maxItems,omitempty"`
	Unit                 string               `yaml:"unit,omitempty" json:"unit,omitempty"`
	Enum                 []any                `yaml:"enum,omitempty" json:"enum,omitempty"`
	Required             []string             `yaml:"required,omitempty" json:"required,omitempty"`
	AdditionalProperties *bool                `yaml:"additionalProperties,omitempty" json:"additionalProperties,omitempty"`
	Nullable             bool                 `yaml:"nullable,omitempty" json:"nullable,omitempty"`
	Properties           map[string]SchemaDef `yaml:"properties,omitempty" json:"properties,omitempty"`
	Items                *SchemaDef           `yaml:"items,omitempty" json:"items,omitempty"`
	Sensitivity          string               `yaml:"sensitivity,omitempty" json:"sensitivity,omitempty"`
	OpaqueToLLM          bool                 `yaml:"opaque_to_llm,omitempty" json:"opaque_to_llm,omitempty"`
	XLabels              map[string]string    `yaml:"x-labels,omitempty" json:"x-labels,omitempty"`
	XAliases             map[string][]string  `yaml:"x-aliases,omitempty" json:"x-aliases,omitempty"`
	XUploadChannel       string               `yaml:"x-upload-channel,omitempty" json:"x-upload-channel,omitempty"`
	XFromContext         string               `yaml:"x-from-context,omitempty" json:"x-from-context,omitempty"`
	XFromUpstream        *UpstreamBinding     `yaml:"x-from-upstream,omitempty" json:"x-from-upstream,omitempty"`
}

type UpstreamBinding struct {
	Aspect      string `yaml:"aspect" json:"aspect"`
	OutputField string `yaml:"output_field" json:"output_field"`
}

// Shared represents Layer 1 (`kind: shared`).
type Shared struct {
	APIVersion      string                       `yaml:"apiVersion" json:"apiVersion"`
	Kind            string                       `yaml:"kind" json:"kind"`
	ID              string                       `yaml:"id" json:"id"`
	Types           map[string]SchemaDef         `yaml:"types,omitempty" json:"types,omitempty"`
	Codecs          map[string]CodecDef          `yaml:"codecs,omitempty" json:"codecs,omitempty"`
	ContextParams   map[string]ContextParamDef   `yaml:"context_params,omitempty" json:"context_params,omitempty"`
	HeadersProfiles map[string]map[string]string `yaml:"headers_profiles,omitempty" json:"headers_profiles,omitempty"`
	Envelopes       map[string]EnvelopeDef       `yaml:"envelopes,omitempty" json:"envelopes,omitempty"`
	Paginations     map[string]PaginationDef     `yaml:"paginations,omitempty" json:"paginations,omitempty"`
	Exprs           map[string]ExprMacroDef      `yaml:"exprs,omitempty" json:"exprs,omitempty"`
}

type CodecDef struct {
	Wire   string         `yaml:"wire" json:"wire"`
	Domain string         `yaml:"domain" json:"domain"`
	Scale  int            `yaml:"scale,omitempty" json:"scale,omitempty"`
	Factor int64          `yaml:"factor,omitempty" json:"factor,omitempty"`
	Map    map[string]any `yaml:"map,omitempty" json:"map,omitempty"`
	Format string         `yaml:"format,omitempty" json:"format,omitempty"`
	TZ     string         `yaml:"tz,omitempty" json:"tz,omitempty"`
}

type ContextParamDef struct {
	Header      string `yaml:"header,omitempty" json:"header,omitempty"`
	Query       string `yaml:"query,omitempty" json:"query,omitempty"`
	Required    bool   `yaml:"required,omitempty" json:"required,omitempty"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
}

type EnvelopeDef struct {
	Success string              `yaml:"success" json:"success"`
	Data    string              `yaml:"data" json:"data"`
	Error   string              `yaml:"error,omitempty" json:"error,omitempty"`
	Errors  []EnvelopeErrorRule `yaml:"errors,omitempty" json:"errors,omitempty"`
}

type EnvelopeErrorRule struct {
	When      string `yaml:"when" json:"when"`
	Category  string `yaml:"category" json:"category"`
	Retryable bool   `yaml:"retryable" json:"retryable"`
}

type PaginationDef struct {
	Style          string `yaml:"style" json:"style"`
	In             string `yaml:"in" json:"in"`
	Base           *int   `yaml:"base,omitempty" json:"base,omitempty"`
	PageParam      string `yaml:"page_param,omitempty" json:"page_param,omitempty"`
	OffsetParam    string `yaml:"offset_param,omitempty" json:"offset_param,omitempty"`
	CursorParam    string `yaml:"cursor_param,omitempty" json:"cursor_param,omitempty"`
	SizeParam      string `yaml:"size_param,omitempty" json:"size_param,omitempty"`
	MaxSize        int    `yaml:"max_size,omitempty" json:"max_size,omitempty"`
	ItemsExpr      string `yaml:"items_expr" json:"items_expr"`
	TotalExpr      string `yaml:"total_expr,omitempty" json:"total_expr,omitempty"`
	NextCursorExpr string `yaml:"next_cursor_expr,omitempty" json:"next_cursor_expr,omitempty"`
}

type ExprMacroDef struct {
	Params []ExprParamDef `yaml:"params,omitempty" json:"params,omitempty"`
	Expr   string         `yaml:"expr" json:"expr"`
}

type ExprParamDef struct {
	Name string `yaml:"name" json:"name"`
	Type string `yaml:"type" json:"type"`
}

// Request represents Layer 2 HTTP request (`kind: request`).
type Request struct {
	APIVersion     string            `yaml:"apiVersion" json:"apiVersion"`
	Kind           string            `yaml:"kind" json:"kind"`
	ID             string            `yaml:"id" json:"id"`
	Effect         string            `yaml:"effect" json:"effect"`
	Method         string            `yaml:"method" json:"method"`
	Path           string            `yaml:"path" json:"path"`
	PathParams     map[string]string `yaml:"path_params,omitempty" json:"path_params,omitempty"`
	Connector      string            `yaml:"connector,omitempty" json:"connector,omitempty"`
	AuthBinding    *AuthBinding      `yaml:"auth_binding,omitempty" json:"auth_binding,omitempty"`
	ContentType    string            `yaml:"content_type,omitempty" json:"content_type,omitempty"`
	HeadersProfile string            `yaml:"headers_profile,omitempty" json:"headers_profile,omitempty"`
	Headers        map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	Envelope       string            `yaml:"envelope,omitempty" json:"envelope,omitempty"`
	Pagination     string            `yaml:"pagination,omitempty" json:"pagination,omitempty"`
	Idempotency    *IdempotencySpec  `yaml:"idempotency,omitempty" json:"idempotency,omitempty"`
	Batch          *BatchSpec        `yaml:"batch,omitempty" json:"batch,omitempty"`
	Params         *SchemaDef        `yaml:"params,omitempty" json:"params,omitempty"`
	Query          map[string]string `yaml:"query,omitempty" json:"query,omitempty"`
	Body           *RequestBody      `yaml:"body,omitempty" json:"body,omitempty"`
	Response       *RequestResponse  `yaml:"response,omitempty" json:"response,omitempty"`
	Evidence       []string          `yaml:"evidence,omitempty" json:"evidence,omitempty"`
}

type IdempotencySpec struct {
	Mode string `yaml:"mode" json:"mode"`
	Key  string `yaml:"key,omitempty" json:"key,omitempty"`
}

type BatchSpec struct {
	MaxSize    int    `yaml:"max_size,omitempty" json:"max_size,omitempty"`
	ItemsField string `yaml:"items_field,omitempty" json:"items_field,omitempty"`
}

type RequestBody struct {
	OmitIfNull bool              `yaml:"omit_if_null,omitempty" json:"omit_if_null,omitempty"`
	Fields     map[string]string `yaml:"fields,omitempty" json:"fields,omitempty"`
	RawExpr    string            `yaml:"raw_expr,omitempty" json:"raw_expr,omitempty"`
}

type RequestResponse struct {
	Mapping     string     `yaml:"mapping,omitempty" json:"mapping,omitempty"`
	ItemMapping string     `yaml:"item_mapping,omitempty" json:"item_mapping,omitempty"`
	KeepRaw     bool       `yaml:"keep_raw,omitempty" json:"keep_raw,omitempty"`
	DataSchema  *SchemaDef `yaml:"data_schema,omitempty" json:"data_schema,omitempty"`
}

// UploadChannel represents Layer 2 stateless file upload channel (`kind: upload_channel`).
type UploadChannel struct {
	APIVersion     string            `yaml:"apiVersion" json:"apiVersion"`
	Kind           string            `yaml:"kind" json:"kind"`
	ID             string            `yaml:"id" json:"id"`
	Style          string            `yaml:"style" json:"style"`
	PresignRequest string            `yaml:"presign_request,omitempty" json:"presign_request,omitempty"`
	UploadRequest  string            `yaml:"upload_request,omitempty" json:"upload_request,omitempty"`
	Accept         []string          `yaml:"accept,omitempty" json:"accept,omitempty"`
	MaxMB          int               `yaml:"max_mb,omitempty" json:"max_mb,omitempty"`
	MaxCount       int               `yaml:"max_count,omitempty" json:"max_count,omitempty"`
	UploadURLExpr  string            `yaml:"upload_url_expr,omitempty" json:"upload_url_expr,omitempty"`
	Headers        map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	FormFields     map[string]string `yaml:"form_fields,omitempty" json:"form_fields,omitempty"`
	FileField      string            `yaml:"file_field,omitempty" json:"file_field,omitempty"`
	ObjectURLExpr  string            `yaml:"object_url_expr,omitempty" json:"object_url_expr,omitempty"`
	Evidence       []string          `yaml:"evidence,omitempty" json:"evidence,omitempty"`
}

// ValueSet represents Layer 2 dynamic remote dictionary (`kind: value_set`).
type ValueSet struct {
	APIVersion      string   `yaml:"apiVersion" json:"apiVersion"`
	Kind            string   `yaml:"kind" json:"kind"`
	ID              string   `yaml:"id" json:"id"`
	Mode            string   `yaml:"mode,omitempty" json:"mode,omitempty"` // flat | search | tree_lazy | cascader
	LoadRequest     string   `yaml:"load_request" json:"load_request"`
	SearchRequest   string   `yaml:"search_request,omitempty" json:"search_request,omitempty"`
	ResolveRequest  string   `yaml:"resolve_request,omitempty" json:"resolve_request,omitempty"`
	ParentParam     string   `yaml:"parent_param,omitempty" json:"parent_param,omitempty"`
	DependsOn       []string `yaml:"depends_on,omitempty" json:"depends_on,omitempty"`
	ItemsExpr       string   `yaml:"items_expr,omitempty" json:"items_expr,omitempty"`
	ValueExpr       string   `yaml:"value_expr" json:"value_expr"`
	LabelExpr       string   `yaml:"label_expr" json:"label_expr"`
	HasChildrenExpr string   `yaml:"has_children_expr,omitempty" json:"has_children_expr,omitempty"`
	PathExpr        string   `yaml:"path_expr,omitempty" json:"path_expr,omitempty"`
	CacheTTLS       int      `yaml:"cache_ttl_s,omitempty" json:"cache_ttl_s,omitempty"`
	Evidence        []string `yaml:"evidence,omitempty" json:"evidence,omitempty"`
}

// Object represents Layer 3 domain entity (`kind: object`).
type Object struct {
	APIVersion  string                 `yaml:"apiVersion" json:"apiVersion"`
	Kind        string                 `yaml:"kind" json:"kind"`
	ID          string                 `yaml:"id" json:"id"`
	ScopeRef    string                 `yaml:"scope_ref,omitempty" json:"scope_ref,omitempty"`
	Title       string                 `yaml:"title,omitempty" json:"title,omitempty"`
	Description string                 `yaml:"description,omitempty" json:"description,omitempty"`
	Identity    ObjectIdentity         `yaml:"identity" json:"identity"`
	Tree        *ObjectTree            `yaml:"tree,omitempty" json:"tree,omitempty"`
	Fields      map[string]SchemaDef   `yaml:"fields,omitempty" json:"fields,omitempty"`
	Relations   map[string]RelationDef `yaml:"relations,omitempty" json:"relations,omitempty"`
	Evidence    []string               `yaml:"evidence,omitempty" json:"evidence,omitempty"`
}

type ObjectIdentity struct {
	Key            string   `yaml:"key" json:"key"`
	Display        string   `yaml:"display,omitempty" json:"display,omitempty"`
	MatchFields    []string `yaml:"match_fields,omitempty" json:"match_fields,omitempty"`
	DisambiguateBy []string `yaml:"disambiguate_by,omitempty" json:"disambiguate_by,omitempty"`
	SummaryFields  []string `yaml:"summary_fields,omitempty" json:"summary_fields,omitempty"`
}

type ObjectTree struct {
	ParentField   string `yaml:"parent_field,omitempty" json:"parent_field,omitempty"`
	ChildrenField string `yaml:"children_field,omitempty" json:"children_field,omitempty"`
	PathSeparator string `yaml:"path_separator,omitempty" json:"path_separator,omitempty"`
	Selectable    string `yaml:"selectable,omitempty" json:"selectable,omitempty"`
}

type RelationDef struct {
	To             string            `yaml:"to" json:"to"`
	Cardinality    string            `yaml:"cardinality" json:"cardinality"`
	LoadRequest    string            `yaml:"load_request,omitempty" json:"load_request,omitempty"`
	Bind           map[string]string `yaml:"bind,omitempty" json:"bind,omitempty"`
	OutOfScope     bool              `yaml:"out_of_scope,omitempty" json:"out_of_scope,omitempty"`
	FallbackHint   string            `yaml:"fallback_hint,omitempty" json:"fallback_hint,omitempty"`
	LegacyPagePath string            `yaml:"legacy_page_path,omitempty" json:"legacy_page_path,omitempty"`
}

// Mapping represents Layer 3 bidirectional wire <-> domain field mapping (`kind: mapping`).
type Mapping struct {
	APIVersion string                  `yaml:"apiVersion" json:"apiVersion"`
	Kind       string                  `yaml:"kind" json:"kind"`
	ID         string                  `yaml:"id" json:"id"`
	Object     string                  `yaml:"object" json:"object"`
	Fields     map[string]FieldMapping `yaml:"fields" json:"fields"`
	Evidence   []string                `yaml:"evidence,omitempty" json:"evidence,omitempty"`
}

type FieldMapping struct {
	Wire    string `yaml:"wire" json:"wire"`
	Codec   string `yaml:"codec,omitempty" json:"codec,omitempty"`
	Default any    `yaml:"default,omitempty" json:"default,omitempty"`
}
