import { useId, useState, type FormEvent } from 'react';
import { AlertCircle, Lock, LogIn, ShieldCheck } from 'lucide-react';
import {
  loginEmployee,
  type AgentAuthClientOptions,
  type AgentAuthUser,
  type LoginEmployeeParams,
} from '../../api/agentAuthClient';
import '../../styles/agentAuth.css';

export interface AgentLoginPanelProps {
  onSuccess: (user: AgentAuthUser) => void;
  loginFn?: (params: LoginEmployeeParams) => Promise<AgentAuthUser>;
  authOptions?: AgentAuthClientOptions;
  allowDevQuickLogin?: boolean;
  subtitle?: string;
}

function buildLoginPayload(account: string, password: string): LoginEmployeeParams {
  const trimmed = account.trim();
  if (trimmed.includes('@')) {
    return password ? { email: trimmed, password } : { email: trimmed };
  }
  if (password) {
    return { email: trimmed, user_id: trimmed, password };
  }
  return { user_id: trimmed };
}

export function AgentLoginPanel({
  onSuccess,
  loginFn,
  authOptions,
  allowDevQuickLogin,
  subtitle = '使用企业员工账号登录，服务端通过 HttpOnly 安全 Cookie 维护会话',
}: AgentLoginPanelProps) {
  const accountId = useId();
  const passwordId = useId();
  const [account, setAccount] = useState('');
  const [password, setPassword] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const showDevQuickLogin = allowDevQuickLogin ?? Boolean(import.meta.env?.DEV);
  const iconSrc = `${import.meta.env.BASE_URL}icon.svg`;

  const executeLogin = async (params: LoginEmployeeParams) => {
    setSubmitting(true);
    setErrorMsg(null);
    try {
      const user = loginFn
        ? await loginFn(params)
        : await loginEmployee(params, authOptions);
      onSuccess(user);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '登录失败，请检查账号或密码');
    } finally {
      setSubmitting(false);
    }
  };

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!account.trim()) {
      setErrorMsg('请输入企业邮箱或员工账号');
      return;
    }
    void executeLogin(buildLoginPayload(account, password));
  };

  const handleDevQuickLogin = () => {
    void executeLogin({
      user_id: 'emp_dev_001',
      display_name: '本地开发员工',
    });
  };

  return (
    <div className="auth-gate-shell" data-testid="agent-login-panel">
      <section className="auth-login-card" aria-labelledby="agent-login-heading">
        <div className="auth-login-brand">
          <img
            src={iconSrc}
            alt=""
            width={40}
            height={40}
            style={{ display: 'block', borderRadius: 10, flexShrink: 0 }}
          />
          <div>
            <h1 id="agent-login-heading" className="auth-login-title">
              登录 FDE 助理
            </h1>
            <p className="auth-login-subtitle">{subtitle}</p>
          </div>
        </div>

        <form className="auth-login-form" onSubmit={handleSubmit} noValidate>
          <div className="auth-field">
            <label htmlFor={accountId}>企业邮箱 / 员工账号</label>
            <input
              id={accountId}
              name="account"
              type="text"
              autoComplete="username"
              placeholder="例如：lin.qing@corp.example 或 emp_001"
              value={account}
              disabled={submitting}
              onChange={(e) => setAccount(e.target.value)}
              required
            />
          </div>

          <div className="auth-field">
            <label htmlFor={passwordId}>登录密码</label>
            <input
              id={passwordId}
              name="password"
              type="password"
              autoComplete="current-password"
              placeholder="请输入企业账号密码"
              value={password}
              disabled={submitting}
              onChange={(e) => setPassword(e.target.value)}
            />
          </div>

          {errorMsg && (
            <div className="auth-error-alert" role="alert" data-testid="agent-login-error">
              <AlertCircle size={15} aria-hidden="true" />
              <span>{errorMsg}</span>
            </div>
          )}

          <button
            type="submit"
            className="auth-submit-btn"
            disabled={submitting || !account.trim()}
            data-testid="agent-login-submit"
          >
            <LogIn size={15} aria-hidden="true" />
            <span>{submitting ? '正在登录...' : '登录'}</span>
          </button>
        </form>

        {showDevQuickLogin && (
          <div className="auth-dev-box">
            <button
              type="button"
              className="auth-dev-btn"
              disabled={submitting}
              onClick={handleDevQuickLogin}
              data-testid="agent-dev-quick-login"
            >
              本地开发快速登录（emp_dev_001）
            </button>
          </div>
        )}

        <div className="auth-security-note">
          <ShieldCheck size={14} aria-hidden="true" />
          <Lock size={13} aria-hidden="true" />
          <span>零本地明文凭据 · 会话仅存服务端 HttpOnly Cookie</span>
        </div>
      </section>
    </div>
  );
}
