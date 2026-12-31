import {
  BookOpen,
  Boxes,
  Cable,
  ClipboardCheck,
  FileSearch,
  KeyRound,
  PackageCheck,
  PowerOff,
  ShieldAlert,
  UserPlus,
  Users,
} from 'lucide-react';
import type { BizRuntimeClient } from '../api/bizRuntimeClient';
import type { ControlPlaneClient } from '../api/controlClient';
import type { HubStatusSummaryDTO } from '../api/types';
import { useI18n } from '../i18n';
import { AccountsPage } from '../pages/AccountsPage';
import { AuditKillSwitchPage } from '../pages/AuditKillSwitchPage';
import { ConnectorsPage } from '../pages/ConnectorsPage';
import { IdentityOpsPage } from '../pages/IdentityOpsPage';
import { KnowledgeBasePage } from '../pages/KnowledgeBasePage';
import { PacksPage } from '../pages/PacksPage';
import { SubmissionsReviewPage } from '../pages/SubmissionsReviewPage';
import { BizAuditPage } from '../pages/biz/BizAuditPage';
import { BizEnvOAuthPage } from '../pages/biz/BizEnvOAuthPage';
import { BizKillSwitchPage } from '../pages/biz/BizKillSwitchPage';
import { BizPacksPage } from '../pages/biz/BizPacksPage';

export type WorkspaceTab =
  | 'connectors'
  | 'submissions'
  | 'packs'
  | 'knowledge'
  | 'identity'
  | 'accounts'
  | 'audit'
  | 'biz-packs'
  | 'biz-env-oauth'
  | 'biz-kill-switch'
  | 'biz-audit';

export const VALID_HUB_TABS: WorkspaceTab[] = [
  'connectors',
  'submissions',
  'packs',
  'knowledge',
  'identity',
  'accounts',
  'audit',
  'biz-packs',
  'biz-env-oauth',
  'biz-kill-switch',
  'biz-audit',
];

export function readHubTabFromHash(fallback: WorkspaceTab): WorkspaceTab {
  if (typeof window === 'undefined') return fallback;
  const raw = window.location.hash.replace(/^#\/?/, '').split('?')[0] as WorkspaceTab;
  return VALID_HUB_TABS.includes(raw) ? raw : fallback;
}

interface NavBtnProps {
  active: boolean;
  onClick: () => void;
  children: React.ReactNode;
}

function NavButton({ active, onClick, children }: NavBtnProps) {
  return (
    <button
      type="button"
      className={`nav-item ${active ? 'active' : ''}`}
      onClick={onClick}
      aria-current={active ? 'page' : undefined}
    >
      {children}
    </button>
  );
}

export interface HubSidebarNavProps {
  activeTab: WorkspaceTab;
  status: HubStatusSummaryDTO | null;
  onSelectTab: (tab: WorkspaceTab) => void;
}

export function HubSidebarNav({ activeTab, status, onSelectTab }: HubSidebarNavProps) {
  const { t } = useI18n();
  return (
    <nav className="sidebar-nav">
      <NavButton active={activeTab === 'connectors'} onClick={() => onSelectTab('connectors')}>
        <Cable size={16} />
        <span>{t('app.nav.connectors')}</span>
        {status && status.openCircuitBreakers > 0 && (
          <span className="nav-badge danger" title={t('app.nav.connectors.cbTooltip')}>
            {t('app.nav.connectors.cbBadge', { count: status.openCircuitBreakers })}
          </span>
        )}
      </NavButton>
      <NavButton active={activeTab === 'submissions'} onClick={() => onSelectTab('submissions')}>
        <ClipboardCheck size={16} />
        <span>{t('app.nav.submissions')}</span>
        {status && (status.pendingSubmissions ?? 0) > 0 && (
          <span className="nav-badge warn" title={t('app.nav.submissions.pendingTooltip')}>
            {status.pendingSubmissions}
          </span>
        )}
      </NavButton>
      <NavButton active={activeTab === 'packs'} onClick={() => onSelectTab('packs')}>
        <PackageCheck size={16} />
        <span>{t('app.nav.packs')}</span>
      </NavButton>
      <NavButton active={activeTab === 'knowledge'} onClick={() => onSelectTab('knowledge')}>
        <BookOpen size={16} />
        <span>{t('app.nav.knowledge')}</span>
      </NavButton>
      <NavButton active={activeTab === 'accounts'} onClick={() => onSelectTab('accounts')}>
        <UserPlus size={16} />
        <span>账号与邀请</span>
      </NavButton>
      <NavButton active={activeTab === 'identity'} onClick={() => onSelectTab('identity')}>
        <Users size={16} />
        <span>{t('app.nav.identity')}</span>
      </NavButton>
      <NavButton active={activeTab === 'audit'} onClick={() => onSelectTab('audit')}>
        <PowerOff size={16} />
        <span>{t('app.nav.audit')}</span>
        {status && (status.lockedManualReviews > 0 || status.activeKillSwitches > 0) && (
          <span className="nav-badge danger">
            {status.lockedManualReviews + status.activeKillSwitches}
          </span>
        )}
      </NavButton>

      <div
        style={{
          marginTop: 10,
          padding: '8px 10px 4px',
          fontSize: 11,
          color: '#94a3b8',
          borderTop: '1px solid #1e293b',
        }}
      >
        BizPack v0.2 运行时
      </div>
      <NavButton active={activeTab === 'biz-packs'} onClick={() => onSelectTab('biz-packs')}>
        <Boxes size={16} />
        <span>业务包与灰度</span>
      </NavButton>
      <NavButton active={activeTab === 'biz-env-oauth'} onClick={() => onSelectTab('biz-env-oauth')}>
        <KeyRound size={16} />
        <span>生产环境与 OAuth</span>
      </NavButton>
      <NavButton active={activeTab === 'biz-kill-switch'} onClick={() => onSelectTab('biz-kill-switch')}>
        <ShieldAlert size={16} />
        <span>熔断与漂移</span>
      </NavButton>
      <NavButton active={activeTab === 'biz-audit'} onClick={() => onSelectTab('biz-audit')}>
        <FileSearch size={16} />
        <span>两阶段审计</span>
      </NavButton>
    </nav>
  );
}

export interface HubWorkspaceContentProps {
  activeTab: WorkspaceTab;
  client: ControlPlaneClient;
  bizClient: BizRuntimeClient;
  authToken: string | null;
  mode: 'live' | 'demo';
  onDataMutated: () => void;
}

export function HubWorkspaceContent({
  activeTab,
  client,
  bizClient,
  authToken,
  mode,
  onDataMutated,
}: HubWorkspaceContentProps) {
  return (
    <main className="workspace-body">
      {activeTab === 'connectors' && <ConnectorsPage client={client} onDataMutated={onDataMutated} />}
      {activeTab === 'submissions' && <SubmissionsReviewPage client={client} onDataMutated={onDataMutated} />}
      {activeTab === 'packs' && <PacksPage client={client} onDataMutated={onDataMutated} />}
      {activeTab === 'knowledge' && <KnowledgeBasePage client={client} onDataMutated={onDataMutated} />}
      {activeTab === 'accounts' && (
        <AccountsPage accessToken={authToken === 'bypass' ? null : authToken} mode={mode} />
      )}
      {activeTab === 'identity' && <IdentityOpsPage client={client} onDataMutated={onDataMutated} />}
      {activeTab === 'audit' && <AuditKillSwitchPage client={client} onDataMutated={onDataMutated} />}
      {activeTab === 'biz-packs' && <BizPacksPage client={bizClient} />}
      {activeTab === 'biz-env-oauth' && <BizEnvOAuthPage client={bizClient} />}
      {activeTab === 'biz-kill-switch' && <BizKillSwitchPage client={bizClient} />}
      {activeTab === 'biz-audit' && <BizAuditPage client={bizClient} />}
    </main>
  );
}
