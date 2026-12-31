import React, { useState } from 'react';
import { StudioAuthClient, type StudioAuthSession } from './auth/studioAuth';
import { BizPackWorkbenchPage } from './bizpack/BizPackWorkbenchPage';
import type { BizPackStudioClient } from './bizpack/bizPackStudioTypes';
import { GlobalKnowledgePage } from './components/kb/GlobalKnowledgePage';
import { StudioAuthModal } from './components/shell/StudioAuthModal';
import { useGlobalKnowledgeController } from './hooks/useGlobalKnowledgeController';
import { HubKnowledgeClient } from './ipc/hubKnowledgeClient';
import { DEFAULT_TENANTS, TenantStore } from './state/tenantStore';
import type { TenantProfile } from './types/workbench';

export interface AppProps {
  initialTenants?: TenantProfile[];
  requireLogin?: boolean;
  bizPackClient?: BizPackStudioClient;
}

export const App: React.FC<AppProps> = ({
  initialTenants = DEFAULT_TENANTS,
  requireLogin = false,
  bizPackClient,
}) => {
  const [authClient] = useState(() => new StudioAuthClient());
  const [kbClient] = useState(() => new HubKnowledgeClient(authClient));
  const [authSession, setAuthSession] = useState<StudioAuthSession | null>(null);
  const [offlineBypass, setOfflineBypass] = useState(!requireLogin);
  const [authModalOpen, setAuthModalOpen] = useState(false);
  const [topView, setTopView] = useState<'workbench' | 'knowledge'>('workbench');

  const [tenantStore] = useState(() => new TenantStore(initialTenants));
  const [activeTenant, setActiveTenant] = useState<TenantProfile>(() =>
    tenantStore.getActiveTenant(),
  );

  const kb = useGlobalKnowledgeController({
    activeTenant,
    activeEntry: topView === 'knowledge' ? 'global_kb' : 'projects',
    authSession,
    kbClient,
    projects: [],
  });

  const handleAuthenticated = (session: StudioAuthSession) => {
    setAuthSession(session);
    setOfflineBypass(false);
    tenantStore.upsertTenant(
      {
        tenantId: session.tenantId,
        tenantName: session.user?.tenant_id || session.tenantId,
        hubUrl: session.hubUrl,
        role: session.user?.role ?? 'fde_developer',
        displayName: session.user?.display_name || session.user?.email,
        offline: false,
      },
      true,
    );
    setActiveTenant(tenantStore.getActiveTenant());
    setAuthModalOpen(false);
  };

  if (requireLogin && !authSession && !offlineBypass) {
    return (
      <StudioAuthModal
        open
        variant="page"
        initialHubUrl={activeTenant.hubUrl || 'http://127.0.0.1'}
        client={authClient}
        onClose={() => {}}
        onAuthenticated={handleAuthenticated}
      />
    );
  }

  const authLabel = authSession
    ? `${authSession.user?.display_name || authSession.user?.email || '已登录'} (${authSession.tenantId})`
    : '登录 Hub';

  return (
    <>
      {topView === 'knowledge' ? (
        <div className="bp-shell" data-testid="studio-global-kb-shell">
          <header className="bp-topbar">
            <div className="bp-topbar-left">
              <img src={`${import.meta.env.BASE_URL}icon.svg`} alt="FDE Studio" width={24} height={24} style={{ borderRadius: 6 }} />
              <span className="bp-topbar-title">FDE Studio</span>
              <span className="bp-brand-divider" aria-hidden="true" />
              <span className="muted small">公司知识库</span>
              <button type="button" className="btn-ghost btn-sm" onClick={() => setTopView('workbench')}>
                返回业务工作台
              </button>
            </div>
            <div className="bp-topbar-right">
              <button type="button" className="btn-ghost btn-sm" onClick={() => setAuthModalOpen(true)}>
                {authLabel}
              </button>
            </div>
          </header>
          <main style={{ flex: 1, minHeight: 0, padding: '20px 24px', overflowY: 'auto' }}>
            <GlobalKnowledgePage
              tenant={activeTenant}
              docs={kb.currentGlobalDocs}
              drafts={kb.currentGlobalDrafts}
              impacts={kb.impacts}
              isOffline={!authSession && Boolean(activeTenant.offline)}
              apiError={kb.kbApiError}
              onSubmitDraft={kb.submitDraft}
              onDirectPublish={kb.directPublish}
              onApproveDraft={kb.approveDraft}
              onRejectDraft={kb.rejectDraft}
              onOpenAuth={() => setAuthModalOpen(true)}
            />
          </main>
        </div>
      ) : (
        <BizPackWorkbenchPage
          client={bizPackClient}
          authClient={authClient}
          isHubAuthenticated={Boolean(authSession)}
          authLabel={authLabel}
          onOpenAuth={() => setAuthModalOpen(true)}
          onOpenKnowledge={() => setTopView('knowledge')}
        />
      )}

      <StudioAuthModal
        open={authModalOpen}
        initialHubUrl={activeTenant.hubUrl || 'http://127.0.0.1'}
        client={authClient}
        onClose={() => setAuthModalOpen(false)}
        onAuthenticated={handleAuthenticated}
      />
    </>
  );
};

export default App;
