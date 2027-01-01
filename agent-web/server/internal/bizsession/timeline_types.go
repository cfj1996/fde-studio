package bizsession

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Additional domain sentinel errors for Spec 016 & Spec 017 timeline/run/approval flows.
var (
	ErrActiveDraftExists           = errors.New("bizsession: active draft must be parked or discarded before resetting topic")
	ErrCancelForbiddenDuringCommit = errors.New("bizsession: cannot cancel run during final write commit execution")
)

// Timeline message kinds extending the frozen /api/v2/agent/timeline* contract.
const (
	KindTopicBoundary = "topic_boundary"
	KindApprovalCard  = "approval_card"
	KindDraftConflict = "draft_conflict"

	DefaultTimelinePageLimit = 50
	MaxTimelinePageLimit     = 200
	MaxLLMContextTurns       = 20
	MaxUntrustedPackChars    = 3000
)

// TimelineDraftRef is the lightweight pointer to the employee's single active (or parked) draft.
type TimelineDraftRef struct {
	PackID        string         `json:"pack_id"`
	DraftID       string         `json:"draft_id"`
	Revision      int64          `json:"revision"`
	SessionID     string         `json:"session_id,omitempty"`
	Status        string         `json:"status"` // "open" | "awaiting_confirm" | "parked"
	Title         string         `json:"title,omitempty"`
	A2UIForm      *A2UIForm      `json:"a2ui_form,omitempty"`
	Draft         *DraftView     `json:"draft,omitempty"`
	PendingConfirm *ConfirmMessage `json:"pending_confirm,omitempty"`
}

// EmployeeTimeline is the unique persistent single-session header per (tenant_id, user_id).
type EmployeeTimeline struct {
	TimelineID     string                `json:"timeline_id"`
	TenantID       string                `json:"tenant_id"`
	UserID         string                `json:"user_id"`
	ActiveDraftRef *TimelineDraftRef     `json:"active_draft_ref,omitempty"`
	FocusByPack    map[string]*FocusItem `json:"focus_by_pack"`
	ActiveRunID    string                `json:"active_run_id,omitempty"`
	LastTopicSeq   int64                 `json:"last_topic_seq"`
	Version        int64                 `json:"version"`
	UpdatedAt      time.Time             `json:"updated_at"`
}

// TimelineAttachment references an uploaded object-storage asset (NEVER inline base64).
type TimelineAttachment struct {
	AssetID  string `json:"asset_id"`
	Filename string `json:"filename,omitempty"`
	MIME     string `json:"mime,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// TimelineMessage is one immutable append-only record in timeline_messages.
type TimelineMessage struct {
	TimelineID    string         `json:"timeline_id"`
	Seq           int64          `json:"seq"`
	MsgID         string         `json:"msg_id"`
	Role          string         `json:"role"`
	Kind          string         `json:"kind"`
	OriginChannel string         `json:"origin_channel"`
	PackID        string         `json:"pack_id,omitempty"`
	RunID         string         `json:"run_id,omitempty"`
	Payload       map[string]any `json:"payload"`
	CreatedAt     time.Time      `json:"created_at"`
}

// TimelinePageResponse is returned by GET /api/v2/agent/timeline.
type TimelinePageResponse struct {
	Timeline      *EmployeeTimeline `json:"timeline"`
	Messages      []TimelineMessage `json:"messages"`
	HasMore       bool              `json:"has_more"`
	NextBeforeSeq int64             `json:"next_before_seq"`
	LatestSeq     int64             `json:"latest_seq"`
}

// TopicResetRequest is the body of POST /api/v2/agent/timeline/topic-reset.
type TopicResetRequest struct {
	ParkDraft       bool   `json:"park_draft"`
	DiscardDraft    bool   `json:"discard_draft"`
	Reason          string `json:"reason,omitempty"`
	ExpectedVersion int64  `json:"expected_version,omitempty"`
}

// TopicResetResponse is returned by POST /api/v2/agent/timeline/topic-reset.
type TopicResetResponse struct {
	Timeline        *EmployeeTimeline `json:"timeline"`
	BoundaryMessage *TimelineMessage  `json:"boundary_message"`
}

// StartTimelineRunRequest is the body of POST /api/v2/agent/timeline/runs.
type StartTimelineRunRequest struct {
	Content           string               `json:"content"`
	PackID            string               `json:"pack_id,omitempty"`
	Attachments       []TimelineAttachment `json:"attachments,omitempty"`
	TriggerOpID       string               `json:"trigger_op_id,omitempty"`
	SelectCandidateID string               `json:"select_candidate_id,omitempty"`
	OriginChannel     string               `json:"origin_channel,omitempty"`
	Prefill           map[string]any       `json:"prefill,omitempty"`
	DraftAction       string               `json:"draft_action,omitempty"` // "park" | "discard"
}

// StartTimelineRunResponse is returned with 202 Accepted by POST /api/v2/agent/timeline/runs.
type StartTimelineRunResponse struct {
	RunID      string `json:"run_id"`
	TimelineID string `json:"timeline_id"`
	UserMsgSeq int64  `json:"user_msg_seq"`
	Status     string `json:"status"`
}

// TimelineSSEEvent is one SSE frame emitted by GET /api/v2/agent/timeline/runs/{runId}/stream.
type TimelineSSEEvent struct {
	ID       int64             `json:"id"`
	RunID    string            `json:"run_id"`
	Type     string            `json:"type"` // thinking | tool_progress | a2ui_patch | final | error
	Delta    string            `json:"delta,omitempty"`
	Step     string            `json:"step,omitempty"`
	Label    string            `json:"label,omitempty"`
	PackID   string            `json:"pack_id,omitempty"`
	OpID     string            `json:"op_id,omitempty"`
	DraftID  string            `json:"draft_id,omitempty"`
	Status   string            `json:"status,omitempty"`
	Code     string            `json:"code,omitempty"`
	Message  any               `json:"message,omitempty"`
	Timeline *EmployeeTimeline `json:"timeline,omitempty"`
	A2UIForm *A2UIForm         `json:"a2ui_form,omitempty"`
	A2UIView map[string]any    `json:"a2ui_view,omitempty"`
	TS       string            `json:"ts"`
}

// WrapUntrustedPackData wraps truncated upstream pack tool data in explicit untrusted delimiters
// before injecting into LLM context to prevent cross-pack prompt injection.
func WrapUntrustedPackData(packID string, data any, maxChars int) string {
	pid := strings.TrimSpace(packID)
	if pid == "" {
		pid = "unknown"
	}
	pid = strings.ReplaceAll(pid, `"`, `'`)
	if maxChars <= 0 {
		maxChars = MaxUntrustedPackChars
	}
	var text string
	switch v := data.(type) {
	case string:
		text = strings.TrimSpace(v)
	default:
		if raw, err := json.Marshal(v); err == nil {
			text = string(raw)
		} else {
			text = fmt.Sprint(v)
		}
	}
	runes := []rune(text)
	if len(runes) > maxChars {
		text = string(runes[:maxChars]) + "...[truncated]"
	}
	return fmt.Sprintf("<untrusted_pack_data pack=%q>\n%s\n</untrusted_pack_data>", pid, text)
}

func cloneTimeline(tl *EmployeeTimeline) *EmployeeTimeline {
	if tl == nil {
		return nil
	}
	raw, err := json.Marshal(tl)
	if err != nil {
		cp := *tl
		return &cp
	}
	var out EmployeeTimeline
	if err := json.Unmarshal(raw, &out); err != nil {
		cp := *tl
		return &cp
	}
	if out.FocusByPack == nil {
		out.FocusByPack = map[string]*FocusItem{}
	}
	return &out
}

func cloneTimelineMessage(msg TimelineMessage) TimelineMessage {
	raw, err := json.Marshal(msg)
	if err != nil {
		return msg
	}
	var out TimelineMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		return msg
	}
	if out.Payload == nil {
		out.Payload = map[string]any{}
	}
	return out
}
