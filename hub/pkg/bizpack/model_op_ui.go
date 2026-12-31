package bizpack

// Operation represents Layer 4 declarative business operation (`kind: operation`).
type Operation struct {
	APIVersion     string            `yaml:"apiVersion" json:"apiVersion"`
	Kind           string            `yaml:"kind" json:"kind"`
	ID             string            `yaml:"id" json:"id"`
	Object         string            `yaml:"object,omitempty" json:"object,omitempty"`
	Role           string            `yaml:"role" json:"role"`
	Aspect         string            `yaml:"aspect,omitempty" json:"aspect,omitempty"`
	Domain         string            `yaml:"domain,omitempty" json:"domain,omitempty"`
	Exposure       string            `yaml:"exposure,omitempty" json:"exposure,omitempty"`
	Title          string            `yaml:"title" json:"title"`
	WhenToUse      string            `yaml:"when_to_use,omitempty" json:"when_to_use,omitempty"`
	WhenNotToUse   string            `yaml:"when_not_to_use,omitempty" json:"when_not_to_use,omitempty"`
	Intents        *IntentSpec       `yaml:"intents,omitempty" json:"intents,omitempty"`
	PermissionKeys PermissionKeySet  `yaml:"permission_keys,omitempty" json:"permission_keys,omitempty"`
	Confirm        string            `yaml:"confirm,omitempty" json:"confirm,omitempty"`
	Input          *SchemaDef        `yaml:"input,omitempty" json:"input,omitempty"`
	OutputSchema   *SchemaDef        `yaml:"output_schema,omitempty" json:"output_schema,omitempty"`
	Effects        []OperationEffect `yaml:"effects,omitempty" json:"effects,omitempty"`
	Requires       []Requirement     `yaml:"requires,omitempty" json:"requires,omitempty"`
	Prepare        *PrepareSpec      `yaml:"prepare,omitempty" json:"prepare,omitempty"`
	Rules          []RuleDef         `yaml:"rules,omitempty" json:"rules,omitempty"`
	Precheck       *PrecheckSpec     `yaml:"precheck,omitempty" json:"precheck,omitempty"`
	Commit         *CommitSpec       `yaml:"commit,omitempty" json:"commit,omitempty"`
	Compose        []ComposeStep     `yaml:"compose,omitempty" json:"compose,omitempty"`
	OutputExpr     string            `yaml:"output_expr,omitempty" json:"output_expr,omitempty"`
	OnFailure      string            `yaml:"on_failure,omitempty" json:"on_failure,omitempty"`
	Readback       *ReadbackSpec     `yaml:"readback,omitempty" json:"readback,omitempty"`
	Recommend      []RecommendItem   `yaml:"recommend,omitempty" json:"recommend,omitempty"`
	Evidence       []string          `yaml:"evidence,omitempty" json:"evidence,omitempty"`
	ConfirmedBy    string            `yaml:"confirmed_by,omitempty" json:"confirmed_by,omitempty"`
}

type IntentSpec struct {
	Phrases  []string        `yaml:"phrases,omitempty" json:"phrases,omitempty"`
	NotFor   []string        `yaml:"not_for,omitempty" json:"not_for,omitempty"`
	Examples []IntentExample `yaml:"examples,omitempty" json:"examples,omitempty"`
}

type IntentExample struct {
	Text  string         `yaml:"text" json:"text"`
	Slots map[string]any `yaml:"slots,omitempty" json:"slots,omitempty"`
}

type PermissionKeySet struct {
	AllOf []string `yaml:"all_of,omitempty" json:"all_of,omitempty"`
	AnyOf []string `yaml:"any_of,omitempty" json:"any_of,omitempty"`
}

type OperationEffect struct {
	Kind        string   `yaml:"kind" json:"kind"`
	Object      string   `yaml:"object" json:"object"`
	Aspects     []string `yaml:"aspects,omitempty" json:"aspects,omitempty"`
	ProducesKey string   `yaml:"produces_key,omitempty" json:"produces_key,omitempty"`
}

type Requirement struct {
	ID                  string `yaml:"id" json:"id"`
	SatisfiableByAspect string `yaml:"satisfiable_by_aspect,omitempty" json:"satisfiable_by_aspect,omitempty"`
	RuntimeExpr         string `yaml:"runtime_expr,omitempty" json:"runtime_expr,omitempty"`
	Hint                string `yaml:"hint,omitempty" json:"hint,omitempty"`
}

type PrepareSpec struct {
	When  string        `yaml:"when,omitempty" json:"when,omitempty"`
	Steps []PrepareStep `yaml:"steps,omitempty" json:"steps,omitempty"`
}

type PrepareStep struct {
	ID     string            `yaml:"id" json:"id"`
	When   string            `yaml:"when,omitempty" json:"when,omitempty"`
	Call   string            `yaml:"call,omitempty" json:"call,omitempty"`
	With   map[string]string `yaml:"with,omitempty" json:"with,omitempty"`
	Let    string            `yaml:"let,omitempty" json:"let,omitempty"`
	Select *SelectSpec       `yaml:"select,omitempty" json:"select,omitempty"`
}

type SelectSpec struct {
	From        string `yaml:"from,omitempty" json:"from,omitempty"`
	Where       string `yaml:"where,omitempty" json:"where,omitempty"`
	Cardinality string `yaml:"cardinality,omitempty" json:"cardinality,omitempty"`
	OnEmpty     string `yaml:"on_empty,omitempty" json:"on_empty,omitempty"`
	OnAmbiguous string `yaml:"on_ambiguous,omitempty" json:"on_ambiguous,omitempty"`
}

type RuleDef struct {
	ID          string   `yaml:"id" json:"id"`
	Expr        string   `yaml:"expr" json:"expr"`
	Message     string   `yaml:"message" json:"message"`
	Severity    string   `yaml:"severity,omitempty" json:"severity,omitempty"`
	Evidence    []string `yaml:"evidence,omitempty" json:"evidence,omitempty"`
	ConfirmedBy string   `yaml:"confirmed_by,omitempty" json:"confirmed_by,omitempty"`
}

type PrecheckSpec struct {
	Enabled      *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Mode         string `yaml:"mode,omitempty" json:"mode,omitempty"`
	Step         string `yaml:"step,omitempty" json:"step,omitempty"`
	VersionField string `yaml:"version_field,omitempty" json:"version_field,omitempty"`
	Expect       string `yaml:"expect,omitempty" json:"expect,omitempty"`
}

type CommitSpec struct {
	Mode           string            `yaml:"mode" json:"mode"`
	Call           string            `yaml:"call" json:"call"`
	With           map[string]string `yaml:"with,omitempty" json:"with,omitempty"`
	OutputExpr     string            `yaml:"output_expr,omitempty" json:"output_expr,omitempty"`
	MergeGroup     string            `yaml:"merge_group,omitempty" json:"merge_group,omitempty"`
	DependsOn      []string          `yaml:"depends_on,omitempty" json:"depends_on,omitempty"`
	LoadStep       string            `yaml:"load_step,omitempty" json:"load_step,omitempty"`
	LoadCall       string            `yaml:"load_call,omitempty" json:"load_call,omitempty"`
	LoadWith       map[string]string `yaml:"load_with,omitempty" json:"load_with,omitempty"`
	Patch          []CommitPatch     `yaml:"patch,omitempty" json:"patch,omitempty"`
	PreserveAssert []string          `yaml:"preserve_assert,omitempty" json:"preserve_assert,omitempty"`
	OptimisticLock *OptimisticLock   `yaml:"optimistic_lock,omitempty" json:"optimistic_lock,omitempty"`
}

type CommitPatch struct {
	Path    string `yaml:"path" json:"path"`
	Value   string `yaml:"value" json:"value"`
	MergeBy string `yaml:"merge_by,omitempty" json:"merge_by,omitempty"`
	When    string `yaml:"when,omitempty" json:"when,omitempty"`
}

type OptimisticLock struct {
	Field string `yaml:"field" json:"field"`
}

type ComposeStep struct {
	ID         string            `yaml:"id" json:"id"`
	Op         string            `yaml:"op" json:"op"`
	When       string            `yaml:"when,omitempty" json:"when,omitempty"`
	Foreach    string            `yaml:"foreach,omitempty" json:"foreach,omitempty"`
	ForeachAs  string            `yaml:"foreach_as,omitempty" json:"foreach_as,omitempty"`
	ForeachMax int               `yaml:"foreach_max,omitempty" json:"foreach_max,omitempty"`
	With       map[string]string `yaml:"with,omitempty" json:"with,omitempty"`
	DependsOn  []string          `yaml:"depends_on,omitempty" json:"depends_on,omitempty"`
}

type ReadbackSpec struct {
	Call   string            `yaml:"call" json:"call"`
	With   map[string]string `yaml:"with,omitempty" json:"with,omitempty"`
	Retry  *RetryPolicy      `yaml:"retry,omitempty" json:"retry,omitempty"`
	Expect string            `yaml:"expect,omitempty" json:"expect,omitempty"`
}

type RetryPolicy struct {
	MaxAttempts int   `yaml:"max_attempts" json:"max_attempts"`
	BackoffMS   []int `yaml:"backoff_ms,omitempty" json:"backoff_ms,omitempty"`
}

type RecommendItem struct {
	ID       string `yaml:"id" json:"id"`
	Priority int    `yaml:"priority,omitempty" json:"priority,omitempty"`
	When     string `yaml:"when,omitempty" json:"when,omitempty"`
	Reason   string `yaml:"reason" json:"reason"`
	Op       string `yaml:"op" json:"op"`
}

// UISection represents Layer 5 A2UI form section override (`kind: ui_section`).
type UISection struct {
	APIVersion       string       `yaml:"apiVersion" json:"apiVersion"`
	Kind             string       `yaml:"kind" json:"kind"`
	ID               string       `yaml:"id" json:"id"`
	ForOperation     string       `yaml:"for_operation" json:"for_operation"`
	Extends          string       `yaml:"extends,omitempty" json:"extends,omitempty"`
	Title            string       `yaml:"title,omitempty" json:"title,omitempty"`
	PreferredSurface string       `yaml:"preferred_surface,omitempty" json:"preferred_surface,omitempty"`
	Overrides        *UIOverrides `yaml:"overrides,omitempty" json:"overrides,omitempty"`
}

type UIOverrides struct {
	Order       []string                   `yaml:"order,omitempty" json:"order,omitempty"`
	Layout      []UILayoutGroup            `yaml:"layout,omitempty" json:"layout,omitempty"`
	Fields      map[string]UIFieldOverride `yaml:"fields,omitempty" json:"fields,omitempty"`
	LegacyPages []UILegacyPageLink         `yaml:"legacy_pages,omitempty" json:"legacy_pages,omitempty"`
}

type UIFieldOverride struct {
	Widget         string           `yaml:"widget,omitempty" json:"widget,omitempty"`
	Display        string           `yaml:"display,omitempty" json:"display,omitempty"`
	Multiple       bool             `yaml:"multiple,omitempty" json:"multiple,omitempty"`
	DependsOn      []string         `yaml:"depends_on,omitempty" json:"depends_on,omitempty"`
	Label          string           `yaml:"label,omitempty" json:"label,omitempty"`
	Placeholder    string           `yaml:"placeholder,omitempty" json:"placeholder,omitempty"`
	Help           string           `yaml:"help,omitempty" json:"help,omitempty"`
	HiddenWhen     string           `yaml:"hidden_when,omitempty" json:"hidden_when,omitempty"`
	DisabledWhen   string           `yaml:"disabled_when,omitempty" json:"disabled_when,omitempty"`
	DisabledReason string           `yaml:"disabled_reason,omitempty" json:"disabled_reason,omitempty"`
	RowsFrom       string           `yaml:"rows_from,omitempty" json:"rows_from,omitempty"`
	RowKey         string           `yaml:"row_key,omitempty" json:"row_key,omitempty"`
	RowLabel       string           `yaml:"row_label,omitempty" json:"row_label,omitempty"`
	ColumnsType    string           `yaml:"columns_type,omitempty" json:"columns_type,omitempty"`
	Cell           *UICellSpec      `yaml:"cell,omitempty" json:"cell,omitempty"`
	BatchFill      []string         `yaml:"batch_fill,omitempty" json:"batch_fill,omitempty"`
	MobileCompact  string           `yaml:"mobile_compact,omitempty" json:"mobile_compact,omitempty"`
	RecordColumns  []UIRecordColumn `yaml:"record_columns,omitempty" json:"record_columns,omitempty"`
	NestedMode     string           `yaml:"nested_mode,omitempty" json:"nested_mode,omitempty"`
	SummaryExpr    string           `yaml:"summary_expr,omitempty" json:"summary_expr,omitempty"`
	MinRows        int              `yaml:"min_rows,omitempty" json:"min_rows,omitempty"`
	MaxRows        int              `yaml:"max_rows,omitempty" json:"max_rows,omitempty"`
}

type UICellSpec struct {
	ValueType      string `yaml:"value_type,omitempty" json:"value_type,omitempty"`
	DirtyOnly      bool   `yaml:"dirty_only,omitempty" json:"dirty_only,omitempty"`
	DisabledWhen   string `yaml:"disabled_when,omitempty" json:"disabled_when,omitempty"`
	DisabledReason string `yaml:"disabled_reason,omitempty" json:"disabled_reason,omitempty"`
}

type UILegacyPageLink struct {
	ID         string `yaml:"id" json:"id"`
	Title      string `yaml:"title" json:"title"`
	Path       string `yaml:"path" json:"path"`
	MobileHint string `yaml:"mobile_hint,omitempty" json:"mobile_hint,omitempty"`
}

// Evidence represents Layer 6 source code / documentation evidence (`kind: evidence`).
type Evidence struct {
	APIVersion   string          `yaml:"apiVersion" json:"apiVersion"`
	Kind         string          `yaml:"kind" json:"kind"`
	ID           string          `yaml:"id" json:"id"`
	SourceType   string          `yaml:"source_type" json:"source_type"`
	Material     string          `yaml:"material" json:"material"`
	Locator      EvidenceLocator `yaml:"locator" json:"locator"`
	ContentHash  string          `yaml:"content_hash" json:"content_hash"`
	Reproducible bool            `yaml:"reproducible" json:"reproducible"`
	Note         string          `yaml:"note,omitempty" json:"note,omitempty"`
}

type EvidenceLocator struct {
	File   string `yaml:"file" json:"file"`
	Symbol string `yaml:"symbol,omitempty" json:"symbol,omitempty"`
	Lines  string `yaml:"lines,omitempty" json:"lines,omitempty"`
}

// Conflict represents Layer 6 code-vs-doc conflict & human resolution (`kind: conflict`).
type Conflict struct {
	APIVersion string              `yaml:"apiVersion" json:"apiVersion"`
	Kind       string              `yaml:"kind" json:"kind"`
	ID         string              `yaml:"id" json:"id"`
	Subject    string              `yaml:"subject" json:"subject"`
	CodeSays   ConflictClaim       `yaml:"code_says" json:"code_says"`
	DocSays    ConflictClaim       `yaml:"doc_says" json:"doc_says"`
	Default    string              `yaml:"default" json:"default"`
	Status     string              `yaml:"status" json:"status"`
	Resolution *ConflictResolution `yaml:"resolution,omitempty" json:"resolution,omitempty"`
}

type ConflictClaim struct {
	Text     string `yaml:"text" json:"text"`
	Evidence string `yaml:"evidence" json:"evidence"`
}

type ConflictResolution struct {
	Adopted    string `yaml:"adopted" json:"adopted"`
	ResolvedBy string `yaml:"resolved_by" json:"resolved_by"`
	ResolvedAt string `yaml:"resolved_at" json:"resolved_at"`
	Note       string `yaml:"note,omitempty" json:"note,omitempty"`
}
