package bizpack

import (
	"strings"
	"testing"
)

func TestKpMallPublishable(t *testing.T) {
	p := mustLoadKpMall(t)

	// Sanity-check that kp-mall indeed exercises inferred rule r_svip_le_vip (no evidence, confirmed_by: dev@kp).
	foundInferredRule := false
	for _, op := range p.Operations {
		if op.ID == "mall.product.set_level_price" {
			for _, r := range op.Rules {
				if r.ID == "r_svip_le_vip" {
					if len(r.Evidence) != 0 || strings.TrimSpace(r.ConfirmedBy) == "" {
						t.Fatalf("expected r_svip_le_vip to have no evidence and non-empty confirmed_by, got evidence=%v confirmed_by=%q",
							r.Evidence, r.ConfirmedBy)
					}
					foundInferredRule = true
				}
			}
		}
	}
	if !foundInferredRule {
		t.Fatal("expected rule r_svip_le_vip in mall.product.set_level_price")
	}

	issues := CheckPublishable(p, nil)
	if len(issues) != 0 {
		t.Fatalf("CheckPublishable(kp-mall, nil) expected 0 issues, got %d: %+v", len(issues), issues)
	}
}

func TestOpenConflictBlocks(t *testing.T) {
	for _, badStatus := range []string{"open", "", "pending", "OPEN", " resolved "} {
		t.Run("status_"+badStatus, func(t *testing.T) {
			p := mustLoadKpMall(t)
			if len(p.Conflicts) == 0 {
				t.Fatal("expected at least one conflict in kp-mall")
			}
			conflictID := p.Conflicts[0].ID
			p.Conflicts[0].Status = badStatus
			if badStatus == "open" {
				p.Conflicts[0].Resolution = nil
			}

			issues := CheckPublishable(p, nil)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeConflictOpen, "conflicts["+conflictID+"]")
		})
	}
}

func TestResolutionIncompleteBlocks(t *testing.T) {
	t.Run("nil resolution", func(t *testing.T) {
		p := mustLoadKpMall(t)
		cfID := p.Conflicts[0].ID
		p.Conflicts[0].Status = "resolved"
		p.Conflicts[0].Resolution = nil

		issues := CheckPublishable(p, nil)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeResolutionIncomplete, "conflicts["+cfID+"].resolution")
	})

	t.Run("invalid adopted enum", func(t *testing.T) {
		for _, badAdopted := range []string{"", "both", "custom", "CODE", " code "} {
			p := mustLoadKpMall(t)
			cfID := p.Conflicts[0].ID
			p.Conflicts[0].Resolution.Adopted = badAdopted

			issues := CheckPublishable(p, nil)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeResolutionIncomplete, "conflicts["+cfID+"].resolution.adopted")
		}
	})

	t.Run("valid adopted doc and fractional RFC3339 pass", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Conflicts[0].Resolution.Adopted = "doc"
		p.Conflicts[0].Resolution.ResolvedAt = "2026-12-30T08:30:00.123456+08:00"

		if issues := CheckPublishable(p, nil); len(issues) != 0 {
			t.Fatalf("expected adopted=doc with valid RFC3339 offset to pass, got %+v", issues)
		}
	})

	t.Run("empty or whitespace resolved_by", func(t *testing.T) {
		for _, badBy := range []string{"", "   ", "\t\n"} {
			p := mustLoadKpMall(t)
			cfID := p.Conflicts[0].ID
			p.Conflicts[0].Resolution.ResolvedBy = badBy

			issues := CheckPublishable(p, nil)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeResolutionIncomplete, "conflicts["+cfID+"].resolution.resolved_by")
		}
	})

	t.Run("empty or invalid RFC3339 resolved_at", func(t *testing.T) {
		for _, badAt := range []string{"", "   ", "2026-12-30", "2026/12/30 00:00:00", "not-a-time", " 2026-12-30T00:00:00Z "} {
			p := mustLoadKpMall(t)
			cfID := p.Conflicts[0].ID
			p.Conflicts[0].Resolution.ResolvedAt = badAt

			issues := CheckPublishable(p, nil)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeResolutionIncomplete, "conflicts["+cfID+"].resolution.resolved_at")
		}
	})

	t.Run("zero-value RFC3339 resolved_at rejected", func(t *testing.T) {
		zeroTimestamps := []string{
			"0001-01-01T00:00:00Z",
			"0001-01-01T08:00:00+08:00",
			"0001-01-01T00:00:00+08:00",
			"0001-12-31T23:59:59Z",
		}
		for _, badAt := range zeroTimestamps {
			p := mustLoadKpMall(t)
			cfID := p.Conflicts[0].ID
			p.Conflicts[0].Resolution.ResolvedAt = badAt

			issues := CheckPublishable(p, nil)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeResolutionIncomplete, "conflicts["+cfID+"].resolution.resolved_at")
		}
	})
}

func TestInferredOperationAndRuleRequireConfirmedBy(t *testing.T) {
	t.Run("operation without evidence requires non-empty confirmed_by", func(t *testing.T) {
		p := mustLoadKpMall(t)
		targetIdx := -1
		for i := range p.Operations {
			if p.Operations[i].ID == "mall.product.create_basic" {
				targetIdx = i
				break
			}
		}
		if targetIdx < 0 {
			t.Fatal("operation mall.product.create_basic not found")
		}

		p.Operations[targetIdx].Evidence = nil
		p.Operations[targetIdx].ConfirmedBy = "   "

		issues := CheckPublishable(p, nil)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeEvidenceMissing, "operations[mall.product.create_basic].evidence")

		p.Operations[targetIdx].ConfirmedBy = "pm@kp"
		if issues := CheckPublishable(p, nil); len(issues) != 0 {
			t.Fatalf("expected non-empty operation confirmed_by to pass publish gate, got %+v", issues)
		}
	})

	t.Run("rule without evidence requires non-empty confirmed_by", func(t *testing.T) {
		p := mustLoadKpMall(t)
		opIdx, ruleIdx := -1, -1
		for i := range p.Operations {
			if p.Operations[i].ID == "mall.product.set_level_price" {
				opIdx = i
				for j := range p.Operations[i].Rules {
					if p.Operations[i].Rules[j].ID == "r_svip_le_vip" {
						ruleIdx = j
						break
					}
				}
			}
		}
		if opIdx < 0 || ruleIdx < 0 {
			t.Fatal("rule mall.product.set_level_price#/rules/r_svip_le_vip not found")
		}

		p.Operations[opIdx].Rules[ruleIdx].Evidence = nil
		p.Operations[opIdx].Rules[ruleIdx].ConfirmedBy = " \t "

		issues := CheckPublishable(p, nil)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeEvidenceMissing, "operations[mall.product.set_level_price].rules[r_svip_le_vip].evidence")

		p.Operations[opIdx].Rules[ruleIdx].ConfirmedBy = "dev@kp"
		if issues := CheckPublishable(p, nil); len(issues) != 0 {
			t.Fatalf("expected non-empty rule confirmed_by to pass publish gate, got %+v", issues)
		}
	})
}

func TestNonReproducibleEvidenceRequiresApproval(t *testing.T) {
	t.Run("referenced non-reproducible evidence blocks until approved", func(t *testing.T) {
		p := mustLoadKpMall(t)
		const evID = "mall.ev.level_price_doc"
		found := false
		for i := range p.Evidence {
			if p.Evidence[i].ID == evID {
				p.Evidence[i].Reproducible = false
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("evidence %q not found in kp-mall", evID)
		}

		// nil map blocks
		issues := CheckPublishable(p, nil)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeUnapprovedLocalEv, "evidence["+evID+"]")

		// empty or whitespace approver blocks
		for _, blank := range []string{"", "   ", "\t\n"} {
			issues = CheckPublishable(p, map[string]string{evID: blank})
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeUnapprovedLocalEv, "evidence["+evID+"]")
		}

		// non-empty approver allows publishing
		if issues := CheckPublishable(p, map[string]string{evID: "lead@kp"}); len(issues) != 0 {
			t.Fatalf("expected approved local evidence to pass publish gate, got %+v", issues)
		}
	})

	t.Run("unreferenced non-reproducible evidence does not require approval", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Evidence = append(p.Evidence, Evidence{
			APIVersion:   APIVersionV02,
			Kind:         KindEvidence,
			ID:           "mall.ev.unused_local_note",
			SourceType:   "doc",
			Material:     "local-scratch",
			Locator:      EvidenceLocator{File: "notes/draft.md"},
			ContentHash:  "sha256:" + strings.Repeat("f", 64),
			Reproducible: false,
		})

		if issues := CheckPublishable(p, nil); len(issues) != 0 {
			t.Fatalf("expected unreferenced non-reproducible evidence not to block publish, got %+v", issues)
		}
	})

	t.Run("non-reproducible evidence cited by upload_channel value_set or mapping requires approval", func(t *testing.T) {
		p := mustLoadKpMall(t)
		const localEvID = "mall.ev.local_har"
		p.Evidence = append(p.Evidence, Evidence{
			APIVersion:   APIVersionV02,
			Kind:         KindEvidence,
			ID:           localEvID,
			SourceType:   "har_probe",
			Material:     "local-har",
			Locator:      EvidenceLocator{File: "captures/oss.har"},
			ContentHash:  "sha256:" + strings.Repeat("c", 64),
			Reproducible: false,
		})
		p.UploadChannels[0].Evidence = []string{localEvID}
		p.ValueSets[0].Evidence = []string{localEvID}
		p.Mappings[0].Evidence = []string{localEvID}

		issues := CheckPublishable(p, nil)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeUnapprovedLocalEv, "evidence["+localEvID+"].reproducible")

		if issues := CheckPublishable(p, map[string]string{localEvID: "arch@kp"}); len(issues) != 0 {
			t.Fatalf("expected approval to unblock upload_channel/value_set/mapping citation, got %+v", issues)
		}
	})

	t.Run("non-reproducible evidence cited only by conflict code_says or doc_says requires approval", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			evID   string
			attach func(cf *Conflict, evID string)
		}{
			{
				name: "code_says_only",
				evID: "mall.ev.local_conflict_code",
				attach: func(cf *Conflict, evID string) {
					cf.CodeSays.Evidence = evID
				},
			},
			{
				name: "doc_says_only",
				evID: "mall.ev.local_conflict_doc",
				attach: func(cf *Conflict, evID string) {
					cf.DocSays.Evidence = evID
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p := mustLoadKpMall(t)
				p.Evidence = append(p.Evidence, Evidence{
					APIVersion:   APIVersionV02,
					Kind:         KindEvidence,
					ID:           tc.evID,
					SourceType:   "doc",
					Material:     "local-conflict-notes",
					Locator:      EvidenceLocator{File: "notes/conflict.md"},
					ContentHash:  "sha256:" + strings.Repeat("d", 64),
					Reproducible: false,
				})
				tc.attach(&p.Conflicts[0], tc.evID)

				issues := CheckPublishable(p, nil)
				assertIssuesSorted(t, issues)
				requireIssue(t, issues, CodeUnapprovedLocalEv, "evidence["+tc.evID+"].reproducible")

				if issues := CheckPublishable(p, map[string]string{tc.evID: "lead@kp"}); len(issues) != 0 {
					t.Fatalf("expected approval to unblock %s citation, got %+v", tc.name, issues)
				}
			})
		}
	})
}

func TestValidateIssuesPropagateToPublishGate(t *testing.T) {
	t.Run("nil pack is handled safely without panic", func(t *testing.T) {
		issues := CheckPublishable(nil, nil)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeInvalidID, "manifest")
	})

	t.Run("semantic validate errors propagate sorted and deduplicated", func(t *testing.T) {
		p := mustLoadKpMall(t)
		// Trigger Validate errors:
		// 1. Write operation without confirm: required -> CodeConfirmRequired
		p.Operations[0].Confirm = ""
		// 2. POST read request without evidence -> CodeEvidenceMissing from Validate
		for i := range p.Requests {
			if p.Requests[i].ID == "mall.product.search" {
				p.Requests[i].Evidence = nil
			}
		}
		// 3. Also trigger a gate-only error -> CodeConflictOpen
		p.Conflicts[0].Status = "open"

		issues := CheckPublishable(p, nil)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeConfirmRequired, "operations["+p.Operations[0].ID+"].confirm")
		requireIssue(t, issues, CodeEvidenceMissing, "requests[mall.product.search].evidence")
		requireIssue(t, issues, CodeConflictOpen, "conflicts["+p.Conflicts[0].ID+"]")

		seen := make(map[Issue]bool, len(issues))
		for _, iss := range issues {
			if seen[iss] {
				t.Fatalf("duplicate issue returned by CheckPublishable: %+v", iss)
			}
			seen[iss] = true
		}
	})
}

func TestEvidenceIntegrityOnPublish(t *testing.T) {
	t.Run("all five protocol source_type enums accepted", func(t *testing.T) {
		for _, validType := range []string{"code", "doc", "openapi", "db_schema", "har_probe"} {
			p := mustLoadKpMall(t)
			p.Evidence[0].SourceType = validType
			if issues := CheckPublishable(p, nil); len(issues) != 0 {
				t.Fatalf("expected source_type=%q to pass, got %+v", validType, issues)
			}
		}
	})

	t.Run("invalid or missing source_type rejected", func(t *testing.T) {
		for _, badType := range []string{"", "CODE", "git", "sql", " code "} {
			p := mustLoadKpMall(t)
			evID := p.Evidence[0].ID
			p.Evidence[0].SourceType = badType

			issues := CheckPublishable(p, nil)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeEvidenceMissing, "evidence["+evID+"].source_type")
		}
	})

	t.Run("missing or whitespace material rejected", func(t *testing.T) {
		for _, badMat := range []string{"", "   ", "\t\n"} {
			p := mustLoadKpMall(t)
			evID := p.Evidence[0].ID
			p.Evidence[0].Material = badMat

			issues := CheckPublishable(p, nil)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeEvidenceMissing, "evidence["+evID+"].material")
		}
	})

	t.Run("missing or malformed content_hash rejected", func(t *testing.T) {
		badHashes := []string{
			"",
			"sha256:",
			"sha256:1234",
			"sha256:" + strings.Repeat("a", 63),
			"sha256:" + strings.Repeat("a", 65),
			"sha256:" + strings.Repeat("A", 64),
			"sha256:" + strings.Repeat("g", 64),
			"md5:" + strings.Repeat("a", 64),
			" sha256:" + strings.Repeat("a", 64),
		}
		for _, badHash := range badHashes {
			p := mustLoadKpMall(t)
			evID := p.Evidence[0].ID
			p.Evidence[0].ContentHash = badHash

			issues := CheckPublishable(p, nil)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeEvidenceMissing, "evidence["+evID+"].content_hash")
		}
	})

	t.Run("unsafe material with whitespace or path separators rejected", func(t *testing.T) {
		badMaterials := []string{
			" kp-backend",
			"kp-backend ",
			"\tkp-backend",
			"/Users/dev/kp-backend",
			"repo/sub",
			`repo\sub`,
			"../kp-backend",
			"kp..backend",
			"C:kp-backend",
			"file://kp-backend",
		}
		for _, badMat := range badMaterials {
			p := mustLoadKpMall(t)
			evID := p.Evidence[0].ID
			p.Evidence[0].Material = badMat

			issues := CheckPublishable(p, nil)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeUnsafePath, "evidence["+evID+"].material")
		}
	})

	t.Run("missing or whitespace locator.file rejected", func(t *testing.T) {
		for _, blank := range []string{"", "   ", "\t\n"} {
			p := mustLoadKpMall(t)
			evID := p.Evidence[0].ID
			p.Evidence[0].Locator.File = blank

			issues := CheckPublishable(p, nil)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeEvidenceMissing, "evidence["+evID+"].locator.file")
		}
	})

	t.Run("unsafe locator.file rejected", func(t *testing.T) {
		badFiles := []string{
			" src/a.go",
			"src/a.go ",
			"\tsrc/a.go",
			"src/\x00a.go",
			"src/a\nb.go",
			"src/\xffa.go",
			"/etc/passwd",
			`src\main.go`,
			"src//main.go",
			`C:\repo\a.go`,
			"C:/repo/a.go",
			"file:///etc/passwd",
			".",
			"..",
			"./src/a.go",
			"../secret.env",
			"src/./a.go",
			"src/../a.go",
			"src/a/.",
			"src/a/..",
		}
		for _, badFile := range badFiles {
			p := mustLoadKpMall(t)
			evID := p.Evidence[0].ID
			p.Evidence[0].Locator.File = badFile

			issues := CheckPublishable(p, nil)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeUnsafePath, "evidence["+evID+"].locator.file")
		}
	})

	t.Run("valid relative locator.file accepted", func(t *testing.T) {
		validFiles := []string{
			"README.md",
			"src/main/java/App.java",
			"docs/v1.0/spec..final.md",
		}
		for _, validFile := range validFiles {
			p := mustLoadKpMall(t)
			p.Evidence[0].Locator.File = validFile

			if issues := CheckPublishable(p, nil); len(issues) != 0 {
				t.Fatalf("expected relative locator.file %q to pass, got %+v", validFile, issues)
			}
		}
	})
}
