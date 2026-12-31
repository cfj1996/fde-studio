import { useCallback, useEffect, useState } from 'react';
import { Alert, Button, Card, Col, Form, Input, Modal, Row, Space, Table, Tag } from 'antd';
import type { HubBillingClient } from '../../api/billingClient';
import {
  formatCNYFromFen,
  formatCNYFromMicros,
  type BillingOrder,
  type BillingPackage,
} from '../../api/billingTypes';

interface Props {
  client: HubBillingClient;
  onSuccess: (msg: string) => void;
  onError: (msg: string) => void;
}

const ORDER_STATUS: Record<string, { color: string; label: string }> = {
  pending_review: { color: 'orange', label: '待财务审核' },
  paid: { color: 'green', label: '已到账入账' },
  rejected: { color: 'red', label: '已驳回' },
  cancelled: { color: 'default', label: '已取消' },
};

export function PackagesOrderPanel({ client, onSuccess, onError }: Props) {
  const [packages, setPackages] = useState<BillingPackage[]>([]);
  const [orders, setOrders] = useState<BillingOrder[]>([]);
  const [loading, setLoading] = useState(false);
  const [selectedPkg, setSelectedPkg] = useState<BillingPackage | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [form] = Form.useForm();

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [pkgs, ords] = await Promise.all([client.listPackages(), client.listOrders()]);
      setPackages(pkgs);
      setOrders(ords);
    } catch (err) {
      onError(err instanceof Error ? err.message : '加载套餐与订单失败');
    } finally {
      setLoading(false);
    }
  }, [client, onError]);

  useEffect(() => {
    void load();
  }, [load]);

  async function submitOrder() {
    if (!selectedPkg) return;
    const vals = await form.validateFields();
    setSubmitting(true);
    try {
      const ord = await client.createOrder({
        package_id: selectedPkg.id,
        transfer_voucher: vals.transfer_voucher,
        transfer_note: vals.transfer_note || '',
        invoice_title: vals.invoice_title || '',
        idempotency_key: `hub-${selectedPkg.id}-${Date.now()}`,
      });
      onSuccess(`对公充值申请 ${ord.order_id} 已提交，等待平台财务核销到账`);
      setSelectedPkg(null);
      form.resetFields();
      await load();
    } catch (err) {
      onError(err instanceof Error ? err.message : '提交订单失败');
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      <Alert
        type="info"
        showIcon
        title="一期采用企业对公转账人工核销模式（免对接在线支付）"
        description="选择下方官方额度包并填写银行转账回单号或打款备注；平台财务在 FDE Ops 确认到账后，实充本金与配套赠金将自动原子入账。"
      />

      <Row gutter={16}>
        {packages.map((pkg) => (
          <Col span={8} key={pkg.id}>
            <Card
              title={pkg.title}
              extra={<Tag color="blue">{pkg.valid_days > 0 ? `${pkg.valid_days}天有效` : '本金永不过期'}</Tag>}
              actions={[
                <Button
                  key="buy"
                  type="primary"
                  data-testid={`order-pkg-${pkg.code}`}
                  onClick={() => {
                    setSelectedPkg(pkg);
                    form.resetFields();
                  }}
                >
                  提交对公充值申请
                </Button>,
              ]}
            >
              <div style={{ fontSize: 26, fontWeight: 700, marginBottom: 8 }}>{formatCNYFromFen(pkg.price_fen)}</div>
              <div style={{ color: '#475569', marginBottom: 8 }}>{pkg.description}</div>
              <Space size={6} wrap>
                <Tag color="green">实充本金 {formatCNYFromMicros(pkg.grant_micros)}</Tag>
                {pkg.bonus_micros > 0 && <Tag color="gold">赠金 +{formatCNYFromMicros(pkg.bonus_micros)}</Tag>}
              </Space>
            </Card>
          </Col>
        ))}
      </Row>

      <Card size="small" title="我的对公充值订单" extra={<Button size="small" onClick={() => void load()} loading={loading}>刷新</Button>}>
        <Table<BillingOrder>
          rowKey="order_id"
          size="small"
          loading={loading}
          dataSource={orders}
          pagination={{ pageSize: 8 }}
          columns={[
            { title: '订单号', dataIndex: 'order_id' },
            { title: '选购套餐', dataIndex: 'package_title' },
            { title: '应付金额', dataIndex: 'amount_fen', render: (v: number) => <strong>{formatCNYFromFen(v)}</strong> },
            { title: '入账本金 + 赠金', render: (_, o) => `${formatCNYFromMicros(o.grant_micros)} + ${formatCNYFromMicros(o.bonus_micros)}` },
            { title: '转账回单 / 抬头', render: (_, o) => `${o.transfer_voucher || '—'} ${o.invoice_title ? `(${o.invoice_title})` : ''}` },
            {
              title: '状态',
              dataIndex: 'status',
              render: (s: string) => {
                const info = ORDER_STATUS[s] ?? { color: 'default', label: s };
                return <Tag color={info.color}>{info.label}</Tag>;
              },
            },
            { title: '备注 / 驳回原因', render: (_, o) => o.reject_reason || o.transfer_note || '—' },
          ]}
        />
      </Card>

      <Modal
        title={`提交对公充值申请 · ${selectedPkg?.title ?? ''} (${selectedPkg ? formatCNYFromFen(selectedPkg.price_fen) : ''})`}
        open={!!selectedPkg}
        confirmLoading={submitting}
        okText="提交订单"
        cancelText="取消"
        onOk={() => void submitOrder()}
        onCancel={() => setSelectedPkg(null)}
      >
        <Form form={form} layout="vertical">
          <Form.Item name="transfer_voucher" label="银行转账回单号 / 流水号" rules={[{ required: true, message: '请填写银行回单号或打款凭证' }]}>
            <Input placeholder="例如：CMB-20260401-889912" />
          </Form.Item>
          <Form.Item name="invoice_title" label="企业开票抬头（可选，仅购买本金可开票）">
            <Input placeholder="例如：XX科技有限公司" />
          </Form.Item>
          <Form.Item name="transfer_note" label="对公打款备注（可选）">
            <Input.TextArea rows={2} placeholder="可填写打款账户后四位或联系人" />
          </Form.Item>
        </Form>
      </Modal>
    </Space>
  );
}
