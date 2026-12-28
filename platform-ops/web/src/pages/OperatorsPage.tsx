import { useCallback, useEffect, useState } from 'react';
import {
  Button,
  Card,
  Drawer,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { KeyRound, Plus, RefreshCw, ShieldBan, UserCog } from 'lucide-react';
import type { PlatformApiClient } from '../api/platformClient';
import type { VendorRole } from '../types/platform';

interface VendorOperatorRow {
  operator_id: string;
  username: string;
  email?: string;
  display_name?: string;
  role: VendorRole;
  status: 'active' | 'disabled';
  last_login_at?: string;
  created_at: string;
}

const ROLE_META: Record<VendorRole, { label: string; color: string }> = {
  vendor_super_admin: { label: '超级管理员', color: 'red' },
  vendor_ops: { label: '运维人员', color: 'blue' },
  vendor_billing: { label: '计费专员', color: 'gold' },
};

const DEMO_OPERATORS: VendorOperatorRow[] = [
  {
    operator_id: 'vop_demo_admin',
    username: 'admin',
    display_name: 'Super Admin',
    email: 'admin@fde-studio.local',
    role: 'vendor_super_admin',
    status: 'active',
    created_at: '2026-12-28T01:00:00Z',
  },
  {
    operator_id: 'vop_demo_ops',
    username: 'ops01',
    display_name: '李运维',
    email: 'ops01@fde-studio.local',
    role: 'vendor_ops',
    status: 'active',
    created_at: '2026-12-28T02:00:00Z',
  },
];

interface OperatorsPageProps {
  client: PlatformApiClient;
  currentUsername: string;
}

export function OperatorsPage({ client, currentUsername }: OperatorsPageProps) {
  const isLive = client.getMode() === 'live';
  const [rows, setRows] = useState<VendorOperatorRow[]>([]);
  const [loading, setLoading] = useState(false);

  const [createOpen, setCreateOpen] = useState(false);
  const [createForm] = Form.useForm();
  const [editTarget, setEditTarget] = useState<VendorOperatorRow | null>(null);
  const [editForm] = Form.useForm();
  const [resetTarget, setResetTarget] = useState<VendorOperatorRow | null>(null);
  const [resetForm] = Form.useForm();

  const getHeaders = useCallback((): HeadersInit => {
    const h: Record<string, string> = { 'Content-Type': 'application/json' };
    const tok = (client as unknown as { token?: string }).token;
    if (tok) h.Authorization = `Bearer ${tok}`;
    return h;
  }, [client]);

  const loadOperators = useCallback(async () => {
    if (!isLive) {
      setRows(DEMO_OPERATORS);
      return;
    }
    setLoading(true);
    try {
      const resp = await fetch('/ops/api/platform/v1/operators', {
        headers: getHeaders(),
        credentials: 'include',
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) {
        message.error(data?.error?.message ?? '加载操作员列表失败');
        return;
      }
      setRows(data.operators ?? []);
    } catch {
      message.error('无法连接总控台后端');
    } finally {
      setLoading(false);
    }
  }, [getHeaders, isLive]);

  useEffect(() => {
    void loadOperators();
  }, [loadOperators]);

  const handleCreate = async (values: {
    username: string;
    display_name: string;
    email?: string;
    role: VendorRole;
    password: string;
  }) => {
    if (!isLive) {
      setRows((prev) => [
        {
          operator_id: `vop_${Date.now().toString(36)}`,
          username: values.username,
          display_name: values.display_name,
          email: values.email,
          role: values.role,
          status: 'active',
          created_at: new Date().toISOString(),
        },
        ...prev,
      ]);
      setCreateOpen(false);
      createForm.resetFields();
      message.success('已创建操作员（演示模式）');
      return;
    }
    const resp = await fetch('/ops/api/platform/v1/operators', {
      method: 'POST',
      headers: getHeaders(),
      credentials: 'include',
      body: JSON.stringify(values),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '创建操作员失败');
      return;
    }
    setCreateOpen(false);
    createForm.resetFields();
    message.success('操作员已创建');
    void loadOperators();
  };

  const handleUpdate = async (values: {
    display_name: string;
    email?: string;
    role: VendorRole;
    status: 'active' | 'disabled';
  }) => {
    if (!editTarget) return;
    if (!isLive) {
      setRows((prev) =>
        prev.map((item) =>
          item.operator_id === editTarget.operator_id ? { ...item, ...values } : item,
        ),
      );
      setEditTarget(null);
      message.success('已更新操作员（演示模式）');
      return;
    }
    const resp = await fetch(`/ops/api/platform/v1/operators/${editTarget.operator_id}`, {
      method: 'PATCH',
      headers: getHeaders(),
      credentials: 'include',
      body: JSON.stringify(values),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '更新操作员失败');
      return;
    }
    setEditTarget(null);
    message.success('操作员已更新');
    void loadOperators();
  };

  const handleDisable = async (row: VendorOperatorRow) => {
    if (!isLive) {
      setRows((prev) =>
        prev.map((item) =>
          item.operator_id === row.operator_id ? { ...item, status: 'disabled' } : item,
        ),
      );
      message.success('已禁用操作员（演示模式）');
      return;
    }
    const resp = await fetch(`/ops/api/platform/v1/operators/${row.operator_id}`, {
      method: 'PATCH',
      headers: getHeaders(),
      credentials: 'include',
      body: JSON.stringify({ status: 'disabled' }),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '禁用失败');
      return;
    }
    message.success('已禁用操作员并吊销其全部会话');
    void loadOperators();
  };

  const handleResetPassword = async (values: { new_password: string }) => {
    if (!resetTarget) return;
    if (!isLive) {
      setResetTarget(null);
      resetForm.resetFields();
      message.success('密码已重置（演示模式）');
      return;
    }
    const resp = await fetch(
      `/ops/api/platform/v1/operators/${resetTarget.operator_id}/reset-password`,
      {
        method: 'POST',
        headers: getHeaders(),
        credentials: 'include',
        body: JSON.stringify(values),
      },
    );
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      message.error(data?.error?.message ?? '重置密码失败');
      return;
    }
    setResetTarget(null);
    resetForm.resetFields();
    message.success('已重置密码并吊销该操作员全部活跃会话');
  };

  const columns: ColumnsType<VendorOperatorRow> = [
    {
      title: '操作员',
      dataIndex: 'username',
      render: (_, r) => (
        <div>
          <div style={{ fontWeight: 600 }}>
            {r.display_name || r.username}{' '}
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              ({r.username})
            </Typography.Text>
          </div>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {r.email || '-'}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: '角色',
      dataIndex: 'role',
      render: (role: VendorRole) => (
        <Tag color={ROLE_META[role]?.color ?? 'default'}>
          {ROLE_META[role]?.label ?? role}
        </Tag>
      ),
    },
    {
      title: '状态',
      dataIndex: 'status',
      render: (st: VendorOperatorRow['status']) => (
        <Tag color={st === 'active' ? 'success' : 'error'}>
          {st === 'active' ? '正常' : '已禁用'}
        </Tag>
      ),
    },
    {
      title: '操作',
      key: 'ops',
      render: (_, r) => (
        <Space size={4}>
          <Button
            size="small"
            icon={<UserCog size={13} />}
            onClick={() => {
              setEditTarget(r);
              editForm.setFieldsValue({
                display_name: r.display_name,
                email: r.email,
                role: r.role,
                status: r.status,
              });
            }}
          >
            编辑
          </Button>
          <Button
            size="small"
            icon={<KeyRound size={13} />}
            onClick={() => setResetTarget(r)}
          >
            重置密码
          </Button>
          {r.status === 'active' && r.username !== currentUsername && (
            <Popconfirm
              title="确定禁用该操作员？"
              description="禁用后其活跃会话将立即失效。"
              onConfirm={() => handleDisable(r)}
            >
              <Button size="small" danger icon={<ShieldBan size={13} />}>
                禁用
              </Button>
            </Popconfirm>
          )}
        </Space>
      ),
    },
  ];

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      <Card>
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            flexWrap: 'wrap',
            gap: 12,
          }}
        >
          <div>
            <Typography.Title level={4} style={{ margin: 0 }}>
              厂商操作员管理
            </Typography.Title>
            <Typography.Text type="secondary">
              仅超级管理员可管理总控台操作员账号、角色与启停状态（与客户企业账号物理隔离）
            </Typography.Text>
          </div>
          <Space>
            <Button icon={<RefreshCw size={14} />} onClick={() => void loadOperators()}>
              刷新
            </Button>
            <Button
              type="primary"
              icon={<Plus size={14} />}
              onClick={() => setCreateOpen(true)}
            >
              新增操作员
            </Button>
          </Space>
        </div>
      </Card>

      <Card>
        <Table
          rowKey="operator_id"
          loading={loading}
          columns={columns}
          dataSource={rows}
          pagination={{ pageSize: 10 }}
        />
      </Card>

      <Modal
        open={createOpen}
        title="新增厂商操作员"
        okText="创建"
        onOk={() => createForm.submit()}
        onCancel={() => setCreateOpen(false)}
        destroyOnHidden
      >
        <Form
          form={createForm}
          layout="vertical"
          initialValues={{ role: 'vendor_ops' }}
          onFinish={handleCreate}
        >
          <Form.Item
            label="用户名"
            name="username"
            rules={[{ required: true, message: '请输入用户名' }]}
          >
            <Input placeholder="例如：ops02" />
          </Form.Item>
          <Form.Item
            label="显示名称"
            name="display_name"
            rules={[{ required: true, message: '请输入显示名称' }]}
          >
            <Input placeholder="例如：王运维" />
          </Form.Item>
          <Form.Item label="邮箱" name="email">
            <Input placeholder="ops02@company.com" />
          </Form.Item>
          <Form.Item label="角色" name="role" rules={[{ required: true }]}>
            <Select
              options={[
                { value: 'vendor_super_admin', label: '超级管理员 (vendor_super_admin)' },
                { value: 'vendor_ops', label: '运维人员 (vendor_ops)' },
                { value: 'vendor_billing', label: '计费专员 (vendor_billing)' },
              ]}
            />
          </Form.Item>
          <Form.Item
            label="初始密码"
            name="password"
            rules={[
              { required: true, message: '请设置初始密码' },
              { min: 8, message: '密码至少 8 位' },
            ]}
          >
            <Input.Password placeholder="至少 8 位字符" />
          </Form.Item>
        </Form>
      </Modal>

      <Drawer
        open={Boolean(editTarget)}
        title={`编辑操作员 · ${editTarget?.username ?? ''}`}
        onClose={() => setEditTarget(null)}
        extra={
          <Button type="primary" onClick={() => editForm.submit()}>
            保存
          </Button>
        }
      >
        <Form form={editForm} layout="vertical" onFinish={handleUpdate}>
          <Form.Item
            label="显示名称"
            name="display_name"
            rules={[{ required: true }]}
          >
            <Input />
          </Form.Item>
          <Form.Item label="邮箱" name="email">
            <Input />
          </Form.Item>
          <Form.Item label="角色" name="role" rules={[{ required: true }]}>
            <Select
              options={[
                { value: 'vendor_super_admin', label: '超级管理员 (vendor_super_admin)' },
                { value: 'vendor_ops', label: '运维人员 (vendor_ops)' },
                { value: 'vendor_billing', label: '计费专员 (vendor_billing)' },
              ]}
            />
          </Form.Item>
          <Form.Item label="状态" name="status" rules={[{ required: true }]}>
            <Select
              options={[
                { value: 'active', label: '正常' },
                { value: 'disabled', label: '已禁用（立即吊销会话）' },
              ]}
            />
          </Form.Item>
        </Form>
      </Drawer>

      <Modal
        open={Boolean(resetTarget)}
        title={`重置密码 · ${resetTarget?.username ?? ''}`}
        okText="确认重置"
        onOk={() => resetForm.submit()}
        onCancel={() => setResetTarget(null)}
        destroyOnHidden
      >
        <Form form={resetForm} layout="vertical" onFinish={handleResetPassword}>
          <Form.Item
            label="新密码"
            name="new_password"
            rules={[
              { required: true, message: '请输入新密码' },
              { min: 8, message: '密码至少 8 位' },
            ]}
          >
            <Input.Password placeholder="至少 8 位字符（重置后立即吊销该操作员全部会话）" />
          </Form.Item>
        </Form>
      </Modal>
    </Space>
  );
}
