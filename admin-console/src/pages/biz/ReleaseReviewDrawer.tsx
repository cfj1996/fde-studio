import { useEffect, useState } from 'react';
import {
  Alert, Badge, Button, Checkbox, Descriptions, Divider, Drawer, Input, Space, Switch, Tag, Typography,
} from 'antd';
import { BizRuntimeApiError, type BizRuntimeClient } from '../../api/bizRuntimeClient';
import type { DiffReport, ReleaseRequestItem } from '../../api/bizRuntimeTypes';
import { ReleaseDiffTable } from './ReleaseDiffTable';
import {
  computeDiffStats,
  formatReleaseGovernanceError,
  formatShortTime,
  resolveRiskMeta,
  resolveStatusMeta,
} from './releaseGovernanceUtils';

export interface ReleaseReviewDrawerProps {
  open: boolean;
  request: ReleaseRequestItem | null;
  client: BizRuntimeClient;
  onClose: () => void;
  onReviewed: (msg: string) => Promise<void>;
}

export function ReleaseReviewDrawer({
  open,
  request,
  client,
  onClose,
  onReviewed,
}: ReleaseReviewDrawerProps) {
  const [decisionNote, setDecisionNote] = useState('');
  const [confirmHighRisk, setConfirmHighRisk] = useState(false);
  const [emergencyOverride, setEmergencyOverride] = useState(false);
  const [overrideReason, setOverrideReason] = useState('');
  const [submitting, setSubmitting] = useState<'approve' | 'reject' | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [liveDiffOverride, setLiveDiffOverride] = useState<DiffReport | null>(null);

  useEffect(() => {
    if (!open || !request) return;
    setDecisionNote('');
    setConfirmHighRisk(false);
    setEmergencyOverride(false);
    setOverrideReason('');
    setErrorMsg(null);
    setLiveDiffOverride(null);
  }, [open, request]);

  const diffReport = liveDiffOverride ?? request?.diff_summary;
  const changes = diffReport?.changes ?? [];
  const diffStats = computeDiffStats(
    changes,
    diffReport?.high_risk_count,
    diffReport?.breaking_count,
    diffReport?.highest_risk ?? request?.risk_level,
  );
  const isPending = request?.status === 'pending_review';
  const needsStagingGate = Boolean(request && request.env_id === 'prod' && !request.staging_verified);
  const riskMeta = resolveRiskMeta(diffStats.highestRisk);
  const statusMeta = resolveStatusMeta(request?.status);

  async function handleApprove() {
    if (!request) return;
    setErrorMsg(null);

    if (diffStats.highRiskCount > 0 && !confirmHighRisk) {
      setErrorMsg('高危变更需二次确认：请勾选确认已知悉高危风险 Diff 变更后再批准');
      return;
    }
    if (needsStagingGate && (!emergencyOverride || !overrideReason.trim())) {
      setErrorMsg('未通过预发验证：请先在 staging 验证，或开启紧急特批并填写特批原因');
      return;
    }
    if (!request.release_notes?.trim() && !decisionNote.trim()) {
      setErrorMsg('发布说明为空时，审批意见不能为空');
      return;
    }

    setSubmitting('approve');
    try {
      const res = await client.approveReleaseRequest(request.id, {
        decision_note: decisionNote.trim() || undefined,
        confirm_high_risk: diffStats.highRiskCount > 0 ? confirmHighRisk : undefined,
        confirm_breaking: diffStats.breakingCount > 0 ? confirmHighRisk : undefined,
        emergency_override: needsStagingGate ? emergencyOverride : undefined,
        override_reason: needsStagingGate && emergencyOverride ? overrideReason.trim() : undefined,
      });
      await onReviewed(
        `已批准发布单 ${res.release_request.id}，${res.release_request.pack_id}@${res.release_request.version} 已生效至 ${res.release_request.env_id}`,
      );
      onClose();
    } catch (err) {
      if (err instanceof BizRuntimeApiError && err.code === 'high_risk_confirm_required' && err.diffSummary) {
        setLiveDiffOverride(err.diffSummary);
      }
      setErrorMsg(formatReleaseGovernanceError(err, '批准发布失败'));
    } finally {
      setSubmitting(null);
    }
  }

  async function handleReject() {
    if (!request) return;
    setErrorMsg(null);
    const note = decisionNote.trim();
    if (!note) {
      setErrorMsg('驳回发布单必须填写驳回原因');
      return;
    }
    setSubmitting('reject');
    try {
      await client.rejectReleaseRequest(request.id, { decision_note: note });
      await onReviewed(`已驳回发布单 ${request.id}（${request.pack_id}@${request.version}）`);
      onClose();
    } catch (err) {
      setErrorMsg(formatReleaseGovernanceError(err, '驳回发布失败'));
    } finally {
      setSubmitting(null);
    }
  }

  return (
    <Drawer
      open={open}
      title={request ? `发布审核详情 · ${request.pack_id}@${request.version}` : '发布审核详情'}
      size="large"
      onClose={onClose}
      destroyOnHidden
    >
      {request && (
        <Space orientation="vertical" size={14} style={{ width: '100%' }}>
          <Descriptions size="small" bordered column={2}>
            <Descriptions.Item label="发布单 ID">
              <Typography.Text code>{request.id}</Typography.Text>
            </Descriptions.Item>
            <Descriptions.Item label="审核状态">
              <Tag color={statusMeta.color}>{statusMeta.label}</Tag>
            </Descriptions.Item>
            <Descriptions.Item label="业务包">
              <Typography.Text strong>{request.pack_id}</Typography.Text>
            </Descriptions.Item>
            <Descriptions.Item label="目标版本 / 环境">
              <Space size={6}>
                <Tag color="blue">v{request.version}</Tag>
                <Tag color={request.env_id === 'prod' ? 'green' : 'purple'}>{request.env_id}</Tag>
              </Space>
            </Descriptions.Item>
            <Descriptions.Item label="SHA-256 指纹" span={2}>
              <Typography.Text code copyable>{request.bundle_sha256 || '—'}</Typography.Text>
            </Descriptions.Item>
            <Descriptions.Item label="提审人">{request.requested_by || '—'}</Descriptions.Item>
            <Descriptions.Item label="提交时间">{formatShortTime(request.requested_at)}</Descriptions.Item>
            <Descriptions.Item label="预发验证（staging）">
              {request.staging_verified ? (
                <Badge status="success" text="已通过 staging 同指纹验证" />
              ) : (
                <Badge status="warning" text="未通过 staging 验证" />
              )}
            </Descriptions.Item>
            <Descriptions.Item label="最高风险等级">
              <Tag color={riskMeta.color}>{riskMeta.label}</Tag>
            </Descriptions.Item>
            <Descriptions.Item label="生效方式" span={2}>
              {request.candidate_only
                ? `灰度白名单生效（${request.candidate_testers?.join(', ') || '未指定测试账号'}）`
                : '全量切换目标环境正式槽位'}
            </Descriptions.Item>
            <Descriptions.Item label="Release Notes" span={2}>
              {request.release_notes || <Typography.Text type="secondary">未填写发布说明</Typography.Text>}
            </Descriptions.Item>
            {!isPending && (
              <>
                <Descriptions.Item label="审批人">{request.reviewed_by || '—'}</Descriptions.Item>
                <Descriptions.Item label="审批时间">{formatShortTime(request.reviewed_at)}</Descriptions.Item>
                <Descriptions.Item label="审批意见 / 结论" span={2}>
                  {request.decision_note || '—'}
                </Descriptions.Item>
                {request.emergency_override && (
                  <Descriptions.Item label="紧急特批原因" span={2}>
                    <Tag color="volcano">紧急特批</Tag> {request.override_reason || '—'}
                  </Descriptions.Item>
                )}
              </>
            )}
          </Descriptions>

          <Divider style={{ margin: '4px 0' }}>Pre-Flight 变更风险清单（默认展开）</Divider>
          <ReleaseDiffTable
            changes={changes}
            highestRisk={diffStats.highestRisk}
            highRiskCount={diffStats.highRiskCount}
            breakingCount={diffStats.breakingCount}
            compact
          />

          {isPending && (
            <>
              <Divider style={{ margin: '4px 0' }}>审核决策（严格职责分离 SoD）</Divider>
              {errorMsg && (
                <Alert
                  type="error"
                  showIcon
                  closable
                  title={errorMsg}
                  onClose={() => setErrorMsg(null)}
                  data-testid="review-error-alert"
                />
              )}

              {needsStagingGate && (
                <Alert
                  type="warning"
                  showIcon
                  title="该版本尚未在 staging 环境完成同指纹验证"
                  description={
                    <Space orientation="vertical" size={8} style={{ width: '100%', marginTop: 6 }}>
                      <Space>
                        <Switch
                          checked={emergencyOverride}
                          onChange={setEmergencyOverride}
                          data-testid="emergency-override-switch"
                        />
                        <Typography.Text>开启紧急特批绕过 staging 验证（emergency_override）</Typography.Text>
                      </Space>
                      {emergencyOverride && (
                        <Input
                          placeholder="请输入紧急特批原因（必填，将写入不可变发布审计）"
                          value={overrideReason}
                          onChange={(e) => setOverrideReason(e.target.value)}
                          data-testid="override-reason-input"
                        />
                      )}
                    </Space>
                  }
                />
              )}

              {diffStats.highRiskCount > 0 && (
                <Checkbox
                  checked={confirmHighRisk}
                  onChange={(e) => setConfirmHighRisk(e.target.checked)}
                  data-testid="confirm-high-risk-checkbox"
                >
                  我已逐项核对上方 {diffStats.highRiskCount} 项高危风险 Diff 变更，确认承担发布影响并批准放行
                </Checkbox>
              )}

              <div>
                <Typography.Text strong style={{ display: 'block', marginBottom: 6 }}>
                  审批意见 / 驳回原因（驳回时必填）
                </Typography.Text>
                <Input.TextArea
                  rows={3}
                  placeholder="填写复核结论（批准可选填，驳回时必须说明驳回原因）"
                  value={decisionNote}
                  onChange={(e) => setDecisionNote(e.target.value)}
                  data-testid="decision-note-input"
                />
              </div>

              <Space>
                <Button
                  type="primary"
                  danger={diffStats.highRiskCount > 0}
                  loading={submitting === 'approve'}
                  disabled={submitting !== null}
                  onClick={() => void handleApprove()}
                  data-testid="approve-release-btn"
                >
                  批准并发布
                </Button>
                <Button
                  danger
                  loading={submitting === 'reject'}
                  disabled={submitting !== null}
                  onClick={() => void handleReject()}
                  data-testid="reject-release-btn"
                >
                  驳回（必填原因）
                </Button>
              </Space>
            </>
          )}
        </Space>
      )}
    </Drawer>
  );
}
