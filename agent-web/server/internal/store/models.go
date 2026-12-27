package store

import (
	"errors"
	"time"
)

// ThreadScopeKind distinguishes a user's single rolling global assistant thread
// from isolated per-workspace sub-threads (spec §3.3).
type ThreadScopeKind string

const (
	ScopeGlobal    ThreadScopeKind = "global"
	ScopeWorkspace ThreadScopeKind = "workspace"
)

// ThreadStatus indicates whether a thread is active or archived alongside its business document.
type ThreadStatus string

const (
	ThreadStatusActive   ThreadStatus = "active"
	ThreadStatusArchived ThreadStatus = "archived"
)

// MessageRole identifies the author role of a persisted chat message.
type MessageRole string

const (
	RoleSystem    MessageRole = "system"
	RoleUser      MessageRole = "user"
	RoleAssistant MessageRole = "assistant"
	RoleTool      MessageRole = "tool"
)

// StreamEventType classifies monotonic SSE / streaming card events emitted during an assistant run.
type StreamEventType string

const (
	StreamEventStart      StreamEventType = "run.start"
	StreamEventDelta      StreamEventType = "content.delta"
	StreamEventToolCall   StreamEventType = "tool.call"
	StreamEventToolResult StreamEventType = "tool.result"
	StreamEventWorkspace  StreamEventType = "workspace.linked"
	StreamEventDone       StreamEventType = "run.done"
	StreamEventError      StreamEventType = "run.error"
)

// AutomationStatus tracks whether a cloud scheduled automation is active or paused.
type AutomationStatus string

const (
	AutomationStatusActive        AutomationStatus = "active"
	AutomationStatusPaused        AutomationStatus = "paused"
	AutomationStatusPausedRevoked AutomationStatus = "paused_revoked"
)

// AutomationRunStatus records the execution outcome of a single scheduled automation slot.
type AutomationRunStatus string

const (
	RunStatusRunning           AutomationRunStatus = "running"
	RunStatusCompletedFindings AutomationRunStatus = "completed_findings"
	RunStatusCompletedSilent   AutomationRunStatus = "completed_silent"
	RunStatusSkippedRevoked    AutomationRunStatus = "skipped_revoked"
	RunStatusFailed            AutomationRunStatus = "failed"
)

// InboxItemKind categorizes items in the user's non-chat Triage Inbox (spec §3.3).
type InboxItemKind string

const (
	InboxKindDraft              InboxItemKind = "draft"
	InboxKindApproval           InboxItemKind = "approval"
	InboxKindAutomationBriefing InboxItemKind = "automation_briefing"
	InboxKindAnomalyAlert       InboxItemKind = "anomaly_alert"
)

// InboxItemStatus tracks user triage state for an inbox item.
type InboxItemStatus string

const (
	InboxStatusUnread   InboxItemStatus = "unread"
	InboxStatusRead     InboxItemStatus = "read"
	InboxStatusArchived InboxItemStatus = "archived"
	InboxStatusActed    InboxItemStatus = "acted"
)

// IMChannelType strictly permits two-way long-connection IM protocols.
// One-way group webhook bots are explicitly forbidden.
type IMChannelType string

const (
	IMChannelWeComWS        IMChannelType = "wecom_ws"
	IMChannelDingTalkStream IMChannelType = "dingtalk_stream"
	IMChannelFeishuWS       IMChannelType = "feishu_ws"
)

// ValidIMChannelType returns true strictly for supported two-way long-connection IM channels.
func ValidIMChannelType(ct IMChannelType) bool {
	switch ct {
	case IMChannelWeComWS, IMChannelDingTalkStream, IMChannelFeishuWS:
		return true
	default:
		return false
	}
}

var (
	// ErrNotFound is returned when a requested record does not exist.
	ErrNotFound = errors.New("store: record not found")
	// ErrInvalidArgument is returned when required fields are empty or malformed.
	ErrInvalidArgument = errors.New("store: invalid argument")
	// ErrConflict is returned on uniqueness violations (e.g. duplicate automation run slot).
	ErrConflict = errors.New("store: conflict")
	// ErrInvalidIMChannelType is returned when attempting to save an unsupported or one-way webhook channel type.
	ErrInvalidIMChannelType = errors.New("store: invalid IM channel type; only wecom_ws, dingtalk_stream, and feishu_ws are permitted")
	// ErrInvalidThreadScope is returned when thread scope_kind and workspace_id violate invariants.
	ErrInvalidThreadScope = errors.New("store: invalid thread scope")
)

// AssetRef holds structured media metadata returned by Enterprise Hub R1/R2 Asset Service (never raw Base64).
type AssetRef struct {
	AssetID     string    `json:"asset_id"`
	Mode        string    `json:"mode,omitempty"`
	ObjectKey   string    `json:"object_key,omitempty"`
	MIME        string    `json:"mime"`
	SHA256      string    `json:"sha256,omitempty"`
	WorkspaceID string    `json:"workspace_id,omitempty"`
	Namespace   string    `json:"namespace,omitempty"`
	OwnerID     string    `json:"owner_id,omitempty"`
	SizeBytes   int64     `json:"size_bytes,omitempty"`
	FileName    string    `json:"file_name,omitempty"`
	ExpiresAt   time.Time `json:"expires_at,omitempty"`
	CreatedAt   time.Time `json:"created_at,omitempty"`
}

// WorkspaceSummaryRef is a lightweight summary reference to another workspace draft.
// Used when referencing cross-workspace context without leaking raw chat history.
type WorkspaceSummaryRef struct {
	WorkspaceID string `json:"workspace_id"`
	Title       string `json:"title,omitempty"`
	Domain      string `json:"domain,omitempty"`
	Status      string `json:"status,omitempty"`
	Summary     string `json:"summary"`
	Version     int64  `json:"version,omitempty"`
}

// ToolCallRecord captures a single LLM tool invocation persisted on an assistant message or stream event.
type ToolCallRecord struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

// Thread represents either a user's single rolling global assistant thread (scope_kind="global")
// or an isolated per-workspace sub-thread (scope_kind="workspace", keyed by (user_id, workspace_id)).
type Thread struct {
	ID          string          `json:"id"`
	UserID      string          `json:"user_id"`
	ScopeKind   ThreadScopeKind `json:"scope_kind"`
	WorkspaceID string          `json:"workspace_id,omitempty"`
	Domain      string          `json:"domain,omitempty"`
	Title       string          `json:"title,omitempty"`
	Summary     string          `json:"summary,omitempty"`
	Status      ThreadStatus    `json:"status"`
	Metadata    map[string]any  `json:"metadata,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// Message is a single persisted turn inside a Thread.
type Message struct {
	ID            string                `json:"id"`
	ThreadID      string                `json:"thread_id"`
	RunID         string                `json:"run_id,omitempty"`
	Role          MessageRole           `json:"role"`
	Content       string                `json:"content"`
	ToolCalls     []ToolCallRecord      `json:"tool_calls,omitempty"`
	ToolCallID    string                `json:"tool_call_id,omitempty"`
	ToolName      string                `json:"tool_name,omitempty"`
	AssetRefs     []AssetRef            `json:"asset_refs,omitempty"`
	WorkspaceRefs []WorkspaceSummaryRef `json:"workspace_refs,omitempty"`
	Channel       string                `json:"channel,omitempty"`
	CreatedAt     time.Time             `json:"created_at"`
}

// StreamEvent represents a monotonic event emitted by a detached assistant run,
// enabling SSE Last-Event-ID reconnect catch-up and live IM streaming cards.
type StreamEvent struct {
	ID          int64           `json:"id"`
	RunID       string          `json:"run_id"`
	ThreadID    string          `json:"thread_id"`
	Type        StreamEventType `json:"type"`
	Delta       string          `json:"delta,omitempty"`
	ToolCall    *ToolCallRecord `json:"tool_call,omitempty"`
	ToolResult  string          `json:"tool_result,omitempty"`
	WorkspaceID string          `json:"workspace_id,omitempty"`
	Error       string          `json:"error,omitempty"`
	Metadata    map[string]any  `json:"metadata,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
}

// UserMemory stores compact long-term facts or preferences injected into the user's rolling global thread.
type UserMemory struct {
	ID             string    `json:"id"`
	UserID         string    `json:"user_id"`
	Category       string    `json:"category"`
	Content        string    `json:"content"`
	SourceThreadID string    `json:"source_thread_id,omitempty"`
	Confidence     float64   `json:"confidence"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Automation configures a cloud scheduled inspection or briefing task owned by a user.
// Cloud automations are strictly capped at read/stage scopes and never execute production approvals.
type Automation struct {
	ID             string           `json:"id"`
	UserID         string           `json:"user_id"`
	Name           string           `json:"name"`
	Description    string           `json:"description,omitempty"`
	CronExpr       string           `json:"cron_expr"`
	Timezone       string           `json:"timezone,omitempty"`
	Domain         string           `json:"domain,omitempty"`
	Prompt         string           `json:"prompt"`
	CapabilityHint string           `json:"capability_hint,omitempty"`
	Status         AutomationStatus `json:"status"`
	PauseReason    string           `json:"pause_reason,omitempty"`
	NotifyChannel  IMChannelType    `json:"notify_channel,omitempty"`
	LastRunAt      *time.Time       `json:"last_run_at,omitempty"`
	NextRunAt      *time.Time       `json:"next_run_at,omitempty"`
	CreatedAt      time.Time        `json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
}

// AutomationRun audits a single scheduled execution slot (automation_id, time_slot).
type AutomationRun struct {
	ID            string              `json:"id"`
	AutomationID  string              `json:"automation_id"`
	UserID        string              `json:"user_id"`
	TimeSlot      string              `json:"time_slot"`
	Status        AutomationRunStatus `json:"status"`
	Summary       string              `json:"summary,omitempty"`
	FindingsCount int                 `json:"findings_count,omitempty"`
	WorkspaceID   string              `json:"workspace_id,omitempty"`
	InboxItemID   string              `json:"inbox_item_id,omitempty"`
	ErrorMessage  string              `json:"error_message,omitempty"`
	StartedAt     time.Time           `json:"started_at"`
	FinishedAt    *time.Time          `json:"finished_at,omitempty"`
}

// InboxItem represents a first-class Triage Inbox entry (drafts, approvals, automation briefings, anomalies).
type InboxItem struct {
	ID              string          `json:"id"`
	UserID          string          `json:"user_id"`
	Kind            InboxItemKind   `json:"kind"`
	Title           string          `json:"title"`
	Summary         string          `json:"summary,omitempty"`
	Status          InboxItemStatus `json:"status"`
	WorkspaceID     string          `json:"workspace_id,omitempty"`
	ThreadID        string          `json:"thread_id,omitempty"`
	AutomationID    string          `json:"automation_id,omitempty"`
	AutomationRunID string          `json:"automation_run_id,omitempty"`
	DeepLink        string          `json:"deep_link,omitempty"`
	Payload         map[string]any  `json:"payload,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

// IMChannelConfig configures a two-way long-connection enterprise IM channel
// (strictly wecom_ws | dingtalk_stream | feishu_ws; never one-way webhook bots).
type IMChannelConfig struct {
	ID          string         `json:"id"`
	TenantID    string         `json:"tenant_id"`
	ChannelType IMChannelType  `json:"channel_type"`
	Name        string         `json:"name"`
	Enabled     bool           `json:"enabled"`
	AppID       string         `json:"app_id"`
	BotID       string         `json:"bot_id,omitempty"`
	SecretRef   string         `json:"secret_ref,omitempty"`
	WSEndpoint  string         `json:"ws_endpoint,omitempty"`
	Options     map[string]any `json:"options,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}
