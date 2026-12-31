package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/bizsession"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

// BizAutomationRunner runs strictly read-only v2 BizPack inspections (zero writes),
// emits /h5/?session_id=<id> deep-links, and falls back to Fallback when unavailable.
type BizAutomationRunner struct {
	Orchestrator  *bizsession.Orchestrator
	Client        bizsession.RuntimeClient
	H5BaseURL     string
	ResolveCaller func(ctx context.Context, userID string) (*bizsession.CallerIdentity, error)
	Fallback      AutomationRunner
}

// Execute runs a strictly read-only v2 BizPack inspection or delegates to Fallback.
func (r *BizAutomationRunner) Execute(ctx context.Context, auto *store.Automation, allowedScopes []string) (*ExecutionResult, error) {
	safeScopes, err := mcpclient.ValidateScopes(allowedScopes)
	if err != nil {
		return nil, err
	}
	fallback := func(origErr error) (*ExecutionResult, error) {
		if r != nil && r.Fallback != nil {
			return r.Fallback.Execute(ctx, auto, safeScopes)
		}
		if origErr == nil {
			origErr = errors.New("automation: BizAutomationRunner unavailable")
		}
		return nil, origErr
	}
	if r == nil || r.Orchestrator == nil || r.Client == nil || auto == nil {
		return fallback(nil)
	}
	caller := &bizsession.CallerIdentity{UserID: strings.TrimSpace(auto.UserID), TenantID: "default"}
	if r.ResolveCaller != nil {
		if c, cErr := r.ResolveCaller(ctx, auto.UserID); cErr != nil {
			return fallback(cErr)
		} else if c != nil && strings.TrimSpace(c.UserID) != "" {
			caller = c
		}
	}
	packID, ok := r.resolvePackID(ctx, caller.HubToken, auto.Domain)
	if !ok {
		return fallback(nil)
	}
	st, err := r.Orchestrator.CreateSession(ctx, *caller, packID, true)
	if errors.Is(err, bizsession.ErrNotFound) {
		return fallback(err)
	}
	if err != nil {
		return nil, err
	}
	h5URL := fmt.Sprintf("%s/?session_id=%s", strings.TrimRight(strings.TrimSpace(r.H5BaseURL), "/"), url.QueryEscape(strings.TrimSpace(st.SessionID)))
	if strings.HasPrefix(h5URL, "/?") {
		h5URL = "/h5" + h5URL
	}
	if st.OAuthRequired {
		return &ExecutionResult{HasFindings: true, FindingsCount: 1, Title: auto.Name, WorkspaceID: st.SessionID, DeepLink: h5URL,
			Summary: fmt.Sprintf("业务包 %s 需要重新完成 OAuth 授权后才能执行巡检。\n🔗 前往授权：%s", packID, h5URL),
			Payload: map[string]any{"session_id": st.SessionID, "pack_id": packID, "h5_url": h5URL}}, nil
	}
	caps, err := r.Client.GetCapabilities(ctx, caller.HubToken, packID)
	if err != nil {
		return nil, err
	}
	readOp := selectReadOnlyOp(caps.Operations, auto.CapabilityHint)
	if readOp == nil {
		return &ExecutionResult{HasFindings: false, Summary: "No read-only inspection operations available"}, nil
	}
	res, err := r.Client.RunReadOperation(ctx, caller.HubToken, packID, readOp.ID, map[string]any{"query": strings.TrimSpace(auto.Prompt)}, nil)
	if err != nil {
		return nil, err
	}
	if count, summary := summarizeReadFindings(res); count > 0 {
		return &ExecutionResult{HasFindings: true, FindingsCount: count, Title: auto.Name, WorkspaceID: st.SessionID, DeepLink: h5URL,
			Summary: fmt.Sprintf("%s\n🔗 查看详情：%s", summary, h5URL),
			Payload: map[string]any{"session_id": st.SessionID, "pack_id": packID, "op_id": readOp.ID, "h5_url": h5URL, "data": res.Data}}, nil
	}
	return &ExecutionResult{HasFindings: false, Summary: "No anomalies detected"}, nil
}

func (r *BizAutomationRunner) resolvePackID(ctx context.Context, hubToken, domain string) (string, bool) {
	target := strings.TrimSpace(domain)
	lister, ok := r.Client.(bizsession.PackLister)
	if !ok || lister == nil {
		return target, target != ""
	}
	packs, err := lister.ListPacks(ctx, hubToken)
	for i := 0; err == nil && i < len(packs); i++ {
		if pid := strings.TrimSpace(packs[i].PackID); pid != "" && (target == "" || pid == target) {
			return pid, true
		}
	}
	return "", false
}

func selectReadOnlyOp(ops []bizsession.OperationSummary, hint string) *bizsession.OperationSummary {
	var best *bizsession.OperationSummary
	hint = strings.TrimSpace(hint)
	for i := range ops {
		if ops[i].IsWrite || strings.EqualFold(ops[i].Effect, "write") {
			continue
		}
		if hint != "" && ops[i].ID == hint {
			return &ops[i]
		}
		if best == nil || (!best.ReadOnly && (ops[i].ReadOnly || strings.EqualFold(ops[i].Effect, "read"))) {
			best = &ops[i]
		}
	}
	return best
}

func summarizeReadFindings(res *bizsession.ReadResultView) (int, string) {
	if res == nil {
		return 0, ""
	}
	if len(res.Candidates) > 0 {
		return len(res.Candidates), fmt.Sprintf("巡检发现 %d 条待核查记录。", len(res.Candidates))
	}
	raw, _ := json.Marshal(res.Data)
	switch v := res.Data.(type) {
	case []any:
		return len(v), fmt.Sprintf("巡检发现 %d 条异常/待处理项：%s", len(v), string(raw))
	case map[string]any:
		if len(v) > 0 && v["count"] != 0 && v["count"] != float64(0) && v["findings_count"] != 0 {
			return 1, fmt.Sprintf("巡检发现业务变更/异常：%s", string(raw))
		}
	case string:
		if s := strings.TrimSpace(v); s != "" && !strings.Contains(strings.ToUpper(s), "NO_ANOMALIES") {
			return 1, s
		}
	case nil:
		if len(res.A2UIView) > 0 {
			return 1, "巡检生成最新业务视图，请核查详情。"
		}
	}
	return 0, ""
}
