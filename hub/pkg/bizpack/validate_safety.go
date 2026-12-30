package bizpack

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var slotIdentPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func isValidRequestMethod(method string) bool {
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE":
		return true
	default:
		return false
	}
}

func isValidRequestEffect(effect string) bool {
	switch effect {
	case "read", "idempotent_write", "write", "destructive":
		return true
	default:
		return false
	}
}

func validateSafetyInvariants(p *Pack, idx *packIndex, c *issueCollector) {
	validateRequestsSafety(p.Requests, c)
	validateReadOnlySlots(p, idx, c)
	validateLegacyPagePaths(p, c)
	validateOperationsSafety(p.Operations, idx, c)
}

func validateRequestsSafety(requests []Request, c *issueCollector) {
	for i, req := range requests {
		base := fmt.Sprintf("requests[%s]", elemKey(req.ID, i))
		method := strings.ToUpper(strings.TrimSpace(req.Method))
		validMethod := isValidRequestMethod(method)
		if !validMethod {
			c.addf(CodeInvalidMethod, base+".method",
				"request method %q must be one of {GET, HEAD, POST, PUT, PATCH, DELETE}", req.Method)
		}
		if !isValidRequestEffect(req.Effect) {
			c.addf(CodeEffectMissing, base+".effect",
				"request effect %q must be one of {read, idempotent_write, write, destructive}", req.Effect)
		} else if req.Effect == "read" && validMethod && method != "GET" && method != "HEAD" {
			if !hasAnyNonEmpty(req.Evidence) {
				c.addf(CodeEvidenceMissing, base+".evidence",
					"%s request declared as effect: read must cite at least one evidence", method)
			}
		}
		validateRequestPath(req.Path, req.PathParams, base, c)
	}
}

func hasAnyNonEmpty(items []string) bool {
	for _, s := range items {
		if strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}

func checkReadOnlyRequestRef(reqID, path string, idx *packIndex, c *issueCollector) {
	if reqID == "" {
		return
	}
	req, exists := idx.requests[reqID]
	if !exists {
		return
	}
	if req.Effect != "read" {
		c.addf(CodeReadOnlyViolation, path,
			"read-only slot cannot bind request %q with effect %q", reqID, req.Effect)
	}
}

func checkWriteCommitRequestRef(reqID, path string, idx *packIndex, c *issueCollector) {
	if reqID == "" {
		return
	}
	req, exists := idx.requests[reqID]
	if !exists {
		return
	}
	if req.Effect == "read" {
		c.addf(CodeReadOnlyViolation, path,
			"commit.call must reference a write-effect request, got %q with effect %q", reqID, req.Effect)
	}
}

func validateReadOnlySlots(p *Pack, idx *packIndex, c *issueCollector) {
	checkReadOnlyRequestRef(p.Manifest.Auth.PermissionKeysRequest, "manifest.auth.permission_keys_request", idx, c)
	for i, uc := range p.UploadChannels {
		base := fmt.Sprintf("upload_channels[%s]", elemKey(uc.ID, i))
		checkReadOnlyRequestRef(uc.PresignRequest, base+".presign_request", idx, c)
	}
	for i, vs := range p.ValueSets {
		base := fmt.Sprintf("value_sets[%s]", elemKey(vs.ID, i))
		checkReadOnlyRequestRef(vs.LoadRequest, base+".load_request", idx, c)
	}
	for i, obj := range p.Objects {
		base := fmt.Sprintf("objects[%s]", elemKey(obj.ID, i))
		for _, relName := range sortedMapKeys(obj.Relations) {
			rel := obj.Relations[relName]
			checkReadOnlyRequestRef(rel.LoadRequest, fmt.Sprintf("%s.relations[%s].load_request", base, relName), idx, c)
		}
	}
	for i, op := range p.Operations {
		base := fmt.Sprintf("operations[%s]", elemKey(op.ID, i))
		if op.Prepare != nil {
			for j, step := range op.Prepare.Steps {
				stepPath := fmt.Sprintf("%s.prepare.steps[%s].call", base, elemKey(step.ID, j))
				checkReadOnlyRequestRef(step.Call, stepPath, idx, c)
			}
		}
		if op.Commit != nil {
			checkWriteCommitRequestRef(op.Commit.Call, base+".commit.call", idx, c)
			checkReadOnlyRequestRef(op.Commit.LoadCall, base+".commit.load_call", idx, c)
		}
		if op.Readback != nil {
			checkReadOnlyRequestRef(op.Readback.Call, base+".readback.call", idx, c)
		}
	}
}

func validateOperationsSafety(ops []Operation, idx *packIndex, c *issueCollector) {
	writeOps := computeWriteOperations(idx)
	for i, op := range ops {
		base := fmt.Sprintf("operations[%s]", elemKey(op.ID, i))
		if opHasWriteFast(op, writeOps) && op.Confirm != "required" {
			c.addf(CodeConfirmRequired, base+".confirm",
				"write operation must declare confirm: required (got %q)", op.Confirm)
		}
		validateOperationPermissions(op.PermissionKeys, base+".permission_keys", c)
		if op.Prepare != nil {
			for j, step := range op.Prepare.Steps {
				if step.Select != nil {
					selPath := fmt.Sprintf("%s.prepare.steps[%s].select", base, elemKey(step.ID, j))
					validateSelectDisambiguation(step.Select, selPath, c)
				}
			}
		}
	}
}

func computeWriteOperations(idx *packIndex) map[string]bool {
	writeOps := make(map[string]bool, len(idx.operations))
	rev := make(map[string][]string, len(idx.operations))
	queue := make([]string, 0, len(idx.operations))

	for _, opID := range sortedMapKeys(idx.operations) {
		op := idx.operations[opID]
		if directOpWrites(op) > 0 {
			writeOps[opID] = true
			queue = append(queue, opID)
		}
		for _, step := range op.Compose {
			if step.Op != "" {
				rev[step.Op] = append(rev[step.Op], opID)
			}
		}
	}

	for head := 0; head < len(queue); head++ {
		curr := queue[head]
		for _, parentID := range rev[curr] {
			if !writeOps[parentID] {
				writeOps[parentID] = true
				queue = append(queue, parentID)
			}
		}
	}
	return writeOps
}

func opHasWriteFast(op Operation, writeOps map[string]bool) bool {
	if directOpWrites(op) > 0 || writeOps[op.ID] {
		return true
	}
	for _, step := range op.Compose {
		if writeOps[step.Op] {
			return true
		}
	}
	return false
}

func validateOperationPermissions(pk PermissionKeySet, base string, c *issueCollector) {
	if len(pk.AllOf) == 0 {
		c.add(CodePermissionKeyMissing, base+".all_of", "operation must declare non-empty permission_keys.all_of")
	} else {
		for i, k := range pk.AllOf {
			if strings.TrimSpace(k) == "" {
				c.addf(CodePermissionKeyMissing, fmt.Sprintf("%s.all_of[%d]", base, i),
					"permission_keys.all_of[%d] must not be empty", i)
			}
		}
	}
	for i, k := range pk.AnyOf {
		if strings.TrimSpace(k) == "" {
			c.addf(CodePermissionKeyMissing, fmt.Sprintf("%s.any_of[%d]", base, i),
				"permission_keys.any_of[%d] must not be empty", i)
		}
	}
}

func validateSelectDisambiguation(sel *SelectSpec, base string, c *issueCollector) {
	if strings.TrimSpace(sel.OnEmpty) == "" {
		c.add(CodeAmbiguousSelect, base+".on_empty", "prepare select must declare on_empty")
	}
	if strings.TrimSpace(sel.OnAmbiguous) == "" {
		c.add(CodeAmbiguousSelect, base+".on_ambiguous", "prepare select must declare on_ambiguous")
	}
	if sel.Cardinality != "" && sel.Cardinality != "one" && sel.Cardinality != "optional_one" {
		c.addf(CodeAmbiguousSelect, base+".cardinality",
			"prepare select cardinality %q must be one or optional_one", sel.Cardinality)
	}
}

func validateLegacyPagePaths(p *Pack, c *issueCollector) {
	for i, obj := range p.Objects {
		base := fmt.Sprintf("objects[%s]", elemKey(obj.ID, i))
		for _, relName := range sortedMapKeys(obj.Relations) {
			rel := obj.Relations[relName]
			if rel.LegacyPagePath != "" {
				pPath := fmt.Sprintf("%s.relations[%s].legacy_page_path", base, relName)
				validateStaticRelativePath(rel.LegacyPagePath, pPath, c)
			}
		}
	}
	for i, ui := range p.UISections {
		if ui.Overrides == nil {
			continue
		}
		base := fmt.Sprintf("ui_sections[%s].overrides.legacy_pages", elemKey(ui.ID, i))
		for j, lp := range ui.Overrides.LegacyPages {
			pPath := fmt.Sprintf("%s[%s].path", base, elemKey(lp.ID, j))
			validateStaticRelativePath(lp.Path, pPath, c)
		}
	}
}

func validateStaticRelativePath(raw, issuePath string, c *issueCollector) {
	if reason, ok := checkBaseRelativePath(raw); !ok {
		c.addf(CodeUnsafePath, issuePath, "unsafe path %q: %s", raw, reason)
		return
	}
	if strings.ContainsAny(raw, "{}") {
		c.addf(CodeUnsafePath, issuePath, "static legacy page path %q must not contain template slots", raw)
	}
}

func validateRequestPath(raw string, pathParams map[string]string, base string, c *issueCollector) {
	if reason, ok := checkBaseRelativePath(raw); !ok {
		c.addf(CodeUnsafePath, base+".path", "unsafe request path %q: %s", raw, reason)
		return
	}
	slots, errMsg := extractPathSlots(raw)
	if errMsg != "" {
		c.addf(CodeUnsafePath, base+".path", "invalid path template %q: %s", raw, errMsg)
		return
	}
	for _, slot := range sortedMapKeys(slots) {
		expr, exists := pathParams[slot]
		if !exists || strings.TrimSpace(expr) == "" {
			c.addf(CodeUnsafePath, base+".path", "path slot {%s} has no matching path_params[%q]", slot, slot)
		}
	}
	for _, paramKey := range sortedMapKeys(pathParams) {
		if !slots[paramKey] {
			c.addf(CodeUnsafePath, fmt.Sprintf("%s.path_params[%s]", base, paramKey),
				"unused path_params[%q] has no matching {%s} slot in path %q", paramKey, paramKey, raw)
		}
	}
}

func checkBaseRelativePath(raw string) (string, bool) {
	if raw == "" {
		return "path is empty", false
	}
	if !utf8.ValidString(raw) {
		return "invalid UTF-8 sequence in path", false
	}
	if strings.Contains(raw, "://") {
		return "full URL scheme is forbidden", false
	}
	if !strings.HasPrefix(raw, "/") {
		return "path must start with '/'", false
	}
	if strings.Contains(raw, "//") {
		return "double slash '//' is forbidden", false
	}
	if strings.ContainsAny(raw, `\;#?%`) {
		return `forbidden characters (\, ;, #, ?, %) in path`, false
	}
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "control characters and whitespace are forbidden in path", false
		}
	}
	for _, seg := range strings.Split(strings.TrimPrefix(raw, "/"), "/") {
		if seg == "." || seg == ".." {
			return "dot segment '.' or '..' is forbidden", false
		}
	}
	return "", true
}

func extractPathSlots(raw string) (map[string]bool, string) {
	slots := make(map[string]bool)
	for _, seg := range strings.Split(strings.TrimPrefix(raw, "/"), "/") {
		for idx := 0; idx < len(seg); {
			openIdx := strings.IndexByte(seg[idx:], '{')
			closeIdx := strings.IndexByte(seg[idx:], '}')
			if openIdx == -1 && closeIdx == -1 {
				break
			}
			if openIdx == -1 || (closeIdx != -1 && closeIdx < openIdx) {
				return nil, "unmatched '}' in path segment"
			}
			if closeIdx == -1 {
				return nil, "unclosed '{' in path segment"
			}
			slotName := seg[idx+openIdx+1 : idx+closeIdx]
			if !slotIdentPattern.MatchString(slotName) {
				return nil, fmt.Sprintf("invalid slot identifier %q", slotName)
			}
			if slots[slotName] {
				return nil, fmt.Sprintf("duplicate path slot {%s} in path", slotName)
			}
			slots[slotName] = true
			idx += closeIdx + 1
		}
	}
	return slots, ""
}
