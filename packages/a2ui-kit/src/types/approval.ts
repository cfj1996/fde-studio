import type { InboxSummary, RawInboxCounts } from './timeline';

export interface ProtocolDiffRow {
  section_aspect?: string;
  field: string;
  label: string;
  before: string;
  after: string;
  delta?: string;
  high_risk?: boolean;
  risk_reason?: string;
  editable?: boolean;
}

export interface ConfirmMessagePayload {
  draft_id: string;
  draft_revision: number;
  confirm_token: string;
  expires_at?: string;
  summary_title: string;
  rows: ProtocolDiffRow[];
  has_high_risk: boolean;
  canonical_payload?: Record<string, unknown>;
}

export type ApprovalStatus =
  | 'pending_approval'
  | 'dispatching'
  | 'executed'
  | 'rejected'
  | 'manual_review'
  | 'expired_by_upgrade'
  | 'withdrawn'
  | 'oauth_pending';

export type ApprovalRole = 'approver' | 'initiator';

export type ExecutionStepStatus =
  | 'succeeded'
  | 'failed_definite'
  | 'unknown_outcome'
  | 'skipped'
  | 'pending'
  | 'running';

export interface ExecutionStepOutcome {
  aspect?: string;
  op_id: string;
  title?: string;
  status: ExecutionStepStatus | (string & {});
  output?: Record<string, unknown>;
  readback_verified?: boolean;
  error?: string;
}

export interface ReadbackComparisonRow {
  field: string;
  label?: string;
  expected: unknown;
  actual: unknown;
  matched: boolean;
}

export interface ExecutionRecommendation {
  id: string;
  op_id: string;
  priority?: number;
  reason: string;
  title?: string;
}

export interface ExecutionReceipt {
  approval_id?: string;
  draft_id?: string;
  status: string;
  steps: ExecutionStepOutcome[];
  readback_verified: boolean;
  readback_rows?: ReadbackComparisonRow[];
  audit_id?: string;
  data_source?: string;
  executed_at?: string;
  verified_at?: string;
  recommendations?: ExecutionRecommendation[];
}

export interface ApprovalPlanView {
  approval_id: string;
  tenant_id?: string;
  env?: string;
  pack_id: string;
  pack_title?: string;
  pack_version?: string;
  pack_digest?: string;
  draft_id?: string;
  draft_revision?: number;
  operation_id: string;
  operation_title?: string;
  summary_title?: string;
  initiator_user_id: string;
  initiator_name?: string;
  approver_route?: string[] | string;
  status: ApprovalStatus;
  plan_digest?: string;
  has_high_risk?: boolean;
  before?: Record<string, unknown>;
  proposed?: Record<string, unknown>;
  diff: ProtocolDiffRow[];
  editable_fields?: string[];
  decided_by?: string;
  decision_reason?: string;
  audit_id?: string;
  readback?: ExecutionReceipt | Record<string, unknown>;
  policy_epoch?: number;
  created_at: string;
  updated_at?: string;
  expires_at?: string;
}

export interface StageApprovalRequest {
  pack_id: string;
  draft_id: string;
  operation_id?: string;
  env?: string;
  approver_route?: string[];
  editable_fields?: string[];
  reason?: string;
  ttl_seconds?: number;
}

export interface ApprovePlanRequest {
  jti?: string;
  expected_plan_digest?: string;
  reason?: string;
  comment?: string;
  idempotency_key?: string;
}

export interface ApprovalActionResponse {
  approval: ApprovalPlanView;
  report?: ExecutionReceipt;
  verified?: boolean;
  readback?: ExecutionReceipt | Record<string, unknown>;
  oauth_reconnect_required?: boolean;
  error?: string;
}

export interface ApprovalListResponse {
  approvals: ApprovalPlanView[];
  counts?: RawInboxCounts;
  inbox_summary: InboxSummary;
}
