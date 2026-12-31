package flowlang

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type lexer struct {
	file     string
	src      string
	offset   int
	line     int
	col      int // 1-indexed Unicode code-point column
	utf16Col int // 1-indexed UTF-16 code-unit column
	diags    []Diagnostic
}

func tokenize(filename, src string) ([]Token, []Diagnostic) {
	l := &lexer{
		file:     filename,
		src:      src,
		line:     1,
		col:      1,
		utf16Col: 1,
	}
	var tokens []Token
	for {
		tok := l.nextToken()
		tokens = append(tokens, tok)
		if tok.Kind == TokEOF {
			break
		}
	}
	return tokens, l.diags
}

func (l *lexer) eof() bool { return l.offset >= len(l.src) }

func (l *lexer) peek() rune {
	if l.eof() {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(l.src[l.offset:])
	return r
}

func (l *lexer) peekByte(delta int) byte {
	idx := l.offset + delta
	if idx < 0 || idx >= len(l.src) {
		return 0
	}
	return l.src[idx]
}

func (l *lexer) advance() rune {
	if l.eof() {
		return 0
	}
	r, size := utf8.DecodeRuneInString(l.src[l.offset:])
	l.offset += size
	if r == '\n' {
		l.line++
		l.col = 1
		l.utf16Col = 1
	} else {
		l.col++
		l.utf16Col += utf16Len(r)
	}
	return r
}

func utf16Len(r rune) int {
	if r1, r2 := utf16.EncodeRune(r); r1 != unicode.ReplacementChar && r2 != unicode.ReplacementChar {
		return 2
	}
	return 1
}

type posMark struct {
	offset   int
	line     int
	col      int
	utf16Col int
}

func (l *lexer) mark() posMark {
	return posMark{
		offset:   l.offset,
		line:     l.line,
		col:      l.col,
		utf16Col: l.utf16Col,
	}
}

func (l *lexer) spanFrom(m posMark) Span {
	return Span{
		File:          l.file,
		ByteOffset:    m.offset,
		EndByteOffset: l.offset,
		Line:          m.line,
		Col:           m.col,
		EndLine:       l.line,
		EndCol:        l.col,
		UTF16Col:      m.utf16Col,
		EndUTF16Col:   l.utf16Col,
	}
}

func (l *lexer) skipHorizontalWS() {
	for !l.eof() {
		ch := l.peekByte(0)
		if ch == ' ' || ch == '\t' || ch == '\r' {
			l.advance()
		} else {
			break
		}
	}
}

func (l *lexer) nextToken() Token {
	for {
		l.skipHorizontalWS()
		if l.eof() {
			m := l.mark()
			return Token{Kind: TokEOF, Span: l.spanFrom(m)}
		}
		if l.peekByte(0) == '\n' {
			m := l.mark()
			l.advance()
			return Token{Kind: TokNewline, Text: "\n", Span: l.spanFrom(m)}
		}
		if l.peekByte(0) == '/' && l.peekByte(1) == '/' {
			if l.peekByte(2) == '/' {
				return l.scanDocComment()
			}
			l.skipLineComment()
			continue
		}
		break
	}

	m := l.mark()
	ch := l.peekByte(0)
	if ch == '"' || ch == '\'' {
		return l.scanString(m, ch)
	}
	if ch >= '0' && ch <= '9' {
		return l.scanNumber(m)
	}
	if isIdentStart(l.peek()) {
		return l.scanIdent(m)
	}
	return l.scanPunctOrOp(m)
}

func (l *lexer) skipLineComment() {
	for !l.eof() && l.peekByte(0) != '\n' {
		l.advance()
	}
}

func (l *lexer) scanDocComment() Token {
	m := l.mark()
	l.advance()
	l.advance()
	l.advance()
	start := l.offset
	for !l.eof() && l.peekByte(0) != '\n' {
		l.advance()
	}
	text := strings.TrimSpace(l.src[start:l.offset])
	return Token{Kind: TokDocComment, Text: text, Span: l.spanFrom(m)}
}

func (l *lexer) scanString(m posMark, quote byte) Token {
	l.advance() // opening quote
	var sb strings.Builder
	for !l.eof() {
		ch := l.peekByte(0)
		if ch == quote {
			l.advance()
			return Token{Kind: TokString, Text: sb.String(), Span: l.spanFrom(m)}
		}
		if ch == '\n' {
			span := l.spanFrom(m)
			l.diags = append(l.diags, newErrorDiag(CodeSyntaxUnexpected, span, "unterminated string literal", "close the string before end of line"))
			return Token{Kind: TokIllegal, Text: sb.String(), Span: span}
		}
		if ch == '\\' {
			l.advance()
			if l.eof() {
				break
			}
			esc := l.advance()
			switch esc {
			case 'n':
				sb.WriteByte('\n')
			case 'r':
				sb.WriteByte('\r')
			case 't':
				sb.WriteByte('\t')
			case '\\':
				sb.WriteByte('\\')
			case '"':
				sb.WriteByte('"')
			case '\'':
				sb.WriteByte('\'')
			default:
				span := l.spanFrom(m)
				l.diags = append(l.diags, newErrorDiag(CodeSyntaxUnexpected, span, fmt.Sprintf("invalid escape sequence \\%c", esc), ""))
				sb.WriteRune(esc)
			}
			continue
		}
		sb.WriteRune(l.advance())
	}
	span := l.spanFrom(m)
	l.diags = append(l.diags, newErrorDiag(CodeSyntaxUnexpected, span, "unterminated string literal", "add matching closing quote"))
	return Token{Kind: TokIllegal, Text: sb.String(), Span: span}
}

func (l *lexer) scanNumber(m posMark) Token {
	start := l.offset
	for !l.eof() && l.peekByte(0) >= '0' && l.peekByte(0) <= '9' {
		l.advance()
	}
	isDec := false
	if l.peekByte(0) == '.' && l.peekByte(1) >= '0' && l.peekByte(1) <= '9' {
		isDec = true
		l.advance()
		for !l.eof() && l.peekByte(0) >= '0' && l.peekByte(0) <= '9' {
			l.advance()
		}
	}
	text := l.src[start:l.offset]
	if isDec {
		return Token{Kind: TokDecimal, Text: text, Span: l.spanFrom(m)}
	}
	return Token{Kind: TokInt, Text: text, Span: l.spanFrom(m)}
}

func (l *lexer) scanIdent(m posMark) Token {
	start := l.offset
	for !l.eof() && isIdentContinue(l.peek()) {
		l.advance()
	}
	text := l.src[start:l.offset]
	return Token{Kind: LookupKeyword(text), Text: text, Span: l.spanFrom(m)}
}

func (l *lexer) scanPunctOrOp(m posMark) Token {
	ch := l.advance()
	next := l.peekByte(0)
	switch ch {
	case '{':
		return Token{Kind: TokLBrace, Text: "{", Span: l.spanFrom(m)}
	case '}':
		return Token{Kind: TokRBrace, Text: "}", Span: l.spanFrom(m)}
	case '(':
		return Token{Kind: TokLParen, Text: "(", Span: l.spanFrom(m)}
	case ')':
		return Token{Kind: TokRParen, Text: ")", Span: l.spanFrom(m)}
	case '[':
		return Token{Kind: TokLBracket, Text: "[", Span: l.spanFrom(m)}
	case ']':
		return Token{Kind: TokRBracket, Text: "]", Span: l.spanFrom(m)}
	case ',':
		return Token{Kind: TokComma, Text: ",", Span: l.spanFrom(m)}
	case ':':
		return Token{Kind: TokColon, Text: ":", Span: l.spanFrom(m)}
	case ';':
		return Token{Kind: TokSemi, Text: ";", Span: l.spanFrom(m)}
	case '.':
		return Token{Kind: TokDot, Text: ".", Span: l.spanFrom(m)}
	case '@':
		return Token{Kind: TokAt, Text: "@", Span: l.spanFrom(m)}
	case '+':
		return Token{Kind: TokPlus, Text: "+", Span: l.spanFrom(m)}
	case '*':
		return Token{Kind: TokStar, Text: "*", Span: l.spanFrom(m)}
	case '/':
		return Token{Kind: TokSlash, Text: "/", Span: l.spanFrom(m)}
	case '%':
		return Token{Kind: TokMod, Text: "%", Span: l.spanFrom(m)}
	case '-':
		if next == '>' {
			l.advance()
			return Token{Kind: TokArrow, Text: "->", Span: l.spanFrom(m)}
		}
		return Token{Kind: TokMinus, Text: "-", Span: l.spanFrom(m)}
	case '?':
		if next == '.' {
			l.advance()
			return Token{Kind: TokOptDot, Text: "?.", Span: l.spanFrom(m)}
		}
		if next == '?' {
			l.advance()
			return Token{Kind: TokCoalesce, Text: "??", Span: l.spanFrom(m)}
		}
		return Token{Kind: TokQuestion, Text: "?", Span: l.spanFrom(m)}
	case '=':
		if next == '=' {
			l.advance()
			return Token{Kind: TokEq, Text: "==", Span: l.spanFrom(m)}
		}
		return Token{Kind: TokAssign, Text: "=", Span: l.spanFrom(m)}
	case '!':
		if next == '=' {
			l.advance()
			return Token{Kind: TokNeq, Text: "!=", Span: l.spanFrom(m)}
		}
		return Token{Kind: TokBang, Text: "!", Span: l.spanFrom(m)}
	case '<':
		if next == '=' {
			l.advance()
			return Token{Kind: TokLte, Text: "<=", Span: l.spanFrom(m)}
		}
		return Token{Kind: TokLt, Text: "<", Span: l.spanFrom(m)}
	case '>':
		if next == '=' {
			l.advance()
			return Token{Kind: TokGte, Text: ">=", Span: l.spanFrom(m)}
		}
		return Token{Kind: TokGt, Text: ">", Span: l.spanFrom(m)}
	case '&':
		if next == '&' {
			l.advance()
			return Token{Kind: TokAnd, Text: "&&", Span: l.spanFrom(m)}
		}
	case '|':
		if next == '|' {
			l.advance()
			return Token{Kind: TokOr, Text: "||", Span: l.spanFrom(m)}
		}
	}
	span := l.spanFrom(m)
	l.diags = append(l.diags, newErrorDiag(CodeSyntaxUnexpected, span, fmt.Sprintf("unexpected character %q", ch), ""))
	return Token{Kind: TokIllegal, Text: string(ch), Span: span}
}

func isIdentStart(r rune) bool {
	return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isIdentContinue(r rune) bool {
	return isIdentStart(r) || (r >= '0' && r <= '9')
}
