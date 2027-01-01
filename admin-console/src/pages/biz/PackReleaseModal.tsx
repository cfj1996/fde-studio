import { useEffect, useState } from 'react';
import { Alert, Collapse, Form, Input, Modal, Radio, Select, Space, Tag, Typography } from 'antd';
import { BizRuntimeApiError, type BizRuntimeClient } from '../../api/bizRuntimeClient';
import type {
  DiffChange, PackDiffResponse, PackEnvOverview, PackVersionSummary,
} from '../../api/bizRuntimeTypes';
import { ReleaseDiffTable } from './ReleaseDiffTable';
import { formatReleaseGovernanceError } from './releaseGovernanceUtils';

interface Props {
  open: boolean;
  packId: string;
  versions: PackVersionSummary[];
  envs: PackEnvOverview[];
  initialEnvId?: string;
  initialVersion?: string;
  client: BizRuntimeClient;
  onClose: () => void;
  onDeployed: (msg: string) => Promise<void>;
}

export function PackReleaseModal({
  open, packId, versions, envs, initialEnvId, initialVersion, client, onClose, onDeployed,
}: Props) {
  const [form] = Form.useForm();
  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [breakingList, setBreakingList] = useState<DiffChange[] | null>(null);
  const [confirmVersionInput, setConfirmVersionInput] = useState('');
  const [preflightDiff, setPreflightDiff] = useState<PackDiffResponse | null>(null);
  const [diffLoading, setDiffLoading] = useState(false);

  const selectedVersion: string = Form.useWatch('version', form) ?? '';
  const selectedEnvId: string = Form.useWatch('env_id', form) ?? 'test';
  const targetEnv = envs.find((e) => e.env_id === selectedEnvId);
  const isProd = selectedEnvId === 'prod' || targetEnv?.env_class === 'prod';
  const selectedMeta = versions.find((v) => v.version === selectedVersion);
  const isRevoked = selectedMeta?.status === 'revoked';
  const isPrerelease = Boolean(selectedMeta?.prerelease || selectedVersion.includes('-'));
  const blockedPrereleaseProd = isProd && isPrerelease;
  const currentActiveVer = targetEnv?.release.active_version || '';

  useEffect(() => {
    if (!open) return;
    setErrorMsg(null);
    setBreakingList(null);
    setConfirmVersionInput('');
    const envId = initialEnvId || envs[0]?.env_id || 'test';
    const firstActiveVer = versions.find((v) => v.status !== 'revoked')?.version || versions[0]?.version || '';
    const ver = initialVersion || firstActiveVer;
    const verMeta = versions.find((v) => v.version === ver);
    form.setFieldsValue({
      version: ver,
      env_id: envId,
      mode: envId === 'prod' ? 'immediate' : 'immediate',
      release_notes: verMeta?.release_notes || '',
      testers: ['fde_alice'],
    });
  }, [open, initialEnvId, initialVersion, envs, versions, form]);

  useEffect(() => {
    if (!open || !packId || !selectedVersion || !currentActiveVer || currentActiveVer === selectedVersion) {
      setPreflightDiff(null);
      setDiffLoading(false);
      return;
    }
    let cancelled = false;
    setDiffLoading(true);
    client
      .diffVersions(packId, currentActiveVer, selectedVersion)
      .then((res) => {
        if (!cancelled) setPreflightDiff(res);
      })
      .catch(() => {
        if (!cancelled) setPreflightDiff(null);
      })
      .finally(() => {
        if (!cancelled) setDiffLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, packId, selectedVersion, currentActiveVer, client]);

  async function handleSubmit() {
    if (blockedPrereleaseProd || isRevoked) return;
    const vals = await form.validateFields();
    if (!isProd && breakingList && confirmVersionInput.trim() !== vals.version) {
      setErrorMsg(`请输入目标版本号 ${vals.version} 以二次确认破坏性变更`);
      return;
    }
    setSubmitting(true);
    setErrorMsg(null);
    try {
      if (isProd) {
        const req = await client.createReleaseRequest({
          pack_id: packId,
          version: vals.version,
          env_id: vals.env_id,
          candidate_only: vals.mode === 'candidate',
          candidate_testers: vals.mode === 'candidate' ? vals.testers ?? [] : [],
          release_notes: (vals.release_notes || '').trim(),
        });
        await onDeployed(
          `已为 ${packId} v${vals.version} 提交生产发布审核单（${req.id}），请由其他管理员在「发布审核」页复核批准`,
        );
      } else {
        await client.deployPackEnv(packId, vals.env_id, {
          version: vals.version,
          candidate_only: vals.mode === 'candidate',
          candidate_testers: vals.mode === 'candidate' ? vals.testers ?? [] : [],
          release_notes: vals.release_notes || '',
          confirm_breaking: Boolean(breakingList),
        });
        await onDeployed(`已将 ${packId} v${vals.version} 发布到 ${vals.env_id} 环境`);
      }
      onClose();
    } catch (err) {
      if (err instanceof BizRuntimeApiError && err.code === 'breaking_change_confirm_required') {
        setBreakingList(err.breakingChanges ?? []);
        setErrorMsg('检测到破坏性变更（Breaking Change），请核对下方影响清单并输入版本号确认发布');
      } else {
        setErrorMsg(formatReleaseGovernanceError(err, '发布失败'));
      }
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Modal
      open={open}
      title={`发布业务包版本 · ${packId}`}
      okText={isProd ? '提交生产审核' : breakingList ? '确认破坏性变更并发布' : '确认发布'}
      cancelText="取消"
      okButtonProps={{
        danger: Boolean(breakingList),
        disabled: blockedPrereleaseProd || isRevoked,
      }}
      confirmLoading={submitting}
      onOk={() => void handleSubmit()}
      onCancel={onClose}
      width={700}
    >
      <Space orientation="vertical" size={12} style={{ width: '100%' }}>
        {blockedPrereleaseProd && (
          <Alert
            type="error"
            showIcon
            title="非生产测试版本（含预发布后缀）禁止直接发布到生产环境（prod）"
            description="请改选 test / staging 环境联调，或在 Studio 签发正式稳定版（如 1.0.0）后再提交生产审核。"
          />
        )}
        {isRevoked && (
          <Alert
            type="error"
            showIcon
            title={`版本 ${selectedVersion} 已被吊销，禁止发布`}
            description={selectedMeta?.revoked_reason ? `吊销原因：${selectedMeta.revoked_reason}` : undefined}
          />
        )}
        {isProd && !blockedPrereleaseProd && !isRevoked && (
          <Alert
            type="info"
            showIcon
            title="生产发布治理门禁（SoD 双人复核）"
            description="提交后将生成待审核发布单，需由其他管理员在「发布审核」页核对 Pre-Flight 高危 Diff 并批准后生效。"
          />
        )}
        {errorMsg && <Alert type="error" showIcon title={errorMsg} />}

        <Form form={form} layout="vertical">
          <Form.Item name="version" label="1. 选择不可变版本" rules={[{ required: true }]}>
            <Select
              options={versions.map((v) => ({
                value: v.version,
                disabled: v.status === 'revoked',
                label: `${v.version}${
                  v.status === 'revoked'
                    ? '（已吊销）'
                    : v.prerelease || v.version.includes('-')
                      ? '（非生产测试版）'
                      : '（正式版）'
                }`,
              }))}
            />
          </Form.Item>
          <Form.Item name="env_id" label="2. 选择目标运行环境" rules={[{ required: true }]}>
            <Select
              options={envs.map((e) => ({
                value: e.env_id,
                label: `${e.env_id}（当前：${e.release.active_version || '未部署'}）`,
              }))}
            />
          </Form.Item>
          <Form.Item name="mode" label="3. 生效方式" rules={[{ required: true }]}>
            <Radio.Group>
              <Radio value="immediate">立即生效（切换该环境运行版本）</Radio>
              <Radio value="candidate">先灰度验收（仅指定测试白名单生效）</Radio>
            </Radio.Group>
          </Form.Item>

          {isProd && (
            <Form.Item
              name="release_notes"
              label="4. 生产发布说明（Release Notes，审核必填）"
              rules={[{ required: true, whitespace: true, message: '生产发布必须填写发布说明与验证结论' }]}
            >
              <Input.TextArea
                rows={2}
                placeholder="说明本次生产变更内容、staging 回归验证结论与回滚预案"
                data-testid="prod-release-notes-input"
              />
            </Form.Item>
          )}

          <Collapse
            size="small"
            items={[
              {
                key: 'adv',
                label: isProd ? '高阶策略（灰度测试账号，按需展开）' : '高阶策略（发布说明 / 灰度白名单，按需展开）',
                children: (
                  <>
                    {!isProd && (
                      <Form.Item name="release_notes" label="本次发布说明（可选）">
                        <Input.TextArea rows={2} placeholder="说明本次变更内容与验证结论" />
                      </Form.Item>
                    )}
                    <Form.Item name="testers" label="灰度测试账号（仅灰度模式生效）">
                      <Select mode="tags" placeholder="输入成员账号 ID 回车" />
                    </Form.Item>
                  </>
                ),
              },
            ]}
          />
        </Form>

        {currentActiveVer && selectedVersion && currentActiveVer !== selectedVersion && (
          <ReleaseDiffTable
            changes={preflightDiff?.changes ?? []}
            highestRisk={preflightDiff?.highest_risk}
            highRiskCount={preflightDiff?.high_risk_count}
            breakingCount={preflightDiff?.breaking_count}
            fromVersion={currentActiveVer}
            toVersion={selectedVersion}
            loading={diffLoading}
            compact
          />
        )}

        {breakingList && (
          <Alert
            type="warning"
            showIcon
            title={`破坏性变更二次确认（共 ${breakingList.length} 项）`}
            description={
              <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                {breakingList.map((b, i) => (
                  <div key={i}>
                    <Tag color="red">{b.action}</Tag>
                    <Typography.Text code>{b.kind}:{b.id}</Typography.Text> — {b.reason}
                  </div>
                ))}
                <Input
                  placeholder={`请输入 ${selectedVersion} 确认发布`}
                  value={confirmVersionInput}
                  onChange={(e) => setConfirmVersionInput(e.target.value)}
                />
              </Space>
            }
          />
        )}
      </Space>
    </Modal>
  );
}
