package pack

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
