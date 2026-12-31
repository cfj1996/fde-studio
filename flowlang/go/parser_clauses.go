package flowlang

import (
	"fmt"
	"strconv"
)

func (p *parser) parseClauseBlock() []Clause {
	p.expect(TokLBrace)
	var clauses []Clause
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		before := p.pos
		clauses = append(clauses, p.parseClause())
		p.skipSep()
		p.ensureProgress(before)
	}
	p.expect(TokRBrace)
	return clauses
}

func (p *parser) parseClause() Clause {
	tok := p.cur()
	switch tok.Kind {
	case TokWhere:
		p.advance()
		cond := p.parseExpr(1)
		return &WhereClause{Cond: cond, Span: MergeSpan(tok.Span, spanOf(cond, tok.Span))}
	case TokAttach, TokAttachMany:
		many := tok.Kind == TokAttachMany
		p.advance()
		target, _ := p.expectIdentLike()
		p.expect(TokOn)
		leftKey, _ := p.parseFieldPath()
		p.expect(TokEq)
		rightKey, _ := p.parseFieldPath()
		p.expect(TokAs)
		alias, _ := p.expectIdentLike()
		return &AttachClause{Many: many, Target: target.Text, LeftKey: leftKey, RightKey: rightKey, Alias: alias.Text, Span: MergeSpan(tok.Span, alias.Span)}
	case TokDerive:
		p.advance()
		obj := p.parseObjectLit()
		return &DeriveClause{Fields: obj, Span: MergeSpan(tok.Span, obj.Span)}
	case TokSelect:
		p.advance()
		obj := p.parseObjectLit()
		return &SelectClause{Fields: obj, Span: MergeSpan(tok.Span, obj.Span)}
	case TokOmit:
		return p.parseOmitClause()
	case TokDistinct:
		p.advance()
		var by []string
		end := tok.Span
		if p.cur().Kind == TokBy {
			p.advance()
			by, end = p.parseFieldPath()
		}
		return &DistinctClause{ByPath: by, Span: MergeSpan(tok.Span, end)}
	case TokSort:
		return p.parseSortClause()
	case TokTake:
		p.advance()
		cnt := p.parseExpr(1)
		return &TakeClause{Count: cnt, Span: MergeSpan(tok.Span, spanOf(cnt, tok.Span))}
	case TokSkip:
		p.advance()
		cnt := p.parseExpr(1)
		return &SkipClause{Count: cnt, Span: MergeSpan(tok.Span, spanOf(cnt, tok.Span))}
	case TokGroupBy:
		p.advance()
		firstKey, _ := p.parseFieldPath()
		keys := [][]string{firstKey}
		for p.cur().Kind == TokComma {
			p.advance()
			nextKey, _ := p.parseFieldPath()
			if len(nextKey) > 0 {
				keys = append(keys, nextKey)
			}
		}
		obj := p.parseObjectLit()
		gc := &GroupByClause{KeyPath: firstKey, Fields: obj, Span: MergeSpan(tok.Span, obj.Span)}
		if len(keys) > 1 {
			gc.Keys = keys
		}
		return gc
	case TokFlatten:
		p.advance()
		fieldPath, _ := p.parseFieldPath()
		p.expect(TokAs)
		alias, _ := p.expectIdentLike()
		return &FlattenClause{FieldPath: fieldPath, Alias: alias.Text, Span: MergeSpan(tok.Span, alias.Span)}
	case TokWindow:
		p.advance()
		obj := p.parseObjectLit()
		return &WindowClause{Fields: obj, Span: MergeSpan(tok.Span, obj.Span)}
	default:
		p.advance()
		p.addErr(CodeSyntaxUnexpected, tok.Span, fmt.Sprintf("unknown transform clause %q", tok.Text), "expected where, attach, attach_many, derive, select, omit, distinct, sort, take, skip, group_by, flatten, or window")
		return &WhereClause{Cond: &LiteralExpr{Val: BoolValue(true), Span: tok.Span}, Span: tok.Span}
	}
}

func (p *parser) parseOmitClause() *OmitClause {
	start := p.advance() // omit
	p.expect(TokLBracket)
	var paths [][]string
	p.skipSep()
	for p.cur().Kind != TokRBracket && p.cur().Kind != TokEOF {
		before := p.pos
		fp, _ := p.parseFieldPath()
		if len(fp) > 0 {
			paths = append(paths, fp)
		}
		p.skipSep()
		if p.cur().Kind == TokComma {
			p.advance()
			p.skipSep()
			continue
		}
		p.ensureProgress(before)
		break
	}
	end, _ := p.expect(TokRBracket)
	return &OmitClause{Paths: paths, Span: MergeSpan(start.Span, end.Span)}
}

func (p *parser) parseSortClause() *SortClause {
	start := p.advance() // sort
	var items []SortItem
	end := start.Span
	for {
		expr := p.parseExpr(1)
		desc := false
		itemEnd := spanOf(expr, start.Span)
		if p.cur().Kind == TokAsc {
			itemEnd = p.advance().Span
		} else if p.cur().Kind == TokDesc {
			desc = true
			itemEnd = p.advance().Span
		}
		items = append(items, SortItem{Expr: expr, Desc: desc, Span: MergeSpan(spanOf(expr, start.Span), itemEnd)})
		end = itemEnd
		if p.cur().Kind == TokComma {
			p.advance()
			continue
		}
		break
	}
	return &SortClause{Items: items, Span: MergeSpan(start.Span, end)}
}

func (p *parser) parseIntLit() int {
	tok, ok := p.expect(TokInt)
	if !ok {
		return 0
	}
	n, _ := strconv.Atoi(tok.Text)
	return n
}

func (p *parser) parseBoolLit() bool {
	p.skipSep()
	if p.cur().Kind == TokTrue {
		p.advance()
		return true
	}
	if p.cur().Kind == TokFalse {
		p.advance()
		return false
	}
	t := p.cur()
	p.addErr(CodeSyntaxUnexpected, t.Span, fmt.Sprintf("expected boolean literal, got %q", t.Text), "")
	return false
}
