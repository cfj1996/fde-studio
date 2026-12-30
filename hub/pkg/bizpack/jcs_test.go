package bizpack

import (
	"bytes"
	"math"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var sha256DigestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func assertValidDigestFormat(t *testing.T, name, digest string) {
	t.Helper()
	if !sha256DigestRE.MatchString(digest) {
		t.Fatalf("%s = %q, want format sha256:<64 lowercase hex>", name, digest)
	}
}

func reverseSlice[T any](s []T) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}

func TestDigestsDeterministicAcrossOrder(t *testing.T) {
	orig := mustLoadKpMall(t)

	// Add extra resources where kp-mall has only 1 entry so reversing exercises every top-level slice.
	orig.Shared = append(orig.Shared, Shared{
		APIVersion: APIVersionV02,
		Kind:       KindShared,
		ID:         "mall.extra",
		Types:      map[string]SchemaDef{"Note": {Type: "string"}},
	})
	orig.UploadChannels = append(orig.UploadChannels, UploadChannel{
		APIVersion: APIVersionV02,
		Kind:       KindUploadChannel,
		ID:         "mall.doc_upload",
		Style:      "presigned_put",
		Accept:     []string{"application/pdf", "text/plain"},
	})
	orig.ValueSets = append(orig.ValueSets, ValueSet{
		APIVersion:  APIVersionV02,
		Kind:        KindValueSet,
		ID:          "mall.brands",
		LoadRequest: "mall.tag.list_all",
		ValueExpr:   "string(item.id)",
		LabelExpr:   "item.name",
	})
	orig.UISections = append(orig.UISections, UISection{
		APIVersion:       APIVersionV02,
		Kind:             KindUISection,
		ID:               "mall.ui.tags_section",
		ForOperation:     "mall.product.set_tags",
		PreferredSurface: "inline_card",
	})
	orig.Conflicts = append(orig.Conflicts, Conflict{
		APIVersion: APIVersionV02,
		Kind:       KindConflict,
		ID:         "mall.conflict.alpha",
		Subject:    "operation:mall.product.create_basic",
		CodeSays:   ConflictClaim{Text: "code", Evidence: "mall.ev.product_save_ctrl"},
		DocSays:    ConflictClaim{Text: "doc", Evidence: "mall.ev.level_price_doc"},
		Default:    "code",
		Status:     "resolved",
	})
	for i := range orig.Operations {
		if orig.Operations[i].ID == "mall.product.set_level_price" {
			orig.Operations[i].PermissionKeys.AllOf = []string{"price:set", "product:read"}
		}
	}

	// Snapshot caller state before calling CanonicalBundleJSON / ComputeDigests to verify zero mutation.
	origIncludesCopy := slices.Clone(orig.Manifest.Includes)
	origFirstOpID := orig.Operations[0].ID

	canon1, err := CanonicalBundleJSON(orig)
	if err != nil {
		t.Fatalf("CanonicalBundleJSON(orig) error: %v", err)
	}
	digests1, err := ComputeDigests(orig)
	if err != nil {
		t.Fatalf("ComputeDigests(orig) error: %v", err)
	}

	// Verify caller Pack was not mutated in place.
	if !slices.Equal(orig.Manifest.Includes, origIncludesCopy) {
		t.Fatalf("caller Manifest.Includes mutated: got %v, want %v", orig.Manifest.Includes, origIncludesCopy)
	}
	if orig.Operations[0].ID != origFirstOpID {
		t.Fatalf("caller Operations order mutated: got %q, want %q", orig.Operations[0].ID, origFirstOpID)
	}

	assertValidDigestFormat(t, "BundleDigest", digests1.BundleDigest)
	assertValidDigestFormat(t, "SemanticDigest", digests1.SemanticDigest)
	if len(digests1.OperationDigests) != len(orig.Operations) {
		t.Fatalf("OperationDigests count = %d, want %d", len(digests1.OperationDigests), len(orig.Operations))
	}
	for opID, d := range digests1.OperationDigests {
		assertValidDigestFormat(t, "OperationDigests["+opID+"]", d)
	}

	// Build a shuffled copy with reversed order on all unordered slices and different Manifest.Includes.
	shuffled := mustLoadKpMall(t)
	shuffled.Shared = append(shuffled.Shared, Shared{
		APIVersion: APIVersionV02,
		Kind:       KindShared,
		ID:         "mall.extra",
		Types:      map[string]SchemaDef{"Note": {Type: "string"}},
	})
	shuffled.UploadChannels = append(shuffled.UploadChannels, UploadChannel{
		APIVersion: APIVersionV02,
		Kind:       KindUploadChannel,
		ID:         "mall.doc_upload",
		Style:      "presigned_put",
		Accept:     []string{"text/plain", "application/pdf", "text/plain"},
	})
	shuffled.ValueSets = append(shuffled.ValueSets, ValueSet{
		APIVersion:  APIVersionV02,
		Kind:        KindValueSet,
		ID:          "mall.brands",
		LoadRequest: "mall.tag.list_all",
		ValueExpr:   "string(item.id)",
		LabelExpr:   "item.name",
	})
	shuffled.UISections = append(shuffled.UISections, UISection{
		APIVersion:       APIVersionV02,
		Kind:             KindUISection,
		ID:               "mall.ui.tags_section",
		ForOperation:     "mall.product.set_tags",
		PreferredSurface: "inline_card",
	})
	shuffled.Conflicts = append(shuffled.Conflicts, Conflict{
		APIVersion: APIVersionV02,
		Kind:       KindConflict,
		ID:         "mall.conflict.alpha",
		Subject:    "operation:mall.product.create_basic",
		CodeSays:   ConflictClaim{Text: "code", Evidence: "mall.ev.product_save_ctrl"},
		DocSays:    ConflictClaim{Text: "doc", Evidence: "mall.ev.level_price_doc"},
		Default:    "code",
		Status:     "resolved",
	})

	shuffled.Manifest.Includes = []string{"evidence/product.yaml", "ui/level_price.yaml"}
	reverseSlice(shuffled.Manifest.Scope)
	reverseSlice(shuffled.Manifest.Auth.RequiredScopes)
	reverseSlice(shuffled.Shared)
	reverseSlice(shuffled.Requests)
	reverseSlice(shuffled.UploadChannels)
	reverseSlice(shuffled.ValueSets)
	reverseSlice(shuffled.Objects)
	reverseSlice(shuffled.Mappings)
	reverseSlice(shuffled.Operations)
	reverseSlice(shuffled.UISections)
	reverseSlice(shuffled.Evidence)
	reverseSlice(shuffled.Conflicts)
	for i := range shuffled.Operations {
		if shuffled.Operations[i].ID == "mall.product.set_level_price" {
			shuffled.Operations[i].PermissionKeys.AllOf = []string{"product:read", "price:set", "price:set"}
			reverseSlice(shuffled.Operations[i].Evidence)
		}
	}

	canon2, err := CanonicalBundleJSON(shuffled)
	if err != nil {
		t.Fatalf("CanonicalBundleJSON(shuffled) error: %v", err)
	}
	digests2, err := ComputeDigests(shuffled)
	if err != nil {
		t.Fatalf("ComputeDigests(shuffled) error: %v", err)
	}

	if !bytes.Equal(canon1, canon2) {
		t.Fatalf("CanonicalBundleJSON differs after reordering unordered slices")
	}
	if digests1.BundleDigest != digests2.BundleDigest {
		t.Fatalf("BundleDigest changed across order: %s vs %s", digests1.BundleDigest, digests2.BundleDigest)
	}
	if digests1.SemanticDigest != digests2.SemanticDigest {
		t.Fatalf("SemanticDigest changed across order: %s vs %s", digests1.SemanticDigest, digests2.SemanticDigest)
	}
	for opID, d1 := range digests1.OperationDigests {
		if d2 := digests2.OperationDigests[opID]; d1 != d2 {
			t.Fatalf("OperationDigests[%s] changed across order: %s vs %s", opID, d1, d2)
		}
	}

	// Verify semantically ordered slices (e.g. Recommend, Prepare.Steps, Commit.Patch, UIOverrides.Order) are NOT reordered.
	reorderedOrdered := mustLoadKpMall(t)
	for i := range reorderedOrdered.Operations {
		if reorderedOrdered.Operations[i].ID == "mall.product.create_basic" {
			reverseSlice(reorderedOrdered.Operations[i].Recommend)
		}
	}
	baseKp, err := CanonicalBundleJSON(mustLoadKpMall(t))
	if err != nil {
		t.Fatalf("CanonicalBundleJSON(baseKp) error: %v", err)
	}
	modKp, err := CanonicalBundleJSON(reorderedOrdered)
	if err != nil {
		t.Fatalf("CanonicalBundleJSON(reorderedOrdered) error: %v", err)
	}
	if bytes.Equal(baseKp, modKp) {
		t.Fatalf("reordering ordered slice Recommend should change CanonicalBundleJSON, but bytes matched")
	}
}

func TestSemanticVsUIDigestIsolation(t *testing.T) {
	base := mustLoadKpMall(t)
	baseDigests, err := ComputeDigests(base)
	if err != nil {
		t.Fatalf("ComputeDigests(base) error: %v", err)
	}

	t.Run("ui disabled_reason change affects bundle only", func(t *testing.T) {
		p := mustLoadKpMall(t)
		field := p.UISections[0].Overrides.Fields["items"]
		field.Cell.DisabledReason = "已下架商品规格禁止调价（新文案）"
		p.UISections[0].Overrides.Fields["items"] = field

		d, err := ComputeDigests(p)
		if err != nil {
			t.Fatalf("ComputeDigests error: %v", err)
		}
		if d.BundleDigest == baseDigests.BundleDigest {
			t.Fatal("expected BundleDigest to change when UISection.disabled_reason changes")
		}
		if d.SemanticDigest != baseDigests.SemanticDigest {
			t.Fatalf("expected SemanticDigest unchanged: got %s, want %s", d.SemanticDigest, baseDigests.SemanticDigest)
		}
		for opID, want := range baseDigests.OperationDigests {
			if got := d.OperationDigests[opID]; got != want {
				t.Fatalf("expected OperationDigests[%s] unchanged: got %s, want %s", opID, got, want)
			}
		}
	})

	t.Run("conflict resolution note and resolved_at change affects bundle only", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Conflicts[0].Resolution.Note = "更新审批备注"
		p.Conflicts[0].Resolution.ResolvedAt = "2026-12-31T12:34:56Z"

		d, err := ComputeDigests(p)
		if err != nil {
			t.Fatalf("ComputeDigests error: %v", err)
		}
		if d.BundleDigest == baseDigests.BundleDigest {
			t.Fatal("expected BundleDigest to change when Conflict.Resolution changes")
		}
		if d.SemanticDigest != baseDigests.SemanticDigest {
			t.Fatalf("expected SemanticDigest unchanged: got %s, want %s", d.SemanticDigest, baseDigests.SemanticDigest)
		}
		for opID, want := range baseDigests.OperationDigests {
			if got := d.OperationDigests[opID]; got != want {
				t.Fatalf("expected OperationDigests[%s] unchanged: got %s, want %s", opID, got, want)
			}
		}
	})

	t.Run("operation display metadata change affects bundle only", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Manifest.Title = "KP 商城新版标题"
		for i := range p.Operations {
			if p.Operations[i].ID == "mall.product.set_level_price" {
				p.Operations[i].Title = "调整会员等级价"
				p.Operations[i].WhenToUse = "新的使用说明"
				p.Operations[i].Intents.Phrases = append(p.Operations[i].Intents.Phrases, "改会员价")
			}
		}

		d, err := ComputeDigests(p)
		if err != nil {
			t.Fatalf("ComputeDigests error: %v", err)
		}
		if d.BundleDigest == baseDigests.BundleDigest {
			t.Fatal("expected BundleDigest to change when display titles change")
		}
		if d.SemanticDigest != baseDigests.SemanticDigest {
			t.Fatalf("expected SemanticDigest unchanged: got %s, want %s", d.SemanticDigest, baseDigests.SemanticDigest)
		}
	})

	t.Run("operation semantic changes propagate to all three layers", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(p *Pack)
			opID   string
		}{
			{
				name: "rule expr changed",
				opID: "mall.product.set_level_price",
				mutate: func(p *Pack) {
					for i := range p.Operations {
						if p.Operations[i].ID == "mall.product.set_level_price" {
							p.Operations[i].Rules[0].Expr = "size(input.items) > 0"
						}
					}
				},
			},
			{
				name: "input schema changed",
				opID: "mall.product.create_basic",
				mutate: func(p *Pack) {
					for i := range p.Operations {
						if p.Operations[i].ID == "mall.product.create_basic" {
							p.Operations[i].Input.Required = append(p.Operations[i].Input.Required, "images")
						}
					}
				},
			},
			{
				name: "permission_keys changed",
				opID: "mall.product.set_tags",
				mutate: func(p *Pack) {
					for i := range p.Operations {
						if p.Operations[i].ID == "mall.product.set_tags" {
							p.Operations[i].PermissionKeys.AllOf = []string{"product:edit", "tag:bind"}
						}
					}
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p := mustLoadKpMall(t)
				tc.mutate(p)
				d, err := ComputeDigests(p)
				if err != nil {
					t.Fatalf("ComputeDigests error: %v", err)
				}
				if d.BundleDigest == baseDigests.BundleDigest {
					t.Fatal("expected BundleDigest to change")
				}
				if d.SemanticDigest == baseDigests.SemanticDigest {
					t.Fatal("expected SemanticDigest to change")
				}
				if d.OperationDigests[tc.opID] == baseDigests.OperationDigests[tc.opID] {
					t.Fatalf("expected OperationDigests[%s] to change", tc.opID)
				}
			})
		}
	})
}

func TestOperationDigestIsolation(t *testing.T) {
	base := mustLoadKpMall(t)
	baseDigests, err := ComputeDigests(base)
	if err != nil {
		t.Fatalf("ComputeDigests(base) error: %v", err)
	}

	t.Run("modifying set_level_price rule isolates create_basic and set_tags", func(t *testing.T) {
		p := mustLoadKpMall(t)
		for i := range p.Operations {
			if p.Operations[i].ID == "mall.product.set_level_price" {
				p.Operations[i].Rules[0].Expr = "input.items.all(it, decimal(it.price) > decimal('0.00'))"
			}
		}

		d, err := ComputeDigests(p)
		if err != nil {
			t.Fatalf("ComputeDigests error: %v", err)
		}
		if d.OperationDigests["mall.product.set_level_price"] == baseDigests.OperationDigests["mall.product.set_level_price"] {
			t.Fatal("expected set_level_price digest to change")
		}
		if d.OperationDigests["mall.product.create_basic"] != baseDigests.OperationDigests["mall.product.create_basic"] {
			t.Fatal("expected create_basic digest to remain unchanged")
		}
		if d.OperationDigests["mall.product.set_tags"] != baseDigests.OperationDigests["mall.product.set_tags"] {
			t.Fatal("expected set_tags digest to remain unchanged")
		}
	})

	t.Run("modifying shared request save_full updates dependent operations", func(t *testing.T) {
		p := mustLoadKpMall(t)
		for i := range p.Requests {
			if p.Requests[i].ID == "mall.product.save_full" {
				p.Requests[i].Path = "/admin/product/save-v2"
			}
		}

		d, err := ComputeDigests(p)
		if err != nil {
			t.Fatalf("ComputeDigests error: %v", err)
		}
		for _, opID := range []string{"mall.product.create_basic", "mall.product.set_level_price", "mall.product.set_tags"} {
			if d.OperationDigests[opID] == baseDigests.OperationDigests[opID] {
				t.Fatalf("expected OperationDigests[%s] to change after modifying mall.product.save_full", opID)
			}
		}
	})

	t.Run("modifying mall.product object field updates bound operations", func(t *testing.T) {
		p := mustLoadKpMall(t)
		for i := range p.Objects {
			if p.Objects[i].ID == "mall.product" {
				p.Objects[i].Fields["barcode"] = SchemaDef{Type: "string"}
			}
		}

		d, err := ComputeDigests(p)
		if err != nil {
			t.Fatalf("ComputeDigests error: %v", err)
		}
		for _, opID := range []string{"mall.product.create_basic", "mall.product.set_level_price", "mall.product.set_tags"} {
			if d.OperationDigests[opID] == baseDigests.OperationDigests[opID] {
				t.Fatalf("expected OperationDigests[%s] to change after modifying mall.product object", opID)
			}
		}
	})

	t.Run("modifying shared type Level only affects operations referencing Level", func(t *testing.T) {
		p := mustLoadKpMall(t)
		lvl := p.Shared[0].Types["Level"]
		lvl.Enum = []any{"normal", "vip", "svip", "vvip"}
		p.Shared[0].Types["Level"] = lvl

		d, err := ComputeDigests(p)
		if err != nil {
			t.Fatalf("ComputeDigests error: %v", err)
		}
		if d.OperationDigests["mall.product.set_level_price"] == baseDigests.OperationDigests["mall.product.set_level_price"] {
			t.Fatal("expected set_level_price digest to change after modifying type:mall.Level")
		}
		if d.OperationDigests["mall.product.create_basic"] != baseDigests.OperationDigests["mall.product.create_basic"] {
			t.Fatal("expected create_basic digest to remain unchanged when type:mall.Level changes")
		}
	})

	t.Run("modifying upload_channel only affects operations referencing it", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.UploadChannels[0].MaxMB = 10

		d, err := ComputeDigests(p)
		if err != nil {
			t.Fatalf("ComputeDigests error: %v", err)
		}
		if d.OperationDigests["mall.product.create_basic"] == baseDigests.OperationDigests["mall.product.create_basic"] {
			t.Fatal("expected create_basic digest to change after modifying mall.product_image_oss")
		}
		if d.OperationDigests["mall.product.set_level_price"] != baseDigests.OperationDigests["mall.product.set_level_price"] {
			t.Fatal("expected set_level_price digest to remain unchanged when upload_channel changes")
		}
		if d.OperationDigests["mall.product.set_tags"] != baseDigests.OperationDigests["mall.product.set_tags"] {
			t.Fatal("expected set_tags digest to remain unchanged when upload_channel changes")
		}
	})

	t.Run("compose operation transitively tracks child operation changes", func(t *testing.T) {
		makeWithCompose := func(tagLimit int) *Pack {
			p := mustLoadKpMall(t)
			for i := range p.Operations {
				if p.Operations[i].ID == "mall.product.set_tags" {
					if tagLimit > 0 {
						p.Operations[i].Rules[0].Expr = "size(input.tag_ids) <= 20"
					}
				}
			}
			p.Operations = append(p.Operations, Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.product.quick_tag",
				Object:         "mall.product",
				Role:           "action",
				Title:          "快捷打标",
				PermissionKeys: PermissionKeySet{AllOf: []string{"product:edit"}},
				Confirm:        "required",
				Compose: []ComposeStep{
					{ID: "s1", Op: "mall.product.set_tags"},
				},
			})
			return p
		}

		d1, err := ComputeDigests(makeWithCompose(0))
		if err != nil {
			t.Fatalf("ComputeDigests(1) error: %v", err)
		}
		d2, err := ComputeDigests(makeWithCompose(20))
		if err != nil {
			t.Fatalf("ComputeDigests(2) error: %v", err)
		}
		if d1.OperationDigests["mall.product.quick_tag"] == d2.OperationDigests["mall.product.quick_tag"] {
			t.Fatal("expected compose operation digest to change when child operation rule changes")
		}
		if d1.OperationDigests["mall.product.create_basic"] != d2.OperationDigests["mall.product.create_basic"] {
			t.Fatal("expected create_basic digest unchanged")
		}
	})

	t.Run("modifying shared macro updates operation calling it", func(t *testing.T) {
		makeWithMacro := func(macroExpr string) *Pack {
			p := mustLoadKpMall(t)
			m := p.Shared[0].Exprs["match_sku_by_name"]
			m.Expr = macroExpr
			p.Shared[0].Exprs["match_sku_by_name"] = m
			for i := range p.Operations {
				if p.Operations[i].ID == "mall.product.set_level_price" {
					p.Operations[i].Rules = append(p.Operations[i].Rules, RuleDef{
						ID:      "r_macro_check",
						Expr:    "size(match_sku_by_name(prepare.product.skus, '默认')) >= 0",
						Message: "ok",
					})
				}
			}
			return p
		}

		d1, err := ComputeDigests(makeWithMacro("skus.filter(s, s.name == target_name)"))
		if err != nil {
			t.Fatalf("ComputeDigests(1) error: %v", err)
		}
		d2, err := ComputeDigests(makeWithMacro("skus.filter(s, s.name != target_name)"))
		if err != nil {
			t.Fatalf("ComputeDigests(2) error: %v", err)
		}
		if d1.OperationDigests["mall.product.set_level_price"] == d2.OperationDigests["mall.product.set_level_price"] {
			t.Fatal("expected set_level_price digest to change when referenced macro changes")
		}
		if d1.OperationDigests["mall.product.create_basic"] != d2.OperationDigests["mall.product.create_basic"] {
			t.Fatal("expected create_basic digest unchanged when unreferenced macro changes")
		}
	})
}

func TestDeriveFeaturesAuto(t *testing.T) {
	t.Run("kp-mall sample pack", func(t *testing.T) {
		p := mustLoadKpMall(t)
		got := DeriveFeatures(p)

		if !slices.IsSorted(got) {
			t.Fatalf("DeriveFeatures not sorted: %v", got)
		}
		for i := 1; i < len(got); i++ {
			if got[i] == got[i-1] {
				t.Fatalf("DeriveFeatures contains duplicate %q: %v", got[i], got)
			}
		}

		wantContains := []string{
			"commit.read_modify_write",
			"mapping.codecs",
			"object.tree",
			"ui.side_panel",
			"ui.table_editor",
			"upload.post_policy",
			"value_set.remote",
		}
		for _, feat := range wantContains {
			if !slices.Contains(got, feat) {
				t.Fatalf("DeriveFeatures(kp-mall) = %v, missing %q", got, feat)
			}
		}
	})

	t.Run("comprehensive widgets upload styles surfaces and compose", func(t *testing.T) {
		p := &Pack{
			UploadChannels: []UploadChannel{
				{ID: "a.u1", Style: "post_policy"},
				{ID: "a.u2", Style: "multipart_proxy"},
				{ID: "a.u3", Style: "presigned_put"},
				{ID: "a.u4", Style: "post_policy"}, // duplicate
			},
			Operations: []Operation{
				{
					ID:     "a.op.rmw",
					Commit: &CommitSpec{Mode: "read_modify_write", Call: "a.req.save"},
				},
				{
					ID:      "a.op.combo",
					Compose: []ComposeStep{{ID: "s1", Op: "a.op.rmw"}},
				},
			},
			UISections: []UISection{
				{
					ID:               "a.ui.1",
					ForOperation:     "a.op.rmw",
					PreferredSurface: "side_panel",
					Overrides: &UIOverrides{
						Fields: map[string]UIFieldOverride{
							"f1": {Widget: "table_editor"},
							"f2": {Widget: "spec_matrix"},
							"f3": {Widget: "tree_select"},
							"f4": {Widget: "remote_select"},
							"f5": {Widget: "media_gallery"},
							"f6": {Widget: "block_editor"},
						},
					},
				},
				{
					ID:               "a.ui.2",
					ForOperation:     "a.op.combo",
					PreferredSurface: "hosted_view",
				},
				{
					ID:               "a.ui.3",
					ForOperation:     "a.op.other",
					PreferredSurface: "inline_card",
				},
			},
		}

		got := DeriveFeatures(p)
		want := []string{
			"commit.compose",
			"commit.read_modify_write",
			"ui.block_editor",
			"ui.hosted_view",
			"ui.inline_card",
			"ui.media_gallery",
			"ui.remote_select",
			"ui.side_panel",
			"ui.spec_matrix",
			"ui.table_editor",
			"ui.tree_select",
			"upload.multipart_proxy",
			"upload.post_policy",
			"upload.presigned_put",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("DeriveFeatures(comprehensive) =\n  got:  %v\n  want: %v", got, want)
		}
	})

	t.Run("nil pack safe", func(t *testing.T) {
		got := DeriveFeatures(nil)
		if len(got) != 0 {
			t.Fatalf("DeriveFeatures(nil) = %v, want empty", got)
		}
	})
}

func TestJCSCanonicalizationSpec(t *testing.T) {
	t.Run("nil pack returns error without panic", func(t *testing.T) {
		if _, err := CanonicalBundleJSON(nil); err == nil {
			t.Fatal("CanonicalBundleJSON(nil) expected error, got nil")
		}
		if _, err := ComputeDigests(nil); err == nil {
			t.Fatal("ComputeDigests(nil) expected error, got nil")
		}
	})

	t.Run("RFC 8785 UTF-16 code unit key ordering", func(t *testing.T) {
		// RFC 8785 §3.2.3: U+1F600 (UTF-16 0xD83D 0xDE00) MUST sort before U+FB33 (UTF-16 0xFB33),
		// even though UTF-8 / code-point order puts U+FB33 before U+1F600.
		input := map[string]any{
			"\ufb33":     "hebrew",
			"\U0001f600": "emoji",
			"€":          "euro",
			"1":          "one",
			"\r":         "cr",
		}
		got, err := marshalJCS(input)
		if err != nil {
			t.Fatalf("marshalJCS error: %v", err)
		}
		want := `{"\r":"cr","1":"one","€":"euro","😀":"emoji","דּ":"hebrew"}`
		if string(got) != want {
			t.Fatalf("UTF-16 key sort mismatch:\n  got:  %s\n  want: %s", string(got), want)
		}
	})

	t.Run("html characters not escaped and control chars lowercase hex", func(t *testing.T) {
		input := map[string]any{
			"expr": "a <= b && c > d",
			"ctrl": "\x00\b\f\n\r\t\x1f\"\\",
		}
		got, err := marshalJCS(input)
		if err != nil {
			t.Fatalf("marshalJCS error: %v", err)
		}
		want := `{"ctrl":"\u0000\b\f\n\r\t\u001f\"\\","expr":"a <= b && c > d"}`
		if string(got) != want {
			t.Fatalf("string encoding mismatch:\n  got:  %s\n  want: %s", string(got), want)
		}
		if strings.Contains(string(got), `\u003c`) || strings.Contains(string(got), `\u003e`) || strings.Contains(string(got), `\u0026`) {
			t.Fatalf("HTML characters must not be escaped: %s", string(got))
		}

		// Also verify on real kp-mall CanonicalBundleJSON output (contains <= and &&).
		kpCanon, err := CanonicalBundleJSON(mustLoadKpMall(t))
		if err != nil {
			t.Fatalf("CanonicalBundleJSON(kp-mall) error: %v", err)
		}
		if strings.Contains(string(kpCanon), `\u003c`) || strings.Contains(string(kpCanon), `\u003e`) || strings.Contains(string(kpCanon), `\u0026`) {
			t.Fatalf("CanonicalBundleJSON escaped HTML chars")
		}
		if !strings.Contains(string(kpCanon), "<=") || !strings.Contains(string(kpCanon), "&&") {
			t.Fatalf("expected raw <= and && in CanonicalBundleJSON(kp-mall)")
		}
	})

	t.Run("RFC 8785 number normalization", func(t *testing.T) {
		negZero := math.Copysign(0, -1)
		cases := []struct {
			in   any
			want string
		}{
			{negZero, "0"},
			{0.0, "0"},
			{1.0, "1"},
			{4.50, "4.5"},
			{1e21, "1e+21"},
			{1e-6, "0.000001"},
			{1e-7, "1e-7"},
			{2e-3, "0.002"},
			{333333333.33333329, "333333333.3333333"},
			{1e30, "1e+30"},
			{1e-27, "1e-27"},
		}
		for _, tc := range cases {
			got, err := marshalJCS(tc.in)
			if err != nil {
				t.Fatalf("marshalJCS(%v) error: %v", tc.in, err)
			}
			if string(got) != tc.want {
				t.Fatalf("marshalJCS(%v) = %s, want %s", tc.in, string(got), tc.want)
			}
		}
		// Scientific-notation float 1e20 (contains 'e') formats per ES2015 n==21 rule without exponent.
		var numBuf bytes.Buffer
		if err := writeJCSNumber(&numBuf, "1e20"); err != nil {
			t.Fatalf("writeJCSNumber(1e20) error: %v", err)
		}
		if numBuf.String() != "100000000000000000000" {
			t.Fatalf("writeJCSNumber(1e20) = %s, want 100000000000000000000", numBuf.String())
		}
	})

	t.Run("rejects NaN and Inf", func(t *testing.T) {
		for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			if _, err := marshalJCS(bad); err == nil {
				t.Fatalf("marshalJCS(%v) expected error, got nil", bad)
			}
			p := mustLoadKpMall(t)
			v := bad
			f := p.Objects[0].Fields["version"]
			f.Minimum = &v
			p.Objects[0].Fields["version"] = f
			if _, err := CanonicalBundleJSON(p); err == nil {
				t.Fatalf("CanonicalBundleJSON with Minimum=%v expected error, got nil", bad)
			}
		}
	})
}
