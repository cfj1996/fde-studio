import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Empty,
  Form,
  Input,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { BizRuntimeClient } from '../../api/bizRuntimeClient';
import type { ConformanceCheckItem, ConformanceReport, ProdEnvConfigView } from '../../api/bizRuntimeTypes';

export interface BizEnvOAuthPageProps {
  client: BizRuntimeClient;
}

interface EnvFormValues {
  base_url: string;
  allowed_hosts: string[];
  oauth_discovery_url: string;
  oauth_client_id: string;
  oauth_client_secret?: string;
  permission_keys_path: string;
  context_defaults_text: string;
  allow_private_net: boolean;
}

const CHECK_STATUS_META: Record<ConformanceCheckItem['status'], { color: string; label: string }> = {
  passed: { color: 'success', label: '通过' },
  failed: { color: 'error', label: '失败' },
  skipped: { color: 'default', label: '跳过' },
};

const CHECK_COLUMNS: ColumnsType<ConformanceCheckItem> = [
  { title: '检测项 ID', dataIndex: 'id', key: 'id', width: 200, render: (v: string) => <Typography.Text code>{v}</Typography.Text> },
  { title: '协议要求', dataIndex: 'title', key: 'title' },
  {
    title: '结论',
    dataIndex: 'status',
    key: 'status',
    width: 85,
    render: (status: ConformanceCheckItem['status']) => {
      const m = CHECK_STATUS_META[status] ?? { color: 'default', label: status };
      return <Tag color={m.color}>{m.label}</Tag>;
    },
  },
  { title: '耗时', dataIndex: 'duration', key: 'duration', width: 85, render: (ns: number) => `${Math.max(1, Math.round(ns / 1_000_000))} ms` },
  { title: '详情', dataIndex: 'detail', key: 'detail' },
];

function formatContextDefaults(map: Record<string, string>): string {
  return Object.entries(map).map(([k, v]) => `${k}=${v}`).join('\n');
}

function parseContextDefaults(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const rawLine of text.split(/\r?\n/)) {
    const line = rawLine.trim();
    const idx = line.indexOf('=');
    if (idx <= 0) continue;
    out[line.slice(0, idx).trim()] = line.slice(idx + 1).trim();
  }
  return out;
}

function ConformanceCard({ packId, client }: { packId: string; client: BizRuntimeClient }) {
  const [testUser, setTestUser] = useState('op_alice');
  const [redirectUri, setRedirectUri] = useState('https://hub.example.com/oauth/callback');
  const [running, setRunning] = useState(false);
  const [report, setReport] = useState<ConformanceReport | null>(null);
  const [errMsg, setErrMsg] = useState<string | null>(null);

  const handleRun = async () => {
    if (!packId) return;
    setRunning(true);
    setErrMsg(null);
    try {
      setReport(await client.runConformance(packId, { test_username: testUser.trim() || undefined, redirect_uri: redirectUri.trim() || undefined }));
    } catch (err) {
      setErrMsg(err instanceof Error ? err.message : '运行协议自检失败');
    } finally {
      setRunning(false);
    }
  };

  return (
    <Card
      title="OAuth 2.1 六项一致性协议自检"
      extra={<Button type="primary" loading={running} disabled={!packId} onClick={() => void handleRun()}>运行 6 项协议自检</Button>}
    >
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <Space wrap>
          <Input style={{ width: 220 }} addonBefore="测试账号" value={testUser} onChange={(e) => setTestUser(e.target.value)} />
          <Input style={{ width: 340 }} addonBefore="回调地址" value={redirectUri} onChange={(e) => setRedirectUri(e.target.value)} />
        </Space>
        {errMsg && <Alert type="error" showIcon message={errMsg} />}
        {report && <Alert type={report.passed ? 'success' : 'error'} showIcon message={report.passed ? '6 项协议自检全部通过' : '存在未通过的协议自检项'} />}
        <Table<ConformanceCheckItem> rowKey="id" size="small" loading={running} columns={CHECK_COLUMNS} dataSource={report?.checks ?? []} pagination={false} locale={{ emptyText: <Empty description="点击右上角按钮执行 6 项协议自检" /> }} />
      </Space>
    </Card>
  );
}

function EnvConfigForm({
  form,
  envView,
  saving,
  onFinish,
}: {
  form: ReturnType<typeof Form.useForm<EnvFormValues>>[0];
  envView: ProdEnvConfigView | null;
  saving: boolean;
  onFinish: (values: EnvFormValues) => Promise<void>;
}) {
  return (
    <Form form={form} layout="vertical" onFinish={(v) => void onFinish(v)}>
      <Form.Item label="生产业务基地址（base_url）" name="base_url" rules={[{ required: true, message: '请输入生产业务基地址' }]}>
        <Input placeholder="https://mall.example.com" />
      </Form.Item>
      <Form.Item label="允许出站主机白名单（allowed_hosts）" name="allowed_hosts">
        <Select mode="tags" placeholder="输入域名后回车，如 mall.example.com" />
      </Form.Item>
      <Form.Item label="OAuth 发现地址（oauth_discovery_url）" name="oauth_discovery_url" rules={[{ required: true, message: '请输入 RFC 8414 发现地址' }]}>
        <Input placeholder="https://auth.example.com/.well-known/oauth-authorization-server" />
      </Form.Item>
      <Space style={{ width: '100%' }} size={16} wrap>
        <Form.Item label="OAuth Client ID" name="oauth_client_id" rules={[{ required: true, message: '请输入 Client ID' }]} style={{ minWidth: 250 }}>
          <Input placeholder="fde-hub-client" />
        </Form.Item>
        <Form.Item
          label="OAuth Client Secret（留空保持不变）"
          name="oauth_client_secret"
          extra={envView?.has_client_secret ? <Tag color="green">已配置密文（不回传明文）</Tag> : <Tag>尚未配置密钥</Tag>}
          style={{ minWidth: 290 }}
        >
          <Input.Password placeholder="输入新密钥以轮换或首次配置" autoComplete="new-password" />
        </Form.Item>
      </Space>
      <Form.Item label="权限点路径（permission_keys_path）" name="permission_keys_path">
        <Input placeholder="/api/permission-keys" />
      </Form.Item>
      <Form.Item label="默认上下文参数（每行 key=value）" name="context_defaults_text">
        <Input.TextArea rows={2} placeholder="store_id=S001" />
      </Form.Item>
      <Form.Item label="允许私网地址（allow_private_net，仅测试联调）" name="allow_private_net" valuePropName="checked">
        <Switch />
      </Form.Item>
      <Button type="primary" htmlType="submit" loading={saving}>保存生产环境配置</Button>
    </Form>
  );
}

function toEnvFormValues(view: ProdEnvConfigView): EnvFormValues {
  return {
    base_url: view.base_url,
    allowed_hosts: view.allowed_hosts,
    oauth_discovery_url: view.oauth_discovery_url,
    oauth_client_id: view.oauth_client_id,
    oauth_client_secret: '',
    permission_keys_path: view.permission_keys_path || '/api/permission-keys',
    context_defaults_text: formatContextDefaults(view.context_defaults ?? {}),
    allow_private_net: view.allow_private_net,
  };
}

function toUpsertEnvInput(v: EnvFormValues) {
  return {
    base_url: v.base_url.trim(),
    allowed_hosts: v.allowed_hosts ?? [],
    oauth_discovery_url: v.oauth_discovery_url.trim(),
    oauth_client_id: v.oauth_client_id.trim(),
    oauth_client_secret: v.oauth_client_secret?.trim() || undefined,
    permission_keys_path: v.permission_keys_path?.trim() || '/api/permission-keys',
    context_defaults: parseContextDefaults(v.context_defaults_text ?? ''),
    allow_private_net: Boolean(v.allow_private_net),
  };
}

export function BizEnvOAuthPage({ client }: BizEnvOAuthPageProps) {
  const [form] = Form.useForm<EnvFormValues>();
  const [packIds, setPackIds] = useState<string[]>([]);
  const [packId, setPackId] = useState('');
  const [envView, setEnvView] = useState<ProdEnvConfigView | null>(null);
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState<{ type: 'success' | 'error'; text: string } | null>(null);

  const loadEnv = useCallback(
    async (targetPackId: string) => {
      if (!targetPackId) return;
      try {
        const view = await client.getProdEnv(targetPackId);
        setEnvView(view);
        form.setFieldsValue(toEnvFormValues(view));
      } catch (err) {
        setNotice({ type: 'error', text: err instanceof Error ? err.message : '加载环境配置失败' });
      }
    },
    [client, form],
  );

  useEffect(() => {
    void (async () => {
      const ids = (await client.listPacks()).map((p) => p.pack_id);
      setPackIds(ids);
      if (ids[0]) { setPackId(ids[0]); await loadEnv(ids[0]); }
    })();
  }, [client, loadEnv]);

  const handleSave = async (v: EnvFormValues) => {
    if (!packId) return;
    setSaving(true);
    setNotice(null);
    try {
      setEnvView(await client.saveProdEnv(packId, toUpsertEnvInput(v)));
      form.setFieldValue('oauth_client_secret', '');
      setNotice({ type: 'success', text: `已保存 ${packId} 生产环境与 OAuth 2.1 配置` });
    } catch (err) {
      setNotice({ type: 'error', text: err instanceof Error ? err.message : '保存配置失败' });
    } finally {
      setSaving(false);
    }
  };

  return (
    <Space direction="vertical" size={14} style={{ width: '100%' }}>
      <Card
        title="生产环境与 OAuth 2.1 配置"
        extra={<Select style={{ width: 200 }} aria-label="选择业务包" value={packId || undefined} options={packIds.map((id) => ({ label: id, value: id }))} onChange={(val) => { setPackId(val); void loadEnv(val); }} />}
      >
        <Space direction="vertical" size={12} style={{ width: '100%' }}>
          <Alert type="warning" showIcon message="生产环境严禁手填员工 Token" description="本页仅配置 OAuth 2.1（PKCE S256）客户端信息；服务端拒绝任何 manual_token / access_token / bearer_token，密钥采用 AES-256-GCM 加密托管。" />
          {notice && <Alert type={notice.type} showIcon closable message={notice.text} onClose={() => setNotice(null)} />}
          {envView?.updated_at && (
            <Descriptions size="small" column={2}>
              <Descriptions.Item label="最近更新人">{envView.updated_by || '—'}</Descriptions.Item>
              <Descriptions.Item label="更新时间">{envView.updated_at}</Descriptions.Item>
            </Descriptions>
          )}
          <EnvConfigForm form={form} envView={envView} saving={saving} onFinish={handleSave} />
        </Space>
      </Card>
      <ConformanceCard packId={packId} client={client} />
    </Space>
  );
}
