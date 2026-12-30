package bizpack

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var evidenceHashPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func isValidEvidenceSourceType(sourceType string) bool {
	switch sourceType {
	case "code", "doc", "openapi", "db_schema", "har_probe":
		return true
	default:
		return false
	}
}

// CheckPublishable runs full static/semantic validation plus BizPack v0.2 publish gate invariants:
//   - all Validate(p) issues are included;
//   - every declared Evidence has a valid source_type enum, safe non-empty material,
//     safe relative locator.file, and sha256 content_hash;
//   - every Operation and RuleDef cites at least one evidence or declares a non-empty confirmed_by;
//   - every Conflict has status == "resolved" with complete resolution (adopted, resolved_by, non-zero RFC3339 resolved_at);
//   - every referenced Evidence with reproducible == false has a non-empty approver in approvedLocalEvidence.
//
// Returned issues are deduplicated and deterministically sorted by (Path, Code, Message).
func CheckPublishable(p *Pack, approvedLocalEvidence map[string]string) []Issue {
	if p == nil {
		return Validate(nil)
	}

	var c issueCollector
	c.issues = append(c.issues, Validate(p)...)
	validatePublishEvidenceIntegrity(p.Evidence, &c)
	validatePublishOperationEvidence(p.Operations, &c)
	validatePublishConflicts(p.Conflicts, &c)
	validatePublishLocalEvidenceApprovals(p, approvedLocalEvidence, &c)
	return dedupAndSortIssues(c.issues)
}

func validatePublishEvidenceIntegrity(evidenceList []Evidence, c *issueCollector) {
	for i, ev := range evidenceList {
		base := fmt.Sprintf("evidence[%s]", elemKey(ev.ID, i))
		if !isValidEvidenceSourceType(ev.SourceType) {
			c.addf(CodeEvidenceMissing, base+".source_type",
				"evidence source_type %q must be one of {code, doc, openapi, db_schema, har_probe}", ev.SourceType)
		}
		validateEvidenceMaterial(ev.Material, base+".material", c)
		validateEvidenceLocatorFile(ev.Locator.File, base+".locator.file", c)
		if !evidenceHashPattern.MatchString(ev.ContentHash) {
			c.addf(CodeEvidenceMissing, base+".content_hash",
				"evidence content_hash %q must match ^sha256:[0-9a-f]{64}$", ev.ContentHash)
		}
	}
}

func validateEvidenceMaterial(raw, path string, c *issueCollector) {
	if strings.TrimSpace(raw) == "" {
		c.add(CodeEvidenceMissing, path, "evidence material must not be empty")
		return
	}
	if reason, ok := checkEvidenceMaterial(raw); !ok {
		c.addf(CodeUnsafePath, path, "unsafe evidence material %q: %s", raw, reason)
	}
}

func checkEvidenceMaterial(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "invalid UTF-8 sequence", false
	}
	if raw != strings.TrimSpace(raw) {
		return "leading or trailing whitespace is forbidden", false
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "control characters are forbidden", false
		}
	}
	if strings.ContainsAny(raw, `/\:`) {
		return `forbidden path separator or scheme character ('/', '\', ':')`, false
	}
	if strings.Contains(raw, "..") {
		return "parent directory sequence '..' is forbidden", false
	}
	return "", true
}

func validateEvidenceLocatorFile(raw, path string, c *issueCollector) {
	if strings.TrimSpace(raw) == "" {
		c.add(CodeEvidenceMissing, path, "evidence locator.file must not be empty")
		return
	}
	if reason, ok := checkEvidenceRelativeFile(raw); !ok {
		c.addf(CodeUnsafePath, path, "unsafe evidence locator.file %q: %s", raw, reason)
	}
}

func checkEvidenceRelativeFile(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "invalid UTF-8 sequence", false
	}
	if raw != strings.TrimSpace(raw) {
		return "leading or trailing whitespace is forbidden", false
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "control characters are forbidden", false
		}
	}
	if strings.HasPrefix(raw, "/") {
		return "absolute path starting with '/' is forbidden", false
	}
	if strings.ContainsAny(raw, `\:`) {
		return `forbidden character ('\' or ':') in relative file path`, false
	}
	if strings.Contains(raw, "//") {
		return "double slash '//' is forbidden", false
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == "." || seg == ".." {
			return "dot segment '.' or '..' is forbidden", false
		}
	}
	return "", true
}

func validatePublishOperationEvidence(ops []Operation, c *issueCollector) {
	for i, op := range ops {
		opBase := fmt.Sprintf("operations[%s]", elemKey(op.ID, i))
		if !hasAnyNonEmpty(op.Evidence) && strings.TrimSpace(op.ConfirmedBy) == "" {
			c.add(CodeEvidenceMissing, opBase+".evidence",
				"operation without evidence must declare non-empty confirmed_by")
		}
		for j, rule := range op.Rules {
			if !hasAnyNonEmpty(rule.Evidence) && strings.TrimSpace(rule.ConfirmedBy) == "" {
				rPath := fmt.Sprintf("%s.rules[%s].evidence", opBase, elemKey(rule.ID, j))
				c.add(CodeEvidenceMissing, rPath,
					"rule without evidence must declare non-empty confirmed_by")
			}
		}
	}
}

func validatePublishConflicts(conflicts []Conflict, c *issueCollector) {
	for i, cf := range conflicts {
		base := fmt.Sprintf("conflicts[%s]", elemKey(cf.ID, i))
		if cf.Status != "resolved" {
			c.addf(CodeConflictOpen, base+".status",
				"conflict status %q must be \"resolved\" before publishing", cf.Status)
			continue
		}
		if cf.Resolution == nil {
			c.add(CodeResolutionIncomplete, base+".resolution",
				"resolved conflict must include resolution details")
			continue
		}
		validateConflictResolution(cf.Resolution, base+".resolution", c)
	}
}

func validateConflictResolution(res *ConflictResolution, base string, c *issueCollector) {
	if res.Adopted != "code" && res.Adopted != "doc" {
		c.addf(CodeResolutionIncomplete, base+".adopted",
			"conflict resolution.adopted %q must be \"code\" or \"doc\"", res.Adopted)
	}
	if strings.TrimSpace(res.ResolvedBy) == "" {
		c.add(CodeResolutionIncomplete, base+".resolved_by",
			"conflict resolution.resolved_by must not be empty")
	}
	if strings.TrimSpace(res.ResolvedAt) == "" {
		c.add(CodeResolutionIncomplete, base+".resolved_at",
			"conflict resolution.resolved_at must not be empty")
	} else if ts, err := time.Parse(time.RFC3339, res.ResolvedAt); err != nil {
		c.addf(CodeResolutionIncomplete, base+".resolved_at",
			"conflict resolution.resolved_at %q must be a valid RFC3339 timestamp", res.ResolvedAt)
	} else if ts.IsZero() || ts.UTC().Year() <= 1 {
		c.addf(CodeResolutionIncomplete, base+".resolved_at",
			"conflict resolution.resolved_at %q must not be a zero-value timestamp", res.ResolvedAt)
	}
}

func validatePublishLocalEvidenceApprovals(p *Pack, approved map[string]string, c *issueCollector) {
	referenced := collectReferencedEvidence(p)
	for i, ev := range p.Evidence {
		if ev.Reproducible {
			continue
		}
		refs := referenced[ev.ID]
		if len(refs) == 0 {
			continue
		}
		approver := ""
		if approved != nil {
			approver = strings.TrimSpace(approved[ev.ID])
		}
		if approver == "" {
			c.addf(CodeUnapprovedLocalEv, fmt.Sprintf("evidence[%s].reproducible", elemKey(ev.ID, i)),
				"non-reproducible evidence %q (referenced at %s) requires human approval",
				ev.ID, minRefString(refs))
		}
	}
}

func collectReferencedEvidence(p *Pack) map[string][]string {
	refs := make(map[string][]string)
	recordSlice := func(evIDs []string, base string) {
		for idx, id := range evIDs {
			if id != "" {
				refs[id] = append(refs[id], fmt.Sprintf("%s[%d]", base, idx))
			}
		}
	}

	for i, req := range p.Requests {
		recordSlice(req.Evidence, fmt.Sprintf("requests[%s].evidence", elemKey(req.ID, i)))
	}
	for i, uc := range p.UploadChannels {
		recordSlice(uc.Evidence, fmt.Sprintf("upload_channels[%s].evidence", elemKey(uc.ID, i)))
	}
	for i, vs := range p.ValueSets {
		recordSlice(vs.Evidence, fmt.Sprintf("value_sets[%s].evidence", elemKey(vs.ID, i)))
	}
	for i, obj := range p.Objects {
		recordSlice(obj.Evidence, fmt.Sprintf("objects[%s].evidence", elemKey(obj.ID, i)))
	}
	for i, m := range p.Mappings {
		recordSlice(m.Evidence, fmt.Sprintf("mappings[%s].evidence", elemKey(m.ID, i)))
	}
	for i, op := range p.Operations {
		opBase := fmt.Sprintf("operations[%s]", elemKey(op.ID, i))
		recordSlice(op.Evidence, opBase+".evidence")
		for j, rule := range op.Rules {
			recordSlice(rule.Evidence, fmt.Sprintf("%s.rules[%s].evidence", opBase, elemKey(rule.ID, j)))
		}
	}
	for i, cf := range p.Conflicts {
		cfBase := fmt.Sprintf("conflicts[%s]", elemKey(cf.ID, i))
		if cf.CodeSays.Evidence != "" {
			refs[cf.CodeSays.Evidence] = append(refs[cf.CodeSays.Evidence], cfBase+".code_says.evidence")
		}
		if cf.DocSays.Evidence != "" {
			refs[cf.DocSays.Evidence] = append(refs[cf.DocSays.Evidence], cfBase+".doc_says.evidence")
		}
	}
	return refs
}

func minRefString(items []string) string {
	best := items[0]
	for _, s := range items[1:] {
		if s < best {
			best = s
		}
	}
	return best
}

func dedupAndSortIssues(issues []Issue) []Issue {
	if len(issues) == 0 {
		return nil
	}
	sortIssues(issues)
	out := make([]Issue, 0, len(issues))
	for _, iss := range issues {
		if len(out) > 0 && out[len(out)-1] == iss {
			continue
		}
		out = append(out, iss)
	}
	return out
}
