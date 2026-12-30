package bizpack

import "strings"

func collectSharedTypes(shared []Shared) map[string]SchemaDef {
	out := make(map[string]SchemaDef)
	for _, s := range shared {
		for k, v := range s.Types {
			out[SharedCanonicalID(s.ID, k)] = v
		}
	}
	return out
}

func schemaUsesImpacted(
	s *SchemaDef,
	sharedTypes map[string]SchemaDef,
	types, ucs, vss, directObjs stringSet,
	visited map[string]bool,
) bool {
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
		if types.has(typeID) {
			return true
		}
		if visited == nil {
			visited = make(map[string]bool)
		}
		if !visited[typeID] {
			visited[typeID] = true
			if target, ok := sharedTypes[typeID]; ok &&
				schemaUsesImpacted(&target, sharedTypes, types, ucs, vss, directObjs, visited) {
				return true
			}
		}
	}
	for _, prop := range s.Properties {
		p := prop
		if schemaUsesImpacted(&p, sharedTypes, types, ucs, vss, directObjs, visited) {
			return true
		}
	}
	return schemaUsesImpacted(s.Items, sharedTypes, types, ucs, vss, directObjs, visited)
}

func (t *impactTracker) propagateSharedExprs(p *Pack, macros *macroCatalog) bool {
	if len(t.mappings) == 0 && len(t.codecs) == 0 {
		return false
	}
	changed := false
	for _, s := range p.Shared {
		for k, env := range s.Envelopes {
			cid := SharedCanonicalID(s.ID, k)
			if !t.envelopes.has(cid) && envelopeExprsUseRef(cid, env, t.mappings, t.codecs, macros) && t.envelopes.add(cid) {
				changed = true
			}
		}
		for k, pg := range s.Paginations {
			cid := SharedCanonicalID(s.ID, k)
			if !t.paginations.has(cid) && paginationExprsUseRef(cid, pg, t.mappings, t.codecs, macros) && t.paginations.add(cid) {
				changed = true
			}
		}
		for k, hp := range s.HeadersProfiles {
			cid := SharedCanonicalID(s.ID, k)
			if !t.headersProfiles.has(cid) && exprMapUsesRef(hp, sharedNamespace(cid), t.mappings, t.codecs, macros, make(map[string]bool)) && t.headersProfiles.add(cid) {
				changed = true
			}
		}
	}
	return changed
}

func envelopeExprsUseRef(canonID string, env EnvelopeDef, mappings, codecs stringSet, macros *macroCatalog) bool {
	ns := sharedNamespace(canonID)
	visited := make(map[string]bool)
	hit := func(e string) bool { return exprUsesRef(e, ns, mappings, codecs, macros, visited) }
	if hit(env.Success) || hit(env.Data) || hit(env.Error) {
		return true
	}
	for _, er := range env.Errors {
		if hit(er.When) {
			return true
		}
	}
	return false
}

func paginationExprsUseRef(canonID string, pg PaginationDef, mappings, codecs stringSet, macros *macroCatalog) bool {
	ns := sharedNamespace(canonID)
	visited := make(map[string]bool)
	hit := func(e string) bool { return exprUsesRef(e, ns, mappings, codecs, macros, visited) }
	return hit(pg.ItemsExpr) || hit(pg.TotalExpr) || hit(pg.NextCursorExpr)
}

func authExprsUseRef(auth AuthConfig, mappings, codecs stringSet, macros *macroCatalog) bool {
	if len(mappings) == 0 && len(codecs) == 0 {
		return false
	}
	visited := make(map[string]bool)
	return exprUsesRef(auth.UserIDExpr, "", mappings, codecs, macros, visited) ||
		exprUsesRef(auth.KeysExpr, "", mappings, codecs, macros, visited)
}

func requestExprsUseRef(req Request, mappings, codecs stringSet, macros *macroCatalog) bool {
	if len(mappings) == 0 && len(codecs) == 0 {
		return false
	}
	ns := sharedNamespace(req.ID)
	visited := make(map[string]bool)
	if exprMapUsesRef(req.PathParams, ns, mappings, codecs, macros, visited) ||
		exprMapUsesRef(req.Headers, ns, mappings, codecs, macros, visited) ||
		exprMapUsesRef(req.Query, ns, mappings, codecs, macros, visited) {
		return true
	}
	if req.Body != nil {
		if exprMapUsesRef(req.Body.Fields, ns, mappings, codecs, macros, visited) ||
			exprUsesRef(req.Body.RawExpr, ns, mappings, codecs, macros, visited) {
			return true
		}
	}
	return false
}

func uploadChannelExprsUseRef(uc UploadChannel, mappings, codecs stringSet, macros *macroCatalog) bool {
	if len(mappings) == 0 && len(codecs) == 0 {
		return false
	}
	ns := sharedNamespace(uc.ID)
	visited := make(map[string]bool)
	return exprUsesRef(uc.UploadURLExpr, ns, mappings, codecs, macros, visited) ||
		exprMapUsesRef(uc.Headers, ns, mappings, codecs, macros, visited) ||
		exprMapUsesRef(uc.FormFields, ns, mappings, codecs, macros, visited) ||
		exprUsesRef(uc.ObjectURLExpr, ns, mappings, codecs, macros, visited)
}

func valueSetExprsUseRef(vs ValueSet, mappings, codecs stringSet, macros *macroCatalog) bool {
	if len(mappings) == 0 && len(codecs) == 0 {
		return false
	}
	ns := sharedNamespace(vs.ID)
	visited := make(map[string]bool)
	return exprUsesRef(vs.ItemsExpr, ns, mappings, codecs, macros, visited) ||
		exprUsesRef(vs.ValueExpr, ns, mappings, codecs, macros, visited) ||
		exprUsesRef(vs.LabelExpr, ns, mappings, codecs, macros, visited)
}

func objectBindUsesRef(obj Object, mappings, codecs stringSet, macros *macroCatalog) bool {
	if len(mappings) == 0 && len(codecs) == 0 {
		return false
	}
	ns := sharedNamespace(obj.ID)
	visited := make(map[string]bool)
	for _, rel := range obj.Relations {
		if exprMapUsesRef(rel.Bind, ns, mappings, codecs, macros, visited) {
			return true
		}
	}
	return false
}

func opExprsUseRef(op Operation, mappings, codecs stringSet, macros *macroCatalog) bool {
	ns := sharedNamespace(op.ID)
	visitedMacros := make(map[string]bool)
	hit := func(expr string) bool { return exprUsesRef(expr, ns, mappings, codecs, macros, visitedMacros) }
	hitMap := func(m map[string]string) bool {
		return exprMapUsesRef(m, ns, mappings, codecs, macros, visitedMacros)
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
	if opPrepareUsesRef(op.Prepare, hit, hitMap) || opCommitUsesRef(op.Commit, hit, hitMap) {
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

func opPrepareUsesRef(prep *PrepareSpec, hit func(string) bool, hitMap func(map[string]string) bool) bool {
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

func opCommitUsesRef(c *CommitSpec, hit func(string) bool, hitMap func(map[string]string) bool) bool {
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
	for _, pa := range c.PreserveAssert {
		if hit(pa) {
			return true
		}
	}
	return false
}

func exprMapUsesRef(m map[string]string, callerNS string, mappings, codecs stringSet, macros *macroCatalog, visitedMacros map[string]bool) bool {
	for _, v := range m {
		if exprUsesRef(v, callerNS, mappings, codecs, macros, visitedMacros) {
			return true
		}
	}
	return false
}

func exprUsesRef(expr, callerNS string, mappings, codecs stringSet, macros *macroCatalog, visitedMacros map[string]bool) bool {
	if expr == "" || (len(mappings) == 0 && len(codecs) == 0) {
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
		if (name == "codec_encode" || name == "codec_decode") &&
			endIdx+2 < len(tokens) && tokens[endIdx+2].kind == tokString {
			if codecs.has(unquoteCELString(tokens[endIdx+2].text)) {
				return true
			}
			continue
		}
		if macros != nil {
			if cm, err := macros.resolve(name, callerNS); err == nil && cm != nil && !visitedMacros[cm.canonID] {
				visitedMacros[cm.canonID] = true
				if exprUsesRef(cm.expr, sharedNamespace(cm.canonID), mappings, codecs, macros, visitedMacros) {
					return true
				}
			}
		}
	}
	return false
}
