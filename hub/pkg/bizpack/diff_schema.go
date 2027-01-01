package bizpack

import (
	"fmt"
	"strings"
)

func detectRequestResponseBreaking(oldR, newR *RequestResponse) []string {
	if oldR == nil {
		return nil
	}
	if newR == nil {
		return []string{"removed request response spec"}
	}
	var reasons []string
	if oldR.Mapping != newR.Mapping {
		reasons = append(reasons, fmt.Sprintf("response mapping changed from %q to %q", oldR.Mapping, newR.Mapping))
	}
	if oldR.ItemMapping != newR.ItemMapping {
		reasons = append(reasons, fmt.Sprintf("response item_mapping changed from %q to %q", oldR.ItemMapping, newR.ItemMapping))
	}
	if oldR.KeepRaw && !newR.KeepRaw {
		reasons = append(reasons, "response keep_raw disabled")
	}
	reasons = append(reasons, detectOutputSchemaBreaking(oldR.DataSchema, newR.DataSchema, "")...)
	return reasons
}

// detectTypeSchemaBreaking recursively checks a reusable SchemaDef (e.g. Shared.Types or
// Object.Fields) for breaking structural or constraint changes while ignoring display-only
// fields (title, description, x-labels, x-aliases).
func detectTypeSchemaBreaking(oldS, newS *SchemaDef, prefix string) []string {
	if oldS == nil && newS == nil {
		return nil
	}
	if oldS == nil || newS == nil {
		return []string{fmt.Sprintf("changed schema %q presence", schemaLabel(prefix))}
	}

	var reasons []string
	if oldS.Type != newS.Type || oldS.Ref != newS.Ref {
		reasons = append(reasons, fmt.Sprintf("changed schema %q type/ref", schemaLabel(prefix)))
	}
	if !intPtrEqual(oldS.Scale, newS.Scale) {
		reasons = append(reasons, fmt.Sprintf("changed schema %q scale", schemaLabel(prefix)))
	}
	if oldS.Nullable != newS.Nullable {
		reasons = append(reasons, fmt.Sprintf("changed schema %q nullable", schemaLabel(prefix)))
	}
	if (oldS.AdditionalProperties == nil || *oldS.AdditionalProperties) &&
		newS.AdditionalProperties != nil && !*newS.AdditionalProperties {
		reasons = append(reasons, fmt.Sprintf("schema %q tightened additionalProperties to false", schemaLabel(prefix)))
	}
	oldReq := toStringSet(oldS.Required)
	for _, r := range newS.Required {
		if _, ok := oldReq[r]; !ok {
			reasons = append(reasons, fmt.Sprintf("added required field %q", joinPath(prefix, r)))
		}
	}
	newReq := toStringSet(newS.Required)
	for _, r := range oldS.Required {
		if _, ok := newReq[r]; !ok {
			reasons = append(reasons, fmt.Sprintf("field %q no longer required", joinPath(prefix, r)))
		}
	}
	reasons = append(reasons, detectEnumNarrowed(oldS.Enum, newS.Enum, prefix)...)
	for _, k := range sortedMapKeys(oldS.Properties) {
		p := joinPath(prefix, k)
		newProp, ok := newS.Properties[k]
		if !ok {
			reasons = append(reasons, fmt.Sprintf("removed nested field %q", p))
			continue
		}
		oldProp := oldS.Properties[k]
		reasons = append(reasons, detectTypeSchemaBreaking(&oldProp, &newProp, p)...)
	}
	if oldS.Items != nil || newS.Items != nil {
		reasons = append(reasons, detectTypeSchemaBreaking(oldS.Items, newS.Items, joinPath(prefix, "[]"))...)
	}
	return reasons
}

func detectInputSchemaBreaking(oldS, newS *SchemaDef, prefix string) []string {
	if oldS == nil && newS == nil {
		return nil
	}
	if oldS == nil {
		var reasons []string
		for _, r := range newS.Required {
			reasons = append(reasons, fmt.Sprintf("added required input field %q", joinPath(prefix, r)))
		}
		return reasons
	}
	if newS == nil {
		return []string{fmt.Sprintf("removed input schema %q", schemaLabel(prefix))}
	}

	var reasons []string
	if oldS.Type != newS.Type || oldS.Ref != newS.Ref {
		reasons = append(reasons, fmt.Sprintf("changed input schema %q type/ref", schemaLabel(prefix)))
	}
	if !intPtrEqual(oldS.Scale, newS.Scale) {
		reasons = append(reasons, fmt.Sprintf("changed input schema %q scale", schemaLabel(prefix)))
	}
	if oldS.Nullable && !newS.Nullable {
		reasons = append(reasons, fmt.Sprintf("input schema %q no longer nullable", schemaLabel(prefix)))
	}
	if (oldS.AdditionalProperties == nil || *oldS.AdditionalProperties) &&
		newS.AdditionalProperties != nil && !*newS.AdditionalProperties {
		reasons = append(reasons, fmt.Sprintf("input schema %q tightened additionalProperties to false", schemaLabel(prefix)))
	}
	oldReq := toStringSet(oldS.Required)
	for _, r := range newS.Required {
		if _, ok := oldReq[r]; !ok {
			reasons = append(reasons, fmt.Sprintf("added required input field %q", joinPath(prefix, r)))
		}
	}
	reasons = append(reasons, detectEnumNarrowed(oldS.Enum, newS.Enum, prefix)...)
	for _, k := range sortedMapKeys(oldS.Properties) {
		p := joinPath(prefix, k)
		newProp, ok := newS.Properties[k]
		if !ok {
			reasons = append(reasons, fmt.Sprintf("removed input field %q", p))
			continue
		}
		oldProp := oldS.Properties[k]
		reasons = append(reasons, detectInputSchemaBreaking(&oldProp, &newProp, p)...)
	}
	if oldS.Items != nil || newS.Items != nil {
		reasons = append(reasons, detectInputSchemaBreaking(oldS.Items, newS.Items, joinPath(prefix, "[]"))...)
	}
	return reasons
}

func detectOutputSchemaBreaking(oldS, newS *SchemaDef, prefix string) []string {
	if oldS == nil {
		return nil
	}
	if newS == nil {
		return []string{fmt.Sprintf("removed output_schema %q", schemaLabel(prefix))}
	}

	var reasons []string
	if oldS.Type != newS.Type || oldS.Ref != newS.Ref {
		reasons = append(reasons, fmt.Sprintf("changed output_schema %q type/ref", schemaLabel(prefix)))
	}
	if !intPtrEqual(oldS.Scale, newS.Scale) {
		reasons = append(reasons, fmt.Sprintf("changed output_schema %q scale", schemaLabel(prefix)))
	}
	if !oldS.Nullable && newS.Nullable {
		reasons = append(reasons, fmt.Sprintf("output_schema %q became nullable", schemaLabel(prefix)))
	}
	newReq := toStringSet(newS.Required)
	for _, r := range oldS.Required {
		if _, ok := newReq[r]; !ok {
			reasons = append(reasons, fmt.Sprintf("output_schema field %q no longer required", joinPath(prefix, r)))
		}
	}
	for _, k := range sortedMapKeys(oldS.Properties) {
		p := joinPath(prefix, k)
		newProp, ok := newS.Properties[k]
		if !ok {
			reasons = append(reasons, fmt.Sprintf("removed output_schema field %q", p))
			continue
		}
		oldProp := oldS.Properties[k]
		reasons = append(reasons, detectOutputSchemaBreaking(&oldProp, &newProp, p)...)
	}
	if oldS.Items != nil || newS.Items != nil {
		reasons = append(reasons, detectOutputSchemaBreaking(oldS.Items, newS.Items, joinPath(prefix, "[]"))...)
	}
	return reasons
}

func detectEnumNarrowed(oldEnum, newEnum []any, prefix string) []string {
	if len(newEnum) == 0 {
		return nil
	}
	if len(oldEnum) == 0 {
		return []string{fmt.Sprintf("added enum constraint on %q", schemaLabel(prefix))}
	}
	newSet := make(map[string]struct{}, len(newEnum))
	for _, v := range newEnum {
		if b, err := marshalJCS(v); err == nil {
			newSet[string(b)] = struct{}{}
		}
	}
	for _, v := range oldEnum {
		b, err := marshalJCS(v)
		if err != nil {
			continue
		}
		if _, ok := newSet[string(b)]; !ok {
			return []string{fmt.Sprintf("narrowed enum on %q", schemaLabel(prefix))}
		}
	}
	return nil
}

func detectEffectsBreaking(oldEff, newEff []OperationEffect) []string {
	newSet := make(map[string]struct{}, len(newEff))
	for _, e := range newEff {
		if b, err := marshalJCS(e); err == nil {
			newSet[string(b)] = struct{}{}
		}
	}
	for _, e := range oldEff {
		if b, err := marshalJCS(e); err == nil {
			if _, ok := newSet[string(b)]; !ok {
				return []string{"operation effects changed or removed"}
			}
		}
	}
	return nil
}

func detectRequiresBreaking(oldReqs, newReqs []Requirement) []string {
	oldByID := make(map[string]Requirement, len(oldReqs))
	for _, r := range oldReqs {
		oldByID[r.ID] = r
	}
	var reasons []string
	for _, nr := range newReqs {
		or, ok := oldByID[nr.ID]
		if !ok {
			reasons = append(reasons, fmt.Sprintf("added requirement %q", nr.ID))
			continue
		}
		if or.RuntimeExpr != nr.RuntimeExpr || or.SatisfiableByAspect != nr.SatisfiableByAspect {
			reasons = append(reasons, fmt.Sprintf("modified requirement %q", nr.ID))
		}
	}
	return reasons
}

func detectCommitBreaking(oldC, newC *CommitSpec) []string {
	if oldC == nil && newC == nil {
		return nil
	}
	if oldC != nil && newC == nil {
		return []string{"commit removed (write operation became non-commit)"}
	}
	if oldC == nil && newC != nil {
		return []string{"commit added (non-commit operation became write)"}
	}
	var reasons []string
	if oldC.Mode == "read_modify_write" && newC.Mode != "read_modify_write" {
		reasons = append(reasons, fmt.Sprintf("commit.mode downgraded from %q to %q", oldC.Mode, newC.Mode))
	}
	if oldC.Call != newC.Call {
		reasons = append(reasons, fmt.Sprintf("commit.call changed from %q to %q", oldC.Call, newC.Call))
	}
	if oldC.OptimisticLock != nil && newC.OptimisticLock == nil {
		reasons = append(reasons, "commit.optimistic_lock removed")
	}
	return reasons
}

func detectRemovedRules(oldRules, newRules []RuleDef) []string {
	newIDs := make(map[string]struct{}, len(newRules))
	for _, r := range newRules {
		newIDs[r.ID] = struct{}{}
	}
	var removed []string
	for _, r := range oldRules {
		if _, ok := newIDs[r.ID]; !ok {
			removed = append(removed, fmt.Sprintf("removed rule %q", r.ID))
		}
	}
	return removed
}

func detectModifiedRuleExprs(oldRules, newRules []RuleDef) []string {
	oldByID := make(map[string]RuleDef, len(oldRules))
	for _, r := range oldRules {
		oldByID[r.ID] = r
	}
	var reasons []string
	for _, nr := range newRules {
		or, ok := oldByID[nr.ID]
		if !ok {
			continue
		}
		if strings.TrimSpace(or.Expr) != strings.TrimSpace(nr.Expr) {
			reasons = append(reasons, fmt.Sprintf("modified guardrail rule %q expr", nr.ID))
		}
	}
	return reasons
}

func detectModifiedSharedExprs(oldExprs, newExprs map[string]ExprMacroDef) []string {
	var reasons []string
	for _, k := range sortedMapKeys(oldExprs) {
		newE, ok := newExprs[k]
		if !ok {
			continue
		}
		if strings.TrimSpace(oldExprs[k].Expr) != strings.TrimSpace(newE.Expr) {
			reasons = append(reasons, fmt.Sprintf("modified shared expr %q", k))
		}
	}
	return reasons
}

func detectPermissionKeyRelaxation(oldPK, newPK PermissionKeySet) []string {
	var reasons []string
	newAll := toStringSet(newPK.AllOf)
	oldAny := toStringSet(oldPK.AnyOf)

	if len(oldPK.AllOf) > 0 && len(newPK.AllOf) == 0 && len(newPK.AnyOf) > 0 {
		reasons = append(reasons, "permission_keys relaxed: switched from all_of to any_of")
	} else {
		for _, k := range oldPK.AllOf {
			if _, ok := newAll[k]; !ok {
				reasons = append(reasons, fmt.Sprintf("permission_keys relaxed: removed required key %q", k))
			}
		}
	}
	if len(oldPK.AnyOf) > 0 && len(newPK.AnyOf) == 0 && len(newPK.AllOf) == 0 {
		reasons = append(reasons, "permission_keys relaxed: removed all any_of keys")
	} else if len(oldPK.AnyOf) > 0 {
		for _, k := range newPK.AnyOf {
			if _, ok := oldAny[k]; !ok {
				reasons = append(reasons, fmt.Sprintf("permission_keys relaxed: expanded any_of with %q", k))
			}
		}
	}
	return reasons
}

func isReadOnlyRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "get", "list", "search", "query", "read":
		return true
	default:
		return false
	}
}

func isHighRiskAddedOperation(op Operation) bool {
	if op.Commit != nil && strings.TrimSpace(op.Commit.Call) != "" {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(op.Confirm), "required") {
		return true
	}
	role := strings.TrimSpace(op.Role)
	return role != "" && !isReadOnlyRole(role)
}

func removedMapKeys[V any](label string, oldM, newM map[string]V) []string {
	var reasons []string
	for _, k := range sortedMapKeys(oldM) {
		if _, ok := newM[k]; !ok {
			reasons = append(reasons, fmt.Sprintf("removed %s %q", label, k))
		}
	}
	return reasons
}

func intPtrEqual(a, b *int) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func toStringSet(items []string) map[string]struct{} {
	out := make(map[string]struct{}, len(items))
	for _, s := range items {
		out[s] = struct{}{}
	}
	return out
}

func joinPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

func schemaLabel(prefix string) string {
	if prefix == "" {
		return "<root>"
	}
	return prefix
}

func joinReasons(reasons []string) string {
	return strings.Join(reasons, "; ")
}
