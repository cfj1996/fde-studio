import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Space,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { Check, Copy, Plus, RefreshCw, RotateCcw, X } from 'lucide-react';
import type { PlatformApiClient } from '../api/platformClient';
import type { VendorRole } from '../types/platform';
import { getRolePermissions } from '../utils/rbac';

export type RegistrationStatus =
  | 'link_issued'
  | 'pending_review'
  | 'approved'
  | 'rejected'
  | 'revoked';

export interface EnterpriseRegistration {
  reg_id: string;
  company_name: string;
  email: string;
  source: 'self_service' | 'ops_assisted';
  status: RegistrationStatus;
  display_name?: string;
  expires_at: string;
  registered_at?: string;
  reviewed_by?: string;
  reviewed_at?: string;
  reject_reason?: string;
  tenant_id?: string;
  created_at: string;
}

const DEMO_REGISTRATIONS: EnterpriseRegistration[] = [
  {
    reg_id: 'reg_demo_01',
    company_name: '星云科技有限公司',
    email: 'ceo@nebula.example.com',
    source: 'self_service',
    status: 'pending_review',
    display_name: '张星云',
    expires_at: '2026-12-31T08:00:00Z',
    registered_at: '2026-12-28T03:00:00Z',
    created_at: '2026-12-28T02:30:00Z',
  },
  {
    reg_id: 'reg_demo_02',
    company_name: '远航零售集团',
    email: 'it@voyage.example.com',
    source: 'ops_assisted',
    status: 'link_issued',
    expires_at: '2026-12-31T08:00:00Z',
    created_at: '2026-12-28T02:00:00Z',
  },
];

interface RegistrationsPanelProps {
  client: PlatformApiClient;
  role: VendorRole;
  onTenantApproved?: () => Promise<void>;
}

export function RegistrationsPanel({
  client,
  role,
  onTenantApproved,
}: RegistrationsPanelProps) {
  const perms = getRolePermissions(role);
  const isLive = client.getMode() === 'live';

  const [rows, setRows] = useState<EnterpriseRegistration[]>([]);
  const [loading, setLoading] = useState(false);

  const [createOpen, setCreateOpen] = useState(false);
  const [createForm] = Form.useForm<{ company_name: string; email: string; ttl_hours: number }>();

  const [issuedLink, setIssuedLink] = useState<{
    companyName: string;
    email: string;
    url: string;
  } | null>(null);

  const [approveTarget, setApproveTarget] = useState<EnterpriseRegistration | null>(null);
  const [approveForm] = Form.useForm();
  const [approveResult, setApproveResult] = useState<{
    companyName: string;
    tenantId: string;
    email: string;
    gatewayKey: string;
  } | null>(null);

  const [rejectTarget, setRejectTarget] = useState<EnterpriseRegistration | null>(null);
  const [rejectForm] = Form.useForm<{ reason: string }>();

  const getHeaders = useCallback((): HeadersInit => {
    const h: Record<string, string> = { 'Content-Type': 'application/json' };
    const tok = (client as unknown as { token?: string }).token;
    if (tok) h.Authorization = `Bearer ${tok}`;
    return h;
  }, [client]);

  const loadList = useCallback(async () => {
    if (!isLive) {
      setRows(DEMO_REGISTRATIONS);
      return;
    }
    setLoading(true);
    try {
      const resp = await fetch('/ops/api/platform/v1/registrations', {
        headers: getHeaders(),
        credentials: 'include',
      });
      const data = await resp.json().catch(() => ({}));
      if (resp.ok) {
        setRows(data.registrations ?? []);
      }
    } catch {
      message.error('加载企业注册申请失败');
    } finally {
      setLoading(false);
    }
  }, [getHeaders, isLive]);

  useEffect(() => {
    void loadList();
  }, [loadList]);

  const copyText = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success('已复制到剪贴板');
    } catch {
      message.info('请手动复制');
    }
  };

  const handleCreate = async (values: {
    company_name: string;
    email: string;
    ttl_hours: number;
  }) => {
    if (!isLive) {
      const fakeId = `reg_${Date.now().toString(36)}`;
      const fakeTok = `regtok_demo_${Math.random().toString(36).slice(2, 10)}`;
      setRows((prev) => [
        {
          reg_id: fakeId,
          company_name: values.company_name,
          email: values.email,
          source: 'ops_assisted',
          status: 'link_issued',
          expires_at: new Date(Date.now() + values.ttl_hours * 3600_000).toISOString(),
          created_at: new Date().toISOString(),
        },
        ...prev,
      ]);
      setIssuedLink({
        companyName: values.company_name,
        email: values.email,
        url: `${window.location.origin}/hub/?reg_id=${fakeId}&token=${fakeTok}`,
      });
      setCreateOpen(false);
      createForm.resetFields();
      return;
    }
    const resp = await fetch('/ops/api/platform/v1/registrations/create', {
      method: 'POST',
      headers: getHeaders(),
      credentials: 'include',
      body: JSON.stringify(values),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '创建登记失败');
      return;
    }
    setIssuedLink({
      companyName: data.registration.company_name,
      email: data.registration.email,
      url: `${window.location.origin}${data.register_url}`,
    });
    setCreateOpen(false);
    createForm.resetFields();
    void loadList();
  };

  const handleResend = async (row: EnterpriseRegistration) => {
    if (!isLive) {
      const fakeTok = `regtok_demo_${Math.random().toString(36).slice(2, 10)}`;
      setIssuedLink({
        companyName: row.company_name,
        email: row.email,
        url: `${window.location.origin}/hub/?reg_id=${row.reg_id}&token=${fakeTok}`,
      });
      message.success('已重新生成注册链接（演示模式）');
      return;
    }
    const resp = await fetch(`/ops/api/platform/v1/registrations/${row.reg_id}/resend`, {
      method: 'POST',
      headers: getHeaders(),
      credentials: 'include',
      body: JSON.stringify({ ttl_hours: 72 }),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '重发注册链接失败');
      return;
    }
    setIssuedLink({
      companyName: data.registration.company_name,
      email: data.registration.email,
      url: `${window.location.origin}${data.register_url}`,
    });
    void loadList();
  };

  const handleApprove = async (values: {
    plan: string;
    seat_limit: number;
    daily_budget_usd: number;
    monthly_budget_usd: number;
  }) => {
    if (!approveTarget) return;
    if (!isLive) {
      const fakeTenantId = `ten_demo_${Date.now().toString(36)}`;
      setRows((prev) =>
        prev.map((r) =>
          r.reg_id === approveTarget.reg_id
            ? { ...r, status: 'approved', tenant_id: fakeTenantId, reviewed_by: 'demo_ops' }
            : r,
        ),
      );
      setApproveResult({
        companyName: approveTarget.company_name,
        tenantId: fakeTenantId,
        email: approveTarget.email,
        gatewayKey: `tgw_demo_${Math.random().toString(36).slice(2, 14)}`,
      });
      setApproveTarget(null);
      return;
    }
    const resp = await fetch(
      `/ops/api/platform/v1/registrations/${approveTarget.reg_id}/approve`,
      {
        method: 'POST',
        headers: getHeaders(),
        credentials: 'include',
        body: JSON.stringify(values),
      },
    );
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '审核通过失败');
      return;
    }
    setApproveResult({
      companyName: approveTarget.company_name,
      tenantId: data.tenant.id,
      email: approveTarget.email,
      gatewayKey: data.gateway_key,
    });
    setApproveTarget(null);
    await loadList();
    if (onTenantApproved) await onTenantApproved();
  };

  const handleReject = async (values: { reason: string }) => {
    if (!rejectTarget) return;
    if (!isLive) {
      setRows((prev) =>
        prev.map((r) =>
          r.reg_id === rejectTarget.reg_id
            ? { ...r, status: 'rejected', reject_reason: values.reason, reviewed_by: 'demo_ops' }
            : r,
        ),
      );
      setRejectTarget(null);
      rejectForm.resetFields();
      message.success('已拒绝申请（演示模式）');
      return;
    }
    const resp = await fetch(
      `/ops/api/platform/v1/registrations/${rejectTarget.reg_id}/reject`,
      {
        method: 'POST',
        headers: getHeaders(),
        credentials: 'include',
        body: JSON.stringify(values),
      },
    );
    if (!resp.ok) {
      message.error('拒绝操作失败');
      return;
    }
    setRejectTarget(null);
    rejectForm.resetFields();
    message.success('已拒绝该企业注册申请');
    void loadList();
  };

  const pendingCount = rows.filter((r) => r.status === 'pending_review').length;

  const columns: ColumnsType<EnterpriseRegistration> = [
    {
      title: '企业 / 邮箱',
      dataIndex: 'company_name',
      render: (_, r) => (
        <div>
          <div style={{ fontWeight: 600 }}>{r.company_name}</div>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {r.email}
            {r.display_name ? ` · ${r.display_name}` : ''}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: '来源',
      dataIndex: 'source',
      render: (src) => (
        <Tag color={src === 'self_service' ? 'blue' : 'default'}>
          {src === 'self_service' ? '自助登记' : '总控台代登记'}
        </Tag>
      ),
    },
    {
      title: '状态',
      dataIndex: 'status',
      render: (_, r) => {
        if (r.status === 'approved') return <Tag color="success">已通过</Tag>;
        if (r.status === 'rejected') return <Tag color="error">已拒绝</Tag>;
        if (r.status === 'pending_review') return <Tag color="warning">待审核</Tag>;
        if (r.status === 'link_issued' && new Date(r.expires_at).getTime() <= Date.now()) {
          return <Tag color="default">链接已过期</Tag>;
        }
        return <Tag color="processing">待完成注册</Tag>;
      },
    },
    {
      title: '关联租户 / 备注',
      key: 'meta',
      render: (_, r) =>
        r.tenant_id ? (
          <code>{r.tenant_id}</code>
        ) : r.reject_reason ? (
          <Typography.Text type="danger" style={{ fontSize: 12 }}>
            {r.reject_reason}
          </Typography.Text>
        ) : (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            -
          </Typography.Text>
        ),
    },
    {
      title: '操作',
      key: 'ops',
      render: (_, r) => (
        <Space size={4}>
          {r.status === 'pending_review' && (
            <>
              <Button
                size="small"
                type="primary"
                icon={<Check size={13} />}
                disabled={!perms.canProvisionTenant}
                onClick={() => {
                  setApproveTarget(r);
                  approveForm.setFieldsValue({
                    plan: 'starter',
                    seat_limit: 25,
                    daily_budget_usd: 50,
                    monthly_budget_usd: 1000,
                  });
                }}
              >
                通过
              </Button>
              <Button
                size="small"
                danger
                icon={<X size={13} />}
                disabled={!perms.canProvisionTenant}
                onClick={() => setRejectTarget(r)}
              >
                拒绝
              </Button>
            </>
          )}
          {r.status === 'link_issued' && (
            <Popconfirm
              title="重新生成一次性注册链接？"
              description="旧链接将立即失效，并生成新的 72 小时注册链接。"
              onConfirm={() => handleResend(r)}
            >
              <Button size="small" icon={<RotateCcw size={13} />} disabled={!perms.canProvisionTenant}>
                重发链接
              </Button>
            </Popconfirm>
          )}
        </Space>
      ),
    },
  ];

  return (
    <Card
      style={{ marginBottom: 16 }}
      title={`企业注册与审核 (${pendingCount > 0 ? `${pendingCount} 条待审核` : rows.length})`}
      extra={
        <Space>
          <Button size="small" icon={<RefreshCw size={13} />} onClick={() => void loadList()}>
            刷新
          </Button>
          <Button
            size="small"
            type="primary"
            icon={<Plus size={13} />}
            disabled={!perms.canProvisionTenant}
            onClick={() => setCreateOpen(true)}
          >
            代登记并生成注册链接
          </Button>
        </Space>
      }
    >
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 12 }}
        title="标准入驻主流程：登记（企业名称 + 邮箱） → 一次性注册链接 → 客户完善姓名与密码 → 审核通过自动开通租户 → 登录 FDE 中台"
      />
      <Table
        rowKey="reg_id"
        size="small"
        loading={loading}
        columns={columns}
        dataSource={rows}
        pagination={{ pageSize: 5 }}
      />

      {/* Ops-assisted create registration */}
      <Modal
        open={createOpen}
        title="登记企业并生成一次性注册链接"
        okText="生成注册链接"
        onOk={() => createForm.submit()}
        onCancel={() => setCreateOpen(false)}
        destroyOnHidden
      >
        <Form
          form={createForm}
          layout="vertical"
          initialValues={{ ttl_hours: 72 }}
          onFinish={handleCreate}
        >
          <Form.Item
            label="企业名称"
            name="company_name"
            rules={[{ required: true, message: '请输入企业名称' }]}
          >
            <Input placeholder="例如：星云科技有限公司" />
          </Form.Item>
          <Form.Item
            label="企业主管理员邮箱"
            name="email"
            rules={[
              { required: true, message: '请输入邮箱' },
              { type: 'email', message: '请输入有效邮箱' },
            ]}
          >
            <Input placeholder="ceo@company.com" />
          </Form.Item>
          <Form.Item label="链接有效期（小时）" name="ttl_hours">
            <InputNumber min={1} max={720} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>

      {/* One-time register link display */}
      <Modal
        open={Boolean(issuedLink)}
        title="一次性注册链接已生成"
        onCancel={() => setIssuedLink(null)}
        footer={[
          <Button
            key="copy"
            type="primary"
            icon={<Copy size={14} />}
            onClick={() => issuedLink && void copyText(issuedLink.url)}
          >
            复制链接
          </Button>,
          <Button key="close" onClick={() => setIssuedLink(null)}>
            关闭
          </Button>,
        ]}
      >
        <Space orientation="vertical" style={{ width: '100%' }} size={12}>
          <Alert
            type="warning"
            showIcon
            title="请将下方注册链接发送给客户；关闭后无法再次查看明文令牌。"
          />
          <Typography.Text type="secondary">
            {issuedLink?.companyName} · {issuedLink?.email}
          </Typography.Text>
          <Input.TextArea value={issuedLink?.url} readOnly autoSize={{ minRows: 2 }} />
        </Space>
      </Modal>

      {/* Approve registration -> provision tenant */}
      <Modal
        open={Boolean(approveTarget)}
        title={`审核通过并开通租户 · ${approveTarget?.company_name ?? ''}`}
        okText="通过并开通"
        onOk={() => approveForm.submit()}
        onCancel={() => setApproveTarget(null)}
        destroyOnHidden
      >
        <Form form={approveForm} layout="vertical" onFinish={handleApprove}>
          <Alert
            type="info"
            showIcon
            style={{ marginBottom: 16 }}
            title={`通过后将自动开通正式租户，并将 ${approveTarget?.email ?? ''} 设为已激活主管理员（沿用其注册密码）。`}
          />
          <Form.Item label="席位上限" name="seat_limit">
            <InputNumber min={1} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item label="日预算上限 (USD)" name="daily_budget_usd">
            <InputNumber min={0} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item label="月预算上限 (USD)" name="monthly_budget_usd">
            <InputNumber min={0} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>

      {/* Approve result */}
      <Modal
        open={Boolean(approveResult)}
        title="审核通过，租户与主管理员已开通"
        onCancel={() => setApproveResult(null)}
        footer={[
          <Button key="close" type="primary" onClick={() => setApproveResult(null)}>
            我已保存
          </Button>,
        ]}
      >
        <Space orientation="vertical" style={{ width: '100%' }} size={10}>
          <div>
            企业：<strong>{approveResult?.companyName}</strong>
          </div>
          <div>
            租户 ID：<code>{approveResult?.tenantId}</code>
          </div>
          <div>
            主管理员邮箱：<code>{approveResult?.email}</code>（可直接使用注册密码登录 FDE 中台）
          </div>
          <Alert
            type="warning"
            showIcon
            title="一次性 Gateway Key（仅展示一次）"
            description={<code>{approveResult?.gatewayKey}</code>}
          />
        </Space>
      </Modal>

      {/* Reject modal */}
      <Modal
        open={Boolean(rejectTarget)}
        title={`拒绝企业申请 · ${rejectTarget?.company_name ?? ''}`}
        okText="确认拒绝"
        okButtonProps={{ danger: true }}
        onOk={() => rejectForm.submit()}
        onCancel={() => setRejectTarget(null)}
        destroyOnHidden
      >
        <Form form={rejectForm} layout="vertical" onFinish={handleReject}>
          <Form.Item
            label="拒绝原因"
            name="reason"
            rules={[{ required: true, message: '请输入拒绝原因' }]}
          >
            <Input.TextArea rows={3} placeholder="例如：企业资质未通过核验" />
          </Form.Item>
        </Form>
      </Modal>
    </Card>
  );
}
