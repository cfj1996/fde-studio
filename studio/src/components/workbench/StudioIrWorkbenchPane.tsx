import React from 'react';
import type { BusinessPack } from '../../types/packContract';
import type { StudioIrClient } from '../../ipc/bridge/irClient';
import { WorkbenchTopBar } from './WorkbenchTopBar';
import { EnrolledModulesSidebar } from './EnrolledModulesSidebar';
import { EnrolledRelationsView } from './EnrolledRelationsView';
import { CapabilityDetailDrawer } from './CapabilityDetailDrawer';
import { AgentWorkspacePane } from '../agent/AgentWorkspacePane';
import { EnrollmentDrawer } from '../enrollment/EnrollmentDrawer';
import { ColdCatalogDrawer } from '../enrollment/ColdCatalogDrawer';
import { useIrWorkbenchState } from './useIrWorkbenchState';

export interface StudioIrWorkbenchPaneProps {
  packDir: string;
  namespace: string;
  projectTitle?: string;
  sourcesCount?: number;
  pack: BusinessPack;
  irClient: StudioIrClient;
  refreshToken?: number;
  onOpenTrafficImport: () => void;
  onOpenRelease?: () => void;
  onOpenProposals?: () => void;
  onBackToProjects?: () => void;
  onSwitchToCanvas?: () => void;
  onOpenSimulate?: () => void;
  onOpenCommandPalette?: () => void;
  onOpenSettings?: () => void;
  onDataMutated?: () => void;
}

/**
 * Ultra-Clean 2-Pane Agent-First Studio Workbench (Spec 008):
 * Minimal 48px TopBar + 220px Left Enrolled Modules Sidebar + Centered Agent Chat Stream
 * with clean Inline Action Cards. Technical details stay hidden in slide-over drawers.
 */
export const StudioIrWorkbenchPane: React.FC<StudioIrWorkbenchPaneProps> = ({
  packDir,
  namespace,
  projectTitle,
  sourcesCount,
  pack,
  irClient,
  refreshToken = 0,
  onOpenTrafficImport,
  onOpenRelease,
  onBackToProjects,
  onSwitchToCanvas,
  onOpenSimulate,
  onOpenCommandPalette,
  onOpenSettings,
  onDataMutated,
}) => {
  const wb = useIrWorkbenchState({
    packDir,
    pack,
    irClient,
    refreshToken,
    onDataMutated,
  });

  const resolvedTitle = projectTitle || pack.manifest.name || namespace;

  return (
    <div
      className="studio-light-surface"
      data-testid="studio-ir-workbench-pane"
      style={{
        display: 'flex',
        flexDirection: 'column',
        height: '100%',
        minHeight: 0,
        background: '#f8fafc',
        color: '#0f172a',
      }}
    >
      <WorkbenchTopBar
        projectTitle={resolvedTitle}
        packDir={packDir}
        activeView={wb.activeView}
        sourcesCount={sourcesCount}
        stagingProfile={wb.stagingProfile}
        llmSettings={wb.llmSettings}
        onChangeView={wb.setActiveView}
        onSaveStagingProfile={wb.handleSaveStagingProfile}
        onSaveLlmSettings={wb.handleSaveLlmSettings}
        onOpenTrafficImport={onOpenTrafficImport}
        onOpenColdCatalog={() => void wb.handleOpenColdCatalogDrawer()}
        onOpenManualEnrollment={() =>
          wb.setEnrollDrawer({ open: true, mode: 'new_module', seedUnitIds: [] })
        }
        onOpenRelease={onOpenRelease}
        onBackToProjects={onBackToProjects}
        onSwitchToCanvas={onSwitchToCanvas}
        onOpenSimulate={onOpenSimulate}
        onOpenCommandPalette={onOpenCommandPalette}
        onOpenSettings={onOpenSettings}
      />

      <div style={{ flex: 1, minHeight: 0, display: 'flex', overflow: 'hidden' }}>
        <EnrolledModulesSidebar
          modules={wb.modules}
          coldUnitCount={wb.coldUnitCount}
          coldCatalogCount={wb.coldCatalogCount}
          unresolvedCount={wb.unresolvedCount}
          selectedModuleId={wb.selectedModuleId}
          selectedCapabilityId={wb.detailCapId}
          onSelectModule={(mid) => wb.setSelectedModuleId(mid)}
          onSelectCapability={(mid, cid) => {
            wb.setSelectedModuleId(mid);
            wb.setDetailCapId(cid);
          }}
          onEnrollNewModule={() =>
            wb.setEnrollDrawer({ open: true, mode: 'new_module', seedUnitIds: [] })
          }
          onReEnrollModule={(mid) =>
            wb.setEnrollDrawer({
              open: true,
              mode: 'incremental_add',
              targetModuleId: mid,
              seedUnitIds: [],
            })
          }
          onOpenColdCatalogDrawer={() => void wb.handleOpenColdCatalogDrawer()}
        />

        {wb.activeView === 'relations' ? (
          <div style={{ flex: 1, minWidth: 0, overflowY: 'auto' }}>
            <EnrolledRelationsView
              modules={wb.modules}
              onSelectModule={(mid) => {
                wb.setSelectedModuleId(mid);
                wb.setActiveView('workbench');
              }}
            />
          </div>
        ) : (
          <AgentWorkspacePane
            projectTitle={resolvedTitle}
            catalogSummary={wb.catalogSnap?.summary ?? null}
            candidateUnits={wb.catalogSnap?.items ?? []}
            messages={wb.messages}
            busy={wb.chatBusy}
            stagingProfile={wb.stagingProfile}
            onSendMessage={wb.handleSendAgentMessage}
            onConfirmPostReadOnly={wb.handleAgentConfirmPostReadOnly}
            onToggleInclude={wb.handleAgentToggleInclude}
            onAcceptProposal={wb.handleAgentAcceptProposal}
            onSaveStagingAndRetry={wb.handleAgentSaveStagingAndRetry}
            onOpenFullEnrollmentDrawer={() =>
              wb.setEnrollDrawer({ open: true, mode: 'new_module', seedUnitIds: [] })
            }
            onTriggerRelease={onOpenRelease}
          />
        )}
      </div>

      {wb.detailCapMeta && (
        <CapabilityDetailDrawer
          open={Boolean(wb.detailCapId)}
          packDir={packDir}
          capabilityId={wb.detailCapMeta.capabilityId}
          title={wb.detailCapMeta.name}
          actionKind={wb.detailCapMeta.actionKind}
          initialExecutionMode={wb.detailCapMeta.executionMode}
          initialEvidenceTier={wb.detailCapMeta.evidenceTier}
          upstreamStale={wb.detailCapMeta.driftStatus !== 'clean'}
          stagingProfile={wb.stagingProfile}
          onLoadCapabilityYaml={irClient.irLoadCapabilityYaml}
          onSaveCapabilityYaml={irClient.irSaveCapabilityYaml}
          onRunLiveVerify={(req) => irClient.irLiveVerifyCapability(req)}
          onRunSevenGates={() =>
            irClient.packagerPreflightSevenGates(
              packDir,
              pack.manifest.version || '0.1.0-draft',
              [wb.detailCapMeta!.capabilityId],
            )
          }
          onClose={() => wb.setDetailCapId(null)}
        />
      )}

      <EnrollmentDrawer
        open={wb.enrollDrawer.open}
        packDir={packDir}
        mode={wb.enrollDrawer.mode}
        targetModuleId={wb.enrollDrawer.targetModuleId}
        initialUnitIds={wb.enrollDrawer.seedUnitIds}
        irClient={irClient}
        onClose={() => wb.setEnrollDrawer((prev) => ({ ...prev, open: false }))}
        onAccepted={async (res) => {
          await wb.loadWorkbenchState();
          wb.setSelectedModuleId(res.moduleId);
          wb.setDetailCapId(res.writtenCapabilities[0] ?? null);
          onDataMutated?.();
        }}
      />

      <ColdCatalogDrawer
        open={wb.coldDrawerOpen}
        operations={wb.operations}
        unresolvedCallSites={wb.catalogSnap?.unresolvedCallSites ?? []}
        failedFiles={wb.catalogSnap?.failedFiles ?? []}
        onClose={() => wb.setColdDrawerOpen(false)}
      />
    </div>
  );
};
