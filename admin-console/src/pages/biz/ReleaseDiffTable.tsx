import { Alert, Empty, Space, Table, Tag, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { DiffChange, RiskLevel } from '../../api/bizRuntimeTypes';
import { computeDiffStats, resolveRiskMeta } from './releaseGovernanceUtils';

export interface ReleaseDiffTableProps {
  changes: DiffChange[];
  highestRisk?: RiskLevel | string;
  highRiskCount?: number;
  breakingCount?: number;
  fromVersion?: string;
  toVersion?: string;
  loading?: boolean;
  compact?: boolean;
}

const ACTION_COLOR: Record<DiffChange['action'], string> = {
  added: 'green',
  modified: 'orange',
  removed: 'red',
};

const COLUMNS: ColumnsType<DiffChange> = [
  {
    title: '风险等级',
    dataIndex: 'risk_level',
    key: 'risk_level',
    width: 96,
    render: (level: string | undefined, row) => {
      const effective = row.breaking ? 'high' : level || 'low';
      const meta = resolveRiskMeta(effective);
      return <Tag color={meta.color}>{meta.label}</Tag>;
    },
  },
  {
    title: '兼容性',
    dataIndex: 'breaking',
    key: 'breaking',
    width: 105,
    render: (b: boolean) => (b ? <Tag color="error">破坏性变更</Tag> : <Tag color="success">兼容</Tag>),
  },
  {
    title: '类型',
    dataIndex: 'kind',
    key: 'kind',
    width: 96,
    render: (k: string) => <Tag>{k}</Tag>,
  },
  {
    title: '对象 ID',
    dataIndex: 'id',
    key: 'id',
    render: (v: string) => <Typography.Text code>{v}</Typography.Text>,
  },
  {
    title: '变更动作',
    dataIndex: 'action',
    key: 'action',
    width: 90,
    render: (a: DiffChange['action']) => <Tag color={ACTION_COLOR[a] ?? 'default'}>{a}</Tag>,
  },
  {
    title: '变更说明',
    dataIndex: 'reason',
    key: 'reason',
  },
];

export function ReleaseDiffTable({
  changes,
  highestRisk,
  highRiskCount,
  breakingCount,
  fromVersion,
  toVersion,
  loading = false,
  compact = false,
}: ReleaseDiffTableProps) {
  const safeChanges = changes ?? [];
  const stats = computeDiffStats(safeChanges, highRiskCount, breakingCount, highestRisk);
  const rangeLabel = fromVersion && toVersion ? `（${fromVersion} → ${toVersion}）` : '';

  return (
    <Space orientation="vertical" size={10} style={{ width: '100%' }} data-testid="release-diff-table">
      {!loading && stats.highRiskCount > 0 && (
        <Alert
          type={stats.breakingCount > 0 ? 'error' : 'warning'}
          showIcon
          title={`Pre-Flight 高危变更预警${rangeLabel}：发现 ${stats.highRiskCount} 项高危风险变更（含 ${stats.breakingCount} 项破坏性变更）`}
          description="请重点复核新增写操作、放宽权限、规则修改与破坏性变更，确认业务影响后再放行。"
        />
      )}
      {!loading && stats.highRiskCount === 0 && safeChanges.length > 0 && (
        <Alert
          type="info"
          showIcon
          title={`Pre-Flight 结构对比${rangeLabel}：共 ${safeChanges.length} 项变更，无高危或破坏性风险`}
        />
      )}
      {!loading && safeChanges.length === 0 && (
        <Alert
          type="success"
          showIcon
          title={`Pre-Flight 结构对比${rangeLabel}：未检测到结构差异（首次发布或版本结构一致）`}
        />
      )}

      <Table<DiffChange>
        rowKey={(r, idx) => `${r.kind}:${r.id}:${r.action}:${idx ?? 0}`}
        size="small"
        loading={loading}
        columns={COLUMNS}
        dataSource={safeChanges}
        pagination={false}
        scroll={compact ? { y: 220 } : undefined}
        locale={{ emptyText: <Empty description="两个版本间无结构变更" /> }}
      />
    </Space>
  );
}
