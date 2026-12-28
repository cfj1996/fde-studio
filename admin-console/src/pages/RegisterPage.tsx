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
  Steps,
  Typography,
  message,
} from 'antd';
import { ArrowRight, Building2, Copy, Lock, Mail, User } from 'lucide-react';

interface RegPreview {
  reg_id: string;
  company_name: string;
  email: string;
  status: string;
  expires_at: string;
}

export interface RegisterPageProps {
  /** When provided, jumps directly to Step 2 (complete registration via one-time link). */
  initialRegId?: string;
  initialToken?: string;
  onBackToLogin: () => void;
}

export function RegisterPage({
  initialRegId,
  initialToken,
  onBackToLogin,
}: RegisterPageProps) {
  const [regId, setRegId] = useState(initialRegId ?? '');
  const [token, setToken] = useState(initialToken ?? '');
  const isCompleteMode = Boolean(regId && token);

  // Step 1: register (company_name + email) -> one-time register link
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [issuedLink, setIssuedLink] = useState<{
    regId: string;
    token: string;
    url: string;
    companyName: string;
    email: string;
  } | null>(null);

  // Step 2: inspect link -> complete registration -> pending_review
  const [checking, setChecking] = useState(false);
  const [preview, setPreview] = useState<RegPreview | null>(null);
  const [invalidReason, setInvalidReason] = useState<string | null>(null);
  const [completed, setCompleted] = useState<{
    companyName: string;
    email: string;
  } | null>(null);

  useEffect(() => {
    if (!isCompleteMode) return;
    let cancelled = false;
    (async () => {
      setChecking(true);
      setInvalidReason(null);
      try {
        const qs = new URLSearchParams({ reg_id: regId, token });
        const resp = await fetch(`/ops/api/platform/v1/registrations/inspect?${qs.toString()}`);
        const data = await resp.json().catch(() => ({}));
        if (cancelled) return;
        if (!resp.ok) {
          setInvalidReason(
            data?.error?.message ?? '注册链接无效、已过期或已提交注册，请重新登记或联系平台运营重发。',
          );
          return;
        }
        setPreview(data as RegPreview);
      } catch {
        if (!cancelled) {
          setInvalidReason('无法校验注册链接，请确认 FDE 总控台后端（127.0.0.1:8091）已启动。');
        }
      } finally {
        if (!cancelled) setChecking(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [isCompleteMode, regId, token]);

  const handleCreateRegistration = async (values: {
    company_name: string;
    email: string;
  }) => {
    setSubmitting(true);
    setError(null);
    try {
      const resp = await fetch('/ops/api/platform/v1/registrations', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(values),
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) {
        setError(data?.error?.message ?? '登记失败，请检查企业名称与邮箱格式');
        return;
      }
      const fullUrl = `${window.location.origin}${data.register_url}`;
      setIssuedLink({
        regId: data.registration.reg_id,
        token: data.register_token,
        url: fullUrl,
        companyName: data.registration.company_name,
        email: data.registration.email,
      });
    } catch {
      setError('无法连接 FDE 总控台后端（127.0.0.1:8091）');
    } finally {
      setSubmitting(false);
    }
  };

  const handleCompleteRegistration = async (values: {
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
      const resp = await fetch('/ops/api/platform/v1/registrations/complete', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          reg_id: regId,
          token,
          display_name: values.display_name,
          password: values.password,
        }),
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) {
        setError(data?.error?.message ?? '提交注册失败，请重试');
        return;
      }
      setCompleted({
        companyName: data?.registration?.company_name ?? preview?.company_name ?? '',
        email: data?.registration?.email ?? preview?.email ?? '',
      });
    } catch {
      setError('无法连接 FDE 总控台后端（127.0.0.1:8091）');
    } finally {
      setSubmitting(false);
    }
  };

  const copyLink = async (url: string) => {
    try {
      await navigator.clipboard.writeText(url);
      message.success('注册链接已复制');
    } catch {
      message.info('请手动复制链接');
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

  const stepIndex = completed ? 2 : isCompleteMode ? 1 : issuedLink ? 0 : 0;

  return (
    <div style={containerStyle}>
      <Card
        style={{ width: '100%', maxWidth: 500, borderRadius: 14 }}
        styles={{ body: { padding: 32 } }}
      >
        <Space orientation="vertical" size={20} style={{ width: '100%' }}>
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
                企业账号注册
              </Typography.Title>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                登记 → 注册链接 → 完善密码 → 平台审核通过 → 登录
              </Typography.Text>
            </div>
          </div>

          <Steps
            size="small"
            current={stepIndex}
            items={[
              { title: '企业登记' },
              { title: '完善注册' },
              { title: '等待审核' },
              { title: '登录中台' },
            ]}
          />

          {/* Step 2: Completed -> Pending Review */}
          {completed && (
            <Result
              status="success"
              title="注册已提交，等待审核"
              subTitle={`${completed.companyName}（${completed.email}）的账号申请已提交至 FDE 总控台。审核通过后，即可使用注册邮箱与密码登录 FDE 中台。`}
              extra={
                <Button type="primary" size="large" onClick={onBackToLogin}>
                  返回登录页
                </Button>
              }
            />
          )}

          {/* Step 2: Checking link */}
          {!completed && isCompleteMode && checking && (
            <div style={{ textAlign: 'center', padding: '24px 0' }}>
              <Spin size="large" />
              <div style={{ marginTop: 12 }}>
                <Typography.Text type="secondary">正在校验注册链接...</Typography.Text>
              </div>
            </div>
          )}

          {/* Step 2: Invalid link */}
          {!completed && isCompleteMode && !checking && invalidReason && (
            <Result
              status="warning"
              title="注册链接不可用"
              subTitle={invalidReason}
              extra={
                <Space>
                  <Button
                    onClick={() => {
                      setRegId('');
                      setToken('');
                      setInvalidReason(null);
                      setIssuedLink(null);
                    }}
                  >
                    重新登记
                  </Button>
                  <Button type="primary" onClick={onBackToLogin}>
                    返回登录
                  </Button>
                </Space>
              }
            />
          )}

          {/* Step 2: Valid link -> set display_name + password */}
          {!completed && isCompleteMode && !checking && !invalidReason && preview && (
            <Space orientation="vertical" size={16} style={{ width: '100%' }}>
              <Descriptions size="small" column={1} bordered>
                <Descriptions.Item label="企业名称">{preview.company_name}</Descriptions.Item>
                <Descriptions.Item label="管理员邮箱">{preview.email}</Descriptions.Item>
                <Descriptions.Item label="链接有效期至">
                  {new Date(preview.expires_at).toLocaleString('zh-CN')}
                </Descriptions.Item>
              </Descriptions>

              {error && <Alert type="error" showIcon title={error} />}

              <Form layout="vertical" onFinish={handleCompleteRegistration} requiredMark={false}>
                <Form.Item
                  label="负责人姓名 / 显示名称"
                  name="display_name"
                  rules={[{ required: true, message: '请输入负责人姓名' }]}
                >
                  <Input
                    size="large"
                    prefix={<User size={15} color="#94a3b8" />}
                    placeholder="例如：张星云"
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
                <Button type="primary" htmlType="submit" size="large" block loading={submitting}>
                  提交注册并等待审核
                </Button>
              </Form>
            </Space>
          )}

          {/* Step 1: Link issued */}
          {!isCompleteMode && issuedLink && (
            <Space orientation="vertical" size={14} style={{ width: '100%' }}>
              <Alert
                type="success"
                showIcon
                title="登记成功，已生成一次性注册链接"
                description="本期暂未接入邮件发送服务，请保存并打开下方一次性注册链接完成注册（数据库仅存 SHA-256 摘要，关闭后不可再次查看明文）。"
              />
              <Descriptions size="small" column={1} bordered>
                <Descriptions.Item label="企业名称">{issuedLink.companyName}</Descriptions.Item>
                <Descriptions.Item label="联系邮箱">{issuedLink.email}</Descriptions.Item>
              </Descriptions>
              <Input.TextArea value={issuedLink.url} readOnly autoSize={{ minRows: 2 }} />
              <Space style={{ width: '100%', justifyContent: 'space-between' }}>
                <Button icon={<Copy size={14} />} onClick={() => void copyLink(issuedLink.url)}>
                  复制注册链接
                </Button>
                <Button
                  type="primary"
                  icon={<ArrowRight size={14} />}
                  onClick={() => {
                    setRegId(issuedLink.regId);
                    setToken(issuedLink.token);
                  }}
                >
                  立即打开注册链接
                </Button>
              </Space>
            </Space>
          )}

          {/* Step 1: Initial form (company_name + email) */}
          {!isCompleteMode && !issuedLink && (
            <Space orientation="vertical" size={14} style={{ width: '100%' }}>
              {error && <Alert type="error" showIcon title={error} />}
              <Form layout="vertical" onFinish={handleCreateRegistration} requiredMark={false}>
                <Form.Item
                  label="企业名称"
                  name="company_name"
                  rules={[{ required: true, message: '请输入企业名称' }]}
                >
                  <Input
                    size="large"
                    prefix={<Building2 size={15} color="#94a3b8" />}
                    placeholder="例如：星云科技有限公司"
                  />
                </Form.Item>
                <Form.Item
                  label="管理员邮箱"
                  name="email"
                  rules={[
                    { required: true, message: '请输入管理员邮箱' },
                    { type: 'email', message: '请输入有效的邮箱地址' },
                  ]}
                >
                  <Input
                    size="large"
                    prefix={<Mail size={15} color="#94a3b8" />}
                    placeholder="ceo@company.com"
                  />
                </Form.Item>
                <Button type="primary" htmlType="submit" size="large" block loading={submitting}>
                  登记并获取注册链接
                </Button>
              </Form>
              <Button type="link" block onClick={onBackToLogin}>
                已有账号？返回登录
              </Button>
            </Space>
          )}
        </Space>
      </Card>
    </div>
  );
}
