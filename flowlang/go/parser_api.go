package flowlang

import "fmt"

// ParseAPIFile parses a .api declarative interface contract file into an APIFile AST.
func ParseAPIFile(filename, src string) (*APIFile, []Diagnostic) {
	return ParseAPI(filename, src)
}

// ParseAPI parses a .api declarative interface contract file into an APIFile AST.
func ParseAPI(filename, src string) (*APIFile, []Diagnostic) {
	p := newParser(filename, src)
	af := &APIFile{File: filename}
	for {
		doc, anns := p.parseMetaPrefix()
		if p.cur().Kind == TokEOF {
			break
		}
		switch p.cur().Kind {
		case TokImport:
			af.Imports = append(af.Imports, p.parseImportDecl())
		case TokConnector:
			af.Connectors = append(af.Connectors, p.parseConnectorDecl(doc, anns))
		case TokType:
			af.Types = append(af.Types, p.parseTypeDecl(doc, anns))
		case TokEndpoint:
			af.Endpoints = append(af.Endpoints, p.parseEndpointDecl(doc, anns))
		default:
			t := p.advance()
			p.addErr(CodeSyntaxUnexpected, t.Span, fmt.Sprintf("unexpected top-level token %q in .api file", t.Text), "expected import, connector, type, or endpoint")
			p.syncToTopAPI()
		}
	}
	return af, p.diags
}

func (p *parser) parseConnectorDecl(doc string, anns []AnnotationSpec) ConnectorDecl {
	start := p.advance() // connector
	nameTok, _ := p.expectIdentLike()
	cd := ConnectorDecl{
		Name:        nameTok.Text,
		Envelope:    make(map[string]Expr),
		Doc:         doc,
		Annotations: anns,
		Span:        MergeSpan(start.Span, nameTok.Span),
	}
	if _, ok := p.expect(TokLBrace); !ok {
		p.syncToTopAPI()
		return cd
	}
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		if p.cur().Kind == TokEndpoint || (p.cur().Kind == TokType && p.peekNonNL(1).Kind != TokColon) {
			break
		}
		kTok, ok := p.expectIdentLike()
		if !ok {
			p.syncToLineOrBlockEnd()
			continue
		}
		switch kTok.Text {
		case "protocol":
			if _, okC := p.expect(TokColon); !okC {
				p.syncToLineOrBlockEnd()
			} else if vTok, okV := p.expectIdentLike(); okV {
				cd.Protocol = vTok.Text
			} else {
				p.syncToLineOrBlockEnd()
			}
		case "envelope":
			cd.Envelope = p.parseKeyExprBlock()
		case "pagination":
			pgName, _ := p.expectIdentLike()
			attrs := p.parseKeyExprBlock()
			cd.Paginations = append(cd.Paginations, PaginationDecl{
				Name:  pgName.Text,
				Attrs: attrs,
				Span:  MergeSpan(kTok.Span, pgName.Span),
			})
		case "base_url", "token", "secret", "api_key", "password":
			p.addErr(CodeSecEnvLeak, kTok.Span, fmt.Sprintf("environment secret or URL %q is forbidden in .api contract", kTok.Text), "inject runtime URLs and credentials via host Transport")
			if p.cur().Kind == TokColon {
				p.advance()
				p.parseExpr(1)
			}
		default:
			p.addErr(CodeSyntaxUnexpected, kTok.Span, fmt.Sprintf("unknown connector attribute %q", kTok.Text), "")
			if p.cur().Kind == TokColon {
				p.advance()
				p.parseExpr(1)
			} else if p.cur().Kind == TokLBrace {
				p.parseKeyExprBlock()
			} else {
				p.syncToLineOrBlockEnd()
			}
		}
		p.skipSep()
	}
	end, _ := p.expect(TokRBrace)
	cd.Span = MergeSpan(start.Span, end.Span)
	return cd
}

func (p *parser) parseTypeDecl(doc string, anns []AnnotationSpec) TypeDecl {
	start := p.advance() // type
	nameTok, _ := p.expectIdentLike()
	td := TypeDecl{
		Name:        nameTok.Text,
		Doc:         doc,
		Annotations: anns,
		Span:        MergeSpan(start.Span, nameTok.Span),
	}
	p.skipSep()
	if p.cur().Kind == TokAssign {
		p.advance()
		tr := p.parseTypeRef()
		td.IsAlias = true
		td.Alias = &tr
		td.Span = MergeSpan(start.Span, tr.Span)
		return td
	}
	if _, ok := p.expect(TokLBrace); !ok {
		p.syncToTopAPI()
		return td
	}
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		if p.cur().Kind == TokEndpoint || (p.cur().Kind == TokType && p.peekNonNL(1).Kind != TokColon) {
			break
		}
		before := p.pos
		td.Fields = append(td.Fields, p.parseFieldDecl())
		if p.cur().Kind == TokComma {
			p.advance()
		}
		p.skipSep()
		p.ensureProgress(before)
	}
	end, _ := p.expect(TokRBrace)
	td.Span = MergeSpan(start.Span, end.Span)
	return td
}

func (p *parser) parseEndpointDecl(doc string, anns []AnnotationSpec) EndpointDecl {
	start := p.advance() // endpoint
	id, idSpan := p.parseQualifiedIdent()
	ep := EndpointDecl{
		ID:          id,
		BodyAttrs:   make(map[string]Expr),
		BodyFields:  make(map[string]Expr),
		Doc:         doc,
		Annotations: anns,
		Span:        MergeSpan(start.Span, idSpan),
	}
	if _, ok := p.expect(TokLBrace); !ok {
		p.syncToTopAPI()
		return ep
	}
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		if p.cur().Kind == TokEndpoint || (p.cur().Kind == TokType && p.peekNonNL(1).Kind != TokColon) {
			break
		}
		kTok, ok := p.expectIdentLike()
		if !ok {
			p.syncToLineOrBlockEnd()
			continue
		}
		switch kTok.Text {
		case "connector", "effect", "method", "pagination":
			if _, okC := p.expect(TokColon); !okC {
				p.syncToLineOrBlockEnd()
			} else if v, okV := p.expectIdentLike(); okV {
				assignEndpointIdentAttr(&ep, kTok.Text, v.Text)
			} else {
				p.syncToLineOrBlockEnd()
			}
		case "path":
			if _, okC := p.expect(TokColon); !okC {
				p.syncToLineOrBlockEnd()
			} else if v, okV := p.expect(TokString); okV {
				ep.Path = v.Text
			} else {
				p.syncToLineOrBlockEnd()
			}
		case "input":
			ep.Inputs = p.parseFieldBlock()
		case "body":
			p.parseEndpointBodyBlock(&ep)
		case "output":
			if _, okC := p.expect(TokColon); !okC {
				p.syncToLineOrBlockEnd()
			} else {
				ep.Output = p.parseTypeRef()
			}
		default:
			p.addErr(CodeSyntaxUnexpected, kTok.Span, fmt.Sprintf("unknown endpoint attribute %q", kTok.Text), "")
			if p.cur().Kind == TokColon {
				p.advance()
				p.parseExpr(1)
			} else if p.cur().Kind == TokLBrace {
				p.parseKeyExprBlock()
			} else {
				p.syncToLineOrBlockEnd()
			}
		}
		p.skipSep()
	}
	end, _ := p.expect(TokRBrace)
	ep.Span = MergeSpan(start.Span, end.Span)
	return ep
}

func assignEndpointIdentAttr(ep *EndpointDecl, attr, val string) {
	switch attr {
	case "connector":
		ep.Connector = val
	case "effect":
		ep.Effect = val
	case "method":
		ep.Method = val
	case "pagination":
		ep.Pagination = val
	}
}

func (p *parser) parseFieldBlock() []FieldDecl {
	p.expect(TokLBrace)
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
	p.expect(TokRBrace)
	return fields
}

func (p *parser) parseKeyExprBlock() map[string]Expr {
	p.expect(TokLBrace)
	attrs := make(map[string]Expr)
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		kTok, ok := p.expectIdentLike()
		if !ok {
			p.advance()
			continue
		}
		p.expect(TokColon)
		attrs[kTok.Text] = p.parseExpr(1)
		if p.cur().Kind == TokComma {
			p.advance()
		}
		p.skipSep()
	}
	p.expect(TokRBrace)
	return attrs
}

func (p *parser) parseEndpointBodyBlock(ep *EndpointDecl) {
	p.expect(TokLBrace)
	p.skipSep()
	for p.cur().Kind != TokRBrace && p.cur().Kind != TokEOF {
		kTok, ok := p.expectIdentLike()
		if !ok {
			p.advance()
			continue
		}
		if kTok.Text == "fields" {
			ep.BodyFields = p.parseKeyExprBlock()
		} else {
			p.expect(TokColon)
			ep.BodyAttrs[kTok.Text] = p.parseExpr(1)
		}
		if p.cur().Kind == TokComma {
			p.advance()
		}
		p.skipSep()
	}
	p.expect(TokRBrace)
}
