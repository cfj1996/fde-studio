import { useState } from 'react';
import { Alert, Button, Input, Modal, Space, Table, Tag, Tooltip, Typography } from 'antd';
import type { BizRuntimeClient } from '../../api/bizRuntimeClient';
import type { BizPackSlotItem, PackVersionSummary } from '../../api/bizRuntimeTypes';
import { formatReleaseGovernanceError } from './releaseGovernanceUtils';

export interface PackVersionsTabProps {
  pack: BizPackSlotItem;
  client: BizRuntimeClient;
  onOpenReleaseModal: (version: string) => void;
  onActionSuccess: (msg: string) => Promise<void>;
}

export function PackVersionsTab({
  pack,
  client,
  onOpenReleaseModal,
  onActionSuccess,
}: PackVersionsTabProps) {
  const [submitTarget, setSubmitTarget] = useState<PackVersionSummary | null>(null);
  const [submitNotes, setSubmitNotes] = useState('');
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [submittingReview, setSubmittingReview] = useState(false);

  const [revokeTarget, setRevokeTarget] = useState<PackVersionSummary | null>(null);
  const [revokeReason, setRevokeReason] = useState('');
  const [revokeError, setRevokeError] = useState<string | null>(null);
  const [revoking, setRevoking] = useState(false);

  async function handleConfirmSubmitReview() {
    if (!submitTarget) return;
    const notes = submitNotes.trim();
    if (!notes) {
      setSubmitError('提交生产审核必须填写发布说明（Release Notes）');
      return;
    }
    setSubmittingReview(true);
    setSubmitError(null);
    try {
      const req = await client.createReleaseRequest({
        pack_id: pack.pack_id,
        version: submitTarget.version,
        env_id: 'prod',
        release_notes: notes,
      });
      setSubmitTarget(null);
      await onActionSuccess(
        `已提交生产审核单 ${req.id}（${pack.pack_id}@${submitTarget.version}），请前往「发布审核」页由其他管理员审批`,
      );
    } catch (err) {
      setSubmitError(formatReleaseGovernanceError(err, '提交生产审核失败'));
    } finally {
      setSubmittingReview(false);
    }
  }

  async function handleConfirmRevoke() {
    if (!revokeTarget) return;
    const reason = revokeReason.trim();
    if (!reason) {
      setRevokeError('吊销版本必须填写吊销原因');
      return;
    }
    setRevoking(true);
    setRevokeError(null);
    try {
      await client.revokePackVersion(pack.pack_id, revokeTarget.version, reason);
      setRevokeTarget(null);
      await onActionSuccess(`已吊销不可变版本 ${pack.pack_id}@${revokeTarget.version}，相关待审核发布单已自动取消`);
    } catch (err) {
      setRevokeError(formatReleaseGovernanceError(err, '吊销版本失败'));
    } finally {
      setRevoking(false);
    }
  }

  return (
    <>
      <Table<PackVersionSummary>
        rowKey="version"
        size="small"
        pagination={false}
        dataSource={pack.versions}
        columns={[
          {
            title: '版本号',
            dataIndex: 'version',
            render: (v: string, r) => (
              <Space wrap size={4}>
                <Typography.Text strong>{v}</Typography.Text>
                <Tag color={r.prerelease || v.includes('-') ? 'orange' : 'blue'}>
                  {r.prerelease || v.includes('-') ? '非生产版' : '正式版'}
                </Tag>
              </Space>
            ),
          },
          {
            title: '状态',
            dataIndex: 'status',
            width: 110,
            render: (status: string | undefined, r) =>
              status === 'revoked' ? (
                <Tooltip title={r.revoked_reason ? `吊销原因：${r.revoked_reason}` : '该版本已吊销'}>
                  <Tag color="red" data-testid={`version-status-${r.version}`}>
                    已吊销
                  </Tag>
                </Tooltip>
              ) : (
                <Tag color="green" data-testid={`version-status-${r.version}`}>
                  已入库
                </Tag>
              ),
          },
          {
            title: '发布说明',
            dataIndex: 'release_notes',
            render: (v: string | undefined, r) => (
              <Space orientation="vertical" size={2}>
                <span>{v || '—'}</span>
                {r.status === 'revoked' && r.revoked_reason && (
                  <Typography.Text type="danger" style={{ fontSize: 12 }}>
                    吊销原因：{r.revoked_reason}
                  </Typography.Text>
                )}
              </Space>
            ),
          },
          { title: '上传人', dataIndex: 'uploaded_by', width: 145 },
          {
            title: '操作',
            width: 240,
            render: (_, r) => {
              const isRevoked = r.status === 'revoked';
              const isPre = Boolean(r.prerelease || r.version.includes('-'));
              return (
                <Space wrap size={4}>
                  <Button
                    size="small"
                    type="link"
                    disabled={isRevoked}
                    onClick={() => onOpenReleaseModal(r.version)}
                  >
                    发布到环境
                  </Button>
                  <Button
                    size="small"
                    type="link"
                    disabled={isRevoked || isPre}
                    data-testid={`submit-prod-review-${r.version}`}
                    onClick={() => {
                      setSubmitTarget(r);
                      setSubmitNotes(r.release_notes || '');
                      setSubmitError(null);
                    }}
                  >
                    提交生产审核
                  </Button>
                  <Button
                    size="small"
                    type="link"
                    danger
                    disabled={isRevoked}
                    data-testid={`revoke-version-${r.version}`}
                    onClick={() => {
                      setRevokeTarget(r);
                      setRevokeReason('');
                      setRevokeError(null);
                    }}
                  >
                    吊销此版本
                  </Button>
                </Space>
              );
            },
          },
        ]}
      />

      <Modal
        open={Boolean(submitTarget)}
        title={`提交生产审核 · ${pack.pack_id}@${submitTarget?.version ?? ''}`}
        okText="提交审核"
        cancelText="取消"
        confirmLoading={submittingReview}
        onOk={() => void handleConfirmSubmitReview()}
        onCancel={() => !submittingReview && setSubmitTarget(null)}
        destroyOnHidden
      >
        <Space orientation="vertical" size={10} style={{ width: '100%' }}>
          <Alert
            type="info"
            showIcon
            title="提交后将创建待审核发布单（pending_review）"
            description="系统会自动计算与当前生产版本的 Pre-Flight 高危 Diff 并核验 staging 同指纹验证状态，需由其他管理员批准后生效。"
          />
          {submitError && <Alert type="error" showIcon title={submitError} />}
          <Input.TextArea
            rows={3}
            placeholder="请填写本次生产发布说明（Release Notes，必填）"
            value={submitNotes}
            onChange={(e) => setSubmitNotes(e.target.value)}
            data-testid="submit-review-notes-input"
          />
        </Space>
      </Modal>

      <Modal
        open={Boolean(revokeTarget)}
        title={`吊销不可变版本 · ${pack.pack_id}@${revokeTarget?.version ?? ''}`}
        okText="确认吊销"
        cancelText="取消"
        okButtonProps={{ danger: true }}
        confirmLoading={revoking}
        onOk={() => void handleConfirmRevoke()}
        onCancel={() => !revoking && setRevokeTarget(null)}
        destroyOnHidden
      >
        <Space orientation="vertical" size={10} style={{ width: '100%' }}>
          <Alert
            type="warning"
            showIcon
            title="吊销操作不可逆"
            description="版本吊销后将禁止任何新发布与回滚，关联待审核发布单将自动取消，并立即广播运行时缓存失效。"
          />
          {revokeError && <Alert type="error" showIcon title={revokeError} />}
          <Input.TextArea
            rows={3}
            placeholder="请输入吊销原因（必填，如：发现写权限过宽缺陷）"
            value={revokeReason}
            onChange={(e) => setRevokeReason(e.target.value)}
            data-testid="revoke-reason-input"
          />
        </Space>
      </Modal>
    </>
  );
}
