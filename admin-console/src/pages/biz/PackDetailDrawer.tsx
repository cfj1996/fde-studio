import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Alert, Button, Card, Drawer, Form, Input, Popconfirm, Radio, Select, Space, Tabs, Tag,
} from 'antd';
import type { BizRuntimeClient } from '../../api/bizRuntimeClient';
import type {
  BizPackSlotItem, ConformanceReport, PackEnvAuthMode, PackEnvOverview,
} from '../../api/bizRuntimeTypes';
import { PackCapabilityGrantsTab } from './PackCapabilityGrantsTab';
import { PackReleaseModal } from './PackReleaseModal';
import { PackVersionsTab } from './PackVersionsTab';
import { formatReleaseGovernanceError } from './releaseGovernanceUtils';

interface Props {
  open: boolean;
  pack: BizPackSlotItem | null;
  client: BizRuntimeClient;
  onClose: () => void;
  onMutated: () => Promise<void>;
  onReleasesChanged?: () => void;
}

const ENV_LABEL: Record<string, { name: string; color: string }> = {
  test: { name: '测试环境 (test)', color: 'blue' },
  staging: { name: '预发环境 (staging)', color: 'purple' },
  prod: { name: '生产环境 (prod)', color: 'green' },
};

function formatKV(map: Record<string, string>): string {
  return Object.entries(map || {}).map(([k, v]) => `${k}=${v}`).join('\n');
}

function parseKV(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const raw of (text || '').split(/\r?\n/)) {
    const idx = raw.indexOf('=');
    if (idx > 0) out[raw.slice(0, idx).trim()] = raw.slice(idx + 1).trim();
  }
  return out;
}

export function PackDetailDrawer({
  open, pack, client, onClose, onMutated, onReleasesChanged,
}: Props) {
  const [envs, setEnvs] = useState<PackEnvOverview[]>([]);
  const [activeEnvId, setActiveEnvId] = useState('test');
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState<{ type: 'success' | 'error'; text: string } | null>(null);
  const [releaseOpen, setReleaseOpen] = useState(false);
  const [releaseInitVer, setReleaseInitVer] = useState<string | undefined>();
  const [rollbackTarget, setRollbackTarget] = useState<string>('');
  const [confReport, setConfReport] = useState<ConformanceReport | null>(null);
  const [form] = Form.useForm();
  const authMode: PackEnvAuthMode = Form.useWatch('auth_mode', form) ?? 'oauth2_1';

  const syncForm = useCallback((list: PackEnvOverview[], envId: string) => {
    const target = list.find((e) => e.env_id === envId) ?? list[0];
    if (!target) return;
    form.setFieldsValue({
      base_url: target.config.base_url,
      allowed_hosts: target.config.allowed_hosts,
      auth_mode: target.config.auth_mode || 'oauth2_1',
      oauth_discovery_url: target.config.oauth_discovery_url,
      oauth_client_id: target.config.oauth_client_id,
      oauth_client_secret: '',
      auth_header_name: target.config.auth_header_name || 'x-c3-token',
      auth_prefix: target.config.auth_prefix || '',
      tenant_secret: '',
      permission_keys_path: target.config.permission_keys_path || '/api/permission-keys',
      context_defaults_text: formatKV(target.config.context_defaults),
    });
  }, [form]);

  const loadEnvs = useCallback(async (packId: string, keepEnvId?: string) => {
    try {
      const list = await client.listPackEnvs(packId);
      setEnvs(list);
      const nextEnv = keepEnvId && list.some((e) => e.env_id === keepEnvId) ? keepEnvId : list[0]?.env_id ?? 'test';
      setActiveEnvId(nextEnv);
      syncForm(list, nextEnv);
    } catch (err) {
      setNotice({ type: 'error', text: formatReleaseGovernanceError(err, '加载环境配置失败') });
    }
  }, [client, syncForm]);

  const packId = pack?.pack_id ?? '';
  useEffect(() => {
    if (open && packId) {
      setNotice(null);
      setConfReport(null);
      void loadEnvs(packId, 'test');
    }
  }, [open, packId, loadEnvs]);

  const currentEnv = envs.find((e) => e.env_id === activeEnvId) ?? null;

  const rollbackCandidates = useMemo(() => {
    if (!pack || !currentEnv) return [];
    const activeVer = currentEnv.release.active_version;
    const isProd = currentEnv.env_class === 'prod' || currentEnv.env_id === 'prod';
    return pack.versions.filter((v) => {
      if (v.status === 'revoked') return false;
      if (v.version === activeVer) return false;
      if (isProd && (v.prerelease || v.version.includes('-'))) return false;
      return true;
    });
  }, [pack, currentEnv]);

  useEffect(() => {
    if (!currentEnv || rollbackCandidates.length === 0) {
      setRollbackTarget('');
      return;
    }
    const prev = currentEnv.release.prev_version;
    if (prev && rollbackCandidates.some((v) => v.version === prev)) {
      setRollbackTarget(prev);
    } else if (!rollbackCandidates.some((v) => v.version === rollbackTarget)) {
      setRollbackTarget(rollbackCandidates[0].version);
    }
  }, [currentEnv, rollbackCandidates, rollbackTarget]);

  async function handleSaveEnv() {
    if (!pack || !currentEnv) return;
    const vals = await form.validateFields();
    setSaving(true);
    setNotice(null);
    try {
      await client.savePackEnv(pack.pack_id, currentEnv.env_id, {
        env_class: currentEnv.env_class,
        base_url: vals.base_url.trim(),
        allowed_hosts: vals.allowed_hosts ?? [],
        auth_mode: vals.auth_mode,
        oauth_discovery_url: vals.oauth_discovery_url?.trim(),
        oauth_client_id: vals.oauth_client_id?.trim(),
        oauth_client_secret: vals.oauth_client_secret?.trim() || undefined,
        auth_header_name: vals.auth_header_name?.trim(),
        auth_prefix: vals.auth_prefix?.trim(),
        tenant_secret: vals.tenant_secret?.trim() || undefined,
        permission_keys_path: vals.permission_keys_path?.trim() || '/api/permission-keys',
        context_defaults: parseKV(vals.context_defaults_text),
      });
      setNotice({ type: 'success', text: `已保存 ${pack.pack_id} [${currentEnv.env_id}] 环境与认证配置` });
      await loadEnvs(pack.pack_id, currentEnv.env_id);
    } catch (err) {
      setNotice({ type: 'error', text: formatReleaseGovernanceError(err, '保存失败') });
    } finally {
      setSaving(false);
    }
  }

  async function handleRollback() {
    if (!pack || !currentEnv || !rollbackTarget) return;
    try {
      const rel = await client.rollbackPackEnv(pack.pack_id, currentEnv.env_id, rollbackTarget);
      setNotice({ type: 'success', text: `已将 ${currentEnv.env_id} 回滚到版本 ${rel.active_version}` });
      await loadEnvs(pack.pack_id, currentEnv.env_id);
      await onMutated();
      onReleasesChanged?.();
    } catch (err) {
      setNotice({ type: 'error', text: formatReleaseGovernanceError(err, '回滚失败') });
    }
  }

  return (
    <>
      <Drawer
        open={open}
        title={`业务包环境与发布 · ${pack?.pack_id ?? ''}`}
        size="large"
        onClose={onClose}
      >
        <Space orientation="vertical" size={14} style={{ width: '100%' }}>
          <Alert
            type="info"
            showIcon
            title="一包一平台 · 环境与认证跟着业务包走"
            description="不同环境（test / staging / prod）独立隔离地址、密钥、运行版本与熔断。生产环境强制 HTTPS、双人复核（SoD）且禁止部署非生产版或已吊销版本。"
          />
          {notice && <Alert type={notice.type} showIcon closable title={notice.text} onClose={() => setNotice(null)} />}

          <Tabs
            defaultActiveKey="envs"
            items={[
              {
                key: 'envs',
                label: '环境与认证配置',
                children: (
                  <Space orientation="vertical" size={12} style={{ width: '100%' }}>
                    <Radio.Group
                      value={activeEnvId}
                      optionType="button"
                      buttonStyle="solid"
                      onChange={(e) => {
                        setActiveEnvId(e.target.value);
                        syncForm(envs, e.target.value);
                      }}
                      options={envs.map((e) => ({
                        value: e.env_id,
                        label: `${ENV_LABEL[e.env_id]?.name ?? e.env_id} ${e.release.active_version ? `v${e.release.active_version}` : ''}`,
                      }))}
                    />

                    {currentEnv && (
                      <Card
                        size="small"
                        title={`当前轨道版本：${currentEnv.release.active_version || '未部署'}`}
                        extra={
                          <Space wrap size={6}>
                            <Button
                              type="primary"
                              size="small"
                              data-testid="drawer-deploy-btn"
                              onClick={() => { setReleaseInitVer(undefined); setReleaseOpen(true); }}
                            >
                              {currentEnv.env_id === 'prod' ? '提交生产发布' : '发布版本到此环境'}
                            </Button>
                            {rollbackCandidates.length > 0 && (
                              <>
                                <Select
                                  size="small"
                                  style={{ width: 138 }}
                                  value={rollbackTarget}
                                  onChange={setRollbackTarget}
                                  aria-label="选择回滚目标历史版本"
                                  data-testid="rollback-version-select"
                                  options={rollbackCandidates.map((v) => ({
                                    value: v.version,
                                    label: `${v.version}${v.version === currentEnv.release.prev_version ? ' (上一版)' : ''}`,
                                  }))}
                                />
                                <Popconfirm
                                  title={`确认将 ${currentEnv.env_id} 回滚至历史版本 ${rollbackTarget}？`}
                                  okText="确认回滚"
                                  cancelText="取消"
                                  onConfirm={() => void handleRollback()}
                                >
                                  <Button size="small" danger data-testid="rollback-version-btn">
                                    回滚至历史版本
                                  </Button>
                                </Popconfirm>
                              </>
                            )}
                          </Space>
                        }
                      >
                        <Form form={form} layout="vertical" onFinish={() => void handleSaveEnv()}>
                          <Form.Item name="base_url" label="目标平台基地址 (base_url)" rules={[{ required: true, message: '请输入目标平台地址' }]}>
                            <Input placeholder={currentEnv.env_class === 'prod' ? 'https://mall.example.com（生产强制 HTTPS）' : 'https://test-mall.example.com'} />
                          </Form.Item>
                          <Form.Item name="allowed_hosts" label="允许出站主机白名单 (allowed_hosts)">
                            <Select mode="tags" placeholder="回车添加域名" />
                          </Form.Item>
                          <Form.Item name="auth_mode" label="鉴权模式（与 Studio auth_binding 对齐）">
                            <Radio.Group>
                              <Radio value="oauth2_1">OAuth 2.1 (PKCE 员工授权)</Radio>
                              <Radio value="custom_header">自定义 Header（如 x-c3-token）</Radio>
                              <Radio value="tenant_secret">企业密钥 (Authorization)</Radio>
                              {currentEnv.env_class !== 'prod' && <Radio value="none">无鉴权（仅非生产）</Radio>}
                            </Radio.Group>
                          </Form.Item>

                          {authMode === 'oauth2_1' && (
                            <>
                              <Form.Item name="oauth_discovery_url" label="OAuth 2.1 发现地址 (RFC 8414)" rules={[{ required: true }]}>
                                <Input placeholder="https://auth.example.com/.well-known/oauth-authorization-server" />
                              </Form.Item>
                              <Space style={{ width: '100%' }} size={12} wrap>
                                <Form.Item name="oauth_client_id" label="OAuth Client ID" rules={[{ required: true }]} style={{ minWidth: 220 }}>
                                  <Input />
                                </Form.Item>
                                <Form.Item
                                  name="oauth_client_secret"
                                  label="OAuth Client Secret（留空不变）"
                                  extra={currentEnv.config.has_client_secret ? <Tag color="green">已加密托管</Tag> : <Tag>未配置</Tag>}
                                  style={{ minWidth: 260 }}
                                >
                                  <Input.Password autoComplete="new-password" />
                                </Form.Item>
                              </Space>
                            </>
                          )}

                          {(authMode === 'custom_header' || authMode === 'tenant_secret') && (
                            <Space style={{ width: '100%' }} size={12} wrap>
                              <Form.Item name="auth_header_name" label="请求头名称" rules={[{ required: true }]} style={{ minWidth: 180 }}>
                                <Input placeholder="x-c3-token / Authorization" />
                              </Form.Item>
                              <Form.Item name="auth_prefix" label="值前缀（可选）" style={{ minWidth: 140 }}>
                                <Input placeholder="Bearer（可留空）" />
                              </Form.Item>
                              <Form.Item
                                name="tenant_secret"
                                label="密钥 / 凭证值（AES-256-GCM 加密）"
                                extra={currentEnv.config.has_tenant_secret ? <Tag color="green">已加密托管</Tag> : <Tag>未配置</Tag>}
                                style={{ minWidth: 240 }}
                              >
                                <Input.Password autoComplete="new-password" />
                              </Form.Item>
                            </Space>
                          )}

                          <Form.Item name="context_defaults_text" label="环境变量 env.* 默认值（每行 key=value）">
                            <Input.TextArea rows={2} placeholder="shop_id=S001" />
                          </Form.Item>

                          <Space>
                            <Button type="primary" htmlType="submit" loading={saving} data-testid="save-pack-env-btn">
                              保存 {currentEnv.env_id} 环境配置
                            </Button>
                            {currentEnv.env_id === 'prod' && authMode === 'oauth2_1' && (
                              <Button
                                onClick={() => void client.runConformance(pack!.pack_id).then(setConfReport).catch((e) => setNotice({ type: 'error', text: e.message }))}
                              >
                                运行 OAuth 6 项协议自检
                              </Button>
                            )}
                          </Space>
                        </Form>
                        {confReport && (
                          <Alert
                            style={{ marginTop: 12 }}
                            type={confReport.passed ? 'success' : 'error'}
                            showIcon
                            title={confReport.passed ? 'OAuth 2.1 六项协议自检全部通过' : '存在未通过的协议自检项'}
                          />
                        )}
                      </Card>
                    )}
                  </Space>
                ),
              },
              {
                key: 'versions',
                label: `不可变版本池 (${pack?.versions.length ?? 0})`,
                children: pack ? (
                  <PackVersionsTab
                    pack={pack}
                    client={client}
                    onOpenReleaseModal={(ver) => { setReleaseInitVer(ver); setReleaseOpen(true); }}
                    onActionSuccess={async (msg) => {
                      setNotice({ type: 'success', text: msg });
                      await loadEnvs(pack.pack_id, activeEnvId);
                      await onMutated();
                      onReleasesChanged?.();
                    }}
                  />
                ) : null,
              },
              {
                key: 'capability-grants',
                label: '跨包能力授权',
                children: pack ? (
                  <PackCapabilityGrantsTab pack={pack} client={client} />
                ) : null,
              },
            ]}
          />
        </Space>
      </Drawer>

      {pack && (
        <PackReleaseModal
          open={releaseOpen}
          packId={pack.pack_id}
          versions={pack.versions}
          envs={envs}
          initialEnvId={activeEnvId}
          initialVersion={releaseInitVer}
          client={client}
          onClose={() => setReleaseOpen(false)}
          onDeployed={async (msg) => {
            setNotice({ type: 'success', text: msg });
            await loadEnvs(pack.pack_id, activeEnvId);
            await onMutated();
            onReleasesChanged?.();
          }}
        />
      )}
    </>
  );
}
