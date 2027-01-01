package flowlang

import (
	"fmt"
	"strings"
)

// Effect classifies the side-effect level of an external endpoint.
type Effect string

const (
	EffectRead        Effect = "read"
	EffectWrite       Effect = "write"
	EffectDestructive Effect = "destructive"
)

// PaginationSpec describes a pagination protocol contract on a connector.
type PaginationSpec struct {
	Name           string `json:"name"`
	Style          string `json:"style"` // "page" | "offset" | "cursor"
	In             string `json:"in"`    // "query" | "body"
	PageParam      string `json:"page_param,omitempty"`
	SizeParam      string `json:"size_param,omitempty"`
	MaxSize        int    `json:"max_size"`
	ItemsExpr      string `json:"items_expr,omitempty"`
	TotalExpr      string `json:"total_expr,omitempty"`
	NextCursorExpr string `json:"next_cursor_expr,omitempty"`
}

// ConnectorSpec describes a protocol connector (zero base_url / credentials).
type ConnectorSpec struct {
	Name        string                    `json:"name"`
	Protocol    string                    `json:"protocol"` // "http" | "graphql" | "grpc" | "mcp"
	Envelope    map[string]string         `json:"envelope,omitempty"`
	Paginations map[string]PaginationSpec `json:"paginations,omitempty"`
	Doc         string                    `json:"doc,omitempty"`
}

// EndpointSpec describes an atomic external endpoint's contract, effect, and schemas.
type EndpointSpec struct {
	ID          string           `json:"id"`
	Connector   string           `json:"connector"`
	Protocol    string           `json:"protocol"`
	Effect      Effect           `json:"effect"`
	Method      string           `json:"method,omitempty"`
	Path        string           `json:"path,omitempty"`
	Pagination  *PaginationSpec  `json:"pagination,omitempty"`
	Input       *ObjectType      `json:"input"`
	Output      *Type            `json:"output"`
	OmitNull    bool             `json:"omit_null,omitempty"`
	Doc         string           `json:"doc,omitempty"`
	Annotations []AnnotationSpec `json:"annotations,omitempty"`
}

// MemoryCatalog is an immutable EndpointCatalog built from one or more .api files or host adapters.
type MemoryCatalog struct {
	Connectors map[string]*ConnectorSpec
	Types      map[string]*ObjectType
	Endpoints  map[string]*EndpointSpec
}

// NewMemoryCatalog returns an initialized empty MemoryCatalog.
func NewMemoryCatalog() *MemoryCatalog {
	return &MemoryCatalog{
		Connectors: make(map[string]*ConnectorSpec),
		Types:      make(map[string]*ObjectType),
		Endpoints:  make(map[string]*EndpointSpec),
	}
}

func (c *MemoryCatalog) LookupEndpoint(id string) (*EndpointSpec, bool) {
	if c == nil {
		return nil, false
	}
	ep, ok := c.Endpoints[id]
	return ep, ok
}

func (c *MemoryCatalog) LookupType(name string) (*ObjectType, bool) {
	if c == nil {
		return nil, false
	}
	t, ok := c.Types[name]
	return t, ok
}

type compositeCatalog struct {
	primary  EndpointCatalog
	fallback EndpointCatalog
}

func (c compositeCatalog) LookupEndpoint(id string) (*EndpointSpec, bool) {
	if c.primary != nil {
		if ep, ok := c.primary.LookupEndpoint(id); ok {
			return ep, true
		}
	}
	if c.fallback != nil {
		return c.fallback.LookupEndpoint(id)
	}
	return nil, false
}

func (c compositeCatalog) LookupType(name string) (*ObjectType, bool) {
	if c.primary != nil {
		if t, ok := c.primary.LookupType(name); ok {
			return t, true
		}
	}
	if c.fallback != nil {
		return c.fallback.LookupType(name)
	}
	return nil, false
}

// BuildCatalog compiles parsed APIFile ASTs into a validated EndpointCatalog.
func BuildCatalog(files ...*APIFile) (EndpointCatalog, []Diagnostic) {
	return BuildCatalogWithAnnotations(DefaultAnnotations(), files...)
}

// BuildCatalogWithAnnotations compiles APIFile ASTs using a custom AnnotationRegistry.
func BuildCatalogWithAnnotations(annReg AnnotationRegistry, files ...*APIFile) (EndpointCatalog, []Diagnostic) {
	cat := NewMemoryCatalog()
	var diags []Diagnostic
	reg := compositeAnnotationRegistry{primary: annReg, fallback: DefaultAnnotations()}

	for _, f := range files {
		if f == nil {
			continue
		}
		for _, conn := range f.Connectors {
			spec, cd := buildConnectorSpec(conn)
			diags = append(diags, cd...)
			if _, dup := cat.Connectors[conn.Name]; dup {
				diags = append(diags, newErrorDiag(CodeSymbolDuplicate, conn.Span, fmt.Sprintf("duplicate connector %q", conn.Name), ""))
				continue
			}
			cat.Connectors[conn.Name] = spec
		}
	}
	// First pass register type names so cross-type references resolve cleanly.
	rawTypes := make(map[string]TypeDecl)
	for _, f := range files {
		if f == nil {
			continue
		}
		for _, td := range f.Types {
			if _, dup := rawTypes[td.Name]; dup {
				diags = append(diags, newErrorDiag(CodeSymbolDuplicate, td.Span, fmt.Sprintf("duplicate type %q", td.Name), ""))
				continue
			}
			rawTypes[td.Name] = td
			cat.Types[td.Name] = NewObjectType(td.Name, nil)
		}
	}
	for _, f := range files {
		if f == nil {
			continue
		}
		for _, td := range f.Types {
			resolved, tdDiags := resolveTypeDecl(td, cat, reg)
			diags = append(diags, tdDiags...)
			cat.Types[td.Name] = resolved
		}
	}
	for _, f := range files {
		if f == nil {
			continue
		}
		for _, ep := range f.Endpoints {
			spec, epDiags := buildEndpointSpec(ep, cat, reg)
			diags = append(diags, epDiags...)
			if _, dup := cat.Endpoints[ep.ID]; dup {
				diags = append(diags, newErrorDiag(CodeSymbolDuplicate, ep.Span, fmt.Sprintf("duplicate endpoint %q", ep.ID), ""))
				continue
			}
			cat.Endpoints[ep.ID] = spec
		}
	}
	return cat, diags
}

func buildConnectorSpec(conn ConnectorDecl) (*ConnectorSpec, []Diagnostic) {
	var diags []Diagnostic
	proto := strings.ToLower(strings.TrimSpace(conn.Protocol))
	if proto == "" {
		proto = "http"
	}
	switch proto {
	case "http", "graphql", "grpc", "mcp":
	default:
		diags = append(diags, newErrorDiag(CodeTypeMismatch, conn.Span, fmt.Sprintf("unsupported protocol %q", conn.Protocol), "use http, graphql, grpc, or mcp"))
	}
	spec := &ConnectorSpec{
		Name:        conn.Name,
		Protocol:    proto,
		Paginations: make(map[string]PaginationSpec, len(conn.Paginations)),
		Doc:         conn.Doc,
	}
	for _, pg := range conn.Paginations {
		ps := PaginationSpec{Name: pg.Name, Style: "page", In: "body", MaxSize: 100}
		if v, ok := pg.Attrs["style"]; ok {
			if lit, okLit := v.(*LiteralExpr); okLit && lit.Val.Kind == ValString {
				ps.Style = lit.Val.Str
			} else if id, okID := v.(*IdentExpr); okID {
				ps.Style = id.Name
			}
		}
		if v, ok := pg.Attrs["in"]; ok {
			if lit, okLit := v.(*LiteralExpr); okLit && lit.Val.Kind == ValString {
				ps.In = lit.Val.Str
			} else if id, okID := v.(*IdentExpr); okID {
				ps.In = id.Name
			}
		}
		if v, ok := pg.Attrs["max_size"]; ok {
			if lit, okLit := v.(*LiteralExpr); okLit && lit.Val.Kind == ValInt {
				ps.MaxSize = int(lit.Val.Int)
			}
		}
		if ps.MaxSize <= 0 {
			diags = append(diags, newErrorDiag(CodeBudgetUnbounded, pg.Span, fmt.Sprintf("pagination %q max_size must be > 0", pg.Name), ""))
		}
		spec.Paginations[pg.Name] = ps
	}
	return spec, diags
}

func buildEndpointSpec(ep EndpointDecl, cat *MemoryCatalog, reg AnnotationRegistry) (*EndpointSpec, []Diagnostic) {
	var diags []Diagnostic
	eff := Effect(strings.ToLower(strings.TrimSpace(ep.Effect)))
	switch eff {
	case EffectRead, EffectWrite, EffectDestructive:
	default:
		diags = append(diags, newErrorDiag(CodeSecEffect, ep.Span, fmt.Sprintf("endpoint %q must declare effect: read | write | destructive", ep.ID), ""))
	}
	if strings.Contains(ep.Path, "://") {
		diags = append(diags, newErrorDiag(CodeSecEnvLeak, ep.Span, fmt.Sprintf("endpoint %q path must be relative without scheme/host: %q", ep.ID, ep.Path), "remove host/scheme; host injects base_url at runtime"))
	}
	proto := "http"
	var pgSpec *PaginationSpec
	if ep.Connector != "" {
		conn, ok := cat.Connectors[ep.Connector]
		if !ok {
			diags = append(diags, newErrorDiag(CodeSymbolUndefined, ep.Span, fmt.Sprintf("unknown connector %q on endpoint %q", ep.Connector, ep.ID), ""))
		} else {
			proto = conn.Protocol
			if ep.Pagination != "" {
				if p, exists := conn.Paginations[ep.Pagination]; exists {
					cp := p
					pgSpec = &cp
				} else {
					diags = append(diags, newErrorDiag(CodeSymbolUndefined, ep.Span, fmt.Sprintf("unknown pagination %q on connector %q", ep.Pagination, conn.Name), ""))
				}
			}
		}
	}
	inputFields, inDiags := resolveFields(ep.Inputs, cat, reg)
	diags = append(diags, inDiags...)
	outType, outDiags := resolveTypeRef(ep.Output, cat, reg)
	diags = append(diags, outDiags...)
	diags = append(diags, validateAnnotations(ep.Annotations, AnnTargetEndpoint, nil, reg)...)
	return &EndpointSpec{
		ID:          ep.ID,
		Connector:   ep.Connector,
		Protocol:    proto,
		Effect:      eff,
		Method:      strings.ToUpper(ep.Method),
		Path:        ep.Path,
		Pagination:  pgSpec,
		Input:       NewObjectType(ep.ID+".Input", inputFields),
		Output:      outType,
		Doc:         ep.Doc,
		Annotations: ep.Annotations,
	}, diags
}

func resolveTypeDecl(td TypeDecl, cat EndpointCatalog, reg AnnotationRegistry) (*ObjectType, []Diagnostic) {
	var diags []Diagnostic
	diags = append(diags, validateAnnotations(td.Annotations, AnnTargetType, nil, reg)...)
	if td.IsAlias && td.Alias != nil {
		t, d := resolveTypeRef(*td.Alias, cat, reg)
		diags = append(diags, d...)
		t.Name = td.Name
		return t, diags
	}
	fields, fDiags := resolveFields(td.Fields, cat, reg)
	diags = append(diags, fDiags...)
	return NewObjectType(td.Name, fields), diags
}

func resolveFields(decls []FieldDecl, cat EndpointCatalog, reg AnnotationRegistry) (map[string]FieldSpec, []Diagnostic) {
	fields := make(map[string]FieldSpec, len(decls))
	var diags []Diagnostic
	for _, fd := range decls {
		if _, dup := fields[fd.Name]; dup {
			diags = append(diags, newErrorDiag(CodeSymbolDuplicate, fd.Span, fmt.Sprintf("duplicate field %q", fd.Name), ""))
			continue
		}
		ft, d := resolveTypeRef(fd.Type, cat, reg)
		diags = append(diags, d...)
		if fd.Optional && fd.Default == nil {
			ft = ft.AsNullable()
		}
		sens, opaque, annDiags := inspectFieldAnnotations(fd.Annotations, ft, reg)
		diags = append(diags, annDiags...)
		ft.Sensitivity = MaxSensitivity(ft.Sensitivity, sens)
		ft.Opaque = ft.Opaque || opaque
		fields[fd.Name] = FieldSpec{
			Type:        ft,
			Optional:    fd.Optional && fd.Default == nil,
			Default:     fd.Default,
			HasDefault:  fd.Default != nil,
			Sensitivity: sens,
			Opaque:      opaque,
			Doc:         fd.Doc,
			Annotations: fd.Annotations,
		}
	}
	return fields, diags
}

func resolveTypeRef(ref TypeRef, cat EndpointCatalog, reg AnnotationRegistry) (*Type, []Diagnostic) {
	var diags []Diagnostic
	var out *Type
	switch ref.Kind {
	case "list":
		elem, d := resolveTypeRef(*ref.Elem, cat, reg)
		diags = append(diags, d...)
		out = ListType(elem)
	case "map":
		elem, d := resolveTypeRef(*ref.Elem, cat, reg)
		diags = append(diags, d...)
		out = MapType(elem)
	case "object":
		fields, d := resolveFields(ref.Fields, cat, reg)
		diags = append(diags, d...)
		out = NewObjectType("", fields)
	default:
		switch ref.Name {
		case "int":
			out = IntType()
		case "decimal":
			out = DecimalType()
		case "string":
			out = StringType()
		case "bool":
			out = BoolType()
		case "null":
			out = NullType()
		case "any", "":
			out = AnyType()
		default:
			if dc, okDC := cat.(diagCatalog); okDC {
				if named, diag, ok := dc.LookupTypeWithDiag(ref.Name, ref.Span); ok {
					out = named.Clone()
				} else if diag != nil {
					diags = append(diags, *diag)
					out = AnyType()
				}
			} else if cat != nil {
				if named, ok := cat.LookupType(ref.Name); ok {
					out = named.Clone()
				}
			}
			if out == nil {
				diags = append(diags, newErrorDiag(CodeSymbolUndefined, ref.Span, fmt.Sprintf("unknown type %q", ref.Name), ""))
				out = AnyType()
			}
		}
	}
	if ref.Nullable {
		out = out.AsNullable()
	}
	return out, diags
}
