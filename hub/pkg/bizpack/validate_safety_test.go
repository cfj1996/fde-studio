package bizpack

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func TestDiamondComposeLinearComplexity(t *testing.T) {
	p := mustLoadKpMall(t)

	const layers = 40
	// Leaf read-only operation + 40 layers of 2-branch diamond compose DAG (2^40 paths if unmemoized).
	p.Operations = append(p.Operations, Operation{
		APIVersion:     APIVersionV02,
		Kind:           KindOperation,
		ID:             "mall.diamond.leaf_read",
		Object:         "mall.product",
		Role:           "get",
		Title:          "底层读叶子",
		PermissionKeys: PermissionKeySet{AllOf: []string{"product:view"}},
	})

	prevLeft := "mall.diamond.leaf_read"
	prevRight := "mall.diamond.leaf_read"
	for lvl := 1; lvl <= layers; lvl++ {
		leftID := fmt.Sprintf("mall.diamond.l_%d", lvl)
		rightID := fmt.Sprintf("mall.diamond.r_%d", lvl)
		steps := []ComposeStep{
			{ID: "b1", Op: prevLeft},
			{ID: "b2", Op: prevRight},
		}
		p.Operations = append(p.Operations,
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             leftID,
				Role:           "action",
				Title:          "左分支",
				PermissionKeys: PermissionKeySet{AllOf: []string{"product:view"}},
				Compose:        steps,
			},
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             rightID,
				Role:           "action",
				Title:          "右分支",
				PermissionKeys: PermissionKeySet{AllOf: []string{"product:view"}},
				Compose:        steps,
			},
		)
		prevLeft, prevRight = leftID, rightID
	}

	done := make(chan []Issue, 1)
	start := time.Now()
	go func() {
		done <- Validate(p)
	}()

	select {
	case issues := <-done:
		elapsed := time.Since(start)
		if elapsed > 200*time.Millisecond {
			t.Fatalf("Validate took %v on 40-layer diamond DAG, expected linear O(V+E) < 200ms", elapsed)
		}
		assertIssuesSorted(t, issues)
		// Layers >= 3 exceed compose_max_depth=2, while none require confirm because leaf is read-only.
		requireIssue(t, issues, CodeComposeLimitExceeded, "operations[mall.diamond.l_40].compose")
		if hasIssue(issues, CodeConfirmRequired, "mall.diamond.") {
			t.Fatalf("read-only diamond should not require confirm: %+v", issues)
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatalf("Validate timed out (>250ms) on 40-layer diamond compose DAG (exponential O(2^N) blowup)")
	}

	t.Run("cyclic_write_propagation_marks_all_cycle_members", func(t *testing.T) {
		cp := mustLoadKpMall(t)
		cp.Operations = append(cp.Operations,
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.cycle.node_a",
				Role:           "action",
				Title:          "环节点A含写",
				Confirm:        "", // missing confirm
				PermissionKeys: PermissionKeySet{AllOf: []string{"product:create"}},
				Compose: []ComposeStep{
					{ID: "to_b", Op: "mall.cycle.node_b"},
					{ID: "do_write", Op: "mall.product.create_basic"},
				},
			},
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.cycle.node_b",
				Role:           "action",
				Title:          "环节点B经A可达写",
				Confirm:        "", // missing confirm
				PermissionKeys: PermissionKeySet{AllOf: []string{"product:create"}},
				Compose: []ComposeStep{
					{ID: "to_a", Op: "mall.cycle.node_a"},
				},
			},
		)
		issues := Validate(cp)
		requireIssue(t, issues, CodeCycleDetected, "mall.cycle.node_")
		requireIssue(t, issues, CodeConfirmRequired, "operations[mall.cycle.node_a].confirm")
		requireIssue(t, issues, CodeConfirmRequired, "operations[mall.cycle.node_b].confirm")
	})
}

func TestManifestAndStepLimitsHardCeilingAndOverflow(t *testing.T) {
	t.Run("negative_or_above_ceiling_manifest_limits_rejected", func(t *testing.T) {
		cases := []struct {
			name   string
			limits PackLimits
			path   string
		}{
			{name: "neg_depth", limits: PackLimits{ComposeMaxDepth: -1}, path: "manifest.limits.compose_max_depth"},
			{name: "over_depth", limits: PackLimits{ComposeMaxDepth: 3}, path: "manifest.limits.compose_max_depth"},
			{name: "neg_foreach", limits: PackLimits{ForeachMax: -2}, path: "manifest.limits.foreach_max"},
			{name: "over_foreach", limits: PackLimits{ForeachMax: 51}, path: "manifest.limits.foreach_max"},
			{name: "neg_writes", limits: PackLimits{MaxWritesPerConfirm: -1}, path: "manifest.limits.max_writes_per_confirm"},
			{name: "over_writes", limits: PackLimits{MaxWritesPerConfirm: 51}, path: "manifest.limits.max_writes_per_confirm"},
			{name: "maxint_writes_no_overflow", limits: PackLimits{MaxWritesPerConfirm: math.MaxInt}, path: "manifest.limits.max_writes_per_confirm"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p := mustLoadKpMall(t)
				p.Manifest.Limits = tc.limits
				p.Operations = append(p.Operations, Operation{
					APIVersion:     APIVersionV02,
					Kind:           KindOperation,
					ID:             "mall.compose.over_50_writes",
					Role:           "action",
					Title:          "51次写用于校验钳制生效",
					Confirm:        "required",
					PermissionKeys: PermissionKeySet{AllOf: []string{"product:create", "price:set"}},
					Compose: []ComposeStep{
						{ID: "s1", Op: "mall.product.create_basic"},
						{ID: "s2", Op: "mall.product.set_level_price", Foreach: "input.items"},
					},
				})
				issues := Validate(p)
				assertIssuesSorted(t, issues)
				requireIssue(t, issues, CodeComposeLimitExceeded, tc.path)
				// Clamped ceiling [1, 50] must still catch 51 > 50 without int64 overflow!
				requireIssue(t, issues, CodeComposeLimitExceeded, "operations[mall.compose.over_50_writes].compose")
			})
		}
	})

	t.Run("step_foreach_max_negative_or_above_50_rejected", func(t *testing.T) {
		for _, badStepMax := range []int{-1, 51} {
			p := mustLoadKpMall(t)
			p.Operations = append(p.Operations, Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.compose.bad_step_max",
				Role:           "action",
				Title:          "非法单步foreach_max",
				Confirm:        "required",
				PermissionKeys: PermissionKeySet{AllOf: []string{"price:set"}},
				Compose: []ComposeStep{
					{ID: "s1", Op: "mall.product.set_level_price", Foreach: "input.items", ForeachMax: badStepMax},
				},
			})
			issues := Validate(p)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeComposeLimitExceeded, "operations[mall.compose.bad_step_max].compose[s1].foreach_max")
		}
	})
}

func TestCommitRejectsReadRequestAndCountsAsWrite(t *testing.T) {
	p := mustLoadKpMall(t)
	p.Operations = append(p.Operations,
		Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.product.bad_read_commit",
			Object:         "mall.product",
			Role:           "update",
			Title:          "错误绑定读请求的commit",
			Confirm:        "", // must still trigger confirm_required because Commit != nil
			PermissionKeys: PermissionKeySet{AllOf: []string{"product:edit"}},
			Commit: &CommitSpec{
				Mode: "direct",
				Call: "mall.product.raw_detail", // effect: read!
			},
		},
		Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.product.compose_51_with_bad_commit",
			Role:           "action",
			Title:          "51次放大验证Commit一律按1次写计",
			Confirm:        "required",
			PermissionKeys: PermissionKeySet{AllOf: []string{"product:edit", "price:set"}},
			Compose: []ComposeStep{
				{ID: "one", Op: "mall.product.bad_read_commit"},
				{ID: "fifty", Op: "mall.product.set_level_price", Foreach: "input.items"},
			},
		},
	)

	issues := Validate(p)
	assertIssuesSorted(t, issues)
	requireIssue(t, issues, CodeReadOnlyViolation, "operations[mall.product.bad_read_commit].commit.call")
	requireIssue(t, issues, CodeConfirmRequired, "operations[mall.product.bad_read_commit].confirm")
	requireIssue(t, issues, CodeComposeLimitExceeded, "operations[mall.product.compose_51_with_bad_commit].compose")
}

func TestValidateCodecAndMappingDefinitions(t *testing.T) {
	t.Run("invalid_codecs_rejected_and_aligned_with_registry", func(t *testing.T) {
		badCodecs := map[string]CodecDef{
			"neg_factor":      {Wire: "integer", Domain: "decimal", Scale: 2, Factor: -100},
			"neg_scale":       {Wire: "integer", Domain: "decimal", Scale: -1, Factor: 100},
			"huge_scale":      {Wire: "integer", Domain: "decimal", Scale: 200, Factor: 100},
			"bad_tz":          {Wire: "string", Domain: "timestamp", Format: "2006-01-02", TZ: "Mars/Olympus"},
			"str_with_factor": {Wire: "string", Domain: "string", Factor: 10},
			"map_with_scale":  {Wire: "integer", Domain: "string", Scale: 2, Map: map[string]any{"1": "a"}},
			"non_bijective":   {Wire: "integer", Domain: "string", Map: map[string]any{"1": "same", "2": "same"}},
			"unsupported_t":   {Wire: "float", Domain: "binary"},
		}
		for key, def := range badCodecs {
			t.Run(key, func(t *testing.T) {
				p := mustLoadKpMall(t)
				p.Shared[0].Codecs[key] = def
				if _, err := NewRegistry(p); err == nil {
					t.Fatalf("expected NewRegistry to fail for %s", key)
				}
				issues := Validate(p)
				assertIssuesSorted(t, issues)
				requireIssue(t, issues, CodeInvalidCodec, "shared[mall.common].codecs["+key+"]")
			})
		}
	})

	t.Run("invalid_mapping_wire_and_defaults_rejected_and_aligned_with_registry", func(t *testing.T) {
		cases := []struct {
			name     string
			fields   map[string]FieldMapping
			wantPath string
		}{
			{
				name:     "empty_wire_field",
				fields:   map[string]FieldMapping{"id": {Wire: ""}},
				wantPath: "mappings[mall.bad_map].fields[id].wire",
			},
			{
				name: "duplicate_wire_field",
				fields: map[string]FieldMapping{
					"id":   {Wire: "dup_wire"},
					"name": {Wire: "dup_wire"},
				},
				wantPath: "mappings[mall.bad_map].fields[name].wire",
			},
			{
				name: "invalid_codec_default",
				fields: map[string]FieldMapping{
					"price": {Wire: "min_prc", Codec: "mall.money_fen", Default: "not-a-decimal"},
				},
				wantPath: "mappings[mall.bad_map].fields[price].default",
			},
			{
				name: "scalar_default_on_array_field",
				fields: map[string]FieldMapping{
					"tag_ids": {Wire: "tags", Default: "not-a-slice"},
				},
				wantPath: "mappings[mall.bad_map].fields[tag_ids].default",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p := mustLoadKpMall(t)
				p.Mappings = append(p.Mappings, Mapping{
					APIVersion: APIVersionV02,
					Kind:       KindMapping,
					ID:         "mall.bad_map",
					Object:     "mall.product",
					Fields:     tc.fields,
				})
				if _, err := NewRegistry(p); err == nil {
					t.Fatalf("expected NewRegistry to fail for %s", tc.name)
				}
				issues := Validate(p)
				assertIssuesSorted(t, issues)
				requireIssue(t, issues, CodeInvalidCodec, tc.wantPath)
			})
		}
	})
}

func TestCrossAspectContextCommitModeAndNilInputUIOverrides(t *testing.T) {
	p := mustLoadKpMall(t)

	// 1. Shared layer forbidden from declaring x-from-context / x-from-upstream
	p.Shared[0].Types["IllegalCtx"] = SchemaDef{Type: "string", XFromContext: "mall.product.id"}
	p.Shared[0].Types["IllegalUp"] = SchemaDef{
		Type:          "string",
		XFromUpstream: &UpstreamBinding{Aspect: "basic", OutputField: "product_id"},
	}

	// 2. Operation with unknown satisfiable_by_aspect, bad x-from-context, bad x-from-upstream, and bad commit.mode
	p.Operations = append(p.Operations,
		Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.product.bad_cross_refs",
			Object:         "mall.product",
			Role:           "update",
			Title:          "跨块引用与commit模式错误",
			Confirm:        "required",
			PermissionKeys: PermissionKeySet{AllOf: []string{"product:edit"}},
			Input: &SchemaDef{
				Type: "object",
				Properties: map[string]SchemaDef{
					"bad_ctx_obj":   {Type: "string", XFromContext: "mall.no_obj.id"},
					"bad_ctx_field": {Type: "string", XFromContext: "mall.product.no_field"},
					"ok_ctx_param":  {Type: "string", XFromContext: "mall.shop_id"},
					"bad_up_aspect": {Type: "string", XFromUpstream: &UpstreamBinding{Aspect: "no_aspect", OutputField: "product_id"}},
					"bad_up_field":  {Type: "string", XFromUpstream: &UpstreamBinding{Aspect: "basic", OutputField: "no_out_field"}},
				},
			},
			Requires: []Requirement{
				{ID: "req_bad_aspect", SatisfiableByAspect: "missing_aspect", RuntimeExpr: "true"},
			},
			Commit: &CommitSpec{
				Mode: "invalid_mode",
				Call: "mall.product.save_full",
			},
		},
		// 3. read_modify_write missing load_step/load_call
		Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.product.rmw_no_load",
			Object:         "mall.product",
			Role:           "update",
			Title:          "RMW缺少加载步",
			Confirm:        "required",
			PermissionKeys: PermissionKeySet{AllOf: []string{"product:edit"}},
			Commit: &CommitSpec{
				Mode: "read_modify_write",
				Call: "mall.product.save_full",
			},
		},
		// 4. read_modify_write referencing a read request without keep_raw: true (mall.sku.list has keep_raw==false)
		Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.product.rmw_no_keep_raw",
			Object:         "mall.product",
			Role:           "update",
			Title:          "RMW引用未开启keep_raw请求",
			Confirm:        "required",
			PermissionKeys: PermissionKeySet{AllOf: []string{"product:edit"}},
			Prepare: &PrepareSpec{
				Steps: []PrepareStep{{ID: "no_raw", Call: "mall.sku.list"}},
			},
			Commit: &CommitSpec{
				Mode:     "read_modify_write",
				LoadStep: "no_raw",
				Call:     "mall.product.save_full",
			},
		},
		// 5. Operation with nil Input targeted by UISection with non-empty Overrides.Order / Overrides.Fields
		Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.product.no_input_op",
			Object:         "mall.product",
			Role:           "get",
			Title:          "无参查询",
			PermissionKeys: PermissionKeySet{AllOf: []string{"product:view"}},
			Input:          nil,
		},
	)

	p.UISections = append(p.UISections, UISection{
		APIVersion:   APIVersionV02,
		Kind:         KindUISection,
		ID:           "mall.ui.no_input_sec",
		ForOperation: "mall.product.no_input_op",
		Overrides: &UIOverrides{
			Order:  []string{"ghost_order_field"},
			Fields: map[string]UIFieldOverride{"ghost_override_field": {Widget: "table_editor"}},
		},
	})

	issues := Validate(p)
	assertIssuesSorted(t, issues)

	requireIssue(t, issues, CodeRefUnknown, "shared[mall.common].types[IllegalCtx].x-from-context")
	requireIssue(t, issues, CodeRefUnknown, "shared[mall.common].types[IllegalUp].x-from-upstream")

	requireIssue(t, issues, CodeRefUnknown, "operations[mall.product.bad_cross_refs].input.properties[bad_ctx_obj].x-from-context")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.product.bad_cross_refs].input.properties[bad_ctx_field].x-from-context")
	if hasIssue(issues, CodeRefUnknown, "ok_ctx_param") {
		t.Fatalf("valid context_param mall.shop_id should pass x-from-context: %+v", issues)
	}
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.product.bad_cross_refs].input.properties[bad_up_aspect].x-from-upstream")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.product.bad_cross_refs].input.properties[bad_up_field].x-from-upstream")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.product.bad_cross_refs].requires[req_bad_aspect].satisfiable_by_aspect")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.product.bad_cross_refs].commit.mode")

	requireIssue(t, issues, CodeRefUnknown, "operations[mall.product.rmw_no_load].commit")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.product.rmw_no_keep_raw].commit.load_step")

	requireIssue(t, issues, CodeRefUnknown, "ui_sections[mall.ui.no_input_sec].overrides.order[0]")
	requireIssue(t, issues, CodeRefUnknown, "ui_sections[mall.ui.no_input_sec].overrides.fields[ghost_override_field]")
}

func TestPathRejectsDuplicateSlotsAndUnicodeWhitespaceControl(t *testing.T) {
	cases := []struct {
		name       string
		path       string
		pathParams map[string]string
	}{
		{
			name:       "duplicate_slot_across_segments",
			path:       "/admin/{id}/sub/{id}",
			pathParams: map[string]string{"id": "params.id"},
		},
		{
			name:       "duplicate_slot_same_segment",
			path:       "/admin/{id}-{id}",
			pathParams: map[string]string{"id": "params.id"},
		},
		{
			name: "unicode_nbsp",
			path: "/admin/prod\u00a0list",
		},
		{
			name: "unicode_ideographic_space",
			path: "/admin/prod\u3000list",
		},
		{
			name: "unicode_line_separator",
			path: "/admin/prod\u2028list",
		},
		{
			name: "unicode_c1_control_nel",
			path: "/admin/prod\u0085list",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := mustLoadKpMall(t)
			p.Requests = append(p.Requests, Request{
				APIVersion: APIVersionV02,
				Kind:       KindRequest,
				ID:         "mall.test.unicode_or_dup_slot",
				Effect:     "read",
				Method:     "GET",
				Path:       tc.path,
				PathParams: tc.pathParams,
			})
			issues := Validate(p)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeUnsafePath, "requests[mall.test.unicode_or_dup_slot].path")
		})
	}
}

func TestRequestMethodWhitelistAndNonGetReadEvidence(t *testing.T) {
	t.Run("invalid_http_methods_rejected", func(t *testing.T) {
		for _, badMethod := range []string{"", "   ", "OPTIONS", "TRACE", "CONNECT", "FETCH"} {
			t.Run("method_"+badMethod, func(t *testing.T) {
				p := mustLoadKpMall(t)
				p.Requests = append(p.Requests, Request{
					APIVersion: APIVersionV02,
					Kind:       KindRequest,
					ID:         "mall.test.bad_method",
					Effect:     "read",
					Method:     badMethod,
					Path:       "/admin/bad-method",
				})
				issues := Validate(p)
				assertIssuesSorted(t, issues)
				requireIssue(t, issues, CodeInvalidMethod, "requests[mall.test.bad_method].method")
			})
		}
	})

	t.Run("non_get_head_read_requests_require_evidence", func(t *testing.T) {
		for _, m := range []string{"POST", "PUT", "PATCH", "DELETE", " put ", "patch", "delete"} {
			t.Run("no_evidence_"+m, func(t *testing.T) {
				p := mustLoadKpMall(t)
				p.Requests = append(p.Requests, Request{
					APIVersion: APIVersionV02,
					Kind:       KindRequest,
					ID:         "mall.test.non_get_read",
					Effect:     "read",
					Method:     m,
					Path:       "/admin/query",
				})
				issues := Validate(p)
				assertIssuesSorted(t, issues)
				requireIssue(t, issues, CodeEvidenceMissing, "requests[mall.test.non_get_read].evidence")
				if hasIssue(issues, CodeInvalidMethod, "mall.test.non_get_read") {
					t.Fatalf("method %q should be allowed in whitelist, got: %+v", m, issues)
				}
			})

			t.Run("with_evidence_"+m, func(t *testing.T) {
				p := mustLoadKpMall(t)
				p.Requests = append(p.Requests, Request{
					APIVersion: APIVersionV02,
					Kind:       KindRequest,
					ID:         "mall.test.non_get_read_ok",
					Effect:     "read",
					Method:     m,
					Path:       "/admin/query",
					Evidence:   []string{"mall.ev.product_page_ctrl"},
				})
				issues := Validate(p)
				if len(issues) != 0 {
					t.Fatalf("expected 0 issues for %q read request with evidence, got: %+v", m, issues)
				}
			})
		}
	})

	t.Run("head_read_request_allowed_without_evidence", func(t *testing.T) {
		for _, m := range []string{"GET", "HEAD", " head "} {
			p := mustLoadKpMall(t)
			p.Requests = append(p.Requests, Request{
				APIVersion: APIVersionV02,
				Kind:       KindRequest,
				ID:         "mall.test.head_read",
				Effect:     "read",
				Method:     m,
				Path:       "/admin/ping",
			})
			issues := Validate(p)
			if len(issues) != 0 {
				t.Fatalf("expected 0 issues for %q read request without evidence, got: %+v", m, issues)
			}
		}
	})
}

