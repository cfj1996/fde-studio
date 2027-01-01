package flowlang

import "fmt"

// ParseFlow parses a .flow declarative orchestration file into a FlowFile AST.
func ParseFlow(filename, src string) (*FlowFile, []Diagnostic) {
	p := newParser(filename, src)
	ff := &FlowFile{File: filename}
	for {
		doc, anns := p.parseMetaPrefix()
		if p.cur().Kind == TokEOF {
			break
		}
		switch p.cur().Kind {
		case TokImport:
			ff.Imports = append(ff.Imports, p.parseImportDecl())
		case TokType:
			ff.Types = append(ff.Types, p.parseTypeDecl(doc, anns))
		case TokFn:
			ff.Functions = append(ff.Functions, p.parseFnDecl(doc, anns))
		case TokFlow:
			if ff.Flow != nil {
				p.addErr(CodeSyntaxUnexpected, p.cur().Span, "multiple flow declarations in one file are not supported in v1", "define one flow per .flow file")
			}
			fl := p.parseFlowDecl(doc, anns)
			ff.Flow = &fl
		default:
			t := p.advance()
			p.addErr(CodeSyntaxUnexpected, t.Span, fmt.Sprintf("unexpected top-level token %q in .flow file", t.Text), "expected import, type, fn, or flow")
			p.syncToTopFlow()
		}
	}
	return ff, p.diags
}

func (p *parser) parseImportDecl() ImportDecl {
	start := p.advance() // import
	aliasTok, _ := p.expectIdentLike()
	p.expect(TokFrom)
	pathTok, _ := p.expect(TokString)
	return ImportDecl{
		Alias: aliasTok.Text,
		Path:  pathTok.Text,
		Span:  MergeSpan(start.Span, pathTok.Span),
	}
}

func (p *parser) parseFnDecl(doc string, anns []AnnotationSpec) FnDecl {
	start := p.advance() // fn
	nameTok, _ := p.expectIdentLike()
	p.expect(TokLParen)
	var params []ParamDecl
	p.skipSep()
	for p.cur().Kind != TokRParen && p.cur().Kind != TokEOF {
		pName, _ := p.expectIdentLike()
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
		params = append(params, ParamDecl{Name: pName.Text, Optional: opt || tr.Nullable, Type: tr, Span: MergeSpan(pName.Span, tr.Span)})
		p.skipSep()
		if p.cur().Kind == TokComma {
			p.advance()
			p.skipSep()
			continue
		}
		break
	}
	p.expect(TokRParen)
	p.expect(TokArrow)
	retType := p.parseTypeRef()
	p.expect(TokAssign)
	p.skipSep()
	body := p.parseExpr(1)
	return FnDecl{
		Name:        nameTok.Text,
		Params:      params,
		ReturnType:  retType,
		Body:        body,
		Doc:         doc,
		Annotations: anns,
		Span:        MergeSpan(start.Span, spanOf(body, retType.Span)),
	}
}

func (p *parser) parseFlowDecl(doc string, anns []AnnotationSpec) FlowDecl {
	start := p.advance() // flow
	nameTok, _ := p.expectIdentLike()
	fl := FlowDecl{Name: nameTok.Text, Doc: doc, Annotations: anns, Span: MergeSpan(start.Span, nameTok.Span)}
	if _, ok := p.expect(TokLBrace); !ok {
		p.syncToTopFlow()
		return fl
	}
	for {
		sDoc, sAnns := p.parseMetaPrefix()
		if p.cur().Kind == TokRBrace || p.cur().Kind == TokEOF {
			break
		}
		switch p.cur().Kind {
		case TokInputs:
			p.advance()
			fl.Inputs = append(fl.Inputs, p.parseFieldBlock()...)
		case TokFetch:
			fd := p.parseFetchDecl(sDoc, sAnns)
			fl.Fetches = append(fl.Fetches, fd)
			fdCopy := fd
			fl.Steps = append(fl.Steps, FlowStep{Kind: "fetch", Fetch: &fdCopy})
		case TokUse:
			ud := p.parseUseDecl(sDoc, sAnns)
			udCopy := ud
			fl.Steps = append(fl.Steps, FlowStep{Kind: "use", Use: &udCopy})
		case TokParallel:
			pd := p.parseParallelDecl(sDoc, sAnns)
			fl.Fetches = append(fl.Fetches, pd.Fetches...)
			pdCopy := pd
			fl.Steps = append(fl.Steps, FlowStep{Kind: "parallel", Parallel: &pdCopy})
		case TokLet:
			ld := p.parseLetDecl(sDoc, sAnns)
			ldCopy := ld
			fl.Steps = append(fl.Steps, FlowStep{Kind: "let", Let: &ldCopy})
		case TokView:
			vd := p.parseViewDecl(sDoc, sAnns)
			fl.Views = append(fl.Views, vd)
			vdCopy := vd
			fl.Steps = append(fl.Steps, FlowStep{Kind: "view", View: &vdCopy})
		case TokRules:
			rs := p.parseRulesBlock()
			fl.Rules = append(fl.Rules, rs...)
			fl.Steps = append(fl.Steps, FlowStep{Kind: "rules", Rules: rs})
		case TokReturn:
			ret := p.parseReturnStep()
			retCopy := ret
			fl.Steps = append(fl.Steps, FlowStep{Kind: "return", Return: &retCopy})
		case TokOutput:
			out := p.parseOutputDecl()
			fl.Output = &out
		case TokCommit:
			c := p.parseCommitDecl(sDoc, sAnns)
			if fl.Commit != nil {
				p.addErr(CodeBudgetExceeded, c.Span, "multiple commit blocks in one flow are not allowed in v1", "use a single top-level commit block")
			}
			fl.Commit = &c
		default:
			t := p.advance()
			p.addErr(CodeSyntaxUnexpected, t.Span, fmt.Sprintf("unexpected token %q in flow block", t.Text), "expected inputs, fetch, use, parallel, let, view, rules, return, output, or commit")
			p.syncToFlowStmt()
		}
	}
	end, _ := p.expect(TokRBrace)
	fl.Span = MergeSpan(start.Span, end.Span)
	return fl
}

func (p *parser) parseFetchDecl(doc string, anns []AnnotationSpec) FetchDecl {
	start := p.advance() // fetch
	idTok, _ := p.expectIdentLike()
	fd := FetchDecl{ID: idTok.Text, Doc: doc, Annotations: anns, Span: MergeSpan(start.Span, idTok.Span)}
	if _, ok := p.expect(TokAssign); !ok {
		p.syncToFlowStmt()
		return fd
	}
	fd.EndpointID, _ = p.parseQualifiedIdent()
	if _, ok := p.expect(TokLBrace); !ok {
		p.syncToFlowStmt()
		return fd
	}
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		switch p.cur().Kind {
		case TokWith:
			p.advance()
			if p.cur().Kind == TokColon {
				p.advance()
			}
			fd.With = p.parseObjectLit()
		case TokWhen:
			p.advance()
			p.expect(TokColon)
			fd.When = p.parseExpr(1)
		case TokOnError:
			p.advance()
			p.expect(TokColon)
			v, _ := p.expectIdentLike()
			fd.OnError = v.Text
		case TokPaginate:
			pg := p.parsePaginateDecl()
			fd.Paginate = &pg
		case TokForEachBatch:
			fb := p.parseForEachBatchDecl()
			fd.ForEachBatch = &fb
		case TokTransform:
			p.advance()
			fd.Transform = p.parseClauseBlock()
		case TokIdent:
			if p.cur().Text == "timeout_ms" {
				p.advance()
				p.expect(TokColon)
				fd.TimeoutMs = p.parseIntLit()
			} else {
				t := p.advance()
				p.addErr(CodeSyntaxUnexpected, t.Span, fmt.Sprintf("unexpected attribute %q in fetch block", t.Text), "expected with, when, timeout_ms, on_error, paginate, for_each_batch, or transform")
				p.syncToLineOrBlockEnd()
			}
		default:
			t := p.advance()
			p.addErr(CodeSyntaxUnexpected, t.Span, fmt.Sprintf("unexpected attribute %q in fetch block", t.Text), "")
			p.syncToLineOrBlockEnd()
		}
		if p.cur().Kind == TokComma {
			p.advance()
		}
		p.skipSep()
	}
	end, _ := p.expect(TokRBrace)
	fd.Span = MergeSpan(start.Span, end.Span)
	return fd
}

func (p *parser) parsePaginateDecl() PaginateDecl {
	start := p.advance() // paginate
	p.expect(TokLBrace)
	pg := PaginateDecl{}
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		before := p.pos
		k, ok := p.expectIdentLike()
		if !ok {
			p.ensureProgress(before)
			continue
		}
		p.expect(TokColon)
		if k.Text == "max_pages" {
			pg.MaxPages = p.parseIntLit()
		} else {
			p.addErr(CodeSyntaxUnexpected, k.Span, fmt.Sprintf("unknown paginate attribute %q", k.Text), "expected max_pages")
			p.parseExpr(1)
		}
		if p.cur().Kind == TokComma {
			p.advance()
		}
		p.skipSep()
		p.ensureProgress(before)
	}
	end, _ := p.expect(TokRBrace)
	pg.Span = MergeSpan(start.Span, end.Span)
	return pg
}

func (p *parser) parseForEachBatchDecl() ForEachBatchDecl {
	start := p.advance() // for_each_batch
	p.expect(TokLBrace)
	fb := ForEachBatchDecl{Concurrency: 1, OnOverflow: "error"}
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		before := p.pos
		k, ok := p.expectIdentLike()
		if !ok {
			p.ensureProgress(before)
			continue
		}
		p.expect(TokColon)
		switch k.Text {
		case "from":
			v, _ := p.expectIdentLike()
			fb.From = v.Text
		case "pick":
			path, _ := p.parseFieldPath()
			fb.Pick = path
		case "distinct":
			fb.Distinct = p.parseBoolLit()
			fb.HasDistinct = true
		case "batch_size":
			fb.BatchSize = p.parseIntLit()
		case "max_batches":
			fb.MaxBatches = p.parseIntLit()
		case "concurrency":
			fb.Concurrency = p.parseIntLit()
		case "on_overflow":
			v, _ := p.expectIdentLike()
			fb.OnOverflow = v.Text
		default:
			p.addErr(CodeSyntaxUnexpected, k.Span, fmt.Sprintf("unknown for_each_batch attribute %q", k.Text), "")
			p.parseExpr(1)
		}
		if p.cur().Kind == TokComma {
			p.advance()
		}
		p.skipSep()
		p.ensureProgress(before)
	}
	end, _ := p.expect(TokRBrace)
	fb.Span = MergeSpan(start.Span, end.Span)
	return fb
}

func (p *parser) parseViewDecl(doc string, anns []AnnotationSpec) ViewDecl {
	start := p.advance() // view
	idTok, _ := p.expectIdentLike()
	p.expect(TokAssign)
	srcTok, _ := p.expectIdentLike()
	clauses := p.parseClauseBlock()
	return ViewDecl{
		ID:          idTok.Text,
		Source:      srcTok.Text,
		Clauses:     clauses,
		Doc:         doc,
		Annotations: anns,
		Span:        MergeSpan(start.Span, srcTok.Span),
	}
}

func (p *parser) parseRulesBlock() []RuleDecl {
	p.advance() // rules
	p.expect(TokLBrace)
	var rules []RuleDecl
	for {
		before := p.pos
		rDoc, rAnns := p.parseMetaPrefix()
		if p.cur().Kind == TokRBrace || p.cur().Kind == TokEOF {
			break
		}
		idTok, ok := p.expectIdentLike()
		if !ok {
			p.ensureProgress(before)
			continue
		}
		p.expect(TokColon)
		p.expect(TokLBrace)
		rd := RuleDecl{ID: idTok.Text, Doc: rDoc, Annotations: rAnns}
		p.skipSep()
		for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
			innerBefore := p.pos
			k, okK := p.expectIdentLike()
			if !okK {
				p.ensureProgress(innerBefore)
				continue
			}
			p.expect(TokColon)
			switch k.Text {
			case "check":
				rd.Check = p.parseExpr(1)
			case "message":
				rd.Message = p.parseExpr(1)
			default:
				p.addErr(CodeSyntaxUnexpected, k.Span, fmt.Sprintf("unknown rule attribute %q", k.Text), "expected check or message")
				p.parseExpr(1)
			}
			if p.cur().Kind == TokComma {
				p.advance()
			}
			p.skipSep()
			p.ensureProgress(innerBefore)
		}
		end, _ := p.expect(TokRBrace)
		rd.Span = MergeSpan(idTok.Span, end.Span)
		rules = append(rules, rd)
		p.ensureProgress(before)
	}
	p.expect(TokRBrace)
	return rules
}

func (p *parser) parseOutputDecl() OutputDecl {
	start := p.advance() // output
	p.skipSep()
	if p.cur().Kind == TokLBrace {
		obj := p.parseObjectLit()
		return OutputDecl{Object: obj, Span: MergeSpan(start.Span, obj.Span)}
	}
	srcTok, _ := p.expectIdentLike()
	clauses := p.parseClauseBlock()
	return OutputDecl{Source: srcTok.Text, Clauses: clauses, Span: MergeSpan(start.Span, srcTok.Span)}
}

func (p *parser) parseCommitDecl(doc string, anns []AnnotationSpec) CommitDecl {
	start := p.advance() // commit
	p.expect(TokLBrace)
	cd := CommitDecl{Doc: doc, Annotations: anns}
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		before := p.pos
		k, ok := p.expectIdentLike()
		if !ok {
			p.ensureProgress(before)
			continue
		}
		switch k.Text {
		case "call":
			p.expect(TokColon)
			cd.EndpointID, _ = p.parseQualifiedIdent()
		case "with":
			if p.cur().Kind == TokColon {
				p.advance()
			}
			cd.With = p.parseObjectLit()
		case "when":
			p.expect(TokColon)
			cd.When = p.parseExpr(1)
		default:
			p.addErr(CodeSyntaxUnexpected, k.Span, fmt.Sprintf("unknown commit attribute %q", k.Text), "expected call, with, or when")
			if p.cur().Kind == TokColon {
				p.advance()
				p.parseExpr(1)
			}
		}
		if p.cur().Kind == TokComma {
			p.advance()
		}
		p.skipSep()
		p.ensureProgress(before)
	}
	end, _ := p.expect(TokRBrace)
	cd.Span = MergeSpan(start.Span, end.Span)
	return cd
}
