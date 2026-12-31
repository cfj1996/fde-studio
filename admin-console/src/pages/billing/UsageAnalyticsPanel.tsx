import { useCallback, useEffect, useState } from 'react';
import { Button, Card, Select, Space, Statistic, Table, Tabs, Tag } from 'antd';
import type { HubBillingClient } from '../../api/billingClient';
import {
  formatCNYFromMicros,
  type CustomerUsageEvent,
  type DimensionUsageStat,
  type TenantUsageAnalytics,
} from '../../api/billingTypes';

interface Props {
  client: HubBillingClient;
  onError: (msg: string) => void;
}

function downloadUsageCSV(events: CustomerUsageEvent[]) {
  const header = ['时间', '请求ID', '业务场景', '操作人', '业务包', '客户端', '输入Token', '输出Token', '总Token', '消费金额(CNY)', '扣款池'];
  const rows = events.map((e) => [
    e.created_at,
    e.request_id,
    e.scene_code,
    e.actor_name || e.fde_user_id || '',
    e.pack_id || '',
    e.client_app || '',
    String(e.prompt_tokens),
    String(e.completion_tokens),
    String(e.total_tokens),
    (e.retail_cost_micros / 1_000_000).toFixed(6),
    e.grant_pool,
  ]);
  const csv = [header, ...rows].map((r) => r.map((v) => `"${v.replace(/"/g, '""')}"`).join(',')).join('\n');
  const blob = new Blob(['\uFEFF' + csv], { type: 'text/csv;charset=utf-8;' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = `fde-usage-${new Date().toISOString().slice(0, 10)}.csv`;
  a.click();
  URL.revokeObjectURL(url);
}

function renderDimTable(data: DimensionUsageStat[], dimTitle: string) {
  return (
    <Table<DimensionUsageStat>
      rowKey="key"
      size="small"
      pagination={{ pageSize: 8 }}
      dataSource={data}
      columns={[
        { title: dimTitle, dataIndex: 'label' },
        { title: '调用次数', dataIndex: 'requests', render: (v: number) => v.toLocaleString() },
        { title: '总 Token', dataIndex: 'total_tokens', render: (v: number) => v.toLocaleString() },
        { title: '场景零售消费 (CNY)', dataIndex: 'retail_cost_micros', render: (v: number) => <strong>{formatCNYFromMicros(v, 4)}</strong> },
      ]}
    />
  );
}

export function UsageAnalyticsPanel({ client, onError }: Props) {
  const [days, setDays] = useState(30);
  const [data, setData] = useState<TenantUsageAnalytics | null>(null);
  const [loading, setLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setData(await client.getUsage(days));
    } catch (err) {
      onError(err instanceof Error ? err.message : '加载用量明细失败');
    } finally {
      setLoading(false);
    }
  }, [client, days, onError]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      <Card
        size="small"
        title="多维度用量汇总"
        extra={
          <Space>
            <Select
              size="small"
              value={days}
              onChange={setDays}
              options={[
                { value: 7, label: '近 7 天' },
                { value: 30, label: '近 30 天' },
                { value: 90, label: '近 90 天' },
              ]}
            />
            <Button size="small" onClick={() => data && downloadUsageCSV(data.recent_events)} disabled={!data?.recent_events?.length}>
              导出 CSV
            </Button>
          </Space>
        }
      >
        <Space size={32} style={{ marginBottom: 16 }}>
          <Statistic title={`近 ${days} 天请求数`} value={data?.total_requests ?? 0} />
          <Statistic title={`近 ${days} 天总 Token`} value={data?.total_tokens ?? 0} />
          <Statistic title={`近 ${days} 天总消耗 (CNY)`} value={formatCNYFromMicros(data?.total_retail_micros ?? 0, 4)} />
        </Space>

        <Tabs
          size="small"
          items={[
            { key: 'day', label: '按日趋势', children: renderDimTable(data?.by_day ?? [], '日期') },
            { key: 'scene', label: '按业务场景', children: renderDimTable(data?.by_scene ?? [], '业务场景') },
            { key: 'actor', label: '按使用成员', children: renderDimTable(data?.by_actor ?? [], '成员') },
            { key: 'pack', label: '按业务包', children: renderDimTable(data?.by_pack ?? [], '业务包') },
          ]}
        />
      </Card>

      <Card size="small" title="最近调用消费明细（场景统一定价）">
        <Table<CustomerUsageEvent>
          rowKey="request_id"
          size="small"
          loading={loading}
          pagination={{ pageSize: 10 }}
          dataSource={data?.recent_events ?? []}
          columns={[
            { title: '业务场景', dataIndex: 'scene_code', render: (v: string) => <Tag color="blue">{v}</Tag> },
            { title: '成员', render: (_, e) => e.actor_name || e.fde_user_id || '系统' },
            { title: '业务包', dataIndex: 'pack_id', render: (v: string) => v || 'workbench' },
            { title: 'Token (入/出)', render: (_, e) => `${e.prompt_tokens.toLocaleString()} / ${e.completion_tokens.toLocaleString()}` },
            { title: '扣费 (CNY)', dataIndex: 'retail_cost_micros', render: (v: number) => formatCNYFromMicros(v, 4) },
            { title: '扣款池', dataIndex: 'grant_pool', render: (v: string) => <Tag color={v === 'gift' ? 'gold' : v === 'exempt' ? 'purple' : 'green'}>{v}</Tag> },
          ]}
        />
      </Card>
    </Space>
  );
}
