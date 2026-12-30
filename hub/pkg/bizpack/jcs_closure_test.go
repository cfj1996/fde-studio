package bizpack

import (
	"math"
	"testing"
)

func TestOperationClosureLimitsAuthAndContextParams(t *testing.T) {
	t.Run("manifest limits change updates request and compose operations", func(t *testing.T) {
		p1 := mustLoadKpMall(t)
		p1.Operations = append(p1.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.product.pure_local",
			Role:       "action",
			Title:      "纯本地计算",
			OutputExpr: "'ok'",
		})
		d1, err := ComputeDigests(p1)
		if err != nil {
			t.Fatalf("ComputeDigests(p1) error: %v", err)
		}

		p2 := mustLoadKpMall(t)
		p2.Operations = append(p2.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.product.pure_local",
			Role:       "action",
			Title:      "纯本地计算",
			OutputExpr: "'ok'",
		})
		p2.Manifest.Limits.MaxResponseBytes = 4194304
		d2, err := ComputeDigests(p2)
		if err != nil {
			t.Fatalf("ComputeDigests(p2) error: %v", err)
		}

		if d1.OperationDigests["mall.product.create_basic"] == d2.OperationDigests["mall.product.create_basic"] {
			t.Fatal("expected create_basic digest to change when Manifest.Limits changes")
		}
		if d1.OperationDigests["mall.product.pure_local"] != d2.OperationDigests["mall.product.pure_local"] {
			t.Fatal("expected pure_local (no requests, no compose) digest unchanged when Manifest.Limits changes")
		}
	})

	t.Run("manifest auth and permission_keys_request change updates permission-gated operations", func(t *testing.T) {
		makePack := func(keysExpr, permPath string) *Pack {
			p := mustLoadKpMall(t)
			p.Manifest.Auth.KeysExpr = keysExpr
			for i := range p.Requests {
				if p.Requests[i].ID == "mall.auth.permission_keys" {
					p.Requests[i].Path = permPath
				}
			}
			p.Operations = append(p.Operations, Operation{
				APIVersion: APIVersionV02,
				Kind:       KindOperation,
				ID:         "mall.product.no_perm_op",
				Role:       "action",
				Title:      "无权限声明操作",
				OutputExpr: "'ok'",
			})
			return p
		}

		dBase, err := ComputeDigests(makePack("data.permission_keys", "/admin/auth/permission-keys"))
		if err != nil {
			t.Fatalf("ComputeDigests(base) error: %v", err)
		}
		dAuthExpr, err := ComputeDigests(makePack("data.perms", "/admin/auth/permission-keys"))
		if err != nil {
			t.Fatalf("ComputeDigests(authExpr) error: %v", err)
		}
		if dBase.OperationDigests["mall.product.set_level_price"] == dAuthExpr.OperationDigests["mall.product.set_level_price"] {
			t.Fatal("expected set_level_price digest to change when Manifest.Auth.KeysExpr changes")
		}
		if dBase.OperationDigests["mall.product.no_perm_op"] != dAuthExpr.OperationDigests["mall.product.no_perm_op"] {
			t.Fatal("expected no_perm_op digest unchanged when Manifest.Auth changes")
		}

		dPermReq, err := ComputeDigests(makePack("data.permission_keys", "/admin/auth/v2/permission-keys"))
		if err != nil {
			t.Fatalf("ComputeDigests(permReq) error: %v", err)
		}
		if dBase.OperationDigests["mall.product.create_basic"] == dPermReq.OperationDigests["mall.product.create_basic"] {
			t.Fatal("expected create_basic digest to change when permission_keys_request changes")
		}
	})

	t.Run("implicit request context_params and CEL ctx.<ident> tracked accurately", func(t *testing.T) {
		// 1. Implicit header-injected context_param (shop_id has header: X-Shop-Id).
		p1 := mustLoadKpMall(t)
		d1, err := ComputeDigests(p1)
		if err != nil {
			t.Fatalf("ComputeDigests(p1) error: %v", err)
		}
		p2 := mustLoadKpMall(t)
		cp := p2.Shared[0].ContextParams["shop_id"]
		cp.Header = "X-Store-Id"
		p2.Shared[0].ContextParams["shop_id"] = cp
		d2, err := ComputeDigests(p2)
		if err != nil {
			t.Fatalf("ComputeDigests(p2) error: %v", err)
		}
		if d1.OperationDigests["mall.product.create_basic"] == d2.OperationDigests["mall.product.create_basic"] {
			t.Fatal("expected create_basic digest to change when implicit header context_param shop_id changes")
		}

		// 2. CEL ctx.<ident> reference to a context_param without header/query/required.
		makeWithCELCtx := func(required bool) *Pack {
			p := mustLoadKpMall(t)
			p.Shared[0].ContextParams["tenant_zone"] = ContextParamDef{Required: required}
			for i := range p.Operations {
				if p.Operations[i].ID == "mall.product.set_tags" {
					p.Operations[i].Rules = append(p.Operations[i].Rules, RuleDef{
						ID:   "r_ctx_zone",
						Expr: "ctx.tenant_zone != ''",
					})
				}
			}
			return p
		}
		dc1, err := ComputeDigests(makeWithCELCtx(false))
		if err != nil {
			t.Fatalf("ComputeDigests(dc1) error: %v", err)
		}
		dc2, err := ComputeDigests(makeWithCELCtx(true))
		if err != nil {
			t.Fatalf("ComputeDigests(dc2) error: %v", err)
		}
		if dc1.OperationDigests["mall.product.set_tags"] == dc2.OperationDigests["mall.product.set_tags"] {
			t.Fatal("expected set_tags digest to change when ctx.tenant_zone changes")
		}
	})

	t.Run("repeated context_param reference does not leak object with same prefix", func(t *testing.T) {
		makePack := func(extraField bool) *Pack {
			p := &Pack{
				Manifest: Manifest{APIVersion: APIVersionV02, Kind: KindPack, ID: "ctx-test", Version: "1.0.0"},
				Shared: []Shared{{
					APIVersion: APIVersionV02,
					Kind:       KindShared,
					ID:         "mall.product.common",
					ContextParams: map[string]ContextParamDef{
						"zone": {Required: false},
					},
				}},
				Objects: []Object{{
					APIVersion: APIVersionV02,
					Kind:       KindObject,
					ID:         "mall.product",
					Identity:   ObjectIdentity{Key: "id"},
					Fields:     map[string]SchemaDef{"id": {Type: "string"}},
				}},
				Operations: []Operation{{
					APIVersion: APIVersionV02,
					Kind:       KindOperation,
					ID:         "mall.other.op",
					Role:       "action",
					Input: &SchemaDef{
						Type: "object",
						Properties: map[string]SchemaDef{
							"z1": {Type: "string", XFromContext: "mall.product.zone"},
							"z2": {Type: "string", XFromContext: "mall.product.zone"},
						},
					},
				}},
			}
			if extraField {
				p.Objects[0].Fields["extra"] = SchemaDef{Type: "string"}
			}
			return p
		}

		d1, err := ComputeDigests(makePack(false))
		if err != nil {
			t.Fatalf("ComputeDigests(1) error: %v", err)
		}
		d2, err := ComputeDigests(makePack(true))
		if err != nil {
			t.Fatalf("ComputeDigests(2) error: %v", err)
		}
		if d1.OperationDigests["mall.other.op"] != d2.OperationDigests["mall.other.op"] {
			t.Fatal("repeated context_param reference leaked unrelated object mall.product into closure")
		}
	})
}

func TestOperationClosureCrossNamespaceMacrosAndExtraSlots(t *testing.T) {
	t.Run("cross-namespace same-short-name macros resolve by callerNS", func(t *testing.T) {
		makePack := func(alphaExpr string) *Pack {
			return &Pack{
				Manifest: Manifest{APIVersion: APIVersionV02, Kind: KindPack, ID: "ns-test", Version: "1.0.0"},
				Shared: []Shared{
					{
						APIVersion: APIVersionV02,
						Kind:       KindShared,
						ID:         "alpha.common",
						Exprs: map[string]ExprMacroDef{
							"helper": {Params: []ExprParamDef{{Name: "x", Type: "int"}}, Expr: alphaExpr},
						},
					},
					{
						APIVersion: APIVersionV02,
						Kind:       KindShared,
						ID:         "beta.common",
						Exprs: map[string]ExprMacroDef{
							"helper": {Params: []ExprParamDef{{Name: "x", Type: "int"}}, Expr: "x > 100"},
						},
					},
				},
				Operations: []Operation{
					{
						APIVersion: APIVersionV02,
						Kind:       KindOperation,
						ID:         "alpha.do_a",
						Role:       "action",
						Rules:      []RuleDef{{ID: "r1", Expr: "helper(input.x)"}},
					},
					{
						APIVersion: APIVersionV02,
						Kind:       KindOperation,
						ID:         "beta.do_b",
						Role:       "action",
						Rules:      []RuleDef{{ID: "r1", Expr: "helper(input.x)"}},
					},
				},
			}
		}

		d1, err := ComputeDigests(makePack("x > 0"))
		if err != nil {
			t.Fatalf("ComputeDigests(1) error: %v", err)
		}
		d2, err := ComputeDigests(makePack("x > 10"))
		if err != nil {
			t.Fatalf("ComputeDigests(2) error: %v", err)
		}
		if d1.OperationDigests["alpha.do_a"] == d2.OperationDigests["alpha.do_a"] {
			t.Fatal("expected alpha.do_a digest to change when alpha.helper changes")
		}
		if d1.OperationDigests["beta.do_b"] != d2.OperationDigests["beta.do_b"] {
			t.Fatal("expected beta.do_b digest unchanged when alpha.helper changes")
		}
	})

	t.Run("effects.produces_key and recommend.when are scanned without pulling recommend.op", func(t *testing.T) {
		makePack := func(effectMacroExpr, recMacroExpr, targetRuleExpr string) *Pack {
			return &Pack{
				Manifest: Manifest{APIVersion: APIVersionV02, Kind: KindPack, ID: "slot-test", Version: "1.0.0"},
				Shared: []Shared{{
					APIVersion: APIVersionV02,
					Kind:       KindShared,
					ID:         "mall.common",
					Exprs: map[string]ExprMacroDef{
						"key_fn": {Params: []ExprParamDef{{Name: "v", Type: "string"}}, Expr: effectMacroExpr},
						"rec_fn": {Params: []ExprParamDef{{Name: "v", Type: "string"}}, Expr: recMacroExpr},
					},
				}},
				Objects: []Object{{
					APIVersion: APIVersionV02,
					Kind:       KindObject,
					ID:         "mall.item",
					Identity:   ObjectIdentity{Key: "id"},
					Fields:     map[string]SchemaDef{"id": {Type: "string"}},
				}},
				Operations: []Operation{
					{
						APIVersion: APIVersionV02,
						Kind:       KindOperation,
						ID:         "mall.create_item",
						Object:     "mall.item",
						Role:       "create",
						Effects: []OperationEffect{{
							Kind:        "create",
							Object:      "mall.item",
							ProducesKey: "key_fn(output.id)",
						}},
						Recommend: []RecommendItem{{
							ID:   "r_next",
							When: "rec_fn(output.id)",
							Op:   "mall.next_op",
						}},
					},
					{
						APIVersion: APIVersionV02,
						Kind:       KindOperation,
						ID:         "mall.next_op",
						Object:     "mall.item",
						Role:       "action",
						Rules:      []RuleDef{{ID: "r1", Expr: targetRuleExpr}},
					},
				},
			}
		}

		base, err := ComputeDigests(makePack("v", "v != ''", "true"))
		if err != nil {
			t.Fatalf("ComputeDigests(base) error: %v", err)
		}
		effMod, err := ComputeDigests(makePack("v + '_v2'", "v != ''", "true"))
		if err != nil {
			t.Fatalf("ComputeDigests(effMod) error: %v", err)
		}
		if base.OperationDigests["mall.create_item"] == effMod.OperationDigests["mall.create_item"] {
			t.Fatal("expected create_item digest to change when macro in effects.produces_key changes")
		}

		recMod, err := ComputeDigests(makePack("v", "v != 'none'", "true"))
		if err != nil {
			t.Fatalf("ComputeDigests(recMod) error: %v", err)
		}
		if base.OperationDigests["mall.create_item"] == recMod.OperationDigests["mall.create_item"] {
			t.Fatal("expected create_item digest to change when macro in recommend.when changes")
		}

		targetMod, err := ComputeDigests(makePack("v", "v != ''", "false"))
		if err != nil {
			t.Fatalf("ComputeDigests(targetMod) error: %v", err)
		}
		if base.OperationDigests["mall.create_item"] != targetMod.OperationDigests["mall.create_item"] {
			t.Fatal("expected create_item digest unchanged when recommended op rule changes")
		}
	})
}

func TestOperationClosureCycleSafety(t *testing.T) {
	p := &Pack{
		Manifest: Manifest{APIVersion: APIVersionV02, Kind: KindPack, ID: "cycle-test", Version: "1.0.0"},
		Shared: []Shared{{
			APIVersion: APIVersionV02,
			Kind:       KindShared,
			ID:         "cyc.common",
			Types: map[string]SchemaDef{
				"T1": {Ref: "type:cyc.T2"},
				"T2": {Ref: "type:cyc.T1"},
			},
			Exprs: map[string]ExprMacroDef{
				"m1": {Expr: "m2()"},
				"m2": {Expr: "m1()"},
			},
		}},
		Objects: []Object{
			{
				APIVersion: APIVersionV02,
				Kind:       KindObject,
				ID:         "cyc.obj_a",
				Identity:   ObjectIdentity{Key: "id"},
				Fields:     map[string]SchemaDef{"id": {Ref: "type:cyc.T1"}},
				Relations:  map[string]RelationDef{"b": {To: "cyc.obj_b", Cardinality: "one"}},
			},
			{
				APIVersion: APIVersionV02,
				Kind:       KindObject,
				ID:         "cyc.obj_b",
				Identity:   ObjectIdentity{Key: "id"},
				Fields:     map[string]SchemaDef{"id": {Type: "string"}},
				Relations:  map[string]RelationDef{"a": {To: "cyc.obj_a", Cardinality: "one"}},
			},
		},
		Operations: []Operation{
			{
				APIVersion: APIVersionV02,
				Kind:       KindOperation,
				ID:         "cyc.op_a",
				Object:     "cyc.obj_a",
				Role:       "action",
				Rules:      []RuleDef{{ID: "r1", Expr: "m1()"}},
				Compose:    []ComposeStep{{ID: "s1", Op: "cyc.op_b"}},
			},
			{
				APIVersion: APIVersionV02,
				Kind:       KindOperation,
				ID:         "cyc.op_b",
				Object:     "cyc.obj_b",
				Role:       "action",
				Compose:    []ComposeStep{{ID: "s1", Op: "cyc.op_a"}},
			},
		},
	}

	d, err := ComputeDigests(p)
	if err != nil {
		t.Fatalf("ComputeDigests on cyclic pack failed: %v", err)
	}
	assertValidDigestFormat(t, "BundleDigest", d.BundleDigest)
	assertValidDigestFormat(t, "SemanticDigest", d.SemanticDigest)
	assertValidDigestFormat(t, "op_a", d.OperationDigests["cyc.op_a"])
	assertValidDigestFormat(t, "op_b", d.OperationDigests["cyc.op_b"])
}

func TestSemanticDigestStripsVersionMenuAndRuleMessage(t *testing.T) {
	base := mustLoadKpMall(t)
	baseDigests, err := ComputeDigests(base)
	if err != nil {
		t.Fatalf("ComputeDigests(base) error: %v", err)
	}

	p := mustLoadKpMall(t)
	p.Manifest.Version = "1.0.1"
	p.Manifest.Scope[0].Menu = "商品中心/商品列表（改名）"
	for i := range p.Operations {
		if p.Operations[i].ID == "mall.product.set_level_price" {
			p.Operations[i].Rules[0].Message = "会员等级价格不得高于商品原价（新提示文案）"
		}
	}

	got, err := ComputeDigests(p)
	if err != nil {
		t.Fatalf("ComputeDigests(modified) error: %v", err)
	}
	if got.BundleDigest == baseDigests.BundleDigest {
		t.Fatal("expected BundleDigest to change when Version / Scope.Menu / Rule.Message changes")
	}
	if got.SemanticDigest != baseDigests.SemanticDigest {
		t.Fatalf("expected SemanticDigest unchanged: got %s, want %s", got.SemanticDigest, baseDigests.SemanticDigest)
	}
	for opID, want := range baseDigests.OperationDigests {
		if d := got.OperationDigests[opID]; d != want {
			t.Fatalf("expected OperationDigests[%s] unchanged: got %s, want %s", opID, d, want)
		}
	}
}

func TestComputeDigestsRejectsEmptyOrDuplicateOperationID(t *testing.T) {
	t.Run("empty operation id rejected", func(t *testing.T) {
		for _, badID := range []string{"", "   "} {
			p := mustLoadKpMall(t)
			p.Operations[0].ID = badID
			if _, err := ComputeDigests(p); err == nil {
				t.Fatalf("ComputeDigests with operation id=%q expected error, got nil", badID)
			}
		}
	})

	t.Run("duplicate operation id rejected", func(t *testing.T) {
		p := mustLoadKpMall(t)
		dupOp := p.Operations[0]
		p.Operations = append(p.Operations, dupOp)
		if _, err := ComputeDigests(p); err == nil {
			t.Fatal("ComputeDigests with duplicate operation id expected error, got nil")
		}
	})
}

func TestJCSRejectsUnsafeIntegers(t *testing.T) {
	const maxSafe int64 = (1 << 53) - 1 // 9007199254740991

	t.Run("boundary safe integers succeed", func(t *testing.T) {
		for _, tc := range []struct {
			in   int64
			want string
		}{
			{maxSafe, "9007199254740991"},
			{-maxSafe, "-9007199254740991"},
		} {
			got, err := marshalJCS(tc.in)
			if err != nil {
				t.Fatalf("marshalJCS(%d) error: %v", tc.in, err)
			}
			if string(got) != tc.want {
				t.Fatalf("marshalJCS(%d) = %s, want %s", tc.in, string(got), tc.want)
			}
		}
	})

	t.Run("integers beyond ±(2^53-1) rejected", func(t *testing.T) {
		for _, bad := range []any{
			maxSafe + 1,
			-(maxSafe + 1),
			int64(1874938291047281664),
			uint64(math.MaxUint64),
		} {
			if _, err := marshalJCS(bad); err == nil {
				t.Fatalf("marshalJCS(%v) expected error for unsafe integer, got nil", bad)
			}
		}

		// Also rejected when embedded inside Pack via SchemaDef.Default.
		p := mustLoadKpMall(t)
		f := p.Objects[0].Fields["version"]
		f.Default = int64(1874938291047281664)
		p.Objects[0].Fields["version"] = f
		if _, err := CanonicalBundleJSON(p); err == nil {
			t.Fatal("CanonicalBundleJSON with unsafe 64-bit integer in SchemaDef.Default expected error, got nil")
		}
	})
}
