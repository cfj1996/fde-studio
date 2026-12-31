package engine

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// MaxA2UITableRows caps projected matrix/table rows per surface to protect browser memory and responsiveness.
const MaxA2UITableRows = 500

// A2UISurface is the unified A2UI 1.0 projection envelope shared by forms, read views, and future mixed surfaces.
type A2UISurface struct {
	SurfaceID        string         `json:"surface_id"`
	CatalogVersion   string         `json:"catalog_version"`
	Mode             string         `json:"mode"` // "form" | "view" | "mixed"
	Title            string         `json:"title"`
	PreferredSurface string         `json:"preferred_surface"`
	DataModel        map[string]any `json:"data_model,omitempty"`
	Form             *A2UIForm      `json:"form,omitempty"`
	View             *A2UIView      `json:"view,omitempty"`
}

// A2UIView is the read-only visualization & decision projection for query operations.
type A2UIView struct {
	ViewID           string          `json:"view_id"`
	OpID             string          `json:"op_id"`
	Title            string          `json:"title"`
	PreferredSurface string          `json:"preferred_surface"`
	DataModel        map[string]any  `json:"data_model,omitempty"`
	Blocks           []A2UIViewBlock `json:"blocks"`
}

// A2UIViewBlock is one projected read-only or decision block inside an A2UIView.
type A2UIViewBlock struct {
	ID                 string                         `json:"id"`
	Type               string                         `json:"type"`
	Title              string                         `json:"title,omitempty"`
	Items              []any                          `json:"items,omitempty"`
	Rows               []any                          `json:"rows,omitempty"`
	RowKey             string                         `json:"row_key,omitempty"`
	ChartType          string                         `json:"chart_type,omitempty"`
	XField             string                         `json:"x_field,omitempty"`
	YFields            []bizpack.UIChartSeries        `json:"y_fields,omitempty"`
	Columns            []bizpack.UIDataTableColumn    `json:"columns,omitempty"`
	RowActions         []bizpack.UIRowAction          `json:"row_actions,omitempty"`
	ResolvedRowActions []map[string]map[string]any    `json:"resolved_row_actions,omitempty"`
	Detail             map[string]any                 `json:"detail,omitempty"`
	Content            string                         `json:"content,omitempty"`
	Tone               string                         `json:"tone,omitempty"`
	RowsTruncated      bool                           `json:"rows_truncated,omitempty"`
	TotalRows          int                            `json:"total_rows,omitempty"`
}

// ProjectA2UISurface projects a SessionPlanDraft into the unified A2UISurface envelope.
func (m *DraftManager) ProjectA2UISurface(ctx context.Context, draft *SessionPlanDraft) (*A2UISurface, error) {
	form, err := m.ProjectA2UI(ctx, draft)
	if err != nil {
		return nil, err
	}
	title := "业务草稿"
	if len(form.Sections) == 1 && form.Sections[0].Title != "" {
		title = form.Sections[0].Title
	} else if len(form.Sections) > 1 {
		title = fmt.Sprintf("复合表单（%d 模块）", len(form.Sections))
	}
	dataModel := make(map[string]any, len(draft.Sections))
	for _, sec := range draft.Sections {
		dataModel[sec.Aspect] = deepCloneValue(sec.Values)
	}
	return &A2UISurface{
		SurfaceID:        form.DraftID,
		CatalogVersion:   bizpack.CoreUICatalog().Version,
		Mode:             "form",
		Title:            title,
		PreferredSurface: form.PreferredSurface,
		DataModel:        dataModel,
		Form:             form,
	}, nil
}

// ProjectA2UIView projects read query output into an A2UIView using an explicit `kind: ui_view`
// definition when present, or automatically deriving a clean data_table / detail_card otherwise.
func (m *DraftManager) ProjectA2UIView(ctx context.Context, opID string, readData any) (*A2UIView, error) {
	if m == nil || m.pack == nil {
		return nil, errors.New("engine: draft manager pack must not be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	op := m.opsByID[opID]
	title := opID
	if op != nil && op.Title != "" {
		title = op.Title
	}
	dataModel := map[string]any{"result": deepCloneValue(readData)}
	uiView := m.viewByOpID[opID]
	if uiView == nil {
		return deriveAutoA2UIView(opID, title, readData, dataModel), nil
	}
	eval, err := m.ensureEvaluator()
	if err != nil {
		return nil, err
	}
	if uiView.Title != "" {
		title = uiView.Title
	}
	surface := uiView.PreferredSurface
	if surface == "" {
		surface = "inline_card"
	}
	blocks := make([]A2UIViewBlock, 0, len(uiView.Blocks))
	for _, blk := range uiView.Blocks {
		projected, err := projectViewBlock(ctx, eval, blk, dataModel)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, projected)
	}
	return &A2UIView{
		ViewID:           uiView.ID,
		OpID:             opID,
		Title:            title,
		PreferredSurface: surface,
		DataModel:        dataModel,
		Blocks:           blocks,
	}, nil
}

func projectViewBlock(ctx context.Context, eval *CELEvaluator, blk bizpack.UIViewBlock, scope map[string]any) (A2UIViewBlock, error) {
	out := A2UIViewBlock{
		ID:         blk.ID,
		Type:       blk.Type,
		Title:      blk.Title,
		RowKey:     blk.RowKey,
		ChartType:  blk.ChartType,
		XField:     blk.XField,
		YFields:    append([]bizpack.UIChartSeries(nil), blk.YFields...),
		Columns:    append([]bizpack.UIDataTableColumn(nil), blk.Columns...),
		RowActions: append([]bizpack.UIRowAction(nil), blk.RowActions...),
		Content:    blk.Content,
		Tone:       blk.Tone,
	}
	if strings.TrimSpace(blk.ItemsExpr) != "" {
		val, err := eval.Eval(ctx, blk.ItemsExpr, scope)
		if err != nil {
			return out, fmt.Errorf("engine: eval ui_view block %q items_expr: %w", blk.ID, err)
		}
		if items, err := selectToAnySlice(val); err == nil {
			out.Items, out.RowsTruncated, out.TotalRows = capA2UIRows(items)
		} else if mVal, ok := val.(map[string]any); ok {
			out.Detail = mVal
		}
	}
	if strings.TrimSpace(blk.RowsExpr) != "" {
		val, err := eval.Eval(ctx, blk.RowsExpr, scope)
		if err != nil {
			return out, fmt.Errorf("engine: eval ui_view block %q rows_expr: %w", blk.ID, err)
		}
		rows, err := selectToAnySlice(val)
		if err != nil {
			return out, fmt.Errorf("engine: ui_view block %q rows_expr: %w", blk.ID, err)
		}
		out.Rows, out.RowsTruncated, out.TotalRows = capA2UIRows(rows)
	}
	if len(blk.RowActions) > 0 && len(out.Rows) > 0 {
		out.ResolvedRowActions = resolveRowActionPrefills(ctx, eval, blk.RowActions, out.Rows, scope)
	}
	if blk.Type == "detail_card" && out.Detail == nil {
		if mVal, ok := scope["result"].(map[string]any); ok {
			out.Detail = mVal
		}
	}
	return out, nil
}

func resolveRowActionPrefills(ctx context.Context, eval *CELEvaluator, actions []bizpack.UIRowAction, rows []any, baseScope map[string]any) []map[string]map[string]any {
	resolved := make([]map[string]map[string]any, len(rows))
	for i, row := range rows {
		rowScope := make(map[string]any, len(baseScope)+1)
		for k, v := range baseScope {
			rowScope[k] = v
		}
		rowScope["row"] = row
		actMap := make(map[string]map[string]any, len(actions))
		for _, act := range actions {
			prefill := make(map[string]any, len(act.Prefill))
			for k, expr := range act.Prefill {
				val, err := eval.Eval(ctx, expr, rowScope)
				if err == nil {
					prefill[k] = val
				}
			}
			actMap[act.ID] = prefill
		}
		resolved[i] = actMap
	}
	return resolved
}

func deriveAutoA2UIView(opID, title string, readData any, dataModel map[string]any) *A2UIView {
	if rows, err := selectToAnySlice(readData); err == nil && len(rows) > 0 {
		capped, trunc, total := capA2UIRows(rows)
		cols := inferTableColumns(capped)
		return &A2UIView{
			ViewID:           "auto:" + opID,
			OpID:             opID,
			Title:            title,
			PreferredSurface: "inline_card",
			DataModel:        dataModel,
			Blocks: []A2UIViewBlock{{
				ID:            "auto_table",
				Type:          "data_table",
				Title:         title,
				Rows:          capped,
				Columns:       cols,
				RowsTruncated: trunc,
				TotalRows:     total,
			}},
		}
	}
	detail, _ := readData.(map[string]any)
	return &A2UIView{
		ViewID:           "auto:" + opID,
		OpID:             opID,
		Title:            title,
		PreferredSurface: "inline_card",
		DataModel:        dataModel,
		Blocks: []A2UIViewBlock{{
			ID:     "auto_detail",
			Type:   "detail_card",
			Title:  title,
			Detail: detail,
		}},
	}
}

func inferTableColumns(rows []any) []bizpack.UIDataTableColumn {
	first, ok := rows[0].(map[string]any)
	if !ok {
		return nil
	}
	keys := make([]string, 0, len(first))
	for k := range first {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 8 {
		keys = keys[:8]
	}
	cols := make([]bizpack.UIDataTableColumn, 0, len(keys))
	for _, k := range keys {
		cols = append(cols, bizpack.UIDataTableColumn{Field: k, Label: k, Sortable: true})
	}
	return cols
}

func capA2UIRows(rows []any) ([]any, bool, int) {
	total := len(rows)
	if total <= MaxA2UITableRows {
		return rows, false, total
	}
	return rows[:MaxA2UITableRows], true, total
}

// annotateA2UIRows enforces the 500-row cap and evaluates cell.disabled_when per row via FlowLang,
// writing deterministic `_row_disabled` and `_row_disabled_reason` flags onto each row map.
func annotateA2UIRows(ctx context.Context, eval *CELEvaluator, evalScope map[string]any, field *A2UIField) error {
	if len(field.Rows) == 0 {
		return nil
	}
	capped, truncated, total := capA2UIRows(field.Rows)
	field.RowsTruncated = truncated
	field.TotalRows = total
	disabledExpr := ""
	disabledReason := ""
	if field.Cell != nil {
		disabledExpr = strings.TrimSpace(field.Cell.DisabledWhen)
		disabledReason = field.Cell.DisabledReason
	}
	out := make([]any, len(capped))
	for i, raw := range capped {
		m, ok := raw.(map[string]any)
		if !ok {
			out[i] = raw
			continue
		}
		cloned := deepCloneMap(m)
		if disabledExpr != "" && eval != nil {
			rowScope := make(map[string]any, len(evalScope)+1)
			for k, v := range evalScope {
				rowScope[k] = v
			}
			rowScope["row"] = cloned
			isDisabled, err := eval.EvalBool(ctx, disabledExpr, rowScope)
			if err != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if err == nil && isDisabled {
				cloned["_row_disabled"] = true
				if disabledReason != "" {
					cloned["_row_disabled_reason"] = disabledReason
				}
			}
		}
		out[i] = cloned
	}
	field.Rows = out
	return nil
}
