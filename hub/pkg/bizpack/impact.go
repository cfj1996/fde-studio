package bizpack

import (
	"sort"
	"strings"
)

// ImpactReport summarizes upstream evidence changes and their affected
// objects, operations, and rules within a BizPack.
type ImpactReport struct {
	ChangedEvidence []string `json:"changed_evidence"`
	MissingEvidence []string `json:"missing_evidence"`
	ShiftedSymbols  []string `json:"shifted_symbols"`
	Objects         []string `json:"objects"`
	Operations      []string `json:"operations"`
	Rules           []string `json:"rules"` // "<op_id>#/rules/<rule_id>"
}

// AnalyzeImpact compares Pack evidence hashes against currentHashes and shifted
// markers, propagating genuine changes and missing evidence upward to affected
// objects, operations, and rules.
func AnalyzeImpact(p *Pack, currentHashes map[string]string, shifted map[string]bool) ImpactReport {
	t := newImpactTracker()
	if p == nil {
		return t.toReport()
	}

	t.classifyEvidence(p.Evidence, currentHashes, shifted)
	if len(t.impactedEv) == 0 {
		return t.toReport()
	}

	t.seedDirectImpacts(p)
	sharedTypes := collectSharedTypes(p.Shared)
	macros := buildMacroCatalog(p)
	t.propagate(p, sharedTypes, macros)
	return t.toReport()
}

type stringSet map[string]struct{}

func (s stringSet) has(k string) bool {
	if k == "" || len(s) == 0 {
		return false
	}
	_, ok := s[k]
	return ok
}

func (s stringSet) add(k string) bool {
	if k == "" {
		return false
	}
	if _, exists := s[k]; exists {
		return false
	}
	s[k] = struct{}{}
	return true
}

func (s stringSet) hasAny(keys []string) bool {
	for _, k := range keys {
		if s.has(k) {
			return true
		}
	}
	return false
}

func (s stringSet) sorted() []string {
	out := make([]string, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type impactTracker struct {
	changedEv, missingEv, shiftedEv, impactedEv stringSet
	reqs, ucs, vss, mappings                    stringSet
	directObjs, objects, ops, rules             stringSet
}

func newImpactTracker() *impactTracker {
	return &impactTracker{
		changedEv:  make(stringSet),
		missingEv:  make(stringSet),
		shiftedEv:  make(stringSet),
		impactedEv: make(stringSet),
		reqs:       make(stringSet),
		ucs:        make(stringSet),
		vss:        make(stringSet),
		mappings:   make(stringSet),
		directObjs: make(stringSet),
		objects:    make(stringSet),
		ops:        make(stringSet),
		rules:      make(stringSet),
	}
}

func (t *impactTracker) classifyEvidence(list []Evidence, currentHashes map[string]string, shifted map[string]bool) {
	for _, ev := range list {
		if ev.ID == "" {
			continue
		}
		curr, exists := currentHashes[ev.ID]
		if exists && curr != "" && curr == ev.ContentHash {
			continue
		}
		if shifted != nil && shifted[ev.ID] {
			t.shiftedEv.add(ev.ID)
			continue
		}
		if !exists || curr == "" {
			t.missingEv.add(ev.ID)
		} else {
			t.changedEv.add(ev.ID)
		}
		t.impactedEv.add(ev.ID)
	}
}

func (t *impactTracker) seedDirectImpacts(p *Pack) {
	for _, req := range p.Requests {
		if t.impactedEv.hasAny(req.Evidence) {
			t.reqs.add(req.ID)
		}
	}
	for _, uc := range p.UploadChannels {
		if t.impactedEv.hasAny(uc.Evidence) {
			t.ucs.add(uc.ID)
		}
	}
	for _, vs := range p.ValueSets {
		if t.impactedEv.hasAny(vs.Evidence) {
			t.vss.add(vs.ID)
		}
	}
	for _, m := range p.Mappings {
		if t.impactedEv.hasAny(m.Evidence) {
			t.mappings.add(m.ID)
		}
	}
	for _, obj := range p.Objects {
		if t.impactedEv.hasAny(obj.Evidence) {
			t.directObjs.add(obj.ID)
			t.objects.add(obj.ID)
		}
	}
	for _, op := range p.Operations {
		if t.impactedEv.hasAny(op.Evidence) {
			t.ops.add(op.ID)
		}
		for _, r := range op.Rules {
			if t.impactedEv.hasAny(r.Evidence) {
				t.ops.add(op.ID)
				if op.ID != "" && r.ID != "" {
					t.rules.add(op.ID + "#/rules/" + r.ID)
				}
			}
		}
	}
	for _, cf := range p.Conflicts {
		if t.impactedEv.has(cf.CodeSays.Evidence) || t.impactedEv.has(cf.DocSays.Evidence) {
			t.applyConflictSubject(p, cf.Subject)
		}
	}
}

func (t *impactTracker) applyConflictSubject(p *Pack, subject string) {
	targetPart, fragment, hasFrag := strings.Cut(subject, "#")
	kind, id, ok := strings.Cut(targetPart, ":")
	if !ok || id == "" {
		return
	}
	switch kind {
	case KindOperation:
		t.ops.add(id)
		if hasFrag {
			parts := strings.Split(strings.TrimPrefix(fragment, "/"), "/")
			if len(parts) == 2 && parts[0] == "rules" && parts[1] != "" {
				t.rules.add(id + "#/rules/" + parts[1])
			}
		}
	case KindObject:
		t.directObjs.add(id)
		t.objects.add(id)
	case KindRequest:
		t.reqs.add(id)
	case KindUploadChannel:
		t.ucs.add(id)
	case KindValueSet:
		t.vss.add(id)
	case KindMapping:
		t.mappings.add(id)
	case KindUISection:
		for _, ui := range p.UISections {
			if ui.ID == id {
				t.ops.add(ui.ForOperation)
			}
		}
	}
}

func (t *impactTracker) propagate(p *Pack, sharedTypes map[string]SchemaDef, macros *macroCatalog) {
	for {
		changed := t.propagateLayer2And3(p, sharedTypes)
		if t.propagateOperations(p, sharedTypes, macros) {
			changed = true
		}
		if !changed {
			break
		}
	}
}

func (t *impactTracker) propagateLayer2And3(p *Pack, sharedTypes map[string]SchemaDef) bool {
	changed := false
	for _, req := range p.Requests {
		if t.reqs.has(req.ID) {
			continue
		}
		hit := (req.Response != nil && (t.mappings.has(req.Response.Mapping) || t.mappings.has(req.Response.ItemMapping))) ||
			schemaUsesImpacted(req.Params, sharedTypes, t.ucs, t.vss, nil, nil) ||
			(req.Response != nil && schemaUsesImpacted(req.Response.DataSchema, sharedTypes, t.ucs, t.vss, nil, nil))
		if hit && t.reqs.add(req.ID) {
			changed = true
		}
	}
	for _, uc := range p.UploadChannels {
		if (t.reqs.has(uc.PresignRequest) || t.reqs.has(uc.UploadRequest)) && t.ucs.add(uc.ID) {
			changed = true
		}
	}
	for _, vs := range p.ValueSets {
		if t.reqs.has(vs.LoadRequest) && t.vss.add(vs.ID) {
			changed = true
		}
	}
	for _, obj := range p.Objects {
		if !t.objects.has(obj.ID) && t.objectHitByDeps(obj, sharedTypes) && t.objects.add(obj.ID) {
			changed = true
		}
	}
	return changed
}

func (t *impactTracker) objectHitByDeps(obj Object, sharedTypes map[string]SchemaDef) bool {
	for _, rel := range obj.Relations {
		if t.reqs.has(rel.LoadRequest) {
			return true
		}
	}
	for _, field := range obj.Fields {
		f := field
		if schemaUsesImpacted(&f, sharedTypes, t.ucs, t.vss, nil, nil) {
			return true
		}
	}
	return false
}

func (t *impactTracker) propagateOperations(p *Pack, sharedTypes map[string]SchemaDef, macros *macroCatalog) bool {
	changed := false
	authReqImpacted := t.reqs.has(p.Manifest.Auth.PermissionKeysRequest)
	for _, op := range p.Operations {
		if !t.ops.has(op.ID) && t.operationHit(op, authReqImpacted, sharedTypes, macros) && t.ops.add(op.ID) {
			changed = true
		}
	}
	return changed
}

func (t *impactTracker) operationHit(op Operation, authReqImpacted bool, sharedTypes map[string]SchemaDef, macros *macroCatalog) bool {
	if authReqImpacted && (len(op.PermissionKeys.AllOf) > 0 || len(op.PermissionKeys.AnyOf) > 0) {
		return true
	}
	if t.directObjs.has(op.Object) || t.opHitByEffectsOrSteps(op) {
		return true
	}
	if schemaUsesImpacted(op.Input, sharedTypes, t.ucs, t.vss, t.directObjs, nil) ||
		schemaUsesImpacted(op.OutputSchema, sharedTypes, t.ucs, t.vss, t.directObjs, nil) {
		return true
	}
	return len(t.mappings) > 0 && opExprsUseMapping(op, t.mappings, macros)
}

func (t *impactTracker) opHitByEffectsOrSteps(op Operation) bool {
	for _, eff := range op.Effects {
		if t.directObjs.has(eff.Object) {
			return true
		}
	}
	if op.Prepare != nil {
		for _, st := range op.Prepare.Steps {
			if t.reqs.has(st.Call) {
				return true
			}
		}
	}
	if op.Commit != nil && (t.reqs.has(op.Commit.Call) || t.reqs.has(op.Commit.LoadCall)) {
		return true
	}
	if op.Readback != nil && t.reqs.has(op.Readback.Call) {
		return true
	}
	for _, st := range op.Compose {
		if t.ops.has(st.Op) {
			return true
		}
	}
	return false
}

func schemaUsesImpacted(s *SchemaDef, sharedTypes map[string]SchemaDef, ucs, vss, directObjs stringSet, visited map[string]bool) bool {
	if s == nil {
		return false
	}
	if ucs.has(s.XUploadChannel) ||
		(strings.HasPrefix(s.Ref, "value_set:") && vss.has(strings.TrimPrefix(s.Ref, "value_set:"))) {
		return true
	}
	if len(directObjs) > 0 && s.XFromContext != "" {
		if dot := strings.LastIndex(s.XFromContext, "."); dot > 0 && directObjs.has(s.XFromContext[:dot]) {
			return true
		}
	}
	if strings.HasPrefix(s.Ref, "type:") {
		typeID := strings.TrimPrefix(s.Ref, "type:")
		if visited == nil {
			visited = make(map[string]bool)
		}
		if !visited[typeID] {
			visited[typeID] = true
			if target, ok := sharedTypes[typeID]; ok && schemaUsesImpacted(&target, sharedTypes, ucs, vss, directObjs, visited) {
				return true
			}
		}
	}
	for _, prop := range s.Properties {
		p := prop
		if schemaUsesImpacted(&p, sharedTypes, ucs, vss, directObjs, visited) {
			return true
		}
	}
	return schemaUsesImpacted(s.Items, sharedTypes, ucs, vss, directObjs, visited)
}

func opExprsUseMapping(op Operation, mappings stringSet, macros *macroCatalog) bool {
	ns := sharedNamespace(op.ID)
	visitedMacros := make(map[string]bool)
	hit := func(expr string) bool { return exprUsesMapping(expr, ns, mappings, macros, visitedMacros) }
	hitMap := func(m map[string]string) bool {
		for _, v := range m {
			if hit(v) {
				return true
			}
		}
		return false
	}

	if hit(op.OutputExpr) || (op.Precheck != nil && hit(op.Precheck.Expect)) ||
		(op.Readback != nil && (hitMap(op.Readback.With) || hit(op.Readback.Expect))) {
		return true
	}
	for _, eff := range op.Effects {
		if hit(eff.ProducesKey) {
			return true
		}
	}
	for _, req := range op.Requires {
		if hit(req.RuntimeExpr) {
			return true
		}
	}
	if opPrepareUsesMapping(op.Prepare, hit, hitMap) || opCommitUsesMapping(op.Commit, hit, hitMap) {
		return true
	}
	for _, r := range op.Rules {
		if hit(r.Expr) {
			return true
		}
	}
	for _, st := range op.Compose {
		if hit(st.When) || hit(st.Foreach) || hitMap(st.With) {
			return true
		}
	}
	for _, rec := range op.Recommend {
		if hit(rec.When) {
			return true
		}
	}
	return false
}

func opPrepareUsesMapping(prep *PrepareSpec, hit func(string) bool, hitMap func(map[string]string) bool) bool {
	if prep == nil {
		return false
	}
	if hit(prep.When) {
		return true
	}
	for _, st := range prep.Steps {
		if hit(st.When) || hitMap(st.With) || hit(st.Let) ||
			(st.Select != nil && (hit(st.Select.From) || hit(st.Select.Where))) {
			return true
		}
	}
	return false
}

func opCommitUsesMapping(c *CommitSpec, hit func(string) bool, hitMap func(map[string]string) bool) bool {
	if c == nil {
		return false
	}
	if hitMap(c.With) || hitMap(c.LoadWith) || hit(c.OutputExpr) {
		return true
	}
	for _, pt := range c.Patch {
		if hit(pt.Value) || hit(pt.MergeBy) || hit(pt.When) {
			return true
		}
	}
	return false
}

func exprUsesMapping(expr, callerNS string, mappings stringSet, macros *macroCatalog, visitedMacros map[string]bool) bool {
	if expr == "" {
		return false
	}
	tokens, err := tokenizeCEL(expr)
	if err != nil {
		return false
	}
	for i := 0; i < len(tokens); i++ {
		if tokens[i].kind != tokIdent || (i > 0 && tokens[i-1].kind == tokPunct && tokens[i-1].text == ".") {
			continue
		}
		name, endIdx := collectDottedCall(tokens, i)
		if endIdx < 0 {
			continue
		}
		if (name == "mapping_encode" || name == "mapping_decode") &&
			endIdx+2 < len(tokens) && tokens[endIdx+2].kind == tokString {
			if mappings.has(unquoteCELString(tokens[endIdx+2].text)) {
				return true
			}
			continue
		}
		if macros != nil {
			if cm, err := macros.resolve(name, callerNS); err == nil && cm != nil && !visitedMacros[cm.canonID] {
				visitedMacros[cm.canonID] = true
				if exprUsesMapping(cm.expr, sharedNamespace(cm.canonID), mappings, macros, visitedMacros) {
					return true
				}
			}
		}
	}
	return false
}

func collectSharedTypes(shared []Shared) map[string]SchemaDef {
	out := make(map[string]SchemaDef)
	for _, s := range shared {
		for k, v := range s.Types {
			out[SharedCanonicalID(s.ID, k)] = v
		}
	}
	return out
}

func (t *impactTracker) toReport() ImpactReport {
	return ImpactReport{
		ChangedEvidence: t.changedEv.sorted(),
		MissingEvidence: t.missingEv.sorted(),
		ShiftedSymbols:  t.shiftedEv.sorted(),
		Objects:         t.objects.sorted(),
		Operations:      t.ops.sorted(),
		Rules:           t.rules.sorted(),
	}
}
