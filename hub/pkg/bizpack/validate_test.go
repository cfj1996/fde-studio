package bizpack

import (
	"os"
	"strings"
	"testing"
)

func mustLoadKpMall(t *testing.T) *Pack {
	t.Helper()
	p, err := LoadDir(os.DirFS("testdata/kp-mall"))
	if err != nil {
		t.Fatalf("LoadDir(testdata/kp-mall) failed: %v", err)
	}
	return p
}

func hasIssue(issues []Issue, code, pathSubstr string) bool {
	for _, iss := range issues {
		if iss.Code == code && strings.Contains(iss.Path, pathSubstr) {
			return true
		}
	}
	return false
}

func requireIssue(t *testing.T, issues []Issue, code, pathSubstr string) {
	t.Helper()
	if !hasIssue(issues, code, pathSubstr) {
		t.Fatalf("expected issue code=%q path containing %q, got issues=%+v", code, pathSubstr, issues)
	}
}

func assertIssuesSorted(t *testing.T, issues []Issue) {
	t.Helper()
	for i := 1; i < len(issues); i++ {
		prev, cur := issues[i-1], issues[i]
		if prev.Path > cur.Path ||
			(prev.Path == cur.Path && prev.Code > cur.Code) ||
			(prev.Path == cur.Path && prev.Code == cur.Code && prev.Message > cur.Message) {
			t.Fatalf("issues not sorted at %d: %+v before %+v", i, prev, cur)
		}
	}
}

func TestValidateKpMallClean(t *testing.T) {
	p := mustLoadKpMall(t)
	issues := Validate(p)
	if len(issues) != 0 {
		t.Fatalf("Validate(kp-mall) expected 0 issues, got %d: %+v", len(issues), issues)
	}
}

func TestIDFormatRejectsLegacyPrefix(t *testing.T) {
	t.Run("invalid pack.id", func(t *testing.T) {
		for _, badPackID := range []string{"", "KP-Mall", "pack:kp-mall", "kp_mall", "123-pack"} {
			p := mustLoadKpMall(t)
			p.Manifest.ID = badPackID
			issues := Validate(p)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeInvalidID, "manifest.id")
		}
	})

	t.Run("resource legacy prefix or missing namespace dot", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Evidence = append(p.Evidence, Evidence{
			APIVersion: APIVersionV02,
			Kind:       KindEvidence,
			ID:         "ev:foo",
		})
		p.Objects = append(p.Objects, Object{
			APIVersion: APIVersionV02,
			Kind:       KindObject,
			ID:         "product",
			Identity:   ObjectIdentity{Key: "id"},
		})
		p.Requests = append(p.Requests, Request{
			APIVersion: APIVersionV02,
			Kind:       KindRequest,
			ID:         "req:mall.item.get",
			Effect:     "read",
			Method:     "GET",
			Path:       "/admin/item",
		})
		p.Operations = append(p.Operations, Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "op:mall.item.view",
			Role:           "get",
			Title:          "查看",
			PermissionKeys: PermissionKeySet{AllOf: []string{"item:view"}},
		})

		issues := Validate(p)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeInvalidID, "evidence[ev:foo].id")
		requireIssue(t, issues, CodeInvalidID, "objects[product].id")
		requireIssue(t, issues, CodeInvalidID, "requests[req:mall.item.get].id")
		requireIssue(t, issues, CodeInvalidID, "operations[op:mall.item.view].id")
	})

	t.Run("shared sub-item expanded invalid canonical ID", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Shared[0].Codecs["codec:legacy"] = CodecDef{Wire: "string", Domain: "string"}
		p.Shared[0].Envelopes["bad-hyphen"] = EnvelopeDef{Success: "true", Data: "resp.body"}
		p.Shared[0].Types["type:BadMoney"] = SchemaDef{Type: "decimal"}
		p.Shared = append(p.Shared, Shared{
			APIVersion: APIVersionV02,
			Kind:       KindShared,
			ID:         "",
			Paginations: map[string]PaginationDef{
				"orphan_page": {Style: "page", In: "query", ItemsExpr: "data.items"},
			},
		})

		issues := Validate(p)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeInvalidID, "shared[mall.common].codecs[codec:legacy]")
		requireIssue(t, issues, CodeInvalidID, "shared[mall.common].envelopes[bad-hyphen]")
		requireIssue(t, issues, CodeInvalidID, "shared[mall.common].types[type:BadMoney]")
		requireIssue(t, issues, CodeInvalidID, "shared[#1].id")
		requireIssue(t, issues, CodeInvalidID, "shared[#1].paginations[orphan_page]")
	})
}

func TestDuplicateIDsDetected(t *testing.T) {
	p := mustLoadKpMall(t)

	// 1. Duplicate top-level resource IDs of the same kind
	p.Requests = append(p.Requests, p.Requests[0])
	p.Objects = append(p.Objects, p.Objects[0])

	// 2. Duplicate Shared canonical sub-item IDs (within same Shared and across another Shared)
	p.Shared[0].Codecs["mall.money_fen"] = CodecDef{Wire: "string", Domain: "string"}
	p.Shared = append(p.Shared, Shared{
		APIVersion: APIVersionV02,
		Kind:       KindShared,
		ID:         "mall.extra",
		Envelopes: map[string]EnvelopeDef{
			"kp": {Success: "true", Data: "resp.body"},
		},
		Types: map[string]SchemaDef{
			"Money": {Type: "decimal"},
		},
	})

	// 3. Duplicate pack.scope ID
	p.Manifest.Scope = append(p.Manifest.Scope, ScopeItem{
		ID:     "product_mgmt",
		Menu:   "重复菜单",
		Status: "in_scope",
	})

	// 4. Duplicate rule.id & prepare.steps.id in the same operation
	for i := range p.Operations {
		if p.Operations[i].ID == "mall.product.set_level_price" {
			p.Operations[i].Rules = append(p.Operations[i].Rules, RuleDef{
				ID:          "r_not_exceed_base",
				Expr:        "true",
				Message:     "dup rule",
				ConfirmedBy: "dev@kp",
			})
			p.Operations[i].Prepare.Steps = append(p.Operations[i].Prepare.Steps, PrepareStep{
				ID:   "product",
				Call: "mall.product.raw_detail",
			})
		}
	}

	// 5. Duplicate compose.id in a compose operation
	p.Operations = append(p.Operations, Operation{
		APIVersion:     APIVersionV02,
		Kind:           KindOperation,
		ID:             "mall.product.dup_compose",
		Role:           "action",
		Title:          "重复组合步",
		Confirm:        "required",
		PermissionKeys: PermissionKeySet{AllOf: []string{"product:create"}},
		Compose: []ComposeStep{
			{ID: "step_one", Op: "mall.product.create_basic"},
			{ID: "step_one", Op: "mall.product.set_tags"},
		},
	})

	issues := Validate(p)
	assertIssuesSorted(t, issues)
	requireIssue(t, issues, CodeDuplicateID, "requests[mall.auth.permission_keys].id")
	requireIssue(t, issues, CodeDuplicateID, "objects[mall.product].id")
	requireIssue(t, issues, CodeDuplicateID, "shared[mall.common].codecs[money_fen]")
	requireIssue(t, issues, CodeDuplicateID, "shared[mall.extra].envelopes[kp]")
	requireIssue(t, issues, CodeDuplicateID, "shared[mall.extra].types[Money]")
	requireIssue(t, issues, CodeDuplicateID, "manifest.scope[product_mgmt]")
	requireIssue(t, issues, CodeDuplicateID, "operations[mall.product.set_level_price].rules[r_not_exceed_base]")
	requireIssue(t, issues, CodeDuplicateID, "operations[mall.product.set_level_price].prepare.steps[product]")
	requireIssue(t, issues, CodeDuplicateID, "operations[mall.product.dup_compose].compose[step_one]")
}

func TestUnknownReferencesRejected(t *testing.T) {
	p := mustLoadKpMall(t)

	// Manifest refs: auth.permission_keys_request & defaults
	p.Manifest.Auth.PermissionKeysRequest = "mall.auth.missing"
	p.Manifest.Defaults.Envelope = "mall.env_missing"
	p.Manifest.Defaults.HeadersProfile = "mall.hdr_missing"

	// Layer 2: request (envelope, headers_profile, pagination, mapping/item_mapping, evidence)
	p.Requests = append(p.Requests, Request{
		APIVersion:     APIVersionV02,
		Kind:           KindRequest,
		ID:             "mall.broken.req",
		Effect:         "read",
		Method:         "GET",
		Path:           "/admin/broken",
		Envelope:       "mall.no_env",
		HeadersProfile: "mall.no_hdr",
		Pagination:     "mall.no_page",
		Response: &RequestResponse{
			Mapping:     "mall.no_map",
			ItemMapping: "mall.no_item_map",
		},
		Evidence: []string{"mall.ev.no_req_ev"},
	})

	// Layer 2: upload_channel.presign_request & value_set.load_request
	p.UploadChannels = append(p.UploadChannels, UploadChannel{
		APIVersion:     APIVersionV02,
		Kind:           KindUploadChannel,
		ID:             "mall.broken.oss",
		Style:          "post_policy",
		PresignRequest: "mall.oss.missing_req",
	})
	p.ValueSets = append(p.ValueSets, ValueSet{
		APIVersion:  APIVersionV02,
		Kind:        KindValueSet,
		ID:          "mall.broken.vs",
		LoadRequest: "mall.vs.missing_req",
		ValueExpr:   "item.id",
		LabelExpr:   "item.name",
	})

	// Layer 3: object (scope_ref, $ref type/value_set, relations.to non-out_of_scope, load_request, evidence)
	// Note: out_of_scope relation (like mall.material) must NOT report ref_unknown.
	p.Objects = append(p.Objects, Object{
		APIVersion: APIVersionV02,
		Kind:       KindObject,
		ID:         "mall.broken.obj",
		ScopeRef:   "missing_scope",
		Identity:   ObjectIdentity{Key: "id"},
		Fields: map[string]SchemaDef{
			"id":       {Type: "string"},
			"bad_type": {Ref: "type:mall.MissingType"},
			"bad_vs":   {Type: "array", Items: &SchemaDef{Ref: "value_set:mall.missing_vs"}},
		},
		Relations: map[string]RelationDef{
			"in_scope_missing": {
				To:          "mall.missing_target_obj",
				Cardinality: "one",
				LoadRequest: "mall.missing_rel_req",
			},
			"out_of_scope_ok": {
				To:         "mall.external_erp",
				OutOfScope: true,
			},
		},
		Evidence: []string{"mall.ev.no_obj_ev"},
	})

	// Layer 3: mapping (unknown object, unknown codec, non-existent field on known object)
	p.Mappings = append(p.Mappings,
		Mapping{
			APIVersion: APIVersionV02,
			Kind:       KindMapping,
			ID:         "mall.broken_obj_map",
			Object:     "mall.no_such_object",
			Fields: map[string]FieldMapping{
				"id": {Wire: "id", Codec: "mall.no_such_codec"},
			},
		},
		Mapping{
			APIVersion: APIVersionV02,
			Kind:       KindMapping,
			ID:         "mall.broken_field_map",
			Object:     "mall.product",
			Fields: map[string]FieldMapping{
				"ghost_field": {Wire: "ghost_cd", Codec: "mall.no_codec_2"},
			},
		},
	)

	// Layer 4: operation (object, $ref, x-upload-channel, prepare, commit, compose, readback, recommend, evidence)
	p.Operations = append(p.Operations,
		Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.broken.op",
			Object:         "mall.no_op_obj",
			Role:           "update",
			Title:          "损坏操作",
			Confirm:        "required",
			PermissionKeys: PermissionKeySet{AllOf: []string{"broken:write"}},
			Input: &SchemaDef{
				Type: "object",
				Properties: map[string]SchemaDef{
					"amt":   {Ref: "type:mall.NoOpType"},
					"photo": {Type: "array", XUploadChannel: "mall.no_upload_chan"},
				},
			},
			Prepare: &PrepareSpec{
				Steps: []PrepareStep{
					{ID: "load_missing", Call: "mall.no_prepare_req"},
				},
			},
			Commit: &CommitSpec{
				Mode:     "read_modify_write",
				LoadStep: "no_such_prepare_step",
				Call:     "mall.no_commit_req",
			},
			Readback: &ReadbackSpec{
				Call: "mall.no_readback_req",
			},
			Recommend: []RecommendItem{
				{ID: "rec_bad", Reason: "下一步", Op: "mall.no_rec_op"},
			},
			Evidence: []string{"mall.ev.no_op_ev"},
		},
		Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.broken.compose_op",
			Role:           "action",
			Title:          "损坏组合操作",
			Confirm:        "required",
			PermissionKeys: PermissionKeySet{AllOf: []string{"broken:compose"}},
			Compose: []ComposeStep{
				{ID: "c1", Op: "mall.no_child_op"},
			},
		},
	)

	// Layer 5: ui_section (unknown for_operation + duplicate ui_section for mall.product.set_level_price)
	p.UISections = append(p.UISections,
		UISection{
			APIVersion:   APIVersionV02,
			Kind:         KindUISection,
			ID:           "mall.ui.unknown_op_sec",
			ForOperation: "mall.no_ui_target_op",
		},
		UISection{
			APIVersion:   APIVersionV02,
			Kind:         KindUISection,
			ID:           "mall.ui.dup_level_price_sec",
			ForOperation: "mall.product.set_level_price",
		},
	)

	// Layer 6: conflict (subject with #/rules/<id> subpath resolution + evidence)
	p.Conflicts = append(p.Conflicts,
		Conflict{
			APIVersion: APIVersionV02,
			Kind:       KindConflict,
			ID:         "mall.conflict.bad_rule_subpath",
			Subject:    "operation:mall.product.set_level_price#/rules/r_missing_rule",
			CodeSays:   ConflictClaim{Text: "a", Evidence: "mall.ev.no_code_ev"},
			DocSays:    ConflictClaim{Text: "b", Evidence: "mall.ev.no_doc_ev"},
			Default:    "code",
			Status:     "resolved",
		},
		Conflict{
			APIVersion: APIVersionV02,
			Kind:       KindConflict,
			ID:         "mall.conflict.bad_op_subject",
			Subject:    "operation:mall.product.missing_op#/rules/r1",
			CodeSays:   ConflictClaim{Text: "a", Evidence: "mall.ev.sku_price_validator"},
			DocSays:    ConflictClaim{Text: "b", Evidence: "mall.ev.level_price_doc"},
			Default:    "code",
			Status:     "resolved",
		},
	)

	issues := Validate(p)
	assertIssuesSorted(t, issues)

	requireIssue(t, issues, CodeRefUnknown, "manifest.auth.permission_keys_request")
	requireIssue(t, issues, CodeRefUnknown, "manifest.defaults.envelope")
	requireIssue(t, issues, CodeRefUnknown, "manifest.defaults.headers_profile")

	requireIssue(t, issues, CodeRefUnknown, "requests[mall.broken.req].envelope")
	requireIssue(t, issues, CodeRefUnknown, "requests[mall.broken.req].headers_profile")
	requireIssue(t, issues, CodeRefUnknown, "requests[mall.broken.req].pagination")
	requireIssue(t, issues, CodeRefUnknown, "requests[mall.broken.req].response.mapping")
	requireIssue(t, issues, CodeRefUnknown, "requests[mall.broken.req].response.item_mapping")
	requireIssue(t, issues, CodeRefUnknown, "requests[mall.broken.req].evidence")

	requireIssue(t, issues, CodeRefUnknown, "upload_channels[mall.broken.oss].presign_request")
	requireIssue(t, issues, CodeRefUnknown, "value_sets[mall.broken.vs].load_request")

	requireIssue(t, issues, CodeRefUnknown, "objects[mall.broken.obj].scope_ref")
	requireIssue(t, issues, CodeRefUnknown, "objects[mall.broken.obj].fields[bad_type].$ref")
	requireIssue(t, issues, CodeRefUnknown, "objects[mall.broken.obj].fields[bad_vs].items.$ref")
	requireIssue(t, issues, CodeRefUnknown, "objects[mall.broken.obj].relations[in_scope_missing].to")
	requireIssue(t, issues, CodeRefUnknown, "objects[mall.broken.obj].relations[in_scope_missing].load_request")
	requireIssue(t, issues, CodeRefUnknown, "objects[mall.broken.obj].evidence")
	if hasIssue(issues, CodeRefUnknown, "out_of_scope_ok") {
		t.Fatalf("out_of_scope relation should not report ref_unknown: %+v", issues)
	}

	requireIssue(t, issues, CodeRefUnknown, "mappings[mall.broken_obj_map].object")
	requireIssue(t, issues, CodeRefUnknown, "mappings[mall.broken_obj_map].fields[id].codec")
	requireIssue(t, issues, CodeRefUnknown, "mappings[mall.broken_field_map].fields[ghost_field]")
	requireIssue(t, issues, CodeRefUnknown, "mappings[mall.broken_field_map].fields[ghost_field].codec")

	requireIssue(t, issues, CodeRefUnknown, "operations[mall.broken.op].object")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.broken.op].input.properties[amt].$ref")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.broken.op].input.properties[photo].x-upload-channel")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.broken.op].prepare.steps[load_missing].call")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.broken.op].commit.load_step")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.broken.op].commit.call")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.broken.op].readback.call")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.broken.op].recommend[rec_bad].op")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.broken.op].evidence")
	requireIssue(t, issues, CodeRefUnknown, "operations[mall.broken.compose_op].compose[c1].op")

	requireIssue(t, issues, CodeRefUnknown, "ui_sections[mall.ui.unknown_op_sec].for_operation")
	requireIssue(t, issues, CodeDuplicateUISection, "ui_sections[mall.ui.dup_level_price_sec].for_operation")

	requireIssue(t, issues, CodeRefUnknown, "conflicts[mall.conflict.bad_rule_subpath].subject")
	requireIssue(t, issues, CodeRefUnknown, "conflicts[mall.conflict.bad_rule_subpath].code_says.evidence")
	requireIssue(t, issues, CodeRefUnknown, "conflicts[mall.conflict.bad_rule_subpath].doc_says.evidence")
	requireIssue(t, issues, CodeRefUnknown, "conflicts[mall.conflict.bad_op_subject].subject")
}

func TestReadOnlySlotsRejectWriteRequest(t *testing.T) {
	p := mustLoadKpMall(t)

	// Bind write request mall.product.save_full to all 6 read-only slots
	p.Manifest.Auth.PermissionKeysRequest = "mall.product.save_full"
	p.UploadChannels[0].PresignRequest = "mall.product.save_full"
	p.ValueSets[0].LoadRequest = "mall.product.save_full"
	for i := range p.Objects {
		if p.Objects[i].ID == "mall.product" {
			skusRel := p.Objects[i].Relations["skus"]
			skusRel.LoadRequest = "mall.product.save_full"
			p.Objects[i].Relations["skus"] = skusRel
		}
	}
	for i := range p.Operations {
		if p.Operations[i].ID == "mall.product.set_level_price" {
			p.Operations[i].Prepare.Steps[0].Call = "mall.product.save_full"
			p.Operations[i].Readback.Call = "mall.product.save_full"
		}
	}

	// Missing or invalid request.effect -> effect_missing
	// POST with effect=="read" without evidence -> evidence_missing
	p.Requests = append(p.Requests,
		Request{
			APIVersion: APIVersionV02,
			Kind:       KindRequest,
			ID:         "mall.req.no_effect",
			Effect:     "",
			Method:     "GET",
			Path:       "/admin/no-effect",
		},
		Request{
			APIVersion: APIVersionV02,
			Kind:       KindRequest,
			ID:         "mall.req.bad_effect",
			Effect:     "mutate",
			Method:     "POST",
			Path:       "/admin/bad-effect",
		},
		Request{
			APIVersion: APIVersionV02,
			Kind:       KindRequest,
			ID:         "mall.req.post_read_no_ev",
			Effect:     "read",
			Method:     "POST",
			Path:       "/admin/post-query",
		},
	)

	issues := Validate(p)
	assertIssuesSorted(t, issues)

	requireIssue(t, issues, CodeReadOnlyViolation, "manifest.auth.permission_keys_request")
	requireIssue(t, issues, CodeReadOnlyViolation, "upload_channels[mall.product_image_oss].presign_request")
	requireIssue(t, issues, CodeReadOnlyViolation, "value_sets[mall.product_tags].load_request")
	requireIssue(t, issues, CodeReadOnlyViolation, "objects[mall.product].relations[skus].load_request")
	requireIssue(t, issues, CodeReadOnlyViolation, "operations[mall.product.set_level_price].prepare.steps[product].call")
	requireIssue(t, issues, CodeReadOnlyViolation, "operations[mall.product.set_level_price].readback.call")

	requireIssue(t, issues, CodeEffectMissing, "requests[mall.req.no_effect].effect")
	requireIssue(t, issues, CodeEffectMissing, "requests[mall.req.bad_effect].effect")
	requireIssue(t, issues, CodeEvidenceMissing, "requests[mall.req.post_read_no_ev].evidence")
}

func TestWriteOperationSafetyInvariants(t *testing.T) {
	p := mustLoadKpMall(t)

	// 1. Direct commit write op without confirm=="required" and empty permission_keys.all_of
	for i := range p.Operations {
		if p.Operations[i].ID == "mall.product.create_basic" {
			p.Operations[i].Confirm = ""
			p.Operations[i].PermissionKeys = PermissionKeySet{}
		}
		if p.Operations[i].ID == "mall.product.set_tags" {
			p.Operations[i].Confirm = "optional"
			p.Operations[i].PermissionKeys = PermissionKeySet{AllOf: []string{"product:edit", "  "}}
		}
	}

	// 2. Compose operation transitively containing write child operation without confirm=="required"
	p.Operations = append(p.Operations,
		Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.product.compose_write_no_confirm",
			Role:           "action",
			Title:          "组合写漏配确认",
			Confirm:        "",
			PermissionKeys: PermissionKeySet{AllOf: []string{"price:set"}},
			Compose: []ComposeStep{
				{ID: "apply_price", Op: "mall.product.set_level_price"},
			},
		},
		// 3. Read-only operation: no confirm required, but permission_keys.all_of is still required
		Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.product.read_no_perm",
			Object:         "mall.product",
			Role:           "get",
			Title:          "无权限读操作",
			PermissionKeys: PermissionKeySet{},
		},
	)

	issues := Validate(p)
	assertIssuesSorted(t, issues)

	requireIssue(t, issues, CodeConfirmRequired, "operations[mall.product.create_basic].confirm")
	requireIssue(t, issues, CodePermissionKeyMissing, "operations[mall.product.create_basic].permission_keys")
	requireIssue(t, issues, CodeConfirmRequired, "operations[mall.product.set_tags].confirm")
	requireIssue(t, issues, CodePermissionKeyMissing, "operations[mall.product.set_tags].permission_keys")
	requireIssue(t, issues, CodeConfirmRequired, "operations[mall.product.compose_write_no_confirm].confirm")
	requireIssue(t, issues, CodePermissionKeyMissing, "operations[mall.product.read_no_perm].permission_keys")
	if hasIssue(issues, CodeConfirmRequired, "mall.product.read_no_perm") {
		t.Fatalf("read-only operation should not require confirm: %+v", issues)
	}
}

func TestRequestPathSafety(t *testing.T) {
	cases := []struct {
		name       string
		path       string
		pathParams map[string]string
	}{
		{name: "full_url_scheme", path: "https://a/b"},
		{name: "scheme_relative_double_slash", path: "//evil/a"},
		{name: "missing_leading_slash", path: "admin/a"},
		{name: "dot_dot_traversal", path: "/admin/../x"},
		{name: "single_dot_segment", path: "/admin/./x"},
		{name: "internal_double_slash", path: "/admin/a//b"},
		{name: "semicolon_matrix_param", path: "/admin/a;jsessionid=1"},
		{name: "query_in_path", path: "/admin/a?x=1"},
		{name: "fragment_in_path", path: "/admin/a#f"},
		{name: "missing_path_param_for_slot", path: "/admin/{id}", pathParams: nil},
		{name: "unused_extra_path_param", path: "/admin/{id}", pathParams: map[string]string{"id": "params.id", "extra": "params.extra"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := mustLoadKpMall(t)
			p.Requests = append(p.Requests, Request{
				APIVersion: APIVersionV02,
				Kind:       KindRequest,
				ID:         "mall.test.bad_path",
				Effect:     "read",
				Method:     "GET",
				Path:       tc.path,
				PathParams: tc.pathParams,
			})
			issues := Validate(p)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeUnsafePath, "requests[mall.test.bad_path].path")
		})
	}

	t.Run("legacy_page_path_rejects_double_slash_and_dot_dot", func(t *testing.T) {
		for _, badLegacy := range []string{"//evil/material", "/admin/../secret"} {
			p := mustLoadKpMall(t)
			for i := range p.Objects {
				if p.Objects[i].ID == "mall.product" {
					mat := p.Objects[i].Relations["materials"]
					mat.LegacyPagePath = badLegacy
					p.Objects[i].Relations["materials"] = mat
				}
			}
			issues := Validate(p)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeUnsafePath, "objects[mall.product].relations[materials].legacy_page_path")
		}
	})
}

func TestComposeCycleAndWriteAmplification(t *testing.T) {
	t.Run("mutual_and_self_cycles_detected", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Operations = append(p.Operations,
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.compose.op_a",
				Role:           "action",
				Title:          "环节点 A",
				PermissionKeys: PermissionKeySet{AllOf: []string{"product:edit"}},
				Compose:        []ComposeStep{{ID: "to_b", Op: "mall.compose.op_b"}},
			},
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.compose.op_b",
				Role:           "action",
				Title:          "环节点 B",
				PermissionKeys: PermissionKeySet{AllOf: []string{"product:edit"}},
				Compose:        []ComposeStep{{ID: "to_a", Op: "mall.compose.op_a"}},
			},
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.compose.self_loop",
				Role:           "action",
				Title:          "自环节点",
				PermissionKeys: PermissionKeySet{AllOf: []string{"product:edit"}},
				Compose:        []ComposeStep{{ID: "self", Op: "mall.compose.self_loop"}},
			},
		)

		issues := Validate(p)
		assertIssuesSorted(t, issues)
		if !hasIssue(issues, CodeCycleDetected, "mall.compose.op_") {
			t.Fatalf("expected cycle_detected on mutual cycle A<->B, got %+v", issues)
		}
		requireIssue(t, issues, CodeCycleDetected, "operations[mall.compose.self_loop].compose")
	})

	t.Run("nesting_depth_exceeds_default_compose_max_depth", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Manifest.Limits = PackLimits{} // test default compose_max_depth == 2
		p.Operations = append(p.Operations,
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.compose.lvl1",
				Role:           "action",
				Title:          "第一层组合",
				Confirm:        "required",
				PermissionKeys: PermissionKeySet{AllOf: []string{"price:set"}},
				Compose:        []ComposeStep{{ID: "s1", Op: "mall.product.set_level_price"}},
			},
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.compose.lvl2",
				Role:           "action",
				Title:          "第二层组合",
				Confirm:        "required",
				PermissionKeys: PermissionKeySet{AllOf: []string{"price:set"}},
				Compose:        []ComposeStep{{ID: "s1", Op: "mall.compose.lvl1"}},
			},
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.compose.lvl3",
				Role:           "action",
				Title:          "第三层组合超限",
				Confirm:        "required",
				PermissionKeys: PermissionKeySet{AllOf: []string{"price:set"}},
				Compose:        []ComposeStep{{ID: "s1", Op: "mall.compose.lvl2"}},
			},
		)

		issues := Validate(p)
		assertIssuesSorted(t, issues)
		if hasIssue(issues, CodeComposeLimitExceeded, "mall.compose.lvl2") {
			t.Fatalf("depth 2 should be allowed under default compose_max_depth=2, got %+v", issues)
		}
		requireIssue(t, issues, CodeComposeLimitExceeded, "operations[mall.compose.lvl3].compose")
	})

	t.Run("write_amplification_foreach_product_and_sibling_sum", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Manifest.Limits = PackLimits{} // test defaults: foreach_max=50, max_writes_per_confirm=50
		p.Operations = append(p.Operations,
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.compose.batch_inner",
				Role:           "action",
				Title:          "单层50次批量写",
				Confirm:        "required",
				PermissionKeys: PermissionKeySet{AllOf: []string{"price:set"}},
				Compose: []ComposeStep{
					{ID: "loop_inner", Op: "mall.product.set_level_price", Foreach: "input.items"},
				},
			},
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.compose.nested_50x50",
				Role:           "action",
				Title:          "两层笛卡尔积50x50超限",
				Confirm:        "required",
				PermissionKeys: PermissionKeySet{AllOf: []string{"price:set"}},
				Compose: []ComposeStep{
					{ID: "loop_outer", Op: "mall.compose.batch_inner", Foreach: "input.groups"},
				},
			},
			Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.compose.sum_51",
				Role:           "action",
				Title:          "单次写+50次循环累加51次超限",
				Confirm:        "required",
				PermissionKeys: PermissionKeySet{AllOf: []string{"product:create", "price:set"}},
				Compose: []ComposeStep{
					{ID: "create_one", Op: "mall.product.create_basic"},
					{ID: "batch_fifty", Op: "mall.product.set_level_price", Foreach: "input.items"},
				},
			},
		)

		issues := Validate(p)
		assertIssuesSorted(t, issues)
		if hasIssue(issues, CodeComposeLimitExceeded, "mall.compose.batch_inner") {
			t.Fatalf("50 writes should satisfy max_writes_per_confirm=50, got %+v", issues)
		}
		requireIssue(t, issues, CodeComposeLimitExceeded, "operations[mall.compose.nested_50x50].compose")
		requireIssue(t, issues, CodeComposeLimitExceeded, "operations[mall.compose.sum_51].compose")
	})
}

func TestPrepareSelectRequiresDisambiguation(t *testing.T) {
	cases := []struct {
		name string
		sel  SelectSpec
	}{
		{
			name: "missing_on_empty",
			sel:  SelectSpec{From: "search.items", Cardinality: "one", OnAmbiguous: "disambiguate"},
		},
		{
			name: "missing_on_ambiguous",
			sel:  SelectSpec{From: "search.items", Cardinality: "one", OnEmpty: "fail"},
		},
		{
			name: "invalid_cardinality_many",
			sel:  SelectSpec{From: "search.items", Cardinality: "many", OnEmpty: "fail", OnAmbiguous: "disambiguate"},
		},
		{
			name: "invalid_cardinality_first",
			sel:  SelectSpec{From: "search.items", Cardinality: "first", OnEmpty: "fail", OnAmbiguous: "disambiguate"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := mustLoadKpMall(t)
			sel := tc.sel
			p.Operations = append(p.Operations, Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.product.find_one",
				Object:         "mall.product",
				Role:           "get",
				Title:          "按关键词定位商品",
				PermissionKeys: PermissionKeySet{AllOf: []string{"product:view"}},
				Prepare: &PrepareSpec{
					Steps: []PrepareStep{
						{ID: "search", Call: "mall.product.search"},
						{ID: "picked", Select: &sel},
					},
				},
			})

			issues := Validate(p)
			assertIssuesSorted(t, issues)
			requireIssue(t, issues, CodeAmbiguousSelect, "operations[mall.product.find_one].prepare.steps[picked].select")
		})
	}

	t.Run("valid_select_one_and_optional_one_clean", func(t *testing.T) {
		for _, card := range []string{"one", "optional_one"} {
			p := mustLoadKpMall(t)
			p.Operations = append(p.Operations, Operation{
				APIVersion:     APIVersionV02,
				Kind:           KindOperation,
				ID:             "mall.product.find_clean",
				Object:         "mall.product",
				Role:           "get",
				Title:          "合法消歧查询",
				PermissionKeys: PermissionKeySet{AllOf: []string{"product:view"}},
				Prepare: &PrepareSpec{
					Steps: []PrepareStep{
						{ID: "search", Call: "mall.product.search"},
						{
							ID: "picked",
							Select: &SelectSpec{
								From:        "search.items",
								Cardinality: card,
								OnEmpty:     "fail",
								OnAmbiguous: "disambiguate",
							},
						},
					},
				},
			})
			if issues := Validate(p); len(issues) != 0 {
				t.Fatalf("expected valid select (cardinality=%q) to have 0 issues, got %+v", card, issues)
			}
		}
	})
}

func TestValidateAdditionalEdgeCases(t *testing.T) {
	t.Run("nil_pack_safe", func(t *testing.T) {
		issues := Validate(nil)
		requireIssue(t, issues, CodeInvalidID, "manifest")
	})

	t.Run("shared_type_alias_cycle_and_upward_layer_ref_rejected", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Shared[0].Types["AliasA"] = SchemaDef{Ref: "type:mall.AliasB"}
		p.Shared[0].Types["AliasB"] = SchemaDef{Ref: "type:mall.AliasA"}
		p.Shared[0].Types["IllegalVS"] = SchemaDef{Ref: "value_set:mall.product_tags"}
		p.Shared[0].Types["IllegalUpload"] = SchemaDef{Type: "array", XUploadChannel: "mall.product_image_oss"}

		issues := Validate(p)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeCycleDetected, "shared[mall.common].types[Alias")
		requireIssue(t, issues, CodeRefUnknown, "shared[mall.common].types[IllegalVS].$ref")
		requireIssue(t, issues, CodeRefUnknown, "shared[mall.common].types[IllegalUpload].x-upload-channel")
	})

	t.Run("intra_compose_depends_on_cycle_and_step_foreach_max_exceeded", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Operations = append(p.Operations, Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.compose.dep_cycle",
			Role:           "action",
			Title:          "步骤内依赖环",
			Confirm:        "required",
			PermissionKeys: PermissionKeySet{AllOf: []string{"price:set"}},
			Compose: []ComposeStep{
				{ID: "s1", Op: "mall.product.set_level_price", DependsOn: []string{"s2"}, Foreach: "input.items", ForeachMax: 99},
				{ID: "s2", Op: "mall.product.set_tags", DependsOn: []string{"s1", "missing_step"}},
			},
		})

		issues := Validate(p)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeCycleDetected, "operations[mall.compose.dep_cycle].compose")
		requireIssue(t, issues, CodeRefUnknown, "operations[mall.compose.dep_cycle].compose[s2].depends_on")
		requireIssue(t, issues, CodeComposeLimitExceeded, "operations[mall.compose.dep_cycle].compose[s1].foreach_max")
	})

	t.Run("ui_overrides_and_path_template_malformed_slots", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.UISections[0].Overrides.Fields["unknown_field"] = UIFieldOverride{
			ColumnsType: "type:mall.MissingColType",
			Cell:        &UICellSpec{ValueType: "value_set:mall.missing_cell_vs"},
		}
		p.UISections[0].Overrides.LegacyPages = []UILegacyPageLink{
			{ID: "bad_link", Title: "恶意跳转", Path: "//evil.example/admin"},
		}
		for idx, badPath := range []string{`/admin\win`, "/admin/%2e%2e/x", "/admin/{unclosed", "/admin/unopened}", "/admin/{}", "/admin/{bad-slot}"} {
			p.Requests = append(p.Requests, Request{
				APIVersion: APIVersionV02,
				Kind:       KindRequest,
				ID:         "mall.test.slot_case_" + string(rune('a'+idx)),
				Effect:     "read",
				Method:     "GET",
				Path:       badPath,
			})
		}

		issues := Validate(p)
		assertIssuesSorted(t, issues)
		requireIssue(t, issues, CodeRefUnknown, "ui_sections[mall.ui.level_price_section].overrides.fields[unknown_field]")
		requireIssue(t, issues, CodeRefUnknown, "ui_sections[mall.ui.level_price_section].overrides.fields[unknown_field].columns_type")
		requireIssue(t, issues, CodeRefUnknown, "ui_sections[mall.ui.level_price_section].overrides.fields[unknown_field].cell.value_type")
		requireIssue(t, issues, CodeUnsafePath, "ui_sections[mall.ui.level_price_section].overrides.legacy_pages[bad_link].path")
		for idx := 0; idx < 6; idx++ {
			id := "mall.test.slot_case_" + string(rune('a'+idx))
			requireIssue(t, issues, CodeUnsafePath, "requests["+id+"].path")
		}
	})
}
