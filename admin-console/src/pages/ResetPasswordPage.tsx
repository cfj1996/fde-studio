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
  Typography,
} from 'antd';
import { Lock } from 'lucide-react';

interface ResetPreview {
  reset_id: string;
  tenant_id: string;
  email: string;
  expires_at: string;
}

export interface ResetPasswordPageProps {
  resetId: string;
  token: string;
  onDone: (info?: { tenantId?: string; email?: string }) => void;
}

export function ResetPasswordPage({
  resetId,
  token,
  onDone,
}: ResetPasswordPageProps) {
  const [checking, setChecking] = useState(true);
  const [preview, setPreview] = useState<ResetPreview | null>(null);
  const [invalidReason, setInvalidReason] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState(false);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      setChecking(true);
      setInvalidReason(null);
      try {
        const qs = new URLSearchParams({ reset_id: resetId, token });
        const resp = await fetch(`/hub/api/api/v1/auth/password/reset/inspect?${qs.toString()}`);
        const data = await resp.json().catch(() => ({}));
        if (cancelled) return;
        if (!resp.ok) {
          setInvalidReason(
            data?.error?.message ?? '密码重置链接无效、已过期或已使用，请联系管理员重新生成。',
          );
          return;
        }
        setPreview(data as ResetPreview);
      } catch {
        if (!cancelled) {
          setInvalidReason('无法校验重置链接，请确认 FDE 中台后端已启动。');
        }
      } finally {
        if (!cancelled) setChecking(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [resetId, token]);

  const handleFinish = async (values: {
    new_password: string;
    confirm_password: string;
  }) => {
    if (values.new_password !== values.confirm_password) {
      setError('两次输入的新密码不一致');
      return;
    }
    setSubmitting(true);
    setError(null);
    try {
      const resp = await fetch('/hub/api/api/v1/auth/password/reset/confirm', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          reset_id: resetId,
          token,
          new_password: values.new_password,
        }),
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) {
        setError(data?.error?.message ?? '密码重置失败，请重试');
        return;
      }
      setDone(true);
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
          <Space orientation="vertical" size={16} style={{ padding: '24px 0' }}>
            <Spin size="large" />
            <Typography.Text type="secondary">正在校验密码重置链接...</Typography.Text>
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
            title="重置链接不可用"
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

  if (done) {
    return (
      <div style={containerStyle}>
        <Card style={{ width: '100%', maxWidth: 440, borderRadius: 14 }}>
          <Result
            status="success"
            title="密码重置成功"
            subTitle="您的新密码已生效，历史活跃设备会话已全部安全下线，请使用新密码重新登录。"
            extra={
              <Button
                type="primary"
                size="large"
                onClick={() =>
                  onDone({ tenantId: preview?.tenant_id, email: preview?.email })
                }
              >
                前往登录
              </Button>
            }
          />
        </Card>
      </div>
    );
  }

  return (
    <div style={containerStyle}>
      <Card
        style={{ width: '100%', maxWidth: 440, borderRadius: 14 }}
        styles={{ body: { padding: 32 } }}
      >
        <Space orientation="vertical" size={18} style={{ width: '100%' }}>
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
                重置登录密码
              </Typography.Title>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                设置新密码后，所有旧设备会话将立即下线
              </Typography.Text>
            </div>
          </div>

          {preview && (
            <Descriptions size="small" column={1} bordered>
              <Descriptions.Item label="账号邮箱">{preview.email}</Descriptions.Item>
              <Descriptions.Item label="租户 ID">{preview.tenant_id}</Descriptions.Item>
              <Descriptions.Item label="链接有效期至">
                {new Date(preview.expires_at).toLocaleString('zh-CN')}
              </Descriptions.Item>
            </Descriptions>
          )}

          {error && <Alert type="error" showIcon title={error} />}

          <Form layout="vertical" onFinish={handleFinish} requiredMark={false}>
            <Form.Item
              label="新密码"
              name="new_password"
              rules={[
                { required: true, message: '请输入新密码' },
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
              label="确认新密码"
              name="confirm_password"
              dependencies={['new_password']}
              rules={[
                { required: true, message: '请再次输入新密码' },
                ({ getFieldValue }) => ({
                  validator(_, value) {
                    if (!value || getFieldValue('new_password') === value) {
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
                placeholder="再次输入新密码"
                autoComplete="new-password"
              />
            </Form.Item>
            <Button type="primary" htmlType="submit" size="large" block loading={submitting}>
              确认重置密码
            </Button>
          </Form>
        </Space>
      </Card>
    </div>
  );
}
