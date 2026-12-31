import { useState } from 'react';
import { Alert, Button, Card, Form, Input, Space, Typography } from 'antd';
import { Lock, User } from 'lucide-react';

export interface LoginPageProps {
  onLoginSuccess: (payload: { token: string; username: string; role: string }) => void;
}

export function resolveDefaultOpsDevCredentials(
  isDev: boolean = Boolean(import.meta.env.DEV),
  mode: string = String(import.meta.env.MODE ?? ''),
): { username: string; password: string } {
  if (!isDev || mode === 'test') {
    return { username: '', password: '' };
  }
  return {
    username: String(import.meta.env.VITE_DEV_OPS_USER || 'admin'),
    password: String(import.meta.env.VITE_DEV_OPS_PASSWORD || 'Aa123456'),
  };
}

export function LoginPage({ onLoginSuccess }: LoginPageProps) {
  const defaultCreds = resolveDefaultOpsDevCredentials();
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleFinish = async (values: { username: string; password: string }) => {
    setSubmitting(true);
    setError(null);
    try {
      const resp = await fetch('/ops/api/platform/v1/auth/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify(values),
      });
      const data = await resp.json().catch(() => ({}));
      const tok = data.access_token ?? data.token;
      if (!resp.ok || !tok) {
        setError(data?.error?.message ?? '用户名或密码错误');
        return;
      }
      onLoginSuccess({
        token: tok,
        username: data.operator?.username ?? data.user?.username ?? values.username,
        role: data.operator?.role ?? data.user?.role ?? 'vendor_super_admin',
      });
    } catch {
      setError('无法连接 FDE 总控台后端服务（127.0.0.1:8091）');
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
          'radial-gradient(circle at 20% 20%, #1e293b 0%, #090e1a 60%, #020617 100%)',
      }}
    >
      <Card
        style={{
          width: '100%',
          maxWidth: 400,
          borderRadius: 14,
          boxShadow: '0 24px 60px rgba(0, 0, 0, 0.45)',
          border: '1px solid rgba(245, 158, 11, 0.25)',
        }}
        styles={{ body: { padding: 32 } }}
      >
        <Space direction="vertical" size={20} style={{ width: '100%' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
            <img
              src={`${import.meta.env.BASE_URL}icon.svg`}
              alt="FDE Ops"
              width={42}
              height={42}
              style={{ borderRadius: 10, display: 'block' }}
            />
            <div>
              <Typography.Title level={4} style={{ margin: 0 }}>
                FDE 总控台
              </Typography.Title>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                FDE Ops · 厂商多租户与模型网关总控
              </Typography.Text>
            </div>
          </div>

          {error && <Alert type="error" showIcon message={error} />}

          <Form
            layout="vertical"
            initialValues={{ username: defaultCreds.username, password: defaultCreds.password }}
            onFinish={handleFinish}
            requiredMark={false}
          >
            <Form.Item
              label="管理员账号"
              name="username"
              rules={[{ required: true, message: '请输入管理员账号' }]}
            >
              <Input
                size="large"
                prefix={<User size={15} color="#94a3b8" />}
                placeholder="请输入管理员账号"
                autoComplete="username"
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
            <Form.Item style={{ marginBottom: 0, marginTop: 8 }}>
              <Button
                type="primary"
                htmlType="submit"
                size="large"
                block
                loading={submitting}
              >
                登录总控台
              </Button>
            </Form.Item>
          </Form>
        </Space>
      </Card>
    </div>
  );
}
