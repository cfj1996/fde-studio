/**
 * Hub Asset Release Approval helpers for FDE Studio.
 * Aligned with hub/internal/bizruntime/release_approval_models.go and handler_release_approval.go.
 */

import type { HubApprovalStatus, HubReleaseRequest, HubUploadResult } from '../bizPackStudioTypes';

export interface ApprovalStatusDisplay {
  label: string;
  pillClass: 'pill-ok' | 'pill-warn' | 'pill-danger' | 'pill-info';
}

export function formatApprovalStatus(status?: HubApprovalStatus): ApprovalStatusDisplay {
  switch (status) {
    case 'pending_review':
      return { label: '待审核 (pending_review)', pillClass: 'pill-warn' };
    case 'active':
      return { label: '已发布 (active)', pillClass: 'pill-ok' };
    case 'approved':
      return { label: '已通过 (approved)', pillClass: 'pill-ok' };
    case 'rejected':
      return { label: '已驳回 (rejected)', pillClass: 'pill-danger' };
    case 'superseded':
      return { label: '已替代 (superseded)', pillClass: 'pill-info' };
    case 'cancelled':
      return { label: '已取消 (cancelled)', pillClass: 'pill-info' };
    default:
      return { label: status || '已入库', pillClass: 'pill-info' };
  }
}

export function formatRiskLevel(level?: string): { label: string; pillClass: string } {
  const norm = (level || '').toLowerCase();
  if (norm === 'high' || norm === 'critical') return { label: `高风险 (${level})`, pillClass: 'pill-danger' };
  if (norm === 'medium') return { label: `中风险 (${level})`, pillClass: 'pill-warn' };
  if (norm === 'low') return { label: `低风险 (${level})`, pillClass: 'pill-ok' };
  return { label: level || '未评级', pillClass: 'pill-info' };
}

/**
 * Normalizes Hub upload responses from both Tauri camelCase and raw Hub snake_case payloads.
 */
export function normalizeHubUploadResult(raw: unknown): HubUploadResult {
  const r = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  const stagingRaw = r.stagingVerified ?? r.staging_verified;
  return {
    uploaded: Boolean(r.uploaded ?? true),
    packId: String(r.packId ?? r.pack_id ?? ''),
    version: String(r.version ?? ''),
    hubUrl: String(r.hubUrl ?? r.hub_url ?? ''),
    message: String(r.message ?? '已上传至 Hub'),
    releaseRequestId: typeof (r.releaseRequestId ?? r.release_request_id) === 'string'
      ? String(r.releaseRequestId ?? r.release_request_id)
      : undefined,
    approvalStatus: typeof (r.approvalStatus ?? r.approval_status) === 'string'
      ? String(r.approvalStatus ?? r.approval_status)
      : undefined,
    riskLevel: typeof (r.riskLevel ?? r.risk_level) === 'string'
      ? String(r.riskLevel ?? r.risk_level)
      : undefined,
    stagingVerified: typeof stagingRaw === 'boolean' ? stagingRaw : undefined,
    decisionNote: typeof (r.decisionNote ?? r.decision_note) === 'string'
      ? String(r.decisionNote ?? r.decision_note)
      : undefined,
  };
}

/**
 * Queries Hub `GET /control/v2/bizruntime/release-requests?pack_id=...(&env_id=...)`.
 */
export async function fetchHubReleaseRequests(
  hubUrl: string,
  authToken: string,
  packId: string,
  envId?: string,
  fetchImpl?: typeof fetch,
): Promise<HubReleaseRequest[]> {
  const base = hubUrl.trim().replace(/\/+$/, '');
  const fetchFn = fetchImpl ?? (typeof fetch === 'function' ? fetch : undefined);
  if (!base || !fetchFn) return [];
  const params = new URLSearchParams();
  if (packId.trim()) params.set('pack_id', packId.trim());
  if (envId?.trim()) params.set('env_id', envId.trim());
  const url = `${base}/control/v2/bizruntime/release-requests?${params.toString()}`;
  const headers: Record<string, string> = {};
  if (authToken.trim()) headers.Authorization = `Bearer ${authToken.trim()}`;

  const resp = await fetchFn(url, { method: 'GET', headers });
  if (!resp.ok) {
    const body = (await resp.json().catch(() => null)) as { error?: { message?: string } | string } | null;
    const msg =
      typeof body?.error === 'string'
        ? body.error
        : body?.error?.message || `查询 Hub 审批状态失败 (HTTP ${resp.status})`;
    throw new Error(msg);
  }
  const data = (await resp.json()) as { items?: HubReleaseRequest[] } | HubReleaseRequest[];
  if (Array.isArray(data)) return data;
  return Array.isArray(data?.items) ? data.items : [];
}
