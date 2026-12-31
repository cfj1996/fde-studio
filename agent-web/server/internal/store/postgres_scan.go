package store

import (
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

type rowScanner interface {
	Scan(dest ...any) error
}

func scanThread(row rowScanner) (*Thread, error) {
	var t Thread
	var scope, status string
	var metaRaw []byte
	if err := row.Scan(&t.ID, &t.UserID, &scope, &t.WorkspaceID, &t.Domain, &t.Title, &t.Summary, &status, &metaRaw, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, err
	}
	t.ScopeKind, t.Status = ThreadScopeKind(scope), ThreadStatus(status)
	t.Metadata = unmarshalJSONObject(metaRaw)
	return &t, nil
}

func scanMessage(row rowScanner) (*Message, error) {
	var m Message
	var role string
	var tcRaw, arRaw, wrRaw []byte
	if err := row.Scan(&m.ID, &m.ThreadID, &m.RunID, &role, &m.Content, &tcRaw, &m.ToolCallID, &m.ToolName, &arRaw, &wrRaw, &m.Channel, &m.CreatedAt); err != nil {
		return nil, err
	}
	m.Role = MessageRole(role)
	if len(tcRaw) > 0 {
		_ = json.Unmarshal(tcRaw, &m.ToolCalls)
	}
	if len(arRaw) > 0 {
		_ = json.Unmarshal(arRaw, &m.AssetRefs)
	}
	if len(wrRaw) > 0 {
		_ = json.Unmarshal(wrRaw, &m.WorkspaceRefs)
	}
	return &m, nil
}

func scanStreamEvent(row rowScanner) (*StreamEvent, error) {
	var ev StreamEvent
	var evType string
	var tcRaw, metaRaw []byte
	if err := row.Scan(&ev.RunID, &ev.ID, &ev.ThreadID, &evType, &ev.Delta, &tcRaw, &ev.ToolResult, &ev.WorkspaceID, &ev.Error, &metaRaw, &ev.CreatedAt); err != nil {
		return nil, err
	}
	ev.Type = StreamEventType(evType)
	if len(tcRaw) > 0 && string(tcRaw) != "null" {
		var tc ToolCallRecord
		if err := json.Unmarshal(tcRaw, &tc); err == nil {
			ev.ToolCall = &tc
		}
	}
	ev.Metadata = unmarshalJSONObject(metaRaw)
	return &ev, nil
}

func scanUserMemory(row rowScanner) (*UserMemory, error) {
	var m UserMemory
	if err := row.Scan(&m.ID, &m.UserID, &m.Category, &m.Content, &m.SourceThreadID, &m.Confidence, &m.CreatedAt, &m.UpdatedAt); err != nil {
		return nil, err
	}
	return &m, nil
}

func scanAutomation(row rowScanner) (*Automation, error) {
	var a Automation
	var status, notify string
	if err := row.Scan(&a.ID, &a.UserID, &a.Name, &a.Description, &a.CronExpr, &a.Timezone, &a.Domain, &a.Prompt, &a.CapabilityHint, &status, &a.PauseReason, &notify, &a.LastRunAt, &a.NextRunAt, &a.CreatedAt, &a.UpdatedAt); err != nil {
		return nil, err
	}
	a.Status, a.NotifyChannel = AutomationStatus(status), IMChannelType(notify)
	return &a, nil
}

func collectAutomations(rows pgx.Rows) ([]*Automation, error) {
	out := make([]*Automation, 0)
	for rows.Next() {
		a, err := scanAutomation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func scanAutomationRun(row rowScanner) (*AutomationRun, error) {
	var r AutomationRun
	var status string
	if err := row.Scan(&r.ID, &r.AutomationID, &r.UserID, &r.TimeSlot, &status, &r.Summary, &r.FindingsCount, &r.WorkspaceID, &r.InboxItemID, &r.ErrorMessage, &r.StartedAt, &r.FinishedAt); err != nil {
		return nil, err
	}
	r.Status = AutomationRunStatus(status)
	return &r, nil
}

func scanInboxItem(row rowScanner) (*InboxItem, error) {
	var it InboxItem
	var kind, status string
	var payloadRaw []byte
	if err := row.Scan(&it.ID, &it.UserID, &kind, &it.Title, &it.Summary, &status, &it.WorkspaceID, &it.ThreadID, &it.AutomationID, &it.AutomationRunID, &it.DeepLink, &payloadRaw, &it.CreatedAt, &it.UpdatedAt); err != nil {
		return nil, err
	}
	it.Kind, it.Status = InboxItemKind(kind), InboxItemStatus(status)
	it.Payload = unmarshalJSONObject(payloadRaw)
	return &it, nil
}

func scanIMChannelConfig(row rowScanner) (*IMChannelConfig, error) {
	var c IMChannelConfig
	var ct string
	var optsRaw []byte
	if err := row.Scan(&c.ID, &c.TenantID, &ct, &c.Name, &c.Enabled, &c.AppID, &c.BotID, &c.SecretRef, &c.WSEndpoint, &optsRaw, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, err
	}
	c.ChannelType = IMChannelType(ct)
	c.Options = unmarshalJSONObject(optsRaw)
	return &c, nil
}

func marshalJSONObject(m map[string]any) ([]byte, error) {
	if len(m) == 0 {
		return []byte("{}"), nil
	}
	return json.Marshal(m)
}

func marshalJSONSlice[T any](items []T) ([]byte, error) {
	if len(items) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(items)
}

func unmarshalJSONObject(raw []byte) map[string]any {
	if len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}
