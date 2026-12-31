import {
  Clock,
  LogOut,
  MessageSquareText,
  Radio,
  ShieldCheck,
  UserCheck,
} from 'lucide-react';
import type { AgentAuthUser } from '../api/agentAuthClient';
import { useI18n } from '../i18n';
import type { WorkbenchSnapshot, WorkbenchViewId } from '../types/workbench';
import '../styles/agentAuth.css';

export interface AgentNavRailProps {
  activeView: WorkbenchViewId;
  snapshot: WorkbenchSnapshot;
  connectedImCount: number;
  onSelectView: (view: WorkbenchViewId) => void;
}

export interface AgentUtilityControlsProps {
  backendMode: 'live' | 'demo';
  authUser?: AgentAuthUser | null;
  loggingOut?: boolean;
  onLogout?: () => void;
}

export interface AgentTopBarProps extends AgentUtilityControlsProps {
  activeView: WorkbenchViewId;
}

export function resolveInitialView(explicit?: WorkbenchViewId): WorkbenchViewId {
  if (explicit) return explicit;
  if (typeof window !== 'undefined') {
    const params = new URLSearchParams(window.location.search);
    if (window.location.pathname.includes('/oauth/callback') && params.get('code') && params.get('state')) {
      return 'biz-agent';
    }
    const param = params.get('view');
    if (param === 'biz-agent' || param === 'automations' || param === 'im-channels') {
      return param;
    }
  }
  return 'biz-agent';
}

export function AgentNavRail({
  activeView,
  snapshot,
  connectedImCount,
  onSelectView,
}: AgentNavRailProps) {
  const { t } = useI18n();
  const iconSrc = `${import.meta.env.BASE_URL}icon.svg`;

  return (
    <aside className="wb-rail" aria-label={t('shell.navAriaLabel')}>
      <div className="wb-brand">
        <img
          src={iconSrc}
          alt=""
          width={34}
          height={34}
          style={{ display: 'block', borderRadius: 8, flexShrink: 0 }}
        />
        <div>
          <div className="wb-brand-title">{t('shell.brandTitle')}</div>
          <div className="wb-brand-sub">{t('shell.brandSub')}</div>
        </div>
      </div>

      <nav className="wb-nav">
        <button
          type="button"
          className="wb-nav-btn"
          aria-current={activeView === 'biz-agent' ? 'page' : undefined}
          onClick={() => onSelectView('biz-agent')}
          data-testid="nav-biz-agent"
        >
          <span className="wb-nav-label"><MessageSquareText size={16} />{t('shell.nav.bizAgent')}</span>
        </button>

        <button
          type="button"
          className="wb-nav-btn"
          aria-current={activeView === 'automations' ? 'page' : undefined}
          onClick={() => onSelectView('automations')}
          data-testid="nav-automations"
        >
          <span className="wb-nav-label"><Clock size={16} />{t('shell.nav.automations')}</span>
          <span className="wb-badge wb-badge-neutral">{snapshot.automations.length}</span>
        </button>

        <button
          type="button"
          className="wb-nav-btn"
          aria-current={activeView === 'im-channels' ? 'page' : undefined}
          onClick={() => onSelectView('im-channels')}
          data-testid="nav-im-channels"
        >
          <span className="wb-nav-label"><Radio size={16} />{t('shell.nav.imChannels')}</span>
          <span className="wb-badge wb-badge-success">{connectedImCount}/{snapshot.imChannels.length}</span>
        </button>
      </nav>

      <div className="wb-rail-footer">
        <div className="wb-user-chip">
          <div className="wb-user-name">{snapshot.user.displayName}</div>
          <div className="wb-user-meta">{snapshot.user.roleLabel} · {snapshot.user.storeLabel}</div>
        </div>
        <span className="wb-badge wb-badge-success">
          <ShieldCheck size={12} />
          {t('shell.hubMcpBadge', { scope: snapshot.user.tokenScopeCap })}
        </span>
      </div>
    </aside>
  );
}

export function AgentUtilityControls({
  backendMode,
  authUser,
  loggingOut = false,
  onLogout,
}: AgentUtilityControlsProps) {
  const { locale, setLocale, t } = useI18n();
  return (
    <div className="wb-row">
      {authUser && (
        <div className="wb-auth-bar" data-testid="auth-topbar-controls">
          <span className="wb-badge wb-badge-success" data-testid="auth-user-badge">
            <UserCheck size={12} aria-hidden="true" />
            {authUser.display_name}
          </span>
          {onLogout && (
            <button
              type="button"
              className="wb-logout-btn"
              disabled={loggingOut}
              onClick={onLogout}
              data-testid="auth-logout-btn"
            >
              <LogOut size={12} aria-hidden="true" />
              <span>{loggingOut ? t('shell.auth.loggingOut') : t('shell.auth.logout')}</span>
            </button>
          )}
        </div>
      )}
      <span className="wb-badge wb-badge-neutral" data-testid="backend-mode-badge">
        {backendMode === 'live' ? t('shell.backendLive') : t('shell.backendDemo')}
      </span>
      <div className="wb-lang-switch" role="group" aria-label={t('common.switchLanguage')} data-testid="lang-switcher">
        <button type="button" className="wb-lang-btn" aria-pressed={locale === 'zh-CN'} onClick={() => setLocale('zh-CN')} data-testid="lang-zh-CN">
          {t('common.langZh')}
        </button>
        <button type="button" className="wb-lang-btn" aria-pressed={locale === 'en-US'} onClick={() => setLocale('en-US')} data-testid="lang-en-US">
          {t('common.langEn')}
        </button>
      </div>
    </div>
  );
}

export function AgentTopBar({
  activeView,
  backendMode,
  authUser,
  loggingOut = false,
  onLogout,
}: AgentTopBarProps) {
  const { t } = useI18n();
  const headerInfo =
    activeView === 'biz-agent'
      ? { title: t('view.bizAgent.title'), subtitle: t('view.bizAgent.subtitle') }
      : activeView === 'automations'
        ? { title: t('view.automations.title'), subtitle: t('view.automations.subtitle') }
        : { title: t('view.imChannels.title'), subtitle: t('view.imChannels.subtitle') };

  return (
    <header className="wb-topbar" data-testid="agent-topbar">
      <div>
        <h1 className="wb-topbar-title">{headerInfo.title}</h1>
        <div className="wb-muted">{headerInfo.subtitle}</div>
      </div>
      <AgentUtilityControls
        backendMode={backendMode}
        authUser={authUser}
        loggingOut={loggingOut}
        onLogout={onLogout}
      />
    </header>
  );
}
