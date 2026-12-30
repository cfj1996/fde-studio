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
	changedEv, missingEv, shiftedEv, impactedEv           stringSet
	types, codecs, envelopes, paginations, headersProfiles stringSet
	reqs, ucs, vss, mappings                              stringSet
	directObjs, objects, ops, rules                       stringSet
}

func newImpactTracker() *impactTracker {
	return &impactTracker{
		changedEv:       make(stringSet),
		missingEv:       make(stringSet),
		shiftedEv:       make(stringSet),
		impactedEv:      make(stringSet),
		types:           make(stringSet),
		codecs:          make(stringSet),
		envelopes:       make(stringSet),
		paginations:     make(stringSet),
		headersProfiles: make(stringSet),
		reqs:            make(stringSet),
		ucs:             make(stringSet),
		vss:             make(stringSet),
		mappings:        make(stringSet),
		directObjs:      make(stringSet),
		objects:         make(stringSet),
		ops:             make(stringSet),
		rules:           make(stringSet),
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
	case "type":
		t.types.add(id)
	case "codec":
		t.codecs.add(id)
	case "envelope":
		t.envelopes.add(id)
	case "pagination":
		t.paginations.add(id)
	}
}

func (t *impactTracker) propagate(p *Pack, sharedTypes map[string]SchemaDef, macros *macroCatalog) {
	for {
		changed := t.propagateSharedExprs(p, macros)
		if t.propagateLayer2And3(p, sharedTypes, macros) {
			changed = true
		}
		if t.propagateOperations(p, sharedTypes, macros) {
			changed = true
		}
		if !changed {
			break
		}
	}
}

func (t *impactTracker) propagateLayer2And3(p *Pack, sharedTypes map[string]SchemaDef, macros *macroCatalog) bool {
	changed := t.propagateMappings(p.Mappings)
	if t.propagateRequests(p, sharedTypes, macros) {
		changed = true
	}
	for _, uc := range p.UploadChannels {
		if t.ucs.has(uc.ID) {
			continue
		}
		if (t.reqs.has(uc.PresignRequest) || t.reqs.has(uc.UploadRequest) ||
			uploadChannelExprsUseRef(uc, t.mappings, t.codecs, macros)) && t.ucs.add(uc.ID) {
			changed = true
		}
	}
	for _, vs := range p.ValueSets {
		if t.vss.has(vs.ID) {
			continue
		}
		if (t.reqs.has(vs.LoadRequest) || valueSetExprsUseRef(vs, t.mappings, t.codecs, macros)) && t.vss.add(vs.ID) {
			changed = true
		}
	}
	for _, obj := range p.Objects {
		if !t.directObjs.has(obj.ID) && t.objectHitByEntityDeps(obj, sharedTypes, macros) {
			t.directObjs.add(obj.ID)
			t.objects.add(obj.ID)
			changed = true
			continue
		}
		if !t.objects.has(obj.ID) && t.objectHitByDeps(obj, sharedTypes) && t.objects.add(obj.ID) {
			changed = true
		}
	}
	return changed
}

func (t *impactTracker) propagateMappings(mappings []Mapping) bool {
	changed := false
	for _, m := range mappings {
		if t.mappings.has(m.ID) {
			continue
		}
		hit := t.directObjs.has(m.Object)
		if !hit && len(t.codecs) > 0 {
			for _, fm := range m.Fields {
				if t.codecs.has(fm.Codec) {
					hit = true
					break
				}
			}
		}
		if hit && t.mappings.add(m.ID) {
			changed = true
		}
	}
	return changed
}

func (t *impactTracker) propagateRequests(p *Pack, sharedTypes map[string]SchemaDef, macros *macroCatalog) bool {
	changed := false
	for _, req := range p.Requests {
		if t.reqs.has(req.ID) {
			continue
		}
		envID := req.Envelope
		if envID == "" {
			envID = p.Manifest.Defaults.Envelope
		}
		hpID := req.HeadersProfile
		if hpID == "" {
			hpID = p.Manifest.Defaults.HeadersProfile
		}
		hit := t.envelopes.has(envID) ||
			t.headersProfiles.has(hpID) ||
			t.paginations.has(req.Pagination) ||
			(req.Response != nil && (t.mappings.has(req.Response.Mapping) || t.mappings.has(req.Response.ItemMapping))) ||
			schemaUsesImpacted(req.Params, sharedTypes, t.types, t.ucs, t.vss, nil, nil) ||
			(req.Response != nil && schemaUsesImpacted(req.Response.DataSchema, sharedTypes, t.types, t.ucs, t.vss, nil, nil)) ||
			requestExprsUseRef(req, t.mappings, t.codecs, macros)
		if hit && t.reqs.add(req.ID) {
			changed = true
		}
	}
	return changed
}

func (t *impactTracker) objectHitByEntityDeps(obj Object, sharedTypes map[string]SchemaDef, macros *macroCatalog) bool {
	for _, rel := range obj.Relations {
		if !rel.OutOfScope && t.directObjs.has(rel.To) {
			return true
		}
	}
	if objectBindUsesRef(obj, t.mappings, t.codecs, macros) {
		return true
	}
	if len(t.types) > 0 {
		for _, field := range obj.Fields {
			f := field
			if schemaUsesImpacted(&f, sharedTypes, t.types, nil, nil, nil, nil) {
				return true
			}
		}
	}
	return false
}

func (t *impactTracker) objectHitByDeps(obj Object, sharedTypes map[string]SchemaDef) bool {
	for _, rel := range obj.Relations {
		if t.reqs.has(rel.LoadRequest) || (!rel.OutOfScope && t.directObjs.has(rel.To)) {
			return true
		}
	}
	for _, field := range obj.Fields {
		f := field
		if schemaUsesImpacted(&f, sharedTypes, t.types, t.ucs, t.vss, nil, nil) {
			return true
		}
	}
	return false
}

func (t *impactTracker) propagateOperations(p *Pack, sharedTypes map[string]SchemaDef, macros *macroCatalog) bool {
	changed := false
	authImpacted := t.reqs.has(p.Manifest.Auth.PermissionKeysRequest) ||
		authExprsUseRef(p.Manifest.Auth, t.mappings, t.codecs, macros)
	for _, op := range p.Operations {
		if !t.ops.has(op.ID) && t.operationHit(op, authImpacted, sharedTypes, macros) && t.ops.add(op.ID) {
			changed = true
		}
	}
	return changed
}

func (t *impactTracker) operationHit(op Operation, authImpacted bool, sharedTypes map[string]SchemaDef, macros *macroCatalog) bool {
	if authImpacted && (len(op.PermissionKeys.AllOf) > 0 || len(op.PermissionKeys.AnyOf) > 0) {
		return true
	}
	if t.directObjs.has(op.Object) || t.opHitByEffectsOrSteps(op) {
		return true
	}
	if schemaUsesImpacted(op.Input, sharedTypes, t.types, t.ucs, t.vss, t.directObjs, nil) ||
		schemaUsesImpacted(op.OutputSchema, sharedTypes, t.types, t.ucs, t.vss, t.directObjs, nil) {
		return true
	}
	return (len(t.mappings) > 0 || len(t.codecs) > 0) && opExprsUseRef(op, t.mappings, t.codecs, macros)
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
