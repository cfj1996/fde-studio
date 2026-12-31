package bizpack

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoreCatalogMatchesSharedJSON(t *testing.T) {
	cat := CoreUICatalog()
	if cat.Version != "core-v1" {
		t.Fatalf("expected catalog version core-v1, got %q", cat.Version)
	}
	for _, want := range []string{
		"stack", "columns", "tabs", "collapsible",
		"text_input", "decimal_input", "date_range_picker", "multi_select",
		"remote_select", "tree_select", "media_gallery", "matrix_editor", "record_list",
		"kpi_grid", "choice_cards", "data_table", "detail_card", "chart", "media_preview", "markdown_block", "status_timeline", "alert_banner",
		"confirm_diff",
	} {
		if _, ok := cat.ResolveComponent(want); !ok {
			t.Fatalf("expected component %q to exist in core-v1 catalog", want)
		}
	}
	if canon, ok := cat.ResolveComponent("table_editor"); !ok || canon != "matrix_editor" {
		t.Fatalf("expected alias table_editor -> matrix_editor, got (%q, %v)", canon, ok)
	}
	if canon, ok := cat.ResolveComponent("array_editor"); !ok || canon != "record_list" {
		t.Fatalf("expected alias array_editor -> record_list, got (%q, %v)", canon, ok)
	}

	sharedPath := filepath.Join("..", "..", "..", "packages", "a2ui-kit", "catalog", "core-v1.json")
	sharedBytes, err := os.ReadFile(sharedPath)
	if err != nil {
		t.Fatalf("read shared catalog: %v", err)
	}
	if !bytes.Equal(bytes.TrimSpace(sharedBytes), bytes.TrimSpace(embeddedCoreCatalogJSON)) {
		t.Fatalf("hub/pkg/bizpack/catalog_core_v1.json drifted from packages/a2ui-kit/catalog/core-v1.json")
	}
}

func TestUIViewAndExtendedValueSetLoadAndValidate(t *testing.T) {
	yamlDoc := `apiVersion: bizpack.fde.dev/v0.2
kind: pack
id: demo-ui
version: 0.1.0
security_epoch: 1
title: Demo UI Pack
---
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: demo.suppliers.list
effect: read
method: GET
path: /api/suppliers
---
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: demo.suppliers.search
effect: read
method: GET
path: /api/suppliers/search
---
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: demo.suppliers.resolve
effect: read
method: GET
path: /api/suppliers/by-ids
---
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: demo.sales.trend
effect: read
method: GET
path: /api/sales/trend
---
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: demo.po.create
effect: write
method: POST
path: /api/po
---
apiVersion: bizpack.fde.dev/v0.2
kind: value_set
id: demo.suppliers
mode: search
load_request: demo.suppliers.list
search_request: demo.suppliers.search
resolve_request: demo.suppliers.resolve
depends_on: [warehouse_id]
value_expr: "item.id"
label_expr: "item.name"
path_expr: "item.region_path"
---
apiVersion: bizpack.fde.dev/v0.2
kind: operation
id: demo.sales.query_trend
role: query
title: 销售趋势查询
permission_keys:
  all_of: [sales:read]
prepare:
  steps:
    - id: load_trend
      call: demo.sales.trend
---
apiVersion: bizpack.fde.dev/v0.2
kind: operation
id: demo.po.submit
role: create
aspect: po
title: 创建采购单
confirm: required
permission_keys:
  all_of: [po:write]
input:
  type: object
  required: [warehouse_id, items]
  properties:
    warehouse_id:
      type: string
    supplier_id:
      $ref: "value_set:demo.suppliers"
    items:
      type: array
      items:
        type: object
        properties:
          sku_id: { type: string }
          qty: { type: integer }
commit:
  mode: direct
  call: demo.po.create
---
apiVersion: bizpack.fde.dev/v0.2
kind: ui_section
id: demo.ui.po_form
for_operation: demo.po.submit
preferred_surface: hosted_view
overrides:
  layout:
    - id: main_cols
      type: columns
      title: 基础信息
      fields: [warehouse_id, supplier_id]
    - id: line_items
      type: stack
      fields: [items]
  fields:
    supplier_id:
      widget: remote_select
      depends_on: [warehouse_id]
    items:
      widget: record_list
      nested_mode: sub_drawer
      min_rows: 1
      max_rows: 200
      summary_expr: "string(size(row.tiers)) + ' 档阶梯价'"
      record_columns:
        - { name: sku_id, label: 商品, widget: text_input, required: true }
        - { name: qty, label: 数量, widget: number_input, required: true }
---
apiVersion: bizpack.fde.dev/v0.2
kind: ui_view
id: demo.ui.sales_trend_view
for_operation: demo.sales.query_trend
title: 销售趋势总览
preferred_surface: inline_card
blocks:
  - id: kpis
    type: kpi_grid
    items_expr: "result.kpis"
  - id: daily_chart
    type: chart
    chart_type: line
    rows_expr: "result.series"
    x_field: date
    y_fields:
      - { field: gmv, label: 成交额, format: currency }
  - id: store_table
    type: data_table
    rows_expr: "result.stores"
    row_key: store_id
    columns:
      - { field: store_name, label: 门店 }
      - { field: gmv, label: 成交额, format: currency }
    row_actions:
      - { id: open_po, label: 去补货, op: demo.po.submit, prefill: { warehouse_id: "row.store_id" } }
`
	pack, err := LoadSingleFile(strings.NewReader(yamlDoc), "demo.yaml")
	if err != nil {
		t.Fatalf("LoadSingleFile failed: %v", err)
	}
	if len(pack.UIViews) != 1 || pack.UIViews[0].ID != "demo.ui.sales_trend_view" {
		t.Fatalf("expected 1 ui_view, got %+v", pack.UIViews)
	}
	if pack.ValueSets[0].Mode != "search" || pack.ValueSets[0].ResolveRequest != "demo.suppliers.resolve" {
		t.Fatalf("unexpected value_set: %+v", pack.ValueSets[0])
	}
	issues := Validate(pack)
	if len(issues) != 0 {
		t.Fatalf("expected 0 validation issues, got: %+v", issues)
	}
}

func TestUIValidationRejectsUnknownWidgetNonReadUIViewAndUnsafeLegacyLink(t *testing.T) {
	p, err := LoadDir(os.DirFS(filepath.Join("testdata", "kp-mall")))
	if err != nil {
		t.Fatalf("load kp-mall fixture: %v", err)
	}
	// Inject unknown widget and unsafe javascript: legacy page link.
	p.UISections[0].Overrides.Fields["items"] = UIFieldOverride{
		Widget: "arbitrary_evil_widget",
	}
	p.UISections[0].Overrides.LegacyPages = []UILegacyPageLink{
		{ID: "xss", Title: "Evil", Path: "javascript:alert(1)"},
	}
	// Inject ui_view targeting a write operation + unknown block type + unknown row_action op.
	p.UIViews = append(p.UIViews, UIView{
		APIVersion:   APIVersionV02,
		Kind:         KindUIView,
		ID:           "mall.ui.bad_view",
		ForOperation: "mall.product.set_level_price", // write op, forbidden for ui_view
		Blocks: []UIViewBlock{
			{
				ID:   "b1",
				Type: "raw_html_hack",
				RowActions: []UIRowAction{
					{ID: "act1", Label: "Bad", Op: "mall.nonexistent.op"},
				},
			},
		},
	})

	issues := Validate(p)
	requireIssue(t, issues, CodeInvalidWidget, "ui_sections[mall.ui.level_price_section].overrides.fields[items].widget")
	requireIssue(t, issues, CodeUnsafePath, "ui_sections[mall.ui.level_price_section].overrides.legacy_pages[xss].path")
	requireIssue(t, issues, CodeReadOnlyViolation, "ui_views[mall.ui.bad_view].for_operation")
	requireIssue(t, issues, CodeInvalidWidget, "ui_views[mall.ui.bad_view].blocks[b1].type")
	requireIssue(t, issues, CodeRefUnknown, "ui_views[mall.ui.bad_view].blocks[b1].row_actions[act1].op")
}
