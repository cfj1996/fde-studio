package bizpack

import (
	"bytes"
	"fmt"
	"slices"
	"sort"
)

const (
	diffActionAdded    = "added"
	diffActionModified = "modified"
	diffActionRemoved  = "removed"

	RiskLevelLow    = "low"
	RiskLevelMedium = "medium"
	RiskLevelHigh   = "high"
)

// DiffChange describes a single resource-level change between two Pack versions.
type DiffChange struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Action    string `json:"action"` // added | modified | removed
	Breaking  bool   `json:"breaking"`
	RiskLevel string `json:"risk_level,omitempty"` // high | medium | low
	Reason    string `json:"reason"`
}

// DiffReport summarizes semantic changes and aggregate risk metrics between two Pack versions.
type DiffReport struct {
	Changes       []DiffChange `json:"changes"`
	BreakingCount int          `json:"breaking_count"`
	HighRiskCount int          `json:"high_risk_count"`
	HighestRisk   string       `json:"highest_risk,omitempty"`
}

// BuildDiffReport computes aggregate risk metrics from a list of DiffChange items.
func BuildDiffReport(changes []DiffChange) DiffReport {
	out := make([]DiffChange, len(changes))
	copy(out, changes)
	rep := DiffReport{
		Changes:     out,
		HighestRisk: RiskLevelLow,
	}
	for i := range rep.Changes {
		if rep.Changes[i].Breaking {
			rep.BreakingCount++
			rep.Changes[i].RiskLevel = RiskLevelHigh
		}
		if rep.Changes[i].RiskLevel == "" {
			rep.Changes[i].RiskLevel = defaultRiskForKind(rep.Changes[i].Kind)
		}
		if rep.Changes[i].RiskLevel == RiskLevelHigh {
			rep.HighRiskCount++
		}
		if riskRank(rep.Changes[i].RiskLevel) > riskRank(rep.HighestRisk) {
			rep.HighestRisk = rep.Changes[i].RiskLevel
		}
	}
	return rep
}

// DiffWithReport compares oldPack and newPack and returns both changes and aggregate risk report.
func DiffWithReport(oldPack, newPack *Pack) DiffReport {
	return BuildDiffReport(Diff(oldPack, newPack))
}

func riskRank(level string) int {
	switch level {
	case RiskLevelHigh:
		return 3
	case RiskLevelMedium:
		return 2
	case RiskLevelLow:
		return 1
	default:
		return 0
	}
}

func defaultRiskForKind(kind string) string {
	switch kind {
	case KindUISection, KindEvidence, KindConflict, KindPack:
		return RiskLevelLow
	default:
		return RiskLevelMedium
	}
}

// Diff compares oldPack and newPack without mutating either pack and returns a
// deterministically sorted list of changes ordered by (Kind, ID, Action).
func Diff(oldPack, newPack *Pack) []DiffChange {
	if oldPack == nil && newPack == nil {
		return nil
	}

	oldN := cloneForDiff(oldPack)
	newN := cloneForDiff(newPack)

	var changes []DiffChange
	diffManifest(oldPack == nil, newPack == nil, oldN.Manifest, newN.Manifest, &changes)
	diffResourceSlice(KindShared, oldN.Shared, newN.Shared, func(v Shared) string { return v.ID }, true, nil, classifySharedModifyRisk, &changes)
	diffResourceSlice(KindRequest, oldN.Requests, newN.Requests, func(v Request) string { return v.ID }, true, nil, wrapModifyClassifier(KindRequest, classifyRequestModify), &changes)
	diffResourceSlice(KindUploadChannel, oldN.UploadChannels, newN.UploadChannels, func(v UploadChannel) string { return v.ID }, true, nil, wrapModifyClassifier(KindUploadChannel, classifyUploadChannelModify), &changes)
	diffResourceSlice(KindValueSet, oldN.ValueSets, newN.ValueSets, func(v ValueSet) string { return v.ID }, true, nil, wrapModifyClassifier(KindValueSet, classifyValueSetModify), &changes)
	diffResourceSlice(KindObject, oldN.Objects, newN.Objects, func(v Object) string { return v.ID }, true, nil, wrapModifyClassifier(KindObject, classifyObjectModify), &changes)
	diffResourceSlice(KindMapping, oldN.Mappings, newN.Mappings, func(v Mapping) string { return v.ID }, true, nil, wrapModifyClassifier(KindMapping, classifyMappingModify), &changes)
	diffResourceSlice(KindOperation, oldN.Operations, newN.Operations, func(v Operation) string { return v.ID }, true, classifyOperationAdd, classifyOperationModifyRisk, &changes)
	diffResourceSlice(KindUISection, oldN.UISections, newN.UISections, func(v UISection) string { return v.ID }, false, nil, wrapModifyClassifier(KindUISection, classifyUISectionModify), &changes)
	diffResourceSlice(KindEvidence, oldN.Evidence, newN.Evidence, func(v Evidence) string { return v.ID }, false, nil, wrapModifyClassifier(KindEvidence, classifyEvidenceModify), &changes)
	diffResourceSlice(KindConflict, oldN.Conflicts, newN.Conflicts, func(v Conflict) string { return v.ID }, false, nil, wrapModifyClassifier(KindConflict, classifyConflictModify), &changes)
	diffModuleContracts(oldN, newN, &changes)

	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Kind != changes[j].Kind {
			return changes[i].Kind < changes[j].Kind
		}
		if changes[i].ID != changes[j].ID {
			return changes[i].ID < changes[j].ID
		}
		if changes[i].Action != changes[j].Action {
			return changes[i].Action < changes[j].Action
		}
		return changes[i].Reason < changes[j].Reason
	})
	return changes
}

func cloneForDiff(p *Pack) *Pack {
	if p == nil {
		return &Pack{}
	}
	norm, err := normalizePackClone(p)
	if err != nil {
		cp := *p
		return &cp
	}
	return norm
}

func diffManifest(oldNil, newNil bool, oldM, newM Manifest, out *[]DiffChange) {
	switch {
	case oldNil && !newNil:
		if newM.ID != "" {
			*out = append(*out, DiffChange{
				Kind: KindPack, ID: newM.ID, Action: diffActionAdded, Breaking: false, RiskLevel: RiskLevelLow, Reason: "pack added",
			})
		}
	case !oldNil && newNil:
		if oldM.ID != "" {
			*out = append(*out, DiffChange{
				Kind: KindPack, ID: oldM.ID, Action: diffActionRemoved, Breaking: true, RiskLevel: RiskLevelHigh, Reason: "pack removed",
			})
		}
	case !canonicalEqual(oldM, newM):
		breaking, reason := classifyManifestModify(oldM, newM)
		id := newM.ID
		if id == "" {
			id = oldM.ID
		}
		risk := RiskLevelLow
		if breaking {
			risk = RiskLevelHigh
		}
		*out = append(*out, DiffChange{
			Kind: KindPack, ID: id, Action: diffActionModified, Breaking: breaking, RiskLevel: risk, Reason: reason,
		})
	}
}

func wrapModifyClassifier[T any](kind string, fn func(oldItem, newItem T) (bool, string)) func(oldItem, newItem T) (bool, string, string) {
	return func(oldItem, newItem T) (bool, string, string) {
		breaking, reason := fn(oldItem, newItem)
		if breaking {
			return true, RiskLevelHigh, reason
		}
		return false, defaultRiskForKind(kind), reason
	}
}

func classifyOperationAdd(op Operation) (string, string) {
	if isHighRiskAddedOperation(op) {
		return RiskLevelHigh, "operation added: write/commit operation"
	}
	return RiskLevelLow, KindOperation + " added"
}

func diffResourceSlice[T any](
	kind string,
	oldItems, newItems []T,
	idFn func(T) string,
	removeBreaking bool,
	classifyAdd func(newItem T) (string, string),
	classifyModify func(oldItem, newItem T) (bool, string, string),
	out *[]DiffChange,
) {
	oldMap := make(map[string]T, len(oldItems))
	newMap := make(map[string]T, len(newItems))
	idSet := make(map[string]struct{}, len(oldItems)+len(newItems))

	for _, it := range oldItems {
		id := idFn(it)
		oldMap[id] = it
		idSet[id] = struct{}{}
	}
	for _, it := range newItems {
		id := idFn(it)
		newMap[id] = it
		idSet[id] = struct{}{}
	}

	for _, id := range sortedMapKeys(idSet) {
		oldVal, inOld := oldMap[id]
		newVal, inNew := newMap[id]
		switch {
		case !inOld && inNew:
			risk, reason := defaultRiskForKind(kind), kind+" added"
			if classifyAdd != nil {
				risk, reason = classifyAdd(newVal)
			}
			*out = append(*out, DiffChange{
				Kind: kind, ID: id, Action: diffActionAdded, Breaking: false, RiskLevel: risk, Reason: reason,
			})
		case inOld && !inNew:
			risk := defaultRiskForKind(kind)
			if removeBreaking {
				risk = RiskLevelHigh
			}
			*out = append(*out, DiffChange{
				Kind: kind, ID: id, Action: diffActionRemoved, Breaking: removeBreaking, RiskLevel: risk, Reason: kind + " removed",
			})
		case !canonicalEqual(oldVal, newVal):
			breaking, risk, reason := classifyModify(oldVal, newVal)
			if breaking {
				risk = RiskLevelHigh
			}
			*out = append(*out, DiffChange{
				Kind: kind, ID: id, Action: diffActionModified, Breaking: breaking, RiskLevel: risk, Reason: reason,
			})
		}
	}
}

func canonicalEqual(a, b any) bool {
	ba, errA := marshalJCS(a)
	bb, errB := marshalJCS(b)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(ba, bb)
}

func classifyManifestModify(oldM, newM Manifest) (bool, string) {
	var reasons []string
	if oldM.ID != newM.ID {
		reasons = append(reasons, fmt.Sprintf("pack id changed from %q to %q", oldM.ID, newM.ID))
	}
	if oldM.APIVersion != newM.APIVersion {
		reasons = append(reasons, fmt.Sprintf("apiVersion changed from %q to %q", oldM.APIVersion, newM.APIVersion))
	}
	if newM.SecurityEpoch < oldM.SecurityEpoch {
		reasons = append(reasons, fmt.Sprintf("security_epoch decreased from %d to %d", oldM.SecurityEpoch, newM.SecurityEpoch))
	}
	if oldM.Auth.Type != newM.Auth.Type || oldM.Auth.PermissionKeysRequest != newM.Auth.PermissionKeysRequest {
		reasons = append(reasons, "auth configuration changed")
	}
	oldScopes := toStringSet(oldM.Auth.RequiredScopes)
	for _, sc := range newM.Auth.RequiredScopes {
		if _, ok := oldScopes[sc]; !ok {
			reasons = append(reasons, fmt.Sprintf("added required oauth scope %q", sc))
		}
	}
	if len(reasons) > 0 {
		return true, joinReasons(reasons)
	}
	return false, "pack metadata updated"
}

func classifyOperationModifyRisk(oldOp, newOp Operation) (bool, string, string) {
	var reasons []string
	if oldOp.Object != newOp.Object {
		reasons = append(reasons, fmt.Sprintf("object changed from %q to %q", oldOp.Object, newOp.Object))
	}
	if oldOp.Role != newOp.Role {
		reasons = append(reasons, fmt.Sprintf("role changed from %q to %q", oldOp.Role, newOp.Role))
	}
	if oldOp.Aspect != newOp.Aspect {
		reasons = append(reasons, fmt.Sprintf("aspect changed from %q to %q", oldOp.Aspect, newOp.Aspect))
	}
	if oldOp.Confirm != newOp.Confirm {
		reasons = append(reasons, fmt.Sprintf("confirm changed from %q to %q", oldOp.Confirm, newOp.Confirm))
	}
	relaxReasons := detectPermissionKeyRelaxation(oldOp.PermissionKeys, newOp.PermissionKeys)
	if len(relaxReasons) > 0 {
		reasons = append(reasons, relaxReasons...)
	} else if !slices.Equal(oldOp.PermissionKeys.AllOf, newOp.PermissionKeys.AllOf) ||
		!slices.Equal(oldOp.PermissionKeys.AnyOf, newOp.PermissionKeys.AnyOf) {
		reasons = append(reasons, "permission_keys changed")
	}
	reasons = append(reasons, detectInputSchemaBreaking(oldOp.Input, newOp.Input, "")...)
	reasons = append(reasons, detectOutputSchemaBreaking(oldOp.OutputSchema, newOp.OutputSchema, "")...)
	reasons = append(reasons, detectEffectsBreaking(oldOp.Effects, newOp.Effects)...)
	reasons = append(reasons, detectRequiresBreaking(oldOp.Requires, newOp.Requires)...)
	reasons = append(reasons, detectCommitBreaking(oldOp.Commit, newOp.Commit)...)
	reasons = append(reasons, detectRemovedRules(oldOp.Rules, newOp.Rules)...)
	if oldOp.Readback != nil && newOp.Readback == nil {
		reasons = append(reasons, "readback removed")
	}
	ruleExprReasons := detectModifiedRuleExprs(oldOp.Rules, newOp.Rules)
	if len(reasons) > 0 {
		reasons = append(reasons, ruleExprReasons...)
		return true, RiskLevelHigh, joinReasons(reasons)
	}
	if len(ruleExprReasons) > 0 {
		return false, RiskLevelHigh, joinReasons(ruleExprReasons)
	}
	return false, RiskLevelMedium, "operation updated (non-breaking)"
}

func classifyRequestModify(oldReq, newReq Request) (bool, string) {
	var reasons []string
	if oldReq.Effect != newReq.Effect {
		reasons = append(reasons, fmt.Sprintf("request effect changed from %q to %q", oldReq.Effect, newReq.Effect))
	}
	if oldReq.Method != newReq.Method {
		reasons = append(reasons, fmt.Sprintf("request method changed from %q to %q", oldReq.Method, newReq.Method))
	}
	if oldReq.Path != newReq.Path {
		reasons = append(reasons, fmt.Sprintf("request path changed from %q to %q", oldReq.Path, newReq.Path))
	}
	reasons = append(reasons, detectInputSchemaBreaking(oldReq.Params, newReq.Params, "")...)
	reasons = append(reasons, detectRequestResponseBreaking(oldReq.Response, newReq.Response)...)
	if len(reasons) > 0 {
		return true, joinReasons(reasons)
	}
	return false, "request updated (non-breaking)"
}

func classifyObjectModify(oldObj, newObj Object) (bool, string) {
	var reasons []string
	if oldObj.Identity.Key != newObj.Identity.Key {
		reasons = append(reasons, fmt.Sprintf("identity.key changed from %q to %q", oldObj.Identity.Key, newObj.Identity.Key))
	}
	for _, k := range sortedMapKeys(oldObj.Fields) {
		oldF := oldObj.Fields[k]
		newF, ok := newObj.Fields[k]
		if !ok {
			reasons = append(reasons, fmt.Sprintf("removed object field %q", k))
			continue
		}
		reasons = append(reasons, detectTypeSchemaBreaking(&oldF, &newF, k)...)
	}
	for _, k := range sortedMapKeys(oldObj.Relations) {
		oldRel := oldObj.Relations[k]
		newRel, ok := newObj.Relations[k]
		if !ok {
			reasons = append(reasons, fmt.Sprintf("removed relation %q", k))
			continue
		}
		if oldRel.To != newRel.To || oldRel.Cardinality != newRel.Cardinality {
			reasons = append(reasons, fmt.Sprintf("changed relation %q target or cardinality", k))
		}
	}
	if len(reasons) > 0 {
		return true, joinReasons(reasons)
	}
	return false, "object updated (non-breaking)"
}

func classifyMappingModify(oldM, newM Mapping) (bool, string) {
	var reasons []string
	if oldM.Object != newM.Object {
		reasons = append(reasons, fmt.Sprintf("mapping object changed from %q to %q", oldM.Object, newM.Object))
	}
	for _, k := range sortedMapKeys(oldM.Fields) {
		oldF := oldM.Fields[k]
		newF, ok := newM.Fields[k]
		if !ok {
			reasons = append(reasons, fmt.Sprintf("removed mapping field %q", k))
			continue
		}
		if oldF.Wire != newF.Wire || oldF.Codec != newF.Codec {
			reasons = append(reasons, fmt.Sprintf("changed mapping field %q wire/codec", k))
		}
	}
	if len(reasons) > 0 {
		return true, joinReasons(reasons)
	}
	return false, "mapping updated (non-breaking)"
}

func classifySharedModifyRisk(oldS, newS Shared) (bool, string, string) {
	var reasons []string
	reasons = append(reasons, removedMapKeys("type", oldS.Types, newS.Types)...)
	reasons = append(reasons, removedMapKeys("codec", oldS.Codecs, newS.Codecs)...)
	reasons = append(reasons, removedMapKeys("envelope", oldS.Envelopes, newS.Envelopes)...)
	reasons = append(reasons, removedMapKeys("pagination", oldS.Paginations, newS.Paginations)...)
	reasons = append(reasons, removedMapKeys("headers_profile", oldS.HeadersProfiles, newS.HeadersProfiles)...)
	reasons = append(reasons, removedMapKeys("expr", oldS.Exprs, newS.Exprs)...)
	reasons = append(reasons, removedMapKeys("context_param", oldS.ContextParams, newS.ContextParams)...)

	for _, k := range sortedMapKeys(oldS.Types) {
		if newT, ok := newS.Types[k]; ok {
			oldT := oldS.Types[k]
			reasons = append(reasons, detectTypeSchemaBreaking(&oldT, &newT, "types."+k)...)
		}
	}
	for _, k := range sortedMapKeys(oldS.Codecs) {
		if newC, ok := newS.Codecs[k]; ok && !canonicalEqual(oldS.Codecs[k], newC) {
			reasons = append(reasons, fmt.Sprintf("modified codec %q", k))
		}
	}
	for _, k := range sortedMapKeys(newS.ContextParams) {
		newCP := newS.ContextParams[k]
		oldCP, existed := oldS.ContextParams[k]
		if newCP.Required && (!existed || !oldCP.Required) {
			reasons = append(reasons, fmt.Sprintf("added required context_param %q", k))
		}
	}
	exprReasons := detectModifiedSharedExprs(oldS.Exprs, newS.Exprs)
	if len(reasons) > 0 {
		reasons = append(reasons, exprReasons...)
		return true, RiskLevelHigh, joinReasons(reasons)
	}
	if len(exprReasons) > 0 {
		return false, RiskLevelHigh, joinReasons(exprReasons)
	}
	return false, RiskLevelMedium, "shared updated (non-breaking)"
}

func classifyUploadChannelModify(oldU, newU UploadChannel) (bool, string) {
	var reasons []string
	if oldU.Style != newU.Style {
		reasons = append(reasons, fmt.Sprintf("upload style changed from %q to %q", oldU.Style, newU.Style))
	}
	newAccept := toStringSet(newU.Accept)
	for _, m := range oldU.Accept {
		if _, ok := newAccept[m]; !ok {
			reasons = append(reasons, fmt.Sprintf("removed accepted mime %q", m))
		}
	}
	if newU.MaxMB > 0 && (oldU.MaxMB == 0 || newU.MaxMB < oldU.MaxMB) {
		reasons = append(reasons, fmt.Sprintf("max_mb tightened from %d to %d", oldU.MaxMB, newU.MaxMB))
	}
	if newU.MaxCount > 0 && (oldU.MaxCount == 0 || newU.MaxCount < oldU.MaxCount) {
		reasons = append(reasons, fmt.Sprintf("max_count tightened from %d to %d", oldU.MaxCount, newU.MaxCount))
	}
	if len(reasons) > 0 {
		return true, joinReasons(reasons)
	}
	return false, "upload_channel updated (non-breaking)"
}

func classifyValueSetModify(oldV, newV ValueSet) (bool, string) {
	if oldV.LoadRequest != newV.LoadRequest || oldV.ValueExpr != newV.ValueExpr {
		return true, "value_set load_request or value_expr changed"
	}
	return false, "value_set updated (non-breaking)"
}

func classifyUISectionModify(oldUI, newUI UISection) (bool, string) {
	if oldUI.ForOperation != newUI.ForOperation {
		return true, fmt.Sprintf("ui_section for_operation changed from %q to %q", oldUI.ForOperation, newUI.ForOperation)
	}
	return false, "ui_section updated"
}

func classifyEvidenceModify(_, _ Evidence) (bool, string) {
	return false, "evidence updated"
}

func classifyConflictModify(oldC, newC Conflict) (bool, string) {
	if oldC.Status == "resolved" && newC.Status != "resolved" {
		return true, fmt.Sprintf("conflict status reopened to %q", newC.Status)
	}
	return false, "conflict updated"
}
