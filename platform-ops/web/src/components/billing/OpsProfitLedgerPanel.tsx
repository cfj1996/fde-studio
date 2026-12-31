import { useCallback, useEffect, useState } from 'react';
import {
  Button,
  Card,
  Col,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Row,
  Select,
  Space,
  Statistic,
  Table,
  Tag,
} from 'antd';
import type { OpsBillingApi } from '../../api/billingClient';
import {
  cnyToMicros,
  formatCNYFromMicros,
  type LedgerEntry,
  type OpsProfitSummaryResponse,
  type OpsTenantProfitRow,
} from '../../types/billing';
import type { VendorRole } from '../../types/platform';

interface Props {
  api: OpsBillingApi;
  role: VendorRole;
  onNotify: (kind: 'info' | 'error', text: string) => void;
}

export function OpsProfitLedgerPanel({ api, role, onNotify }: Props) {
  const [summary, setSummary] = useState<OpsProfitSummaryResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [grantTarget, setGrantTarget] = useState<OpsTenantProfitRow | null>(null);
  const [adjustTarget, setAdjustTarget] = useState<OpsTenantProfitRow | null>(null);
  const [accountTarget, setAccountTarget] = useState<OpsTenantProfitRow | null>(null);
  const [ledgerTarget, setLedgerTarget] = useState<OpsTenantProfitRow | null>(null);
  const [ledgerEntries, setLedgerEntries] = useState<LedgerEntry[]>([]);

  const [grantForm] = Form.useForm();
  const [adjustForm] = Form.useForm();
  const [accountForm] = Form.useForm();

  const canFinance = role === 'vendor_super_admin' || role === 'vendor_billing';

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setSummary(await api.getProfitSummary(30));
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '加载 CNY 账本失败');
    } finally {
      setLoading(false);
    }
  }, [api, onNotify]);

  useEffect(() => {
    void load();
  }, [load]);

  async function openLedger(row: OpsTenantProfitRow) {
    setLedgerTarget(row);
    try {
      const res = await api.getTenantLedger(row.tenant_id, 100);
      setLedgerEntries(res.entries ?? []);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '加载流水失败');
    }
  }

  async function submitGrant() {
    if (!grantTarget) return;
    const vals = await grantForm.validateFields();
    try {
      await api.grantTenant(grantTarget.tenant_id, cnyToMicros(vals.amount_cny), vals.valid_days ?? 30, vals.reason);
      onNotify('info', `已向 ${grantTarget.tenant_name} 赠送 ¥${vals.amount_cny}`);
      setGrantTarget(null);
      grantForm.resetFields();
      await load();
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '赠送失败');
    }
  }

  async function submitAdjust() {
    if (!adjustTarget) return;
    const vals = await adjustForm.validateFields();
    try {
      await api.adjustTenant(adjustTarget.tenant_id, vals.entry_type, cnyToMicros(vals.delta_cny), vals.reason, vals.ref_ledger_id);
      onNotify('info', `已完成 ${adjustTarget.tenant_name} 调账冲正`);
      setAdjustTarget(null);
      adjustForm.resetFields();
      await load();
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '调账失败');
    }
  }

  async function submitAccount() {
    if (!accountTarget) return;
    const vals = await accountForm.validateFields();
    try {
      await api.updateAccount(accountTarget.tenant_id, {
        billing_mode: vals.billing_mode,
        credit_limit_micros: cnyToMicros(vals.credit_limit_cny ?? 0),
        credit_expires_at: vals.credit_expires_at?.trim() || undefined,
      });
      onNotify('info', `已更新 ${accountTarget.tenant_name} 计费模式与授信额度`);
      setAccountTarget(null);
      await load();
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '更新账户设置失败');
    }
  }

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      <Row gutter={16}>
        <Col span={6}>
          <Card size="small">
            <Statistic title="30日平台采购成本" value={formatCNYFromMicros(summary?.total_cost_cny_micros ?? 0)} />
          </Card>
        </Col>
        <Col span={6}>
          <Card size="small">
            <Statistic title="30日客户零售消耗" value={formatCNYFromMicros(summary?.total_revenue_micros ?? 0)} />
          </Card>
        </Col>
        <Col span={6}>
          <Card size="small">
            <Statistic
              title="30日平台毛利"
              value={formatCNYFromMicros(summary?.total_profit_micros ?? 0)}
              styles={{ content: { color: (summary?.total_profit_micros ?? 0) >= 0 ? '#059669' : '#dc2626' } }}
            />
          </Card>
        </Col>
        <Col span={6}>
          <Card size="small">
            <Statistic title="租户总可用余额" value={formatCNYFromMicros(summary?.total_balance_micros ?? 0)} />
          </Card>
        </Col>
      </Row>

      <Card
        size="small"
        title="租户 CNY 余额、赠金池与 30 日毛利账本"
        extra={<Button size="small" onClick={() => void load()} loading={loading}>刷新</Button>}
      >
        <Table<OpsTenantProfitRow>
          rowKey="tenant_id"
          size="small"
          loading={loading}
          dataSource={summary?.tenants ?? []}
          pagination={{ pageSize: 10 }}
          columns={[
            {
              title: '租户',
              render: (_, r) => (
                <div>
                  <strong>{r.tenant_name}</strong>
                  <div style={{ fontSize: 11, color: '#64748b' }}>{r.tenant_id}</div>
                </div>
              ),
            },
            {
              title: '模式',
              render: (_, r) => (
                <Space size={4}>
                  <Tag color={r.billing_mode === 'commercial' ? 'blue' : 'purple'}>{r.billing_mode}</Tag>
                  {r.key_mode === 'byo_key' && <Tag color="gold">BYO 豁免</Tag>}
                </Space>
              ),
            },
            {
              title: '可用余额（本金 / 赠金）',
              render: (_, r) => (
                <div>
                  <strong>{formatCNYFromMicros(r.total_available_micros)}</strong>
                  <div style={{ fontSize: 11, color: '#64748b' }}>
                    本金 {formatCNYFromMicros(r.purchased_micros)} · 赠金 {formatCNYFromMicros(r.gift_micros)}
                  </div>
                </div>
              ),
            },
            {
              title: '授信 / 欠费',
              render: (_, r) => (
                <span>
                  {formatCNYFromMicros(r.credit_limit_micros)} / {formatCNYFromMicros(r.overdraft_micros)}
                </span>
              ),
            },
            {
              title: '30日 成本 / 收入 / 毛利',
              render: (_, r) => (
                <span>
                  {formatCNYFromMicros(r.cost_cny_micros)} / {formatCNYFromMicros(r.retail_revenue_micros)} /{' '}
                  <strong style={{ color: r.gross_profit_micros >= 0 ? '#059669' : '#dc2626' }}>
                    {formatCNYFromMicros(r.gross_profit_micros)}
                  </strong>
                </span>
              ),
            },
            {
              title: '操作',
              render: (_, r) => (
                <Space size={4}>
                  <Button size="small" data-testid={`grant-btn-${r.tenant_id}`} onClick={() => { setGrantTarget(r); grantForm.setFieldsValue({ amount_cny: 100, valid_days: 30, reason: '' }); }}>
                    赠送
                  </Button>
                  <Button size="small" disabled={!canFinance} onClick={() => { setAdjustTarget(r); adjustForm.setFieldsValue({ entry_type: 'adjustment', delta_cny: 10, reason: '' }); }}>
                    调账
                  </Button>
                  <Button size="small" onClick={() => { setAccountTarget(r); accountForm.setFieldsValue({ billing_mode: r.billing_mode, credit_limit_cny: r.credit_limit_micros / 1_000_000 }); }}>
                    授信
                  </Button>
                  <Button size="small" type="link" onClick={() => void openLedger(r)}>流水</Button>
                </Space>
              ),
            },
          ]}
        />
      </Card>

      <Modal title={`手动赠送体验金 · ${grantTarget?.tenant_name ?? ''}`} open={!!grantTarget} onOk={() => void submitGrant()} onCancel={() => setGrantTarget(null)}>
        <Form form={grantForm} layout="vertical">
          <Form.Item name="amount_cny" label="赠送金额（CNY ¥）" rules={[{ required: true }]}><InputNumber min={1} max={100000} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="valid_days" label="有效期（天，0 表示永不过期）"><InputNumber min={0} max={3650} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="reason" label="赠送原因（必填，写入审计）" rules={[{ required: true, message: '请填写赠送原因' }]}><Input placeholder="如：POC 试点专项扶持" /></Form.Item>
        </Form>
      </Modal>

      <Modal title={`财务调账 / 冲正 · ${adjustTarget?.tenant_name ?? ''}`} open={!!adjustTarget} onOk={() => void submitAdjust()} onCancel={() => setAdjustTarget(null)}>
        <Form form={adjustForm} layout="vertical">
          <Form.Item name="entry_type" label="流水类型" rules={[{ required: true }]}>
            <Select options={[{ value: 'adjustment', label: '调账 (adjustment)' }, { value: 'refund', label: '退款冲正 (refund)' }]} />
          </Form.Item>
          <Form.Item name="delta_cny" label="变动金额（正数加额，负数扣减，CNY ¥）" rules={[{ required: true }]}><InputNumber style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="ref_ledger_id" label="关联原流水 ID（可选）"><Input placeholder="led_..." /></Form.Item>
          <Form.Item name="reason" label="冲正说明（必填）" rules={[{ required: true }]}><Input /></Form.Item>
        </Form>
      </Modal>

      <Modal title={`授信额度与计费模式 · ${accountTarget?.tenant_name ?? ''}`} open={!!accountTarget} onOk={() => void submitAccount()} onCancel={() => setAccountTarget(null)}>
        <Form form={accountForm} layout="vertical">
          <Form.Item name="billing_mode" label="计费模式" rules={[{ required: true }]}>
            <Select options={[{ value: 'commercial', label: '商业计费 (commercial)' }, { value: 'internal', label: '内部免计费 (internal)' }, { value: 'test', label: '测试免计费 (test)' }]} />
          </Form.Item>
          <Form.Item name="credit_limit_cny" label="临时授信透支上限（CNY ¥）"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="credit_expires_at" label="授信截止时间（RFC3339，可选）"><Input placeholder="2026-12-31T23:59:59Z" /></Form.Item>
        </Form>
      </Modal>

      <Drawer title={`账本流水（Append-Only）· ${ledgerTarget?.tenant_name ?? ''}`} open={!!ledgerTarget} onClose={() => setLedgerTarget(null)} size="large">
        <Table<LedgerEntry>
          rowKey="id"
          size="small"
          dataSource={ledgerEntries}
          pagination={{ pageSize: 15 }}
          columns={[
            { title: '类型', dataIndex: 'entry_type', render: (v: string) => <Tag>{v}</Tag> },
            { title: '变动', dataIndex: 'delta_micros', render: (v: number) => <span style={{ color: v >= 0 ? '#059669' : '#dc2626' }}>{v >= 0 ? '+' : ''}{formatCNYFromMicros(v, 4)}</span> },
            { title: '余额快照', dataIndex: 'balance_after_micros', render: (v: number) => formatCNYFromMicros(v, 4) },
            { title: '操作人', dataIndex: 'actor' },
            { title: '原因', dataIndex: 'reason' },
          ]}
        />
      </Drawer>
    </Space>
  );
}
