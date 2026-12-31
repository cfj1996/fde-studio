import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Button,
  Card,
  Col,
  ConfigProvider,
  Form,
  InputNumber,
  Row,
  Space,
  Statistic,
  Table,
  Tabs,
  Tag,
} from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { createHubBillingClient } from '../../api/billingClient';
import {
  formatCNYFromMicros,
  MICROS_PER_CNY,
  type BillingOverviewResponse,
  type CreditGrant,
  type LedgerEntry,
} from '../../api/billingTypes';
import { PackagesOrderPanel } from './PackagesOrderPanel';
import { UsageAnalyticsPanel } from './UsageAnalyticsPanel';

export interface BillingCenterPageProps {
  accessToken: string | null;
  mode: 'live' | 'demo';
  baseUrl?: string;
}

export function BillingCenterPage({ accessToken, mode, baseUrl }: BillingCenterPageProps) {
  const client = useMemo(
    () => createHubBillingClient({ baseUrl, accessToken, mode }),
    [baseUrl, accessToken, mode],
  );
  const [overview, setOverview] = useState<BillingOverviewResponse | null>(null);
  const [ledger, setLedger] = useState<LedgerEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [banner, setBanner] = useState<{ type: 'success' | 'error'; text: string } | null>(null);
  const [ctrlForm] = Form.useForm();

  const loadOverview = useCallback(async () => {
    setLoading(true);
    try {
      const [ov, led] = await Promise.all([client.getOverview(), client.listLedger(100)]);
      setOverview(ov);
      setLedger(led);
      ctrlForm.setFieldsValue({
        daily_alert_cny: (ov.summary.daily_alert_micros || 0) / MICROS_PER_CNY,
        actor_daily_limit_cny: (ov.summary.actor_daily_limit_micros || 0) / MICROS_PER_CNY,
      });
    } catch (err) {
      setBanner({ type: 'error', text: err instanceof Error ? err.message : '加载账单总览失败' });
    } finally {
      setLoading(false);
    }
  }, [client, ctrlForm]);

  useEffect(() => {
    void loadOverview();
  }, [loadOverview]);

  async function saveControls() {
    const vals = await ctrlForm.validateFields();
    try {
      await client.updateControls({
        daily_alert_micros: Math.round((vals.daily_alert_cny || 0) * MICROS_PER_CNY),
        actor_daily_limit_micros: Math.round((vals.actor_daily_limit_cny || 0) * MICROS_PER_CNY),
      });
      setBanner({ type: 'success', text: '企业内部消耗预警与单人日限额已保存' });
      await loadOverview();
    } catch (err) {
      setBanner({ type: 'error', text: err instanceof Error ? err.message : '保存内控限额失败' });
    }
  }

  const sum = overview?.summary;

  return (
    <ConfigProvider locale={zhCN}>
      <Space orientation="vertical" size={16} style={{ width: '100%' }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
          <div>
            <h2 style={{ margin: 0 }}>账单与额度中心</h2>
            <div style={{ color: '#64748b', fontSize: 13 }}>
              统一 CNY 余额、赠金到期提醒、多维用量统计与对公充值申请（平台财务 SSOT 实时核销）
            </div>
          </div>
          <Button onClick={() => void loadOverview()} loading={loading}>刷新余额</Button>
        </div>

        {banner && (
          <Alert
            type={banner.type}
            showIcon
            closable
            title={banner.text}
            onClose={() => setBanner(null)}
          />
        )}

        {overview?.key_mode === 'byo_key' && (
          <Alert
            type="info"
            showIcon
            title="当前企业为自备密钥 (BYO Key) 模式"
            description="所有 AI 调用直连您自有供应商密钥，平台不扣减 CNY 余额，仅保留企业用量审计明细。"
          />
        )}

        {(sum?.expiring_soon_micros ?? 0) > 0 && (
          <Alert
            type="warning"
            showIcon
            title={`您有 ${formatCNYFromMicros(sum!.expiring_soon_micros)} 赠金将在 7 天内到期`}
            description="系统扣费时将优先消耗最快到期的赠金池，确保体验金不被浪费。"
          />
        )}

        <Tabs
          defaultActiveKey="overview"
          destroyOnHidden
          items={[
            {
              key: 'overview',
              label: '余额总览与内控',
              children: (
                <Space orientation="vertical" size={16} style={{ width: '100%' }}>
                  <Row gutter={16}>
                    <Col span={6}>
                      <Card size="small">
                        <Statistic title="总可用余额 (CNY)" value={formatCNYFromMicros(sum?.total_available_micros ?? 0)} />
                      </Card>
                    </Col>
                    <Col span={6}>
                      <Card size="small">
                        <Statistic title="购买本金（可开票）" value={formatCNYFromMicros(sum?.purchased_micros ?? 0)} />
                      </Card>
                    </Col>
                    <Col span={6}>
                      <Card size="small">
                        <Statistic title="赠金 / 体验金（不可开票）" value={formatCNYFromMicros(sum?.gift_micros ?? 0)} />
                      </Card>
                    </Col>
                    <Col span={6}>
                      <Card size="small">
                        <Statistic
                          title="临时授信额度 / 欠费"
                          value={`${formatCNYFromMicros(sum?.credit_limit_micros ?? 0)} / ${formatCNYFromMicros(sum?.overdraft_micros ?? 0)}`}
                        />
                      </Card>
                    </Col>
                  </Row>

                  <Card size="small" title="有效额度池明细（扣款顺序：临期赠金 → 长期赠金 → 实充本金）">
                    <Table<CreditGrant>
                      rowKey="id"
                      size="small"
                      pagination={false}
                      dataSource={sum?.active_grants ?? []}
                      columns={[
                        { title: '来源', dataIndex: 'source', render: (v: string) => <Tag color={v.includes('gift') || v.includes('bonus') ? 'gold' : 'green'}>{v}</Tag> },
                        { title: '剩余额度', dataIndex: 'remaining_micros', render: (v: number) => <strong>{formatCNYFromMicros(v)}</strong> },
                        { title: '初始额度', dataIndex: 'initial_micros', render: (v: number) => formatCNYFromMicros(v) },
                        { title: '开票属性', dataIndex: 'invoiceable', render: (v: boolean) => <Tag color={v ? 'blue' : 'default'}>{v ? '可开票本金' : '不可开票赠金'}</Tag> },
                        { title: '到期时间', dataIndex: 'expires_at', render: (v?: string) => (v ? v.slice(0, 10) : '永不过期') },
                        { title: '说明', dataIndex: 'note' },
                      ]}
                    />
                  </Card>

                  <Card size="small" title="企业内控限额设置（仅限本企业管理员配置）">
                    <Form form={ctrlForm} layout="inline" onFinish={() => void saveControls()}>
                      <Form.Item name="daily_alert_cny" label="企业日消耗预警阈值 (¥)">
                        <InputNumber min={0} step={10} />
                      </Form.Item>
                      <Form.Item name="actor_daily_limit_cny" label="单员工日消耗上限 (¥, 0为不限)">
                        <InputNumber min={0} step={5} />
                      </Form.Item>
                      <Form.Item>
                        <Button type="primary" htmlType="submit" data-testid="save-billing-controls">保存内控设置</Button>
                      </Form.Item>
                    </Form>
                  </Card>
                </Space>
              ),
            },
            {
              key: 'usage',
              label: '用量分析',
              children: <UsageAnalyticsPanel client={client} onError={(msg) => setBanner({ type: 'error', text: msg })} />,
            },
            {
              key: 'packages',
              label: '套餐与对公充值',
              children: (
                <PackagesOrderPanel
                  client={client}
                  onSuccess={(msg) => setBanner({ type: 'success', text: msg })}
                  onError={(msg) => setBanner({ type: 'error', text: msg })}
                />
              ),
            },
            {
              key: 'ledger',
              label: '资金流水',
              children: (
                <Card size="small" title="资金变动流水（只追加不可篡改）">
                  <Table<LedgerEntry>
                    rowKey="id"
                    size="small"
                    dataSource={ledger}
                    pagination={{ pageSize: 12 }}
                    columns={[
                      { title: '类型', dataIndex: 'entry_type', render: (v: string) => <Tag>{v}</Tag> },
                      {
                        title: '金额变动',
                        dataIndex: 'delta_micros',
                        render: (v: number) => (
                          <span style={{ color: v >= 0 ? '#059669' : '#dc2626', fontWeight: 600 }}>
                            {v >= 0 ? '+' : ''}{formatCNYFromMicros(v, 4)}
                          </span>
                        ),
                      },
                      { title: '变动后余额', dataIndex: 'balance_after_micros', render: (v: number) => formatCNYFromMicros(v, 4) },
                      { title: '操作人', dataIndex: 'actor' },
                      { title: '说明', dataIndex: 'reason' },
                    ]}
                  />
                </Card>
              ),
            },
          ]}
        />
      </Space>
    </ConfigProvider>
  );
}
