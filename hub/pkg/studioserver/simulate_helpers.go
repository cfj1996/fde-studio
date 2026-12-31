package studioserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

type memoryTokenProvider struct {
	mu    sync.RWMutex
	token string
}

func newMemoryTokenProvider(tok string) *memoryTokenProvider {
	return &memoryTokenProvider{token: strings.TrimSpace(tok)}
}

func (p *memoryTokenProvider) Set(tok string) {
	p.mu.Lock()
	p.token = strings.TrimSpace(tok)
	p.mu.Unlock()
}

func (p *memoryTokenProvider) AccessToken(_ context.Context, _ engine.Principal, _ string) (string, error) {
	p.mu.RLock()
	tok := p.token
	p.mu.RUnlock()
	return tok, nil
}

func selectOpsForMessage(
	ctx context.Context,
	sess *simSession,
	permKeys []string,
	visible []engine.OperationSummary,
	msg string,
) (allowed []string, denied []string) {
	visSet := make(map[string]bool, len(visible))
	for _, v := range visible {
		visSet[v.ID] = true
	}
	lowerMsg := strings.ToLower(strings.TrimSpace(msg))
	for _, op := range sess.pack.Operations {
		if strings.EqualFold(strings.TrimSpace(op.Exposure), "internal_only") {
			continue
		}
		if opMatchesMessage(op, lowerMsg) {
			if visSet[op.ID] {
				allowed = append(allowed, op.ID)
			} else {
				denied = append(denied, op.ID)
			}
		}
	}
	if len(allowed) == 0 && len(denied) == 0 && lowerMsg != "" {
		hits := sess.exec.Catalog().Search(ctx, sess.principal, permKeys, "", msg, 3)
		if len(hits) > 0 {
			allowed = append(allowed, hits[0].ID)
		}
	}
	return allowed, denied
}

func opMatchesMessage(op bizpack.Operation, lowerMsg string) bool {
	if lowerMsg == "" {
		return false
	}
	if strings.Contains(lowerMsg, strings.ToLower(op.ID)) {
		return true
	}
	if op.Intents != nil {
		for _, nf := range op.Intents.NotFor {
			if nf = strings.ToLower(strings.TrimSpace(nf)); nf != "" && strings.Contains(lowerMsg, nf) {
				return false
			}
		}
	}
	if matchPhrase(lowerMsg, op.Title) {
		return true
	}
	if op.Intents != nil {
		for _, ph := range op.Intents.Phrases {
			if matchPhrase(lowerMsg, ph) {
				return true
			}
		}
	}
	aspect := strings.ToLower(op.Aspect)
	switch {
	case op.Role == "create" || aspect == "basic":
		return strings.Contains(lowerMsg, "创建") || strings.Contains(lowerMsg, "新建") || strings.Contains(lowerMsg, "基本信息")
	case aspect == "level_price" || strings.Contains(strings.ToLower(op.ID), "level_price"):
		return strings.Contains(lowerMsg, "等级价") || strings.Contains(lowerMsg, "会员价") || strings.Contains(lowerMsg, "vip")
	case aspect == "tags" || strings.Contains(strings.ToLower(op.ID), "tag"):
		return strings.Contains(lowerMsg, "标签") || strings.Contains(lowerMsg, "分组")
	default:
		return false
	}
}

func matchPhrase(lowerMsg, candidate string) bool {
	c := strings.ToLower(strings.TrimSpace(candidate))
	if c == "" {
		return false
	}
	if strings.Contains(lowerMsg, c) {
		return true
	}
	return len([]rune(lowerMsg)) >= 4 && strings.Contains(c, lowerMsg)
}

func toEnginePatches(dp *SimulateDraftPatch) []engine.DraftPatch {
	if dp == nil {
		return nil
	}
	if len(dp.Patches) > 0 {
		out := make([]engine.DraftPatch, len(dp.Patches))
		copy(out, dp.Patches)
		return out
	}
	keys := make([]string, 0, len(dp.Values))
	for k := range dp.Values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]engine.DraftPatch, 0, len(keys))
	for _, k := range keys {
		out = append(out, engine.DraftPatch{
			SectionAspect: dp.SectionAspect,
			Field:         k,
			Value:         dp.Values[k],
		})
	}
	return out
}

func buildCELTrace(draft *engine.SessionPlanDraft) (TraceStep, int, int) {
	var ruleErrs []engine.RuleError
	var missing []string
	for _, sec := range draft.Sections {
		ruleErrs = append(ruleErrs, sec.RuleErrors...)
		for _, m := range sec.Missing {
			missing = append(missing, sec.Aspect+"."+m)
		}
	}
	if len(ruleErrs) > 0 {
		return TraceStep{
			Stage:   "cel_rules",
			Status:  "blocked",
			Summary: fmt.Sprintf("CEL 业务规则拦截（%d 条违规：%s）", len(ruleErrs), ruleErrs[0].Message),
			Detail:  map[string]any{"rule_errors": ruleErrs, "missing": missing},
		}, len(ruleErrs), len(missing)
	}
	if len(missing) > 0 {
		return TraceStep{
			Stage:   "cel_rules",
			Status:  "warn",
			Summary: fmt.Sprintf("CEL 规则无违规，尚缺 %d 个必填项", len(missing)),
			Detail:  map[string]any{"missing": missing},
		}, 0, len(missing)
	}
	return TraceStep{
		Stage:   "cel_rules",
		Status:  "ok",
		Summary: "全部 CEL 业务规则与必填校验通过",
	}, 0, 0
}

func buildReadbackTrace(report *engine.ExecutionReport) TraceStep {
	verified := 0
	for _, st := range report.Steps {
		if st.ReadbackVerified {
			verified++
		}
	}
	status := "ok"
	if verified < len(report.Steps) {
		status = "warn"
	}
	return TraceStep{
		Stage:   "readback",
		Status:  status,
		Summary: fmt.Sprintf("回读核验通过 %d/%d 步", verified, len(report.Steps)),
		Detail:  map[string]any{"verified_steps": verified, "total_steps": len(report.Steps)},
	}
}

func resolveSimPermissions(ctx context.Context, sess *simSession, reqPerms []string) []string {
	if reqPerms != nil {
		return append([]string(nil), reqPerms...)
	}
	if sess.hasLiveBaseURL && strings.TrimSpace(sess.pack.Manifest.Auth.PermissionKeysRequest) != "" {
		if uid, keys, err := sess.exec.Requests().FetchPermissionKeys(ctx, sess.principal); err == nil && len(keys) > 0 {
			if strings.TrimSpace(uid) != "" {
				sess.principal.UpstreamUser = uid
			}
			return keys
		}
	}
	return collectAllPackPermKeys(sess.pack)
}

func collectAllPackPermKeys(p *bizpack.Pack) []string {
	set := make(map[string]struct{})
	for _, op := range p.Operations {
		for _, k := range op.PermissionKeys.AllOf {
			if trimmed := strings.TrimSpace(k); trimmed != "" {
				set[trimmed] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func mergeContextParams(sessCtx *engine.SessionContext, params map[string]string) {
	if sessCtx.EnvParams == nil {
		sessCtx.EnvParams = make(map[string]any)
	}
	for k, v := range params {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			sessCtx.EnvParams[trimmed] = v
		}
	}
}

func newSessionID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "sim-default"
	}
	return "sim-" + hex.EncodeToString(buf)
}
