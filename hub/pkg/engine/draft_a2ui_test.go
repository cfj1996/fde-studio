package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func loadKpMallWithDigests(t *testing.T) (*bizpack.Pack, bizpack.Digests) {
	t.Helper()
	p, digests := mustLoadKpMallPack(t)
	return p, digests
}

func TestDraftScenario1SingleSectionAndDualSyncPatch(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"prod_id":     "1001",
				"prod_nm":     "春季连衣裙",
				"min_prc":     19900,
				"sale_sts":    1,
				"detail_html": "<p>rich detail</p>",
				"ver":         2,
			},
		})
	}))
	defer srv.Close()

	pack, digests := loadKpMallWithDigests(t)
	eval, err := NewCELEvaluator(pack, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		t.Fatalf("NewCELEvaluator: %v", err)
	}
	exec, err := NewRequestExecutor(pack, RuntimeConfig{
		BaseURL:         srv.URL,
		AllowPrivateNet: true,
	}, eval)
	if err != nil {
		t.Fatalf("NewRequestExecutor: %v", err)
	}

	sess := &SessionContext{}
	sess.PushFocus(FocusItem{
		PackID:    pack.Manifest.ID,
		ObjectID:  "mall.product",
		Key:       "1001",
		Display:   "春季连衣裙",
		Fields:    map[string]any{"id": "1001", "name": "春季连衣裙"},
		FetchedAt: time.Now(),
	})

	mgr := NewDraftManager(pack, digests, exec, eval)
	draft, err := mgr.OpenDraft(ctx, principal, sess, []string{"mall.product.set_level_price"}, nil)
	if err != nil {
		t.Fatalf("OpenDraft Scenario 1 failed: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 prepare HTTP call, got %d", hits.Load())
	}
	if draft.Status != DraftEditing || draft.Revision != 1 || draft.Ready {
		t.Fatalf("initial draft state unexpected: status=%q rev=%d ready=%v", draft.Status, draft.Revision, draft.Ready)
	}
	if len(draft.Sections) != 1 || draft.Sections[0].Aspect != "level_price" {
		t.Fatalf("unexpected sections: %+v", draft.Sections)
	}
	sec := draft.Sections[0]
	if sec.Values["product_id"] != "1001" {
		t.Fatalf("product_id = %v, want 1001 from ActiveFocus", sec.Values["product_id"])
	}
	if len(sec.Missing) != 1 || sec.Missing[0] != "items" {
		t.Fatalf("Missing = %v, want [items]", sec.Missing)
	}
	if sec.Prepare == nil || sec.Prepare.Status != PrepareStatusReady {
		t.Fatalf("expected ready prepare outcome, got %+v", sec.Prepare)
	}

	// Project A2UI single-section form.
	form, err := mgr.ProjectA2UI(ctx, draft)
	if err != nil {
		t.Fatalf("ProjectA2UI failed: %v", err)
	}
	if form.SubmitAction != A2UISubmitActionFinishDraft {
		t.Fatalf("SubmitAction = %q, want %q", form.SubmitAction, A2UISubmitActionFinishDraft)
	}
	if form.PreferredSurface != "side_panel" {
		t.Fatalf("PreferredSurface = %q, want side_panel", form.PreferredSurface)
	}
	if len(form.Sections) != 1 {
		t.Fatalf("len(form.Sections) = %d, want 1", len(form.Sections))
	}
	var prodField, itemsField *A2UIField
	for i := range form.Sections[0].Fields {
		f := &form.Sections[0].Fields[i]
		switch f.Name {
		case "product_id":
			prodField = f
		case "items":
			itemsField = f
		}
	}
	if prodField == nil || prodField.Hidden || !prodField.ReadOnly || prodField.FromContext != "mall.product.id" {
		t.Fatalf("product_id A2UI field unexpected: %+v", prodField)
	}
	if itemsField == nil || itemsField.Widget != "table_editor" || itemsField.MobileCompact != "accordion_cards" {
		t.Fatalf("items A2UI field unexpected: %+v", itemsField)
	}
	if len(itemsField.Columns) != 3 || itemsField.Columns[1].Value != "vip" || itemsField.Columns[1].Label != "VIP价" {
		t.Fatalf("items columns unexpected: %+v", itemsField.Columns)
	}
	if len(itemsField.Rows) != 1 {
		t.Fatalf("expected fallback default row when product has no skus, got %+v", itemsField.Rows)
	}

	// Patch 1: UI hand-edit cell sku_1:vip = 99.00.
	if err := mgr.PatchDraft(ctx, draft, 1, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:vip", Value: "99.00"},
	}); err != nil {
		t.Fatalf("PatchDraft cell 1 failed: %v", err)
	}
	if draft.Revision != 2 || !draft.Ready {
		t.Fatalf("after patch 1: rev=%d ready=%v, want rev=2 ready=true", draft.Revision, draft.Ready)
	}

	// Patch 2: Chat dictation cell sku_1:svip = 88.00 (merges without overwriting vip).
	if err := mgr.PatchDraft(ctx, draft, 2, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:svip", Value: "88.00"},
	}); err != nil {
		t.Fatalf("PatchDraft cell 2 failed: %v", err)
	}
	if draft.Revision != 3 || !draft.Ready {
		t.Fatalf("after patch 2: rev=%d ready=%v, want rev=3 ready=true", draft.Revision, draft.Ready)
	}
	itemsSlice, ok := draft.Sections[0].Values["items"].([]any)
	if !ok || len(itemsSlice) != 2 {
		t.Fatalf("expected 2 merged cells in items, got %#v", draft.Sections[0].Values["items"])
	}

	// Stale revision conflict must fail and leave revision unchanged.
	if err := mgr.PatchDraft(ctx, draft, 1, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:vip", Value: "77.00"},
	}); err == nil {
		t.Fatalf("expected optimistic locking conflict error on stale baseRevision=1")
	}
	if draft.Revision != 3 {
		t.Fatalf("revision changed after conflict: got %d, want 3", draft.Revision)
	}

	// Unknown field rejected under additionalProperties: false.
	if err := mgr.PatchDraft(ctx, draft, 3, []DraftPatch{
		{SectionAspect: "level_price", Field: "nonexistent_field", Value: "x"},
	}); err == nil {
		t.Fatalf("expected error patching unknown field under additionalProperties:false")
	}
	if draft.Revision != 3 {
		t.Fatalf("revision changed after unknown field rejection: got %d, want 3", draft.Revision)
	}

	// Violate r_not_exceed_base against prepare.product.price (199.00).
	if err := mgr.PatchDraft(ctx, draft, 3, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:vip", Value: "250.00"},
	}); err != nil {
		t.Fatalf("PatchDraft rule violation failed unexpectedly: %v", err)
	}
	if draft.Ready {
		t.Fatalf("draft must not be Ready when vip price 250.00 > prepare.product.price 199.00")
	}
	if !hasRuleError(draft.Sections[0].RuleErrors, "r_not_exceed_base") {
		t.Fatalf("expected r_not_exceed_base error, got %+v", draft.Sections[0].RuleErrors)
	}

	// Fix vip price back to 99.00 -> Ready again.
	if err := mgr.PatchDraft(ctx, draft, 4, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:vip", Value: "99.00"},
	}); err != nil {
		t.Fatalf("PatchDraft fix failed: %v", err)
	}
	if !draft.Ready || len(draft.Sections[0].RuleErrors) != 0 {
		t.Fatalf("expected Ready=true after fix, got ready=%v errs=%+v", draft.Ready, draft.Sections[0].RuleErrors)
	}
}

func TestDraftScenario2MultiSectionComposeAndDualSourceRule(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	pack, digests := loadKpMallWithDigests(t)
	eval, err := NewCELEvaluator(pack, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		t.Fatalf("NewCELEvaluator: %v", err)
	}
	exec, err := NewRequestExecutor(pack, RuntimeConfig{
		BaseURL:         srv.URL,
		AllowPrivateNet: true,
	}, eval)
	if err != nil {
		t.Fatalf("NewRequestExecutor: %v", err)
	}

	// Session already has an old focused product; Scenario 2 upstream binding must take precedence!
	sess := &SessionContext{}
	sess.PushFocus(FocusItem{
		PackID:    pack.Manifest.ID,
		ObjectID:  "mall.product",
		Key:       "old-999",
		Display:   "旧商品",
		Fields:    map[string]any{"id": "old-999"},
		FetchedAt: time.Now(),
	})

	mgr := NewDraftManager(pack, digests, exec, eval)
	// Pass operations in REVERSE order to verify topological sorting puts basic before level_price.
	draft, err := mgr.OpenDraft(ctx, principal, sess, []string{
		"mall.product.set_level_price",
		"mall.product.create_basic",
	}, nil)
	if err != nil {
		t.Fatalf("OpenDraft Scenario 2 failed: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls in Scenario 2 when product_id is $pending, got %d", hits.Load())
	}
	if len(draft.Sections) != 2 {
		t.Fatalf("len(Sections) = %d, want 2", len(draft.Sections))
	}
	if draft.Sections[0].Aspect != "basic" || draft.Sections[1].Aspect != "level_price" {
		t.Fatalf("topological order wrong: [%s, %s], want [basic, level_price]", draft.Sections[0].Aspect, draft.Sections[1].Aspect)
	}
	lpSec := draft.Sections[1]
	if lpSec.Values["product_id"] != PendingUpstreamSentinel {
		t.Fatalf("level_price.product_id = %v, want %q", lpSec.Values["product_id"], PendingUpstreamSentinel)
	}
	bind, ok := lpSec.UpstreamBind["product_id"]
	if !ok || bind.FromAspect != "basic" || bind.FromOpID != "mall.product.create_basic" || bind.OutputField != "product_id" {
		t.Fatalf("UpstreamBind[product_id] unexpected: %+v", bind)
	}

	// Project composed single A2UIForm.
	form, err := mgr.ProjectA2UI(ctx, draft)
	if err != nil {
		t.Fatalf("ProjectA2UI Scenario 2 failed: %v", err)
	}
	if form.SubmitAction != A2UISubmitActionFinishDraft {
		t.Fatalf("SubmitAction = %q, want %q", form.SubmitAction, A2UISubmitActionFinishDraft)
	}
	if form.PreferredSurface != "side_panel" {
		t.Fatalf("PreferredSurface = %q, want side_panel (widest of inline_card & side_panel)", form.PreferredSurface)
	}
	if len(form.Sections) != 2 || form.Sections[0].Aspect != "basic" || form.Sections[1].Aspect != "level_price" {
		t.Fatalf("form sections unexpected: %+v", form.Sections)
	}
	var hiddenProd bool
	for _, f := range form.Sections[1].Fields {
		if f.Name == "product_id" {
			hiddenProd = f.Hidden
		}
	}
	if !hiddenProd {
		t.Fatalf("expected level_price.product_id to be hidden in Scenario 2 composed A2UIForm")
	}

	// Fill basic + level_price with VIP price 250.00 > draft basic.price 199.00 -> dual-source CEL blocks!
	err = mgr.PatchDraft(ctx, draft, draft.Revision, []DraftPatch{
		{SectionAspect: "basic", Field: "name", Value: "秋季卫衣"},
		{SectionAspect: "basic", Field: "category_id", Value: "cat-10"},
		{SectionAspect: "basic", Field: "price", Value: "199.00"},
		{SectionAspect: "level_price", Field: "items", Value: []any{
			map[string]any{"level": "vip", "price": "250.00"},
		}},
	})
	if err != nil {
		t.Fatalf("PatchDraft Scenario 2 invalid price failed: %v", err)
	}
	if draft.Ready {
		t.Fatalf("expected Ready=false when VIP price 250.00 exceeds draft.basic.price 199.00")
	}
	if !hasRuleError(draft.Sections[1].RuleErrors, "r_not_exceed_base") {
		t.Fatalf("expected r_not_exceed_base on level_price, got %+v", draft.Sections[1].RuleErrors)
	}

	// Fix VIP price to 99.00 -> Ready=true!
	err = mgr.PatchDraft(ctx, draft, draft.Revision, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", Value: []any{
			map[string]any{"level": "vip", "price": "99.00"},
		}},
	})
	if err != nil {
		t.Fatalf("PatchDraft Scenario 2 fix failed: %v", err)
	}
	if !draft.Ready || len(draft.Sections[1].RuleErrors) != 0 {
		t.Fatalf("expected Ready=true after fix, got ready=%v errs=%+v", draft.Ready, draft.Sections[1].RuleErrors)
	}

	// Lower basic.price to 80.00 -> cross-section re-eval immediately catches VIP 99.00 > 80.00!
	err = mgr.PatchDraft(ctx, draft, draft.Revision, []DraftPatch{
		{SectionAspect: "basic", Field: "price", Value: "80.00"},
	})
	if err != nil {
		t.Fatalf("PatchDraft lower basic.price failed: %v", err)
	}
	if draft.Ready || !hasRuleError(draft.Sections[1].RuleErrors, "r_not_exceed_base") {
		t.Fatalf("lowering basic.price must trigger cross-section r_not_exceed_base, ready=%v errs=%+v", draft.Ready, draft.Sections[1].RuleErrors)
	}
}

func TestDraftUIFallbackSequentialQuestions(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}

	pack, digests := loadKpMallWithDigests(t)
	eval, err := NewCELEvaluator(pack, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		t.Fatalf("NewCELEvaluator: %v", err)
	}
	mgr := NewDraftManager(pack, digests, nil, eval)

	draft, err := mgr.OpenDraft(ctx, principal, nil, []string{
		"mall.product.create_basic",
		"mall.product.set_level_price",
	}, nil)
	if err != nil {
		t.Fatalf("OpenDraft failed: %v", err)
	}

	steps := []struct {
		aspect string
		field  string
		title  string
		value  any
	}{
		{"basic", "name", "商品名称", "羊绒大衣"},
		{"basic", "category_id", "商品分类", "cat-99"},
		{"basic", "price", "原价", "599.00"},
		{"level_price", "items", "等级价格明细", []any{map[string]any{"level": "vip", "price": "499.00"}}},
	}

	for _, st := range steps {
		q := mgr.NextFallbackQuestion(draft)
		if q == nil {
			t.Fatalf("expected fallback question for %s.%s, got nil", st.aspect, st.field)
		}
		if q.SectionAspect != st.aspect || q.Field != st.field || q.Title != st.title {
			t.Fatalf("NextFallbackQuestion = %+v, want (%s, %s, %s)", q, st.aspect, st.field, st.title)
		}
		if err := mgr.PatchDraft(ctx, draft, draft.Revision, []DraftPatch{
			{SectionAspect: st.aspect, Field: st.field, Value: st.value},
		}); err != nil {
			t.Fatalf("PatchDraft(%s.%s) failed: %v", st.aspect, st.field, err)
		}
	}

	if q := mgr.NextFallbackQuestion(draft); q != nil {
		t.Fatalf("expected nil fallback question once all fields filled, got %+v", q)
	}
	if !draft.Ready {
		t.Fatalf("expected draft.Ready == true once all required fields filled validly")
	}
}

func TestDraftSecurityPermissionsAndImmutability(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}

	pack, digests := loadKpMallWithDigests(t)
	eval, err := NewCELEvaluator(pack, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		t.Fatalf("NewCELEvaluator: %v", err)
	}
	mgr := NewDraftManager(pack, digests, nil, eval)

	// Permission check via OpenDraftWithPermissions: holding only product:create cannot open set_level_price.
	if _, err := mgr.OpenDraftWithPermissions(ctx, principal, []string{"product:create"}, nil, []string{
		"mall.product.create_basic",
		"mall.product.set_level_price",
	}, nil); err == nil {
		t.Fatalf("expected permission error when lacking price:set")
	}

	// Valid permissions succeed.
	initMap := map[string]map[string]any{
		"basic": {"name": "初始商品", "price": "100.00"},
	}
	draft, err := mgr.OpenDraftWithPermissions(ctx, principal, []string{"product:create"}, nil, []string{
		"mall.product.create_basic",
	}, initMap)
	if err != nil {
		t.Fatalf("OpenDraftWithPermissions with valid perms failed: %v", err)
	}
	// Mutating caller initial map must not mutate draft.
	initMap["basic"]["name"] = "tampered"
	if draft.Sections[0].Values["name"] != "初始商品" {
		t.Fatalf("caller initial map mutation leaked into draft: %v", draft.Sections[0].Values["name"])
	}

	// Reject unknown operation.
	if _, err := mgr.OpenDraft(ctx, principal, nil, []string{"mall.product.does_not_exist"}, nil); err == nil {
		t.Fatalf("expected error for unknown op")
	}

	// Reject internal_only operation.
	pInternal := cloneKpMallPack(t)
	pInternal.Operations = append(pInternal.Operations, bizpack.Operation{
		APIVersion:     bizpack.APIVersionV02,
		Kind:           bizpack.KindOperation,
		ID:             "mall.product.internal_sync",
		Object:         "mall.product",
		Role:           "action",
		Aspect:         "sync",
		Exposure:       "internal_only",
		Title:          "内部同步",
		PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:sync"}},
	})
	mgrInternal := NewDraftManager(pInternal, digests, nil, eval)
	if _, err := mgrInternal.OpenDraft(ctx, principal, nil, []string{"mall.product.internal_sync"}, nil); err == nil || !strings.Contains(err.Error(), "internal_only") {
		t.Fatalf("expected internal_only rejection error, got %v", err)
	}

	// Readonly kill-switch blocks opening write drafts.
	roExec, err := NewRequestExecutor(pack, RuntimeConfig{
		BaseURL:         "https://kp.example.com",
		AllowPrivateNet: true,
		KillSwitch:      draftTestKillSwitch{mode: KillSwitchReadOnly},
	}, eval)
	if err != nil {
		t.Fatalf("NewRequestExecutor(readonly): %v", err)
	}
	roMgr := NewDraftManager(pack, digests, roExec, eval)
	if _, err := roMgr.OpenDraft(ctx, principal, nil, []string{"mall.product.create_basic"}, nil); err == nil {
		t.Fatalf("expected readonly kill-switch to block opening write draft")
	}

	// Patching an awaiting_confirm draft resets status back to editing and bumps Revision;
	// patching a scalar field with CellKey is rejected atomically.
	draft.Status = DraftAwaitingConfirm
	revBefore := draft.Revision
	if err := mgr.PatchDraft(ctx, draft, revBefore, []DraftPatch{
		{SectionAspect: "basic", Field: "name", CellKey: "row:col", Value: "bad"},
	}); err == nil {
		t.Fatalf("expected error using CellKey on non-array field")
	}
	if draft.Revision != revBefore || draft.Status != DraftAwaitingConfirm {
		t.Fatalf("rejected patch mutated draft: rev=%d status=%q", draft.Revision, draft.Status)
	}
	if err := mgr.PatchDraft(ctx, draft, revBefore, []DraftPatch{
		{SectionAspect: "basic", Field: "category_id", Value: "cat-1"},
	}); err != nil {
		t.Fatalf("PatchDraft on awaiting_confirm failed: %v", err)
	}
	if draft.Status != DraftEditing || draft.Revision != revBefore+1 {
		t.Fatalf("expected editing status and revision+1 after patch, got status=%q rev=%d", draft.Status, draft.Revision)
	}
}

type draftTestKillSwitch struct {
	mode KillSwitchMode
}

func (s draftTestKillSwitch) Check(_ context.Context, _, _, _ string) KillSwitchMode {
	return s.mode
}

func hasRuleError(errs []RuleError, ruleID string) bool {
	for _, e := range errs {
		if e.RuleID == ruleID {
			return true
		}
	}
	return false
}

type capturePrincipalTokenProvider struct {
	last Principal
}

func (c *capturePrincipalTokenProvider) AccessToken(_ context.Context, p Principal, _ string) (string, error) {
	c.last = p
	return "tok-test", nil
}

func TestDraftOptionalFieldRuleAndPreparePrincipalPreservation(t *testing.T) {
	ctx := context.Background()

	t.Run("optional_field_rule_is_not_bypassed_when_missing", func(t *testing.T) {
		p := cloneKpMallPack(t)
		_, digests := loadKpMallWithDigests(t)
		for i := range p.Operations {
			if p.Operations[i].ID == "mall.product.create_basic" {
				p.Operations[i].Rules = append(p.Operations[i].Rules, bizpack.RuleDef{
					ID:      "r_require_images_for_featured",
					Expr:    "input.name != 'featured' || (has(input.images) && size(input.images) > 0)",
					Message: "精选商品必须上传主图",
				})
				p.Operations[i].Rules = append(p.Operations[i].Rules, bizpack.RuleDef{
					ID:      "r_shop_ctx_required",
					Expr:    "ctx.shop_id == 'shop-99' && ctx.env.shop_id == 'shop-99'",
					Message: "门店上下文不匹配",
				})
			}
		}
		eval, err := NewCELEvaluator(p, DefaultCELTimeout, DefaultCELCostLimit)
		if err != nil {
			t.Fatalf("NewCELEvaluator: %v", err)
		}
		mgr := NewDraftManager(p, digests, nil, eval)
		sess := &SessionContext{EnvParams: map[string]any{"shop_id": "shop-99"}}
		principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}

		draft, err := mgr.OpenDraft(ctx, principal, sess, []string{"mall.product.create_basic"}, map[string]map[string]any{
			"basic": {"name": "featured", "category_id": "cat-1", "price": "100.00"},
		})
		if err != nil {
			t.Fatalf("OpenDraft: %v", err)
		}
		if draft.Ready {
			t.Fatalf("draft must NOT be Ready when optional-field rule r_require_images_for_featured is violated")
		}
		if !hasRuleError(draft.Sections[0].RuleErrors, "r_require_images_for_featured") {
			t.Fatalf("expected r_require_images_for_featured, got %+v", draft.Sections[0].RuleErrors)
		}
		if hasRuleError(draft.Sections[0].RuleErrors, "r_shop_ctx_required") {
			t.Fatalf("expected ctx.shop_id == shop-99 to pass, got %+v", draft.Sections[0].RuleErrors)
		}

		// Supplying optional images satisfies the rule -> Ready becomes true.
		err = mgr.PatchDraft(ctx, draft, draft.Revision, []DraftPatch{
			{SectionAspect: "basic", Field: "images", Value: []any{map[string]any{"url": "https://img.example.com/1.png"}}},
		})
		if err != nil {
			t.Fatalf("PatchDraft images: %v", err)
		}
		if !draft.Ready || len(draft.Sections[0].RuleErrors) != 0 {
			t.Fatalf("expected Ready=true after providing optional images, ready=%v errs=%+v", draft.Ready, draft.Sections[0].RuleErrors)
		}
	})

	t.Run("patch_triggered_prepare_preserves_principal_upstream_user_and_epoch", func(t *testing.T) {
		var gotShopHeader string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotShopHeader = r.Header.Get("X-Shop-Id")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"prod_id": "2002", "prod_nm": "测试商品", "min_prc": 15000, "sale_sts": 1, "ver": 1},
			})
		}))
		defer srv.Close()

		p, digests := loadKpMallWithDigests(t)
		eval, err := NewCELEvaluator(p, DefaultCELTimeout, DefaultCELCostLimit)
		if err != nil {
			t.Fatalf("NewCELEvaluator: %v", err)
		}
		tokProv := &capturePrincipalTokenProvider{}
		exec, err := NewRequestExecutor(p, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			Tokens:          tokProv,
		}, eval)
		if err != nil {
			t.Fatalf("NewRequestExecutor: %v", err)
		}

		principal := Principal{
			TenantID:     "t1",
			FDEUserID:    "u1",
			UpstreamUser: "kp-admin-77",
			SessionID:    "s1",
			PolicyEpoch:  9,
		}
		sess := &SessionContext{EnvParams: map[string]any{"shop_id": "shop-77"}}
		mgr := NewDraftManager(p, digests, exec, eval)

		// Open set_level_price WITHOUT focused product -> prepare deferred until product_id patched.
		draft, err := mgr.OpenDraft(ctx, principal, sess, []string{"mall.product.set_level_price"}, nil)
		if err != nil {
			t.Fatalf("OpenDraft: %v", err)
		}
		if draft.Sections[0].Prepare != nil {
			t.Fatalf("expected prepare to be deferred while product_id is missing")
		}

		// Patch product_id -> triggers RunPrepare with preserved UpstreamUser, PolicyEpoch, and X-Shop-Id.
		if err := mgr.PatchDraft(ctx, draft, draft.Revision, []DraftPatch{
			{SectionAspect: "level_price", Field: "product_id", Value: "2002"},
		}); err != nil {
			t.Fatalf("PatchDraft(product_id): %v", err)
		}
		if tokProv.last.UpstreamUser != "kp-admin-77" || tokProv.last.PolicyEpoch != 9 {
			t.Fatalf("RunPrepare principal lost fields: got %+v, want UpstreamUser=kp-admin-77 PolicyEpoch=9", tokProv.last)
		}
		if gotShopHeader != "shop-77" {
			t.Fatalf("X-Shop-Id header = %q, want shop-77", gotShopHeader)
		}
	})
}
