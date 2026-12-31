import { useState } from 'react';
import { Alert, Button, Card, Divider, Form, Input, Space, Typography } from 'antd';
import { Building2, Lock, Mail } from 'lucide-react';

export interface HubLoginPayload {
  accessToken: string;
  user: {
    user_id: string;
    tenant_id: string;
    email: string;
    display_name: string;
    role: string;
  };
}

export interface LoginPageProps {
  defaultTenantId?: string;
  defaultEmail?: string;
  onLoginSuccess: (payload: HubLoginPayload) => void;
  onEnterDemo: () => void;
  onOpenRegister?: () => void;
}

export function resolveDefaultHubDevCredentials(
  isDev: boolean = Boolean(import.meta.env.DEV),
  mode: string = String(import.meta.env.MODE ?? ''),
): { tenant_id: string; email: string; password: string } {
  if (!isDev || mode === 'test') {
    return { tenant_id: '', email: '', password: '' };
  }
  return {
    tenant_id: String(import.meta.env.VITE_DEV_HUB_TENANT_ID || 'ten_ad64db096e2552f1'),
    email: String(import.meta.env.VITE_DEV_HUB_EMAIL || 'test1@qq.com'),
    password: String(import.meta.env.VITE_DEV_HUB_PASSWORD || 'Aa123456'),
  };
}

export function LoginPage({
  defaultTenantId,
  defaultEmail,
  onLoginSuccess,
  onEnterDemo,
  onOpenRegister,
}: LoginPageProps) {
  const defaultCreds = resolveDefaultHubDevCredentials();
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [requireTenant, setRequireTenant] = useState(false);

  const handleFinish = async (values: {
    tenant_id?: string;
    email: string;
    password: string;
  }) => {
    setSubmitting(true);
    setError(null);
    try {
      const payload: Record<string, string> = {
        email: values.email.trim(),
        password: values.password,
      };
      if (values.tenant_id?.trim()) {
        payload.tenant_id = values.tenant_id.trim();
      }
      const resp = await fetch('/hub/api/api/v1/auth/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify(payload),
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok || !data.access_token) {
        if (data?.error?.code === 'tenant_required') {
          setRequireTenant(true);
        }
        setError(data?.error?.message ?? '邮箱或密码错误');
        return;
      }
      onLoginSuccess({
        accessToken: data.access_token,
        user: data.user,
      });
    } catch {
      setError('无法连接 FDE 中台后端服务（127.0.0.1:8090）');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      style={{
        minHeight: '100vh',
        display: 'grid',
        placeItems: 'center',
        padding: 24,
        background:
          'radial-gradient(circle at 18% 18%, #1e3a8a 0%, #0f172a 58%, #020617 100%)',
      }}
    >
      <Card
        style={{
          width: '100%',
          maxWidth: 420,
          borderRadius: 14,
          boxShadow: '0 24px 60px rgba(0, 0, 0, 0.42)',
          border: '1px solid rgba(56, 189, 248, 0.25)',
        }}
        styles={{ body: { padding: 32 } }}
      >
        <Space direction="vertical" size={18} style={{ width: '100%' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
            <img
              src={`${import.meta.env.BASE_URL}icon.svg`}
              alt="FDE Hub"
              width={42}
              height={42}
              style={{ borderRadius: 10, display: 'block' }}
            />
            <div>
              <Typography.Title level={4} style={{ margin: 0 }}>
                FDE 中台
              </Typography.Title>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                FDE Hub · 企业账号、权限与能力治理
              </Typography.Text>
            </div>
          </div>

          {error && <Alert type="error" showIcon message={error} />}

          <Form
            layout="vertical"
            initialValues={{
              tenant_id: defaultTenantId || defaultCreds.tenant_id,
              email: defaultEmail || defaultCreds.email,
              password: defaultCreds.password,
            }}
            onFinish={handleFinish}
            requiredMark={false}
          >
            <Form.Item
              label="企业租户 ID（可选）"
              name="tenant_id"
              rules={requireTenant ? [{ required: true, message: '请输入企业租户 ID' }] : []}
              extra={
                requireTenant
                  ? '该邮箱归属多个企业，请填写对应的租户 ID'
                  : '邮箱唯一时可留空，系统会自动识别'
              }
            >
              <Input
                size="large"
                prefix={<Building2 size={15} color="#94a3b8" />}
                placeholder="单租户可留空，或填 ten_xxx / default"
              />
            </Form.Item>
            <Form.Item
              label="工作邮箱"
              name="email"
              rules={[{ required: true, message: '请输入工作邮箱' }]}
            >
              <Input
                size="large"
                prefix={<Mail size={15} color="#94a3b8" />}
                placeholder="admin@company.com"
                autoComplete="email"
              />
            </Form.Item>
            <Form.Item
              label="密码"
              name="password"
              rules={[{ required: true, message: '请输入密码' }]}
            >
              <Input.Password
                size="large"
                prefix={<Lock size={15} color="#94a3b8" />}
                placeholder="请输入密码"
                autoComplete="current-password"
              />
            </Form.Item>
            <Form.Item style={{ marginBottom: 0, marginTop: 6 }}>
              <Button
                type="primary"
                htmlType="submit"
                size="large"
                block
                loading={submitting}
              >
                登录中台
              </Button>
            </Form.Item>
          </Form>

          <Divider style={{ margin: '4px 0' }}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              或
            </Typography.Text>
          </Divider>

          {onOpenRegister && (
            <Button type="link" block onClick={onOpenRegister}>
              还没有企业账号？登记并注册
            </Button>
          )}

          <Button size="large" block onClick={onEnterDemo}>
            进入本地演示模式（Demo）
          </Button>
        </Space>
      </Card>
    </div>
  );
}
