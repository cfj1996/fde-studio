package bizpack

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func loadKpMallForImpact(t *testing.T) *Pack {
	t.Helper()
	p, err := LoadDir(os.DirFS("testdata/kp-mall"))
	if err != nil {
		t.Fatalf("LoadDir(testdata/kp-mall) failed: %v", err)
	}
	return p
}

func baselineEvidenceHashes(p *Pack) map[string]string {
	out := make(map[string]string, len(p.Evidence))
	for _, ev := range p.Evidence {
		out[ev.ID] = ev.ContentHash
	}
	return out
}

func assertStringSliceEqual(t *testing.T, name string, got, want []string) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s is nil; want non-nil empty/populated slice %v", name, want)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s mismatch:\n  got:  %v\n  want: %v", name, got, want)
	}
}

func assertSortedUnique(t *testing.T, name string, items []string) {
	t.Helper()
	if !sort.StringsAreSorted(items) {
		t.Fatalf("%s is not sorted ascending: %v", name, items)
	}
	for i := 1; i < len(items); i++ {
		if items[i] == items[i-1] {
			t.Fatalf("%s contains duplicate %q: %v", name, items[i], items)
		}
	}
}

func TestNormalizeCRLFAndSymbolShift(t *testing.T) {
	shaRe := regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

	javaLines := []string{
		"public class SkuPriceValidator {",
		"    public void validateLevelPrice(BigDecimal level, BigDecimal base) {",
		"        if (level.compareTo(base) > 0) throw new IllegalArgumentException();",
		"    }",
		"}",
	}
	lfContent := []byte(strings.Join(javaLines, "\n") + "\n")
	crlfContent := []byte(strings.Join(javaLines, "\r\n") + "\r\n")

	t.Run("CRLF_and_LF_produce_identical_sha256_hash", func(t *testing.T) {
		lfHash, lfShifted, err := NormalizeAndHashSlice(lfContent, "2-4", "SkuPriceValidator.validateLevelPrice", "")
		if err != nil {
			t.Fatalf("LF NormalizeAndHashSlice error: %v", err)
		}
		crlfHash, crlfShifted, err := NormalizeAndHashSlice(crlfContent, "2-4", "SkuPriceValidator.validateLevelPrice", "")
		if err != nil {
			t.Fatalf("CRLF NormalizeAndHashSlice error: %v", err)
		}
		if lfHash != crlfHash {
			t.Fatalf("LF hash %q != CRLF hash %q", lfHash, crlfHash)
		}
		if !shaRe.MatchString(lfHash) {
			t.Fatalf("hash %q does not match ^sha256:[0-9a-f]{64}$", lfHash)
		}
		if lfShifted || crlfShifted {
			t.Fatalf("expected symbolShifted=false when expectedHash is empty, got lf=%v crlf=%v", lfShifted, crlfShifted)
		}

		// Matching expectedHash must also report symbolShifted == false.
		sameHash, shifted, err := NormalizeAndHashSlice(crlfContent, "2-4", "SkuPriceValidator.validateLevelPrice", lfHash)
		if err != nil {
			t.Fatalf("unexpected error with matching expectedHash: %v", err)
		}
		if sameHash != lfHash || shifted {
			t.Fatalf("expected same hash and symbolShifted=false, got hash=%q shifted=%v", sameHash, shifted)
		}
	})

	t.Run("single_line_range_whole_file_and_invalid_specs", func(t *testing.T) {
		// Single line "2"
		hSingle, shifted, err := NormalizeAndHashSlice(lfContent, "2", "", "")
		if err != nil {
			t.Fatalf("single line '2' error: %v", err)
		}
		hSingleRange, _, err := NormalizeAndHashSlice(crlfContent, "2-2", "", "")
		if err != nil {
			t.Fatalf("range '2-2' error: %v", err)
		}
		if hSingle != hSingleRange || !shaRe.MatchString(hSingle) || shifted {
			t.Fatalf("single line mismatch: hSingle=%q hSingleRange=%q shifted=%v", hSingle, hSingleRange, shifted)
		}

		// Single line "42" on a 50-line file
		var fifty []string
		for i := 1; i <= 50; i++ {
			fifty = append(fifty, "line content")
		}
		h42, _, err := NormalizeAndHashSlice([]byte(strings.Join(fifty, "\n")+"\n"), "42", "", "")
		if err != nil || !shaRe.MatchString(h42) {
			t.Fatalf("line 42 failed: hash=%q err=%v", h42, err)
		}

		// Empty linesSpec -> whole file LF normalized
		hFullLF, _, err := NormalizeAndHashSlice(lfContent, "", "", "")
		if err != nil {
			t.Fatalf("whole file LF error: %v", err)
		}
		hFullCRLF, _, err := NormalizeAndHashSlice(crlfContent, "", "", "")
		if err != nil {
			t.Fatalf("whole file CRLF error: %v", err)
		}
		if hFullLF != hFullCRLF || !shaRe.MatchString(hFullLF) {
			t.Fatalf("whole file hash mismatch: lf=%q crlf=%q", hFullLF, hFullCRLF)
		}

		// Empty file with empty linesSpec succeeds; non-empty spec on empty file fails
		hEmpty, _, err := NormalizeAndHashSlice(nil, "", "", "")
		if err != nil || !shaRe.MatchString(hEmpty) {
			t.Fatalf("empty file whole hash failed: hash=%q err=%v", hEmpty, err)
		}
		if _, _, err := NormalizeAndHashSlice(nil, "1", "", ""); err == nil {
			t.Fatal("expected error for line 1 on empty content")
		}

		invalidSpecs := []string{"0-5", "0", "10-5", "abc", "2-abc", "-2", "2-", "1-2-3", " 2-4", "2-6", "6", "+2"}
		for _, spec := range invalidSpecs {
			if _, _, err := NormalizeAndHashSlice(lfContent, spec, "", ""); err == nil {
				t.Errorf("expected error for invalid linesSpec %q, got nil", spec)
			}
		}
	})

	t.Run("symbol_shift_distinguishes_line_offset_from_semantic_change", func(t *testing.T) {
		origHash, _, err := NormalizeAndHashSlice(lfContent, "2-4", "SkuPriceValidator.validateLevelPrice", "")
		if err != nil {
			t.Fatalf("baseline hash failed: %v", err)
		}

		imports := []string{
			"import java.math.BigDecimal;",
			"import java.util.Objects;",
			"",
		}
		shiftedLines := append(append([]string{}, imports...), javaLines...)
		shiftedLF := []byte(strings.Join(shiftedLines, "\n") + "\n")
		shiftedCRLF := []byte(strings.Join(shiftedLines, "\r\n") + "\r\n")

		// 1) Pure 3-line shift with qualified symbol -> symbolShifted == true, actualHash != origHash
		gotHash, shifted, err := NormalizeAndHashSlice(shiftedLF, "2-4", "SkuPriceValidator.validateLevelPrice", origHash)
		if err != nil {
			t.Fatalf("shifted LF error: %v", err)
		}
		if gotHash == origHash {
			t.Fatalf("expected actualHash at lines 2-4 to differ after inserting 3 imports")
		}
		if !shifted {
			t.Fatalf("expected symbolShifted=true when qualified symbol shifted by 3 lines")
		}

		// 2) Pure 3-line shift on CRLF content with leaf method name -> symbolShifted == true
		_, shiftedLeaf, err := NormalizeAndHashSlice(shiftedCRLF, "2-4", "validateLevelPrice", origHash)
		if err != nil {
			t.Fatalf("shifted CRLF leaf error: %v", err)
		}
		if !shiftedLeaf {
			t.Fatalf("expected symbolShifted=true for CRLF file with leaf symbol")
		}

		// 3) Pure 3-line shift when symbol is inside the slice (e.g. annotation on first line of slice)
		annotated := []string{
			"public class SkuPriceValidator {",
			"    @Override",
			"    public void validateLevelPrice(BigDecimal level, BigDecimal base) {",
			"        if (level.compareTo(base) > 0) throw new IllegalArgumentException();",
			"    }",
			"}",
		}
		annOrigHash, _, err := NormalizeAndHashSlice([]byte(strings.Join(annotated, "\n")+"\n"), "2-5", "SkuPriceValidator.validateLevelPrice", "")
		if err != nil {
			t.Fatalf("annotated baseline error: %v", err)
		}
		annShifted := append(append([]string{}, imports...), annotated...)
		_, annIsShifted, err := NormalizeAndHashSlice([]byte(strings.Join(annShifted, "\n")+"\n"), "2-5", "SkuPriceValidator.validateLevelPrice", annOrigHash)
		if err != nil || !annIsShifted {
			t.Fatalf("expected symbolShifted=true when symbol is inside shifted slice, got shifted=%v err=%v", annIsShifted, err)
		}

		// 4) Real semantic change: 3 imports added AND method body changed -> symbolShifted == false!
		modifiedBody := append([]string{}, shiftedLines...)
		modifiedBody[5] = "        if (level.compareTo(base) >= 0) throw new IllegalArgumentException();"
		modHash, modShifted, err := NormalizeAndHashSlice([]byte(strings.Join(modifiedBody, "\n")+"\n"), "2-4", "SkuPriceValidator.validateLevelPrice", origHash)
		if err != nil {
			t.Fatalf("modified body error: %v", err)
		}
		if modHash == origHash {
			t.Fatal("expected hash mismatch for modified body")
		}
		if modShifted {
			t.Fatal("expected symbolShifted=false when method body actually changed")
		}

		// 5) Symbol deleted / renamed after inserting 3 lines -> symbolShifted == false!
		renamedSym := append([]string{}, shiftedLines...)
		renamedSym[4] = "    public void validateLevelPriceV2(BigDecimal level, BigDecimal base) {"
		_, renamedShifted, err := NormalizeAndHashSlice([]byte(strings.Join(renamedSym, "\n")+"\n"), "2-4", "SkuPriceValidator.validateLevelPrice", origHash)
		if err != nil {
			t.Fatalf("renamed symbol error: %v", err)
		}
		if renamedShifted {
			t.Fatal("expected symbolShifted=false when symbol was renamed/deleted")
		}

		// 6) Non-ASCII doc heading symbol shifted down -> symbolShifted == true
		docOrig := []string{
			"# 文档",
			"## 会员等级价格规则",
			"等级价不得高于原价。",
		}
		docOrigHash, _, err := NormalizeAndHashSlice([]byte(strings.Join(docOrig, "\n")+"\n"), "2-3", "会员等级价格规则", "")
		if err != nil {
			t.Fatalf("doc baseline error: %v", err)
		}
		docShifted := append([]string{"", "版本: v2", ""}, docOrig...)
		_, docIsShifted, err := NormalizeAndHashSlice([]byte(strings.Join(docShifted, "\n")+"\n"), "2-3", "会员等级价格规则", docOrigHash)
		if err != nil || !docIsShifted {
			t.Fatalf("expected symbolShifted=true for non-ASCII doc heading shift, got shifted=%v err=%v", docIsShifted, err)
		}
	})
}

func TestAnalyzeImpactPrecision(t *testing.T) {
	t.Run("no_changes_returns_empty_non_nil_slices", func(t *testing.T) {
		p := loadKpMallForImpact(t)
		hashes := baselineEvidenceHashes(p)
		rep := AnalyzeImpact(p, hashes, nil)

		assertStringSliceEqual(t, "ChangedEvidence", rep.ChangedEvidence, []string{})
		assertStringSliceEqual(t, "MissingEvidence", rep.MissingEvidence, []string{})
		assertStringSliceEqual(t, "ShiftedSymbols", rep.ShiftedSymbols, []string{})
		assertStringSliceEqual(t, "Objects", rep.Objects, []string{})
		assertStringSliceEqual(t, "Operations", rep.Operations, []string{})
		assertStringSliceEqual(t, "Rules", rep.Rules, []string{})

		raw, err := json.Marshal(rep)
		if err != nil {
			t.Fatalf("json.Marshal(ImpactReport) failed: %v", err)
		}
		if strings.Contains(string(raw), "null") {
			t.Fatalf("expected empty JSON arrays instead of null, got: %s", string(raw))
		}
	})

	t.Run("validator_rule_change_hits_only_set_level_price_and_rule", func(t *testing.T) {
		p := loadKpMallForImpact(t)
		hashes := baselineEvidenceHashes(p)
		hashes["mall.ev.sku_price_validator"] = "sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"

		rep := AnalyzeImpact(p, hashes, nil)

		assertStringSliceEqual(t, "ChangedEvidence", rep.ChangedEvidence, []string{"mall.ev.sku_price_validator"})
		assertStringSliceEqual(t, "MissingEvidence", rep.MissingEvidence, []string{})
		assertStringSliceEqual(t, "ShiftedSymbols", rep.ShiftedSymbols, []string{})
		assertStringSliceEqual(t, "Objects", rep.Objects, []string{})
		assertStringSliceEqual(t, "Operations", rep.Operations, []string{"mall.product.set_level_price"})
		assertStringSliceEqual(t, "Rules", rep.Rules, []string{"mall.product.set_level_price#/rules/r_not_exceed_base"})
	})

	t.Run("missing_product_entity_marks_missing_and_object", func(t *testing.T) {
		p := loadKpMallForImpact(t)
		hashes := baselineEvidenceHashes(p)
		delete(hashes, "mall.ev.product_entity")

		rep := AnalyzeImpact(p, hashes, nil)

		assertStringSliceEqual(t, "ChangedEvidence", rep.ChangedEvidence, []string{})
		assertStringSliceEqual(t, "MissingEvidence", rep.MissingEvidence, []string{"mall.ev.product_entity"})
		assertStringSliceEqual(t, "ShiftedSymbols", rep.ShiftedSymbols, []string{})
		assertStringSliceEqual(t, "Objects", rep.Objects, []string{"mall.product"})
		assertStringSliceEqual(t, "Operations", rep.Operations, []string{
			"mall.product.create_basic",
			"mall.product.set_level_price",
			"mall.product.set_tags",
		})
		assertStringSliceEqual(t, "Rules", rep.Rules, []string{})
	})

	t.Run("layer2_and_mapping_evidence_propagates_precisely_to_operations", func(t *testing.T) {
		// 1) Request -> Operation: add a search op consuming mall.product.search
		p := loadKpMallForImpact(t)
		p.Operations = append(p.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.product.list",
			Object:     "mall.product",
			Role:       "query",
			Title:      "查询商品列表",
			Prepare: &PrepareSpec{
				Steps: []PrepareStep{{ID: "page", Call: "mall.product.search"}},
			},
		})
		hashes := baselineEvidenceHashes(p)
		hashes["mall.ev.product_page_ctrl"] = "sha256:abababababababababababababababababababababababababababababababab"

		repReq := AnalyzeImpact(p, hashes, nil)
		assertStringSliceEqual(t, "Request.ChangedEvidence", repReq.ChangedEvidence, []string{"mall.ev.product_page_ctrl"})
		assertStringSliceEqual(t, "Request.Operations", repReq.Operations, []string{"mall.product.list"})
		assertStringSliceEqual(t, "Request.Objects", repReq.Objects, []string{})

		// 2) UploadChannel (via presign_request and direct evidence) -> only mall.product.create_basic
		pUC := loadKpMallForImpact(t)
		hashesUC := baselineEvidenceHashes(pUC)
		hashesUC["mall.ev.oss_policy_ctrl"] = "sha256:cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd"

		repUC := AnalyzeImpact(pUC, hashesUC, nil)
		assertStringSliceEqual(t, "UploadChannel.Operations", repUC.Operations, []string{"mall.product.create_basic"})
		assertStringSliceEqual(t, "UploadChannel.Objects", repUC.Objects, []string{})

		// Direct UploadChannel.Evidence
		pUCDirect := loadKpMallForImpact(t)
		pUCDirect.Evidence = append(pUCDirect.Evidence, Evidence{
			APIVersion:   APIVersionV02,
			Kind:         KindEvidence,
			ID:           "mall.ev.oss_channel_cfg",
			SourceType:   "doc",
			Material:     "kp-docs",
			Locator:      EvidenceLocator{File: "docs/oss.md"},
			ContentHash:  "sha256:1212121212121212121212121212121212121212121212121212121212121212",
			Reproducible: true,
		})
		pUCDirect.UploadChannels[0].Evidence = []string{"mall.ev.oss_channel_cfg"}
		hUCDirect := baselineEvidenceHashes(pUCDirect)
		hUCDirect["mall.ev.oss_channel_cfg"] = "sha256:3434343434343434343434343434343434343434343434343434343434343434"
		repUCDirect := AnalyzeImpact(pUCDirect, hUCDirect, nil)
		assertStringSliceEqual(t, "UploadChannelDirect.Operations", repUCDirect.Operations, []string{"mall.product.create_basic"})

		// 3) ValueSet (via load_request and direct evidence) -> mall.product (Object) & ONLY mall.product.set_tags (Operation)
		pVS := loadKpMallForImpact(t)
		hashesVS := baselineEvidenceHashes(pVS)
		hashesVS["mall.ev.tag_list_ctrl"] = "sha256:efefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefef"

		repVS := AnalyzeImpact(pVS, hashesVS, nil)
		assertStringSliceEqual(t, "ValueSet.Objects", repVS.Objects, []string{"mall.product"})
		assertStringSliceEqual(t, "ValueSet.Operations", repVS.Operations, []string{"mall.product.set_tags"})

		// 4) Mapping -> Operations consuming via Request.Response.ItemMapping AND via CEL mapping_encode
		pMap := loadKpMallForImpact(t)
		pMap.Evidence = append(pMap.Evidence, Evidence{
			APIVersion:   APIVersionV02,
			Kind:         KindEvidence,
			ID:           "mall.ev.sku_wire_map",
			SourceType:   "code",
			Material:     "kp-backend",
			Locator:      EvidenceLocator{File: "src/SkuDTO.java"},
			ContentHash:  "sha256:5656565656565656565656565656565656565656565656565656565656565656",
			Reproducible: true,
		})
		for i := range pMap.Mappings {
			if pMap.Mappings[i].ID == "mall.sku_wire" {
				pMap.Mappings[i].Evidence = []string{"mall.ev.sku_wire_map"}
			}
		}
		pMap.Operations = append(pMap.Operations,
			Operation{
				APIVersion: APIVersionV02,
				Kind:       KindOperation,
				ID:         "mall.sku.list_op",
				Object:     "mall.sku",
				Role:       "query",
				Title:      "查 SKU",
				Prepare: &PrepareSpec{
					Steps: []PrepareStep{{ID: "skus", Call: "mall.sku.list"}},
				},
			},
			Operation{
				APIVersion: APIVersionV02,
				Kind:       KindOperation,
				ID:         "mall.sku.encode_op",
				Object:     "mall.sku",
				Role:       "update",
				Title:      "编码 SKU",
				Commit: &CommitSpec{
					Mode: "direct",
					Call: "mall.product.save_full",
					With: map[string]string{
						"payload": "mapping_encode('mall.sku_wire', input)",
					},
				},
			},
		)
		hMap := baselineEvidenceHashes(pMap)
		hMap["mall.ev.sku_wire_map"] = "sha256:7878787878787878787878787878787878787878787878787878787878787878"
		repMap := AnalyzeImpact(pMap, hMap, nil)
		assertStringSliceEqual(t, "Mapping.Operations", repMap.Operations, []string{"mall.sku.encode_op", "mall.sku.list_op"})

		// 5) Compose propagation: composite op depending on set_level_price is also impacted
		pComp := loadKpMallForImpact(t)
		pComp.Operations = append(pComp.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.product.launch_flow",
			Object:     "mall.product",
			Role:       "compose",
			Title:      "新品发布组合流程",
			Compose: []ComposeStep{
				{ID: "s1", Op: "mall.product.create_basic"},
				{ID: "s2", Op: "mall.product.set_level_price"},
			},
		})
		hComp := baselineEvidenceHashes(pComp)
		hComp["mall.ev.sku_price_validator"] = "sha256:9090909090909090909090909090909090909090909090909090909090909090"
		repComp := AnalyzeImpact(pComp, hComp, nil)
		assertStringSliceEqual(t, "Compose.Operations", repComp.Operations, []string{
			"mall.product.launch_flow",
			"mall.product.set_level_price",
		})
		assertStringSliceEqual(t, "Compose.Rules", repComp.Rules, []string{
			"mall.product.set_level_price#/rules/r_not_exceed_base",
		})
	})

	t.Run("shifted_symbols_isolated_from_changed_missing_and_impacted_targets", func(t *testing.T) {
		p := loadKpMallForImpact(t)
		hashes := baselineEvidenceHashes(p)
		// Line-shifted evidence has a different slice hash at old lines, marked shifted=true.
		hashes["mall.ev.sku_price_validator"] = "sha256:1010101010101010101010101010101010101010101010101010101010101010"
		// Even if omitted from currentHashes, shifted=true must record in ShiftedSymbols and NOT MissingEvidence.
		delete(hashes, "mall.ev.product_entity")

		shifted := map[string]bool{
			"mall.ev.sku_price_validator": true,
			"mall.ev.product_entity":      true,
		}

		rep := AnalyzeImpact(p, hashes, shifted)
		assertStringSliceEqual(t, "ShiftedSymbols", rep.ShiftedSymbols, []string{
			"mall.ev.product_entity",
			"mall.ev.sku_price_validator",
		})
		assertStringSliceEqual(t, "ChangedEvidence", rep.ChangedEvidence, []string{})
		assertStringSliceEqual(t, "MissingEvidence", rep.MissingEvidence, []string{})
		assertStringSliceEqual(t, "Objects", rep.Objects, []string{})
		assertStringSliceEqual(t, "Operations", rep.Operations, []string{})
		assertStringSliceEqual(t, "Rules", rep.Rules, []string{})
	})

	t.Run("sorted_deduped_and_nil_pack_safe", func(t *testing.T) {
		nilRep := AnalyzeImpact(nil, nil, nil)
		assertStringSliceEqual(t, "nil.ChangedEvidence", nilRep.ChangedEvidence, []string{})
		assertStringSliceEqual(t, "nil.MissingEvidence", nilRep.MissingEvidence, []string{})
		assertStringSliceEqual(t, "nil.ShiftedSymbols", nilRep.ShiftedSymbols, []string{})
		assertStringSliceEqual(t, "nil.Objects", nilRep.Objects, []string{})
		assertStringSliceEqual(t, "nil.Operations", nilRep.Operations, []string{})
		assertStringSliceEqual(t, "nil.Rules", nilRep.Rules, []string{})

		// Multiple evidence changes hitting the same operation must be deduplicated and sorted.
		p := loadKpMallForImpact(t)
		hashes := baselineEvidenceHashes(p)
		hashes["mall.ev.sku_price_validator"] = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		hashes["mall.ev.level_price_ctrl"] = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		hashes["mall.ev.product_save_ctrl"] = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
		delete(hashes, "mall.ev.sku_entity")
		delete(hashes, "mall.ev.category_entity")

		rep := AnalyzeImpact(p, hashes, nil)
		assertSortedUnique(t, "ChangedEvidence", rep.ChangedEvidence)
		assertSortedUnique(t, "MissingEvidence", rep.MissingEvidence)
		assertSortedUnique(t, "ShiftedSymbols", rep.ShiftedSymbols)
		assertSortedUnique(t, "Objects", rep.Objects)
		assertSortedUnique(t, "Operations", rep.Operations)
		assertSortedUnique(t, "Rules", rep.Rules)
	})
}

func TestAnalyzeImpactSharedConflictSubjects(t *testing.T) {
	addConflict := func(p *Pack, id, subject, evID string) {
		p.Evidence = append(p.Evidence, Evidence{
			APIVersion:   APIVersionV02,
			Kind:         KindEvidence,
			ID:           evID,
			SourceType:   "code",
			Material:     "kp-backend",
			Locator:      EvidenceLocator{File: "src/Shared.java"},
			ContentHash:  "sha256:1111111111111111111111111111111111111111111111111111111111111111",
			Reproducible: true,
		})
		p.Conflicts = append(p.Conflicts, Conflict{
			APIVersion: APIVersionV02,
			Kind:       KindConflict,
			ID:         id,
			Subject:    subject,
			CodeSays:   ConflictClaim{Text: "code", Evidence: evID},
			DocSays:    ConflictClaim{Text: "doc", Evidence: "mall.ev.level_price_doc"},
			Default:    "code_wins",
			Status:     "resolved",
		})
	}

	t.Run("type_conflict_propagates_to_objects_requests_and_operations", func(t *testing.T) {
		p := loadKpMallForImpact(t)
		p.Shared[0].Types["PriceBundle"] = SchemaDef{
			Type: "object",
			Properties: map[string]SchemaDef{
				"level": {Ref: "type:mall.Level"},
			},
		}
		p.Requests = append(p.Requests, Request{
			APIVersion: APIVersionV02,
			Kind:       KindRequest,
			ID:         "mall.pricing.quote",
			Effect:     "read",
			Method:     "GET",
			Path:       "/admin/pricing/quote",
			Params: &SchemaDef{
				Type: "object",
				Properties: map[string]SchemaDef{
					"bundle": {Ref: "type:mall.PriceBundle"},
				},
			},
		})
		p.Operations = append(p.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.pricing.preview",
			Role:       "get",
			Title:      "报价预览",
			Prepare: &PrepareSpec{
				Steps: []PrepareStep{{ID: "q", Call: "mall.pricing.quote"}},
			},
		})
		addConflict(p, "mall.cf.level_type", "type:mall.Level", "mall.ev.cf_level")
		hashes := baselineEvidenceHashes(p)
		hashes["mall.ev.cf_level"] = "sha256:2222222222222222222222222222222222222222222222222222222222222222"

		rep := AnalyzeImpact(p, hashes, nil)
		assertStringSliceEqual(t, "Type.Operations", rep.Operations, []string{
			"mall.pricing.preview",
			"mall.product.set_level_price",
		})

		// Missing evidence on type:mall.Money must hit objects & operations referencing mall.Money.
		pMoney := loadKpMallForImpact(t)
		addConflict(pMoney, "mall.cf.money_type", "type:mall.Money", "mall.ev.cf_money")
		hMoney := baselineEvidenceHashes(pMoney)
		delete(hMoney, "mall.ev.cf_money")
		repMoney := AnalyzeImpact(pMoney, hMoney, nil)
		assertStringSliceEqual(t, "Money.MissingEvidence", repMoney.MissingEvidence, []string{"mall.ev.cf_money"})
		assertStringSliceEqual(t, "Money.Objects", repMoney.Objects, []string{"mall.product", "mall.sku"})
		assertStringSliceEqual(t, "Money.Operations", repMoney.Operations, []string{
			"mall.product.create_basic",
			"mall.product.set_level_price",
			"mall.product.set_tags",
		})
	})

	t.Run("codec_conflict_propagates_via_mappings_and_cel_codec_calls", func(t *testing.T) {
		p := loadKpMallForImpact(t)
		p.Operations = append(p.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.audit.check_status",
			Role:       "get",
			Title:      "检查状态编解码",
			OutputExpr: "codec_decode('mall.sale_status', 1)",
		})
		addConflict(p, "mall.cf.money_codec", "codec:mall.money_fen", "mall.ev.cf_money_codec")
		hashes := baselineEvidenceHashes(p)
		hashes["mall.ev.cf_money_codec"] = "sha256:3333333333333333333333333333333333333333333333333333333333333333"

		rep := AnalyzeImpact(p, hashes, nil)
		assertStringSliceEqual(t, "Codec.Objects", rep.Objects, []string{"mall.product"})
		assertStringSliceEqual(t, "Codec.Operations", rep.Operations, []string{
			"mall.product.create_basic",
			"mall.product.set_level_price",
			"mall.product.set_tags",
		})

		// Direct CEL codec_decode reference
		p2 := loadKpMallForImpact(t)
		p2.Operations = append(p2.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.audit.check_status",
			Role:       "get",
			Title:      "检查状态编解码",
			OutputExpr: "codec_decode('mall.sale_status', 1)",
		})
		addConflict(p2, "mall.cf.status_codec", "codec:mall.sale_status", "mall.ev.cf_status_codec")
		h2 := baselineEvidenceHashes(p2)
		h2["mall.ev.cf_status_codec"] = "sha256:4444444444444444444444444444444444444444444444444444444444444444"
		rep2 := AnalyzeImpact(p2, h2, nil)
		assertStringSliceEqual(t, "CodecCEL.Operations", rep2.Operations, []string{
			"mall.audit.check_status",
			"mall.product.create_basic",
			"mall.product.set_level_price",
			"mall.product.set_tags",
		})
	})

	t.Run("envelope_conflict_propagates_to_default_and_explicit_requests", func(t *testing.T) {
		p := loadKpMallForImpact(t)
		p.Shared[0].Envelopes["alt_env"] = EnvelopeDef{Success: "true", Data: "resp.body"}
		p.Requests = append(p.Requests, Request{
			APIVersion: APIVersionV02,
			Kind:       KindRequest,
			ID:         "mall.alt.ping",
			Effect:     "read",
			Method:     "GET",
			Path:       "/admin/alt/ping",
			Envelope:   "mall.alt_env",
		})
		p.Operations = append(p.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.alt.check",
			Role:       "get",
			Title:      "外部信封探测",
			Prepare: &PrepareSpec{
				Steps: []PrepareStep{{ID: "p", Call: "mall.alt.ping"}},
			},
		})
		addConflict(p, "mall.cf.alt_env", "envelope:mall.alt_env", "mall.ev.cf_alt_env")
		hashes := baselineEvidenceHashes(p)
		hashes["mall.ev.cf_alt_env"] = "sha256:5555555555555555555555555555555555555555555555555555555555555555"

		rep := AnalyzeImpact(p, hashes, nil)
		assertStringSliceEqual(t, "ExplicitEnv.Operations", rep.Operations, []string{"mall.alt.check"})
		assertStringSliceEqual(t, "ExplicitEnv.Objects", rep.Objects, []string{})

		// Default envelope mall.kp affects operations using requests that inherit defaults.envelope,
		// while leaving mall.alt.check (explicit mall.alt_env, no permission_keys) unaffected.
		pDef := loadKpMallForImpact(t)
		pDef.Shared[0].Envelopes["alt_env"] = EnvelopeDef{Success: "true", Data: "resp.body"}
		pDef.Requests = append(pDef.Requests, Request{
			APIVersion: APIVersionV02,
			Kind:       KindRequest,
			ID:         "mall.alt.ping",
			Effect:     "read",
			Method:     "GET",
			Path:       "/admin/alt/ping",
			Envelope:   "mall.alt_env",
		})
		pDef.Operations = append(pDef.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.alt.check",
			Role:       "get",
			Title:      "外部信封探测",
			Prepare: &PrepareSpec{
				Steps: []PrepareStep{{ID: "p", Call: "mall.alt.ping"}},
			},
		})
		addConflict(pDef, "mall.cf.kp_env", "envelope:mall.kp", "mall.ev.cf_kp_env")
		hDef := baselineEvidenceHashes(pDef)
		hDef["mall.ev.cf_kp_env"] = "sha256:6666666666666666666666666666666666666666666666666666666666666666"
		repDef := AnalyzeImpact(pDef, hDef, nil)
		assertStringSliceEqual(t, "DefaultEnv.Operations", repDef.Operations, []string{
			"mall.product.create_basic",
			"mall.product.set_level_price",
			"mall.product.set_tags",
		})
	})

	t.Run("pagination_conflict_propagates_to_paginated_requests_and_operations", func(t *testing.T) {
		p := loadKpMallForImpact(t)
		p.Operations = append(p.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.product.list",
			Object:     "mall.product",
			Role:       "query",
			Title:      "分页查商品",
			Prepare: &PrepareSpec{
				Steps: []PrepareStep{{ID: "page", Call: "mall.product.search"}},
			},
		})
		addConflict(p, "mall.cf.kp_page", "pagination:mall.kp_post_page", "mall.ev.cf_kp_page")
		hashes := baselineEvidenceHashes(p)
		hashes["mall.ev.cf_kp_page"] = "sha256:7777777777777777777777777777777777777777777777777777777777777777"

		rep := AnalyzeImpact(p, hashes, nil)
		assertStringSliceEqual(t, "Pagination.Operations", rep.Operations, []string{"mall.product.list"})
		assertStringSliceEqual(t, "Pagination.Objects", rep.Objects, []string{})
	})
}

func TestAnalyzeImpactClosureAlignment(t *testing.T) {
	setupMappingPack := func(t *testing.T) (*Pack, map[string]string) {
		t.Helper()
		p := loadKpMallForImpact(t)
		p.Evidence = append(p.Evidence, Evidence{
			APIVersion:   APIVersionV02,
			Kind:         KindEvidence,
			ID:           "mall.ev.custom_map",
			SourceType:   "code",
			Material:     "kp-backend",
			Locator:      EvidenceLocator{File: "src/CustomMap.java"},
			ContentHash:  "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Reproducible: true,
		})
		p.Mappings = append(p.Mappings, Mapping{
			APIVersion: APIVersionV02,
			Kind:       KindMapping,
			ID:         "mall.custom_wire",
			Object:     "mall.category",
			Fields:     map[string]FieldMapping{"id": {Wire: "cid"}},
			Evidence:   []string{"mall.ev.custom_map"},
		})
		p.Shared[0].Exprs["encode_custom"] = ExprMacroDef{
			Params: []ExprParamDef{{Name: "v", Type: "any"}},
			Expr:   "mapping_encode('mall.custom_wire', v)",
		}
		hashes := baselineEvidenceHashes(p)
		hashes["mall.ev.custom_map"] = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		return p, hashes
	}

	t.Run("request_expr_slots_mapping_and_macro_propagation", func(t *testing.T) {
		slots := []struct {
			name string
			mut  func(*Request)
		}{
			{"path_params", func(r *Request) { r.Path = "/admin/x/{k}"; r.PathParams = map[string]string{"k": "mapping_encode('mall.custom_wire', params)"} }},
			{"headers", func(r *Request) { r.Headers = map[string]string{"X-Enc": "encode_custom(params)"} }},
			{"query", func(r *Request) { r.Query = map[string]string{"q": "mapping_decode('mall.custom_wire', params)"} }},
			{"body_fields", func(r *Request) { r.Body = &RequestBody{Fields: map[string]string{"p": "encode_custom(params)"}} }},
			{"body_raw_expr", func(r *Request) { r.Body = &RequestBody{RawExpr: "mapping_encode('mall.custom_wire', params)"} }},
		}
		for _, tc := range slots {
			t.Run(tc.name, func(t *testing.T) {
				p, hashes := setupMappingPack(t)
				req := Request{
					APIVersion: APIVersionV02,
					Kind:       KindRequest,
					ID:         "mall.slot.req",
					Effect:     "read",
					Method:     "GET",
					Path:       "/admin/slot",
				}
				tc.mut(&req)
				p.Requests = append(p.Requests, req)
				p.Operations = append(p.Operations, Operation{
					APIVersion: APIVersionV02,
					Kind:       KindOperation,
					ID:         "mall.slot.op",
					Role:       "get",
					Title:      "槽位操作",
					Prepare:    &PrepareSpec{Steps: []PrepareStep{{ID: "s", Call: "mall.slot.req"}}},
				})
				rep := AnalyzeImpact(p, hashes, nil)
				assertStringSliceEqual(t, tc.name+".Operations", rep.Operations, []string{"mall.slot.op"})
			})
		}
	})

	t.Run("upload_channel_value_set_object_bind_and_preserve_assert", func(t *testing.T) {
		// 1) UploadChannel expr uses mapping via macro -> mall.product.create_basic
		pUC, hUC := setupMappingPack(t)
		pUC.UploadChannels[0].ObjectURLExpr = "encode_custom(resp)"
		repUC := AnalyzeImpact(pUC, hUC, nil)
		assertStringSliceEqual(t, "UCExpr.Operations", repUC.Operations, []string{"mall.product.create_basic"})

		// 2) ValueSet expr uses mapping -> mall.product (Object) & mall.product.set_tags (Operation)
		pVS, hVS := setupMappingPack(t)
		pVS.ValueSets[0].ItemsExpr = "mapping_decode('mall.custom_wire', data)"
		repVS := AnalyzeImpact(pVS, hVS, nil)
		assertStringSliceEqual(t, "VSExpr.Objects", repVS.Objects, []string{"mall.product"})
		assertStringSliceEqual(t, "VSExpr.Operations", repVS.Operations, []string{"mall.product.set_tags"})

		// 3) Object.Relations.Bind uses mapping -> mall.product (Object) & its operations
		pBind, hBind := setupMappingPack(t)
		for i := range pBind.Objects {
			if pBind.Objects[i].ID == "mall.product" {
				rel := pBind.Objects[i].Relations["skus"]
				rel.Bind = map[string]string{"product_id": "encode_custom(self)"}
				pBind.Objects[i].Relations["skus"] = rel
			}
		}
		repBind := AnalyzeImpact(pBind, hBind, nil)
		assertStringSliceEqual(t, "ObjectBind.Objects", repBind.Objects, []string{"mall.product"})
		assertStringSliceEqual(t, "ObjectBind.Operations", repBind.Operations, []string{
			"mall.product.create_basic",
			"mall.product.set_level_price",
			"mall.product.set_tags",
		})

		// 4) Operation.Commit.PreserveAssert uses mapping (via macro) -> only set_tags
		pPA, hPA := setupMappingPack(t)
		for i := range pPA.Operations {
			if pPA.Operations[i].ID == "mall.product.set_tags" {
				pPA.Operations[i].Commit.PreserveAssert = append(
					pPA.Operations[i].Commit.PreserveAssert,
					"encode_custom(before) == encode_custom(after)",
				)
			}
		}
		repPA := AnalyzeImpact(pPA, hPA, nil)
		assertStringSliceEqual(t, "PreserveAssert.Operations", repPA.Operations, []string{"mall.product.set_tags"})
	})

	t.Run("in_scope_relation_target_propagates_to_parent_object_and_ops_while_out_of_scope_does_not", func(t *testing.T) {
		// mall.product -> relations.category -> mall.category (out_of_scope: false)
		p := loadKpMallForImpact(t)
		hashes := baselineEvidenceHashes(p)
		hashes["mall.ev.category_entity"] = "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"

		rep := AnalyzeImpact(p, hashes, nil)
		assertStringSliceEqual(t, "InScopeRel.Objects", rep.Objects, []string{"mall.category", "mall.product"})
		assertStringSliceEqual(t, "InScopeRel.Operations", rep.Operations, []string{
			"mall.product.create_basic",
			"mall.product.set_level_price",
			"mall.product.set_tags",
		})

		// mall.product -> relations.materials -> mall.material (out_of_scope: true) must NOT propagate to mall.product
		pOut := loadKpMallForImpact(t)
		pOut.Evidence = append(pOut.Evidence, Evidence{
			APIVersion:   APIVersionV02,
			Kind:         KindEvidence,
			ID:           "mall.ev.material_entity",
			SourceType:   "code",
			Material:     "kp-backend",
			Locator:      EvidenceLocator{File: "src/Material.java"},
			ContentHash:  "sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
			Reproducible: true,
		})
		pOut.Objects = append(pOut.Objects, Object{
			APIVersion: APIVersionV02,
			Kind:       KindObject,
			ID:         "mall.material",
			Identity:   ObjectIdentity{Key: "id"},
			Evidence:   []string{"mall.ev.material_entity"},
		})
		hOut := baselineEvidenceHashes(pOut)
		hOut["mall.ev.material_entity"] = "sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"

		repOut := AnalyzeImpact(pOut, hOut, nil)
		assertStringSliceEqual(t, "OutOfScopeRel.Objects", repOut.Objects, []string{"mall.material"})
		assertStringSliceEqual(t, "OutOfScopeRel.Operations", repOut.Operations, []string{})
	})
}

