package bizpack

// UILayoutGroup organizes fields into bounded declarative layout containers
// (`stack`, `columns`, `tabs`, `collapsible`) without freeform drag coordinates.
type UILayoutGroup struct {
	ID               string   `yaml:"id" json:"id"`
	Type             string   `yaml:"type" json:"type"` // stack | columns | tabs | collapsible
	Title            string   `yaml:"title,omitempty" json:"title,omitempty"`
	DefaultCollapsed bool     `yaml:"default_collapsed,omitempty" json:"default_collapsed,omitempty"`
	Fields           []string `yaml:"fields,omitempty" json:"fields,omitempty"`
}

// UIRecordColumn defines one editable column inside a `record_list` array form table.
type UIRecordColumn struct {
	Name        string           `yaml:"name" json:"name"`
	Label       string           `yaml:"label,omitempty" json:"label,omitempty"`
	Type        string           `yaml:"type,omitempty" json:"type,omitempty"`
	Widget      string           `yaml:"widget,omitempty" json:"widget,omitempty"`
	Required    bool             `yaml:"required,omitempty" json:"required,omitempty"`
	Placeholder string           `yaml:"placeholder,omitempty" json:"placeholder,omitempty"`
	ValueSet    string           `yaml:"value_set,omitempty" json:"value_set,omitempty"`
	DependsOn   []string         `yaml:"depends_on,omitempty" json:"depends_on,omitempty"`
	NestedMode  string           `yaml:"nested_mode,omitempty" json:"nested_mode,omitempty"` // expand_row | sub_drawer
	SummaryExpr string           `yaml:"summary_expr,omitempty" json:"summary_expr,omitempty"`
	SubColumns  []UIRecordColumn `yaml:"sub_columns,omitempty" json:"sub_columns,omitempty"`
}

// UIView represents Layer 5 read-only visualization / decision view (`kind: ui_view`).
type UIView struct {
	APIVersion       string        `yaml:"apiVersion" json:"apiVersion"`
	Kind             string        `yaml:"kind" json:"kind"`
	ID               string        `yaml:"id" json:"id"`
	ForOperation     string        `yaml:"for_operation" json:"for_operation"`
	Title            string        `yaml:"title,omitempty" json:"title,omitempty"`
	PreferredSurface string        `yaml:"preferred_surface,omitempty" json:"preferred_surface,omitempty"`
	Blocks           []UIViewBlock `yaml:"blocks,omitempty" json:"blocks,omitempty"`
}

// UIViewBlock is one declarative display or decision block inside a UIView.
type UIViewBlock struct {
	ID         string              `yaml:"id" json:"id"`
	Type       string              `yaml:"type" json:"type"` // kpi_grid | choice_cards | data_table | detail_card | chart | media_preview | markdown_block | status_timeline | alert_banner
	Title      string              `yaml:"title,omitempty" json:"title,omitempty"`
	ItemsExpr  string              `yaml:"items_expr,omitempty" json:"items_expr,omitempty"`
	RowsExpr   string              `yaml:"rows_expr,omitempty" json:"rows_expr,omitempty"`
	RowKey     string              `yaml:"row_key,omitempty" json:"row_key,omitempty"`
	ChartType  string              `yaml:"chart_type,omitempty" json:"chart_type,omitempty"` // line | bar | stacked_bar | area | pie
	XField     string              `yaml:"x_field,omitempty" json:"x_field,omitempty"`
	YFields    []UIChartSeries     `yaml:"y_fields,omitempty" json:"y_fields,omitempty"`
	Columns    []UIDataTableColumn `yaml:"columns,omitempty" json:"columns,omitempty"`
	RowActions []UIRowAction       `yaml:"row_actions,omitempty" json:"row_actions,omitempty"`
	Content    string              `yaml:"content,omitempty" json:"content,omitempty"`
	Tone       string              `yaml:"tone,omitempty" json:"tone,omitempty"`
}

// UIChartSeries binds one numeric metric field on a declarative chart block.
type UIChartSeries struct {
	Field  string `yaml:"field" json:"field"`
	Label  string `yaml:"label,omitempty" json:"label,omitempty"`
	Format string `yaml:"format,omitempty" json:"format,omitempty"` // number | currency | percent
}

// UIDataTableColumn defines one read-only display column in a `data_table` block.
type UIDataTableColumn struct {
	Field    string `yaml:"field" json:"field"`
	Label    string `yaml:"label,omitempty" json:"label,omitempty"`
	Format   string `yaml:"format,omitempty" json:"format,omitempty"`
	Sortable bool   `yaml:"sortable,omitempty" json:"sortable,omitempty"`
}

// UIRowAction defines a declarative intent button on a read-only row or choice card.
// Clicking dispatches an operation intent to the session; it never executes a direct write.
type UIRowAction struct {
	ID      string            `yaml:"id" json:"id"`
	Label   string            `yaml:"label" json:"label"`
	Op      string            `yaml:"op" json:"op"`
	Prefill map[string]string `yaml:"prefill,omitempty" json:"prefill,omitempty"`
	Batch   bool              `yaml:"batch,omitempty" json:"batch,omitempty"`
}
