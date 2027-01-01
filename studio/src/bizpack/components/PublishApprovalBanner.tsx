import { useEffect, useState } from 'react';
import type { HubReleaseRequest, HubUploadResult } from '../bizPackStudioTypes';
import {
  fetchHubReleaseRequests,
  formatApprovalStatus,
  formatRiskLevel,
} from '../client/releaseApprovalClient';

export interface PublishApprovalBannerProps {
  uploadRes: HubUploadResult;
  hubUrl: string;
  authToken: string;
  envId?: string;
  onListReleaseRequests?: (
    hubUrl: string,
    authToken: string,
    packId: string,
    envId?: string,
  ) => Promise<HubReleaseRequest[]>;
}

export function PublishApprovalBanner({
  uploadRes,
  hubUrl,
  authToken,
  envId,
  onListReleaseRequests,
}: PublishApprovalBannerProps) {
  const [latest, setLatest] = useState<HubReleaseRequest | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [refreshErr, setRefreshErr] = useState('');

  useEffect(() => {
    setLatest(null);
    setRefreshErr('');
  }, [uploadRes]);

  const requestId = latest?.id ?? uploadRes.releaseRequestId;
  const approvalStatus = latest?.status ?? uploadRes.approvalStatus;
  const riskLevel = latest?.risk_level ?? uploadRes.riskLevel;
  const stagingVerified = latest?.staging_verified ?? uploadRes.stagingVerified;
  const decisionNote = latest?.decision_note ?? uploadRes.decisionNote;
  const reviewedBy = latest?.reviewed_by;

  const hasApprovalInfo = Boolean(requestId || approvalStatus || riskLevel || stagingVerified !== undefined || decisionNote);

  async function handleRefreshStatus() {
    setRefreshing(true);
    setRefreshErr('');
    try {
      const loader = onListReleaseRequests ?? fetchHubReleaseRequests;
      const items = await loader(hubUrl, authToken, uploadRes.packId, envId);
      const matched =
        (requestId ? items.find((it) => it.id === requestId) : undefined) ??
        items.find((it) => it.pack_id === uploadRes.packId && it.version === uploadRes.version) ??
        items[0] ??
        null;
      if (!matched) {
        setRefreshErr('暂未查询到该版本的发布审批单');
      } else {
        setLatest(matched);
      }
    } catch (err) {
      setRefreshErr(err instanceof Error ? err.message : '刷新审批状态失败');
    } finally {
      setRefreshing(false);
    }
  }

  const statusMeta = formatApprovalStatus(approvalStatus);
  const riskMeta = riskLevel ? formatRiskLevel(riskLevel) : null;
  const bannerClass =
    approvalStatus === 'rejected'
      ? 'notice-danger'
      : approvalStatus === 'pending_review'
        ? 'notice-warn'
        : 'sub-card';

  return (
    <div
      data-testid="publish-approval-status"
      className={`${bannerClass} small`}
      style={{ display: 'flex', flexDirection: 'column', gap: 6, marginTop: 6 }}
    >
      <div className="inline-header" style={{ marginBottom: 0, flexWrap: 'wrap', gap: 6 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
          <strong>Hub 发布审批反馈</strong>
          {approvalStatus && <span className={`pill ${statusMeta.pillClass}`}>{statusMeta.label}</span>}
          {riskMeta && <span className={`pill ${riskMeta.pillClass}`}>{riskMeta.label}</span>}
          {stagingVerified !== undefined && (
            <span className={`pill ${stagingVerified ? 'pill-ok' : 'pill-warn'}`}>
              {stagingVerified ? '预发已验证 ✓' : '预发未验证'}
            </span>
          )}
        </div>
        <button
          type="button"
          className="btn-secondary btn-sm"
          disabled={refreshing}
          onClick={() => void handleRefreshStatus()}
        >
          {refreshing ? '刷新中...' : '刷新审批状态'}
        </button>
      </div>

      {requestId && (
        <div className="muted">
          审批单号：<code className="mono">{requestId}</code>
          {reviewedBy ? ` · 审批人：${reviewedBy}` : ''}
        </div>
      )}

      {decisionNote && (
        <div data-testid="publish-decision-note">
          <strong>{approvalStatus === 'rejected' ? '驳回原因：' : '审批意见：'}</strong>
          <span>{decisionNote}</span>
        </div>
      )}

      {!hasApprovalInfo && !refreshErr && (
        <div className="muted">可点击「刷新审批状态」从 Hub 拉取最新审批与发布状态。</div>
      )}

      {refreshErr && (
        <div className="notice-danger small" role="alert">
          {refreshErr}
        </div>
      )}
    </div>
  );
}
