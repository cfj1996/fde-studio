import { useCallback, useEffect, useState } from 'react';
import { Button, Card, Form, Input, InputNumber, Modal, Select, Space, Switch, Table, Tag } from 'antd';
import type { OpsBillingApi } from '../../api/billingClient';
import {
  cnyToMicros,
  formatCNYFromFen,
  formatCNYFromMicros,
  type BillingPackage,
  type RetailPricingRule,
} from '../../types/billing';
import type { VendorRole } from '../../types/platform';

interface Props {
  api: OpsBillingApi;
  role: VendorRole;
  onNotify: (kind: 'info' | 'error', text: string) => void;
}

export function OpsPricingPackagesPanel({ api, role, onNotify }: Props) {
  const [rules, setRules] = useState<RetailPricingRule[]>([]);
  const [packages, setPackages] = useState<BillingPackage[]>([]);
  const [loading, setLoading] = useState(false);
  const [editRule, setEditRule] = useState<RetailPricingRule | null>(null);
  const [editPkg, setEditPkg] = useState<Partial<BillingPackage> | null>(null);
  const [ruleForm] = Form.useForm();
  const [pkgForm] = Form.useForm();

  const canEdit = role === 'vendor_super_admin' || role === 'vendor_billing';

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [r, p] = await Promise.all([api.listRetailPricing(), api.listPackages()]);
      setRules(r);
      setPackages(p);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '加载定价与套餐失败');
    } finally {
      setLoading(false);
    }
  }, [api, onNotify]);

  useEffect(() => {
    void load();
  }, [load]);

  async function saveRule() {
    const vals = await ruleForm.validateFields();
    try {
      await api.upsertRetailPricing({
        scene_code: vals.scene_code,
        title: vals.title,
        billing_unit: 'token',
        input_micros_per_1m: cnyToMicros(vals.input_cny_per_1m),
        output_micros_per_1m: cnyToMicros(vals.output_cny_per_1m),
        markup_bps: Math.round((vals.markup_ratio ?? 1.3) * 10000),
        enabled: vals.enabled,
      });
      onNotify('info', `已保存场景定价 ${vals.scene_code}`);
      setEditRule(null);
      await load();
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '保存场景定价失败');
    }
  }

  async function savePkg() {
    const vals = await pkgForm.validateFields();
    try {
      await api.upsertPackage({
        id: editPkg?.id,
        code: vals.code,
        title: vals.title,
        description: vals.description || '',
        price_fen: Math.round((vals.price_cny ?? 0) * 100),
        grant_micros: cnyToMicros(vals.grant_cny),
        bonus_micros: cnyToMicros(vals.bonus_cny ?? 0),
        valid_days: vals.valid_days ?? 0,
        status: vals.status || 'active',
        sort_order: vals.sort_order ?? 100,
      });
      onNotify('info', `已保存套餐 ${vals.title}`);
      setEditPkg(null);
      await load();
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '保存套餐失败');
    }
  }

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      <Card size="small" title="场景 CNY 零售定价规则（客户仅见统一场景价，不暴露底层模型成本）">
        <Table<RetailPricingRule>
          rowKey="scene_code"
          size="small"
          loading={loading}
          pagination={false}
          dataSource={rules}
          columns={[
            { title: '场景编码', dataIndex: 'scene_code' },
            { title: '场景名称', dataIndex: 'title' },
            { title: '输入单价 / 1M Token', dataIndex: 'input_micros_per_1m', render: (v: number) => formatCNYFromMicros(v) },
            { title: '输出单价 / 1M Token', dataIndex: 'output_micros_per_1m', render: (v: number) => formatCNYFromMicros(v) },
            { title: '兜底加价倍率', dataIndex: 'markup_bps', render: (v: number) => `${(v / 10000).toFixed(2)}x` },
            { title: '状态', dataIndex: 'enabled', render: (v: boolean) => <Tag color={v ? 'green' : 'default'}>{v ? '启用' : '停用'}</Tag> },
            {
              title: '操作',
              render: (_, r) => (
                <Button
                  size="small"
                  disabled={!canEdit}
                  onClick={() => {
                    setEditRule(r);
                    ruleForm.setFieldsValue({
                      scene_code: r.scene_code,
                      title: r.title,
                      input_cny_per_1m: r.input_micros_per_1m / 1_000_000,
                      output_cny_per_1m: r.output_micros_per_1m / 1_000_000,
                      markup_ratio: r.markup_bps / 10000,
                      enabled: r.enabled,
                    });
                  }}
                >
                  调价
                </Button>
              ),
            },
          ]}
        />
      </Card>

      <Card
        size="small"
        title="官方充值套餐 SKU 目录（对公转账选单）"
        extra={
          <Button
            type="primary"
            size="small"
            disabled={!canEdit}
            onClick={() => {
              setEditPkg({});
              pkgForm.setFieldsValue({ code: '', title: '', description: '', price_cny: 199, grant_cny: 199, bonus_cny: 20, valid_days: 0, status: 'active', sort_order: 50 });
            }}
          >
            新增套餐
          </Button>
        }
      >
        <Table<BillingPackage>
          rowKey="id"
          size="small"
          loading={loading}
          pagination={false}
          dataSource={packages}
          columns={[
            { title: 'SKU 编码', dataIndex: 'code' },
            { title: '名称', dataIndex: 'title' },
            { title: '售价', dataIndex: 'price_fen', render: (v: number) => <strong>{formatCNYFromFen(v)}</strong> },
            { title: '实充本金', dataIndex: 'grant_micros', render: (v: number) => formatCNYFromMicros(v) },
            { title: '配套赠金', dataIndex: 'bonus_micros', render: (v: number) => formatCNYFromMicros(v) },
            { title: '有效期', dataIndex: 'valid_days', render: (v: number) => (v > 0 ? `${v} 天` : '永不过期') },
            { title: '状态', dataIndex: 'status', render: (v: string) => <Tag color={v === 'active' ? 'green' : 'default'}>{v}</Tag> },
            {
              title: '操作',
              render: (_, p) => (
                <Button
                  size="small"
                  disabled={!canEdit}
                  onClick={() => {
                    setEditPkg(p);
                    pkgForm.setFieldsValue({
                      code: p.code,
                      title: p.title,
                      description: p.description,
                      price_cny: p.price_fen / 100,
                      grant_cny: p.grant_micros / 1_000_000,
                      bonus_cny: p.bonus_micros / 1_000_000,
                      valid_days: p.valid_days,
                      status: p.status,
                      sort_order: p.sort_order,
                    });
                  }}
                >
                  编辑
                </Button>
              ),
            },
          ]}
        />
      </Card>

      <Modal title={`调整场景零售定价 · ${editRule?.scene_code ?? ''}`} open={!!editRule} onOk={() => void saveRule()} onCancel={() => setEditRule(null)}>
        <Form form={ruleForm} layout="vertical">
          <Form.Item name="scene_code" label="场景编码" rules={[{ required: true }]}><Input disabled /></Form.Item>
          <Form.Item name="title" label="展示名称" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="input_cny_per_1m" label="输入零售价（CNY ¥ / 1M Token）" rules={[{ required: true }]}><InputNumber min={0} step={0.5} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="output_cny_per_1m" label="输出零售价（CNY ¥ / 1M Token）" rules={[{ required: true }]}><InputNumber min={0} step={0.5} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="markup_ratio" label="兜底加价倍率（如 1.30）"><InputNumber min={1} max={10} step={0.05} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="enabled" label="启用" valuePropName="checked"><Switch /></Form.Item>
        </Form>
      </Modal>

      <Modal title={editPkg?.id ? '编辑套餐 SKU' : '新增套餐 SKU'} open={!!editPkg} onOk={() => void savePkg()} onCancel={() => setEditPkg(null)}>
        <Form form={pkgForm} layout="vertical">
          <Form.Item name="code" label="SKU 编码" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="title" label="套餐标题" rules={[{ required: true }]}><Input /></Form.Item>
          <Form.Item name="description" label="描述"><Input /></Form.Item>
          <Form.Item name="price_cny" label="售价（CNY ¥）" rules={[{ required: true }]}><InputNumber min={1} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="grant_cny" label="实充本金（CNY ¥）" rules={[{ required: true }]}><InputNumber min={1} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="bonus_cny" label="附带赠金（CNY ¥）"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="valid_days" label="有效期（天，0 为永不过期）"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
          <Form.Item name="status" label="状态"><Select options={[{ value: 'active', label: '上架 (active)' }, { value: 'inactive', label: '下架 (inactive)' }]} /></Form.Item>
          <Form.Item name="sort_order" label="排序"><InputNumber min={0} style={{ width: '100%' }} /></Form.Item>
        </Form>
      </Modal>
    </Space>
  );
}
