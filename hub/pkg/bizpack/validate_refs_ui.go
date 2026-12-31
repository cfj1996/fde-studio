package bizpack

import (
	"fmt"
	"strings"
)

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
			validateUISectionCatalogAndLayout(ui, base, targetOp, hasOp, c)
		}
	}
}

func validateUIOverrideRefs(ov *UIOverrides, targetOp Operation, hasOp bool, base string, idx *packIndex, c *issueCollector) {
	var inputProps map[string]SchemaDef
	if hasOp && targetOp.Input != nil {
		inputProps = targetOp.Input.Properties
	}
	if hasOp {
		for j, fieldName := range ov.Order {
			checkReqRef(fieldName, fmt.Sprintf("%s.order[%d]", base, j), "operation input field", inputProps, c)
		}
	}
	for _, fieldName := range sortedMapKeys(ov.Fields) {
		fo := ov.Fields[fieldName]
		fPath := fmt.Sprintf("%s.fields[%s]", base, fieldName)
		if hasOp {
			checkReqRef(fieldName, fPath, "operation input field", inputProps, c)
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
