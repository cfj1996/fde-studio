export type A2UISurfaceMode = 'inline_card' | 'side_panel' | 'hosted_view' | 'degraded';

export interface A2UIOption {
  value: string;
  label: string;
}

export interface UICellSpec {
  value_type?: string;
  dirty_only?: boolean;
  disabled_when?: string;
  disabled_reason?: string;
}

export interface UILegacyPageLink {
  id: string;
  title: string;
  path: string;
  mobile_hint?: string;
}

export interface UILayoutGroup {
  id: string;
  type: 'stack' | 'columns' | 'tabs' | 'collapsible' | string;
  title?: string;
  default_collapsed?: boolean;
  fields?: string[];
}

export interface UIRecordColumn {
  name: string;
  label?: string;
  type?: string;
  widget?: string;
  required?: boolean;
  placeholder?: string;
  value_set?: string;
  depends_on?: string[];
  nested_mode?: 'expand_row' | 'sub_drawer' | string;
  summary_expr?: string;
  sub_columns?: UIRecordColumn[];
}

export interface A2UIRuleError {
  rule_id: string;
  message: string;
  severity?: string;
}

export interface A2UIField {
  name: string;
  label: string;
  type: string;
  widget: string;
  required: boolean;
  hidden?: boolean;
  disabled?: boolean;
  disabled_reason?: string;
  read_only?: boolean;
  placeholder?: string;
  help?: string;
  unit?: string;
  scale?: number;
  value?: unknown;
  options?: A2UIOption[];
  value_set?: string;
  upload_channel?: string;
  rows?: unknown[];
  row_key?: string;
  row_label?: string;
  columns?: A2UIOption[];
  cell?: UICellSpec;
  batch_fill?: string[];
  mobile_compact?: string;
  from_context?: string;
  display?: string;
  multiple?: boolean;
  depends_on?: string[];
  record_columns?: UIRecordColumn[];
  nested_mode?: string;
  summary_expr?: string;
  min_rows?: number;
  max_rows?: number;
  rows_truncated?: boolean;
  total_rows?: number;
  ai_prefilled?: boolean;
  prefill_low_confidence?: boolean;
  prefill_confidence?: number;
}

export interface A2UISection {
  op_id: string;
  aspect: string;
  title: string;
  preferred_surface: A2UISurfaceMode | string;
  layout?: UILayoutGroup[];
  fields: A2UIField[];
  missing: string[];
  rule_errors: A2UIRuleError[];
  legacy_pages?: UILegacyPageLink[];
}

export interface A2UIForm {
  draft_id: string;
  revision: number;
  preferred_surface: A2UISurfaceMode | string;
  submit_action: string;
  sections: A2UISection[];
}

export interface UIChartSeries {
  field: string;
  label?: string;
  format?: string;
}

export interface UIDataTableColumn {
  field: string;
  label?: string;
  format?: string;
  sortable?: boolean;
}

export interface UIRowAction {
  id: string;
  label: string;
  op: string;
  prefill?: Record<string, string>;
  batch?: boolean;
}

export interface A2UIViewBlock {
  id: string;
  type:
    | 'kpi_grid'
    | 'choice_cards'
    | 'data_table'
    | 'detail_card'
    | 'chart'
    | 'media_preview'
    | 'markdown_block'
    | 'status_timeline'
    | 'alert_banner'
    | string;
  title?: string;
  items?: Record<string, unknown>[];
  rows?: Record<string, unknown>[];
  row_key?: string;
  chart_type?: 'line' | 'bar' | 'stacked_bar' | 'area' | 'pie' | string;
  x_field?: string;
  y_fields?: UIChartSeries[];
  columns?: UIDataTableColumn[];
  row_actions?: UIRowAction[];
  content?: string;
  tone?: 'info' | 'warning' | 'danger' | 'success' | string;
  truncated?: boolean;
  total_rows?: number;
  data_source?: string;
  fetched_at?: string;
  page?: number;
  page_size?: number;
  server_paginated?: boolean;
}

export interface A2UIView {
  view_id: string;
  op_id?: string;
  title?: string;
  preferred_surface?: A2UISurfaceMode | string;
  blocks: A2UIViewBlock[];
}

export interface A2UISurface {
  protocol_version: string;
  catalog_id: string;
  surface_id: string;
  kind: 'form' | 'view';
  preferred_surface: A2UISurfaceMode | string;
  form?: A2UIForm;
  view?: A2UIView;
  data_model?: Record<string, unknown>;
}

export interface ValueSetItem {
  value: string;
  label: string;
  parent_id?: string;
  has_children?: boolean;
  path?: string;
  extra?: Record<string, unknown>;
}

export interface ValueSetQueryParams {
  valueSetId: string;
  q?: string;
  parentId?: string;
  ids?: string[];
  deps?: Record<string, string>;
  page?: number;
  pageSize?: number;
}

export interface ValueSetQueryResult {
  items: ValueSetItem[];
  has_more?: boolean;
  total?: number;
}

export interface UploadMediaResult {
  url: string;
  asset_id?: string;
}

export interface DraftRowPatch {
  section_aspect: string;
  field: string;
  row_op?: 'insert' | 'update' | 'delete';
  row_id?: string;
  cell_key?: string;
  value?: unknown;
}

export interface A2UIViewActionPayload {
  actionId: string;
  label: string;
  opId: string;
  prefill: Record<string, unknown>;
  selectedRows?: Record<string, unknown>[];
}

export interface A2UIRuntimeCallbacks {
  onQueryValueSet?: (params: ValueSetQueryParams) => Promise<ValueSetQueryResult>;
  onUploadMedia?: (channelId: string, file: File) => Promise<UploadMediaResult>;
  onOpenLegacyPage?: (page: UILegacyPageLink) => void;
}
