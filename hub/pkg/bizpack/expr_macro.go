package bizpack

import (
	"errors"
	"fmt"
	"strings"

	"github.com/cfj1996/flowlang"
)

const (
	// MaxExprBytes caps the maximum byte length of a raw expression before macro expansion.
	MaxExprBytes = 4096
	// MaxMacroDepth caps nested hygienic macro expansion depth.
	MaxMacroDepth = 4
	// MaxExpandedAST caps total FlowLang AST nodes after macro expansion.
	MaxExpandedAST = 2000

	maxExpandedExprBytes = 64 * 1024
	maxExpandedTokens    = 16384
)

type exprLimitError struct {
	msg string
}

func (e *exprLimitError) Error() string { return e.msg }

func newExprLimitErrorf(format string, args ...any) error {
	return &exprLimitError{msg: fmt.Sprintf("bizpack: "+format, args...)}
}

func isExprLimitError(err error) bool {
	var target *exprLimitError
	return errors.As(err, &target)
}

func countFlowExprNodes(e flowlang.Expr) int {
	if e == nil {
		return 0
	}
	n := 1
	switch x := e.(type) {
	case *flowlang.MemberExpr:
		n += countFlowExprNodes(x.Object)
	case *flowlang.IndexExpr:
		n += countFlowExprNodes(x.Object) + countFlowExprNodes(x.Index)
	case *flowlang.UnaryExpr:
		n += countFlowExprNodes(x.Arg)
	case *flowlang.BinaryExpr:
		n += countFlowExprNodes(x.Left) + countFlowExprNodes(x.Right)
	case *flowlang.TernaryExpr:
		n += countFlowExprNodes(x.Cond) + countFlowExprNodes(x.Then) + countFlowExprNodes(x.Else)
	case *flowlang.CallExpr:
		for _, a := range x.Args {
			n += countFlowExprNodes(a)
		}
	case *flowlang.ListLitExpr:
		for _, el := range x.Elems {
			n += countFlowExprNodes(el)
		}
	case *flowlang.ObjectLitExpr:
		for _, f := range x.Fields {
			n += countFlowExprNodes(f.Val)
		}
	case *flowlang.HasExpr:
		n += countFlowExprNodes(x.Target)
	case *flowlang.ListCompExpr:
		n += countFlowExprNodes(x.List) + countFlowExprNodes(x.Body)
	}
	return n
}

func formatFlowDiags(diags []flowlang.Diagnostic) string {
	parts := make([]string, 0, len(diags))
	for _, d := range diags {
		if d.Severity == flowlang.SeverityError {
			parts = append(parts, d.String())
		}
	}
	if len(parts) == 0 && len(diags) > 0 {
		parts = append(parts, diags[0].String())
	}
	return strings.Join(parts, "; ")
}

type flowTokKind uint8

const (
	tokIdent flowTokKind = iota + 1
	tokNumber
	tokString
	tokPunct
)

type flowToken struct {
	kind flowTokKind
	text string
}

type compiledMacro struct {
	canonID   string
	namespace string
	shortName string
	params    []string
	expr      string
}

type macroCatalog struct {
	byExact map[string]*compiledMacro
	byShort map[string][]*compiledMacro
}

func buildMacroCatalog(p *Pack) *macroCatalog {
	cat := &macroCatalog{
		byExact: make(map[string]*compiledMacro),
		byShort: make(map[string][]*compiledMacro),
	}
	if p == nil {
		return cat
	}
	for _, s := range p.Shared {
		ns := sharedNamespace(s.ID)
		for _, subKey := range sortedMapKeys(s.Exprs) {
			def := s.Exprs[subKey]
			canon := SharedCanonicalID(s.ID, subKey)
			if _, dup := cat.byExact[canon]; dup {
				continue
			}
			params := make([]string, len(def.Params))
			for i, pm := range def.Params {
				params[i] = pm.Name
			}
			cm := &compiledMacro{
				canonID:   canon,
				namespace: ns,
				shortName: subKey,
				params:    params,
				expr:      def.Expr,
			}
			cat.byExact[canon] = cm
			cat.byExact["fn."+canon] = cm
			if !strings.Contains(subKey, ".") {
				cat.byShort[subKey] = append(cat.byShort[subKey], cm)
			}
		}
	}
	return cat
}

func sharedNamespace(sharedID string) string {
	if idx := strings.LastIndex(sharedID, "."); idx > 0 {
		return sharedID[:idx]
	}
	return sharedID
}

func (c *macroCatalog) resolve(callee, callerNS string) (*compiledMacro, error) {
	if c == nil {
		return nil, nil
	}
	if m, ok := c.byExact[callee]; ok {
		return m, nil
	}
	if strings.Contains(callee, ".") || isBuiltinOrKeyword(callee) {
		return nil, nil
	}
	if callerNS != "" {
		if m, ok := c.byExact[callerNS+"."+callee]; ok {
			return m, nil
		}
	}
	cands := c.byShort[callee]
	if len(cands) == 1 {
		return cands[0], nil
	}
	if len(cands) > 1 {
		return nil, fmt.Errorf("bizpack: ambiguous unqualified macro %q across multiple shared namespaces", callee)
	}
	return nil, nil
}

// ExpandMacros performs hygienic token-level macro expansion on rawExpr using shared.exprs
// from p, enforcing MaxExprBytes, MaxMacroDepth, no recursion, no variable capture, and MaxExpandedAST.
func ExpandMacros(p *Pack, rawExpr string) (string, error) {
	return expandMacrosWithContext(buildMacroCatalog(p), rawExpr, "", nil)
}

type macroExpandState struct {
	cat       *macroCatalog
	hygSeq    int
	hygTag    string
	activeSet map[string]bool
}

func expandMacrosWithContext(cat *macroCatalog, rawExpr, callerNS string, seedActive []string) (string, error) {
	if len(rawExpr) > MaxExprBytes {
		return "", newExprLimitErrorf("expression length %d exceeds MaxExprBytes (%d)", len(rawExpr), MaxExprBytes)
	}
	if strings.TrimSpace(rawExpr) == "" {
		return "", fmt.Errorf("bizpack: expression is empty")
	}
	toks, err := tokenizeFlowExpr(rawExpr)
	if err != nil {
		return "", err
	}
	if len(toks) == 0 {
		return "", fmt.Errorf("bizpack: expression is empty")
	}
	st := &macroExpandState{
		cat:       cat,
		hygTag:    chooseFreshHygienePrefix(rawExpr, cat),
		activeSet: make(map[string]bool, len(seedActive)+MaxMacroDepth),
	}
	for _, id := range seedActive {
		st.activeSet[id] = true
	}
	expToks, err := st.expandTokens(toks, callerNS, 0)
	if err != nil {
		return "", err
	}
	expanded, err := renderFlowTokens(expToks)
	if err != nil {
		return "", err
	}
	if err := verifyExpandedASTLimit(expanded); err != nil {
		return "", err
	}
	return expanded, nil
}

func verifyExpandedASTLimit(expanded string) error {
	parsed, diags := flowlang.ParseExpr("<expr>", expanded)
	if flowlang.HasErrors(diags) {
		return fmt.Errorf("bizpack: FlowLang parse error: %s", formatFlowDiags(diags))
	}
	if nodes := countFlowExprNodes(parsed); nodes > MaxExpandedAST {
		return newExprLimitErrorf("expanded FlowLang AST node count %d exceeds MaxExpandedAST (%d)", nodes, MaxExpandedAST)
	}
	return nil
}

func chooseFreshHygienePrefix(rawExpr string, cat *macroCatalog) string {
	for n := 1; ; n++ {
		prefix := fmt.Sprintf("_h%d_", n)
		if strings.Contains(rawExpr, prefix) {
			continue
		}
		conflict := false
		if cat != nil {
			for _, m := range cat.byExact {
				if strings.Contains(m.expr, prefix) {
					conflict = true
					break
				}
			}
		}
		if !conflict {
			return prefix
		}
	}
}

func (s *macroExpandState) expandTokens(toks []flowToken, callerNS string, depth int) ([]flowToken, error) {
	if len(toks) > maxExpandedTokens {
		return nil, newExprLimitErrorf("expression token count %d exceeds cap (%d)", len(toks), maxExpandedTokens)
	}
	out := make([]flowToken, 0, len(toks))
	byteEst := 0
	for i := 0; i < len(toks); {
		if toks[i].kind == tokIdent && !isPrecededByDot(toks, i) {
			callee, afterChain := collectQualifiedChain(toks, i)
			if afterChain < len(toks) && isPunct(toks[afterChain], "(") {
				macro, err := s.cat.resolve(callee, callerNS)
				if err != nil {
					return nil, err
				}
				if macro != nil {
					rawArgs, closeIdx, err := parseCallArgTokens(toks, afterChain)
					if err != nil {
						return nil, err
					}
					repl, err := s.invokeMacro(macro, rawArgs, callerNS, depth)
					if err != nil {
						return nil, err
					}
					if len(out)+len(repl) > maxExpandedTokens {
						return nil, newExprLimitErrorf("expanded expression exceeds token cap (%d)", maxExpandedTokens)
					}
					byteEst += estimateTokensBytes(repl)
					if byteEst > maxExpandedExprBytes {
						return nil, newExprLimitErrorf("expanded expression exceeds intermediate byte cap (%d)", maxExpandedExprBytes)
					}
					out = append(out, repl...)
					i = closeIdx + 1
					continue
				}
			}
		}
		if len(out)+1 > maxExpandedTokens {
			return nil, newExprLimitErrorf("expanded expression exceeds token cap (%d)", maxExpandedTokens)
		}
		byteEst += len(toks[i].text) + 1
		if byteEst > maxExpandedExprBytes {
			return nil, newExprLimitErrorf("expanded expression exceeds intermediate byte cap (%d)", maxExpandedExprBytes)
		}
		out = append(out, toks[i])
		i++
	}
	return out, nil
}

func (s *macroExpandState) invokeMacro(m *compiledMacro, rawArgs [][]flowToken, callerNS string, depth int) ([]flowToken, error) {
	if s.activeSet[m.canonID] {
		return nil, newExprLimitErrorf("recursive macro call %q is forbidden", m.canonID)
	}
	nextDepth := depth + 1
	if nextDepth > MaxMacroDepth {
		return nil, newExprLimitErrorf("macro expansion depth %d exceeds MaxMacroDepth (%d)", nextDepth, MaxMacroDepth)
	}
	if len(rawArgs) != len(m.params) {
		return nil, fmt.Errorf("bizpack: macro %q expects %d arguments, got %d", m.canonID, len(m.params), len(rawArgs))
	}
	if len(m.expr) > MaxExprBytes {
		return nil, newExprLimitErrorf("macro %q body length %d exceeds MaxExprBytes (%d)", m.canonID, len(m.expr), MaxExprBytes)
	}

	expArgs, argBytes, seenParam, err := s.expandMacroArgs(m, rawArgs, callerNS, nextDepth)
	if err != nil {
		return nil, err
	}
	bodyToks, err := tokenizeFlowExpr(m.expr)
	if err != nil {
		return nil, fmt.Errorf("bizpack: macro %q invalid syntax: %w", m.canonID, err)
	}
	if len(bodyToks) == 0 {
		return nil, fmt.Errorf("bizpack: macro %q has empty body", m.canonID)
	}

	s.activeSet[m.canonID] = true
	expandedBody, err := s.expandTokens(bodyToks, m.namespace, nextDepth)
	delete(s.activeSet, m.canonID)
	if err != nil {
		return nil, err
	}

	s.hygSeq++
	hygienicBody, err := alphaRenameAndCheckFreeVars(expandedBody, seenParam, fmt.Sprintf("%s%d_", s.hygTag, s.hygSeq), m.canonID)
	if err != nil {
		return nil, err
	}
	return substituteMacroParamsBounded(m.canonID, hygienicBody, expArgs, argBytes)
}

func (s *macroExpandState) expandMacroArgs(
	m *compiledMacro,
	rawArgs [][]flowToken,
	callerNS string,
	nextDepth int,
) (map[string][]flowToken, map[string]int, map[string]bool, error) {
	expArgs := make(map[string][]flowToken, len(m.params))
	argBytes := make(map[string]int, len(m.params))
	seenParam := make(map[string]bool, len(m.params))
	for idx, pName := range m.params {
		if !isValidMacroParamIdent(pName) || seenParam[pName] {
			return nil, nil, nil, fmt.Errorf("bizpack: macro %q has invalid or duplicate parameter %q", m.canonID, pName)
		}
		seenParam[pName] = true
		argExpanded, err := s.expandTokens(rawArgs[idx], callerNS, nextDepth)
		if err != nil {
			return nil, nil, nil, err
		}
		wrapped := wrapInParens(argExpanded)
		if len(wrapped) > maxExpandedTokens || estimateTokensBytes(wrapped) > maxExpandedExprBytes {
			return nil, nil, nil, newExprLimitErrorf("macro %q argument exceeds expansion cap", m.canonID)
		}
		expArgs[pName] = wrapped
		argBytes[pName] = estimateTokensBytes(wrapped)
	}
	return expArgs, argBytes, seenParam, nil
}

func substituteMacroParamsBounded(
	macroID string,
	hygienicBody []flowToken,
	expArgs map[string][]flowToken,
	argBytes map[string]int,
) ([]flowToken, error) {
	substituted := make([]flowToken, 0, len(hygienicBody))
	subBytes := 2 // outer '(' and ')'
	for i, tk := range hygienicBody {
		if tk.kind == tokIdent && !isPrecededByDot(hygienicBody, i) {
			if argToks, ok := expArgs[tk.text]; ok {
				if len(substituted)+len(argToks)+2 > maxExpandedTokens {
					return nil, newExprLimitErrorf("macro %q substitution exceeds token cap (%d)", macroID, maxExpandedTokens)
				}
				subBytes += argBytes[tk.text]
				if subBytes > maxExpandedExprBytes {
					return nil, newExprLimitErrorf("macro %q substitution exceeds intermediate byte cap (%d)", macroID, maxExpandedExprBytes)
				}
				substituted = append(substituted, argToks...)
				continue
			}
		}
		if len(substituted)+3 > maxExpandedTokens {
			return nil, newExprLimitErrorf("macro %q substitution exceeds token cap (%d)", macroID, maxExpandedTokens)
		}
		subBytes += len(tk.text) + 1
		if subBytes > maxExpandedExprBytes {
			return nil, newExprLimitErrorf("macro %q substitution exceeds intermediate byte cap (%d)", macroID, maxExpandedExprBytes)
		}
		substituted = append(substituted, tk)
	}
	return wrapInParens(substituted), nil
}
