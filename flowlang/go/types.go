package flowlang

import (
	"fmt"
	"sort"
	"strings"
)

// Sensitivity ranks field/value sensitivity for static taint propagation.
type Sensitivity string

const (
	SensPublic       Sensitivity = "public"
	SensInternal     Sensitivity = "internal"
	SensConfidential Sensitivity = "confidential"
	SensPII          Sensitivity = "pii"
)

func (s Sensitivity) rank() int {
	switch s {
	case SensPII:
		return 3
	case SensConfidential:
		return 2
	case SensInternal:
		return 1
	default:
		return 0
	}
}

// IsSensitive reports whether s requires explicit omit or mask before external exposure.
func (s Sensitivity) IsSensitive() bool {
	return s == SensConfidential || s == SensPII
}

// MaxSensitivity returns the higher sensitivity level between a and b.
func MaxSensitivity(a, b Sensitivity) Sensitivity {
	if b.rank() > a.rank() {
		return b
	}
	if a == "" {
		return SensPublic
	}
	return a
}

// TypeKind enumerates FlowLang's closed static type system.
type TypeKind string

const (
	KindNull    TypeKind = "null"
	KindBool    TypeKind = "bool"
	KindInt     TypeKind = "int"
	KindDecimal TypeKind = "decimal"
	KindString  TypeKind = "string"
	KindList    TypeKind = "list"
	KindMap     TypeKind = "map"
	KindObject  TypeKind = "object"
	KindAny     TypeKind = "any"
)

// FieldSpec describes a field on an object type or flow inputs block.
type FieldSpec struct {
	Type        *Type            `json:"type"`
	Optional    bool             `json:"optional,omitempty"`
	Default     Expr             `json:"-"`
	HasDefault  bool             `json:"has_default,omitempty"`
	Sensitivity Sensitivity      `json:"sensitivity,omitempty"`
	Opaque      bool             `json:"opaque,omitempty"`
	Doc         string           `json:"doc,omitempty"`
	Annotations []AnnotationSpec `json:"annotations,omitempty"`
}

// Type describes a static type with optional nullability, sensitivity taint, and object fields.
type Type struct {
	Kind        TypeKind             `json:"kind"`
	Nullable    bool                 `json:"nullable,omitempty"`
	Elem        *Type                `json:"elem,omitempty"`
	Fields      map[string]FieldSpec `json:"fields,omitempty"`
	Name        string               `json:"name,omitempty"`
	Sensitivity Sensitivity          `json:"sensitivity,omitempty"`
	Opaque      bool                 `json:"opaque,omitempty"`
	IsPaginated bool                 `json:"is_paginated,omitempty"`
}

// ObjectType is a semantic alias for an object-shaped Type.
type ObjectType = Type

func NullType() *Type    { return &Type{Kind: KindNull, Nullable: true} }
func BoolType() *Type    { return &Type{Kind: KindBool} }
func IntType() *Type     { return &Type{Kind: KindInt} }
func DecimalType() *Type { return &Type{Kind: KindDecimal} }
func StringType() *Type  { return &Type{Kind: KindString} }
func AnyType() *Type     { return &Type{Kind: KindAny, Nullable: true} }

func ListType(elem *Type) *Type {
	return &Type{Kind: KindList, Elem: elem}
}

func MapType(elem *Type) *Type {
	return &Type{Kind: KindMap, Elem: elem}
}

func NewObjectType(name string, fields map[string]FieldSpec) *Type {
	cp := make(map[string]FieldSpec, len(fields))
	for k, f := range fields {
		cp[k] = f
	}
	return &Type{Kind: KindObject, Name: name, Fields: cp}
}

// NewPaginatedMetaType constructs the canonical paginated fetch wrapper type
// ({ items: list<elem>, total: int?, pages: int, truncated: bool }).
func NewPaginatedMetaType(elem *Type) *Type {
	return &Type{
		Kind:        KindObject,
		Name:        "PaginatedResult",
		IsPaginated: true,
		Fields: map[string]FieldSpec{
			"items":     {Type: ListType(elem)},
			"total":     {Type: IntType().AsNullable(), Optional: true},
			"pages":     {Type: IntType()},
			"truncated": {Type: BoolType()},
		},
	}
}

// Clone returns a shallow-safe copy of t (deep-copying Fields map).
func (t *Type) Clone() *Type {
	if t == nil {
		return AnyType()
	}
	cp := *t
	if t.Elem != nil {
		cp.Elem = t.Elem.Clone()
	}
	if t.Fields != nil {
		cp.Fields = make(map[string]FieldSpec, len(t.Fields))
		for k, f := range t.Fields {
			fc := f
			if f.Type != nil {
				fc.Type = f.Type.Clone()
			}
			cp.Fields[k] = fc
		}
	}
	return &cp
}

// AsNullable returns a copy of t with Nullable=true.
func (t *Type) AsNullable() *Type {
	cp := t.Clone()
	cp.Nullable = true
	return cp
}

// AsNonNull returns a copy of t with Nullable=false (used after narrowing).
func (t *Type) AsNonNull() *Type {
	cp := t.Clone()
	cp.Nullable = false
	return cp
}

// WithSensitivity returns a copy of t with Sensitivity upgraded to at least s.
func (t *Type) WithSensitivity(s Sensitivity) *Type {
	cp := t.Clone()
	cp.Sensitivity = MaxSensitivity(cp.Sensitivity, s)
	return cp
}

// ClearSensitivity returns a copy of t with Sensitivity reset to public (after mask).
func (t *Type) ClearSensitivity() *Type {
	cp := t.Clone()
	cp.Sensitivity = SensPublic
	return cp
}

// String formats t in human-readable FlowLang syntax (e.g., "list<Order>", "string?").
func (t *Type) String() string {
	if t == nil {
		return "any"
	}
	var base string
	switch t.Kind {
	case KindList:
		base = fmt.Sprintf("list<%s>", t.Elem.String())
	case KindMap:
		base = fmt.Sprintf("map<string, %s>", t.Elem.String())
	case KindObject:
		if t.Name != "" {
			base = t.Name
		} else {
			keys := make([]string, 0, len(t.Fields))
			for k := range t.Fields {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				f := t.Fields[k]
				opt := ""
				if f.Optional {
					opt = "?"
				}
				parts = append(parts, fmt.Sprintf("%s%s: %s", k, opt, f.Type.String()))
			}
			base = "{ " + strings.Join(parts, ", ") + " }"
		}
	default:
		base = string(t.Kind)
	}
	if t.Nullable && t.Kind != KindNull && t.Kind != KindAny {
		return base + "?"
	}
	return base
}

// AssignResult categorizes type assignability between src and dst.
type AssignResult int

const (
	AssignOK AssignResult = iota
	AssignDynamicWarning
	AssignNullableViolation
	AssignMismatch
)

// CheckAssignable checks whether src can be assigned to dst under strict nullability,
// lossless int->decimal promotion, gradual any fallback, and TS-style structural subtyping.
func CheckAssignable(src, dst *Type) AssignResult {
	if src == nil || dst == nil {
		return AssignDynamicWarning
	}
	if dst.Kind == KindAny {
		return AssignOK
	}
	if src.Kind == KindAny {
		return AssignDynamicWarning
	}
	if src.Kind == KindNull {
		if dst.Nullable || dst.Kind == KindNull {
			return AssignOK
		}
		return AssignNullableViolation
	}
	if src.Nullable && !dst.Nullable {
		return AssignNullableViolation
	}
	if src.Kind == KindInt && dst.Kind == KindDecimal {
		return AssignOK
	}
	if src.Kind != dst.Kind {
		return AssignMismatch
	}
	switch src.Kind {
	case KindList, KindMap:
		return CheckAssignable(src.Elem, dst.Elem)
	case KindObject:
		return checkObjectAssignable(src, dst)
	default:
		return AssignOK
	}
}

func checkObjectAssignable(src, dst *Type) AssignResult {
	res := AssignOK
	for k, dstField := range dst.Fields {
		srcField, exists := src.Fields[k]
		if !exists {
			if dstField.Optional || (dstField.Type != nil && dstField.Type.Nullable) {
				continue
			}
			return AssignMismatch
		}
		sub := CheckAssignable(srcField.Type, dstField.Type)
		if sub == AssignNullableViolation || sub == AssignMismatch {
			return sub
		}
		if sub == AssignDynamicWarning {
			res = AssignDynamicWarning
		}
	}
	return res
}

// RuntimeValueMatchesType validates a dynamic runtime Value against a target Type.
func RuntimeValueMatchesType(v Value, t *Type) bool {
	if t == nil || t.Kind == KindAny {
		return true
	}
	if v.IsNull() {
		return t.Nullable || t.Kind == KindNull
	}
	switch t.Kind {
	case KindBool:
		return v.Kind == ValBool
	case KindInt:
		return v.Kind == ValInt
	case KindDecimal:
		return v.Kind == ValDecimal || v.Kind == ValInt
	case KindString:
		return v.Kind == ValString
	case KindList:
		if v.Kind != ValList {
			return false
		}
		for _, elem := range v.List {
			if !RuntimeValueMatchesType(elem, t.Elem) {
				return false
			}
		}
		return true
	case KindMap:
		if v.Kind != ValMap {
			return false
		}
		for _, val := range v.Map {
			if !RuntimeValueMatchesType(val, t.Elem) {
				return false
			}
		}
		return true
	case KindObject:
		if v.Kind != ValMap {
			return false
		}
		for k, f := range t.Fields {
			val, exists := v.Map[k]
			if !exists || val.IsNull() {
				if f.Optional || (f.Type != nil && f.Type.Nullable) {
					continue
				}
				return false
			}
			if !RuntimeValueMatchesType(val, f.Type) {
				return false
			}
		}
		return true
	default:
		return false
	}
}
