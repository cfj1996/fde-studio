package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// A2UISubmitActionFinishDraft is the sole submit action emitted on A2UI forms.
// Forms only finish editing a draft and return control to the conversation flow;
// they never directly invoke upstream write APIs.
const A2UISubmitActionFinishDraft = "finish_draft"

// A2UIOption represents one selectable enum or column option in an A2UI field.
type A2UIOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// A2UIField describes one rendered form control derived from operation.input + ui_section overrides.
type A2UIField struct {
	Name           string              `json:"name"`
	Label          string              `json:"label"`
	Type           string              `json:"type"`
	Widget         string              `json:"widget"`
	Required       bool                `json:"required"`
	Hidden         bool                `json:"hidden,omitempty"`
	Disabled       bool                `json:"disabled,omitempty"`
	DisabledReason string              `json:"disabled_reason,omitempty"`
	ReadOnly       bool                `json:"read_only,omitempty"`
	Placeholder    string              `json:"placeholder,omitempty"`
	Help           string              `json:"help,omitempty"`
	Unit           string              `json:"unit,omitempty"`
	Scale          *int                `json:"scale,omitempty"`
	Value          any                 `json:"value,omitempty"`
	Options        []A2UIOption        `json:"options,omitempty"`
	ValueSet       string              `json:"value_set,omitempty"`
	UploadChannel  string              `json:"upload_channel,omitempty"`
	Rows           []any               `json:"rows,omitempty"`
	RowKey         string              `json:"row_key,omitempty"`
	RowLabel       string              `json:"row_label,omitempty"`
	Columns        []A2UIOption        `json:"columns,omitempty"`
	Cell           *bizpack.UICellSpec `json:"cell,omitempty"`
	BatchFill      []string            `json:"batch_fill,omitempty"`
	MobileCompact  string                   `json:"mobile_compact,omitempty"`
	FromContext    string                   `json:"from_context,omitempty"`
	Display        string                   `json:"display,omitempty"`
	Multiple       bool                     `json:"multiple,omitempty"`
	DependsOn      []string                 `json:"depends_on,omitempty"`
	RecordColumns  []bizpack.UIRecordColumn `json:"record_columns,omitempty"`
	NestedMode     string                   `json:"nested_mode,omitempty"`
	SummaryExpr    string                   `json:"summary_expr,omitempty"`
	MinRows        int                      `json:"min_rows,omitempty"`
	MaxRows        int                      `json:"max_rows,omitempty"`
	RowsTruncated  bool                     `json:"rows_truncated,omitempty"`
	TotalRows      int                      `json:"total_rows,omitempty"`
}

// A2UISection is one aspect block inside a composed A2UIForm.
type A2UISection struct {
	OpID             string                     `json:"op_id"`
	Aspect           string                     `json:"aspect"`
	Title            string                     `json:"title"`
	PreferredSurface string                     `json:"preferred_surface"`
	Layout           []bizpack.UILayoutGroup    `json:"layout,omitempty"`
	Fields           []A2UIField                `json:"fields"`
	Missing          []string                   `json:"missing"`
	RuleErrors       []RuleError                `json:"rule_errors"`
	LegacyPages      []bizpack.UILegacyPageLink `json:"legacy_pages,omitempty"`
}

// A2UIForm is the composed visual projection of a SessionPlanDraft (1..N sections).
type A2UIForm struct {
	DraftID          string        `json:"draft_id"`
	Revision         int64         `json:"revision"`
	PreferredSurface string        `json:"preferred_surface"`
	SubmitAction     string        `json:"submit_action"`
	Sections         []A2UISection `json:"sections"`
}

// FallbackPrompt is the next sequential conversation question emitted in UI-degraded mode.
type FallbackPrompt struct {
	SectionAspect string   `json:"section_aspect"`
	Field         string   `json:"field"`
	Title         string   `json:"title"`
	Hint          string   `json:"hint,omitempty"`
	Options       []string `json:"options,omitempty"`
}

// ProjectA2UI projects draft into a single composed A2UIForm combining extends:auto field
// derivation, matching ui_section overrides, automatic hiding of upstream-bound fields,
// and widest PreferredSurface selection across all sections.
func (m *DraftManager) ProjectA2UI(ctx context.Context, draft *SessionPlanDraft) (*A2UIForm, error) {
	if m == nil || m.pack == nil {
		return nil, errors.New("engine: draft manager pack must not be nil")
	}
	if draft == nil {
		return nil, errors.New("engine: draft must not be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	eval, err := m.ensureEvaluator()
	if err != nil {
		return nil, err
	}

	form := &A2UIForm{
		DraftID:          draft.ID,
		Revision:         draft.Revision,
		PreferredSurface: "inline_card",
		SubmitAction:     A2UISubmitActionFinishDraft,
		Sections:         make([]A2UISection, 0, len(draft.Sections)),
	}
	for i := range draft.Sections {
		sec := &draft.Sections[i]
		op, ok := m.opsByID[sec.OpID]
		if !ok {
			return nil, fmt.Errorf("engine: unknown operation %q in draft", sec.OpID)
		}
		uiSec, err := m.projectSection(ctx, eval, draft, sec, op)
		if err != nil {
			return nil, err
		}
		form.PreferredSurface = widestSurface(form.PreferredSurface, uiSec.PreferredSurface)
		form.Sections = append(form.Sections, uiSec)
	}
	return form, nil
}

func (m *DraftManager) projectSection(ctx context.Context, eval *CELEvaluator, draft *SessionPlanDraft, sec *DraftSection, op *bizpack.Operation) (A2UISection, error) {
	ui := m.uiByOpID[op.ID]
	title := op.Title
	surface := "inline_card"
	if ui != nil {
		if ui.Title != "" {
			title = ui.Title
		}
		if ui.PreferredSurface != "" {
			surface = ui.PreferredSurface
		}
	}
	fieldOrder := orderedSectionFields(op, ui)
	reqSet := make(map[string]bool)
	if op.Input != nil {
		for _, r := range op.Input.Required {
			reqSet[r] = true
		}
	}
	evalScope := m.buildSectionEvalScope(draft, sec, op)
	fields := make([]A2UIField, 0, len(fieldOrder))
	for _, name := range fieldOrder {
		var rawProp bizpack.SchemaDef
		if op.Input != nil {
			rawProp = op.Input.Properties[name]
		}
		field := m.deriveDefaultField(name, rawProp, reqSet[name], sec)
		if ui != nil && ui.Overrides != nil {
			if ov, ok := ui.Overrides.Fields[name]; ok {
				if err := m.applyFieldOverride(ctx, eval, evalScope, &field, ov); err != nil {
					return A2UISection{}, err
				}
			}
		}
		fields = append(fields, field)
	}

	var legacyPages []bizpack.UILegacyPageLink
	var layout []bizpack.UILayoutGroup
	if ui != nil && ui.Overrides != nil {
		if len(ui.Overrides.LegacyPages) > 0 {
			legacyPages = append([]bizpack.UILegacyPageLink(nil), ui.Overrides.LegacyPages...)
		}
		if len(ui.Overrides.Layout) > 0 {
			layout = append([]bizpack.UILayoutGroup(nil), ui.Overrides.Layout...)
		}
	}
	for _, f := range fields {
		if (f.Widget == "record_list" || f.Widget == "array_editor") && f.NestedMode == "sub_drawer" {
			surface = widestSurface(surface, "hosted_view")
		}
	}
	return A2UISection{
		OpID:             op.ID,
		Aspect:           sec.Aspect,
		Title:            title,
		PreferredSurface: surface,
		Layout:           layout,
		Fields:           fields,
		Missing:          append([]string{}, sec.Missing...),
		RuleErrors:       append([]RuleError{}, sec.RuleErrors...),
		LegacyPages:      legacyPages,
	}, nil
}

func (m *DraftManager) deriveDefaultField(name string, rawProp bizpack.SchemaDef, required bool, sec *DraftSection) A2UIField {
	prop := m.resolveSchema(rawProp)
	field := A2UIField{
		Name:     name,
		Label:    fieldTitle(name, prop),
		Type:     prop.Type,
		Required: required,
		Unit:     prop.Unit,
		Scale:    prop.Scale,
		Value:    deepCloneValue(sec.Values[name]),
	}
	if _, bound := sec.UpstreamBind[name]; bound {
		field.Hidden = true
	}
	if rawProp.XFromContext != "" && !field.Hidden {
		field.FromContext = rawProp.XFromContext
		if !isEmptyValue(sec.Values[name]) {
			field.ReadOnly = true
		}
	}
	switch {
	case prop.XUploadChannel != "":
		field.Widget = "media_gallery"
		field.UploadChannel = prop.XUploadChannel
	case strings.HasPrefix(rawProp.Ref, "value_set:"):
		field.Widget = "remote_select"
		field.ValueSet = strings.TrimPrefix(rawProp.Ref, "value_set:")
	case prop.Items != nil && strings.HasPrefix(prop.Items.Ref, "value_set:"):
		field.Widget = "remote_select"
		field.ValueSet = strings.TrimPrefix(prop.Items.Ref, "value_set:")
	case len(prop.Enum) > 0:
		field.Widget = "select"
		field.Options = enumToA2UIOptions(prop)
	case prop.Type == "decimal":
		field.Widget = "decimal_input"
	case prop.Type == "boolean":
		field.Widget = "switch"
	case prop.Type == "integer" || prop.Type == "number":
		field.Widget = "number_input"
	case prop.Type == "array":
		field.Widget = "array_editor"
	default:
		field.Widget = "text_input"
	}
	return field
}

func (m *DraftManager) applyFieldOverride(ctx context.Context, eval *CELEvaluator, evalScope map[string]any, field *A2UIField, ov bizpack.UIFieldOverride) error {
	if ov.Widget != "" {
		field.Widget = ov.Widget
	}
	if ov.Label != "" {
		field.Label = ov.Label
	}
	if ov.Placeholder != "" {
		field.Placeholder = ov.Placeholder
	}
	if ov.Help != "" {
		field.Help = ov.Help
	}
	if ov.RowKey != "" {
		field.RowKey = ov.RowKey
	}
	if ov.RowLabel != "" {
		field.RowLabel = ov.RowLabel
	}
	if ov.Cell != nil {
		cp := *ov.Cell
		field.Cell = &cp
	}
	if len(ov.BatchFill) > 0 {
		field.BatchFill = append([]string(nil), ov.BatchFill...)
	}
	if ov.MobileCompact != "" {
		field.MobileCompact = ov.MobileCompact
	}
	if ov.Display != "" {
		field.Display = ov.Display
	}
	if ov.Multiple {
		field.Multiple = true
	}
	if len(ov.DependsOn) > 0 {
		field.DependsOn = append([]string(nil), ov.DependsOn...)
	}
	if len(ov.RecordColumns) > 0 {
		field.RecordColumns = append([]bizpack.UIRecordColumn(nil), ov.RecordColumns...)
	}
	if ov.NestedMode != "" {
		field.NestedMode = ov.NestedMode
	}
	if ov.SummaryExpr != "" {
		field.SummaryExpr = ov.SummaryExpr
	}
	if ov.MinRows > 0 {
		field.MinRows = ov.MinRows
	}
	if ov.MaxRows > 0 {
		field.MaxRows = ov.MaxRows
	}
	if strings.HasPrefix(ov.ColumnsType, "type:") {
		if def, ok := m.sharedTypes[strings.TrimPrefix(ov.ColumnsType, "type:")]; ok {
			field.Columns = enumToA2UIOptions(def)
		}
	}
	if strings.TrimSpace(ov.HiddenWhen) != "" {
		hidden, err := eval.EvalBool(ctx, ov.HiddenWhen, evalScope)
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && hidden {
			field.Hidden = true
		}
	}
	if strings.TrimSpace(ov.DisabledWhen) != "" {
		disabled, err := eval.EvalBool(ctx, ov.DisabledWhen, evalScope)
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && disabled {
			field.Disabled = true
			field.DisabledReason = ov.DisabledReason
		}
	}
	if strings.TrimSpace(ov.RowsFrom) != "" {
		rowsVal, err := eval.Eval(ctx, ov.RowsFrom, evalScope)
		if err != nil {
			return fmt.Errorf("engine: eval ui rows_from for field %q: %w", field.Name, err)
		}
		rows, err := selectToAnySlice(rowsVal)
		if err != nil {
			return fmt.Errorf("engine: ui rows_from for field %q: %w", field.Name, err)
		}
		field.Rows = rows
	}
	if err := annotateA2UIRows(ctx, eval, evalScope, field); err != nil {
		return err
	}
	return nil
}

// NextFallbackQuestion returns the next unanswered required field (or pending prepare
// ask/disambiguation prompt) across sections in order for UI-degraded conversational
// collection, or nil once all required inputs are resolved.
func (m *DraftManager) NextFallbackQuestion(draft *SessionPlanDraft) *FallbackPrompt {
	if m == nil || draft == nil {
		return nil
	}
	for _, sec := range draft.Sections {
		if sec.Prepare != nil && (sec.Prepare.Status == PrepareStatusAsk || sec.Prepare.Status == PrepareStatusDisambiguate) {
			var opts []string
			for _, cand := range sec.Prepare.Candidates {
				label := cand.Display
				if label == "" {
					label = cand.Key
				}
				opts = append(opts, label)
			}
			return &FallbackPrompt{
				SectionAspect: sec.Aspect,
				Field:         sec.Prepare.AskField,
				Title:         sec.Title,
				Hint:          sec.Prepare.AskHint,
				Options:       opts,
			}
		}
		if len(sec.Missing) == 0 {
			continue
		}
		fieldName := sec.Missing[0]
		title := fieldName
		var hint string
		var options []string
		if op, ok := m.opsByID[sec.OpID]; ok && op.Input != nil {
			if rawProp, exists := op.Input.Properties[fieldName]; exists {
				prop := m.resolveSchema(rawProp)
				title = fieldTitle(fieldName, prop)
				hint = prop.Description
				for _, opt := range enumToA2UIOptions(prop) {
					options = append(options, opt.Label)
				}
			}
		}
		if hint == "" {
			hint = fmt.Sprintf("请填写%s", title)
		}
		return &FallbackPrompt{
			SectionAspect: sec.Aspect,
			Field:         fieldName,
			Title:         title,
			Hint:          hint,
			Options:       options,
		}
	}
	return nil
}

func orderedSectionFields(op *bizpack.Operation, ui *bizpack.UISection) []string {
	if op == nil || op.Input == nil || len(op.Input.Properties) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(op.Input.Properties))
	out := make([]string, 0, len(op.Input.Properties))
	add := func(name string) {
		if _, exists := op.Input.Properties[name]; exists && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	if ui != nil && ui.Overrides != nil {
		for _, name := range ui.Overrides.Order {
			add(name)
		}
	}
	for _, name := range op.Input.Required {
		add(name)
	}
	for _, name := range sortedStringKeys(op.Input.Properties) {
		add(name)
	}
	return out
}

func enumToA2UIOptions(schema bizpack.SchemaDef) []A2UIOption {
	if len(schema.Enum) == 0 {
		return nil
	}
	out := make([]A2UIOption, 0, len(schema.Enum))
	for _, raw := range schema.Enum {
		val := formatScalarString(raw)
		label := val
		if schema.XLabels != nil {
			if lbl, ok := schema.XLabels[val]; ok && lbl != "" {
				label = lbl
			}
		}
		out = append(out, A2UIOption{Value: val, Label: label})
	}
	return out
}

func widestSurface(a, b string) string {
	if surfaceRank(b) > surfaceRank(a) {
		return b
	}
	if a == "" {
		return "inline_card"
	}
	return a
}

func surfaceRank(surface string) int {
	switch strings.ToLower(strings.TrimSpace(surface)) {
	case "hosted_view":
		return 3
	case "side_panel":
		return 2
	case "inline_card":
		return 1
	default:
		return 0
	}
}
