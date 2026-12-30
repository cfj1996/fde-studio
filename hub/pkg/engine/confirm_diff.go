package engine

import (
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

var (
	highRiskDropFactor = big.NewRat(7, 10)
)

func (m *ConfirmManager) collectDraftOpDigests(draft *SessionPlanDraft, dig bizpack.Digests) (map[string]string, error) {
	out := make(map[string]string, len(draft.Sections))
	for _, sec := range draft.Sections {
		if _, ok := m.opsByID[sec.OpID]; !ok {
			return nil, fmt.Errorf("engine: unknown operation %q in draft", sec.OpID)
		}
		out[sec.OpID] = dig.OperationDigests[sec.OpID]
	}
	return out, nil
}

func (m *ConfirmManager) buildConfirmDiffAndPayload(draft *SessionPlanDraft) ([]DiffRow, map[string]any, string, bool) {
	rows := make([]DiffRow, 0)
	payload := make(map[string]any, len(draft.Sections))
	titles := make([]string, 0, len(draft.Sections))

	draftBasicPrice := findDraftBasicPrice(draft)

	for _, sec := range draft.Sections {
		op := m.opsByID[sec.OpID]
		title := sec.Title
		if title == "" && op != nil {
			title = op.Title
		}
		if title != "" {
			titles = append(titles, title)
		}
		var objID string
		var inputSchema *bizpack.SchemaDef
		if op != nil {
			objID = op.Object
			inputSchema = op.Input
		}
		policy := buildDLPPolicy(m.pack, objID, inputSchema)
		payload[sec.Aspect] = sanitizeForLLM(sec.Values, policy, DefaultLLMMaxRows, DefaultLLMMaxBytes)

		beforeMap := extractSectionBeforeMap(op, sec.Prepare)
		basePriceRef := beforeMap["price"]
		if basePriceRef == nil {
			basePriceRef = draftBasicPrice
		}
		secRows := m.buildSectionDiffRows(op, sec, beforeMap, basePriceRef, policy)
		rows = append(rows, secRows...)
	}

	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].HighRisk && !rows[j].HighRisk
	})
	hasHighRisk := false
	for _, r := range rows {
		if r.HighRisk {
			hasHighRisk = true
			break
		}
	}
	return rows, payload, strings.Join(titles, " + "), hasHighRisk
}

func (m *ConfirmManager) buildSectionDiffRows(op *bizpack.Operation, sec DraftSection, beforeMap map[string]any, basePriceRef any, policy dlpPolicy) []DiffRow {
	fields := collectDiffFieldOrder(op, sec.Values)
	rows := make([]DiffRow, 0, len(fields))
	for _, field := range fields {
		afterVal, exists := sec.Values[field]
		if !exists {
			continue
		}
		var schema bizpack.SchemaDef
		if op != nil && op.Input != nil {
			schema = m.resolveConfirmSchema(op.Input.Properties[field])
		}
		var beforeVal any
		if beforeMap != nil {
			beforeVal = beforeMap[field]
		}
		if beforeVal != nil && !policy.sensitive[field] && !policy.opaque[field] &&
			formatDiffValue(beforeVal) == formatDiffValue(afterVal) {
			continue
		}
		row := DiffRow{
			SectionAspect: sec.Aspect,
			Field:         field,
			Label:         fieldTitle(field, schema),
			Before:        formatBeforeValue(field, beforeVal, policy),
			After:         formatAfterValue(field, afterVal, policy),
		}
		row.HighRisk, row.RiskReason = detectRowHighRisk(op, field, schema, beforeVal, afterVal, basePriceRef)
		rows = append(rows, row)
	}
	return rows
}

func (m *ConfirmManager) resolveConfirmSchema(def bizpack.SchemaDef) bizpack.SchemaDef {
	if !strings.HasPrefix(def.Ref, "type:") {
		return def
	}
	target, ok := m.sharedTypes[strings.TrimPrefix(def.Ref, "type:")]
	if !ok {
		return def
	}
	merged := target
	if def.Title != "" {
		merged.Title = def.Title
	}
	if def.Sensitivity != "" {
		merged.Sensitivity = def.Sensitivity
	}
	if def.OpaqueToLLM {
		merged.OpaqueToLLM = true
	}
	return merged
}

func detectRowHighRisk(op *bizpack.Operation, field string, schema bizpack.SchemaDef, beforeVal, afterVal, basePriceRef any) (bool, string) {
	if op != nil && op.Role == "delete" {
		return true, "删除操作不可逆"
	}
	if isStatusField(field, schema) && formatOptionalStr(afterVal) == "off_sale" && formatOptionalStr(beforeVal) != "off_sale" {
		return true, "商品下架高风险操作"
	}
	if isPriceField(field, schema) {
		if isPriceDropOver30Percent(beforeVal, afterVal) {
			return true, "价格降幅超过 30%"
		}
	}
	if items, ok := asMapSlice(afterVal); ok && basePriceRef != nil {
		for _, item := range items {
			if p, exists := item["price"]; exists && isPriceDropOver30Percent(basePriceRef, p) {
				return true, "等级价格降幅超过 30%"
			}
		}
	}
	return false, ""
}

// isPriceDropOver30Percent checks exact mathematical inequality: after < before * 7/10
// using bizpack.ParseDecimal + math/big.Rat with zero float64 conversion.
func isPriceDropOver30Percent(beforeVal, afterVal any) bool {
	beforeRat, ok := parseExactDecimalRat(beforeVal)
	if !ok || beforeRat.Sign() <= 0 {
		return false
	}
	afterRat, ok := parseExactDecimalRat(afterVal)
	if !ok || afterRat.Sign() < 0 {
		return false
	}
	threshold := new(big.Rat).Mul(beforeRat, highRiskDropFactor)
	return afterRat.Cmp(threshold) < 0
}

func parseExactDecimalRat(v any) (*big.Rat, bool) {
	if v == nil {
		return nil, false
	}
	var dec bizpack.Decimal
	switch tv := v.(type) {
	case bizpack.Decimal:
		dec = tv
	case string:
		parsed, err := bizpack.ParseDecimal(strings.TrimSpace(tv))
		if err != nil {
			return nil, false
		}
		dec = parsed
	case json.Number:
		parsed, err := bizpack.ParseDecimal(strings.TrimSpace(string(tv)))
		if err != nil {
			return nil, false
		}
		dec = parsed
	case int:
		dec = bizpack.DecimalFromScaledInt(int64(tv), 0)
	case int64:
		dec = bizpack.DecimalFromScaledInt(tv, 0)
	default:
		return nil, false
	}
	rat, ok := new(big.Rat).SetString(dec.String())
	return rat, ok
}

func isPriceField(field string, schema bizpack.SchemaDef) bool {
	if schema.Type == "decimal" {
		return true
	}
	lower := strings.ToLower(field)
	return strings.Contains(lower, "price") || strings.Contains(lower, "amount")
}

func isStatusField(field string, schema bizpack.SchemaDef) bool {
	if strings.EqualFold(field, "status") {
		return true
	}
	for _, e := range schema.Enum {
		if formatScalarString(e) == "off_sale" {
			return true
		}
	}
	return false
}

func extractSectionBeforeMap(op *bizpack.Operation, prep *PrepareOutcome) map[string]any {
	if prep == nil || len(prep.Steps) == 0 {
		return nil
	}
	if op != nil && op.Commit != nil && op.Commit.LoadStep != "" {
		if m, ok := prep.Steps[op.Commit.LoadStep].(map[string]any); ok {
			return m
		}
	}
	for _, k := range sortedStringKeys(prep.Steps) {
		if m, ok := prep.Steps[k].(map[string]any); ok {
			return m
		}
	}
	return nil
}

func findDraftBasicPrice(draft *SessionPlanDraft) any {
	for _, sec := range draft.Sections {
		if sec.Aspect == "basic" {
			if p, ok := sec.Values["price"]; ok && p != nil {
				return p
			}
		}
	}
	return nil
}

func collectDiffFieldOrder(op *bizpack.Operation, values map[string]any) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, name := range orderedSectionFields(op, nil) {
		if _, ok := values[name]; ok && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, name := range sortedStringKeys(values) {
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

func formatBeforeValue(field string, v any, policy dlpPolicy) string {
	if v == nil {
		return UnknownValueLabel
	}
	if policy.sensitive[field] {
		return dlpRedactedSentinel
	}
	if policy.opaque[field] {
		return formatOpaqueSummary(v)
	}
	return formatDiffValue(redactValue(v, policy, 0, make(map[uintptr]bool)))
}

func formatAfterValue(field string, v any, policy dlpPolicy) string {
	if v == nil {
		return UnknownValueLabel
	}
	if policy.sensitive[field] {
		return dlpRedactedSentinel
	}
	if policy.opaque[field] {
		return formatOpaqueSummary(v)
	}
	if s, ok := v.(string); ok && s == PendingUpstreamSentinel {
		return "待上游步骤生成"
	}
	return formatDiffValue(redactValue(v, policy, 0, make(map[uintptr]bool)))
}

func formatDiffValue(v any) string {
	switch tv := v.(type) {
	case string:
		return tv
	case bizpack.Decimal:
		return tv.String()
	case json.Number:
		return tv.String()
	case bool, int, int64, int32, uint, uint64, uint32:
		return fmt.Sprint(tv)
	default:
		raw, err := json.Marshal(tv)
		if err != nil {
			return fmt.Sprint(tv)
		}
		return string(raw)
	}
}

func asMapSlice(v any) ([]map[string]any, bool) {
	switch tv := v.(type) {
	case []map[string]any:
		return tv, len(tv) > 0
	case []any:
		out := make([]map[string]any, 0, len(tv))
		for _, elem := range tv {
			m, ok := elem.(map[string]any)
			if !ok {
				return nil, false
			}
			out = append(out, m)
		}
		return out, len(out) > 0
	default:
		return nil, false
	}
}

func sortedOpDigestKVs(m map[string]string) []opDigestKV {
	keys := sortedStringKeys(m)
	out := make([]opDigestKV, 0, len(keys))
	for _, k := range keys {
		out = append(out, opDigestKV{OpID: k, Digest: m[k]})
	}
	return out
}

func opDigestKVsToMap(kvs []opDigestKV) map[string]string {
	out := make(map[string]string, len(kvs))
	for _, kv := range kvs {
		out[kv.OpID] = kv.Digest
	}
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func equalStringMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func cloneConfirmRecord(rec ConfirmRecord) ConfirmRecord {
	cp := rec
	cp.OperationDigests = cloneStringMap(rec.OperationDigests)
	return cp
}
