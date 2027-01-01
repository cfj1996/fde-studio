import {
  BookOpen,
  Boxes,
  ClipboardCheck,
  FileSearch,
  ShieldAlert,
  UserPlus,
  Users,
  Wallet,
} from 'lucide-react';
import type { BizRuntimeClient } from '../api/bizRuntimeClient';
import type { ControlPlaneClient } from '../api/controlClient';
import type { HubStatusSummaryDTO } from '../api/types';
import { useI18n } from '../i18n';
import { AccountsPage } from '../pages/AccountsPage';
import { IdentityOpsPage } from '../pages/IdentityOpsPage';
import { KnowledgeBasePage } from '../pages/KnowledgeBasePage';
import { BizAuditPage } from '../pages/biz/BizAuditPage';
import { BizEnvOAuthPage } from '../pages/biz/BizEnvOAuthPage';
import { BizKillSwitchPage } from '../pages/biz/BizKillSwitchPage';
import { BizPacksPage } from '../pages/biz/BizPacksPage';
import { ReleaseApprovalPage } from '../pages/biz/ReleaseApprovalPage';
import { BillingCenterPage } from '../pages/billing/BillingCenterPage';

export type WorkspaceTab =
  | 'biz-packs'
  | 'biz-releases'
  | 'biz-env-oauth'
  | 'biz-kill-switch'
  | 'biz-audit'
  | 'billing'
  | 'knowledge'
  | 'accounts'
  | 'identity';

export const VALID_HUB_TABS: WorkspaceTab[] = [
  'biz-packs',
  'biz-releases',
  'biz-env-oauth',
  'biz-kill-switch',
  'biz-audit',
  'billing',
  'knowledge',
  'accounts',
  'identity',
];

export function readHubTabFromHash(fallback: WorkspaceTab): WorkspaceTab {
  if (typeof window === 'undefined') return fallback;
  const raw = window.location.hash.replace(/^#\/?/, '').split('?')[0] as WorkspaceTab;
  if (raw === 'biz-env-oauth') return 'biz-packs';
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
  pendingReleaseCount?: number;
  onSelectTab: (tab: WorkspaceTab) => void;
}

export function HubSidebarNav({
  activeTab,
  status,
  pendingReleaseCount = 0,
  onSelectTab,
}: HubSidebarNavProps) {
  const { t } = useI18n();
  return (
    <nav className="sidebar-nav">
      <NavButton active={activeTab === 'biz-packs'} onClick={() => onSelectTab('biz-packs')}>
        <Boxes size={16} />
        <span>业务包与环境发布</span>
      </NavButton>
      <NavButton active={activeTab === 'biz-releases'} onClick={() => onSelectTab('biz-releases')}>
        <ClipboardCheck size={16} />
        <span>发布审核</span>
        {pendingReleaseCount > 0 && (
          <span className="nav-badge warn" data-testid="nav-pending-releases-badge">
            {pendingReleaseCount}
          </span>
        )}
      </NavButton>
      <NavButton active={activeTab === 'biz-kill-switch'} onClick={() => onSelectTab('biz-kill-switch')}>
        <ShieldAlert size={16} />
        <span>熔断与漂移</span>
        {status && status.activeKillSwitches > 0 && (
          <span className="nav-badge danger">{status.activeKillSwitches}</span>
        )}
      </NavButton>
      <NavButton active={activeTab === 'biz-audit'} onClick={() => onSelectTab('biz-audit')}>
        <FileSearch size={16} />
        <span>两阶段审计</span>
      </NavButton>
      <NavButton active={activeTab === 'billing'} onClick={() => onSelectTab('billing')}>
        <Wallet size={16} />
        <span>账单与额度</span>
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
  onReleasesChanged?: () => void;
}

export function HubWorkspaceContent({
  activeTab,
  client,
  bizClient,
  authToken,
  mode,
  onDataMutated,
  onReleasesChanged,
}: HubWorkspaceContentProps) {
  return (
    <main className="workspace-body">
      {activeTab === 'biz-packs' && (
        <BizPacksPage client={bizClient} onReleasesChanged={onReleasesChanged} />
      )}
      {activeTab === 'biz-releases' && (
        <ReleaseApprovalPage client={bizClient} onReleasesChanged={onReleasesChanged} />
      )}
      {activeTab === 'biz-env-oauth' && <BizEnvOAuthPage client={bizClient} />}
      {activeTab === 'biz-kill-switch' && <BizKillSwitchPage client={bizClient} />}
      {activeTab === 'biz-audit' && <BizAuditPage client={bizClient} />}
      {activeTab === 'billing' && (
        <BillingCenterPage accessToken={authToken === 'bypass' ? null : authToken} mode={mode} />
      )}
      {activeTab === 'knowledge' && <KnowledgeBasePage client={client} onDataMutated={onDataMutated} />}
      {activeTab === 'accounts' && (
        <AccountsPage accessToken={authToken === 'bypass' ? null : authToken} mode={mode} />
      )}
      {activeTab === 'identity' && <IdentityOpsPage client={client} onDataMutated={onDataMutated} />}
    </main>
  );
}
