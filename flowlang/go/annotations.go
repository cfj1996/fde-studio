package flowlang

import "fmt"

type mapAnnotationRegistry struct {
	defs map[string]AnnotationDef
}

func (r mapAnnotationRegistry) Lookup(name string) (AnnotationDef, bool) {
	d, ok := r.defs[name]
	return d, ok
}

type compositeAnnotationRegistry struct {
	primary  AnnotationRegistry
	fallback AnnotationRegistry
}

func (c compositeAnnotationRegistry) Lookup(name string) (AnnotationDef, bool) {
	if c.primary != nil {
		if d, ok := c.primary.Lookup(name); ok {
			return d, true
		}
	}
	if c.fallback != nil {
		return c.fallback.Lookup(name)
	}
	return AnnotationDef{}, false
}

// DefaultAnnotations returns the v1 whitelisted built-in annotation definitions.
func DefaultAnnotations() AnnotationRegistry {
	return mapAnnotationRegistry{defs: defaultAnnotationDefs}
}

var defaultAnnotationDefs = map[string]AnnotationDef{
	"pii": {
		Name: "pii", Targets: []AnnotationTarget{AnnTargetField}, AffectsDigest: true, Sensitivity: SensPII,
	},
	"confidential": {
		Name: "confidential", Targets: []AnnotationTarget{AnnTargetField}, AffectsDigest: true, Sensitivity: SensConfidential,
	},
	"opaque": {
		Name: "opaque", Targets: []AnnotationTarget{AnnTargetField}, AffectsDigest: true, SetsOpaque: true,
	},
	"range": {
		Name: "range", Targets: []AnnotationTarget{AnnTargetField}, AffectsDigest: true,
		Validate: validateRangeAnn,
	},
	"len": {
		Name: "len", Targets: []AnnotationTarget{AnnTargetField}, AffectsDigest: true,
		Validate: validateLenAnn,
	},
	"enum": {
		Name: "enum", Targets: []AnnotationTarget{AnnTargetField}, AffectsDigest: true,
		Validate: validateEnumAnn,
	},
	"title": {
		Name: "title", Targets: []AnnotationTarget{AnnTargetFlow, AnnTargetEndpoint, AnnTargetType, AnnTargetField}, AffectsDigest: false,
	},
	"deprecated": {
		Name: "deprecated", Targets: []AnnotationTarget{AnnTargetFlow, AnnTargetEndpoint, AnnTargetType, AnnTargetField, AnnTargetFn}, AffectsDigest: false,
	},
	"example": {
		Name: "example", Targets: []AnnotationTarget{AnnTargetFlow, AnnTargetEndpoint, AnnTargetField}, AffectsDigest: false,
	},
}

func validateRangeAnn(ann AnnotationSpec, t *Type) error {
	if t != nil && t.Kind != KindInt && t.Kind != KindDecimal && t.Kind != KindAny {
		return fmt.Errorf("@range only applies to int or decimal fields, got %s", t.String())
	}
	if len(ann.Args) == 0 {
		return fmt.Errorf("@range requires min and/or max named numeric arguments")
	}
	for k, v := range ann.Args {
		if k != "min" && k != "max" {
			return fmt.Errorf("@range unknown argument %q (expected min or max)", k)
		}
		if v.Kind != ValInt && v.Kind != ValDecimal {
			return fmt.Errorf("@range %s must be numeric", k)
		}
	}
	return nil
}

func validateLenAnn(ann AnnotationSpec, t *Type) error {
	if t != nil && t.Kind != KindString && t.Kind != KindList && t.Kind != KindAny {
		return fmt.Errorf("@len only applies to string or list fields, got %s", t.String())
	}
	if len(ann.Args) == 0 {
		return fmt.Errorf("@len requires min and/or max integer arguments")
	}
	for k, v := range ann.Args {
		if k != "min" && k != "max" {
			return fmt.Errorf("@len unknown argument %q (expected min or max)", k)
		}
		if v.Kind != ValInt || v.Int < 0 {
			return fmt.Errorf("@len %s must be non-negative int", k)
		}
	}
	return nil
}

func validateEnumAnn(ann AnnotationSpec, t *Type) error {
	if t != nil && t.Kind != KindString && t.Kind != KindInt && t.Kind != KindAny {
		return fmt.Errorf("@enum only applies to string or int fields, got %s", t.String())
	}
	if len(ann.Pos) == 0 {
		return fmt.Errorf("@enum requires at least one allowed literal value")
	}
	for _, v := range ann.Pos {
		if t != nil && t.Kind == KindString && v.Kind != ValString {
			return fmt.Errorf("@enum on string field requires string literals")
		}
		if t != nil && t.Kind == KindInt && v.Kind != ValInt {
			return fmt.Errorf("@enum on int field requires int literals")
		}
	}
	return nil
}

func inspectFieldAnnotations(anns []AnnotationSpec, ft *Type, reg AnnotationRegistry) (Sensitivity, bool, []Diagnostic) {
	diags := validateAnnotations(anns, AnnTargetField, ft, reg)
	sens := SensPublic
	opaque := false
	seenSens := ""
	for _, ann := range anns {
		def, ok := reg.Lookup(ann.Name)
		if !ok {
			continue
		}
		if def.Sensitivity != "" {
			if seenSens != "" && seenSens != ann.Name {
				diags = append(diags, newErrorDiag(CodeAnnType, ann.Span, fmt.Sprintf("conflicting sensitivity annotations @%s and @%s on same field", seenSens, ann.Name), "keep only one sensitivity annotation"))
			}
			seenSens = ann.Name
			sens = MaxSensitivity(sens, def.Sensitivity)
		}
		if def.SetsOpaque {
			opaque = true
		}
	}
	return sens, opaque, diags
}

func validateAnnotations(anns []AnnotationSpec, target AnnotationTarget, targetType *Type, reg AnnotationRegistry) []Diagnostic {
	var diags []Diagnostic
	seen := make(map[string]bool, len(anns))
	for _, ann := range anns {
		if seen[ann.Name] {
			diags = append(diags, newErrorDiag(CodeAnnType, ann.Span, fmt.Sprintf("duplicate annotation @%s", ann.Name), ""))
			continue
		}
		seen[ann.Name] = true
		def, ok := reg.Lookup(ann.Name)
		if !ok {
			diags = append(diags, newErrorDiag(CodeAnnUnknown, ann.Span, fmt.Sprintf("unknown annotation @%s", ann.Name), "use a built-in annotation or register it in AnnotationRegistry"))
			continue
		}
		if !containsTarget(def.Targets, target) {
			diags = append(diags, newErrorDiag(CodeAnnType, ann.Span, fmt.Sprintf("annotation @%s cannot be applied to %s", ann.Name, target), ""))
			continue
		}
		if def.Validate != nil {
			if err := def.Validate(ann, targetType); err != nil {
				diags = append(diags, newErrorDiag(CodeAnnType, ann.Span, err.Error(), ""))
			}
		}
	}
	return diags
}

func containsTarget(targets []AnnotationTarget, t AnnotationTarget) bool {
	if len(targets) == 0 {
		return true
	}
	for _, cand := range targets {
		if cand == t {
			return true
		}
	}
	return false
}
