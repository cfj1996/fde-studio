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

func validateReferences(p *Pack, idx *packIndex, c *issueCollector) {
	validateManifestRefs(p.Manifest, idx, c)
	validateSharedRefs(p.Shared, idx, c)
	validateRequestLayerRefs(p, idx, c)
	validateObjectAndMappingRefs(p, idx, c)
	validateOperationRefs(p.Operations, idx, c)
	validateUISectionRefs(p.UISections, idx, c)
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
			validateSchemaRefs(&def, fmt.Sprintf("%s.types[%s]", base, typeName), false, idx, c)
		}
	}
}

func validateSchemaRefs(schema *SchemaDef, path string, allowLayer2 bool, idx *packIndex, c *issueCollector) {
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
	for _, propName := range sortedMapKeys(schema.Properties) {
		prop := schema.Properties[propName]
		validateSchemaRefs(&prop, fmt.Sprintf("%s.properties[%s]", path, propName), allowLayer2, idx, c)
	}
	if schema.Items != nil {
		validateSchemaRefs(schema.Items, path+".items", allowLayer2, idx, c)
	}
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
		validateSchemaRefs(req.Params, base+".params", true, idx, c)
		if req.Response != nil {
			checkOptRef(req.Response.Mapping, base+".response.mapping", "mapping", idx.mappings, c)
			checkOptRef(req.Response.ItemMapping, base+".response.item_mapping", "mapping", idx.mappings, c)
			validateSchemaRefs(req.Response.DataSchema, base+".response.data_schema", true, idx, c)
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
		validateEvidenceSlice(vs.Evidence, base+".evidence", idx, c)
	}
}

func validateObjectAndMappingRefs(p *Pack, idx *packIndex, c *issueCollector) {
	for i, obj := range p.Objects {
		base := fmt.Sprintf("objects[%s]", elemKey(obj.ID, i))
		checkOptRef(obj.ScopeRef, base+".scope_ref", "pack.scope", idx.scopes, c)
		for _, fieldName := range sortedMapKeys(obj.Fields) {
			f := obj.Fields[fieldName]
			validateSchemaRefs(&f, fmt.Sprintf("%s.fields[%s]", base, fieldName), true, idx, c)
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
	validateSchemaRefs(op.Input, base+".input", true, idx, c)
	validateSchemaRefs(op.OutputSchema, base+".output_schema", true, idx, c)
	for j, eff := range op.Effects {
		checkReqRef(eff.Object, fmt.Sprintf("%s.effects[%d].object", base, j), "object", idx.objects, c)
	}

	prepareStepIDs := collectPrepareStepRefs(op.Prepare, base+".prepare", idx, c)
	if op.Precheck != nil {
		checkOptRef(op.Precheck.Step, base+".precheck.step", "prepare step", prepareStepIDs, c)
	}
	for j, rule := range op.Rules {
		rPath := fmt.Sprintf("%s.rules[%s]", base, elemKey(rule.ID, j))
		validateEvidenceSlice(rule.Evidence, rPath+".evidence", idx, c)
	}
	if op.Commit != nil {
		checkReqRef(op.Commit.Call, base+".commit.call", "request", idx.requests, c)
		checkOptRef(op.Commit.LoadStep, base+".commit.load_step", "prepare step", prepareStepIDs, c)
		checkOptRef(op.Commit.LoadCall, base+".commit.load_call", "request", idx.requests, c)
	}
	if op.Readback != nil {
		checkReqRef(op.Readback.Call, base+".readback.call", "request", idx.requests, c)
	}
	validateComposeAndRecommendRefs(op.Compose, op.Recommend, base, idx, c)
	validateEvidenceSlice(op.Evidence, base+".evidence", idx, c)
}

func collectPrepareStepRefs(prep *PrepareSpec, base string, idx *packIndex, c *issueCollector) map[string]bool {
	stepIDs := make(map[string]bool)
	if prep == nil {
		return stepIDs
	}
	for j, step := range prep.Steps {
		if step.ID != "" {
			stepIDs[step.ID] = true
		}
		checkOptRef(step.Call, fmt.Sprintf("%s.steps[%s].call", base, elemKey(step.ID, j)), "request", idx.requests, c)
	}
	return stepIDs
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

func validateUISectionRefs(sections []UISection, idx *packIndex, c *issueCollector) {
	seenOp := make(map[string]string, len(sections))
	for i, ui := range sections {
		base := fmt.Sprintf("ui_sections[%s]", elemKey(ui.ID, i))
		if ui.ForOperation == "" {
			c.add(CodeRefUnknown, base+".for_operation", "ui_section for_operation is required")
			continue
		}
		targetOp, hasOp := idx.operations[ui.ForOperation]
		if !hasOp {
			c.addf(CodeRefUnknown, base+".for_operation", "unknown operation %q", ui.ForOperation)
		} else if prevUI, dup := seenOp[ui.ForOperation]; dup {
			c.addf(CodeDuplicateUISection, base+".for_operation",
				"operation %q already has ui_section %q", ui.ForOperation, prevUI)
		} else {
			seenOp[ui.ForOperation] = elemKey(ui.ID, i)
		}
		if ui.Overrides != nil {
			validateUIOverrideRefs(ui.Overrides, targetOp, hasOp, base+".overrides", idx, c)
		}
	}
}

func validateUIOverrideRefs(ov *UIOverrides, targetOp Operation, hasOp bool, base string, idx *packIndex, c *issueCollector) {
	checkProps := hasOp && targetOp.Input != nil && len(targetOp.Input.Properties) > 0
	if checkProps {
		for j, fieldName := range ov.Order {
			checkReqRef(fieldName, fmt.Sprintf("%s.order[%d]", base, j), "operation input field", targetOp.Input.Properties, c)
		}
	}
	for _, fieldName := range sortedMapKeys(ov.Fields) {
		fo := ov.Fields[fieldName]
		fPath := fmt.Sprintf("%s.fields[%s]", base, fieldName)
		if checkProps {
			checkReqRef(fieldName, fPath, "operation input field", targetOp.Input.Properties, c)
		}
		if fo.ColumnsType != "" {
			validateTypeOrValueSetRef(fo.ColumnsType, fPath+".columns_type", true, idx, c)
		}
		if fo.Cell != nil && fo.Cell.ValueType != "" {
			validateTypeOrValueSetRef(fo.Cell.ValueType, fPath+".cell.value_type", true, idx, c)
		}
	}
}

func validateConflictRefs(conflicts []Conflict, idx *packIndex, c *issueCollector) {
	for i, cf := range conflicts {
		base := fmt.Sprintf("conflicts[%s]", elemKey(cf.ID, i))
		if !resolveConflictSubject(cf.Subject, idx) {
			c.addf(CodeRefUnknown, base+".subject", "unresolvable conflict subject %q", cf.Subject)
		}
		checkReqRef(cf.CodeSays.Evidence, base+".code_says.evidence", "evidence", idx.evidence, c)
		checkReqRef(cf.DocSays.Evidence, base+".doc_says.evidence", "evidence", idx.evidence, c)
	}
}

func resolveConflictSubject(subject string, idx *packIndex) bool {
	if subject == "" || strings.Count(subject, "#") > 1 {
		return false
	}
	targetPart, fragment, hasFrag := strings.Cut(subject, "#")
	kind, id, ok := strings.Cut(targetPart, ":")
	if !ok || kind == "" || id == "" || (hasFrag && !strings.HasPrefix(fragment, "/")) {
		return false
	}
	switch kind {
	case KindOperation:
		op, exists := idx.operations[id]
		return exists && (!hasFrag || resolveOperationFragment(op, fragment))
	case KindObject:
		obj, exists := idx.objects[id]
		return exists && (!hasFrag || resolveObjectFragment(obj, fragment))
	case KindMapping:
		m, exists := idx.mappings[id]
		return exists && (!hasFrag || resolveMappingFragment(m, fragment))
	case KindRequest:
		_, ok := idx.requests[id]
		return ok && !hasFrag
	case KindUploadChannel:
		_, ok := idx.uploadChannels[id]
		return ok && !hasFrag
	case KindValueSet:
		_, ok := idx.valueSets[id]
		return ok && !hasFrag
	case KindUISection:
		_, ok := idx.uiSections[id]
		return ok && !hasFrag
	case "type":
		_, ok := idx.sharedTypes[id]
		return ok && !hasFrag
	case "codec":
		_, ok := idx.sharedCodecs[id]
		return ok && !hasFrag
	case "envelope":
		_, ok := idx.sharedEnvelopes[id]
		return ok && !hasFrag
	case "pagination":
		_, ok := idx.sharedPaginations[id]
		return ok && !hasFrag
	default:
		return false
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

func resolveOperationFragment(op Operation, fragment string) bool {
	parts := strings.Split(strings.TrimPrefix(fragment, "/"), "/")
	if len(parts) == 2 && parts[1] != "" {
		switch parts[0] {
		case "rules":
			return hasSliceID(op.Rules, parts[1], func(r RuleDef) string { return r.ID })
		case "requires":
			return hasSliceID(op.Requires, parts[1], func(r Requirement) string { return r.ID })
		case "compose":
			return hasSliceID(op.Compose, parts[1], func(s ComposeStep) string { return s.ID })
		case "recommend":
			return hasSliceID(op.Recommend, parts[1], func(r RecommendItem) string { return r.ID })
		}
		return false
	}
	if len(parts) == 3 && parts[0] == "prepare" && parts[1] == "steps" && parts[2] != "" && op.Prepare != nil {
		return hasSliceID(op.Prepare.Steps, parts[2], func(s PrepareStep) string { return s.ID })
	}
	return false
}

func resolveObjectFragment(obj Object, fragment string) bool {
	parts := strings.Split(strings.TrimPrefix(fragment, "/"), "/")
	if len(parts) == 2 && parts[0] == "fields" && parts[1] != "" {
		_, ok := obj.Fields[parts[1]]
		return ok
	}
	if len(parts) == 2 && parts[0] == "relations" && parts[1] != "" {
		_, ok := obj.Relations[parts[1]]
		return ok
	}
	return false
}

func resolveMappingFragment(m Mapping, fragment string) bool {
	parts := strings.Split(strings.TrimPrefix(fragment, "/"), "/")
	if len(parts) == 2 && parts[0] == "fields" && parts[1] != "" {
		_, ok := m.Fields[parts[1]]
		return ok
	}
	return false
}
