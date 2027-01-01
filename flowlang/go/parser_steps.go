package flowlang

import "fmt"

func (p *parser) parseParallelDecl(doc string, anns []AnnotationSpec) ParallelDecl {
	start := p.advance() // parallel
	pd := ParallelDecl{Doc: doc, Annotations: anns, Span: start.Span}
	if _, ok := p.expect(TokLBrace); !ok {
		p.syncToFlowStmt()
		return pd
	}
	for {
		before := p.pos
		fDoc, fAnns := p.parseMetaPrefix()
		if p.cur().Kind == TokRBrace || p.cur().Kind == TokEOF {
			break
		}
		switch p.cur().Kind {
		case TokFetch:
			pd.Fetches = append(pd.Fetches, p.parseFetchDecl(fDoc, fAnns))
		case TokOnError:
			p.advance()
			p.expect(TokColon)
			v, _ := p.expectIdentLike()
			pd.OnError = v.Text
		case TokIdent:
			p.parseParallelAttr(&pd)
		default:
			t := p.advance()
			p.addErr(
				CodeSyntaxUnexpected,
				t.Span,
				fmt.Sprintf("unexpected token %q in parallel block", t.Text),
				"expected fetch, concurrency, timeout_ms, or on_error inside parallel { ... }",
			)
			p.syncToLineOrBlockEnd()
		}
		if p.cur().Kind == TokComma {
			p.advance()
		}
		p.skipSep()
		p.ensureProgress(before)
	}
	end, _ := p.expect(TokRBrace)
	pd.Span = MergeSpan(start.Span, end.Span)
	return pd
}

func (p *parser) parseParallelAttr(pd *ParallelDecl) {
	k := p.advance()
	p.expect(TokColon)
	switch k.Text {
	case "concurrency":
		pd.Concurrency = p.parseIntLit()
	case "timeout_ms":
		pd.TimeoutMs = p.parseIntLit()
	case "min_ok":
		pd.MinOK = p.parseIntLit()
	default:
		p.addErr(CodeSyntaxUnexpected, k.Span, fmt.Sprintf("unknown parallel option %q", k.Text), "expected concurrency, timeout_ms, min_ok, or on_error")
		p.parseExpr(1)
	}
}

func (p *parser) parseLetDecl(doc string, anns []AnnotationSpec) LetDecl {
	start := p.advance() // let
	idTok, _ := p.expectIdentLike()
	ld := LetDecl{ID: idTok.Text, Doc: doc, Annotations: anns, Span: MergeSpan(start.Span, idTok.Span)}
	p.skipSep()
	if p.cur().Kind == TokLBrace {
		obj := p.parseObjectLit()
		ld.Fields = obj.Fields
		ld.Span = MergeSpan(start.Span, obj.Span)
		return ld
	}
	if _, ok := p.expect(TokAssign); !ok {
		p.syncToFlowStmt()
		return ld
	}
	p.skipSep()
	expr := p.parseExpr(1)
	ld.Expr = expr
	ld.Span = MergeSpan(start.Span, spanOf(expr, idTok.Span))
	return ld
}

func (p *parser) parseReturnStep() ReturnStep {
	start := p.advance() // return
	if _, ok := p.expect(TokWhen); !ok {
		p.syncToFlowStmt()
		return ReturnStep{Span: start.Span}
	}
	cond := p.parseExpr(1)
	p.skipSep()
	var val Expr
	if p.cur().Kind == TokLBrace {
		val = p.parseObjectLit()
	} else {
		if p.cur().Kind == TokColon {
			p.advance()
			p.skipSep()
		}
		val = p.parseExpr(1)
	}
	return ReturnStep{
		When:  cond,
		Value: val,
		Span:  MergeSpan(start.Span, spanOf(val, spanOf(cond, start.Span))),
	}
}

func (p *parser) parseUseDecl(doc string, anns []AnnotationSpec) UseDecl {
	start := p.advance() // use
	idTok, _ := p.expectIdentLike()
	ud := UseDecl{ID: idTok.Text, Doc: doc, Annotations: anns, Span: MergeSpan(start.Span, idTok.Span)}
	if _, ok := p.expect(TokAssign); !ok {
		p.syncToFlowStmt()
		return ud
	}
	ud.SubflowRef, _ = p.parseQualifiedIdent()
	if _, ok := p.expect(TokLBrace); !ok {
		p.syncToFlowStmt()
		return ud
	}
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		before := p.pos
		switch p.cur().Kind {
		case TokWith:
			p.advance()
			if p.cur().Kind == TokColon {
				p.advance()
			}
			ud.With = p.parseObjectLit()
		case TokWhen:
			p.advance()
			p.expect(TokColon)
			ud.When = p.parseExpr(1)
		default:
			t := p.advance()
			p.addErr(CodeSyntaxUnexpected, t.Span, fmt.Sprintf("unexpected attribute %q in use block", t.Text), "expected with or when")
			p.syncToLineOrBlockEnd()
		}
		if p.cur().Kind == TokComma {
			p.advance()
		}
		p.skipSep()
		p.ensureProgress(before)
	}
	end, _ := p.expect(TokRBrace)
	ud.Span = MergeSpan(start.Span, end.Span)
	return ud
}
