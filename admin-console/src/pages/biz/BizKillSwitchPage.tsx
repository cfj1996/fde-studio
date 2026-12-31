import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Card,
  Empty,
  Form,
  Input,
  message,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { BizRuntimeClient } from '../../api/bizRuntimeClient';
import type { KillSwitchMode, KillSwitchRule, KillSwitchSource } from '../../api/bizRuntimeTypes';

export interface BizKillSwitchPageProps {
  client: BizRuntimeClient;
}

interface KillSwitchFormValues {
  pack_id: string;
  op_id?: string;
  mode: KillSwitchMode;
  reason: string;
}

const MODE_OPTIONS = [
  { label: '只读降级（readonly：放行读，阻断写）', value: 'readonly' },
  { label: '完全停用（disabled：全部裁剪并阻断）', value: 'disabled' },
];

function buildKillSwitchColumns(onDelete: (rule: KillSwitchRule) => void): ColumnsType<KillSwitchRule> {
  return [
    { title: '业务包 ID', dataIndex: 'pack_id', key: 'pack_id', render: (v: string) => <Typography.Text strong>{v}</Typography.Text> },
    {
      title: '作用范围（操作 ID）',
      dataIndex: 'op_id',
      key: 'op_id',
      render: (opId: string) => (opId ? <Typography.Text code>{opId}</Typography.Text> : <Tag color="geekblue">全包级别</Tag>),
    },
    {
      title: '熔断模式',
      dataIndex: 'mode',
      key: 'mode',
      render: (mode: KillSwitchMode) =>
        mode === 'disabled' ? <Tag color="error">完全停用（disabled）</Tag> : <Tag color="warning">只读降级（readonly）</Tag>,
    },
    {
      title: '触发来源',
      dataIndex: 'source',
      key: 'source',
      render: (source: KillSwitchSource) =>
        source === 'drift_auto' ? <Tag color="magenta">漂移自动熔断（drift_auto）</Tag> : <Tag color="blue">人工熔断（manual）</Tag>,
    },
    { title: '熔断原因', dataIndex: 'reason', key: 'reason' },
    {
      title: '更新人 / 时间',
      key: 'updated',
      render: (_, row) => (
        <Space direction="vertical" size={0}>
          <Typography.Text style={{ fontSize: 12 }}>{row.updated_by}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>{row.updated_at}</Typography.Text>
        </Space>
      ),
    },
    {
      title: '操作',
      key: 'actions',
      render: (_, row) => (
        <Popconfirm title={`确认解除 ${row.pack_id}${row.op_id ? ` / ${row.op_id}` : '（全包）'} 熔断规则？`} okText="确认解除" cancelText="取消" onConfirm={() => onDelete(row)}>
          <Button size="small" danger>解除熔断</Button>
        </Popconfirm>
      ),
    },
  ];
}

function AddKillSwitchModal({
  open,
  packOptions,
  submitting,
  onCancel,
  onSubmit,
}: {
  open: boolean;
  packOptions: string[];
  submitting: boolean;
  onCancel: () => void;
  onSubmit: (values: KillSwitchFormValues) => Promise<void>;
}) {
  const [form] = Form.useForm<KillSwitchFormValues>();
  const [submitErr, setSubmitErr] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setSubmitErr(null);
    form.setFieldsValue({ pack_id: packOptions[0] ?? 'kp-mall', op_id: '', mode: 'readonly', reason: '' });
  }, [open, packOptions, form]);

  const handleOk = () => {
    void form
      .validateFields()
      .then(async (values) => {
        setSubmitErr(null);
        await onSubmit(values);
      })
      .catch((err: unknown) => {
        if (err && typeof err === 'object' && 'errorFields' in err) return;
        const msg = err instanceof Error ? err.message : '保存熔断规则失败';
        setSubmitErr(msg);
        message.error(msg);
      });
  };

  return (
    <Modal
      open={open}
      title="新增熔断规则"
      okText="立即生效"
      cancelText="取消"
      confirmLoading={submitting}
      onCancel={onCancel}
      onOk={handleOk}
      destroyOnHidden
    >
      {submitErr && <Alert type="error" showIcon message={submitErr} style={{ marginBottom: 12 }} />}
      <Form form={form} layout="vertical">
        <Form.Item label="业务包 ID" name="pack_id" rules={[{ required: true, message: '请输入或选择业务包 ID' }]}>
          <Input placeholder="例如 kp-mall" />
        </Form.Item>
        <Form.Item label="操作 ID（可选，留空表示全包级熔断）" name="op_id">
          <Input placeholder="例如 set_member_tier_prices" />
        </Form.Item>
        <Form.Item label="熔断模式" name="mode" rules={[{ required: true, message: '请选择熔断模式' }]}>
          <Select options={MODE_OPTIONS} />
        </Form.Item>
        <Form.Item label="熔断原因" name="reason" rules={[{ required: true, message: '请填写审计原因' }]}>
          <Input.TextArea rows={2} placeholder="说明本次人工熔断或降级原因" />
        </Form.Item>
      </Form>
    </Modal>
  );
}

export function BizKillSwitchPage({ client }: BizKillSwitchPageProps) {
  const [rules, setRules] = useState<KillSwitchRule[]>([]);
  const [packIds, setPackIds] = useState<string[]>([]);
  const [filterPack, setFilterPack] = useState('');
  const [loading, setLoading] = useState(true);
  const [modalOpen, setModalOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState<{ type: 'success' | 'error'; text: string } | null>(null);

  const loadRules = useCallback(
    async (packIdFilter?: string) => {
      setLoading(true);
      try {
        setRules(await client.listKillSwitches(packIdFilter || undefined));
      } catch (err) {
        setNotice({ type: 'error', text: err instanceof Error ? err.message : '加载熔断规则失败' });
      } finally {
        setLoading(false);
      }
    },
    [client],
  );

  useEffect(() => {
    void (async () => {
      setPackIds((await client.listPacks()).map((p) => p.pack_id));
      await loadRules('');
    })();
  }, [client, loadRules]);

  const handleUpsert = async (v: KillSwitchFormValues) => {
    setSaving(true);
    try {
      await client.upsertKillSwitch({ pack_id: v.pack_id.trim(), op_id: v.op_id?.trim() || undefined, mode: v.mode, reason: v.reason.trim() });
      setModalOpen(false);
      setNotice({ type: 'success', text: `已生效 ${v.pack_id} 熔断规则（${v.mode}）` });
      await loadRules(filterPack);
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (rule: KillSwitchRule) => {
    try {
      await client.deleteKillSwitch(rule.pack_id, rule.op_id);
      setNotice({ type: 'success', text: `已解除 ${rule.pack_id}${rule.op_id ? ` / ${rule.op_id}` : ''} 熔断` });
      await loadRules(filterPack);
    } catch (err) {
      setNotice({ type: 'error', text: err instanceof Error ? err.message : '解除熔断失败' });
    }
  };

  return (
    <Card
      title="熔断与漂移自动停用（Kill-Switch）"
      extra={
        <Space>
          <Select
            allowClear
            placeholder="按业务包筛选"
            style={{ width: 170 }}
            value={filterPack || undefined}
            options={packIds.map((id) => ({ label: id, value: id }))}
            onChange={(val) => { const next = val ?? ''; setFilterPack(next); void loadRules(next); }}
          />
          <Button onClick={() => void loadRules(filterPack)}>刷新</Button>
          <Button type="primary" onClick={() => setModalOpen(true)}>新增熔断规则</Button>
        </Space>
      }
    >
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <Alert type="info" showIcon message="熔断优先级：包级 disabled > 操作级 disabled > 包级 readonly > 操作级 readonly" description="当引擎检测到上游响应契约连续漂移时，将自动写入 drift_auto 停用规则并立即从员工可见能力中裁剪。" />
        {notice && <Alert type={notice.type} showIcon closable message={notice.text} onClose={() => setNotice(null)} />}
        <Table<KillSwitchRule> rowKey={(r) => `${r.pack_id}:${r.op_id || '__pack__'}`} loading={loading} columns={buildKillSwitchColumns((r) => void handleDelete(r))} dataSource={rules} pagination={false} locale={{ emptyText: <Empty description="当前无生效中的熔断规则" /> }} />
      </Space>
      <AddKillSwitchModal open={modalOpen} packOptions={packIds} submitting={saving} onCancel={() => setModalOpen(false)} onSubmit={handleUpsert} />
    </Card>
  );
}
