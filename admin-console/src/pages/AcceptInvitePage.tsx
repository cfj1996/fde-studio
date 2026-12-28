import { useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Form,
  Input,
  Result,
  Space,
  Spin,
  Tag,
  Typography,
} from 'antd';
import { Lock, User } from 'lucide-react';

const ROLE_LABELS: Record<string, { label: string; color: string }> = {
  tenant_admin: { label: '主管理员', color: 'blue' },
  operator: { label: '子管理员', color: 'cyan' },
  auditor: { label: '审计员', color: 'purple' },
  fde_developer: { label: 'Studio 开发者', color: 'geekblue' },
  member: { label: '业务员工', color: 'default' },
};

interface InvitePreview {
  invite_id: string;
  tenant_id: string;
  email: string;
  display_name?: string;
  role: string;
  status: string;
  expires_at: string;
}

export interface AcceptInvitePageProps {
  inviteId: string;
  token: string;
  tenantId?: string;
  onDone: (activated?: { tenantId?: string; email?: string }) => void;
}

export function AcceptInvitePage({
  inviteId,
  token,
  tenantId,
  onDone,
}: AcceptInvitePageProps) {
  const [form] = Form.useForm();
  const [checking, setChecking] = useState(true);
  const [preview, setPreview] = useState<InvitePreview | null>(null);
  const [invalidReason, setInvalidReason] = useState<string | null>(null);

  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [activated, setActivated] = useState<{ tenantId: string; email: string } | null>(null);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      setChecking(true);
      setInvalidReason(null);
      try {
        const qs = new URLSearchParams({ invite_id: inviteId, token });
        const resp = await fetch(`/hub/api/api/v1/auth/invite/inspect?${qs.toString()}`);
        const data = await resp.json().catch(() => ({}));
        if (cancelled) return;
        if (!resp.ok) {
          setInvalidReason(
            data?.error?.message ?? '该邀请链接无效、已过期、已作废或已被使用，请联系管理员重新发送。',
          );
          return;
        }
        setPreview(data as InvitePreview);
        if (data?.display_name) {
          form.setFieldsValue({ display_name: data.display_name });
        }
      } catch {
        if (!cancelled) {
          setInvalidReason('无法校验邀请链接，请确认 FDE 中台后端服务已启动。');
        }
      } finally {
        if (!cancelled) setChecking(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [inviteId, token, form]);

  const handleFinish = async (values: {
    display_name: string;
    password: string;
    confirm_password: string;
  }) => {
    if (values.password !== values.confirm_password) {
      setError('两次输入的密码不一致');
      return;
    }
    setSubmitting(true);
    setError(null);
    try {
      const resp = await fetch('/hub/api/api/v1/auth/invite/accept', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          invite_id: inviteId,
          token,
          display_name: values.display_name,
          password: values.password,
        }),
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) {
        setError(data?.error?.message ?? '邀请链接无效、已过期或已使用');
        return;
      }
      setActivated({
        tenantId: data?.user?.tenant_id ?? preview?.tenant_id ?? tenantId ?? 'default',
        email: data?.user?.email ?? preview?.email ?? '',
      });
    } catch {
      setError('网络请求失败，请确认 FDE 中台后端已启动');
    } finally {
      setSubmitting(false);
    }
  };

  const containerStyle: React.CSSProperties = {
    minHeight: '100vh',
    display: 'grid',
    placeItems: 'center',
    padding: 24,
    background:
      'radial-gradient(circle at 18% 18%, #1e3a8a 0%, #0f172a 58%, #020617 100%)',
  };

  if (checking) {
    return (
      <div style={containerStyle}>
        <Card style={{ width: '100%', maxWidth: 420, borderRadius: 14, textAlign: 'center' }}>
          <Space direction="vertical" size={16} style={{ padding: '24px 0' }}>
            <Spin size="large" />
            <Typography.Text type="secondary">正在校验邀请链接有效性...</Typography.Text>
          </Space>
        </Card>
      </div>
    );
  }

  if (invalidReason) {
    return (
      <div style={containerStyle}>
        <Card style={{ width: '100%', maxWidth: 440, borderRadius: 14 }}>
          <Result
            status="warning"
            title="邀请链接不可用"
            subTitle={invalidReason}
            extra={
              <Button type="primary" size="large" onClick={() => onDone()}>
                返回登录页
              </Button>
            }
          />
        </Card>
      </div>
    );
  }

  if (activated) {
    return (
      <div style={containerStyle}>
        <Card style={{ width: '100%', maxWidth: 440, borderRadius: 14 }}>
          <Result
            status="success"
            title="账号激活成功"
            subTitle={`${activated.email || '账号'}（租户：${activated.tenantId}）已激活，现在可以登录 FDE 中台。`}
            extra={
              <Button type="primary" size="large" onClick={() => onDone(activated)}>
                前往登录
              </Button>
            }
          />
        </Card>
      </div>
    );
  }

  const effectiveTenant = preview?.tenant_id ?? tenantId;
  const roleMeta = preview ? ROLE_LABELS[preview.role] ?? { label: preview.role, color: 'default' } : null;

  return (
    <div style={containerStyle}>
      <Card
        style={{ width: '100%', maxWidth: 440, borderRadius: 14 }}
        styles={{ body: { padding: 32 } }}
      >
        <Space direction="vertical" size={18} style={{ width: '100%' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
            <img
              src={`${import.meta.env.BASE_URL}icon.svg`}
              alt="FDE Hub"
              width={40}
              height={40}
              style={{ borderRadius: 10 }}
            />
            <div>
              <Typography.Title level={4} style={{ margin: 0 }}>
                激活 FDE 中台账号
              </Typography.Title>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {effectiveTenant ? `租户：${effectiveTenant}` : `邀请 ID：${inviteId}`}
              </Typography.Text>
            </div>
          </div>

          {preview && (
            <Descriptions size="small" column={1} bordered>
              <Descriptions.Item label="受邀邮箱">{preview.email}</Descriptions.Item>
              <Descriptions.Item label="分配角色">
                {roleMeta ? <Tag color={roleMeta.color}>{roleMeta.label}</Tag> : preview.role}
              </Descriptions.Item>
              <Descriptions.Item label="有效期至">
                {new Date(preview.expires_at).toLocaleString('zh-CN')}
              </Descriptions.Item>
            </Descriptions>
          )}

          {error && <Alert type="error" showIcon message={error} />}

          <Form form={form} layout="vertical" onFinish={handleFinish} requiredMark={false}>
            <Form.Item
              label="姓名 / 显示名称"
              name="display_name"
              rules={[{ required: true, message: '请输入显示名称' }]}
            >
              <Input
                size="large"
                prefix={<User size={15} color="#94a3b8" />}
                placeholder="例如：张三"
              />
            </Form.Item>
            <Form.Item
              label="设置登录密码"
              name="password"
              rules={[
                { required: true, message: '请设置密码' },
                { min: 8, message: '密码至少 8 位' },
              ]}
            >
              <Input.Password
                size="large"
                prefix={<Lock size={15} color="#94a3b8" />}
                placeholder="至少 8 位字符"
                autoComplete="new-password"
              />
            </Form.Item>
            <Form.Item
              label="确认密码"
              name="confirm_password"
              dependencies={['password']}
              rules={[
                { required: true, message: '请再次输入密码' },
                ({ getFieldValue }) => ({
                  validator(_, value) {
                    if (!value || getFieldValue('password') === value) {
                      return Promise.resolve();
                    }
                    return Promise.reject(new Error('两次输入的密码不一致'));
                  },
                }),
              ]}
            >
              <Input.Password
                size="large"
                prefix={<Lock size={15} color="#94a3b8" />}
                placeholder="再次输入密码"
                autoComplete="new-password"
              />
            </Form.Item>
            <Button
              type="primary"
              htmlType="submit"
              size="large"
              block
              loading={submitting}
            >
              确认激活
            </Button>
          </Form>
        </Space>
      </Card>
    </div>
  );
}
