package flowlang

import (
	"fmt"
	"sort"
	"strings"
)

// scopedCatalog provides namespace-aware EndpointCatalog lookups with vendor symbol enforcement.
type scopedCatalog struct {
	ownTypes map[string]*ObjectType
	bindings map[string]*importBinding
	fallback EndpointCatalog
}

func (sc *scopedCatalog) LookupEndpoint(id string) (*EndpointSpec, bool) {
	ep, _, ok := sc.LookupEndpointWithDiag(id, Span{})
	return ep, ok
}

func (sc *scopedCatalog) LookupType(name string) (*ObjectType, bool) {
	t, _, ok := sc.LookupTypeWithDiag(name, Span{})
	return t, ok
}

func (sc *scopedCatalog) LookupEndpointWithDiag(id string, span Span) (*EndpointSpec, *Diagnostic, bool) {
	// 1. Canonical exact match across directly imported .api modules.
	aliases := sortedBindingKeys(sc.bindings)
	for _, alias := range aliases {
		b := sc.bindings[alias]
		if b.apiMod == nil {
			continue
		}
		if ep, ok := b.apiMod.endpoints[id]; ok {
			if b.symbols != nil && !b.symbols[id] {
				d := newErrorDiag(CodeSymbolNotExported, span, fmt.Sprintf("endpoint %q is not exported by %q", id, b.resolved.RawPath), "only symbols listed in pack.yaml exports.symbols may be called")
				return nil, &d, false
			}
			return ep, nil, true
		}
	}
	// 2. Alias-qualified lookup when endpoint ID does not already start with alias prefix.
	if dot := strings.IndexByte(id, '.'); dot > 0 {
		alias, rest := id[:dot], id[dot+1:]
		if b, ok := sc.bindings[alias]; ok && b.apiMod != nil {
			if ep, exists := b.apiMod.endpoints[rest]; exists {
				if b.symbols != nil && !b.symbols[rest] && !b.symbols[ep.ID] {
					d := newErrorDiag(CodeSymbolNotExported, span, fmt.Sprintf("endpoint %q is not exported by %q", rest, b.resolved.RawPath), "only symbols listed in pack.yaml exports.symbols may be called")
					return nil, &d, false
				}
				return ep, nil, true
			}
		}
	}
	if sc.fallback != nil {
		if dc, ok := sc.fallback.(diagCatalog); ok {
			return dc.LookupEndpointWithDiag(id, span)
		}
		if ep, ok := sc.fallback.LookupEndpoint(id); ok {
			return ep, nil, true
		}
	}
	return nil, nil, false
}

func (sc *scopedCatalog) LookupTypeWithDiag(name string, span Span) (*ObjectType, *Diagnostic, bool) {
	if dot := strings.IndexByte(name, '.'); dot > 0 {
		alias, sym := name[:dot], name[dot+1:]
		if b, ok := sc.bindings[alias]; ok {
			if b.symbols != nil && !b.symbols[sym] {
				d := newErrorDiag(CodeSymbolNotExported, span, fmt.Sprintf("type %q is not exported by %q", sym, b.resolved.RawPath), "only symbols listed in pack.yaml exports.symbols may be referenced")
				return nil, &d, false
			}
			if b.apiMod != nil {
				if t, exists := b.apiMod.types[sym]; exists {
					return t, nil, true
				}
			}
			if b.fnMod != nil {
				if t, exists := b.fnMod.types[sym]; exists {
					return t, nil, true
				}
			}
		}
		if sc.fallback != nil {
			if t, ok := sc.fallback.LookupType(name); ok {
				return t, nil, true
			}
		}
		return nil, nil, false
	}

	if sc.ownTypes != nil {
		if t, ok := sc.ownTypes[name]; ok {
			return t, nil, true
		}
	}
	var matched *ObjectType
	var matchedAliases []string
	for _, alias := range sortedBindingKeys(sc.bindings) {
		b := sc.bindings[alias]
		if b.resolved != nil && b.resolved.IsVendor {
			continue // vendor types require qualified alias.Type
		}
		var cand *ObjectType
		if b.apiMod != nil {
			cand = b.apiMod.types[name]
		}
		if cand == nil && b.fnMod != nil {
			cand = b.fnMod.types[name]
		}
		if cand != nil {
			if matched == nil {
				matched = cand
				matchedAliases = append(matchedAliases, alias)
			} else if matched != cand {
				matchedAliases = append(matchedAliases, alias)
			}
		}
	}
	if len(matchedAliases) > 1 {
		d := newErrorDiag(
			CodeSymbolShadowing, span,
			fmt.Sprintf("ambiguous type %q defined in multiple imported modules (%s)", name, strings.Join(matchedAliases, ", ")),
			fmt.Sprintf("qualify the type as %s.%s", matchedAliases[0], name),
		)
		return nil, &d, false
	}
	if matched != nil {
		return matched, nil, true
	}
	if sc.fallback != nil {
		if t, ok := sc.fallback.LookupType(name); ok {
			return t, nil, true
		}
	}
	return nil, nil, false
}

func (fc *flowChecker) resolveCallFn(c *CallExpr) (string, bool, *Diagnostic) {
	return fc.resolveFnTarget(fc.activeFnMod, c.Name, c.Span)
}

func (fc *flowChecker) resolveFnTarget(owner *fnModuleRecord, name string, span Span) (string, bool, *Diagnostic) {
	var bindings map[string]*importBinding
	if owner != nil {
		bindings = owner.bindings
	} else if fc.modGraph != nil {
		bindings = fc.modGraph.bindings
	}

	if dot := strings.IndexByte(name, '.'); dot > 0 {
		alias, sym := name[:dot], name[dot+1:]
		b, ok := bindings[alias]
		if !ok || b.fnMod == nil {
			return "", false, nil
		}
		canon, exists := b.fnMod.canonName[sym]
		if !exists {
			d := newErrorDiag(CodeSymbolUndefined, span, fmt.Sprintf("module %q does not define function %q", alias, sym), "")
			return "", false, &d
		}
		if b.symbols != nil && !b.symbols[sym] {
			d := newErrorDiag(CodeSymbolNotExported, span, fmt.Sprintf("function %q is not exported by %q", sym, b.resolved.RawPath), "only symbols listed in pack.yaml exports.symbols may be called")
			return "", false, &d
		}
		return canon, true, nil
	}

	// Unqualified call: own module scope first.
	if owner != nil {
		if canon, ok := owner.canonName[name]; ok {
			return canon, true, nil
		}
	} else if _, ok := fc.localFnNames[name]; ok {
		return name, true, nil
	}

	// Backward-compatible bare call ONLY for unambiguous intra-pack imports.
	var matches []string
	var matchAliases []string
	seenCanon := make(map[string]bool)
	for _, alias := range sortedBindingKeys(bindings) {
		b := bindings[alias]
		if b.fnMod == nil || (b.resolved != nil && b.resolved.IsVendor) {
			continue
		}
		if canon, ok := b.fnMod.canonName[name]; ok && !seenCanon[canon] {
			seenCanon[canon] = true
			matches = append(matches, canon)
			matchAliases = append(matchAliases, alias)
		}
	}
	if len(matches) == 1 {
		return matches[0], true, nil
	}
	if len(matches) > 1 {
		d := newErrorDiag(
			CodeSymbolShadowing, span,
			fmt.Sprintf("ambiguous function %q defined in multiple imported modules (%s)", name, strings.Join(matchAliases, ", ")),
			fmt.Sprintf("use qualified call %s.%s(...) or %s.%s(...)", matchAliases[0], name, matchAliases[1], name),
		)
		return "", false, &d
	}
	return "", false, nil
}

func (fc *flowChecker) lookupFlowEndpoint(id string, span Span) (*EndpointSpec, bool) {
	if dc, ok := fc.catalog.(diagCatalog); ok {
		ep, diag, found := dc.LookupEndpointWithDiag(id, span)
		if diag != nil {
			fc.diags = append(fc.diags, *diag)
			return nil, false
		}
		if found {
			return ep, true
		}
	} else if fc.catalog != nil {
		if ep, ok := fc.catalog.LookupEndpoint(id); ok {
			return ep, true
		}
	}
	fc.diags = append(fc.diags, newErrorDiag(CodeSymbolUndefined, span, fmt.Sprintf("unknown endpoint %q", id), "import the .api file declaring this endpoint"))
	return nil, false
}

func sortedBindingKeys(m map[string]*importBinding) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
