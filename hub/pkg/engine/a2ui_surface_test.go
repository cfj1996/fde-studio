package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func loadTestKpMallPack(t *testing.T) *bizpack.Pack {
	t.Helper()
	p, err := bizpack.LoadDir(os.DirFS(filepath.Join("..", "bizpack", "testdata", "kp-mall")))
	if err != nil {
		t.Fatalf("LoadDir kp-mall: %v", err)
	}
	return p
}

func TestProjectA2UIEvaluatesRowDisabledAndTruncates500Rows(t *testing.T) {
	p := loadTestKpMallPack(t)
	// Override cell disabled_when to a custom FlowLang expression (not status != 'on_sale').
	ui := p.UISections[0]
	fo := ui.Overrides.Fields["items"]
	fo.Cell.DisabledWhen = "row.stock == 0 || row.locked == true"
	fo.Cell.DisabledReason = "无库存或已锁定不可调价"
	ui.Overrides.Fields["items"] = fo
	ui.Overrides.Layout = []bizpack.UILayoutGroup{
		{ID: "g1", Type: "collapsible", Title: "高级调价", DefaultCollapsed: true, Fields: []string{"items"}},
	}
	p.UISections[0] = ui

	dig, err := bizpack.ComputeDigests(p)
	if err != nil {
		t.Fatalf("ComputeDigests: %v", err)
	}
	dm := NewDraftManager(p, dig, nil, nil)
	draft := &SessionPlanDraft{
		ID:       "draft_1",
		Revision: 1,
		Status:   DraftEditing,
		Sections: []DraftSection{
			{
				OpID:   "mall.product.set_level_price",
				Aspect: "level_price",
				Title:  "等级价",
				Values: map[string]any{"product_id": "P1"},
				Prepare: &PrepareOutcome{
					Steps: map[string]any{
						"product": map[string]any{
							"skus": []any{
								map[string]any{"id": "s1", "name": "正常", "stock": 10, "locked": false},
								map[string]any{"id": "s2", "name": "缺货", "stock": 0, "locked": false},
								map[string]any{"id": "s3", "name": "锁定", "stock": 5, "locked": true},
							},
						},
					},
				},
			},
		},
	}

	form, err := dm.ProjectA2UI(context.Background(), draft)
	if err != nil {
		t.Fatalf("ProjectA2UI: %v", err)
	}
	if len(form.Sections) != 1 || len(form.Sections[0].Layout) != 1 {
		t.Fatalf("expected section with layout group, got %+v", form.Sections)
	}
	var itemsField *A2UIField
	for i := range form.Sections[0].Fields {
		if form.Sections[0].Fields[i].Name == "items" {
			itemsField = &form.Sections[0].Fields[i]
			break
		}
	}
	if itemsField == nil || len(itemsField.Rows) != 3 {
		t.Fatalf("expected 3 rows on items field, got %+v", itemsField)
	}
	r0 := itemsField.Rows[0].(map[string]any)
	r1 := itemsField.Rows[1].(map[string]any)
	r2 := itemsField.Rows[2].(map[string]any)
	if r0["_row_disabled"] == true {
		t.Fatalf("row 0 should not be disabled: %+v", r0)
	}
	if r1["_row_disabled"] != true || r1["_row_disabled_reason"] != "无库存或已锁定不可调价" {
		t.Fatalf("row 1 should be disabled with reason, got %+v", r1)
	}
	if r2["_row_disabled"] != true {
		t.Fatalf("row 2 should be disabled, got %+v", r2)
	}

	// Verify 500-row hard cap truncation.
	bigSkus := make([]any, 520)
	for i := range bigSkus {
		bigSkus[i] = map[string]any{"id": fmt.Sprintf("sku_%d", i), "name": fmt.Sprintf("SKU %d", i), "stock": 1, "locked": false}
	}
	draft.Sections[0].Prepare.Steps["product"] = map[string]any{"skus": bigSkus}
	surface, err := dm.ProjectA2UISurface(context.Background(), draft)
	if err != nil {
		t.Fatalf("ProjectA2UISurface: %v", err)
	}
	if surface.CatalogVersion != "core-v1" || surface.Mode != "form" || surface.Form == nil {
		t.Fatalf("unexpected surface: %+v", surface)
	}
	for _, f := range surface.Form.Sections[0].Fields {
		if f.Name == "items" {
			if len(f.Rows) != MaxA2UITableRows || !f.RowsTruncated || f.TotalRows != 520 {
				t.Fatalf("expected 500 truncated rows (total=520), got len=%d truncated=%v total=%d", len(f.Rows), f.RowsTruncated, f.TotalRows)
			}
		}
	}
}

func TestProjectA2UIViewExplicitAndAutoDerived(t *testing.T) {
	p := loadTestKpMallPack(t)
	p.UIViews = []bizpack.UIView{
		{
			APIVersion:       bizpack.APIVersionV02,
			Kind:             bizpack.KindUIView,
			ID:               "mall.ui.product_detail_view",
			ForOperation:     "mall.product.get",
			Title:            "商品经营视图",
			PreferredSurface: "inline_card",
			Blocks: []bizpack.UIViewBlock{
				{ID: "kpis", Type: "kpi_grid", ItemsExpr: "result.kpis"},
				{
					ID: "trend", Type: "chart", ChartType: "line", RowsExpr: "result.series", XField: "date",
					YFields: []bizpack.UIChartSeries{{Field: "gmv", Label: "成交额", Format: "currency"}},
				},
				{
					ID: "skus", Type: "data_table", RowsExpr: "result.skus", RowKey: "id",
					Columns: []bizpack.UIDataTableColumn{{Field: "name", Label: "规格"}, {Field: "price", Label: "售价"}},
					RowActions: []bizpack.UIRowAction{
						{ID: "edit_price", Label: "调价", Op: "mall.product.set_level_price", Prefill: map[string]string{"product_id": "row.id"}},
					},
				},
			},
		},
	}
	dig, _ := bizpack.ComputeDigests(p)
	dm := NewDraftManager(p, dig, nil, nil)

	data := map[string]any{
		"kpis":   []any{map[string]any{"label": "7日GMV", "value": "¥128,400", "delta": "+12.5%"}},
		"series": []any{map[string]any{"date": "01-01", "gmv": 10000}, map[string]any{"date": "01-02", "gmv": 14500}},
		"skus":   []any{map[string]any{"id": "sku_1", "name": "黑色 M", "price": "199.00"}},
	}
	view, err := dm.ProjectA2UIView(context.Background(), "mall.product.get", data)
	if err != nil {
		t.Fatalf("ProjectA2UIView: %v", err)
	}
	if view.Title != "商品经营视图" || len(view.Blocks) != 3 {
		t.Fatalf("unexpected view: %+v", view)
	}
	tbl := view.Blocks[2]
	if len(tbl.Rows) != 1 || len(tbl.RowActions) != 1 {
		t.Fatalf("expected 1 row and 1 row_action, got %+v", tbl)
	}
	if len(tbl.ResolvedRowActions) != 1 || tbl.ResolvedRowActions[0]["edit_price"]["product_id"] != "sku_1" {
		t.Fatalf("expected resolved row prefill product_id=sku_1, got %+v", tbl.ResolvedRowActions)
	}

	// Auto-derived view when no explicit UIView is configured.
	p.UIViews = nil
	dmAuto := NewDraftManager(p, dig, nil, nil)
	autoView, err := dmAuto.ProjectA2UIView(context.Background(), "mall.product.get", []any{
		map[string]any{"id": "P1", "name": "春季外套", "price": "299.00"},
	})
	if err != nil {
		t.Fatalf("ProjectA2UIView auto: %v", err)
	}
	if len(autoView.Blocks) != 1 || autoView.Blocks[0].Type != "data_table" {
		t.Fatalf("expected auto-derived data_table block, got %+v", autoView.Blocks)
	}
}

func TestPatchDraftRecordListRowOps(t *testing.T) {
	p := loadTestKpMallPack(t)
	dig, _ := bizpack.ComputeDigests(p)
	dm := NewDraftManager(p, dig, nil, nil)
	draft := &SessionPlanDraft{
		ID:       "draft_rec",
		Revision: 1,
		Status:   DraftEditing,
		Sections: []DraftSection{
			{
				OpID:   "mall.product.set_level_price",
				Aspect: "level_price",
				Values: map[string]any{
					"product_id": "P1",
					"items": []any{
						map[string]any{"_row_id": "r1", "sku_id": "S1", "price": "99.00"},
						map[string]any{"_row_id": "r2", "sku_id": "S2", "price": "109.00"},
					},
				},
			},
		},
	}

	// Insert row r3
	err := dm.PatchDraft(context.Background(), draft, 1, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", RowOp: RowOpInsert, RowID: "r3", Value: map[string]any{"sku_id": "S3", "price": "129.00"}},
	})
	if err != nil {
		t.Fatalf("insert_row failed: %v", err)
	}
	// Update row r2 by stable _row_id
	err = dm.PatchDraft(context.Background(), draft, 2, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", RowOp: RowOpUpdate, RowID: "r2", Value: map[string]any{"price": "89.00"}},
	})
	if err != nil {
		t.Fatalf("update_row failed: %v", err)
	}
	// Delete row r1 by stable _row_id
	err = dm.PatchDraft(context.Background(), draft, 3, []DraftPatch{
		{SectionAspect: "level_price", Field: "items", RowOp: RowOpDelete, RowID: "r1"},
	})
	if err != nil {
		t.Fatalf("delete_row failed: %v", err)
	}
	rows := normalizeMapSlice(draft.Sections[0].Values["items"])
	if len(rows) != 2 || rows[0]["_row_id"] != "r2" || rows[0]["price"] != "89.00" || rows[1]["_row_id"] != "r3" {
		t.Fatalf("unexpected rows after row ops: %+v", rows)
	}
}

func TestValueSetQuerySearchTreeLazyAndResolveIDs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/org/children"):
			pid := r.URL.Query().Get("parent_id")
			if pid == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []any{
						map[string]any{"id": "d_east", "name": "华东大区", "child_count": 2, "full_path": "华东大区"},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []any{
					map[string]any{"id": "d_sh", "name": "上海一店", "child_count": 0, "full_path": "华东大区 / 上海一店"},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/api/org/search"):
			q := r.URL.Query().Get("q")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []any{
					map[string]any{"id": "d_sh", "name": "上海一店(" + q + ")", "child_count": 0, "full_path": "华东大区 / 上海一店"},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/api/org/by-ids"):
			ids := r.URL.Query().Get("ids")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []any{
					map[string]any{"id": ids, "name": "已回显门店-" + ids, "full_path": "华东大区 / 已回显门店"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	yamlDoc := `apiVersion: bizpack.fde.dev/v0.2
kind: pack
id: org-pack
version: 0.1.0
security_epoch: 1
---
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: org.children
effect: read
method: GET
path: /api/org/children
query:
  parent_id: "has(params.parent_id) ? params.parent_id : ''"
---
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: org.search
effect: read
method: GET
path: /api/org/search
query:
  q: "has(params.q) ? params.q : ''"
---
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: org.resolve
effect: read
method: GET
path: /api/org/by-ids
query:
  ids: "has(params.ids) ? params.ids : ''"
---
apiVersion: bizpack.fde.dev/v0.2
kind: value_set
id: org.tree
mode: tree_lazy
load_request: org.children
search_request: org.search
resolve_request: org.resolve
parent_param: parent_id
items_expr: "data.items"
value_expr: "item.id"
label_expr: "item.name"
has_children_expr: "item.child_count > 0"
path_expr: "item.full_path"
cache_ttl_s: 60
`
	pack, err := bizpack.LoadSingleFile(strings.NewReader(yamlDoc), "org.yaml")
	if err != nil {
		t.Fatalf("LoadSingleFile: %v", err)
	}
	eval, err := NewCELEvaluator(pack, 0, 0)
	if err != nil {
		t.Fatalf("NewCELEvaluator: %v", err)
	}
	reqExec, err := NewRequestExecutor(pack, RuntimeConfig{BaseURL: srv.URL, AllowPrivateNet: true}, eval)
	if err != nil {
		t.Fatalf("NewRequestExecutor: %v", err)
	}
	cache := NewValueSetCache(pack, reqExec, nil)
	p := Principal{TenantID: "t1", FDEUserID: "u1", PolicyEpoch: 1}

	// 1. Lazy root load
	rootPage, err := cache.Query(context.Background(), p, "org.tree", ValueSetQuery{})
	if err != nil || len(rootPage.Items) != 1 || !rootPage.Items[0].HasChildren {
		t.Fatalf("unexpected root page: %+v err=%v", rootPage, err)
	}
	// 2. Lazy children load
	childPage, err := cache.Query(context.Background(), p, "org.tree", ValueSetQuery{ParentID: "d_east"})
	if err != nil || len(childPage.Items) != 1 || childPage.Items[0].Value != "d_sh" || childPage.Items[0].HasChildren {
		t.Fatalf("unexpected child page: %+v err=%v", childPage, err)
	}
	// 3. Remote search with path breadcrumb
	searchPage, err := cache.Query(context.Background(), p, "org.tree", ValueSetQuery{Query: "上海"})
	if err != nil || len(searchPage.Items) != 1 || !strings.Contains(searchPage.Items[0].Path, "华东大区") {
		t.Fatalf("unexpected search page: %+v err=%v", searchPage, err)
	}
	// 4. Resolve by IDs
	resolvedPage, err := cache.Query(context.Background(), p, "org.tree", ValueSetQuery{IDs: []string{"d_sh"}})
	if err != nil || len(resolvedPage.Items) != 1 || resolvedPage.Items[0].Label != "已回显门店-d_sh" {
		t.Fatalf("unexpected resolved page: %+v err=%v", resolvedPage, err)
	}
}
