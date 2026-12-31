import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Drawer,
  Empty,
  Input,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { BizRuntimeClient } from '../../api/bizRuntimeClient';
import type { BizAuditEventKind, BizAuditQuery, BizAuditRecord } from '../../api/bizRuntimeTypes';

export interface BizAuditPageProps {
  client: BizRuntimeClient;
}

const KIND_META: Record<BizAuditEventKind, { color: string; label: string }> = {
  WRITE_INTENT: { color: 'blue', label: 'WRITE_INTENT（写意图）' },
  WRITE_RESULT: { color: 'geekblue', label: 'WRITE_RESULT（写结果）' },
  READBACK: { color: 'purple', label: 'READBACK（回读核实）' },
};

const KIND_OPTIONS = [
  { label: '全部事件类型', value: '' },
  { label: 'WRITE_INTENT（写意图）', value: 'WRITE_INTENT' },
  { label: 'WRITE_RESULT（写结果）', value: 'WRITE_RESULT' },
  { label: 'READBACK（回读核实）', value: 'READBACK' },
];

function renderStatusTag(status: string) {
  if (status === 'succeeded') return <Tag color="success">{status}</Tag>;
  if (status === 'failed') return <Tag color="error">{status}</Tag>;
  if (status === 'unknown_outcome') return <Tag color="warning">{status}</Tag>;
  return <Tag color="processing">{status}</Tag>;
}

function buildAuditColumns(onInspect: (row: BizAuditRecord) => void): ColumnsType<BizAuditRecord> {
  return [
    { title: '时间', key: 'created_at', width: 170, render: (_, row) => row.created_at || row.timestamp || '—' },
    {
      title: '阶段类型',
      dataIndex: 'kind',
      key: 'kind',
      width: 185,
      render: (kind: BizAuditEventKind) => {
        const m = KIND_META[kind] ?? { color: 'default', label: kind };
        return <Tag color={m.color}>{m.label}</Tag>;
      },
    },
    {
      title: '业务包 / 操作',
      key: 'pack_op',
      render: (_, row) => (
        <Space direction="vertical" size={2}>
          <Typography.Text strong>{row.pack_id}@{row.pack_version}</Typography.Text>
          <Typography.Text code>{row.op_id}</Typography.Text>
        </Space>
      ),
    },
    {
      title: '双身份（FDE / 上游）',
      key: 'identity',
      render: (_, row) => (
        <Space direction="vertical" size={2}>
          <Tag color="blue">FDE: {row.fde_user_id}</Tag>
          <Tag color="cyan">上游: {row.upstream_user_id || '—'}</Tag>
        </Space>
      ),
    },
    {
      title: '确认令牌',
      dataIndex: 'confirm_token_id',
      key: 'confirm_token_id',
      render: (v: string) => (v ? <Typography.Text code>{v}</Typography.Text> : '—'),
    },
    { title: '执行状态', dataIndex: 'status', key: 'status', width: 115, render: (s: string) => renderStatusTag(s) },
    {
      title: '回读核实',
      dataIndex: 'readback_verified',
      key: 'readback_verified',
      width: 100,
      render: (v: boolean | null | undefined) =>
        v === true ? <Tag color="success">已核实</Tag> : v === false ? <Tag color="error">不一致</Tag> : <Typography.Text type="secondary">—</Typography.Text>,
    },
    { title: '详情', key: 'inspect', width: 96, render: (_, row) => <Button size="small" onClick={() => onInspect(row)}>查看明细</Button> },
  ];
}

function AuditDetailDrawer({ record, onClose }: { record: BizAuditRecord | null; onClose: () => void }) {
  return (
    <Drawer open={Boolean(record)} title="不可变审计事件明细" width={620} onClose={onClose}>
      {record && (
        <Space direction="vertical" size={14} style={{ width: '100%' }}>
          <Descriptions bordered size="small" column={1}>
            <Descriptions.Item label="审计 ID">{record.audit_id}</Descriptions.Item>
            <Descriptions.Item label="阶段类型">{record.kind}</Descriptions.Item>
            <Descriptions.Item label="时间">{record.created_at || record.timestamp || '—'}</Descriptions.Item>
            <Descriptions.Item label="业务包与版本">{record.pack_id}@{record.pack_version}</Descriptions.Item>
            <Descriptions.Item label="操作 ID">{record.op_id}</Descriptions.Item>
            <Descriptions.Item label="FDE 员工账号">{record.fde_user_id}</Descriptions.Item>
            <Descriptions.Item label="上游业务身份">{record.upstream_user_id || '—'}</Descriptions.Item>
            <Descriptions.Item label="确认令牌 ID">{record.confirm_token_id || '—'}</Descriptions.Item>
            <Descriptions.Item label="状态">{renderStatusTag(record.status)}</Descriptions.Item>
            {record.error_message && <Descriptions.Item label="错误信息">{record.error_message}</Descriptions.Item>}
          </Descriptions>
          <div>
            <Typography.Text strong>脱敏入参快照（sanitized_input）</Typography.Text>
            <pre style={{ marginTop: 8, padding: 12, background: '#f8fafc', borderRadius: 8, overflowX: 'auto' }}>
              {JSON.stringify(record.sanitized_input ?? {}, null, 2)}
            </pre>
          </div>
        </Space>
      )}
    </Drawer>
  );
}

export function BizAuditPage({ client }: BizAuditPageProps) {
  const [records, setRecords] = useState<BizAuditRecord[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [packId, setPackId] = useState('');
  const [fdeUserId, setFdeUserId] = useState('');
  const [opId, setOpId] = useState('');
  const [kind, setKind] = useState<BizAuditEventKind | ''>('');
  const [selected, setSelected] = useState<BizAuditRecord | null>(null);

  const loadAudit = useCallback(
    async (query: BizAuditQuery) => {
      setLoading(true);
      setErrorMsg(null);
      try {
        const res = await client.queryAudit(query);
        setRecords(res.items);
        setTotal(res.total);
      } catch (err) {
        setErrorMsg(err instanceof Error ? err.message : '加载审计记录失败');
      } finally {
        setLoading(false);
      }
    },
    [client],
  );

  useEffect(() => {
    void loadAudit({});
  }, [loadAudit]);

  const handleSearch = () =>
    void loadAudit({
      pack_id: packId.trim() || undefined,
      fde_user_id: fdeUserId.trim() || undefined,
      op_id: opId.trim() || undefined,
      kind: kind || undefined,
    });

  const handleReset = () => {
    setPackId('');
    setFdeUserId('');
    setOpId('');
    setKind('');
    void loadAudit({});
  };

  return (
    <Card title={`两阶段不可变审计日志（共 ${total} 条）`}>
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <Space wrap>
          <Input placeholder="业务包 ID（如 kp-mall）" style={{ width: 170 }} value={packId} onChange={(e) => setPackId(e.target.value)} />
          <Input placeholder="FDE 账号（如 fde_alice）" style={{ width: 180 }} value={fdeUserId} onChange={(e) => setFdeUserId(e.target.value)} />
          <Input placeholder="操作 ID" style={{ width: 180 }} value={opId} onChange={(e) => setOpId(e.target.value)} />
          <Select aria-label="事件类型" style={{ width: 205 }} value={kind} options={KIND_OPTIONS} onChange={setKind} />
          <Button type="primary" onClick={handleSearch}>查询审计</Button>
          <Button onClick={handleReset}>重置</Button>
        </Space>
        {errorMsg && <Alert type="error" showIcon message={errorMsg} />}
        <Table<BizAuditRecord>
          rowKey={(r) => r.audit_id || `${r.created_at}:${r.kind}:${r.confirm_token_id}`}
          loading={loading}
          columns={buildAuditColumns(setSelected)}
          dataSource={records}
          pagination={false}
          locale={{ emptyText: <Empty description="未检索到匹配的审计记录" /> }}
        />
      </Space>
      <AuditDetailDrawer record={selected} onClose={() => setSelected(null)} />
    </Card>
  );
}
