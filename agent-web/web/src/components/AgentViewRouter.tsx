import {
  Clock,
  Home,
  LayoutPanelLeft,
  MessageSquareText,
  Radio,
  ShieldCheck,
} from 'lucide-react';
import { useI18n } from '../i18n';
import type { WorkbenchSnapshot, WorkbenchViewId } from '../types/workbench';

export interface AgentNavRailProps {
  activeView: WorkbenchViewId;
  snapshot: WorkbenchSnapshot;
  pendingCount: number;
  connectedImCount: number;
  onSelectView: (view: WorkbenchViewId) => void;
}

export interface AgentTopBarProps {
  activeView: WorkbenchViewId;
  backendMode: 'live' | 'demo';
}

export function resolveInitialView(explicit?: WorkbenchViewId): WorkbenchViewId {
  if (explicit) return explicit;
  if (typeof window !== 'undefined') {
    const params = new URLSearchParams(window.location.search);
    if (window.location.pathname.includes('/oauth/callback') && params.get('code') && params.get('state')) {
      return 'biz-agent';
    }
    const param = params.get('view');
    if (
      param === 'home' ||
      param === 'biz-agent' ||
      param === 'workspace' ||
      param === 'automations' ||
      param === 'im-channels'
    ) {
      return param;
    }
  }
  return 'home';
}

export function AgentNavRail({
  activeView,
  snapshot,
  pendingCount,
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
        <button type="button" className="wb-nav-btn" aria-current={activeView === 'home' ? 'page' : undefined} onClick={() => onSelectView('home')} data-testid="nav-home">
          <span className="wb-nav-label"><Home size={16} />{t('shell.nav.home')}</span>
          {pendingCount > 0 && <span className="wb-badge wb-badge-warning">{pendingCount}</span>}
        </button>

        <button type="button" className="wb-nav-btn" aria-current={activeView === 'biz-agent' ? 'page' : undefined} onClick={() => onSelectView('biz-agent')} data-testid="nav-biz-agent">
          <span className="wb-nav-label"><MessageSquareText size={16} />业务对话</span>
          <span className="wb-badge wb-badge-info">v0.2</span>
        </button>

        <button type="button" className="wb-nav-btn" aria-current={activeView === 'workspace' ? 'page' : undefined} onClick={() => onSelectView('workspace')} data-testid="nav-workspace">
          <span className="wb-nav-label"><LayoutPanelLeft size={16} />{t('shell.nav.workspace')}</span>
          <span className="wb-badge wb-badge-info">{snapshot.workspaces.length}</span>
        </button>

        <button type="button" className="wb-nav-btn" aria-current={activeView === 'automations' ? 'page' : undefined} onClick={() => onSelectView('automations')} data-testid="nav-automations">
          <span className="wb-nav-label"><Clock size={16} />{t('shell.nav.automations')}</span>
          <span className="wb-badge wb-badge-neutral">{snapshot.automations.length}</span>
        </button>

        <button type="button" className="wb-nav-btn" aria-current={activeView === 'im-channels' ? 'page' : undefined} onClick={() => onSelectView('im-channels')} data-testid="nav-im-channels">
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

export function AgentTopBar({ activeView, backendMode }: AgentTopBarProps) {
  const { locale, setLocale, t } = useI18n();
  const headerInfo =
    activeView === 'biz-agent'
      ? { title: '业务对话（BizPack v0.2）', subtitle: '会话主线 · A2UI 多块合表 · 确认门禁与 OAuth 授权' }
      : activeView === 'home'
        ? { title: t('view.home.title'), subtitle: t('view.home.subtitle') }
        : activeView === 'workspace'
          ? { title: t('view.workspace.title'), subtitle: t('view.workspace.subtitle') }
          : activeView === 'automations'
            ? { title: t('view.automations.title'), subtitle: t('view.automations.subtitle') }
            : { title: t('view.imChannels.title'), subtitle: t('view.imChannels.subtitle') };

  return (
    <header className="wb-topbar">
      <div>
        <h1 className="wb-topbar-title">{headerInfo.title}</h1>
        <div className="wb-muted">{headerInfo.subtitle}</div>
      </div>
      <div className="wb-row">
        <span className="wb-badge wb-badge-neutral" data-testid="backend-mode-badge">
          {backendMode === 'live' ? t('shell.backendLive') : t('shell.backendDemo')}
        </span>
        <span className="wb-badge wb-badge-info">{t('shell.pwaBadge')}</span>
        <div className="wb-lang-switch" role="group" aria-label={t('common.switchLanguage')} data-testid="lang-switcher">
          <button type="button" className="wb-lang-btn" aria-pressed={locale === 'zh-CN'} onClick={() => setLocale('zh-CN')} data-testid="lang-zh-CN">
            {t('common.langZh')}
          </button>
          <button type="button" className="wb-lang-btn" aria-pressed={locale === 'en-US'} onClick={() => setLocale('en-US')} data-testid="lang-en-US">
            {t('common.langEn')}
          </button>
        </div>
      </div>
    </header>
  );
}
