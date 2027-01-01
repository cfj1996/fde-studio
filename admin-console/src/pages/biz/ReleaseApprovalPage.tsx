import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Alert, Badge, Button, Card, Empty, Space, Table, Tabs, Tag, Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { BizRuntimeClient } from '../../api/bizRuntimeClient';
import type { ReleaseAuditEvent, ReleaseRequestItem } from '../../api/bizRuntimeTypes';
import { ReleaseReviewDrawer } from './ReleaseReviewDrawer';
import {
  formatReleaseGovernanceError,
  formatShortTime,
  resolveAuditActionMeta,
  resolveRiskMeta,
  resolveStatusMeta,
} from './releaseGovernanceUtils';

export interface ReleaseApprovalPageProps {
  client: BizRuntimeClient;
  onReleasesChanged?: () => void;
}

type QueueTabKey = 'pending_review' | 'approved' | 'rejected' | 'all' | 'audit';

function buildRequestColumns(
  onInspect: (item: ReleaseRequestItem) => void,
): ColumnsType<ReleaseRequestItem> {
  return [
    {
      title: '业务包 / 版本',
      key: 'pack_version',
      render: (_, r) => (
        <Space orientation="vertical" size={2}>
          <Space size={6}>
            <Typography.Text strong>{r.pack_id}</Typography.Text>
            <Tag color="blue">v{r.version}</Tag>
            {r.candidate_only && <Tag color="cyan">灰度</Tag>}
          </Space>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {r.id}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: '目标环境',
      dataIndex: 'env_id',
      key: 'env_id',
      width: 96,
      render: (env: string) => <Tag color={env === 'prod' ? 'green' : 'purple'}>{env}</Tag>,
    },
    {
      title: '风险评级',
      key: 'risk',
      width: 130,
      render: (_, r) => {
        const meta = resolveRiskMeta(r.diff_summary?.highest_risk || r.risk_level);
        const hrCount = r.diff_summary?.high_risk_count ?? 0;
        return (
          <Space size={4} wrap>
            <Tag color={meta.color}>{meta.label}</Tag>
            {hrCount > 0 && <Tag color="volcano">{hrCount} 项高危</Tag>}
          </Space>
        );
      },
    },
    {
      title: '预发验证',
      dataIndex: 'staging_verified',
      key: 'staging_verified',
      width: 130,
      render: (verified: boolean) =>
        verified ? (
          <Badge status="success" text="staging 已验证" />
        ) : (
          <Badge status="warning" text="未过 staging" />
        ),
    },
    {
      title: '状态',
      dataIndex: 'status',
      key: 'status',
      width: 105,
      render: (status: string) => {
        const meta = resolveStatusMeta(status);
        return <Tag color={meta.color}>{meta.label}</Tag>;
      },
    },
    {
      title: '提审人 / 时间',
      key: 'requested',
      render: (_, r) => (
        <Space orientation="vertical" size={2}>
          <Typography.Text>{r.requested_by || '—'}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {formatShortTime(r.requested_at)}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: '操作',
      key: 'actions',
      width: 110,
      render: (_, r) => (
        <Button
          size="small"
          type={r.status === 'pending_review' ? 'primary' : 'default'}
          data-testid={`review-detail-${r.id}`}
          onClick={() => onInspect(r)}
        >
          审核详情
        </Button>
      ),
    },
  ];
}

const AUDIT_COLUMNS: ColumnsType<ReleaseAuditEvent> = [
  {
    title: '时间',
    dataIndex: 'created_at',
    key: 'created_at',
    width: 175,
    render: (ts: string) => <Typography.Text style={{ fontSize: 12 }}>{formatShortTime(ts)}</Typography.Text>,
  },
  {
    title: '治理动作',
    dataIndex: 'action',
    key: 'action',
    width: 110,
    render: (action: string) => {
      const meta = resolveAuditActionMeta(action);
      return <Tag color={meta.color}>{meta.label}</Tag>;
    },
  },
  {
    title: '业务包 / 版本 / 环境',
    key: 'target',
    render: (_, e) => (
      <Space size={6} wrap>
        <Typography.Text strong>{e.pack_id}</Typography.Text>
        {e.version && <Tag color="blue">v{e.version}</Tag>}
        {e.env_id && <Tag color={e.env_id === 'prod' ? 'green' : 'purple'}>{e.env_id}</Tag>}
      </Space>
    ),
  },
  { title: '操作人', dataIndex: 'actor', key: 'actor', width: 170 },
  {
    title: '风险',
    dataIndex: 'risk_level',
    key: 'risk_level',
    width: 90,
    render: (lvl?: string) => (lvl ? <Tag color={resolveRiskMeta(lvl).color}>{resolveRiskMeta(lvl).label}</Tag> : '—'),
  },
  {
    title: '详情摘要',
    dataIndex: 'detail',
    key: 'detail',
    render: (detail?: Record<string, unknown>) =>
      detail && Object.keys(detail).length > 0 ? (
        <Typography.Text code style={{ fontSize: 12 }}>
          {JSON.stringify(detail)}
        </Typography.Text>
      ) : (
        '—'
      ),
  },
];

export function ReleaseApprovalPage({ client, onReleasesChanged }: ReleaseApprovalPageProps) {
  const [activeTab, setActiveTab] = useState<QueueTabKey>('pending_review');
  const [requests, setRequests] = useState<ReleaseRequestItem[]>([]);
  const [audits, setAudits] = useState<ReleaseAuditEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [auditLoading, setAuditLoading] = useState(false);
  const [banner, setBanner] = useState<{ type: 'success' | 'error'; text: string } | null>(null);
  const [selectedReq, setSelectedReq] = useState<ReleaseRequestItem | null>(null);

  const loadRequests = useCallback(async () => {
    setLoading(true);
    try {
      const items = await client.listReleaseRequests();
      setRequests(items);
    } catch (err) {
      setBanner({ type: 'error', text: formatReleaseGovernanceError(err, '加载发布审核队列失败') });
    } finally {
      setLoading(false);
    }
  }, [client]);

  const loadAudits = useCallback(async () => {
    setAuditLoading(true);
    try {
      setAudits(await client.listReleaseAudit());
    } catch (err) {
      setBanner({ type: 'error', text: formatReleaseGovernanceError(err, '加载发布审计流水失败') });
    } finally {
      setAuditLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void loadRequests();
  }, [loadRequests]);

  useEffect(() => {
    if (activeTab === 'audit') void loadAudits();
  }, [activeTab, loadAudits]);

  const pendingCount = useMemo(
    () => requests.filter((r) => r.status === 'pending_review').length,
    [requests],
  );

  const filteredRequests = useMemo(() => {
    if (activeTab === 'pending_review') return requests.filter((r) => r.status === 'pending_review');
    if (activeTab === 'approved') return requests.filter((r) => r.status === 'active' || r.status === 'approved');
    if (activeTab === 'rejected') return requests.filter((r) => r.status === 'rejected');
    return requests;
  }, [requests, activeTab]);

  const columns = useMemo(() => buildRequestColumns(setSelectedReq), []);

  const handleRefresh = async () => {
    await loadRequests();
    if (activeTab === 'audit') await loadAudits();
    onReleasesChanged?.();
  };

  return (
    <Card
      title="发布审核与治理"
      extra={
        <Button onClick={() => void handleRefresh()} loading={loading || auditLoading}>
          刷新
        </Button>
      }
    >
      <Space orientation="vertical" size={14} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          title="生产发布双人复核（SoD）与 Pre-Flight 高危 Diff 治理"
          description="生产环境（prod）发布单须由非提交人审批；点击「审核详情」默认展开高危语义变更清单、staging 同指纹验证状态与不可变发布说明。"
        />
        {banner && (
          <Alert
            type={banner.type}
            showIcon
            closable
            title={banner.text}
            onClose={() => setBanner(null)}
          />
        )}

        <Tabs
          activeKey={activeTab}
          onChange={(k) => setActiveTab(k as QueueTabKey)}
          items={[
            {
              key: 'pending_review',
              label: (
                <Space size={6}>
                  <span>待审核</span>
                  <Badge count={pendingCount} size="small" />
                </Space>
              ),
            },
            { key: 'approved', label: '已生效' },
            { key: 'rejected', label: '已驳回' },
            { key: 'all', label: `全部 (${requests.length})` },
            { key: 'audit', label: '发布审计流水' },
          ]}
        />

        {activeTab === 'audit' ? (
          <Table<ReleaseAuditEvent>
            rowKey="event_id"
            size="small"
            loading={auditLoading}
            columns={AUDIT_COLUMNS}
            dataSource={audits}
            pagination={{ pageSize: 15 }}
            locale={{ emptyText: <Empty description="暂无发布审计流水记录" /> }}
          />
        ) : (
          <Table<ReleaseRequestItem>
            rowKey="id"
            size="small"
            loading={loading}
            columns={columns}
            dataSource={filteredRequests}
            pagination={{ pageSize: 15 }}
            locale={{ emptyText: <Empty description="当前筛选条件下暂无发布单" /> }}
          />
        )}
      </Space>

      <ReleaseReviewDrawer
        open={Boolean(selectedReq)}
        request={selectedReq}
        client={client}
        onClose={() => setSelectedReq(null)}
        onReviewed={async (msg) => {
          setBanner({ type: 'success', text: msg });
          await loadRequests();
          if (activeTab === 'audit') await loadAudits();
          onReleasesChanged?.();
        }}
      />
    </Card>
  );
}
