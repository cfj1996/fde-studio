import React from 'react';
import type { StudioIrClient } from '../../ipc/bridge/irClient';
import type {
  AcceptEnrollmentProposalResponse,
  EnrollmentMode,
  ProposalPatchItem,
} from '../../types/workbench/enrollment';
import { ColdCatalogNavPanel } from './ColdCatalogNavPanel';
import { EnrollmentProposalCard } from './EnrollmentProposalCard';
import { EnrollmentCopilotPanel } from './EnrollmentCopilotPanel';
import { useEnrollmentDrawerState } from './useEnrollmentDrawerState';

export interface EnrollmentDrawerProps {
  open: boolean;
  packDir: string;
  mode: EnrollmentMode;
  targetModuleId?: string;
  initialUnitIds?: string[];
  irClient: StudioIrClient;
  onClose: () => void;
  onAccepted: (res: AcceptEnrollmentProposalResponse) => Promise<void> | void;
}

/**
 * Dual-Track AI Agent Enrollment Drawer (Spec 008):
 * Left Cold Catalog Navigation + Center Structured Live Proposal Card + Right Transparent Copilot.
 * Supports both New Module (`new_module`) and Incremental Re-Enrollment (`incremental_add`).
 */
export const EnrollmentDrawer: React.FC<EnrollmentDrawerProps> = ({
  open,
  packDir,
  mode,
  targetModuleId,
  initialUnitIds = [],
  irClient,
  onClose,
  onAccepted,
}) => {
  const st = useEnrollmentDrawerState({
    open,
    packDir,
    mode,
    targetModuleId,
    initialUnitIds,
    irClient,
    onClose,
    onAccepted,
  });

  if (!open) return null;

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={mode === 'incremental_add' ? '补录动作到已有模块' : '双轨 AI 模块收录抽屉'}
      data-testid="enrollment-drawer"
      className="studio-light-surface"
      style={{
        position: 'fixed',
        inset: 0,
        zIndex: 60,
        background: 'rgba(15, 23, 42, 0.45)',
        display: 'flex',
        justifyContent: 'center',
        alignItems: 'center',
        padding: 16,
      }}
      onClick={onClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        style={{
          width: 'min(1360px, 96vw)',
          height: 'min(860px, 92vh)',
          background: '#ffffff',
          borderRadius: 12,
          overflow: 'hidden',
          display: 'flex',
          flexDirection: 'column',
          boxShadow: '0 24px 60px rgba(15, 23, 42, 0.28)',
        }}
      >
        <header
          style={{
            padding: '10px 16px',
            borderBottom: '1px solid #e2e8f0',
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            background: '#ffffff',
            color: '#0f172a',
          }}
        >
          <div>
            <strong style={{ fontSize: 15 }}>
              {mode === 'incremental_add'
                ? `补录到已有模块 · ${targetModuleId ?? ''}`
                : '双轨 AI 业务模块收录抽屉'}
            </strong>
            <span className="small muted" style={{ marginLeft: 10 }}>
              只读沙箱取证 → 结构化提案 → 确定性写入 Git SSOT
            </span>
          </div>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="close-enrollment-drawer-btn"
            onClick={onClose}
          >
            关闭
          </button>
        </header>

        {st.error && (
          <div
            role="alert"
            data-testid="enrollment-drawer-error"
            style={{
              padding: '6px 14px',
              background: '#fef2f2',
              color: '#b91c1c',
              borderBottom: '1px solid #fca5a5',
              fontSize: 12,
            }}
          >
            {st.error}
          </div>
        )}

        <div style={{ flex: 1, minHeight: 0, display: 'grid', gridTemplateColumns: '280px 1fr 320px' }}>
          <ColdCatalogNavPanel
            catalog={st.catalog}
            query={st.query}
            facet={st.facet}
            selectedUnitIds={st.selectedUnitIds}
            loading={st.catalogLoading}
            onChangeQuery={st.setQuery}
            onChangeFacet={st.setFacet}
            onSelectUnit={st.handleSelectUnit}
          />

          <EnrollmentProposalCard
            envelope={st.envelope}
            busy={st.busy}
            accepting={st.accepting}
            onUndo={() => st.runPatch({ action: 'undo' })}
            onToggleSplit={(suggestedModuleId, accepted) =>
              st.runPatch({ action: 'toggle_split', splitDecisions: [{ suggestedModuleId, accepted }] })
            }
            onToggleInclude={(includeDecisions) =>
              st.runPatch({ action: 'toggle_include', includeDecisions })
            }
            onToggleLock={(capabilityId, fieldPath, locked) =>
              st.runPatch({ action: 'toggle_lock', lockField: { capabilityId, fieldPath, locked } })
            }
            onChangeVisibility={st.handleChangeVisibility}
            onConfirmPostReadOnly={(capabilityId, confirmed) =>
              st.runPatch({
                action: 'confirm_post_readonly',
                postConfirmations: [{ capabilityId, confirmed }],
              })
            }
            onAcceptProposal={st.handleAccept}
          />

          <EnrollmentCopilotPanel
            jobId={st.envelope?.jobId}
            busy={st.busy}
            tokensUsed={st.envelope?.tokensUsed ?? 0}
            toolTrace={st.envelope?.toolTrace ?? []}
            pendingPatches={st.envelope?.pendingPatches ?? []}
            onSendPrompt={(prompt) => st.runPatch({ action: 'ai_revise', prompt })}
            onCancelJob={st.handleCancelJob}
            onApplyPatches={(patches: ProposalPatchItem[]) =>
              st.runPatch({ action: 'apply_patches', patches })
            }
          />
        </div>
      </div>
    </div>
  );
};
