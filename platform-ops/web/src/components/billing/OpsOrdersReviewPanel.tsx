import { useCallback, useEffect, useState } from 'react';
import { Button, Card, Input, Modal, Popconfirm, Select, Space, Table, Tag } from 'antd';
import type { OpsBillingApi } from '../../api/billingClient';
import { formatCNYFromFen, formatCNYFromMicros, type BillingOrder } from '../../types/billing';
import type { VendorRole } from '../../types/platform';

interface Props {
  api: OpsBillingApi;
  role: VendorRole;
  onNotify: (kind: 'info' | 'error', text: string) => void;
}

const STATUS_TAG: Record<string, { color: string; label: string }> = {
  pending_review: { color: 'orange', label: '待财务审核' },
  paid: { color: 'green', label: '已到账入账' },
  rejected: { color: 'red', label: '已驳回' },
  cancelled: { color: 'default', label: '已取消' },
};

export function OpsOrdersReviewPanel({ api, role, onNotify }: Props) {
  const [orders, setOrders] = useState<BillingOrder[]>([]);
  const [statusFilter, setStatusFilter] = useState<string>('');
  const [loading, setLoading] = useState(false);
  const [rejectTarget, setRejectTarget] = useState<BillingOrder | null>(null);
  const [rejectReason, setRejectReason] = useState('');

  const canReview = role === 'vendor_super_admin' || role === 'vendor_billing';

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setOrders(await api.listOrders(statusFilter));
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '加载对公订单失败');
    } finally {
      setLoading(false);
    }
  }, [api, onNotify, statusFilter]);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleApprove(order: BillingOrder) {
    try {
      await api.approveOrder(order.order_id);
      onNotify('info', `订单 ${order.order_id} 已确认到账，额度已自动入账`);
      await load();
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '审核入账失败');
    }
  }

  async function handleReject() {
    if (!rejectTarget || !rejectReason.trim()) {
      onNotify('error', '请填写驳回原因');
      return;
    }
    try {
      await api.rejectOrder(rejectTarget.order_id, rejectReason.trim());
      onNotify('info', `订单 ${rejectTarget.order_id} 已驳回`);
      setRejectTarget(null);
      setRejectReason('');
      await load();
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '驳回失败');
    }
  }

  return (
    <>
      <Card
        size="small"
        title="对公转账充值订单审核队列（一期免在线支付，人工核销原子入账）"
        extra={
          <Space>
            <Select
              size="small"
              style={{ width: 140 }}
              value={statusFilter}
              onChange={setStatusFilter}
              options={[
                { value: '', label: '全部状态' },
                { value: 'pending_review', label: '待财务审核' },
                { value: 'paid', label: '已到账入账' },
                { value: 'rejected', label: '已驳回' },
              ]}
            />
            <Button size="small" onClick={() => void load()} loading={loading}>刷新</Button>
          </Space>
        }
      >
        <Table<BillingOrder>
          rowKey="order_id"
          size="small"
          loading={loading}
          dataSource={orders}
          pagination={{ pageSize: 10 }}
          columns={[
            { title: '订单号', dataIndex: 'order_id' },
            { title: '租户 ID', dataIndex: 'tenant_id' },
            { title: '选购套餐', dataIndex: 'package_title' },
            { title: '应付金额', dataIndex: 'amount_fen', render: (v: number) => <strong>{formatCNYFromFen(v)}</strong> },
            {
              title: '入账本金 / 赠金',
              render: (_, o) => `${formatCNYFromMicros(o.grant_micros)} + ${formatCNYFromMicros(o.bonus_micros)}`,
            },
            {
              title: '回单凭证 / 发票抬头',
              render: (_, o) => (
                <div>
                  <div>{o.transfer_voucher || '—'}</div>
                  <div style={{ fontSize: 11, color: '#64748b' }}>{o.invoice_title || o.transfer_note || ''}</div>
                </div>
              ),
            },
            {
              title: '状态',
              dataIndex: 'status',
              render: (s: string) => {
                const info = STATUS_TAG[s] ?? { color: 'default', label: s };
                return <Tag color={info.color}>{info.label}</Tag>;
              },
            },
            {
              title: '审核操作',
              render: (_, o) =>
                o.status === 'pending_review' ? (
                  <Space size={4}>
                    <Popconfirm
                      title={`确认收到 ${formatCNYFromFen(o.amount_fen)} 对公转账并原子入账？`}
                      okText="确认入账"
                      cancelText="取消"
                      onConfirm={() => void handleApprove(o)}
                    >
                      <Button type="primary" size="small" disabled={!canReview} data-testid={`approve-order-${o.order_id}`}>
                        确认到账入账
                      </Button>
                    </Popconfirm>
                    <Button size="small" danger disabled={!canReview} onClick={() => setRejectTarget(o)}>
                      驳回
                    </Button>
                  </Space>
                ) : (
                  <span style={{ fontSize: 12, color: '#64748b' }}>{o.reviewed_by || o.reject_reason || '已处理'}</span>
                ),
            },
          ]}
        />
      </Card>

      <Modal title={`驳回订单 · ${rejectTarget?.order_id ?? ''}`} open={!!rejectTarget} onOk={() => void handleReject()} onCancel={() => setRejectTarget(null)}>
        <Input.TextArea
          rows={3}
          placeholder="请输入驳回原因（如：未查到对应银行流水、金额不符）"
          value={rejectReason}
          onChange={(e) => setRejectReason(e.target.value)}
        />
      </Modal>
    </>
  );
}
