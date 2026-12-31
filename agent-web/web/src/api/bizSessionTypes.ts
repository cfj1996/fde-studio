/**
 * Frozen REST contract types for /api/v2/agent/* (BizPack v0.2 Session-First + A2UI).
 * Aligned verbatim with Hub engine structs and agent-web/server/internal/bizsession.
 */

import type {
  A2UIView,
  DraftRowPatch,
  UILayoutGroup,
  UIRecordColumn,
} from '@fde/a2ui-kit';

export const UNKNOWN_VALUE_LABEL = '未设置/未核实';

export type ApiErrorCode =
  | 'unauthorized' | 'oauth_reconnect_required' | 'draft_revision_conflict'
  | 'confirm_token_replayed' | 'forbidden' | 'not_found' | 'bad_request' | (string & {});

export interface ApiErrorEnvelope { error: { code: ApiErrorCode; message: string }; }

export class BizApiError extends Error {
  readonly status: number;
  readonly code: ApiErrorCode;
  constructor(status: number, code: ApiErrorCode, message: string) {
    super(message);
    this.name = 'BizApiError';
    this.status = status;
    this.code = code;
  }
}

export type OAuthConnectionStatus = 'active' | 'expired' | 'revoked' | 'disconnected';
export type PackSlot = 'prod' | 'candidate' | '';
export type StepOutcomeStatus = 'succeeded' | 'failed_definite' | 'unknown_outcome' | 'skipped';
export type BizMessageRole = 'user' | 'assistant' | 'system';
export type BizMessageKind =
  | 'text' | 'oauth_prompt' | 'disambiguate' | 'fallback_question'
  | 'confirm_diff' | 'execution_report' | 'a2ui_view' | 'error';

export interface OAuthStatus {
  pack_id: string;
  connected: boolean;
  status: OAuthConnectionStatus;
  upstream_user_id?: string;
  expires_at?: string;
}

export interface OAuthStartResponse { authorize_url: string; state: string; expires_at: string; }
export interface OAuthExchangeRequest { code: string; state: string; iss: string; }
export interface OAuthDisconnectResponse { disconnected: true; }

export interface CapabilityOperation {
  id: string;
  object: string;
  role: string;
  aspect: string;
  title: string;
  description?: string;
  effect: string;
  read_only?: boolean;
}

export interface AvailablePack {
  pack_id: string;
  title: string;
  version: string;
  slot: PackSlot;
  oauth_connected?: boolean;
  description?: string;
}

export interface PackCapabilities {
  pack_id: string;
  version: string;
  slot: 'prod' | 'candidate';
  upstream_user_id: string;
  permission_keys: string[];
  operations: CapabilityOperation[];
}

export interface A2UIOption { value: string; label: string; }
export interface UICellSpec { value_type?: string; dirty_only?: boolean; disabled_when?: string; disabled_reason?: string; }
export interface UILegacyPageLink { id: string; title: string; path: string; mobile_hint?: string; }
export interface RuleError { rule_id: string; message: string; severity?: string; }
export interface MediaGalleryItem { asset_id: string; url: string; name?: string; }
export interface TreeSelectNode { id: string; label: string; children?: TreeSelectNode[]; }
export interface SpecAxis { name: string; values: string[]; }

export interface SpecSkuRow {
  sku_id?: string;
  key: string;
  specs: Record<string, string>;
  label: string;
  price?: string;
  stock?: string;
  status?: string;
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
  tree_nodes?: TreeSelectNode[];
  multiple?: boolean;
  display?: string;
  depends_on?: string[];
  record_columns?: UIRecordColumn[];
  nested_mode?: string;
  summary_expr?: string;
  min_rows?: number;
  max_rows?: number;
  rows_truncated?: boolean;
  total_rows?: number;
}

export interface A2UISection {
  op_id: string;
  aspect: string;
  title: string;
  preferred_surface: string;
  layout?: UILayoutGroup[];
  fields: A2UIField[];
  missing: string[];
  rule_errors: RuleError[];
  legacy_pages?: UILegacyPageLink[];
}

export interface A2UIForm {
  draft_id: string;
  revision: number;
  preferred_surface: string;
  submit_action: string;
  sections: A2UISection[];
}

export interface FallbackPrompt {
  section_aspect: string;
  field: string;
  title: string;
  hint?: string;
  options?: string[];
}

export interface DisambiguateCandidate { id: string; label: string; fields: Record<string, string>; }

export interface DiffRow {
  section_aspect: string;
  field: string;
  label: string;
  before: string;
  after: string;
  high_risk: boolean;
  risk_reason?: string;
}

export interface ConfirmMessage {
  draft_id: string;
  draft_revision: number;
  confirm_token: string;
  expires_at: string;
  summary_title: string;
  rows: DiffRow[];
  has_high_risk: boolean;
  canonical_payload?: Record<string, unknown>;
}

export interface StepOutcome {
  aspect: string;
  op_id: string;
  status: StepOutcomeStatus;
  output?: Record<string, unknown>;
  readback_verified: boolean;
  error?: string;
}

export interface Recommendation { id: string; op_id: string; priority: number; reason: string; title?: string; }

export interface ExecutionReport {
  draft_id: string;
  status: string;
  steps: StepOutcome[];
  readback_verified: boolean;
  recommendations?: Recommendation[];
}

export interface BizSessionMessage {
  id: string;
  role: BizMessageRole;
  kind: BizMessageKind;
  content: string;
  created_at: string;
  candidates?: DisambiguateCandidate[];
  fallback_prompt?: FallbackPrompt;
  confirm?: ConfirmMessage;
  confirm_superseded?: boolean;
  confirm_executed?: boolean;
  execution_report?: ExecutionReport;
  a2ui_view?: A2UIView;
}

export interface BizSessionState {
  session_id: string;
  pack_id: string;
  pack_version: string;
  slot: PackSlot;
  upstream_user_id?: string;
  degraded: boolean;
  oauth_required: boolean;
  active_draft_id?: string;
  active_draft_revision?: number;
  a2ui_form?: A2UIForm | null;
  fallback_prompt?: FallbackPrompt | null;
  messages: BizSessionMessage[];
}

export interface CreateBizSessionRequest { pack_id: string; degraded?: boolean; }
export interface SendBizMessageRequest {
  content: string;
  select_candidate_id?: string;
  trigger_op_id?: string;
  prefill?: Record<string, unknown>;
}
export interface PatchDraftRequest {
  expected_revision: number;
  section_aspect?: string;
  values?: Record<string, unknown>;
  patches?: DraftRowPatch[];
}
export interface ConfirmDraftRequest { confirm_token: string; }

export type RemoteOptionFetcher = (valueSet: string, query: string) => Promise<A2UIOption[]>;
export type MediaUploadHandler = (file: File, channel?: string) => Promise<MediaGalleryItem>;
