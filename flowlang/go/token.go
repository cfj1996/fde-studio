package flowlang

// Span identifies an exact source range across UTF-8 byte offsets (Rust/Go),
// 1-indexed Unicode code-point columns, and 1-indexed UTF-16 code units (Node/TS/LSP).
type Span struct {
	File          string `json:"file"`
	ByteOffset    int    `json:"byte_offset"`
	EndByteOffset int    `json:"end_byte_offset"`
	Line          int    `json:"line"`
	Col           int    `json:"col"`
	EndLine       int    `json:"end_line"`
	EndCol        int    `json:"end_col"`
	UTF16Col      int    `json:"utf16_col"`
	EndUTF16Col   int    `json:"end_utf16_col"`
}

// MergeSpan merges two spans into a single span covering from a.Start to b.End.
func MergeSpan(a, b Span) Span {
	if a.File == "" {
		return b
	}
	if b.File == "" {
		return a
	}
	return Span{
		File:          a.File,
		ByteOffset:    a.ByteOffset,
		EndByteOffset: b.EndByteOffset,
		Line:          a.Line,
		Col:           a.Col,
		EndLine:       b.EndLine,
		EndCol:        b.EndCol,
		UTF16Col:      a.UTF16Col,
		EndUTF16Col:   b.EndUTF16Col,
	}
}

// TokenKind represents the lexical token category.
type TokenKind string

const (
	TokEOF        TokenKind = "eof"
	TokIllegal    TokenKind = "illegal"
	TokNewline    TokenKind = "newline"
	TokDocComment TokenKind = "doc_comment"

	TokIdent   TokenKind = "ident"
	TokInt     TokenKind = "int"
	TokDecimal TokenKind = "decimal"
	TokString  TokenKind = "string"

	// Punctuation & delimiters
	TokLBrace   TokenKind = "{"
	TokRBrace   TokenKind = "}"
	TokLParen   TokenKind = "("
	TokRParen   TokenKind = ")"
	TokLBracket TokenKind = "["
	TokRBracket TokenKind = "]"
	TokComma    TokenKind = ","
	TokColon    TokenKind = ":"
	TokSemi     TokenKind = ";"
	TokDot      TokenKind = "."
	TokOptDot   TokenKind = "?."
	TokQuestion TokenKind = "?"
	TokCoalesce TokenKind = "??"
	TokAt       TokenKind = "@"
	TokArrow    TokenKind = "->"

	// Operators
	TokAssign TokenKind = "="
	TokPlus   TokenKind = "+"
	TokMinus  TokenKind = "-"
	TokStar   TokenKind = "*"
	TokSlash  TokenKind = "/"
	TokMod    TokenKind = "%"
	TokBang   TokenKind = "!"
	TokEq     TokenKind = "=="
	TokNeq    TokenKind = "!="
	TokLt     TokenKind = "<"
	TokLte    TokenKind = "<="
	TokGt     TokenKind = ">"
	TokGte    TokenKind = ">="
	TokAnd    TokenKind = "&&"
	TokOr     TokenKind = "||"

	// Keywords
	TokConnector    TokenKind = "connector"
	TokEndpoint     TokenKind = "endpoint"
	TokType         TokenKind = "type"
	TokImport       TokenKind = "import"
	TokFrom         TokenKind = "from"
	TokFn           TokenKind = "fn"
	TokFlow         TokenKind = "flow"
	TokInputs       TokenKind = "inputs"
	TokFetch        TokenKind = "fetch"
	TokUse          TokenKind = "use"
	TokParallel     TokenKind = "parallel"
	TokLet          TokenKind = "let"
	TokView         TokenKind = "view"
	TokRules        TokenKind = "rules"
	TokReturn       TokenKind = "return"
	TokOutput       TokenKind = "output"
	TokCommit       TokenKind = "commit"
	TokWith         TokenKind = "with"
	TokWhen         TokenKind = "when"
	TokOnError      TokenKind = "on_error"
	TokPaginate     TokenKind = "paginate"
	TokForEachBatch TokenKind = "for_each_batch"
	TokTransform    TokenKind = "transform"
	TokWhere        TokenKind = "where"
	TokAttach       TokenKind = "attach"
	TokAttachMany   TokenKind = "attach_many"
	TokOn           TokenKind = "on"
	TokAs           TokenKind = "as"
	TokDerive       TokenKind = "derive"
	TokSelect       TokenKind = "select"
	TokOmit         TokenKind = "omit"
	TokDistinct     TokenKind = "distinct"
	TokBy           TokenKind = "by"
	TokSort         TokenKind = "sort"
	TokAsc          TokenKind = "asc"
	TokDesc         TokenKind = "desc"
	TokTake         TokenKind = "take"
	TokSkip         TokenKind = "skip"
	TokGroupBy      TokenKind = "group_by"
	TokFlatten      TokenKind = "flatten"
	TokWindow       TokenKind = "window"
	TokIn           TokenKind = "in"
	TokTrue         TokenKind = "true"
	TokFalse        TokenKind = "false"
	TokNull         TokenKind = "null"
)

// Token represents a single lexical unit with its exact source span.
type Token struct {
	Kind TokenKind
	Text string
	Span Span
}

var keywords = map[string]TokenKind{
	"connector":      TokConnector,
	"endpoint":       TokEndpoint,
	"type":           TokType,
	"import":         TokImport,
	"from":           TokFrom,
	"fn":             TokFn,
	"flow":           TokFlow,
	"inputs":         TokInputs,
	"fetch":          TokFetch,
	"use":            TokUse,
	"parallel":       TokParallel,
	"let":            TokLet,
	"view":           TokView,
	"rules":          TokRules,
	"return":         TokReturn,
	"output":         TokOutput,
	"commit":         TokCommit,
	"with":           TokWith,
	"when":           TokWhen,
	"on_error":       TokOnError,
	"paginate":       TokPaginate,
	"for_each_batch": TokForEachBatch,
	"transform":      TokTransform,
	"where":          TokWhere,
	"attach":         TokAttach,
	"attach_many":    TokAttachMany,
	"on":             TokOn,
	"as":             TokAs,
	"derive":         TokDerive,
	"select":         TokSelect,
	"omit":           TokOmit,
	"distinct":       TokDistinct,
	"by":             TokBy,
	"sort":           TokSort,
	"asc":            TokAsc,
	"desc":           TokDesc,
	"take":           TokTake,
	"skip":           TokSkip,
	"group_by":       TokGroupBy,
	"flatten":        TokFlatten,
	"window":         TokWindow,
	"in":             TokIn,
	"true":           TokTrue,
	"false":          TokFalse,
	"null":           TokNull,
}

// ReservedNamespaces cannot be shadowed by bare row field references.
var ReservedNamespaces = map[string]bool{
	"input": true,
	"fetch": true,
	"batch": true,
	"row":   true,
}

// LookupKeyword maps an identifier string to its keyword TokenKind or TokIdent.
func LookupKeyword(ident string) TokenKind {
	if kw, ok := keywords[ident]; ok {
		return kw
	}
	return TokIdent
}

// IsIdentLike reports whether a token can be used as a field or attribute name in contextual positions.
func (k TokenKind) IsIdentLike() bool {
	if k == TokIdent {
		return true
	}
	_, isKW := keywords[string(k)]
	return isKW
}
