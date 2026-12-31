package bizpack

import (
	"fmt"
	"strings"
)

func checkOptRef[V any](refID, path, label string, table map[string]V, c *issueCollector) {
	if refID != "" {
		if _, ok := table[refID]; !ok {
			c.addf(CodeRefUnknown, path, "unknown %s %q", label, refID)
		}
	}
}

func checkReqRef[V any](refID, path, label string, table map[string]V, c *issueCollector) {
	if refID == "" {
		c.addf(CodeRefUnknown, path, "%s is required", label)
	} else if _, ok := table[refID]; !ok {
		c.addf(CodeRefUnknown, path, "unknown %s %q", label, refID)
	}
}

func hasSliceID[T any](items []T, target string, idFn func(T) string) bool {
	for _, it := range items {
		if idFn(it) == target {
			return true
		}
	}
	return false
}

func validateReferences(p *Pack, idx *packIndex, c *issueCollector) {
	validateManifestRefs(p.Manifest, idx, c)
	validateConnectorsAndAuthBindings(p, idx, c)
	validateSharedRefs(p.Shared, idx, c)
	validateRequestLayerRefs(p, idx, c)
	validateObjectAndMappingRefs(p, idx, c)
	validateOperationRefs(p.Operations, idx, c)
	validateUISectionRefs(p.UISections, idx, c)
	validateUIViewRefs(p.UIViews, idx, c)
	validateConflictRefs(p.Conflicts, idx, c)
}

func validateManifestRefs(m Manifest, idx *packIndex, c *issueCollector) {
	checkOptRef(m.Auth.PermissionKeysRequest, "manifest.auth.permission_keys_request", "request", idx.requests, c)
	checkOptRef(m.Defaults.Envelope, "manifest.defaults.envelope", "envelope", idx.sharedEnvelopes, c)
	checkOptRef(m.Defaults.HeadersProfile, "manifest.defaults.headers_profile", "headers_profile", idx.sharedHeaders, c)
}

func validateSharedRefs(sharedList []Shared, idx *packIndex, c *issueCollector) {
	for i, s := range sharedList {
		base := fmt.Sprintf("shared[%s]", elemKey(s.ID, i))
		for _, typeName := range sortedMapKeys(s.Types) {
			def := s.Types[typeName]
			validateSchemaRefs(&def, fmt.Sprintf("%s.types[%s]", base, typeName), false, nil, idx, c)
		}
	}
}

func validateSchemaRefs(schema *SchemaDef, path string, allowLayer2 bool, opCtx *Operation, idx *packIndex, c *issueCollector) {
	if schema == nil {
		return
	}
	if schema.Ref != "" {
		validateTypeOrValueSetRef(schema.Ref, path+".$ref", allowLayer2, idx, c)
	}
	if schema.XUploadChannel != "" {
		if !allowLayer2 {
			c.addf(CodeRefUnknown, path+".x-upload-channel", "shared layer cannot reference upload_channel %q", schema.XUploadChannel)
		} else {
			checkOptRef(schema.XUploadChannel, path+".x-upload-channel", "upload_channel", idx.uploadChannels, c)
		}
	}
	if schema.XFromContext != "" {
		if !allowLayer2 {
			c.addf(CodeRefUnknown, path+".x-from-context", "shared layer cannot declare x-from-context %q", schema.XFromContext)
		} else {
			validateXFromContext(schema.XFromContext, path+".x-from-context", idx, c)
		}
	}
	if schema.XFromUpstream != nil {
		if !allowLayer2 || opCtx == nil {
			c.add(CodeRefUnknown, path+".x-from-upstream", "x-from-upstream is only allowed on operation.input")
		} else {
			validateXFromUpstream(schema.XFromUpstream, *opCtx, path+".x-from-upstream", idx, c)
		}
	}
	for _, propName := range sortedMapKeys(schema.Properties) {
		prop := schema.Properties[propName]
		validateSchemaRefs(&prop, fmt.Sprintf("%s.properties[%s]", path, propName), allowLayer2, opCtx, idx, c)
	}
	if schema.Items != nil {
		validateSchemaRefs(schema.Items, path+".items", allowLayer2, opCtx, idx, c)
	}
}

func validateXFromContext(ctxRef, path string, idx *packIndex, c *issueCollector) {
	if _, ok := idx.sharedContext[ctxRef]; ok {
		return
	}
	if idx.rawContextKeys[ctxRef] {
		return
	}
	if strings.HasPrefix(ctxRef, "context_param:") {
		if _, ok := idx.sharedContext[strings.TrimPrefix(ctxRef, "context_param:")]; ok {
			return
		}
	}
	dot := strings.LastIndex(ctxRef, ".")
	if dot <= 0 || dot == len(ctxRef)-1 {
		c.addf(CodeRefUnknown, path, "unknown x-from-context reference %q", ctxRef)
		return
	}
	objID, fieldName := ctxRef[:dot], ctxRef[dot+1:]
	obj, hasObj := idx.objects[objID]
	if !hasObj {
		c.addf(CodeRefUnknown, path, "x-from-context %q references unknown object %q", ctxRef, objID)
		return
	}
	if _, hasField := obj.Fields[fieldName]; !hasField {
		c.addf(CodeRefUnknown, path, "x-from-context %q references unknown field %q on object %q", ctxRef, fieldName, objID)
	}
}

func findSameObjectAspectOps(idx *packIndex, selfID, objID, aspect string) []Operation {
	if objID == "" || aspect == "" {
		return nil
	}
	var out []Operation
	for _, opID := range sortedMapKeys(idx.operations) {
		if opID == selfID {
			continue
		}
		cand := idx.operations[opID]
		if cand.Object == objID && cand.Aspect == aspect {
			out = append(out, cand)
			continue
		}
		for _, eff := range cand.Effects {
			if eff.Object == objID && hasSliceID(eff.Aspects, aspect, func(a string) string { return a }) {
				out = append(out, cand)
				break
			}
		}
	}
	return out
}

func validateXFromUpstream(up *UpstreamBinding, op Operation, path string, idx *packIndex, c *issueCollector) {
	providers := findSameObjectAspectOps(idx, op.ID, op.Object, up.Aspect)
	if len(providers) == 0 {
		c.addf(CodeRefUnknown, path+".aspect",
			"no operation on object %q provides upstream aspect %q", op.Object, up.Aspect)
		return
	}
	if up.OutputField == "" {
		c.add(CodeRefUnknown, path+".output_field", "x-from-upstream output_field is required")
		return
	}
	for _, prov := range providers {
		if prov.OutputSchema != nil {
			if _, ok := prov.OutputSchema.Properties[up.OutputField]; ok {
				return
			}
		}
	}
	c.addf(CodeRefUnknown, path+".output_field",
		"upstream aspect %q on object %q does not declare output_field %q in output_schema.properties",
		up.Aspect, op.Object, up.OutputField)
}

func validateTypeOrValueSetRef(ref, path string, allowValueSet bool, idx *packIndex, c *issueCollector) {
	switch {
	case strings.HasPrefix(ref, "type:"):
		checkReqRef(strings.TrimPrefix(ref, "type:"), path, "shared type", idx.sharedTypes, c)
	case strings.HasPrefix(ref, "value_set:"):
		target := strings.TrimPrefix(ref, "value_set:")
		if !allowValueSet {
			c.addf(CodeRefUnknown, path, "shared layer cannot reference value_set %q", target)
		} else {
			checkReqRef(target, path, "value_set", idx.valueSets, c)
		}
	default:
		c.addf(CodeRefUnknown, path, "unsupported or unknown reference %q (expected type:<id> or value_set:<id>)", ref)
	}
}

func validateEvidenceSlice(evIDs []string, basePath string, idx *packIndex, c *issueCollector) {
	for i, evID := range evIDs {
		checkReqRef(evID, fmt.Sprintf("%s[%d]", basePath, i), "evidence", idx.evidence, c)
	}
}

func validateRequestLayerRefs(p *Pack, idx *packIndex, c *issueCollector) {
	for i, req := range p.Requests {
		base := fmt.Sprintf("requests[%s]", elemKey(req.ID, i))
		checkOptRef(req.Envelope, base+".envelope", "envelope", idx.sharedEnvelopes, c)
		checkOptRef(req.HeadersProfile, base+".headers_profile", "headers_profile", idx.sharedHeaders, c)
		checkOptRef(req.Pagination, base+".pagination", "pagination", idx.sharedPaginations, c)
		validateSchemaRefs(req.Params, base+".params", true, nil, idx, c)
		if req.Response != nil {
			checkOptRef(req.Response.Mapping, base+".response.mapping", "mapping", idx.mappings, c)
			checkOptRef(req.Response.ItemMapping, base+".response.item_mapping", "mapping", idx.mappings, c)
			validateSchemaRefs(req.Response.DataSchema, base+".response.data_schema", true, nil, idx, c)
		}
		validateEvidenceSlice(req.Evidence, base+".evidence", idx, c)
	}
	for i, uc := range p.UploadChannels {
		base := fmt.Sprintf("upload_channels[%s]", elemKey(uc.ID, i))
		checkOptRef(uc.PresignRequest, base+".presign_request", "request", idx.requests, c)
		checkOptRef(uc.UploadRequest, base+".upload_request", "request", idx.requests, c)
		validateEvidenceSlice(uc.Evidence, base+".evidence", idx, c)
	}
	for i, vs := range p.ValueSets {
		base := fmt.Sprintf("value_sets[%s]", elemKey(vs.ID, i))
		checkReqRef(vs.LoadRequest, base+".load_request", "request", idx.requests, c)
		validateValueSetExtendedRefs(vs, base, idx, c)
		validateEvidenceSlice(vs.Evidence, base+".evidence", idx, c)
	}
}

func validateObjectAndMappingRefs(p *Pack, idx *packIndex, c *issueCollector) {
	for i, obj := range p.Objects {
		base := fmt.Sprintf("objects[%s]", elemKey(obj.ID, i))
		checkOptRef(obj.ScopeRef, base+".scope_ref", "pack.scope", idx.scopes, c)
		for _, fieldName := range sortedMapKeys(obj.Fields) {
			f := obj.Fields[fieldName]
			validateSchemaRefs(&f, fmt.Sprintf("%s.fields[%s]", base, fieldName), true, nil, idx, c)
		}
		for _, relName := range sortedMapKeys(obj.Relations) {
			rel := obj.Relations[relName]
			relBase := fmt.Sprintf("%s.relations[%s]", base, relName)
			if !rel.OutOfScope {
				checkReqRef(rel.To, relBase+".to", "object", idx.objects, c)
			}
			checkOptRef(rel.LoadRequest, relBase+".load_request", "request", idx.requests, c)
		}
		validateEvidenceSlice(obj.Evidence, base+".evidence", idx, c)
	}
	for i, m := range p.Mappings {
		base := fmt.Sprintf("mappings[%s]", elemKey(m.ID, i))
		targetObj, hasObj := idx.objects[m.Object]
		checkReqRef(m.Object, base+".object", "object", idx.objects, c)
		for _, fieldName := range sortedMapKeys(m.Fields) {
			fm := m.Fields[fieldName]
			fPath := fmt.Sprintf("%s.fields[%s]", base, fieldName)
			if hasObj {
				if _, ok := targetObj.Fields[fieldName]; !ok {
					c.addf(CodeRefUnknown, fPath, "field %q does not exist on object %q", fieldName, m.Object)
				}
			}
			checkOptRef(fm.Codec, fPath+".codec", "codec", idx.sharedCodecs, c)
		}
		validateEvidenceSlice(m.Evidence, base+".evidence", idx, c)
	}
}

func validateOperationRefs(ops []Operation, idx *packIndex, c *issueCollector) {
	for i, op := range ops {
		validateSingleOperationRefs(op, fmt.Sprintf("operations[%s]", elemKey(op.ID, i)), idx, c)
	}
}

func validateSingleOperationRefs(op Operation, base string, idx *packIndex, c *issueCollector) {
	checkOptRef(op.Object, base+".object", "object", idx.objects, c)
	validateSchemaRefs(op.Input, base+".input", true, &op, idx, c)
	validateSchemaRefs(op.OutputSchema, base+".output_schema", true, nil, idx, c)
	for j, eff := range op.Effects {
		checkReqRef(eff.Object, fmt.Sprintf("%s.effects[%d].object", base, j), "object", idx.objects, c)
	}
	for j, req := range op.Requires {
		if req.SatisfiableByAspect != "" {
			rPath := fmt.Sprintf("%s.requires[%s].satisfiable_by_aspect", base, elemKey(req.ID, j))
			if len(findSameObjectAspectOps(idx, op.ID, op.Object, req.SatisfiableByAspect)) == 0 {
				c.addf(CodeRefUnknown, rPath, "no operation on object %q provides aspect %q", op.Object, req.SatisfiableByAspect)
			}
		}
	}

	prepSteps := collectPrepareStepRefs(op.Prepare, base+".prepare", idx, c)
	if op.Precheck != nil {
		checkOptRef(op.Precheck.Step, base+".precheck.step", "prepare step", prepSteps, c)
	}
	for j, rule := range op.Rules {
		rPath := fmt.Sprintf("%s.rules[%s]", base, elemKey(rule.ID, j))
		validateEvidenceSlice(rule.Evidence, rPath+".evidence", idx, c)
	}
	if op.Commit != nil {
		validateOperationCommitRefs(op.Commit, prepSteps, base+".commit", idx, c)
	}
	if op.Readback != nil {
		checkReqRef(op.Readback.Call, base+".readback.call", "request", idx.requests, c)
	}
	validateComposeAndRecommendRefs(op.Compose, op.Recommend, base, idx, c)
	validateEvidenceSlice(op.Evidence, base+".evidence", idx, c)
}

func validateOperationCommitRefs(commit *CommitSpec, prepSteps map[string]PrepareStep, cBase string, idx *packIndex, c *issueCollector) {
	if commit.Mode != "direct" && commit.Mode != "read_modify_write" {
		c.addf(CodeRefUnknown, cBase+".mode",
			"commit.mode %q must be \"direct\" or \"read_modify_write\"", commit.Mode)
	}
	checkReqRef(commit.Call, cBase+".call", "request", idx.requests, c)
	checkOptRef(commit.LoadStep, cBase+".load_step", "prepare step", prepSteps, c)
	checkOptRef(commit.LoadCall, cBase+".load_call", "request", idx.requests, c)

	if commit.Mode != "read_modify_write" {
		return
	}
	if commit.LoadStep == "" && commit.LoadCall == "" {
		c.add(CodeRefUnknown, cBase+".load_step", "read_modify_write commit must declare load_step or load_call")
		return
	}
	if commit.LoadStep != "" {
		if step, ok := prepSteps[commit.LoadStep]; ok {
			if step.Call == "" {
				c.addf(CodeRefUnknown, cBase+".load_step", "read_modify_write load_step %q does not call a request", commit.LoadStep)
			} else if req, hasReq := idx.requests[step.Call]; hasReq && (req.Response == nil || !req.Response.KeepRaw) {
				c.addf(CodeRefUnknown, cBase+".load_step",
					"read_modify_write load request %q (from step %q) must declare response.keep_raw: true",
					step.Call, commit.LoadStep)
			}
		}
	}
	if commit.LoadCall != "" {
		if req, hasReq := idx.requests[commit.LoadCall]; hasReq && (req.Response == nil || !req.Response.KeepRaw) {
			c.addf(CodeRefUnknown, cBase+".load_call",
				"read_modify_write load_call request %q must declare response.keep_raw: true", commit.LoadCall)
		}
	}
}

func collectPrepareStepRefs(prep *PrepareSpec, base string, idx *packIndex, c *issueCollector) map[string]PrepareStep {
	steps := make(map[string]PrepareStep)
	if prep == nil {
		return steps
	}
	for j, step := range prep.Steps {
		if step.ID != "" {
			if _, exists := steps[step.ID]; !exists {
				steps[step.ID] = step
			}
		}
		checkOptRef(step.Call, fmt.Sprintf("%s.steps[%s].call", base, elemKey(step.ID, j)), "request", idx.requests, c)
	}
	return steps
}

func validateComposeAndRecommendRefs(compose []ComposeStep, recommend []RecommendItem, base string, idx *packIndex, c *issueCollector) {
	composeStepIDs := make(map[string]bool, len(compose))
	for _, s := range compose {
		if s.ID != "" {
			composeStepIDs[s.ID] = true
		}
	}
	for j, step := range compose {
		sPath := fmt.Sprintf("%s.compose[%s]", base, elemKey(step.ID, j))
		checkReqRef(step.Op, sPath+".op", "operation", idx.operations, c)
		for k, dep := range step.DependsOn {
			checkReqRef(dep, fmt.Sprintf("%s.depends_on[%d]", sPath, k), "compose step", composeStepIDs, c)
		}
	}
	for j, rec := range recommend {
		rPath := fmt.Sprintf("%s.recommend[%s]", base, elemKey(rec.ID, j))
		checkReqRef(rec.Op, rPath+".op", "operation", idx.operations, c)
	}
}
