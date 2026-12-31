package flowlang

import "fmt"

// FnLibFile represents a parsed .fn shared declarative function & type library (zero I/O).
type FnLibFile struct {
	File      string
	Types     []TypeDecl
	Functions []FnDecl
}

// ParseFnLib parses a .fn shared pure function library containing only type and fn declarations.
func ParseFnLib(filename, src string) (*FnLibFile, []Diagnostic) {
	p := newParser(filename, src)
	lib := &FnLibFile{File: filename}
	for {
		doc, anns := p.parseMetaPrefix()
		if p.cur().Kind == TokEOF {
			break
		}
		switch p.cur().Kind {
		case TokType:
			lib.Types = append(lib.Types, p.parseTypeDecl(doc, anns))
		case TokFn:
			lib.Functions = append(lib.Functions, p.parseFnDecl(doc, anns))
		default:
			t := p.advance()
			p.addErr(
				CodeSyntaxUnexpected,
				t.Span,
				fmt.Sprintf("unexpected top-level token %q in .fn library", t.Text),
				"a .fn file may only contain type and fn declarations",
			)
		}
	}
	return lib, p.diags
}
