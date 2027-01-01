package flowlang

import (
	"fmt"
	"strconv"
)

// ParseExpr parses a standalone pure expression without I/O or control-flow statements.
func ParseExpr(filename, src string) (Expr, []Diagnostic) {
	p := newParser(filename, src)
	p.skipSep()
	if p.cur().Kind == TokEOF {
		p.addErr(CodeSyntaxUnexpected, p.cur().Span, "empty expression", "provide a valid expression")
		return nil, p.diags
	}
	expr := p.parseExpr(1)
	p.skipSep()
	if p.cur().Kind != TokEOF {
		p.addErr(CodeSyntaxUnexpected, p.cur().Span, fmt.Sprintf("unexpected token %q after expression", p.cur().Text), "")
	}
	return expr, p.diags
}

func binaryPrec(k TokenKind) int {
	switch k {
	case TokQuestion:
		return 1
	case TokCoalesce:
		return 2
	case TokOr:
		return 3
	case TokAnd:
		return 4
	case TokEq, TokNeq, TokLt, TokLte, TokGt, TokGte, TokIn:
		return 5
	case TokPlus, TokMinus:
		return 6
	case TokStar, TokSlash, TokMod:
		return 7
	default:
		return 0
	}
}

func (p *parser) parseExpr(minPrec int) Expr {
	p.exprDepth++
	defer func() { p.exprDepth-- }()
	if p.exprDepth > maxParseRecursionDepth {
		p.addErr(CodeBudgetExceeded, p.cur().Span, "expression nesting exceeds parser limit", "simplify nested expressions")
		return &LiteralExpr{Val: NullValue(), Span: p.cur().Span}
	}
	left := p.parsePrefix()
	if left == nil {
		return nil
	}
	for {
		tok := p.cur()
		prec := binaryPrec(tok.Kind)
		if prec == 0 || prec < minPrec {
			break
		}
		if tok.Kind == TokQuestion {
			p.advance()
			thenExpr := p.parseExpr(1)
			p.expect(TokColon)
			elseExpr := p.parseExpr(1)
			left = &TernaryExpr{
				Cond: left,
				Then: thenExpr,
				Else: elseExpr,
				Span: MergeSpan(left.GetSpan(), spanOf(elseExpr, tok.Span)),
			}
			continue
		}
		op := p.advance()
		nextMin := prec + 1
		if op.Kind == TokCoalesce {
			nextMin = prec // right-associative ??
		}
		right := p.parseExpr(nextMin)
		left = &BinaryExpr{
			Op:    op.Kind,
			Left:  left,
			Right: right,
			Span:  MergeSpan(left.GetSpan(), spanOf(right, op.Span)),
		}
	}
	return left
}

func (p *parser) parsePrefix() Expr {
	tok := p.cur()
	switch tok.Kind {
	case TokBang, TokMinus:
		p.exprDepth++
		defer func() { p.exprDepth-- }()
		if p.exprDepth > maxParseRecursionDepth {
			p.addErr(CodeBudgetExceeded, tok.Span, "expression nesting exceeds parser limit", "simplify nested unary operators")
			for p.cur().Kind == TokBang || p.cur().Kind == TokMinus {
				p.advance()
			}
			return &LiteralExpr{Val: NullValue(), Span: tok.Span}
		}
		p.advance()
		arg := p.parsePrefix()
		return &UnaryExpr{Op: tok.Kind, Arg: arg, Span: MergeSpan(tok.Span, spanOf(arg, tok.Span))}
	default:
		base := p.parseAtom()
		if base == nil {
			return nil
		}
		return p.parsePostfix(base)
	}
}

func (p *parser) parseAtom() Expr {
	tok := p.cur()
	switch tok.Kind {
	case TokNull:
		p.advance()
		return &LiteralExpr{Val: NullValue(), Span: tok.Span}
	case TokTrue:
		p.advance()
		return &LiteralExpr{Val: BoolValue(true), Span: tok.Span}
	case TokFalse:
		p.advance()
		return &LiteralExpr{Val: BoolValue(false), Span: tok.Span}
	case TokInt:
		p.advance()
		n, err := strconv.ParseInt(tok.Text, 10, 64)
		if err != nil {
			p.addErr(CodeSyntaxUnexpected, tok.Span, fmt.Sprintf("integer literal out of range: %s", tok.Text), "use decimal or string for >64-bit numbers")
			return &LiteralExpr{Val: IntValue(0), Span: tok.Span}
		}
		return &LiteralExpr{Val: IntValue(n), Span: tok.Span}
	case TokDecimal:
		p.advance()
		d, err := ParseDecimal(tok.Text)
		if err != nil {
			p.addErr(CodeSyntaxUnexpected, tok.Span, err.Error(), "")
			return &LiteralExpr{Val: DecimalValue(DecimalFromInt(0)), Span: tok.Span}
		}
		return &LiteralExpr{Val: DecimalValue(d), Span: tok.Span}
	case TokString:
		p.advance()
		return &LiteralExpr{Val: StringValue(tok.Text), Span: tok.Span}
	case TokLParen:
		p.advance()
		p.skipSep()
		inner := p.parseExpr(1)
		p.skipSep()
		p.expect(TokRParen)
		return inner
	case TokLBracket:
		return p.parseListLit()
	case TokLBrace:
		return p.parseObjectLit()
	default:
		if tok.Kind == TokIdent || tok.Kind == TokFetch || tok.Kind == TokUse || tok.Kind == TokFrom || tok.Kind == TokType || tok.Kind == TokOutput || tok.Kind == TokCommit || tok.Kind == TokFlatten || tok.Kind == TokSkip || tok.Kind == TokGroupBy {
			p.advance()
			if p.cur().Kind == TokLParen {
				return p.parseCallArgs(tok)
			}
			return &IdentExpr{Name: tok.Text, Span: tok.Span}
		}
		p.addErr(CodeSyntaxUnexpected, tok.Span, fmt.Sprintf("unexpected token %q in expression", tok.Text), "")
		p.advance()
		return &LiteralExpr{Val: NullValue(), Span: tok.Span}
	}
}

func (p *parser) parsePostfix(base Expr) Expr {
	for {
		switch p.cur().Kind {
		case TokDot, TokOptDot:
			opt := p.cur().Kind == TokOptDot
			p.advance()
			field, ok := p.expectIdentLike()
			if !ok {
				return base
			}
			if !opt && p.cur().Kind == TokLParen {
				isComp := isListCompOp(field.Text) && (p.peekNonNL(1).Kind.IsIdentLike() && p.peekNonNL(2).Kind == TokComma)
				if isComp {
					base = p.parseListComp(base, field)
					continue
				}
				if id, okID := base.(*IdentExpr); okID {
					qualTok := Token{
						Kind: TokIdent,
						Text: id.Name + "." + field.Text,
						Span: MergeSpan(id.Span, field.Span),
					}
					base = p.parseCallArgs(qualTok)
					continue
				}
				if isListCompOp(field.Text) {
					base = p.parseListComp(base, field)
					continue
				}
			}
			base = &MemberExpr{
				Object:   base,
				Field:    field.Text,
				Optional: opt,
				Span:     MergeSpan(base.GetSpan(), field.Span),
			}
		case TokLBracket:
			p.advance()
			idx := p.parseExpr(1)
			endTok, _ := p.expect(TokRBracket)
			base = &IndexExpr{
				Object: base,
				Index:  idx,
				Span:   MergeSpan(base.GetSpan(), endTok.Span),
			}
		default:
			return base
		}
	}
}

func isListCompOp(name string) bool {
	return name == "all" || name == "exists" || name == "filter" || name == "map" || name == "find" || name == "count"
}

func (p *parser) parseListComp(list Expr, opTok Token) Expr {
	p.advance() // '('
	p.skipSep()
	varTok, _ := p.expectIdentLike()
	p.expect(TokComma)
	p.skipSep()
	body := p.parseExpr(1)
	p.skipSep()
	endTok, _ := p.expect(TokRParen)
	return &ListCompExpr{
		List: list,
		Op:   opTok.Text,
		Var:  varTok.Text,
		Body: body,
		Span: MergeSpan(list.GetSpan(), endTok.Span),
	}
}

func (p *parser) parseCallArgs(nameTok Token) Expr {
	p.advance() // '('
	var args []Expr
	p.skipSep()
	for p.cur().Kind != TokRParen && p.cur().Kind != TokEOF {
		args = append(args, p.parseExpr(1))
		p.skipSep()
		if p.cur().Kind == TokComma {
			p.advance()
			p.skipSep()
			continue
		}
		break
	}
	endTok, _ := p.expect(TokRParen)
	span := MergeSpan(nameTok.Span, endTok.Span)
	if nameTok.Text == "has" {
		if len(args) != 1 {
			p.addErr(CodeSyntaxUnexpected, span, "has() expects exactly 1 field selection argument", "example: has(obj.field)")
			return &HasExpr{Span: span}
		}
		return &HasExpr{Target: args[0], Span: span}
	}
	return &CallExpr{Name: nameTok.Text, Args: args, Span: span}
}

func (p *parser) parseListLit() Expr {
	start := p.advance() // '['
	var elems []Expr
	p.skipSep()
	for p.cur().Kind != TokRBracket && p.cur().Kind != TokEOF {
		elems = append(elems, p.parseExpr(1))
		p.skipSep()
		if p.cur().Kind == TokComma {
			p.advance()
			p.skipSep()
			continue
		}
		break
	}
	end, _ := p.expect(TokRBracket)
	return &ListLitExpr{Elems: elems, Span: MergeSpan(start.Span, end.Span)}
}

func (p *parser) parseObjectLit() *ObjectLitExpr {
	start, ok := p.expect(TokLBrace)
	if !ok {
		return &ObjectLitExpr{Span: start.Span}
	}
	var fields []ObjectField
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		var keyTok Token
		if p.cur().Kind == TokString {
			keyTok = p.advance()
		} else {
			var okKey bool
			keyTok, okKey = p.expectIdentLike()
			if !okKey {
				break
			}
		}
		p.expect(TokColon)
		p.skipSep()
		val := p.parseExpr(1)
		fields = append(fields, ObjectField{
			Key:  keyTok.Text,
			Val:  val,
			Span: MergeSpan(keyTok.Span, spanOf(val, keyTok.Span)),
		})
		if p.cur().Kind == TokComma {
			p.advance()
		}
		p.skipSep()
	}
	end, _ := p.expect(TokRBrace)
	return &ObjectLitExpr{Fields: fields, Span: MergeSpan(start.Span, end.Span)}
}
