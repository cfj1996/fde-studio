import type { A2UIForm, A2UIView, DraftRowPatch } from '../types';

export const UNKNOWN_VALUE_LABEL = '未设置/未核实';

export type ApiErrorCode =
  | 'unauthorized'
  | 'forbidden'
  | 'not_found'
  | 'bad_request'
  | 'conflict'
  | 'active_draft_exists'
  | 'cancel_forbidden_during_commit'
  | 'oauth_reconnect_required'
  | 'draft_revision_conflict'
  | 'confirm_token_replayed'
  | 'digest_mismatch'
  | 'expired_by_upgrade'
  | 'policy_epoch_changed'
  | (string & {});

export interface ApiErrorEnvelope {
  error?: { code?: ApiErrorCode; message?: string } | string;
  code?: ApiErrorCode;
  message?: string;
}

export class ProtocolApiError extends Error {
  readonly status: number;
  readonly code: ApiErrorCode;

  constructor(status: number, code: ApiErrorCode, message: string) {
    super(message);
    this.name = 'ProtocolApiError';
    this.status = status;
    this.code = code;
  }
}

export interface TimelineAttachmentRef {
  asset_id: string;
  filename: string;
  mime: string;
  size?: number;
  url?: string;
  name?: string;
  mime_type?: string;
}

export interface TimelineDraftRef {
  draft_id: string;
  session_id?: string;
  pack_id: string;
  pack_title?: string;
  operation_id?: string;
  revision: number;
  title?: string;
  updated_at?: string;
}

export interface InboxSummary {
  pending_approval_count: number;
  active_draft_count: number;
  my_pending_count?: number;
  manual_review_count?: number;
  oauth_pending_count?: number;
}

export interface RawInboxCounts {
  pending_approval?: number;
  active_drafts?: number;
  manual_review?: number;
  oauth_pending?: number;
}

export type TimelineMessageRole = 'user' | 'assistant' | 'system';

export type TimelineMessageKind =
  | 'text'
  | 'topic_boundary'
  | 'oauth_prompt'
  | 'disambiguate'
  | 'fallback_question'
  | 'confirm_diff'
  | 'approval_card'
  | 'execution_report'
  | 'a2ui_view'
  | 'a2ui_form'
  | 'draft_conflict'
  | 'error'
  | (string & {});

export interface TimelineMessage {
  timeline_id?: string;
  msg_id: string;
  seq: number;
  role: TimelineMessageRole;
  kind: TimelineMessageKind;
  origin_channel?: string;
  pack_id?: string;
  run_id?: string;
  content?: string;
  payload?: Record<string, unknown>;
  attachments?: TimelineAttachmentRef[];
  created_at: string;
}

export interface EmployeeTimelineState {
  timeline_id: string;
  tenant_id?: string;
  user_id?: string;
  active_draft_ref?: TimelineDraftRef | null;
  focus_by_pack?: Record<string, Record<string, unknown>>;
  active_run_id?: string | null;
  last_topic_seq: number;
  version: number;
  updated_at?: string;
  a2ui_form?: A2UIForm | null;
  inbox_summary?: InboxSummary;
}

export interface TimelinePageResponse {
  timeline: EmployeeTimelineState;
  messages: TimelineMessage[];
  has_more: boolean;
  next_before_seq?: number;
  latest_seq: number;
  inbox_summary?: InboxSummary;
  counts?: RawInboxCounts;
}

export interface TimelineCursorParams {
  before_seq?: number;
  after_seq?: number;
  limit?: number;
}

export interface TopicResetOptions {
  park_draft?: boolean;
  discard_draft?: boolean;
  reason?: string;
  expected_version?: number;
}

export interface TopicResetResponse {
  timeline: EmployeeTimelineState;
  boundary_message: TimelineMessage;
}

export interface StartRunRequest {
  content?: string;
  pack_id?: string;
  attachments?: TimelineAttachmentRef[];
  trigger_op_id?: string;
  select_candidate_id?: string;
  origin_channel?: string;
  prefill?: Record<string, unknown>;
  draft_action?: 'park' | 'discard';
  idempotency_key?: string;
}

export interface StartRunResponse {
  run_id: string;
  timeline_id?: string;
  user_msg_seq: number;
  status: string;
}

export interface CancelRunResponse {
  run_id: string;
  status: string;
  canceled?: boolean;
  reason?: string;
}

export type TimelineSseEventType =
  | 'thinking'
  | 'tool_progress'
  | 'a2ui_patch'
  | 'final'
  | 'error'
  | 'heartbeat'
  | (string & {});

export interface TimelineSseEvent {
  id?: string;
  event: TimelineSseEventType;
  run_id?: string;
  data: Record<string, unknown>;
}

export interface TimelinePatchDraftRequest {
  expected_revision: number;
  section_aspect?: string;
  values?: Record<string, unknown>;
  patches?: DraftRowPatch[];
}

export interface PackTopOpSummary {
  op_id: string;
  title: string;
  description?: string;
  role?: string;
  kind?: string;
  object_id?: string;
  domain?: string;
}

export interface PackCatalogSummary {
  pack_id: string;
  title: string;
  version: string;
  slot?: 'prod' | 'candidate' | string;
  oauth_connected?: boolean;
  description?: string;
  domain_tags?: string[];
  top_ops?: PackTopOpSummary[];
}

export interface OAuthStatusView {
  pack_id: string;
  connected: boolean;
  status: 'active' | 'expired' | 'revoked' | 'disconnected' | string;
  upstream_user_id?: string;
  expires_at?: string;
}

export interface OAuthStartView {
  authorize_url: string;
  state: string;
  expires_at: string;
}

export interface OAuthExchangePayload {
  code: string;
  state: string;
  iss?: string;
}

export interface ImBindResponse {
  ok: boolean;
  binding?: Record<string, unknown>;
}

export interface A2UIPatchSsePayload {
  pack_id?: string;
  draft_id?: string;
  a2ui_form?: A2UIForm;
  a2ui_view?: A2UIView;
}
