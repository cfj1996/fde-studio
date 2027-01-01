import { assertNoRawBase64Media } from '../security/base64Guard';
import type {
  ApprovalActionResponse,
  ApprovalListResponse,
  ApprovalPlanView,
  ApprovalRole,
  ApprovalStatus,
  ApprovePlanRequest,
  InboxSummary,
  RawInboxCounts,
  StageApprovalRequest,
} from '../types/protocol';
import {
  createIdempotencyKey,
  normalizeInboxSummary,
  requestJson,
  resolveFetch,
  type SdkClientOptions,
} from './http';

function unwrapApproval(raw: ApprovalPlanView | ApprovalActionResponse): ApprovalPlanView {
  if ('approval' in raw && raw.approval) {
    return raw.approval;
  }
  return raw as ApprovalPlanView;
}

export class ApprovalClient {
  private readonly baseUrl: string;
  private readonly fetchImpl: typeof fetch;

  constructor(options: SdkClientOptions = {}) {
    this.baseUrl = (options.baseUrl ?? '/api/v2/agent').replace(/\/$/, '');
    this.fetchImpl = resolveFetch(options.fetchImpl);
  }

  async stageApproval(req: StageApprovalRequest): Promise<ApprovalPlanView> {
    assertNoRawBase64Media(req);
    const raw = await requestJson<ApprovalPlanView | ApprovalActionResponse>(
      this.fetchImpl,
      `${this.baseUrl}/approvals`,
      { method: 'POST', body: JSON.stringify(req) },
    );
    return unwrapApproval(raw);
  }

  async listApprovals(
    role?: ApprovalRole,
    status?: ApprovalStatus | string,
  ): Promise<ApprovalListResponse> {
    const sp = new URLSearchParams();
    if (role) sp.set('role', role);
    if (status) sp.set('status', status);
    const qs = sp.toString();
    const raw = await requestJson<{
      approvals?: ApprovalPlanView[];
      counts?: RawInboxCounts;
      inbox_summary?: InboxSummary;
    }>(this.fetchImpl, `${this.baseUrl}/approvals${qs ? `?${qs}` : ''}`, { method: 'GET' });
    return {
      approvals: Array.isArray(raw.approvals) ? raw.approvals : [],
      counts: raw.counts,
      inbox_summary: normalizeInboxSummary(raw.counts, raw.inbox_summary),
    };
  }

  async getApproval(approvalId: string): Promise<ApprovalPlanView> {
    const raw = await requestJson<ApprovalPlanView | ApprovalActionResponse>(
      this.fetchImpl,
      `${this.baseUrl}/approvals/${encodeURIComponent(approvalId)}`,
      { method: 'GET' },
    );
    return unwrapApproval(raw);
  }

  async approvePlan(id: string, req: ApprovePlanRequest = {}): Promise<ApprovalPlanView> {
    const idempotencyKey = req.idempotency_key || createIdempotencyKey('approve');
    const body = {
      jti: req.jti,
      expected_plan_digest: req.expected_plan_digest,
      reason: req.reason ?? req.comment,
    };
    const raw = await requestJson<ApprovalPlanView | ApprovalActionResponse>(
      this.fetchImpl,
      `${this.baseUrl}/approvals/${encodeURIComponent(id)}/approve`,
      {
        method: 'POST',
        headers: { 'Idempotency-Key': idempotencyKey },
        body: JSON.stringify(body),
      },
    );
    return unwrapApproval(raw);
  }

  async rejectPlan(id: string, reason: string): Promise<ApprovalPlanView> {
    const raw = await requestJson<ApprovalPlanView | ApprovalActionResponse>(
      this.fetchImpl,
      `${this.baseUrl}/approvals/${encodeURIComponent(id)}/reject`,
      { method: 'POST', body: JSON.stringify({ reason }) },
    );
    return unwrapApproval(raw);
  }

  async revisePlan(
    id: string,
    fields: Record<string, unknown>,
    reason?: string,
    expectedPlanDigest?: string,
  ): Promise<ApprovalPlanView> {
    assertNoRawBase64Media(fields);
    const raw = await requestJson<ApprovalPlanView | ApprovalActionResponse>(
      this.fetchImpl,
      `${this.baseUrl}/approvals/${encodeURIComponent(id)}/revise`,
      {
        method: 'POST',
        body: JSON.stringify({
          fields,
          reason,
          expected_plan_digest: expectedPlanDigest,
        }),
      },
    );
    return unwrapApproval(raw);
  }

  async reconcilePlan(id: string): Promise<ApprovalPlanView> {
    const raw = await requestJson<ApprovalPlanView | ApprovalActionResponse>(
      this.fetchImpl,
      `${this.baseUrl}/approvals/${encodeURIComponent(id)}/reconcile`,
      { method: 'POST' },
    );
    return unwrapApproval(raw);
  }

  async withdrawPlan(id: string, reason?: string): Promise<ApprovalPlanView> {
    const raw = await requestJson<ApprovalPlanView | ApprovalActionResponse>(
      this.fetchImpl,
      `${this.baseUrl}/approvals/${encodeURIComponent(id)}/withdraw`,
      { method: 'POST', body: JSON.stringify(reason ? { reason } : {}) },
    );
    return unwrapApproval(raw);
  }

  async resumeAfterOAuth(id: string): Promise<ApprovalPlanView> {
    const raw = await requestJson<ApprovalPlanView | ApprovalActionResponse>(
      this.fetchImpl,
      `${this.baseUrl}/approvals/${encodeURIComponent(id)}/resume-after-oauth`,
      { method: 'POST' },
    );
    return unwrapApproval(raw);
  }
}

export function createApprovalClient(options?: SdkClientOptions): ApprovalClient {
  return new ApprovalClient(options);
}
