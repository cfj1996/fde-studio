package bizpack

import (
	"fmt"
	"strings"
)

func validateValueSetExtendedRefs(vs ValueSet, base string, idx *packIndex, c *issueCollector) {
	mode := strings.TrimSpace(vs.Mode)
	if mode != "" && mode != "flat" && mode != "search" && mode != "tree_lazy" && mode != "cascader" {
		c.addf(CodeInvalidWidget, base+".mode", "unsupported value_set mode %q (expected flat|search|tree_lazy|cascader)", vs.Mode)
	}
	checkOptRef(vs.SearchRequest, base+".search_request", "request", idx.requests, c)
	checkOptRef(vs.ResolveRequest, base+".resolve_request", "request", idx.requests, c)
}

func validateUISectionCatalogAndLayout(ui UISection, base string, targetOp Operation, hasOp bool, c *issueCollector) {
	if ui.Overrides == nil {
		return
	}
	cat := CoreUICatalog()
	var inputProps map[string]SchemaDef
	if hasOp && targetOp.Input != nil {
		inputProps = targetOp.Input.Properties
	}
	for i, grp := range ui.Overrides.Layout {
		gPath := fmt.Sprintf("%s.overrides.layout[%s]", base, elemKey(grp.ID, i))
		if !cat.HasCategory(grp.Type, "layout") {
			c.addf(CodeInvalidWidget, gPath+".type", "unsupported layout container %q", grp.Type)
		}
		if hasOp {
			for j, fname := range grp.Fields {
				checkReqRef(fname, fmt.Sprintf("%s.fields[%d]", gPath, j), "operation input field", inputProps, c)
			}
		}
	}
	for _, fieldName := range sortedMapKeys(ui.Overrides.Fields) {
		fo := ui.Overrides.Fields[fieldName]
		fPath := fmt.Sprintf("%s.overrides.fields[%s]", base, fieldName)
		if strings.TrimSpace(fo.Widget) != "" && !cat.HasCategory(fo.Widget, "input", "composite_input") {
			c.addf(CodeInvalidWidget, fPath+".widget", "unknown or disallowed input widget %q in core-v1 catalog", fo.Widget)
		}
		if fo.NestedMode != "" && fo.NestedMode != "expand_row" && fo.NestedMode != "sub_drawer" {
			c.addf(CodeInvalidWidget, fPath+".nested_mode", "unsupported nested_mode %q (expected expand_row|sub_drawer)", fo.NestedMode)
		}
		validateRecordColumns(fo.RecordColumns, fPath+".record_columns", cat, c)
	}
}

func validateRecordColumns(cols []UIRecordColumn, base string, cat *UICatalog, c *issueCollector) {
	for i, col := range cols {
		colPath := fmt.Sprintf("%s[%s]", base, elemKey(col.Name, i))
		if strings.TrimSpace(col.Widget) != "" && !cat.HasCategory(col.Widget, "input", "composite_input") {
			c.addf(CodeInvalidWidget, colPath+".widget", "unknown record_list column widget %q", col.Widget)
		}
		if len(col.SubColumns) > 0 {
			validateRecordColumns(col.SubColumns, colPath+".sub_columns", cat, c)
		}
	}
}

func validateUIViewRefs(views []UIView, idx *packIndex, c *issueCollector) {
	cat := CoreUICatalog()
	seenOp := make(map[string]string, len(views))
	for i, v := range views {
		base := fmt.Sprintf("ui_views[%s]", elemKey(v.ID, i))
		if v.ForOperation == "" {
			c.add(CodeRefUnknown, base+".for_operation", "ui_view for_operation is required")
			continue
		}
		targetOp, hasOp := idx.operations[v.ForOperation]
		if !hasOp {
			c.addf(CodeRefUnknown, base+".for_operation", "unknown operation %q", v.ForOperation)
		} else {
			if targetOp.Role != "query" {
				c.addf(CodeReadOnlyViolation, base+".for_operation",
					"ui_view %q must bind a read-only query operation, got role %q", v.ID, targetOp.Role)
			}
			if prev, dup := seenOp[v.ForOperation]; dup {
				c.addf(CodeDuplicateUIView, base+".for_operation",
					"operation %q already has ui_view %q", v.ForOperation, prev)
			} else {
				seenOp[v.ForOperation] = elemKey(v.ID, i)
			}
		}
		validateUIViewBlocks(v.Blocks, base+".blocks", cat, idx, c)
	}
}

func validateUIViewBlocks(blocks []UIViewBlock, base string, cat *UICatalog, idx *packIndex, c *issueCollector) {
	for i, blk := range blocks {
		bPath := fmt.Sprintf("%s[%s]", base, elemKey(blk.ID, i))
		if !cat.HasCategory(blk.Type, "view") {
			c.addf(CodeInvalidWidget, bPath+".type", "unknown or disallowed view block type %q in core-v1 catalog", blk.Type)
		}
		if blk.Type == "chart" && blk.ChartType != "" {
			switch blk.ChartType {
			case "line", "bar", "stacked_bar", "area", "pie":
			default:
				c.addf(CodeInvalidWidget, bPath+".chart_type", "unsupported chart_type %q", blk.ChartType)
			}
		}
		for j, act := range blk.RowActions {
			aPath := fmt.Sprintf("%s.row_actions[%s].op", bPath, elemKey(act.ID, j))
			checkReqRef(act.Op, aPath, "operation", idx.operations, c)
		}
	}
}
