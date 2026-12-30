package engine

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

var (
	reInputFieldRef = regexp.MustCompile(`\binput\.([a-zA-Z_][a-zA-Z0-9_]*)`)
	reDraftFieldRef = regexp.MustCompile(`\bdraft\.([a-zA-Z_][a-zA-Z0-9_]*)\.([a-zA-Z_][a-zA-Z0-9_]*)`)
)

func (m *DraftManager) evaluateDraft(ctx context.Context, eval *CELEvaluator, draft *SessionPlanDraft) error {
	for i := range draft.Sections {
		sec := &draft.Sections[i]
		op := m.opsByID[sec.OpID]
		sec.Missing = m.computeSectionMissing(op, sec)
	}
	allReady := true
	for i := range draft.Sections {
		sec := &draft.Sections[i]
		op := m.opsByID[sec.OpID]
		errs, err := m.evaluateSectionConstraintsAndRules(ctx, eval, draft, sec, op)
		if err != nil {
			return err
		}
		sec.RuleErrors = errs
		if len(sec.Missing) > 0 || len(sec.RuleErrors) > 0 || (sec.Prepare != nil && sec.Prepare.Status != PrepareStatusReady) {
			allReady = false
		}
	}
	draft.Ready = allReady
	return nil
}

func (m *DraftManager) computeSectionMissing(op *bizpack.Operation, sec *DraftSection) []string {
	if op == nil || op.Input == nil || len(op.Input.Required) == 0 {
		return []string{}
	}
	missing := make([]string, 0, len(op.Input.Required))
	for _, field := range op.Input.Required {
		if _, bound := sec.UpstreamBind[field]; bound {
			continue
		}
		val, exists := sec.Values[field]
		if !exists || isMissingFieldValue(val, op.Input.Properties[field]) {
			missing = append(missing, field)
		}
	}
	return missing
}

func isMissingFieldValue(val any, schema bizpack.SchemaDef) bool {
	if val == nil {
		return true
	}
	if s, ok := val.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	if schema.Type == "array" {
		n, ok := sliceLen(val)
		if ok {
			if n == 0 {
				return true
			}
			if schema.MinItems != nil && n < *schema.MinItems {
				return true
			}
		}
	}
	return false
}

func (m *DraftManager) evaluateSectionConstraintsAndRules(ctx context.Context, eval *CELEvaluator, draft *SessionPlanDraft, sec *DraftSection, op *bizpack.Operation) ([]RuleError, error) {
	errs := make([]RuleError, 0)
	if op == nil {
		return errs, nil
	}
	errs = append(errs, m.checkInputFieldConstraints(op, sec)...)
	scope := m.buildSectionEvalScope(draft, sec, op)

	for _, req := range op.Requires {
		if req.SatisfiableByAspect != "" && draftHasAspect(draft, op.Object, req.SatisfiableByAspect, m.opsByID) {
			continue
		}
		if strings.TrimSpace(req.RuntimeExpr) == "" || (sec.Prepare == nil && len(sec.Missing) > 0) {
			continue
		}
		ok, err := eval.EvalBool(ctx, req.RuntimeExpr, scope)
		if err != nil || !ok {
			msg := req.Hint
			if msg == "" {
				msg = fmt.Sprintf("requirement %s not satisfied", req.ID)
			}
			errs = append(errs, RuleError{RuleID: req.ID, Message: msg, Severity: "error"})
		}
	}

	for _, rule := range op.Rules {
		if ruleReferencesMissingInput(rule.Expr, sec.Missing) {
			continue
		}
		if ruleDependsOnMissingDraftField(rule.Expr, draft, sec) {
			continue
		}
		ok, err := eval.EvalBool(ctx, rule.Expr, scope)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			errs = append(errs, RuleError{RuleID: rule.ID, Message: rule.Message, Severity: "error"})
			continue
		}
		if !ok {
			sev := rule.Severity
			if sev == "" {
				sev = "error"
			}
			errs = append(errs, RuleError{RuleID: rule.ID, Message: rule.Message, Severity: sev})
		}
	}
	return errs, nil
}

func (m *DraftManager) checkInputFieldConstraints(op *bizpack.Operation, sec *DraftSection) []RuleError {
	if op.Input == nil {
		return nil
	}
	var errs []RuleError
	for _, field := range sortedStringKeys(op.Input.Properties) {
		val, exists := sec.Values[field]
		if !exists || val == nil {
			continue
		}
		if _, bound := sec.UpstreamBind[field]; bound && val == PendingUpstreamSentinel {
			continue
		}
		schema := m.resolveSchema(op.Input.Properties[field])
		if s, ok := val.(string); ok {
			runeLen := utf8.RuneCountInString(s)
			if schema.MinLength != nil && runeLen < *schema.MinLength {
				errs = append(errs, RuleError{RuleID: "schema:" + field + ".minLength", Message: fmt.Sprintf("%s 长度不能小于 %d", fieldTitle(field, schema), *schema.MinLength), Severity: "error"})
			}
			if schema.MaxLength != nil && runeLen > *schema.MaxLength {
				errs = append(errs, RuleError{RuleID: "schema:" + field + ".maxLength", Message: fmt.Sprintf("%s 长度不能超过 %d", fieldTitle(field, schema), *schema.MaxLength), Severity: "error"})
			}
		}
		if len(schema.Enum) > 0 && !matchesEnum(val, schema.Enum) {
			errs = append(errs, RuleError{RuleID: "schema:" + field + ".enum", Message: fmt.Sprintf("%s 取值不在允许范围内", fieldTitle(field, schema)), Severity: "error"})
		}
	}
	return errs
}

func (m *DraftManager) buildSectionEvalScope(draft *SessionPlanDraft, sec *DraftSection, op *bizpack.Operation) map[string]any {
	var celCtx map[string]any
	if draft != nil && len(draft.envParams) > 0 {
		celCtx = (&SessionContext{EnvParams: draft.envParams}).toCELMapAt(draft.PackID, m.now())
	} else {
		celCtx = map[string]any{"env": map[string]any{}}
	}
	return map[string]any{
		"input":   nonNilMap(deepCloneMap(sec.Values)),
		"prepare": buildSectionPrepareMap(op, sec.Prepare),
		"draft":   buildDraftAspectsMap(draft, op),
		"ctx":     celCtx,
	}
}

func buildSectionPrepareMap(op *bizpack.Operation, prep *PrepareOutcome) map[string]any {
	out := make(map[string]any)
	if op != nil && op.Prepare != nil {
		for _, step := range op.Prepare.Steps {
			if step.ID != "" {
				out[step.ID] = map[string]any{}
			}
		}
	}
	if prep != nil {
		for k, v := range prep.Steps {
			out[k] = v
		}
		for k, v := range prep.Vars {
			if _, exists := out[k]; !exists {
				out[k] = v
			}
		}
	}
	return out
}

func buildDraftAspectsMap(draft *SessionPlanDraft, op *bizpack.Operation) map[string]any {
	out := make(map[string]any)
	if op != nil {
		for _, req := range op.Requires {
			if req.SatisfiableByAspect != "" {
				out[req.SatisfiableByAspect] = map[string]any{}
			}
		}
		if op.Input != nil {
			for _, prop := range op.Input.Properties {
				if prop.XFromUpstream != nil && prop.XFromUpstream.Aspect != "" {
					out[prop.XFromUpstream.Aspect] = map[string]any{}
				}
			}
		}
	}
	if draft != nil {
		for _, sec := range draft.Sections {
			out[sec.Aspect] = nonNilMap(deepCloneMap(sec.Values))
		}
	}
	return out
}

func (m *DraftManager) resolveSchema(def bizpack.SchemaDef) bizpack.SchemaDef {
	if !strings.HasPrefix(def.Ref, "type:") {
		return def
	}
	refID := strings.TrimPrefix(def.Ref, "type:")
	target, ok := m.sharedTypes[refID]
	if !ok {
		return def
	}
	merged := target
	if def.Title != "" {
		merged.Title = def.Title
	}
	if def.Description != "" {
		merged.Description = def.Description
	}
	if def.Default != nil {
		merged.Default = def.Default
	}
	if def.XFromContext != "" {
		merged.XFromContext = def.XFromContext
	}
	if def.XFromUpstream != nil {
		merged.XFromUpstream = def.XFromUpstream
	}
	if def.XUploadChannel != "" {
		merged.XUploadChannel = def.XUploadChannel
	}
	return merged
}

func validateAllowedInputField(op *bizpack.Operation, field string) error {
	if op == nil || op.Input == nil {
		return nil
	}
	if op.Input.AdditionalProperties != nil && !*op.Input.AdditionalProperties {
		if _, ok := op.Input.Properties[field]; !ok {
			return fmt.Errorf("engine: unknown field %q for operation %q (additionalProperties: false)", field, op.ID)
		}
	}
	return nil
}

func canRunSectionPrepare(op *bizpack.Operation, values map[string]any) bool {
	if op == nil || op.Prepare == nil {
		return false
	}
	refs := collectPrepareInputRefs(op.Prepare)
	for _, field := range refs {
		val, exists := values[field]
		if !exists || isEmptyValue(val) {
			return false
		}
	}
	return true
}

func prepareReferencesField(prep *bizpack.PrepareSpec, field string) bool {
	for _, ref := range collectPrepareInputRefs(prep) {
		if ref == field {
			return true
		}
	}
	return false
}

func collectPrepareInputRefs(prep *bizpack.PrepareSpec) []string {
	if prep == nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	scan := func(expr string) {
		for _, match := range reInputFieldRef.FindAllStringSubmatch(expr, -1) {
			if len(match) > 1 && !seen[match[1]] {
				seen[match[1]] = true
				out = append(out, match[1])
			}
		}
	}
	scan(prep.When)
	for _, st := range prep.Steps {
		scan(st.When)
		for _, k := range sortedStringKeys(st.With) {
			scan(st.With[k])
		}
		scan(st.Let)
		if st.Select != nil {
			scan(st.Select.From)
			scan(st.Select.Where)
		}
	}
	return out
}

func ruleReferencesMissingInput(expr string, missing []string) bool {
	if len(missing) == 0 {
		return false
	}
	missSet := make(map[string]bool, len(missing))
	for _, f := range missing {
		missSet[f] = true
	}
	for _, match := range reInputFieldRef.FindAllStringSubmatch(expr, -1) {
		if len(match) > 1 && missSet[match[1]] {
			return true
		}
	}
	return false
}

func ruleDependsOnMissingDraftField(expr string, draft *SessionPlanDraft, sec *DraftSection) bool {
	if sec.Prepare != nil && len(sec.Prepare.Steps) > 0 {
		return false
	}
	for _, match := range reDraftFieldRef.FindAllStringSubmatch(expr, -1) {
		if len(match) < 3 {
			continue
		}
		aspect, field := match[1], match[2]
		for _, other := range draft.Sections {
			if other.Aspect == aspect && containsString(other.Missing, field) {
				return true
			}
		}
	}
	return false
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func draftHasAspect(draft *SessionPlanDraft, objectID, aspect string, opsByID map[string]*bizpack.Operation) bool {
	if draft == nil {
		return false
	}
	for _, sec := range draft.Sections {
		if sec.Aspect != aspect {
			continue
		}
		if objectID == "" {
			return true
		}
		if op, ok := opsByID[sec.OpID]; ok && op.Object == objectID {
			return true
		}
	}
	return false
}

func cloneDraftSections(in []DraftSection) []DraftSection {
	out := make([]DraftSection, len(in))
	for i, sec := range in {
		cp := sec
		cp.Values = nonNilMap(deepCloneMap(sec.Values))
		cp.UpstreamBind = cloneUpstreamBinds(sec.UpstreamBind)
		cp.Missing = append([]string{}, sec.Missing...)
		cp.RuleErrors = append([]RuleError{}, sec.RuleErrors...)
		out[i] = cp
	}
	return out
}

func cloneUpstreamBinds(in map[string]UpstreamRef) map[string]UpstreamRef {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]UpstreamRef, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func findDraftSectionIndex(sections []DraftSection, aspectOrOpID string) int {
	for i, sec := range sections {
		if sec.Aspect == aspectOrOpID || sec.OpID == aspectOrOpID {
			return i
		}
	}
	return -1
}

func normalizeMapSlice(v any) []map[string]any {
	switch tv := v.(type) {
	case []any:
		out := make([]map[string]any, 0, len(tv))
		for _, elem := range tv {
			if m, ok := elem.(map[string]any); ok {
				out = append(out, deepCloneMap(m))
			}
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, 0, len(tv))
		for _, m := range tv {
			out = append(out, deepCloneMap(m))
		}
		return out
	default:
		return []map[string]any{}
	}
}

func mapSliceToAnySlice(rows []map[string]any) []any {
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = r
	}
	return out
}

func sliceLen(v any) (int, bool) {
	switch tv := v.(type) {
	case []any:
		return len(tv), true
	case []map[string]any:
		return len(tv), true
	case []string:
		return len(tv), true
	default:
		return 0, false
	}
}

func isEmptyValue(v any) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	return false
}

func formatOptionalStr(v any) string {
	if v == nil {
		return ""
	}
	return formatScalarString(v)
}

func matchesEnum(val any, enum []any) bool {
	s := formatScalarString(val)
	for _, allowed := range enum {
		if formatScalarString(allowed) == s {
			return true
		}
	}
	return false
}

func fieldTitle(name string, schema bizpack.SchemaDef) string {
	if strings.TrimSpace(schema.Title) != "" {
		return schema.Title
	}
	return name
}
