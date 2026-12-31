import React, { useState } from 'react';
import {
  fdeCliV2Bridge,
  type FdeCliV2Bridge,
} from './ipc/fdeCliBridge';
import type { StudioEngineBridge } from './ipc/studioEngineBridge';
import type { BusinessPack, EffectiveStudioPolicy } from './types/packContract';
import type { TenantProfile } from './types/workbench';
import { StudioAuthClient, type StudioAuthSession } from './auth/studioAuth';
import { HubKnowledgeClient } from './ipc/hubKnowledgeClient';
import { DEFAULT_TENANTS } from './state/tenantStore';
import { useWorkspaceAppController } from './hooks/useWorkspaceAppController';
import { useGlobalKnowledgeController } from './hooks/useGlobalKnowledgeController';
import { TopEntryShell } from './components/shell/TopEntryShell';
import { ProjectGridPage } from './components/shell/ProjectGridPage';
import { StudioAuthModal } from './components/shell/StudioAuthModal';
import { FullscreenMapStage } from './components/map/FullscreenMapStage';
import { GlobalKnowledgePage } from './components/kb/GlobalKnowledgePage';
import { BizPackWorkbenchPage } from './bizpack/BizPackWorkbenchPage';
import type { BizPackStudioClient } from './bizpack/bizPackStudioTypes';

export interface AppProps {
  initialPack?: BusinessPack | null;
  initialPackDir?: string;
  initialStudioPolicy?: EffectiveStudioPolicy | null;
  initialTenants?: TenantProfile[];
  requireLogin?: boolean;
  bridge?: FdeCliV2Bridge;
  engineBridge?: StudioEngineBridge;
  bizPackClient?: BizPackStudioClient;
}

export const App: React.FC<AppProps> = ({
  initialPack = null,
  initialPackDir = './packs/order-refund-pack',
  initialStudioPolicy = null,
  initialTenants = DEFAULT_TENANTS,
  requireLogin = false,
  bridge = fdeCliV2Bridge,
  engineBridge: injectedEngineBridge,
  bizPackClient,
}) => {
  const [authClient] = useState(() => new StudioAuthClient());
  const [kbClient] = useState(() => new HubKnowledgeClient(authClient));
  const [authSession, setAuthSession] = useState<StudioAuthSession | null>(null);
  const [offlineBypass, setOfflineBypass] = useState(!requireLogin);
  const [authModalOpen, setAuthModalOpen] = useState(false);
  const [bizPackOpen, setBizPackOpen] = useState(false);

  const ws = useWorkspaceAppController({
    initialPack,
    initialPackDir,
    initialStudioPolicy,
    initialTenants,
    cliBridge: bridge,
    injectedEngineBridge,
  });

  const kb = useGlobalKnowledgeController({
    activeTenant: ws.activeTenant,
    activeEntry: ws.activeEntry,
    authSession,
    kbClient,
    projects: ws.projects,
    activeProjectName: ws.activeProject?.name,
  });

  const handleAuthenticated = (session: StudioAuthSession) => {
    setAuthSession(session);
    setOfflineBypass(false);
    ws.tenantStore.upsertTenant(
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
    setAuthModalOpen(false);
  };

  if (requireLogin && !authSession && !offlineBypass) {
    return (
      <StudioAuthModal
        open
        variant="page"
        initialHubUrl={ws.activeTenant.hubUrl || 'http://127.0.0.1'}
        client={authClient}
        onClose={() => {}}
        onAuthenticated={handleAuthenticated}
      />
    );
  }

  if (bizPackOpen) {
    return (
      <BizPackWorkbenchPage
        client={bizPackClient}
        onBackToLegacy={() => setBizPackOpen(false)}
      />
    );
  }

  if (ws.activeProject && ws.activePack) {
    const currentProject = ws.activeProject;
    return (
      <FullscreenMapStage
        project={currentProject}
        pack={ws.activePack}
        depsLock={ws.depsLock}
        globalDocs={kb.currentGlobalDocs}
        localOverrides={ws.localOverrides}
        studioPolicy={ws.studioPolicy}
        isOffline={!authSession && Boolean(ws.activeTenant.offline)}
        hubUrl={authSession?.hubUrl || ws.activeTenant.hubUrl}
        accessToken={authSession?.accessToken}
        initialViewport={ws.activeViewport}
        initialCenterMode="workbench"
        engineBridge={ws.engineBridge}
        cliBridge={bridge}
        onPackChange={(next) => {
          ws.setActivePack(next);
          if (ws.engineBridge.saveProjectPack) {
            void ws.engineBridge.saveProjectPack(currentProject.packDir, next);
          }
        }}
        onLocalOverridesChange={ws.setLocalOverrides}
        onBackToProjects={() => {
          ws.setActiveProject(null);
          ws.setActivePack(null);
          ws.setActiveEntry('projects');
          void ws.reloadProjects();
        }}
        onOpenGlobalKb={() => {
          ws.setActiveProject(null);
          ws.setActivePack(null);
          ws.setActiveEntry('global_kb');
        }}
        onPromoteToGlobalKb={kb.promoteToGlobalKb}
        onL3DirtyChange={(dirty) => ws.tenantStore.setL3DraftDirty(dirty)}
        onProjectStatsUpdated={(stats) => {
          ws.setActiveProject((prev) => {
            if (
              !prev ||
              (prev.litCount === stats.litCount &&
                prev.totalCount === stats.totalCount &&
                prev.pendingProposalCount === stats.pendingProposals)
            ) {
              return prev;
            }
            return {
              ...prev,
              litCount: stats.litCount,
              totalCount: stats.totalCount,
              pendingProposalCount: stats.pendingProposals,
            };
          });
        }}
      />
    );
  }

  return (
    <>
      <TopEntryShell
        tenants={ws.tenantState.tenants}
        activeTenant={ws.activeTenant}
        activeEntry={ws.activeEntry}
        authSession={authSession}
        pendingSwitchTenant={ws.pendingSwitchTenant}
        onSelectEntry={ws.setActiveEntry}
        onRequestSwitchTenant={(nextId) => ws.tenantStore.requestTenantSwitch(nextId)}
        onConfirmSwitchTenant={(saveFirst) => {
          if (saveFirst && ws.activeProject && ws.activePack && ws.engineBridge.saveProjectPack) {
            void ws.engineBridge.saveProjectPack(ws.activeProject.packDir, ws.activePack);
          }
          ws.tenantStore.confirmPendingSwitch();
        }}
        onCancelSwitchTenant={() => ws.tenantStore.cancelPendingSwitch()}
        onOpenAuth={() => setAuthModalOpen(true)}
        onOpenBizPackWorkbench={() => setBizPackOpen(true)}
        onLogout={() => {
          void authClient.logout().then(() => setAuthSession(null));
        }}
      >
        {ws.activeEntry === 'projects' ? (
          <ProjectGridPage
            tenant={ws.activeTenant}
            projects={ws.projects}
            isOffline={!authSession && Boolean(ws.activeTenant.offline)}
            errorMessage={ws.pageError}
            onCreateProject={async (input) => {
              const { project } = await ws.engineBridge.workspaceCreateProject(input);
              await ws.reloadProjects();
              await ws.handleOpenProject(project);
            }}
            onOpenProject={(proj) => void ws.handleOpenProject(proj)}
            onImportArchive={async (input) => {
              const res = await ws.engineBridge.workspaceImportArchive(input);
              await ws.reloadProjects();
              await ws.handleOpenProject(res.project);
            }}
            onRenameProject={async (projectId, newName) => {
              await ws.engineBridge.workspaceRenameProject(ws.activeTenant.tenantId, projectId, newName);
              await ws.reloadProjects();
            }}
            onRemoveProject={async (projectId) => {
              await ws.engineBridge.workspaceRemoveProject(ws.activeTenant.tenantId, projectId);
              await ws.reloadProjects();
            }}
            onOpenAuth={() => setAuthModalOpen(true)}
          />
        ) : (
          <GlobalKnowledgePage
            tenant={ws.activeTenant}
            docs={kb.currentGlobalDocs}
            drafts={kb.currentGlobalDrafts}
            impacts={kb.impacts}
            isOffline={!authSession && Boolean(ws.activeTenant.offline)}
            apiError={kb.kbApiError}
            onOpenAuth={() => setAuthModalOpen(true)}
            onSubmitDraft={kb.submitDraft}
            onDirectPublish={kb.directPublish}
            onApproveDraft={kb.approveDraft}
            onRejectDraft={kb.rejectDraft}
          />
        )}
      </TopEntryShell>

      <StudioAuthModal
        open={authModalOpen}
        initialHubUrl={ws.activeTenant.hubUrl}
        client={authClient}
        onClose={() => setAuthModalOpen(false)}
        onAuthenticated={handleAuthenticated}
      />
    </>
  );
};

export default App;
