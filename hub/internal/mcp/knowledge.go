package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

const (
	// ToolKnowledgeSearchRules is the governed Rule KB search MCP tool (strictly Fail-Closed).
	ToolKnowledgeSearchRules = "knowledge.search_rules"
	// KnowledgeResourceURIPrefix identifies governed Rule KB MCP resources (fde-kb://<doc_id>).
	KnowledgeResourceURIPrefix = "fde-kb://"
)

func (s *Server) knowledgeSearchToolDef() ToolDefinition {
	return ToolDefinition{
		Name:        ToolKnowledgeSearchRules,
		Description: "Search enterprise Rule KB documents filtered strictly by the caller's live federated permission keys and data_scopes (Fail-Closed, <=16KB budget).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "Search keywords or policy phrase.",
				},
				"entity": map[string]any{
					"type":        "string",
					"description": "Optional business entity filter (e.g. 'order', 'sku').",
				},
				"capability_id": map[string]any{
					"type":        "string",
					"description": "Optional linked capability ID filter.",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "Maximum number of matching rule documents to return (default 5, max 20).",
				},
			},
			"required": []string{"query"},
		},
	}
}

// handleKnowledgeSearch executes `knowledge.search_rules` with mandatory Fail-Closed permission + data_scopes
// filtering BEFORE returning any match and enforces the <=16KB Payload Budget.
func (s *Server) handleKnowledgeSearch(ctx context.Context, args map[string]any, principal *auth.Principal) ToolCallResult {
	if s.deps.KnowledgeStore == nil {
		return jsonToolResult(map[string]any{
			"query":   stringArg(args, "query"),
			"matches": []any{},
			"count":   0,
		}, nil, nil)
	}

	query := strings.TrimSpace(stringArg(args, "query"))
	entity := strings.TrimSpace(stringArg(args, "entity"))
	capID := strings.TrimSpace(stringArg(args, "capability_id"))
	limit := int(int64Arg(args, "limit"))
	if limit <= 0 {
		limit = 5
	}
	if limit > 20 {
		limit = 20
	}

	// Fetch unfiltered candidates from KnowledgeStore, then strictly Fail-Closed filter each candidate BEFORE returning.
	candidates, err := s.deps.KnowledgeStore.SearchDocs(ctx, control.KnowledgeSearchQuery{
		Query:        query,
		Entity:       entity,
		CapabilityID: capID,
		Limit:        0,
	})
	if err != nil {
		return s.errorToolResult(err)
	}

	matches := make([]map[string]any, 0, limit)
	var providerErr error
	deniedCount := 0

	for _, doc := range candidates {
		if err := s.authorizeKnowledgeDoc(ctx, doc, principal); err != nil {
			if errors.Is(err, auth.ErrPermissionProviderFailed) {
				providerErr = err
			} else {
				deniedCount++
			}
			continue
		}
		excerpt := extractQueryExcerpt(doc.Content, query, 1200)
		matches = append(matches, map[string]any{
			"doc_id":              doc.DocID,
			"title":               doc.Title,
			"revision":            doc.Revision,
			"uri":                 KnowledgeResourceURIPrefix + doc.DocID,
			"excerpt":             excerpt,
			"linked_entities":     doc.LinkedEntities,
			"linked_capabilities": doc.LinkedCapabilities,
			"anchors":             doc.Anchors,
		})
		if len(matches) >= limit {
			break
		}
	}

	// Fail-Closed: if the permission provider failed and no docs could be authorized, return UPSTREAM_DOWN error.
	if len(matches) == 0 && providerErr != nil {
		return s.errorToolResult(providerErr)
	}

	payload := map[string]any{
		"query":        query,
		"matches":      matches,
		"count":        len(matches),
		"denied_count": deniedCount,
	}

	// Enforce strict <=16KB Payload Budget on serialized search results.
	budgetRes := EnforcePayloadBudget(payload, "", s.budget)
	if budgetRes.Truncated {
		// Trim match excerpts progressively so we keep structured matches within <=16KB.
		trimmed := trimKnowledgeMatchesToBudget(query, matches, deniedCount, s.budget.MaxBytes)
		return jsonToolResult(trimmed, nil, nil)
	}
	return jsonToolResult(budgetRes.Payload, nil, nil)
}

// handleKnowledgeResourceRead serves `resources/read` for `fde-kb://<doc_id>[#<section>]` with mandatory
// Fail-Closed permission + data_scopes filtering and <=16KB Payload Budget truncation.
func (s *Server) handleKnowledgeResourceRead(ctx context.Context, principal *auth.Principal, req RPCRequest, uri string) RPCResponse {
	if s.deps.KnowledgeStore == nil {
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32602, Message: "knowledge store not configured"},
		}
	}
	rawRef := strings.TrimPrefix(uri, KnowledgeResourceURIPrefix)
	docID, anchor := splitDocRef(rawRef)
	if docID == "" {
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32602, Message: "invalid fde-kb:// resource uri: doc_id is required"},
		}
	}

	doc, err := s.deps.KnowledgeStore.GetDoc(ctx, docID)
	if err != nil {
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32602, Message: s.sanitizer.SanitizeError(err)},
		}
	}

	// Strict Fail-Closed permission + data_scopes authorization check.
	if err := s.authorizeKnowledgeDoc(ctx, *doc, principal); err != nil {
		msg := "403 FORBIDDEN: permission denied for rule document"
		if errors.Is(err, auth.ErrPermissionProviderFailed) {
			msg = "UPSTREAM_DOWN: permission provider unavailable (fail-closed)"
		}
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32003, Message: msg},
		}
	}

	body := doc.Content
	if anchor != "" {
		if sec := extractMarkdownSection(doc.Content, anchor); sec != "" {
			body = sec
		}
	}

	// Enforce <=16KB Payload Budget on returned document text.
	budgetBytes := s.budget.MaxBytes
	if budgetBytes <= 0 {
		budgetBytes = DefaultMaxPayloadBytes
	}
	body = truncateUTF8Budget(body, budgetBytes)

	return RPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"contents": []ResourceContent{
				{
					URI:      uri,
					MIMEType: "text/markdown",
					Text:     body,
				},
			},
		},
	}
}

func (s *Server) listAuthorizedKnowledgeResources(ctx context.Context, principal *auth.Principal) []ResourceDescriptor {
	if s.deps.KnowledgeStore == nil {
		return nil
	}
	docs, err := s.deps.KnowledgeStore.ListDocs(ctx)
	if err != nil {
		return nil
	}
	out := make([]ResourceDescriptor, 0)
	for _, doc := range docs {
		if err := s.authorizeKnowledgeDoc(ctx, doc, principal); err != nil {
			continue
		}
		name := doc.Title
		if name == "" {
			name = doc.DocID
		}
		out = append(out, ResourceDescriptor{
			URI:         KnowledgeResourceURIPrefix + doc.DocID,
			Name:        name,
			Description: fmt.Sprintf("Governed Rule KB doc %s (rev %d)", doc.DocID, doc.Revision),
			MIMEType:    "text/markdown",
		})
	}
	return out
}

// resolveAuthorizedRuleCitation resolves a GuardrailRule.SourceDocRef (e.g. "rule-refund-2026#section-2")
// into a permission-checked citation object. Returns nil if the caller is unauthorized or provider fails (Fail-Closed).
func (s *Server) resolveAuthorizedRuleCitation(ctx context.Context, p *pack.Pack, sourceDocRef string, principal *auth.Principal) map[string]any {
	docID, section := splitDocRef(sourceDocRef)
	if docID == "" {
		return nil
	}

	var doc *control.RuleDocument
	if s.deps.KnowledgeStore != nil {
		if d, err := s.deps.KnowledgeStore.GetDoc(ctx, docID); err == nil && d != nil {
			doc = d
		}
	}
	if doc == nil && p != nil {
		if spec, ok := p.KnowledgeDocs[docID]; ok {
			doc = &control.RuleDocument{
				DocID:               docID,
				Title:               spec.Title,
				Revision:            spec.BaseRevision,
				Content:             spec.Content,
				RequiredPermissions: spec.RequiredPermissions,
				DataScopes:          spec.DataScopes,
				LinkedEntities:      spec.LinkedEntities,
				LinkedCapabilities:  spec.LinkedCapabilities,
				Anchors:             spec.Anchors,
			}
		}
	}
	if doc == nil {
		return nil
	}

	if err := s.authorizeKnowledgeDoc(ctx, *doc, principal); err != nil {
		return nil
	}

	excerpt := ""
	if section != "" {
		excerpt = extractMarkdownSection(doc.Content, section)
	}
	if excerpt == "" {
		excerpt = doc.Content
	}
	excerpt = truncateUTF8Budget(strings.TrimSpace(excerpt), 1024)

	return map[string]any{
		"doc_id":   doc.DocID,
		"section":  section,
		"title":    doc.Title,
		"revision": doc.Revision,
		"uri":      KnowledgeResourceURIPrefix + doc.DocID,
		"excerpt":  excerpt,
	}
}

// authorizeKnowledgeDoc enforces mandatory Fail-Closed federated permission key + optional data_scopes checks.
func (s *Server) authorizeKnowledgeDoc(ctx context.Context, doc control.RuleDocument, principal *auth.Principal) error {
	qKeys := doc.RequiredPermissions.QualifiedKeys()
	// Rule KB docs MUST declare required_permissions; empty requirement fails closed.
	if len(qKeys) == 0 {
		return fmt.Errorf("%w: knowledge doc %q has no required_permissions", auth.ErrPermissionDenied, doc.DocID)
	}
	if principal == nil || strings.TrimSpace(principal.Sub) == "" {
		return fmt.Errorf("%w: missing principal", auth.ErrPermissionDenied)
	}
	if s.deps.Permissions == nil {
		return fmt.Errorf("%w: permission client not configured", auth.ErrPermissionProviderFailed)
	}

	// Group required keys by connector ID.
	byConn := make(map[string][]string)
	for _, qk := range qKeys {
		cid := strings.TrimSpace(doc.RequiredPermissions.ConnectorID)
		if idx := strings.Index(qk, "::"); idx > 0 {
			cid = strings.TrimSpace(qk[:idx])
		}
		if cid == "" {
			return fmt.Errorf("%w: knowledge doc %q key %q missing connector prefix", auth.ErrPermissionProviderFailed, doc.DocID, qk)
		}
		byConn[cid] = append(byConn[cid], qk)
	}

	connIDs := make([]string, 0, len(byConn))
	for cid := range byConn {
		connIDs = append(connIDs, cid)
	}
	sort.Strings(connIDs)

	matchAny := strings.EqualFold(strings.TrimSpace(doc.RequiredPermissions.Match), "ANY")
	matchedAny := false
	var lastProviderErr error

	mergedScopes := mergeDataScopes(nil, principal.DataScopes)

	for _, cid := range connIDs {
		conn, ok := s.resolveConnectorForAuth(ctx, cid)
		if !ok {
			if matchAny {
				lastProviderErr = fmt.Errorf("%w: connector %q not found", auth.ErrPermissionProviderFailed, cid)
				continue
			}
			return fmt.Errorf("%w: connector %q not found", auth.ErrPermissionProviderFailed, cid)
		}
		pset, err := s.deps.Permissions.FetchPermissions(ctx, conn, principal, false)
		if err != nil {
			if matchAny {
				lastProviderErr = err
				continue
			}
			return err
		}
		mergedScopes = mergeDataScopes(mergedScopes, pset.DataScopes)

		subReq := pack.PermissionRequirement{
			ConnectorID: cid,
			Match:       doc.RequiredPermissions.Match,
			Keys:        byConn[cid],
		}
		if pset.Satisfies(cid, subReq) {
			if matchAny {
				matchedAny = true
				break
			}
		} else if !matchAny {
			return fmt.Errorf("%w: user %q lacks required permissions for knowledge doc %q", auth.ErrPermissionDenied, principal.Sub, doc.DocID)
		}
	}

	if matchAny && !matchedAny {
		if lastProviderErr != nil {
			return lastProviderErr
		}
		return fmt.Errorf("%w: user %q lacks required permissions for knowledge doc %q", auth.ErrPermissionDenied, principal.Sub, doc.DocID)
	}

	// Enforce optional data_scopes constraints (Fail-Closed when doc restricts data_scopes).
	if len(doc.DataScopes) > 0 && !satisfiesDataScopes(mergedScopes, doc.DataScopes) {
		return fmt.Errorf("%w: user %q lacks required data_scopes for knowledge doc %q", auth.ErrPermissionDenied, principal.Sub, doc.DocID)
	}

	return nil
}

func (s *Server) resolveConnectorForAuth(ctx context.Context, connID string) (pack.SystemConnector, bool) {
	if s.deps.ConnectorResolver != nil {
		if c, ok := s.deps.ConnectorResolver.ResolveConnector(ctx, connID); ok {
			if c.ID == "" {
				c.ID = connID
			}
			return c, true
		}
	}
	if s.deps.Registry != nil {
		if packs, err := s.deps.Registry.ListActivePacks(ctx); err == nil {
			for _, p := range packs {
				if c, ok := p.Connectors[connID]; ok {
					if c.ID == "" {
						c.ID = connID
					}
					return c, true
				}
			}
		}
	}
	return pack.SystemConnector{}, false
}

func mergeDataScopes(base, add map[string][]string) map[string][]string {
	out := make(map[string][]string, len(base)+len(add))
	for k, vals := range base {
		out[k] = append([]string(nil), vals...)
	}
	for k, vals := range add {
		seen := make(map[string]bool, len(out[k]))
		for _, v := range out[k] {
			seen[v] = true
		}
		for _, v := range vals {
			if !seen[v] {
				out[k] = append(out[k], v)
				seen[v] = true
			}
		}
	}
	return out
}

func satisfiesDataScopes(callerScopes map[string][]string, required []string) bool {
	if len(required) == 0 {
		return true
	}
	if len(callerScopes) == 0 {
		return false
	}
	for _, req := range required {
		r := strings.TrimSpace(req)
		if r == "" {
			continue
		}
		var key, val string
		if idx := strings.IndexAny(r, ":="); idx > 0 {
			key = strings.TrimSpace(r[:idx])
			val = strings.TrimSpace(r[idx+1:])
		}
		if key != "" {
			vals := callerScopes[key]
			matched := false
			for _, cv := range vals {
				if cv == "*" || strings.EqualFold(strings.TrimSpace(cv), val) {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		} else {
			// Bare scope token: must appear as a key with values or as a value in any scope bucket.
			matched := false
			if vals, ok := callerScopes[r]; ok && len(vals) > 0 {
				matched = true
			}
			if !matched {
				for _, vals := range callerScopes {
					for _, cv := range vals {
						if cv == "*" || strings.EqualFold(strings.TrimSpace(cv), r) {
							matched = true
							break
						}
					}
					if matched {
						break
					}
				}
			}
			if !matched {
				return false
			}
		}
	}
	return true
}

func splitDocRef(ref string) (string, string) {
	trimmed := strings.TrimSpace(ref)
	trimmed = strings.TrimPrefix(trimmed, KnowledgeResourceURIPrefix)
	if idx := strings.IndexByte(trimmed, '#'); idx >= 0 {
		return strings.TrimSpace(trimmed[:idx]), strings.TrimSpace(trimmed[idx+1:])
	}
	return trimmed, ""
}

func extractMarkdownSection(content, anchor string) string {
	needle := strings.ToLower(strings.TrimSpace(anchor))
	if needle == "" || strings.TrimSpace(content) == "" {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	startIdx := -1
	startLevel := 0

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		level := 0
		for level < len(trimmed) && trimmed[level] == '#' {
			level++
		}
		heading := strings.TrimSpace(trimmed[level:])
		headingLower := strings.ToLower(heading)
		slug := slugifyHeading(heading)
		if strings.Contains(headingLower, "{#"+needle+"}") ||
			strings.Contains(headingLower, "id=\""+needle+"\"") ||
			strings.Contains(headingLower, needle) ||
			slug == needle {
			startIdx = i
			startLevel = level
			break
		}
	}
	if startIdx < 0 {
		return ""
	}
	endIdx := len(lines)
	for i := startIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "#") {
			level := 0
			for level < len(trimmed) && trimmed[level] == '#' {
				level++
			}
			if level <= startLevel {
				endIdx = i
				break
			}
		}
	}
	return strings.TrimSpace(strings.Join(lines[startIdx:endIdx], "\n"))
}

func slugifyHeading(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if r == ' ' || r == '-' || r == '_' {
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func extractQueryExcerpt(content, query string, maxBytes int) string {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return ""
	}
	if query != "" {
		lower := strings.ToLower(trimmed)
		qLower := strings.ToLower(strings.TrimSpace(query))
		idx := strings.Index(lower, qLower)
		if idx < 0 {
			for _, tok := range strings.Fields(qLower) {
				if ti := strings.Index(lower, tok); ti >= 0 {
					idx = ti
					break
				}
			}
		}
		if idx > 120 {
			start := idx - 120
			for start > 0 && !utf8.RuneStart(trimmed[start]) {
				start--
			}
			trimmed = "..." + trimmed[start:]
		}
	}
	return truncateUTF8Budget(trimmed, maxBytes)
}

func truncateUTF8Budget(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	const suffix = "\n...(truncated to 16KB payload budget)"
	keep := maxBytes - len(suffix)
	if keep <= 0 {
		keep = maxBytes
		for keep > 0 && !utf8.RuneStart(s[keep]) {
			keep--
		}
		return s[:keep]
	}
	for keep > 0 && !utf8.RuneStart(s[keep]) {
		keep--
	}
	return s[:keep] + suffix
}

func trimKnowledgeMatchesToBudget(query string, matches []map[string]any, deniedCount, maxBytes int) map[string]any {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxPayloadBytes
	}
	excerptBudget := 512
	for excerptBudget >= 32 {
		trimmed := make([]map[string]any, 0, len(matches))
		for _, m := range matches {
			cp := make(map[string]any, len(m))
			for k, v := range m {
				cp[k] = v
			}
			if ex, ok := cp["excerpt"].(string); ok {
				cp["excerpt"] = truncateUTF8Budget(ex, excerptBudget)
			}
			trimmed = append(trimmed, cp)
		}
		out := map[string]any{
			"query":        query,
			"matches":      trimmed,
			"count":        len(trimmed),
			"denied_count": deniedCount,
			"truncated":    true,
		}
		if b, err := json.Marshal(out); err == nil && len(b) <= maxBytes {
			return out
		}
		excerptBudget /= 2
	}
	return map[string]any{
		"query":        query,
		"matches":      []any{},
		"count":        0,
		"denied_count": deniedCount,
		"truncated":    true,
	}
}
