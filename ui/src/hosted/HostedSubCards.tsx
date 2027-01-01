import { useState, type FormEvent } from 'react';
import { KeyRound, Lock } from 'lucide-react';
import type { EmployeeLoginPayload } from './h5Auth';

export interface HostedLoginCardProps {
  busy: boolean;
  error?: string | null;
  onSubmit: (payload: EmployeeLoginPayload) => Promise<void> | void;
}

export function HostedLoginCard({ busy, error, onSubmit }: HostedLoginCardProps) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    const trimmedUser = username.trim();
    if (!trimmedUser) return;
    const payload: EmployeeLoginPayload = {
      username: trimmedUser,
      user_id: trimmedUser,
      ...(password ? { password } : {}),
    };
    void onSubmit(payload);
  };

  return (
    <section className="h5-card h5-login-card" data-testid="hosted-login-card" aria-label="员工登录">
      <div className="h5-card-head">
        <Lock size={16} aria-hidden="true" />
        <h2 className="h5-card-title">请先完成员工身份登录</h2>
      </div>
      <p className="h5-card-desc">登录会话采用服务端 HttpOnly Cookie 保护，浏览器不保存任何令牌。</p>
      {error && (
        <div className="h5-alert is-danger" role="alert">
          {error}
        </div>
      )}
      <form className="h5-login-form" onSubmit={handleSubmit}>
        <label className="h5-field">
          <span>员工账号</span>
          <input
            type="text"
            autoComplete="username"
            placeholder="请输入员工账号或邮箱"
            value={username}
            disabled={busy}
            onChange={(e) => setUsername(e.target.value)}
          />
        </label>
        <label className="h5-field">
          <span>密码</span>
          <input
            type="password"
            autoComplete="current-password"
            placeholder="请输入登录密码"
            value={password}
            disabled={busy}
            onChange={(e) => setPassword(e.target.value)}
          />
        </label>
        <button
          type="submit"
          className="h5-btn-primary h5-btn-full"
          disabled={busy || !username.trim()}
        >
          {busy ? '正在登录…' : '登录并继续'}
        </button>
      </form>
    </section>
  );
}

export function HostedOAuthPrompt({
  busy,
  onAuthorize,
}: {
  busy: boolean;
  onAuthorize: () => void;
}) {
  return (
    <section className="h5-card h5-oauth-card" data-testid="hosted-oauth-card">
      <div className="h5-card-head">
        <KeyRound size={16} aria-hidden="true" />
        <h3 className="h5-card-title">需要业务平台 OAuth 授权</h3>
      </div>
      <p className="h5-card-desc">请先完成个人身份 OAuth 授权（凭证仅存服务端），授权完成后自动返回当前页面并继续办理。</p>
      <button type="button" className="h5-btn-primary h5-btn-full" disabled={busy} onClick={onAuthorize}>
        去授权
      </button>
    </section>
  );
}
