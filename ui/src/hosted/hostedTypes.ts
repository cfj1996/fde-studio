import type {
  A2UIForm,
  A2UIView,
  DraftRowPatch,
  UploadMediaResult,
  ValueSetQueryParams,
  ValueSetQueryResult,
} from '@fde/a2ui-kit';

export type {
  A2UIForm,
  A2UIView,
  DraftRowPatch,
  UploadMediaResult,
  ValueSetQueryParams,
  ValueSetQueryResult,
};

export const HOSTED_UNKNOWN_LABEL = '未设置/未核实';

export type HostedApiErrorCode =
  | 'unauthorized'
  | 'oauth_reconnect_required'
  | 'draft_revision_conflict'
  | 'confirm_token_replayed'
  | 'forbidden'
  | 'not_found'
  | 'bad_request'
  | (string & {});

export interface HostedDiffRow {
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
  rows: HostedDiffRow[];
  has_high_risk: boolean;
  canonical_payload?: Record<string, unknown>;
}

export interface HostedStepOutcome {
  aspect: string;
  op_id: string;
  status: 'succeeded' | 'failed_definite' | 'unknown_outcome' | 'skipped' | string;
  output?: Record<string, unknown>;
  readback_verified: boolean;
  error?: string;
}

export interface HostedRecommendation {
  id: string;
  op_id: string;
  priority: number;
  reason: string;
  title?: string;
}

export interface HostedExecutionReport {
  draft_id: string;
  status: string;
  steps: HostedStepOutcome[];
  readback_verified: boolean;
  recommendations?: HostedRecommendation[];
}

export interface HostedDisambiguateCandidate {
  id: string;
  label: string;
  fields: Record<string, string>;
}

export interface HostedFallbackPrompt {
  section_aspect: string;
  field: string;
  title: string;
  hint?: string;
  options?: string[];
}

export type HostedMessageKind =
  | 'text'
  | 'oauth_prompt'
  | 'disambiguate'
  | 'fallback_question'
  | 'confirm_diff'
  | 'execution_report'
  | 'a2ui_view'
  | 'error';

export interface HostedSessionMessage {
  id: string;
  role: 'user' | 'assistant' | 'system';
  kind: HostedMessageKind;
  content: string;
  created_at: string;
  candidates?: HostedDisambiguateCandidate[];
  fallback_prompt?: HostedFallbackPrompt;
  confirm?: ConfirmMessage;
  confirm_superseded?: boolean;
  confirm_executed?: boolean;
  execution_report?: HostedExecutionReport;
  a2ui_view?: A2UIView;
}

export interface HostedSessionState {
  session_id: string;
  pack_id: string;
  pack_version: string;
  slot: 'prod' | 'candidate' | '';
  upstream_user_id?: string;
  degraded: boolean;
  oauth_required: boolean;
  active_draft_id?: string;
  active_draft_revision?: number;
  a2ui_form?: A2UIForm | null;
  fallback_prompt?: HostedFallbackPrompt | null;
  messages: HostedSessionMessage[];
}

export interface HostedOAuthStatus {
  pack_id: string;
  connected: boolean;
  status: 'active' | 'expired' | 'revoked' | 'disconnected' | string;
  upstream_user_id?: string;
  expires_at?: string;
}

export interface HostedOAuthStartResponse {
  authorize_url: string;
  state: string;
  expires_at: string;
}

export interface HostedOAuthExchangeRequest {
  code: string;
  state: string;
  iss: string;
}

export interface HostedSendMessageRequest {
  content: string;
  trigger_op_id?: string;
  prefill?: Record<string, unknown>;
  select_candidate_id?: string;
}

export interface HostedPatchDraftRequest {
  expected_revision: number;
  section_aspect?: string;
  values?: Record<string, unknown>;
  patches?: DraftRowPatch[];
}

export interface EmployeeLoginPayload {
  username?: string;
  password?: string;
  user_id?: string;
  display_name?: string;
  tenant_id?: string;
}

export interface EmployeeLoginResponse {
  user?: {
    user_id: string;
    display_name?: string;
    role?: string;
    tenant_id?: string;
    authenticated?: boolean;
  };
}
