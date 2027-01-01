package flowlang

// AnnotationSpec represents a parsed first-class @name(...) annotation.
type AnnotationSpec struct {
	Name string           `json:"name"`
	Args map[string]Value `json:"args,omitempty"`
	Pos  []Value          `json:"pos,omitempty"`
	Span Span             `json:"span"`
}

// TypeRef represents a syntactic type reference prior to static resolution.
type TypeRef struct {
	Kind     string      `json:"kind"` // "named" | "list" | "map" | "object"
	Name     string      `json:"name,omitempty"`
	Nullable bool        `json:"nullable,omitempty"`
	Elem     *TypeRef    `json:"elem,omitempty"`
	Fields   []FieldDecl `json:"fields,omitempty"`
	Span     Span        `json:"span"`
}

// FieldDecl represents a declared field on a type, endpoint input, or flow inputs block.
type FieldDecl struct {
	Name        string           `json:"name"`
	Optional    bool             `json:"optional,omitempty"`
	Type        TypeRef          `json:"type"`
	Default     Expr             `json:"-"`
	Doc         string           `json:"doc,omitempty"`
	Annotations []AnnotationSpec `json:"annotations,omitempty"`
	Span        Span             `json:"span"`
}

// APIFile is the root AST node of a .api contract file.
type APIFile struct {
	File       string
	Imports    []ImportDecl
	Connectors []ConnectorDecl
	Types      []TypeDecl
	Endpoints  []EndpointDecl
}

// ConnectorDecl declares a protocol connector with envelope and pagination templates.
type ConnectorDecl struct {
	Name        string
	Protocol    string
	Envelope    map[string]Expr
	Paginations []PaginationDecl
	Doc         string
	Annotations []AnnotationSpec
	Span        Span
}

// PaginationDecl declares a pagination contract template on a connector.
type PaginationDecl struct {
	Name  string
	Attrs map[string]Expr
	Span  Span
}

// TypeDecl declares a named object type or structural type alias.
type TypeDecl struct {
	Name        string
	IsAlias     bool
	Alias       *TypeRef
	Fields      []FieldDecl
	Doc         string
	Annotations []AnnotationSpec
	Span        Span
}

// EndpointDecl declares an atomic external endpoint with explicit read/write effect.
type EndpointDecl struct {
	ID          string
	Connector   string
	Effect      string
	Method      string
	Path        string
	Pagination  string
	Inputs      []FieldDecl
	BodyAttrs   map[string]Expr
	BodyFields  map[string]Expr
	Output      TypeRef
	Doc         string
	Annotations []AnnotationSpec
	Span        Span
}

// FlowFile is the root AST node of a .flow orchestration file.
type FlowFile struct {
	File      string
	Imports   []ImportDecl
	Types     []TypeDecl
	Functions []FnDecl
	Flow      *FlowDecl
}

// ImportDecl imports a .api contract via sandboxed SourceLoader.
type ImportDecl struct {
	Alias string
	Path  string
	Span  Span
}

// ParamDecl represents a typed parameter on a pure function fn.
type ParamDecl struct {
	Name     string
	Optional bool
	Type     TypeRef
	Span     Span
}

// FnDecl declares a single-expression pure non-recursive function.
type FnDecl struct {
	Name        string
	Params      []ParamDecl
	ReturnType  TypeRef
	Body        Expr
	Doc         string
	Annotations []AnnotationSpec
	Span        Span
}

// FlowDecl declares a complete declarative orchestration flow.
type FlowDecl struct {
	Name        string
	Inputs      []FieldDecl
	Steps       []FlowStep
	Fetches     []FetchDecl
	Views       []ViewDecl
	Rules       []RuleDecl
	Output      *OutputDecl
	Commit      *CommitDecl
	Doc         string
	Annotations []AnnotationSpec
	Span        Span
}

// FlowStep represents one ordered step in a flow body: fetch, parallel, let, view, rules, return, or use.
type FlowStep struct {
	Kind     string // "fetch" | "parallel" | "let" | "view" | "rules" | "return" | "use"
	Fetch    *FetchDecl
	Parallel *ParallelDecl
	Let      *LetDecl
	View     *ViewDecl
	Rules    []RuleDecl
	Return   *ReturnStep
	Use      *UseDecl
}

// ReturnStep declares a conditional early exit returning an isomorphic output expression (zero writes).
type ReturnStep struct {
	When  Expr
	Value Expr
	Span  Span
}

// ParallelDecl declares an explicit concurrent fetch group with bounded concurrency, timeout, min_ok, and error mode.
type ParallelDecl struct {
	Concurrency int
	TimeoutMs   int
	MinOK       int
	OnError     string // "" | "fail_fast" | "settle"
	Fetches     []FetchDecl
	Doc         string
	Annotations []AnnotationSpec
	Span        Span
}

// LetDecl declares an immutable intermediate binding (let x = expr) or sequential scoped summary block (let x { ... }).
type LetDecl struct {
	ID          string
	Expr        Expr
	Fields      []ObjectField
	Doc         string
	Annotations []AnnotationSpec
	Span        Span
}

// FetchDecl declares a read-only external fetch node.
type FetchDecl struct {
	ID           string
	EndpointID   string
	With         *ObjectLitExpr
	When         Expr
	TimeoutMs    int
	OnError      string // "" | "fail" | "null"
	Paginate     *PaginateDecl
	ForEachBatch *ForEachBatchDecl
	Transform    []Clause
	Doc          string
	Annotations  []AnnotationSpec
	Span         Span
}

// PaginateDecl bounds multi-page fetching.
type PaginateDecl struct {
	MaxPages int
	Span     Span
}

// ForEachBatchDecl declares bounded deduplicated batched fan-out.
type ForEachBatchDecl struct {
	From        string
	Pick        []string
	Distinct    bool
	HasDistinct bool
	BatchSize   int
	MaxBatches  int
	Concurrency int
	OnOverflow  string // "" | "error" | "truncate"
	Span        Span
}

// ViewDecl declares a named pure in-memory transformation pipeline.
type ViewDecl struct {
	ID          string
	Source      string
	Clauses     []Clause
	Doc         string
	Annotations []AnnotationSpec
	Span        Span
}

// RuleDecl declares a named declarative validation rule.
type RuleDecl struct {
	ID          string
	Check       Expr
	Message     Expr
	Doc         string
	Annotations []AnnotationSpec
	Span        Span
}

// OutputDecl declares either a list-pipe output or a composite object output.
type OutputDecl struct {
	Source  string
	Clauses []Clause
	Object  *ObjectLitExpr
	Span    Span
}

// CommitDecl declares a single top-level write submission guarded by CommitGate.
type CommitDecl struct {
	EndpointID  string
	With        *ObjectLitExpr
	When        Expr
	Doc         string
	Annotations []AnnotationSpec
	Span        Span
}

// Clause represents one of the 9 closed pure in-memory pipeline sub-clauses.
type Clause interface {
	clauseNode()
	GetSpan() Span
}

type WhereClause struct {
	Cond Expr
	Span Span
}

type AttachClause struct {
	Many     bool
	Target   string
	LeftKey  []string
	RightKey []string
	Alias    string
	Span     Span
}

type DeriveClause struct {
	Fields *ObjectLitExpr
	Span   Span
}

type SelectClause struct {
	Fields *ObjectLitExpr
	Span   Span
}

type OmitClause struct {
	Paths [][]string
	Span  Span
}

type DistinctClause struct {
	ByPath []string
	Span   Span
}

type SortItem struct {
	Expr Expr
	Desc bool
	Span Span
}

type SortClause struct {
	Items []SortItem
	Span  Span
}

type TakeClause struct {
	Count Expr
	Span  Span
}

type SkipClause struct {
	Count Expr
	Span  Span
}

type GroupByClause struct {
	KeyPath []string
	Keys    [][]string // optional multi-key paths; when len > 1, KeyPath == Keys[0]
	Fields  *ObjectLitExpr
	Span    Span
}

type FlattenClause struct {
	FieldPath []string
	Alias     string
	Span      Span
}

type WindowClause struct {
	Fields *ObjectLitExpr
	Span   Span
}

func (c *WhereClause) clauseNode()     {}
func (c *WhereClause) GetSpan() Span   { return c.Span }
func (c *AttachClause) clauseNode()    {}
func (c *AttachClause) GetSpan() Span  { return c.Span }
func (c *DeriveClause) clauseNode()    {}
func (c *DeriveClause) GetSpan() Span  { return c.Span }
func (c *SelectClause) clauseNode()    {}
func (c *SelectClause) GetSpan() Span  { return c.Span }
func (c *OmitClause) clauseNode()      {}
func (c *OmitClause) GetSpan() Span    { return c.Span }
func (c *DistinctClause) clauseNode()  {}
func (c *DistinctClause) GetSpan() Span { return c.Span }
func (c *SortClause) clauseNode()      {}
func (c *SortClause) GetSpan() Span    { return c.Span }
func (c *TakeClause) clauseNode()      {}
func (c *TakeClause) GetSpan() Span    { return c.Span }
func (c *SkipClause) clauseNode()      {}
func (c *SkipClause) GetSpan() Span    { return c.Span }
func (c *GroupByClause) clauseNode()   {}
func (c *GroupByClause) GetSpan() Span { return c.Span }
func (c *FlattenClause) clauseNode()   {}
func (c *FlattenClause) GetSpan() Span { return c.Span }
func (c *WindowClause) clauseNode()    {}
func (c *WindowClause) GetSpan() Span  { return c.Span }

// Expr represents a pure expression AST node (zero I/O, non-Turing-complete).
type Expr interface {
	exprNode()
	GetSpan() Span
}

type LiteralExpr struct {
	Val  Value
	Span Span
}

type IdentExpr struct {
	Name string
	Span Span
}

type MemberExpr struct {
	Object   Expr
	Field    string
	Optional bool // true for ?.
	Span     Span
}

type IndexExpr struct {
	Object Expr
	Index  Expr
	Span   Span
}

type UnaryExpr struct {
	Op   TokenKind
	Arg  Expr
	Span Span
}

type BinaryExpr struct {
	Op    TokenKind
	Left  Expr
	Right Expr
	Span  Span
}

type TernaryExpr struct {
	Cond Expr
	Then Expr
	Else Expr
	Span Span
}

type CallExpr struct {
	Name string
	Args []Expr
	Span Span
}

type ListLitExpr struct {
	Elems []Expr
	Span  Span
}

type ObjectField struct {
	Key  string
	Val  Expr
	Span Span
}

type ObjectLitExpr struct {
	Fields []ObjectField
	Span   Span
}

// HasExpr checks safe nested field presence: has(a.b.c).
type HasExpr struct {
	Target Expr
	Span   Span
}

// ListCompExpr represents bounded pure list comprehensions: list.all/exists/filter/map(x, body).
type ListCompExpr struct {
	List Expr
	Op   string // "all" | "exists" | "filter" | "map"
	Var  string
	Body Expr
	Span Span
}

func (e *LiteralExpr) exprNode()     {}
func (e *LiteralExpr) GetSpan() Span { return e.Span }
func (e *IdentExpr) exprNode()       {}
func (e *IdentExpr) GetSpan() Span   { return e.Span }
func (e *MemberExpr) exprNode()      {}
func (e *MemberExpr) GetSpan() Span  { return e.Span }
func (e *IndexExpr) exprNode()       {}
func (e *IndexExpr) GetSpan() Span   { return e.Span }
func (e *UnaryExpr) exprNode()       {}
func (e *UnaryExpr) GetSpan() Span   { return e.Span }
func (e *BinaryExpr) exprNode()      {}
func (e *BinaryExpr) GetSpan() Span  { return e.Span }
func (e *TernaryExpr) exprNode()     {}
func (e *TernaryExpr) GetSpan() Span { return e.Span }
func (e *CallExpr) exprNode()        {}
func (e *CallExpr) GetSpan() Span    { return e.Span }
func (e *ListLitExpr) exprNode()     {}
func (e *ListLitExpr) GetSpan() Span { return e.Span }
func (e *ObjectLitExpr) exprNode()   {}
func (e *ObjectLitExpr) GetSpan() Span {
	return e.Span
}
func (e *HasExpr) exprNode()         {}
func (e *HasExpr) GetSpan() Span     { return e.Span }
func (e *ListCompExpr) exprNode()    {}
func (e *ListCompExpr) GetSpan() Span {
	return e.Span
}
