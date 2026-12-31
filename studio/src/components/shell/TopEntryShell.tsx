import React from 'react';
import type { StudioAuthSession } from '../../auth/studioAuth';
import type { TenantProfile, TopEntryTab } from '../../types/workbench';

export interface TopEntryShellProps {
  tenants: TenantProfile[];
  activeTenant: TenantProfile;
  activeEntry: TopEntryTab;
  authSession: StudioAuthSession | null;
  pendingSwitchTenant?: TenantProfile | null;
  onSelectEntry: (entry: TopEntryTab) => void;
  onRequestSwitchTenant: (tenantId: string) => void;
  onConfirmSwitchTenant?: (saveDraftFirst: boolean) => void;
  onCancelSwitchTenant?: () => void;
  onOpenAuth: () => void;
  onLogout?: () => void;
  onOpenBizPackWorkbench?: () => void;
  children: React.ReactNode;
}

export const TopEntryShell: React.FC<TopEntryShellProps> = ({
  tenants,
  activeTenant,
  activeEntry,
  authSession,
  pendingSwitchTenant = null,
  onSelectEntry,
  onRequestSwitchTenant,
  onConfirmSwitchTenant,
  onCancelSwitchTenant,
  onOpenAuth,
  onLogout,
  onOpenBizPackWorkbench,
  children,
}) => {
  const realTenants = tenants.filter((t) => t.tenantId !== 'tenant_default' || !authSession);
  const showTenantSwitcher = realTenants.length > 1;

  return (
    <div
      className="workbench-shell"
      data-testid="top-entry-shell"
      data-tenant-id={activeTenant.tenantId}
      style={{ minHeight: '100vh', background: 'var(--bg)', color: 'var(--text)' }}
    >
      <header
        className="topbar"
        data-testid="top-entry-header"
        style={{
          padding: '10px 20px',
          position: 'sticky',
          top: 0,
          zIndex: 30,
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          gap: 16,
        }}
      >
        {/* Left: Brand + Company Tenant Switcher */}
        <div style={{ display: 'flex', alignItems: 'center', gap: 14, flexWrap: 'wrap' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <img
              src={`${import.meta.env.BASE_URL}icon.svg`}
              alt="FDE Studio"
              width={32}
              height={32}
              style={{ display: 'block', borderRadius: 8 }}
            />
            <strong style={{ fontSize: 16, letterSpacing: '0.01em' }}>FDE Studio</strong>
          </div>

          {showTenantSwitcher ? (
            <label
              style={{
                flexDirection: 'row',
                alignItems: 'center',
                gap: 6,
                margin: 0,
              }}
            >
              <span className="small muted">当前公司</span>
              <select
                aria-label="切换公司租户"
                data-testid="tenant-switcher"
                value={activeTenant.tenantId}
                onChange={(e) => onRequestSwitchTenant(e.target.value)}
                style={{ width: 'auto', minWidth: 168 }}
              >
                {realTenants.map((tenant) => (
                  <option key={tenant.tenantId} value={tenant.tenantId}>
                    {tenant.tenantName} ({tenant.tenantId})
                  </option>
                ))}
              </select>
            </label>
          ) : (
            <span className="pill pill-info" data-testid="active-company-badge">
              🏢 {activeTenant.tenantName}
            </span>
          )}
        </div>

        {/* Center: STRICTLY 2 Top-Level Entries (项目管理 & 公司知识库) */}
        <nav
          aria-label="一级导航"
          data-testid="top-entry-nav"
          style={{ display: 'flex', alignItems: 'center', gap: 8 }}
        >
          <button
            type="button"
            data-testid="top-entry-projects"
            aria-current={activeEntry === 'projects' ? 'page' : undefined}
            className={activeEntry === 'projects' ? '' : 'btn-secondary'}
            onClick={() => onSelectEntry('projects')}
          >
            项目管理
          </button>
          <button
            type="button"
            data-testid="top-entry-global-kb"
            aria-current={activeEntry === 'global_kb' ? 'page' : undefined}
            className={activeEntry === 'global_kb' ? '' : 'btn-secondary'}
            onClick={() => onSelectEntry('global_kb')}
          >
            公司知识库
          </button>
        </nav>

        {/* Right: Auth status & settings */}
        <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
          {onOpenBizPackWorkbench && (
            <button
              type="button"
              className="btn-sm"
              data-testid="top-entry-bizpack-v2"
              onClick={onOpenBizPackWorkbench}
            >
              BizPack v0.2 研发台
            </button>
          )}
          {!authSession ? (
            <>
              <span className="pill pill-warn" data-testid="auth-status-badge">
                未登录中台
              </span>
              <button
                type="button"
                className="btn-secondary btn-sm"
                data-testid="top-entry-auth-btn"
                onClick={onOpenAuth}
              >
                登录中台
              </button>
            </>
          ) : (
            <>
              <span className="pill pill-ok" data-testid="auth-status-badge">
                {authSession.user?.display_name ||
                  authSession.user?.email ||
                  activeTenant.displayName ||
                  '令牌直连'}{' '}
                · {authSession.user?.role || activeTenant.role || 'fde_developer'}
              </span>
              {onLogout && (
                <button
                  type="button"
                  className="btn-secondary btn-sm"
                  data-testid="top-entry-logout-btn"
                  onClick={onLogout}
                >
                  退出登录
                </button>
              )}
            </>
          )}
        </div>
      </header>

      <main style={{ flex: 1, padding: '20px 24px', maxWidth: 1380, width: '100%', margin: '0 auto' }}>
        {children}
      </main>

      {/* Unsaved L3 Draft Dirty Prompt before Switching Company Tenant */}
      {pendingSwitchTenant && (
        <div
          className="modal-backdrop"
          role="dialog"
          aria-modal="true"
          aria-label="切换公司租户未保存提示"
          data-testid="tenant-switch-dirty-modal"
        >
          <div className="modal-panel" style={{ maxWidth: 500 }}>
            <h3 style={{ margin: 0 }}>检测到未保存的节点精编草稿</h3>
            <p className="small muted" style={{ margin: 0 }}>
              即将从「{activeTenant.tenantName}」切换至「{pendingSwitchTenant.tenantName}」。
              切换后会彻底清空当前公司的内存缓存与工作态，防止跨公司数据串库。
            </p>
            <div className="button-strip" style={{ justifyContent: 'flex-end' }}>
              <button
                type="button"
                className="btn-secondary"
                data-testid="tenant-switch-cancel-btn"
                onClick={onCancelSwitchTenant}
              >
                取消
              </button>
              <button
                type="button"
                className="btn-danger"
                data-testid="tenant-switch-discard-btn"
                onClick={() => onConfirmSwitchTenant?.(false)}
              >
                丢弃改动并切换
              </button>
              <button
                type="button"
                data-testid="tenant-switch-save-btn"
                onClick={() => onConfirmSwitchTenant?.(true)}
              >
                自动落盘并切换
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
