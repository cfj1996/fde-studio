package bizsession

import (
	"context"
	"errors"
	"fmt"
)

// Domain and upstream proxy sentinel errors for BizPack v0.2 BFF sessions.
var (
	ErrUnauthorized           = errors.New("bizsession: unauthorized")
	ErrOAuthReconnectRequired = errors.New("bizsession: oauth reconnect required")
	ErrDraftRevisionConflict  = errors.New("bizsession: draft revision conflict")
	ErrSessionConflict        = errors.New("bizsession: session modified concurrently")
	ErrConfirmTokenReplayed   = errors.New("bizsession: confirm token replayed")
	ErrForbidden              = errors.New("bizsession: forbidden")
	ErrNotFound               = errors.New("bizsession: not found")
	ErrBadRequest             = errors.New("bizsession: bad request")
	ErrUpstream               = errors.New("bizsession: upstream hub error")
)

// Message roles and kinds matching the frozen /api/v2/agent/* REST contract.
const (
	RoleUser, RoleAssistant, RoleSystem = "user", "assistant", "system"

	KindText             = "text"
	KindOAuthPrompt      = "oauth_prompt"
	KindDisambiguate     = "disambiguate"
	KindFallbackQuestion = "fallback_question"
	KindConfirmDiff      = "confirm_diff"
	KindExecutionReport  = "execution_report"
	KindA2UIView         = "a2ui_view"
	KindError            = "error"
)

// APIError wraps a structured HTTP error code and sentinel error.
type APIError struct {
	Status  int
	Code    string
	Message string
	Err     error
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Code
}

func (e *APIError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// CallerIdentity identifies the authenticated employee making a BFF request.
type CallerIdentity struct {
	UserID, TenantID, DisplayName, HubToken string
}

// RuntimeClient defines the Hub /api/v2/bizruntime/* contract used by Orchestrator and Handler.
type RuntimeClient interface {
	GetOAuthStatus(ctx context.Context, token, packID string) (*OAuthStatus, error)
	StartOAuth(ctx context.Context, token, packID, redirectURI string) (*OAuthStartResult, error)
	ExchangeOAuth(ctx context.Context, token, packID string, req OAuthExchangeRequest) (*OAuthStatus, error)
	DisconnectOAuth(ctx context.Context, token, packID string) error
	GetCapabilities(ctx context.Context, token, packID string) (*CapabilitiesView, error)
	RunReadOperation(ctx context.Context, token, packID, opID string, input map[string]any, envParams map[string]string) (*ReadResultView, error)
	OpenDraft(ctx context.Context, token, packID string, req OpenDraftRequest) (*DraftView, error)
	PatchDraft(ctx context.Context, token, packID, draftID string, req PatchDraftRequest) (*DraftView, error)
	RequestConfirmation(ctx context.Context, token, packID, draftID string) (*ConfirmView, error)
	ConfirmAndExecute(ctx context.Context, token, packID, draftID, confirmToken string) (*ExecuteView, error)
}

type OAuthStatus struct {
	PackID         string `json:"pack_id"`
	FDEUserID      string `json:"fde_user_id,omitempty"`
	Connected      bool   `json:"connected"`
	Status         string `json:"status"`
	UpstreamUserID string `json:"upstream_user_id,omitempty"`
	Issuer         string `json:"issuer,omitempty"`
	Resource       string `json:"resource,omitempty"`
	ExpiresAt      string `json:"expires_at,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

type OAuthStartResult struct {
	AuthorizeURL string `json:"authorize_url"`
	State        string `json:"state"`
	Issuer       string `json:"issuer,omitempty"`
	Resource     string `json:"resource,omitempty"`
	RedirectURI  string `json:"redirect_uri,omitempty"`
	ExpiresAt    string `json:"expires_at"`
}

type OAuthExchangeRequest struct {
	Code  string `json:"code"`
	State string `json:"state"`
	Iss   string `json:"iss"`
}

type OperationSummary struct {
	PackID       string `json:"pack_id,omitempty"`
	ID           string `json:"id"`
	Object       string `json:"object,omitempty"`
	Role         string `json:"role,omitempty"`
	Aspect       string `json:"aspect,omitempty"`
	Domain       string `json:"domain,omitempty"`
	Title        string `json:"title"`
	Description  string `json:"description,omitempty"`
	WhenToUse    string `json:"when_to_use,omitempty"`
	WhenNotToUse string `json:"when_not_to_use,omitempty"`
	Effect       string `json:"effect,omitempty"`
	IsWrite      bool   `json:"is_write,omitempty"`
	ReadOnly     bool   `json:"read_only,omitempty"`
}

type CapabilitiesView struct {
	PackID         string             `json:"pack_id"`
	Version        string             `json:"version"`
	Slot           string             `json:"slot"`
	UpstreamUserID string             `json:"upstream_user_id"`
	PermissionKeys []string           `json:"permission_keys"`
	Operations     []OperationSummary `json:"operations"`
}

type FocusItem struct {
	PackID    string         `json:"pack_id,omitempty"`
	ObjectID  string         `json:"object_id,omitempty"`
	Key       string         `json:"key"`
	Display   string         `json:"display,omitempty"`
	Fields    map[string]any `json:"fields,omitempty"`
	FetchedAt string         `json:"fetched_at,omitempty"`
}

type DisambiguateCandidate struct {
	ID     string            `json:"id"`
	Label  string            `json:"label"`
	Fields map[string]string `json:"fields"`
}

type ReadResultView struct {
	PackID     string                  `json:"pack_id"`
	Version    string                  `json:"version"`
	OpID       string                  `json:"op_id"`
	Status     string                  `json:"status"`
	Data       any                     `json:"data,omitempty"`
	Steps      map[string]any          `json:"steps,omitempty"`
	Vars       map[string]any          `json:"vars,omitempty"`
	AskField   string                  `json:"ask_field,omitempty"`
	AskHint    string                  `json:"ask_hint,omitempty"`
	Candidates []DisambiguateCandidate `json:"candidates,omitempty"`
	A2UIView   map[string]any          `json:"a2ui_view,omitempty"`
}

type UpstreamRef struct {
	FromAspect  string `json:"from_aspect"`
	FromOpID    string `json:"from_op_id"`
	OutputField string `json:"output_field"`
}

type RuleError struct {
	RuleID   string `json:"rule_id"`
	Message  string `json:"message"`
	Severity string `json:"severity,omitempty"`
}

type DraftSection struct {
	OpID         string                 `json:"op_id"`
	Aspect       string                 `json:"aspect"`
	Title        string                 `json:"title"`
	Values       map[string]any         `json:"values"`
	UpstreamBind map[string]UpstreamRef `json:"upstream_bind,omitempty"`
	Missing      []string               `json:"missing"`
	RuleErrors   []RuleError            `json:"rule_errors"`
}

type SessionPlanDraft struct {
	ID         string         `json:"id"`
	TenantID   string         `json:"tenant_id,omitempty"`
	UserID     string         `json:"user_id,omitempty"`
	SessionID  string         `json:"session_id,omitempty"`
	PackID     string         `json:"pack_id,omitempty"`
	PackDigest string         `json:"pack_digest,omitempty"`
	Revision   int64          `json:"revision"`
	Status     string         `json:"status"`
	Sections   []DraftSection `json:"sections"`
	Ready      bool           `json:"ready"`
}

type DraftPatch struct {
	SectionAspect string `json:"section_aspect"`
	Field         string `json:"field"`
	CellKey       string `json:"cell_key,omitempty"`
	RowOp         string `json:"row_op,omitempty"`
	RowID         string `json:"row_id,omitempty"`
	Value         any    `json:"value"`
}

type OpenDraftRequest struct {
	OpIDs       []string                  `json:"op_ids"`
	Initial     map[string]map[string]any `json:"initial,omitempty"`
	EnvParams   map[string]string         `json:"env_params,omitempty"`
	SessionID   string                    `json:"session_id,omitempty"`
	PolicyEpoch int64                     `json:"policy_epoch,omitempty"`
	ActiveFocus *FocusItem                `json:"active_focus,omitempty"`
}

type PatchDraftRequest struct {
	ExpectedRevision int64             `json:"expected_revision"`
	Patches          []DraftPatch      `json:"patches"`
	EnvParams        map[string]string `json:"env_params,omitempty"`
}

type DraftView struct {
	DraftID     string           `json:"draft_id"`
	PackID      string           `json:"pack_id"`
	PackVersion string           `json:"pack_version"`
	Revision    int64            `json:"revision"`
	Draft       SessionPlanDraft `json:"draft"`
	A2UIForm    *A2UIForm        `json:"a2ui_form,omitempty"`
}

type A2UIOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type UICellSpec struct {
	ValueType      string `json:"value_type,omitempty"`
	DirtyOnly      bool   `json:"dirty_only,omitempty"`
	DisabledWhen   string `json:"disabled_when,omitempty"`
	DisabledReason string `json:"disabled_reason,omitempty"`
}

type UILegacyPageLink struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Path       string `json:"path"`
	MobileHint string `json:"mobile_hint,omitempty"`
}

type UILayoutGroup struct {
	ID               string   `json:"id"`
	Type             string   `json:"type"`
	Title            string   `json:"title,omitempty"`
	DefaultCollapsed bool     `json:"default_collapsed,omitempty"`
	Fields           []string `json:"fields,omitempty"`
}

type UIRecordColumn struct {
	Name        string           `json:"name"`
	Label       string           `json:"label,omitempty"`
	Type        string           `json:"type,omitempty"`
	Widget      string           `json:"widget,omitempty"`
	Required    bool             `json:"required,omitempty"`
	Placeholder string           `json:"placeholder,omitempty"`
	ValueSet    string           `json:"value_set,omitempty"`
	DependsOn   []string         `json:"depends_on,omitempty"`
	NestedMode  string           `json:"nested_mode,omitempty"`
	SummaryExpr string           `json:"summary_expr,omitempty"`
	SubColumns  []UIRecordColumn `json:"sub_columns,omitempty"`
}

type A2UIField struct {
	Name           string           `json:"name"`
	Label          string           `json:"label"`
	Type           string           `json:"type"`
	Widget         string           `json:"widget"`
	Required       bool             `json:"required"`
	Hidden         bool             `json:"hidden,omitempty"`
	Disabled       bool             `json:"disabled,omitempty"`
	DisabledReason string           `json:"disabled_reason,omitempty"`
	ReadOnly       bool             `json:"read_only,omitempty"`
	Placeholder    string           `json:"placeholder,omitempty"`
	Help           string           `json:"help,omitempty"`
	Unit           string           `json:"unit,omitempty"`
	Scale          *int             `json:"scale,omitempty"`
	Value          any              `json:"value,omitempty"`
	Options        []A2UIOption     `json:"options,omitempty"`
	ValueSet       string           `json:"value_set,omitempty"`
	UploadChannel  string           `json:"upload_channel,omitempty"`
	Rows           []any            `json:"rows,omitempty"`
	RowKey         string           `json:"row_key,omitempty"`
	RowLabel       string           `json:"row_label,omitempty"`
	Columns        []A2UIOption     `json:"columns,omitempty"`
	Cell           *UICellSpec      `json:"cell,omitempty"`
	BatchFill      []string         `json:"batch_fill,omitempty"`
	MobileCompact  string           `json:"mobile_compact,omitempty"`
	FromContext    string           `json:"from_context,omitempty"`
	Display        string           `json:"display,omitempty"`
	Multiple       bool             `json:"multiple,omitempty"`
	DependsOn      []string         `json:"depends_on,omitempty"`
	RecordColumns  []UIRecordColumn `json:"record_columns,omitempty"`
	NestedMode     string           `json:"nested_mode,omitempty"`
	SummaryExpr    string           `json:"summary_expr,omitempty"`
	MinRows        int              `json:"min_rows,omitempty"`
	MaxRows        int              `json:"max_rows,omitempty"`
	RowsTruncated  bool             `json:"rows_truncated,omitempty"`
	TotalRows      int              `json:"total_rows,omitempty"`
}

type A2UISection struct {
	OpID             string             `json:"op_id"`
	Aspect           string             `json:"aspect"`
	Title            string             `json:"title"`
	PreferredSurface string             `json:"preferred_surface"`
	Layout           []UILayoutGroup    `json:"layout,omitempty"`
	Fields           []A2UIField        `json:"fields"`
	Missing          []string           `json:"missing"`
	RuleErrors       []RuleError        `json:"rule_errors"`
	LegacyPages      []UILegacyPageLink `json:"legacy_pages,omitempty"`
}

type A2UIForm struct {
	DraftID          string        `json:"draft_id"`
	Revision         int64         `json:"revision"`
	PreferredSurface string        `json:"preferred_surface"`
	SubmitAction     string        `json:"submit_action"`
	Sections         []A2UISection `json:"sections"`
}

type FallbackPrompt struct {
	SectionAspect string   `json:"section_aspect"`
	Field         string   `json:"field"`
	Title         string   `json:"title"`
	Hint          string   `json:"hint,omitempty"`
	Options       []string `json:"options,omitempty"`
}

type DiffRow struct {
	SectionAspect string `json:"section_aspect"`
	Field         string `json:"field"`
	Label         string `json:"label"`
	Before        string `json:"before"`
	After         string `json:"after"`
	HighRisk      bool   `json:"high_risk"`
	RiskReason    string `json:"risk_reason,omitempty"`
}

type ConfirmMessage struct {
	DraftID          string         `json:"draft_id"`
	DraftRevision    int64          `json:"draft_revision"`
	ConfirmToken     string         `json:"confirm_token"`
	ExpiresAt        string         `json:"expires_at"`
	SummaryTitle     string         `json:"summary_title"`
	Rows             []DiffRow      `json:"rows"`
	CanonicalPayload map[string]any `json:"canonical_payload,omitempty"`
	HasHighRisk      bool           `json:"has_high_risk"`
}

type ConfirmView struct {
	DraftID     string          `json:"draft_id"`
	PackID      string          `json:"pack_id"`
	PackVersion string          `json:"pack_version"`
	Confirm     *ConfirmMessage `json:"confirm"`
}

type StepOutcome struct {
	Aspect           string         `json:"aspect"`
	OpID             string         `json:"op_id"`
	Status           string         `json:"status"`
	Output           map[string]any `json:"output,omitempty"`
	ReadbackVerified bool           `json:"readback_verified"`
	Error            string         `json:"error,omitempty"`
}

type Recommendation struct {
	ID       string `json:"id"`
	OpID     string `json:"op_id"`
	Priority int    `json:"priority"`
	Reason   string `json:"reason"`
}

type ExecutionReport struct {
	DraftID          string           `json:"draft_id"`
	Status           string           `json:"status"`
	Steps            []StepOutcome    `json:"steps"`
	ReadbackVerified bool             `json:"readback_verified"`
	Recommendations  []Recommendation `json:"recommendations,omitempty"`
}

type ExecuteView struct {
	DraftID     string           `json:"draft_id"`
	PackID      string           `json:"pack_id"`
	PackVersion string           `json:"pack_version"`
	Report      *ExecutionReport `json:"report"`
}

type BizSessionMessage struct {
	ID                string                  `json:"id"`
	Role              string                  `json:"role"`
	Kind              string                  `json:"kind"`
	Content           string                  `json:"content"`
	CreatedAt         string                  `json:"created_at"`
	Candidates        []DisambiguateCandidate `json:"candidates,omitempty"`
	FallbackPrompt    *FallbackPrompt         `json:"fallback_prompt,omitempty"`
	Confirm           *ConfirmMessage         `json:"confirm,omitempty"`
	ConfirmSuperseded bool                    `json:"confirm_superseded,omitempty"`
	ConfirmExecuted   bool                    `json:"confirm_executed,omitempty"`
	ExecutionReport   *ExecutionReport        `json:"execution_report,omitempty"`
	A2UIView          map[string]any          `json:"a2ui_view,omitempty"`
}

type BizSessionState struct {
	SessionID           string              `json:"session_id"`
	PackID              string              `json:"pack_id"`
	PackVersion         string              `json:"pack_version"`
	Slot                string              `json:"slot"`
	UpstreamUserID      string              `json:"upstream_user_id,omitempty"`
	Degraded            bool                `json:"degraded"`
	OAuthRequired       bool                `json:"oauth_required"`
	ActiveDraftID       string              `json:"active_draft_id,omitempty"`
	ActiveDraftRevision int64               `json:"active_draft_revision,omitempty"`
	A2UIForm            *A2UIForm           `json:"a2ui_form,omitempty"`
	FallbackPrompt      *FallbackPrompt     `json:"fallback_prompt,omitempty"`
	Messages            []BizSessionMessage `json:"messages"`
}

type SendMessageRequest struct {
	Content           string         `json:"content"`
	SelectCandidateID string         `json:"select_candidate_id,omitempty"`
	TriggerOpID       string         `json:"trigger_op_id,omitempty"`
	Prefill           map[string]any `json:"prefill,omitempty"`
}
