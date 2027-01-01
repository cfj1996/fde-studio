package bizsession

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

func scorePackMatch(lowerText string, p AccessiblePackItem) int {
	score := 0
	check := func(term string, weight int) {
		t := strings.ToLower(strings.TrimSpace(term))
		if len([]rune(t)) < 2 {
			return
		}
		if strings.Contains(lowerText, t) {
			score += weight
		}
	}
	check(p.PackID, 6)
	check(p.Title, 5)
	for _, tok := range splitSearchTerms(p.Title) {
		check(tok, 3)
	}
	for _, tag := range p.DomainTags {
		check(tag, 4)
	}
	for _, tok := range splitSearchTerms(p.Description) {
		check(tok, 2)
	}
	for _, op := range p.TopOps {
		check(op.OpID, 5)
		check(op.Title, 4)
		check(op.Domain, 3)
		for _, tok := range splitSearchTerms(op.Title) {
			check(tok, 2)
		}
	}
	return score
}

func splitSearchTerms(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == ',' || r == '，' || r == '、' || r == '/' || r == '-' || r == '_' || r == '.' || r == '（' || r == '）'
	})
	var out []string
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if len([]rune(f)) >= 2 {
			out = append(out, f)
		}
		runes := []rune(f)
		if len(runes) >= 4 && len(runes) <= 12 {
			for i := 0; i+2 <= len(runes); i += 2 {
				out = append(out, string(runes[i:i+2]))
			}
		}
	}
	return out
}

func buildStage1CatalogPrompt(text string, topPacks []AccessiblePackItem) string {
	type compactPack struct {
		ID   string   `json:"id"`
		Name string   `json:"name"`
		Tags []string `json:"tags,omitempty"`
		Ops  []string `json:"ops,omitempty"`
	}
	items := make([]compactPack, 0, len(topPacks))
	for _, p := range topPacks {
		ops := make([]string, 0, len(p.TopOps))
		for i, op := range p.TopOps {
			if i >= 5 {
				break
			}
			ops = append(ops, firstNonBlank(op.Title, op.OpID))
		}
		items = append(items, compactPack{ID: p.PackID, Name: firstNonBlank(p.Title, p.PackID), Tags: p.DomainTags, Ops: ops})
	}
	raw, _ := json.Marshal(map[string]any{"packs": items, "query": text})
	return string(raw)
}

func selectTopOperations(text string, ops []OperationSummary, k int) []OperationSummary {
	if len(ops) <= k {
		return append([]OperationSummary(nil), ops...)
	}
	lower := strings.ToLower(text)
	type scoredOp struct {
		op    OperationSummary
		score int
	}
	ranked := make([]scoredOp, 0, len(ops))
	for _, op := range ops {
		sc := 0
		for _, term := range append([]string{op.ID, op.Title, op.Aspect, op.Domain}, splitSearchTerms(op.Title+" "+op.Description)...) {
			t := strings.ToLower(strings.TrimSpace(term))
			if len([]rune(t)) >= 2 && strings.Contains(lower, t) {
				sc += 2
			}
		}
		ranked = append(ranked, scoredOp{op: op, score: sc})
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	out := make([]OperationSummary, 0, k)
	for i := 0; i < k; i++ {
		out = append(out, ranked[i].op)
	}
	return out
}

func resolveTriggeredOpIntent(opID string, ops []OperationSummary, prefill map[string]any, content string) ParsedIntent {
	for _, op := range ops {
		if op.ID == opID && (op.ReadOnly || !op.IsWrite) {
			in := prefill
			if in == nil {
				in = map[string]any{}
			}
			return ParsedIntent{Kind: IntentReadQuery, ReadOpID: opID, ReadInput: in}
		}
	}
	var initial map[string]map[string]any
	if len(prefill) > 0 {
		aspect := firstNonBlank(aspectForOp(ops, opID), "default")
		initial = map[string]map[string]any{aspect: prefill}
	}
	return ParsedIntent{Kind: IntentOpenDraft, OpIDs: []string{opID}, Initial: initial, Summary: firstNonBlank(content, "打开业务草稿")}
}

func inferOperationFromTopOps(text string, ops []OperationSummary, focus *FocusItem) ParsedIntent {
	if len(ops) == 0 {
		return ParsedIntent{Kind: IntentUnknown}
	}
	lower := strings.ToLower(text)
	isWriteHint := strings.Contains(text, "改") || strings.Contains(text, "修改") || strings.Contains(text, "调价") ||
		strings.Contains(text, "创建") || strings.Contains(text, "新建") || strings.Contains(text, "新增") ||
		strings.Contains(text, "上架") || strings.Contains(text, "下架") || strings.Contains(text, "设置") || strings.Contains(text, "更新")
	bestIdx := -1
	bestScore := 0
	for i, op := range ops {
		sc := 0
		for _, tok := range append([]string{op.Title, op.ID, op.Aspect}, splitSearchTerms(op.Title+" "+op.Description)...) {
			t := strings.ToLower(strings.TrimSpace(tok))
			if len([]rune(t)) >= 2 && strings.Contains(lower, t) {
				sc += 2
			}
		}
		if isWriteHint && op.IsWrite {
			sc += 2
		} else if !isWriteHint && (op.ReadOnly || !op.IsWrite) {
			sc += 1
		}
		if sc > bestScore {
			bestScore = sc
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return ParsedIntent{Kind: IntentUnknown}
	}
	chosen := ops[bestIdx]
	if chosen.IsWrite && !chosen.ReadOnly {
		initMap := map[string]map[string]any{}
		if focus != nil && focus.Key != "" {
			aspect := firstNonBlank(chosen.Aspect, "basic")
			initMap[aspect] = map[string]any{"id": focus.Key, "product_id": focus.Key}
		}
		return ParsedIntent{Kind: IntentOpenDraft, OpIDs: []string{chosen.ID}, Initial: initMap, Summary: firstNonBlank(chosen.Title, chosen.ID)}
	}
	return ParsedIntent{Kind: IntentReadQuery, ReadOpID: chosen.ID, ReadInput: map[string]any{"keyword": text}}
}

func buildContextAugmentedText(currentText string, contextMsgs []TimelineMessage) string {
	if len(contextMsgs) == 0 {
		return currentText
	}
	return currentText
}

// BuildLLMContextMessages builds bounded (max 20 turns after last_topic_seq) LLM history messages
// with all upstream pack data isolated in <untrusted_pack_data pack="..."> tags.
func BuildLLMContextMessages(contextMsgs []TimelineMessage) []map[string]string {
	out := make([]map[string]string, 0, len(contextMsgs))
	for _, m := range contextMsgs {
		content := ""
		if c, ok := m.Payload["content"].(string); ok {
			content = c
		}
		if m.Kind == KindA2UIView || m.Kind == KindExecutionReport {
			content = WrapUntrustedPackData(m.PackID, m.Payload, MaxUntrustedPackChars)
		}
		out = append(out, map[string]string{
			"role":    m.Role,
			"content": fmt.Sprintf("%s", content),
		})
	}
	return out
}
