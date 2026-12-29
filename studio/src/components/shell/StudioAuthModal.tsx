import React, { useState } from 'react';
import {
  StudioAuthError,
  type StudioAuthClient,
  type StudioAuthSession,
} from '../../auth/studioAuth';

export interface StudioAuthModalProps {
  open: boolean;
  /** 'page' renders a full-screen startup login view; 'modal' renders an overlay dialog. */
  variant?: 'modal' | 'page';
  initialHubUrl: string;
  initialToken?: string;
  client: StudioAuthClient;
  onClose: () => void;
  onAuthenticated: (session: StudioAuthSession) => void;
  onSkipOffline?: () => void;
}

export function resolveDefaultDevCredentials(
  isDev: boolean = Boolean(import.meta.env.DEV),
  mode: string = String(import.meta.env.MODE ?? ''),
): { email: string; password: string } {
  if (!isDev || mode === 'test') {
    return { email: '', password: '' };
  }
  return {
    email: String(import.meta.env.VITE_DEV_EMAIL || 'fed-test1@qq.com'),
    password: String(import.meta.env.VITE_DEV_PASSWORD || 'FdeDev123456!'),
  };
}

export const StudioAuthModal: React.FC<StudioAuthModalProps> = ({
  open,
  variant = 'modal',
  initialHubUrl,
  initialToken = '',
  client,
  onClose,
  onAuthenticated,
  onSkipOffline,
}) => {
  const defaultCreds = resolveDefaultDevCredentials();
  const [tab, setTab] = useState<'password' | 'token'>('password');
  const [hubUrl, setHubUrl] = useState(initialHubUrl);
  const [tenantId, setTenantId] = useState('');
  const [requireTenant, setRequireTenant] = useState(false);
  const [email, setEmail] = useState(defaultCreds.email);
  const [password, setPassword] = useState(defaultCreds.password);
  const [devToken, setDevToken] = useState(initialToken);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (!open) return null;

  const isPage = variant === 'page';

  const handlePasswordSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setSubmitting(true);
    setError(null);
    try {
      const session = await client.loginWithPassword({
        hubUrl,
        tenantId: tenantId.trim() || undefined,
        email,
        password,
      });
      onAuthenticated(session);
      onClose();
    } catch (err) {
      if (err instanceof StudioAuthError && err.code === 'tenant_required') {
        setRequireTenant(true);
      }
      setError(err instanceof Error ? err.message : '登录失败');
    } finally {
      setSubmitting(false);
    }
  };

  const handleTokenSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    try {
      const session = client.connectWithToken(hubUrl, devToken);
      onAuthenticated(session);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '连接失败');
    }
  };

  const containerStyle: React.CSSProperties = isPage
    ? {
        minHeight: '100vh',
        width: '100%',
        display: 'grid',
        placeItems: 'center',
        padding: 24,
        background:
          'radial-gradient(circle at 18% 18%, #1e3a8a 0%, #0f172a 58%, #020617 100%)',
      }
    : {
        position: 'fixed',
        inset: 0,
        background: 'rgba(2, 6, 23, 0.72)',
        display: 'grid',
        placeItems: 'center',
        zIndex: 100,
        padding: 20,
      };

  return (
    <div
      role={isPage ? 'main' : 'dialog'}
      aria-modal={isPage ? undefined : true}
      aria-label="登录 FDE Studio"
      data-testid={isPage ? 'studio-login-page' : 'studio-auth-modal'}
      style={containerStyle}
    >
      <div
        className="card"
        style={{
          width: '100%',
          maxWidth: 440,
          padding: 28,
          display: 'flex',
          flexDirection: 'column',
          gap: 16,
          boxShadow: isPage ? '0 24px 64px rgba(0, 0, 0, 0.48)' : undefined,
        }}
      >
        <div className="card-header-row" style={{ marginBottom: 0 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
            <img
              src={`${import.meta.env.BASE_URL}icon.svg`}
              alt="FDE Studio"
              width={40}
              height={40}
              style={{ borderRadius: 10, display: 'block', flexShrink: 0 }}
            />
            <div>
              <h1 style={{ margin: 0, fontSize: 18 }}>FDE 研发台 · Studio</h1>
              <p className="muted small" style={{ margin: '2px 0 0 0' }}>
                请先登录 FDE 中台（仅限开发者或主管理员）
              </p>
            </div>
          </div>
          {!isPage && (
            <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
              关闭
            </button>
          )}
        </div>

        <div style={{ display: 'flex', gap: 8 }}>
          <button
            type="button"
            data-testid="studio-auth-tab-password"
            className={tab === 'password' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => {
              setTab('password');
              setError(null);
            }}
          >
            账号密码登录
          </button>
          <button
            type="button"
            data-testid="studio-auth-tab-token"
            className={tab === 'token' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => {
              setTab('token');
              setError(null);
            }}
          >
            开发者令牌直连
          </button>
        </div>

        {error && (
          <div
            className="pill pill-danger"
            role="alert"
            style={{ borderRadius: 8, padding: '8px 12px' }}
          >
            {error}
          </div>
        )}

        {tab === 'password' ? (
          <form
            onSubmit={(e) => void handlePasswordSubmit(e)}
            style={{ display: 'flex', flexDirection: 'column', gap: 12 }}
          >
            <label>
              <span>FDE 统一入口地址（默认本地 Nginx 127.0.0.1）</span>
              <input
                type="text"
                data-testid="studio-auth-hub-url"
                value={hubUrl}
                onChange={(e) => setHubUrl(e.target.value)}
                placeholder="http://127.0.0.1"
                required
              />
            </label>
            <label>
              <span>企业租户 ID {requireTenant ? '（必填）' : '（可选）'}</span>
              <input
                type="text"
                data-testid="studio-auth-tenant-id"
                value={tenantId}
                onChange={(e) => setTenantId(e.target.value)}
                placeholder={requireTenant ? '请输入对应的租户 ID' : '单租户可留空'}
                required={requireTenant}
              />
            </label>
            <label>
              <span>工作邮箱</span>
              <input
                type="email"
                data-testid="studio-auth-email"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                placeholder="dev@company.com"
                required
              />
            </label>
            <label>
              <span>密码</span>
              <input
                type="password"
                data-testid="studio-auth-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="请输入密码"
                required
              />
            </label>
            <button
              type="submit"
              data-testid="studio-auth-submit-btn"
              disabled={submitting}
            >
              {submitting ? '登录中...' : '登录并进入工作台'}
            </button>
          </form>
        ) : (
          <form
            onSubmit={handleTokenSubmit}
            style={{ display: 'flex', flexDirection: 'column', gap: 12 }}
          >
            <label>
              <span>FDE 统一入口地址（默认本地 Nginx 127.0.0.1）</span>
              <input
                type="text"
                value={hubUrl}
                onChange={(e) => setHubUrl(e.target.value)}
                placeholder="http://127.0.0.1"
                required
              />
            </label>
            <label>
              <span>开发者令牌（fdetok_*）</span>
              <input
                type="password"
                data-testid="studio-auth-token"
                value={devToken}
                onChange={(e) => setDevToken(e.target.value)}
                placeholder="fdetok_..."
                autoComplete="off"
                required
              />
            </label>
            <button type="submit" data-testid="studio-auth-token-connect-btn">
              使用令牌连接并进入
            </button>
          </form>
        )}

        {isPage && onSkipOffline && (
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="studio-skip-offline-btn"
            onClick={onSkipOffline}
            style={{ alignSelf: 'center', border: 'none', background: 'transparent' }}
          >
            暂不登录，离线打开本地项目
          </button>
        )}
      </div>
    </div>
  );
};
