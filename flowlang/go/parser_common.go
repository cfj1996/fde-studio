package flowlang

import (
	"fmt"
	"strconv"
	"strings"
)

type parser struct {
	tokens    []Token
	pos       int
	diags     []Diagnostic
	exprDepth int
}

const maxParseRecursionDepth = 128

func newParser(filename, src string) *parser {
	toks, diags := tokenize(filename, src)
	return &parser{tokens: toks, diags: diags}
}

func (p *parser) cur() Token {
	if p.pos >= len(p.tokens) {
		return p.tokens[len(p.tokens)-1]
	}
	return p.tokens[p.pos]
}

func (p *parser) peekNonNL(skip int) Token {
	idx := p.pos
	for idx < len(p.tokens) {
		if p.tokens[idx].Kind == TokNewline || p.tokens[idx].Kind == TokSemi {
			idx++
			continue
		}
		if skip == 0 {
			return p.tokens[idx]
		}
		skip--
		idx++
	}
	return p.tokens[len(p.tokens)-1]
}

func (p *parser) advance() Token {
	t := p.cur()
	if p.pos < len(p.tokens)-1 {
		p.pos++
	}
	return t
}

func (p *parser) skipSep() {
	for p.cur().Kind == TokNewline || p.cur().Kind == TokSemi {
		p.advance()
	}
}

func (p *parser) expect(kind TokenKind) (Token, bool) {
	p.skipSep()
	if p.cur().Kind == kind {
		return p.advance(), true
	}
	t := p.cur()
	p.addErr(CodeSyntaxUnexpected, t.Span, fmt.Sprintf("expected %q, got %q", kind, t.Text), "")
	return t, false
}

func (p *parser) expectIdentLike() (Token, bool) {
	p.skipSep()
	if p.cur().Kind.IsIdentLike() {
		return p.advance(), true
	}
	t := p.cur()
	p.addErr(CodeSyntaxUnexpected, t.Span, fmt.Sprintf("expected identifier, got %q", t.Text), "")
	return t, false
}

func (p *parser) addErr(code string, span Span, msg, help string) {
	p.diags = append(p.diags, newErrorDiag(code, span, msg, help))
}

func (p *parser) parseMetaPrefix() (string, []AnnotationSpec) {
	var docs []string
	var anns []AnnotationSpec
	for {
		p.skipSep()
		switch p.cur().Kind {
		case TokDocComment:
			docs = append(docs, p.advance().Text)
		case TokAt:
			anns = append(anns, p.parseAnnotation())
		default:
			return strings.Join(docs, "\n"), anns
		}
	}
}

func (p *parser) parseTrailingAnnotations() []AnnotationSpec {
	var anns []AnnotationSpec
	for p.cur().Kind == TokAt {
		anns = append(anns, p.parseAnnotation())
	}
	return anns
}

func (p *parser) parseAnnotation() AnnotationSpec {
	atTok := p.advance() // '@'
	nameTok, _ := p.expectIdentLike()
	ann := AnnotationSpec{Name: nameTok.Text, Span: MergeSpan(atTok.Span, nameTok.Span)}
	if p.cur().Kind != TokLParen {
		return ann
	}
	p.advance() // '('
	ann.Args = make(map[string]Value)
	p.skipSep()
	for p.cur().Kind != TokRParen && p.cur().Kind != TokEOF {
		if p.cur().Kind.IsIdentLike() && p.peekNonNL(1).Kind == TokColon {
			k := p.advance().Text
			p.advance() // ':'
			ann.Args[k] = p.parseAnnLiteral()
		} else {
			ann.Pos = append(ann.Pos, p.parseAnnLiteral())
		}
		p.skipSep()
		if p.cur().Kind == TokComma {
			p.advance()
			p.skipSep()
			continue
		}
		break
	}
	endTok, _ := p.expect(TokRParen)
	ann.Span = MergeSpan(atTok.Span, endTok.Span)
	return ann
}

func (p *parser) parseAnnLiteral() Value {
	neg := false
	if p.cur().Kind == TokMinus {
		neg = true
		p.advance()
	}
	tok := p.cur()
	switch tok.Kind {
	case TokString:
		p.advance()
		return StringValue(tok.Text)
	case TokInt:
		p.advance()
		n, _ := strconv.ParseInt(tok.Text, 10, 64)
		if neg {
			n = -n
		}
		return IntValue(n)
	case TokDecimal:
		p.advance()
		d, _ := ParseDecimal(tok.Text)
		if neg {
			d = d.Neg()
		}
		return DecimalValue(d)
	case TokTrue:
		p.advance()
		return BoolValue(true)
	case TokFalse:
		p.advance()
		return BoolValue(false)
	case TokNull:
		p.advance()
		return NullValue()
	default:
		p.addErr(CodeSyntaxUnexpected, tok.Span, fmt.Sprintf("expected literal in annotation, got %q", tok.Text), "")
		p.advance()
		return NullValue()
	}
}

func (p *parser) parseQualifiedIdent() (string, Span) {
	first, ok := p.expectIdentLike()
	if !ok {
		return "", first.Span
	}
	parts := []string{first.Text}
	span := first.Span
	for p.cur().Kind == TokDot {
		p.advance()
		seg, okSeg := p.expectIdentLike()
		if !okSeg {
			break
		}
		parts = append(parts, seg.Text)
		span = MergeSpan(span, seg.Span)
	}
	return strings.Join(parts, "."), span
}

func (p *parser) parseFieldPath() ([]string, Span) {
	first, ok := p.expectIdentLike()
	if !ok {
		return nil, first.Span
	}
	parts := []string{first.Text}
	span := first.Span
	for p.cur().Kind == TokDot {
		p.advance()
		seg, okSeg := p.expectIdentLike()
		if !okSeg {
			break
		}
		parts = append(parts, seg.Text)
		span = MergeSpan(span, seg.Span)
	}
	return parts, span
}

func (p *parser) parseTypeRef() TypeRef {
	p.exprDepth++
	defer func() { p.exprDepth-- }()
	if p.exprDepth > maxParseRecursionDepth {
		tok := p.cur()
		p.addErr(CodeBudgetExceeded, tok.Span, "type nesting exceeds parser limit", "simplify nested type definitions")
		p.skipTypeOverflow()
		return TypeRef{Kind: "named", Name: "any", Span: tok.Span}
	}
	p.skipSep()
	tok := p.cur()
	var tr TypeRef
	if tok.Kind == TokLBrace {
		tr = p.parseInlineObjectTypeRef()
	} else {
		name, span := p.parseQualifiedIdent()
		tr = TypeRef{Kind: "named", Name: name, Span: span}
		if name == "list" && p.cur().Kind == TokLt {
			p.advance()
			elem := p.parseTypeRef()
			endTok, _ := p.expect(TokGt)
			tr = TypeRef{Kind: "list", Elem: &elem, Span: MergeSpan(span, endTok.Span)}
		} else if name == "map" && p.cur().Kind == TokLt {
			p.advance()
			keyRef := p.parseTypeRef()
			if keyRef.Name != "string" {
				p.addErr(CodeTypeMismatch, keyRef.Span, "map key type must be string", "use map<string, T>")
			}
			p.expect(TokComma)
			valRef := p.parseTypeRef()
			endTok, _ := p.expect(TokGt)
			tr = TypeRef{Kind: "map", Elem: &valRef, Span: MergeSpan(span, endTok.Span)}
		}
	}
	if p.cur().Kind == TokQuestion {
		q := p.advance()
		tr.Nullable = true
		tr.Span = MergeSpan(tr.Span, q.Span)
	}
	return tr
}

func (p *parser) skipTypeOverflow() {
	angleDepth := 0
	braceDepth := 0
	for p.cur().Kind != TokEOF {
		k := p.cur().Kind
		if k == TokLt {
			angleDepth++
			p.advance()
			continue
		}
		if k == TokLBrace {
			braceDepth++
			p.advance()
			continue
		}
		if k == TokGt {
			if angleDepth == 0 {
				return
			}
			angleDepth--
			p.advance()
			continue
		}
		if k == TokRBrace {
			if braceDepth == 0 {
				return
			}
			braceDepth--
			p.advance()
			continue
		}
		if angleDepth == 0 && braceDepth == 0 && (k == TokNewline || k == TokSemi || k == TokComma) {
			return
		}
		p.advance()
	}
}

func (p *parser) ensureProgress(startPos int) {
	if p.pos == startPos && p.cur().Kind != TokEOF {
		p.advance()
	}
}

func (p *parser) parseInlineObjectTypeRef() TypeRef {
	p.exprDepth++
	defer func() { p.exprDepth-- }()
	if p.exprDepth > maxParseRecursionDepth {
		tok := p.cur()
		p.addErr(CodeBudgetExceeded, tok.Span, "inline object type nesting exceeds parser limit", "simplify nested object types")
		p.skipTypeOverflow()
		return TypeRef{Kind: "object", Span: tok.Span}
	}
	start := p.advance() // '{'
	var fields []FieldDecl
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		before := p.pos
		fields = append(fields, p.parseFieldDecl())
		if p.cur().Kind == TokComma {
			p.advance()
		}
		p.skipSep()
		p.ensureProgress(before)
	}
	end, _ := p.expect(TokRBrace)
	return TypeRef{Kind: "object", Fields: fields, Span: MergeSpan(start.Span, end.Span)}
}

func (p *parser) parseFieldDecl() FieldDecl {
	doc, preAnns := p.parseMetaPrefix()
	nameTok, ok := p.expectIdentLike()
	if !ok {
		if p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
			p.advance()
		}
		return FieldDecl{Name: nameTok.Text, Doc: doc, Annotations: preAnns, Span: nameTok.Span}
	}
	opt := false
	if p.cur().Kind == TokQuestion {
		opt = true
		p.advance()
	}
	p.expect(TokColon)
	tr := p.parseTypeRef()
	if opt {
		tr.Nullable = true
	}
	var def Expr
	endSpan := tr.Span
	if p.cur().Kind == TokAssign {
		p.advance()
		def = p.parseExpr(1)
		endSpan = spanOf(def, endSpan)
	}
	postAnns := p.parseTrailingAnnotations()
	if len(postAnns) > 0 {
		endSpan = postAnns[len(postAnns)-1].Span
	}
	anns := append(preAnns, postAnns...)
	return FieldDecl{
		Name:        nameTok.Text,
		Optional:    opt || tr.Nullable,
		Type:        tr,
		Default:     def,
		Doc:         doc,
		Annotations: anns,
		Span:        MergeSpan(nameTok.Span, endSpan),
	}
}

func spanOf(e Expr, fallback Span) Span {
	if e == nil {
		return fallback
	}
	return e.GetSpan()
}

func isFlowStmtSyncKeyword(k TokenKind) bool {
	switch k {
	case TokInputs, TokFetch, TokUse, TokParallel, TokLet, TokView, TokRules,
		TokReturn, TokOutput, TokCommit, TokEndpoint, TokType, TokFlow, TokFn:
		return true
	default:
		return false
	}
}

func (p *parser) syncToTopAPI() {
	for p.cur().Kind != TokEOF {
		switch p.cur().Kind {
		case TokSemi, TokRBrace:
			p.advance()
			return
		case TokImport, TokConnector, TokType, TokEndpoint, TokDocComment, TokAt:
			return
		default:
			p.advance()
		}
	}
}

func (p *parser) syncToTopFlow() {
	for p.cur().Kind != TokEOF {
		switch p.cur().Kind {
		case TokSemi, TokRBrace:
			p.advance()
			return
		case TokImport, TokType, TokFn, TokFlow, TokDocComment, TokAt:
			return
		default:
			p.advance()
		}
	}
}

func (p *parser) syncToFlowStmt() {
	for p.cur().Kind != TokEOF {
		k := p.cur().Kind
		if k == TokSemi {
			p.advance()
			return
		}
		if k == TokRBrace || k == TokDocComment || k == TokAt || isFlowStmtSyncKeyword(k) {
			return
		}
		p.advance()
	}
}

func (p *parser) syncToLineOrBlockEnd() {
	for p.cur().Kind != TokEOF {
		k := p.cur().Kind
		if k == TokNewline || k == TokSemi {
			p.advance()
			return
		}
		if k == TokRBrace || isFlowStmtSyncKeyword(k) {
			return
		}
		p.advance()
	}
}

