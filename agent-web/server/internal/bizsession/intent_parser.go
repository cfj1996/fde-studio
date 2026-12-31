package bizsession

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// IntentKind classifies a conversational turn in BizPack v0.2 sessions.
type IntentKind string

const (
	IntentUnknown            IntentKind = "unknown"
	IntentOpenDraft          IntentKind = "open_draft"
	IntentReadQuery          IntentKind = "read_query"
	IntentPatchDraft         IntentKind = "patch_draft"
	IntentTextConfirmRefused IntentKind = "text_confirm_refused"
	IntentSelectCandidate    IntentKind = "select_candidate"
)

// ParseContext supplies session state needed to disambiguate user intent.
type ParseContext struct {
	PackID            string
	Operations        []OperationSummary
	HasActiveDraft    bool
	ActiveSections    []DraftSection
	HasPendingConfirm bool
	PendingCandidates []DisambiguateCandidate
	ActiveFocus       *FocusItem
}

// ParsedIntent is the structured output of IntentParser.
type ParsedIntent struct {
	Kind        IntentKind
	OpIDs       []string
	Initial     map[string]map[string]any
	ReadOpID    string
	ReadInput   map[string]any
	Patches     []DraftPatch
	CandidateID string
	Summary     string
}

// IntentParser is a pluggable interface for parsing conversational turns (rule-based or LLM).
type IntentParser interface {
	Parse(ctx context.Context, text string, pctx ParseContext) ParsedIntent
}

// RuleIntentParser provides deterministic parsing for kp-mall scenarios 1 & 2, queries,
// chat dictation patches, disambiguation selection, and text-confirm refusal.
type RuleIntentParser struct{}

func NewRuleIntentParser() *RuleIntentParser { return &RuleIntentParser{} }

var (
	reCandidatePick = regexp.MustCompile(`(?i)^(?:选|选择|第)?\s*(\d+)\s*(?:个|项)?$`)
	reBasePrice     = regexp.MustCompile(`(?:把\s*)?(?:商品)?(?:原价|价格)\s*(?:改成|改为|设为|调整为|是|:|：|=)?\s*(\d+(?:\.\d{1,2})?)`)
	reProductName   = regexp.MustCompile(`(?:把\s*)?(?:商品名称|商品名|名称|名字)\s*(?:改成|改为|设为|叫|是|:|：|=)?\s*([^\s,，。；;]+)`)
	reCategory      = regexp.MustCompile(`(?:把\s*)?(?:商品分类|分类)\s*(?:改成|改为|设为|是|:|：|=)?\s*([^\s,，。；;]+)`)
	reProductID     = regexp.MustCompile(`(?i)(?:商品\s*ID|product_id|prod_id)\s*(?:为|是|:|：|=)?\s*([a-zA-Z0-9_-]+)`)
	reLevelPrice    = regexp.MustCompile(`(?i)(?:把\s*)?(黑卡|svip|超级会员|vip|普通会员|普通)\s*(?:等级)?价(?:格)?\s*(?:改成|改为|设为|调整为|是|:|：|=)?\s*(\d+(?:\.\d{1,2})?)`)
	reQueryStrip    = regexp.MustCompile(`^(?:请帮我|帮我|请)?(?:查询|查看|搜索|查一下|找一下|找)(?:一下)?(?:商品详情|商品)?\s*`)
)

// Parse classifies text using pctx in strict safety precedence order.
func (p *RuleIntentParser) Parse(_ context.Context, text string, pctx ParseContext) ParsedIntent {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ParsedIntent{Kind: IntentUnknown}
	}
	if len(pctx.PendingCandidates) > 0 {
		if cid, ok := matchCandidatePick(trimmed, pctx.PendingCandidates); ok {
			return ParsedIntent{Kind: IntentSelectCandidate, CandidateID: cid}
		}
	}
	if pctx.HasPendingConfirm && isTextConfirmAttempt(trimmed) {
		return ParsedIntent{Kind: IntentTextConfirmRefused}
	}
	if pctx.HasActiveDraft {
		if patches := extractDraftPatches(trimmed, pctx.ActiveSections); len(patches) > 0 {
			return ParsedIntent{Kind: IntentPatchDraft, Patches: patches}
		}
	}
	if intent, ok := matchOpenDraftIntent(trimmed, pctx); ok {
		return intent
	}
	if intent, ok := matchReadQueryIntent(trimmed, pctx); ok {
		return intent
	}
	return ParsedIntent{Kind: IntentUnknown}
}

func isTextConfirmAttempt(text string) bool {
	norm := strings.ToLower(strings.TrimSpace(strings.Trim(text, "！!。.~～，,")))
	switch norm {
	case "确认", "确定", "同意", "保存", "确认保存", "确认提交", "同意保存", "同意执行", "提交", "好的确认", "是的确认", "confirm", "save", "yes", "ok":
		return true
	}
	return strings.HasPrefix(norm, "确认保存") || strings.HasPrefix(norm, "确认执行") || strings.HasPrefix(norm, "同意保存") || strings.HasPrefix(norm, "同意执行") || norm == "确认吧" || norm == "确定保存"
}

func matchCandidatePick(text string, cands []DisambiguateCandidate) (string, bool) {
	if m := reCandidatePick.FindStringSubmatch(text); len(m) == 2 {
		if idx, err := strconv.Atoi(m[1]); err == nil && idx >= 1 && idx <= len(cands) {
			return cands[idx-1].ID, true
		}
	}
	lower := strings.ToLower(text)
	for _, c := range cands {
		if strings.ToLower(c.ID) == lower || strings.ToLower(c.Label) == lower {
			return c.ID, true
		}
	}
	return "", false
}

func extractDraftPatches(text string, sections []DraftSection) []DraftPatch {
	if hasCreateIntent(text) {
		return nil
	}
	var patches []DraftPatch
	levelUpdates := extractLevelPrices(text)
	if len(levelUpdates) > 0 && hasSection(sections, "level_price") {
		patches = append(patches, DraftPatch{
			SectionAspect: "level_price", Field: "items", Value: mergeLevelItems(existingLevelItems(sections), levelUpdates),
		})
	}
	if hasSection(sections, "basic") {
		if m := reProductName.FindStringSubmatch(text); len(m) == 2 {
			patches = append(patches, DraftPatch{SectionAspect: "basic", Field: "name", Value: strings.TrimSpace(m[1])})
		}
		if m := reCategory.FindStringSubmatch(text); len(m) == 2 {
			patches = append(patches, DraftPatch{SectionAspect: "basic", Field: "category_id", Value: strings.TrimSpace(m[1])})
		}
		if len(levelUpdates) == 0 || strings.Contains(text, "原价") {
			if m := reBasePrice.FindStringSubmatch(text); len(m) == 2 {
				patches = append(patches, DraftPatch{SectionAspect: "basic", Field: "price", Value: formatMoney(m[1])})
			}
		}
	}
	return patches
}

func matchOpenDraftIntent(text string, pctx ParseContext) (ParsedIntent, bool) {
	wantsCreate, wantsLevel := hasCreateIntent(text), hasLevelPriceIntent(text)
	wantsTags := strings.Contains(text, "标签") && (strings.Contains(text, "设置") || strings.Contains(text, "添加") || strings.Contains(text, "配置") || strings.Contains(text, "修改"))
	switch {
	case wantsCreate && wantsLevel:
		basicOp := resolveOpID(pctx.Operations, "create", "basic", "mall.product.create_basic")
		levelOp := resolveOpID(pctx.Operations, "", "level_price", "mall.product.set_level_price")
		return ParsedIntent{Kind: IntentOpenDraft, OpIDs: []string{basicOp, levelOp}, Initial: extractInitialValues(text, pctx.ActiveFocus, true, true), Summary: "创建商品并配置等级价格"}, true
	case wantsLevel:
		levelOp := resolveOpID(pctx.Operations, "", "level_price", "mall.product.set_level_price")
		return ParsedIntent{Kind: IntentOpenDraft, OpIDs: []string{levelOp}, Initial: extractInitialValues(text, pctx.ActiveFocus, false, true), Summary: "配置等级价格"}, true
	case wantsCreate:
		basicOp := resolveOpID(pctx.Operations, "create", "basic", "mall.product.create_basic")
		return ParsedIntent{Kind: IntentOpenDraft, OpIDs: []string{basicOp}, Initial: extractInitialValues(text, pctx.ActiveFocus, true, false), Summary: "创建商品基本信息"}, true
	case wantsTags:
		tagsOp := resolveOpID(pctx.Operations, "", "tags", "mall.product.set_tags")
		initMap := map[string]map[string]any{}
		if pid := resolveProductID(text, pctx.ActiveFocus); pid != "" {
			initMap["tags"] = map[string]any{"product_id": pid}
		}
		return ParsedIntent{Kind: IntentOpenDraft, OpIDs: []string{tagsOp}, Initial: initMap, Summary: "设置商品标签"}, true
	default:
		return ParsedIntent{}, false
	}
}

func matchReadQueryIntent(text string, pctx ParseContext) (ParsedIntent, bool) {
	if !strings.Contains(text, "查询") && !strings.Contains(text, "查看") &&
		!strings.Contains(text, "搜索") && !strings.Contains(text, "查一下") &&
		!strings.Contains(text, "商品详情") {
		return ParsedIntent{}, false
	}
	input := map[string]any{}
	if m := reProductID.FindStringSubmatch(text); len(m) == 2 {
		input["id"], input["product_id"] = m[1], m[1]
	} else if kw := strings.TrimSpace(reQueryStrip.ReplaceAllString(text, "")); kw != "" {
		input["keyword"], input["name"] = kw, kw
	}
	return ParsedIntent{Kind: IntentReadQuery, ReadOpID: resolveReadOpID(pctx.Operations, "mall.product.get_detail"), ReadInput: input}, true
}

func hasCreateIntent(text string) bool {
	return strings.Contains(text, "商品") && (strings.Contains(text, "创建") || strings.Contains(text, "新建") || strings.Contains(text, "新增") || strings.Contains(text, "添加"))
}

func hasLevelPriceIntent(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(text, "等级价") || strings.Contains(text, "会员价") || strings.Contains(lower, "vip价") || strings.Contains(text, "黑卡价") || strings.Contains(lower, "svip价")
}

func extractInitialValues(text string, focus *FocusItem, includeBasic, includeLevel bool) map[string]map[string]any {
	out := make(map[string]map[string]any)
	if includeBasic {
		basic := map[string]any{}
		if m := reProductName.FindStringSubmatch(text); len(m) == 2 {
			basic["name"] = strings.TrimSpace(m[1])
		}
		if m := reCategory.FindStringSubmatch(text); len(m) == 2 {
			basic["category_id"] = strings.TrimSpace(m[1])
		}
		if m := reBasePrice.FindStringSubmatch(text); len(m) == 2 {
			basic["price"] = formatMoney(m[1])
		}
		if len(basic) > 0 {
			out["basic"] = basic
		}
	}
	if includeLevel {
		lvl := map[string]any{}
		if !includeBasic {
			if pid := resolveProductID(text, focus); pid != "" {
				lvl["product_id"] = pid
			}
		}
		if updates := extractLevelPrices(text); len(updates) > 0 {
			lvl["items"] = mergeLevelItems(nil, updates)
		}
		if len(lvl) > 0 {
			out["level_price"] = lvl
		}
	}
	return out
}

func resolveProductID(text string, focus *FocusItem) string {
	if m := reProductID.FindStringSubmatch(text); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	if focus != nil {
		return strings.TrimSpace(focus.Key)
	}
	return ""
}

func extractLevelPrices(text string) []map[string]any {
	matches := reLevelPrice.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(matches))
	for _, m := range matches {
		lvl := "normal"
		switch strings.ToLower(strings.TrimSpace(m[1])) {
		case "黑卡", "svip", "超级会员":
			lvl = "svip"
		case "vip":
			lvl = "vip"
		}
		out = append(out, map[string]any{"sku_id": "default", "level": lvl, "price": formatMoney(m[2])})
	}
	return out
}

func parseFallbackFieldValue(fp *FallbackPrompt, text string) any {
	if fp.SectionAspect == "level_price" && fp.Field == "items" {
		if parsed := extractLevelPrices(text); len(parsed) > 0 {
			return parsed
		}
		return []map[string]any{{"sku_id": "default", "level": "vip", "price": formatMoney(text)}}
	}
	if strings.Contains(fp.Field, "price") {
		return formatMoney(text)
	}
	return strings.TrimSpace(text)
}

func formatMoney(raw string) string {
	f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil {
		return strings.TrimSpace(raw)
	}
	return fmt.Sprintf("%.2f", f)
}

func hasSection(sections []DraftSection, aspect string) bool {
	for _, s := range sections {
		if s.Aspect == aspect {
			return true
		}
	}
	return false
}

func existingLevelItems(sections []DraftSection) []map[string]any {
	for _, s := range sections {
		if s.Aspect != "level_price" {
			continue
		}
		switch typed := s.Values["items"].(type) {
		case []map[string]any:
			return cloneMapSlice(typed)
		case []any:
			res := make([]map[string]any, 0, len(typed))
			for _, elem := range typed {
				if m, ok := elem.(map[string]any); ok {
					res = append(res, cloneMap(m))
				}
			}
			return res
		}
	}
	return nil
}

func mergeLevelItems(existing, updates []map[string]any) []map[string]any {
	out := cloneMapSlice(existing)
	for _, upd := range updates {
		lvl, sku, replaced := fmt.Sprint(upd["level"]), fmt.Sprint(upd["sku_id"]), false
		for i := range out {
			if fmt.Sprint(out[i]["level"]) == lvl && (fmt.Sprint(out[i]["sku_id"]) == sku || out[i]["sku_id"] == nil) {
				out[i]["sku_id"], out[i]["price"], replaced = sku, upd["price"], true
				break
			}
		}
		if !replaced {
			out = append(out, upd)
		}
	}
	return out
}

func cloneMap(m map[string]any) map[string]any {
	cp := make(map[string]any, len(m))
	for k, v := range m {
		cp[k] = v
	}
	return cp
}

func cloneMapSlice(in []map[string]any) []map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(in))
	for _, m := range in {
		out = append(out, cloneMap(m))
	}
	return out
}

func resolveOpID(ops []OperationSummary, role, aspect, fallback string) string {
	for _, op := range ops {
		if aspect != "" && op.Aspect == aspect && (role == "" || op.Role == role) {
			return op.ID
		}
	}
	return fallback
}

func resolveReadOpID(ops []OperationSummary, fallback string) string {
	for _, op := range ops {
		if op.ReadOnly || (!op.IsWrite && (op.Role == "read" || op.Role == "get" || op.Role == "list" || op.Role == "query")) {
			return op.ID
		}
	}
	return fallback
}
