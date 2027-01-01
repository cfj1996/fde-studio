package bizpack

import (
	"fmt"
	"strings"
)

type celToken = flowToken

func tokenizeCEL(src string) ([]flowToken, error) {
	return tokenizeFlowExpr(src)
}

func tokenizeFlowExpr(src string) ([]flowToken, error) {
	out := make([]flowToken, 0, len(src)/3+1)
	for i := 0; i < len(src); {
		ch := src[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			i++
			continue
		}
		if ch == '/' && i+1 < len(src) && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if strEnd, isRaw, ok := detectStringStart(src, i); ok {
			lit, nextIdx, err := scanFlowStringLiteral(src, i, strEnd, isRaw)
			if err != nil {
				return nil, err
			}
			out = append(out, flowToken{kind: tokString, text: lit})
			i = nextIdx
			continue
		}
		if isNumberStart(src, i, out) {
			num, nextIdx := scanFlowNumber(src, i)
			out = append(out, flowToken{kind: tokNumber, text: num})
			i = nextIdx
			continue
		}
		if isIdentStart(ch) {
			j := i + 1
			for j < len(src) && isIdentPart(src[j]) {
				j++
			}
			out = append(out, flowToken{kind: tokIdent, text: src[i:j]})
			i = j
			continue
		}
		punct, nextIdx := scanFlowPunct(src, i)
		out = append(out, flowToken{kind: tokPunct, text: punct})
		i = nextIdx
	}
	return out, nil
}

func detectStringStart(src string, i int) (quotePos int, isRaw bool, ok bool) {
	ch := src[i]
	if ch == '\'' || ch == '"' {
		return i, false, true
	}
	if i > 0 && isIdentPart(src[i-1]) {
		return 0, false, false
	}
	if (ch == 'r' || ch == 'R' || ch == 'b' || ch == 'B') && i+1 < len(src) {
		next := src[i+1]
		if next == '\'' || next == '"' {
			return i + 1, ch == 'r' || ch == 'R', true
		}
		if (next == 'r' || next == 'R' || next == 'b' || next == 'B') &&
			(ch == 'r' || ch == 'R') != (next == 'r' || next == 'R') &&
			i+2 < len(src) && (src[i+2] == '\'' || src[i+2] == '"') {
			return i + 2, true, true
		}
	}
	return 0, false, false
}

func scanFlowStringLiteral(src string, start, quotePos int, isRaw bool) (string, int, error) {
	q := src[quotePos]
	triple := quotePos+2 < len(src) && src[quotePos+1] == q && src[quotePos+2] == q
	i := quotePos + 1
	if triple {
		i = quotePos + 3
	}
	for i < len(src) {
		c := src[i]
		if !isRaw && c == '\\' {
			if i+1 >= len(src) {
				return "", 0, fmt.Errorf("bizpack: unterminated escape in string literal")
			}
			i += 2
			continue
		}
		if triple {
			if i+2 < len(src) && c == q && src[i+1] == q && src[i+2] == q {
				return src[start : i+3], i + 3, nil
			}
			i++
			continue
		}
		if c == '\n' || c == '\r' {
			return "", 0, fmt.Errorf("bizpack: unterminated single-line string literal")
		}
		if c == q {
			return src[start : i+1], i + 1, nil
		}
		i++
	}
	return "", 0, fmt.Errorf("bizpack: unterminated string literal")
}

func isNumberStart(src string, i int, prev []flowToken) bool {
	if src[i] >= '0' && src[i] <= '9' {
		return true
	}
	if src[i] == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9' {
		if len(prev) == 0 {
			return true
		}
		last := prev[len(prev)-1]
		return last.kind == tokPunct && last.text != ")" && last.text != "]"
	}
	return false
}

func scanFlowNumber(src string, start int) (string, int) {
	i := start
	if src[i] == '0' && i+1 < len(src) && (src[i+1] == 'x' || src[i+1] == 'X') {
		i += 2
		for i < len(src) && isHexDigit(src[i]) {
			i++
		}
		if i < len(src) && (src[i] == 'u' || src[i] == 'U') {
			i++
		}
		return src[start:i], i
	}
	for i < len(src) && src[i] >= '0' && src[i] <= '9' {
		i++
	}
	if i < len(src) && src[i] == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9' {
		i++
		for i < len(src) && src[i] >= '0' && src[i] <= '9' {
			i++
		}
	}
	if i < len(src) && (src[i] == 'e' || src[i] == 'E') {
		j := i + 1
		if j < len(src) && (src[j] == '+' || src[j] == '-') {
			j++
		}
		if j < len(src) && src[j] >= '0' && src[j] <= '9' {
			i = j + 1
			for i < len(src) && src[i] >= '0' && src[i] <= '9' {
				i++
			}
		}
	}
	if i < len(src) && (src[i] == 'u' || src[i] == 'U') {
		i++
	}
	return src[start:i], i
}

func scanFlowPunct(src string, i int) (string, int) {
	if i+1 < len(src) {
		two := src[i : i+2]
		switch two {
		case "??", "?.", "->", "==", "!=", "<=", ">=", "&&", "||":
			return two, i + 2
		}
	}
	return src[i : i+1], i + 1
}

func renderFlowTokens(toks []flowToken) (string, error) {
	if len(toks) > maxExpandedTokens {
		return "", newExprLimitErrorf("expanded expression exceeds token cap (%d)", maxExpandedTokens)
	}
	var b strings.Builder
	for i, tk := range toks {
		if i > 0 && needsTokenSpace(toks[i-1], tk) {
			b.WriteByte(' ')
		}
		b.WriteString(tk.text)
		if b.Len() > maxExpandedExprBytes {
			return "", newExprLimitErrorf("expanded expression exceeds intermediate byte cap (%d)", maxExpandedExprBytes)
		}
	}
	return b.String(), nil
}

func needsTokenSpace(a, b flowToken) bool {
	aWord := a.kind == tokIdent || a.kind == tokNumber || a.kind == tokString
	bWord := b.kind == tokIdent || b.kind == tokNumber || b.kind == tokString
	if aWord && bWord {
		return true
	}
	if a.kind == tokPunct && b.kind == tokPunct {
		return !isStructuralPunct(a.text) && !isStructuralPunct(b.text)
	}
	return false
}

func isStructuralPunct(p string) bool {
	switch p {
	case "(", ")", "[", "]", "{", "}", ",", ".", "?.":
		return true
	default:
		return false
	}
}

func isIdentStart(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' }
func isIdentPart(c byte) bool  { return isIdentStart(c) || (c >= '0' && c <= '9') }
func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
func isPunct(tk flowToken, want string) bool { return tk.kind == tokPunct && tk.text == want }
func isPrecededByDot(t []flowToken, i int) bool {
	return i > 0 && (isPunct(t[i-1], ".") || isPunct(t[i-1], "?."))
}

func collectQualifiedChain(toks []flowToken, start int) (string, int) {
	var b strings.Builder
	b.WriteString(toks[start].text)
	i := start + 1
	for i+1 < len(toks) && isPunct(toks[i], ".") && toks[i+1].kind == tokIdent {
		b.WriteByte('.')
		b.WriteString(toks[i+1].text)
		i += 2
	}
	return b.String(), i
}

func parseCallArgTokens(toks []flowToken, openParenIdx int) ([][]flowToken, int, error) {
	if openParenIdx >= len(toks) || !isPunct(toks[openParenIdx], "(") {
		return nil, 0, fmt.Errorf("bizpack: expected '(' in call")
	}
	if openParenIdx+1 < len(toks) && isPunct(toks[openParenIdx+1], ")") {
		return nil, openParenIdx + 1, nil
	}
	var args [][]flowToken
	argStart := openParenIdx + 1
	pDepth, bDepth, cDepth := 1, 0, 0
	for i := openParenIdx + 1; i < len(toks); i++ {
		if toks[i].kind == tokPunct {
			switch toks[i].text {
			case "(":
				pDepth++
			case ")":
				pDepth--
				if pDepth == 0 {
					if bDepth != 0 || cDepth != 0 {
						return nil, 0, fmt.Errorf("bizpack: unbalanced brackets inside call arguments")
					}
					seg := toks[argStart:i]
					if len(seg) == 0 {
						return nil, 0, fmt.Errorf("bizpack: empty argument in call")
					}
					args = append(args, seg)
					return args, i, nil
				}
			case "[":
				bDepth++
			case "]":
				bDepth--
			case "{":
				cDepth++
			case "}":
				cDepth--
			case ",":
				if pDepth == 1 && bDepth == 0 && cDepth == 0 {
					seg := toks[argStart:i]
					if len(seg) == 0 {
						return nil, 0, fmt.Errorf("bizpack: empty argument before ',' in call")
					}
					args = append(args, seg)
					argStart = i + 1
				}
			}
			if bDepth < 0 || cDepth < 0 {
				return nil, 0, fmt.Errorf("bizpack: unbalanced brackets in expression")
			}
		}
	}
	return nil, 0, fmt.Errorf("bizpack: unclosed '(' in expression")
}

func wrapInParens(inner []flowToken) []flowToken {
	out := make([]flowToken, 0, len(inner)+2)
	out = append(out, flowToken{kind: tokPunct, text: "("})
	out = append(out, inner...)
	out = append(out, flowToken{kind: tokPunct, text: ")"})
	return out
}

func estimateTokensBytes(toks []flowToken) int {
	n := 0
	for _, tk := range toks {
		n += len(tk.text) + 1
	}
	return n
}

func alphaRenameAndCheckFreeVars(toks []flowToken, allowedParams map[string]bool, hygPrefix, macroID string) ([]flowToken, error) {
	seq := 0
	return rewriteMacroScope(toks, allowedParams, nil, hygPrefix, &seq, macroID)
}

func rewriteMacroScope(toks []flowToken, allowedParams map[string]bool, bound map[string]string, hygPrefix string, seq *int, macroID string) ([]flowToken, error) {
	out := make([]flowToken, 0, len(toks))
	for i := 0; i < len(toks); {
		if isPrecededByDot(toks, i) && toks[i].kind == tokIdent && isComprehensionMethod(toks[i].text) &&
			i+1 < len(toks) && isPunct(toks[i+1], "(") {
			compArgs, closeIdx, err := parseCallArgTokens(toks, i+1)
			if err != nil {
				return nil, err
			}
			binderCount := comprehensionBinderCount(toks[i].text, compArgs)
			if binderCount > 0 {
				childBound := make(map[string]string, len(bound)+binderCount)
				for k, v := range bound {
					childBound[k] = v
				}
				out = append(out, toks[i], flowToken{kind: tokPunct, text: "("})
				for bIdx := 0; bIdx < binderCount; bIdx++ {
					*seq++
					orig := compArgs[bIdx][0].text
					fresh := fmt.Sprintf("%s%d_%s", hygPrefix, *seq, orig)
					childBound[orig] = fresh
					if bIdx > 0 {
						out = append(out, flowToken{kind: tokPunct, text: ","})
					}
					out = append(out, flowToken{kind: tokIdent, text: fresh})
				}
				for aIdx := binderCount; aIdx < len(compArgs); aIdx++ {
					out = append(out, flowToken{kind: tokPunct, text: ","})
					rewritten, err := rewriteMacroScope(compArgs[aIdx], allowedParams, childBound, hygPrefix, seq, macroID)
					if err != nil {
						return nil, err
					}
					out = append(out, rewritten...)
				}
				out = append(out, flowToken{kind: tokPunct, text: ")"})
				i = closeIdx + 1
				continue
			}
		}

		tk := toks[i]
		if tk.kind == tokIdent && !isPrecededByDot(toks, i) {
			if !(i+1 < len(toks) && isPunct(toks[i+1], "(")) {
				if fresh, ok := bound[tk.text]; ok {
					out = append(out, flowToken{kind: tokIdent, text: fresh})
					i++
					continue
				}
				if !allowedParams[tk.text] && !isFlowKeywordOrStdType(tk.text) {
					return nil, fmt.Errorf("bizpack: macro %q references undeclared free variable %q", macroID, tk.text)
				}
			}
		}
		out = append(out, tk)
		i++
	}
	return out, nil
}

func isComprehensionMethod(name string) bool {
	switch name {
	case "all", "exists", "exists_one", "existsOne", "filter", "map", "find", "count":
		return true
	default:
		return false
	}
}

func comprehensionBinderCount(method string, args [][]flowToken) int {
	isSingleIdent := func(seg []flowToken) bool {
		return len(seg) == 1 && seg[0].kind == tokIdent && isValidMacroParamIdent(seg[0].text)
	}
	if method == "map" {
		if len(args) == 4 && isSingleIdent(args[0]) && isSingleIdent(args[1]) {
			return 2
		}
		if (len(args) == 2 || len(args) == 3) && isSingleIdent(args[0]) {
			return 1
		}
		return 0
	}
	if len(args) == 3 && isSingleIdent(args[0]) && isSingleIdent(args[1]) {
		return 2
	}
	if len(args) == 2 && isSingleIdent(args[0]) {
		return 1
	}
	return 0
}

func isValidMacroParamIdent(name string) bool {
	if name == "" || isFlowReservedWord(name) || !isIdentStart(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isIdentPart(name[i]) {
			return false
		}
	}
	return true
}

func isFlowReservedWord(s string) bool {
	return s == "true" || s == "false" || s == "null" || s == "in"
}

func isFlowKeywordOrStdType(s string) bool {
	switch s {
	case "true", "false", "null", "in",
		"bool", "bytes", "double", "int", "list", "map", "null_type", "string", "type", "uint":
		return true
	default:
		return false
	}
}

func isBuiltinOrKeyword(s string) bool {
	if isFlowKeywordOrStdType(s) {
		return true
	}
	switch s {
	case "has", "_has_path", "size", "duration", "timestamp", "dyn",
		"decimal", "decimal_cmp", "is_json",
		"codec_encode", "codec_decode", "mapping_encode", "mapping_decode",
		"tree_flatten", "matrix_cartesian", "list_merge_by_key":
		return true
	default:
		return false
	}
}
