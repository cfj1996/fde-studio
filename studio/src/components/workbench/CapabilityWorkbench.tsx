import React, { useState } from 'react';
import type {
  ActionKind,
  DelegateSpec,
  EvidenceTier,
  ExecutionMode,
  LiveVerifyCapabilityRequest,
  LiveVerifyCapabilityResponse,
  PreflightSevenGatesResponse,
  RuntimeReceiptView,
} from '../../types/workbench/ir';
import type {
  CapabilityYamlDocument,
  StagingAuthProfile,
} from '../../types/workbench/enrollment';
import type { StrategyModel } from './dualLayerSync';
import { useCapabilitySsotState } from './useCapabilitySsotState';
import { StrategyTab } from './StrategyTab';
import { ContractTab } from './ContractTab';
import { EscapeHatchTab } from './EscapeHatchTab';
import { EvidenceUpgradeCard } from './EvidenceUpgradeCard';
import { LiveVerifyRunner } from './LiveVerifyRunner';
import { PreflightGatePanel } from './PreflightGatePanel';
import { PipelineStrip } from '../enrollment/PipelineStrip';
import { SemanticMappingTable } from '../enrollment/SemanticMappingTable';

export interface CapabilityWorkbenchProps {
  packDir: string;
  capabilityId: string;
  title: string;
  actionKind: ActionKind;
  initialStrategy?: StrategyModel;
  initialExecutionMode?: ExecutionMode;
  initialEvidenceTier?: EvidenceTier;
  initialReceipt?: RuntimeReceiptView | null;
  upstreamStale?: boolean;
  stagingProfile?: StagingAuthProfile | null;
  onLoadCapabilityYaml?: (packDir: string, capabilityId: string) => Promise<CapabilityYamlDocument>;
  onSaveCapabilityYaml?: (
    packDir: string,
    capabilityId: string,
    yamlText: string,
    lockedFields?: string[],
  ) => Promise<CapabilityYamlDocument>;
  onRunLiveVerify: (req: LiveVerifyCapabilityRequest) => Promise<LiveVerifyCapabilityResponse>;
  onRunSevenGates?: () => Promise<PreflightSevenGatesResponse>;
}

const DEFAULT_STRATEGY: StrategyModel = {
  requireApproval: true,
  maxDeltaLimit: 50,
  maskSensitivePii: true,
  readbackFields: ['available_qty'],
  protectedCelBlocks: [],
};

/**
 * Three-tier progressive Capability Workbench (Spec Kit 006/008):
 * Loads & saves real disk SSOT YAML via IPC, composes L1 Business Strategy + 🔒 locked_fields,
 * L2 Contract/Pipeline/Mapping & Live Verify (Raw->Mapped), and L3 SSOT YAML / managed_mcp Escape Hatch.
 */
export const CapabilityWorkbench: React.FC<CapabilityWorkbenchProps> = ({
  packDir,
  capabilityId,
  title,
  actionKind,
  initialStrategy = DEFAULT_STRATEGY,
  initialExecutionMode = 'declarative',
  initialEvidenceTier = 'source_confirmed',
  initialReceipt = null,
  upstreamStale = false,
  stagingProfile = null,
  onLoadCapabilityYaml,
  onSaveCapabilityYaml,
  onRunLiveVerify,
  onRunSevenGates,
}) => {
  const [activeTab, setActiveTab] = useState<'strategy' | 'contract' | 'escape'>('strategy');
  const [delegate, setDelegate] = useState<DelegateSpec>({ connectorId: '', remoteTool: '' });
  const [evidenceTier, setEvidenceTier] = useState<EvidenceTier>(initialEvidenceTier);
  const [receipt, setReceipt] = useState<RuntimeReceiptView | null>(initialReceipt);
  const [preflight, setPreflight] = useState<PreflightSevenGatesResponse | null>(null);
  const [preflightBusy, setPreflightBusy] = useState(false);

  const ssot = useCapabilitySsotState({
    packDir,
    capabilityId,
    actionKind,
    initialStrategy,
    initialExecutionMode,
    onLoadCapabilityYaml,
    onSaveCapabilityYaml,
  });

  const handleRunPreflight = async () => {
    if (!onRunSevenGates) return;
    setPreflightBusy(true);
    try {
      setPreflight(await onRunSevenGates());
    } finally {
      setPreflightBusy(false);
    }
  };

  return (
    <main
      className="studio-light-surface"
      data-testid="capability-workbench"
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 14,
        padding: 14,
        background: '#ffffff',
        color: '#0f172a',
      }}
    >
      <header style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
        <div>
          <h2 style={{ margin: 0, fontSize: 16 }}>{title}</h2>
          <div className="small muted mono" data-testid="capability-ssot-meta">
            {capabilityId} · {actionKind} · {ssot.executionMode} · {ssot.yamlPath}
            {ssot.specHash ? ` · ${ssot.specHash.slice(0, 14)}` : ''}
          </div>
        </div>
        {onSaveCapabilityYaml && (
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            {ssot.saveNotice && (
              <span data-testid="ssot-save-notice" className="small" style={{ color: '#15803d' }}>
                {ssot.saveNotice}
              </span>
            )}
            <button
              type="button"
              className="btn-sm"
              data-testid="save-ssot-yaml-btn"
              disabled={ssot.saving}
              onClick={() => void ssot.handleSaveSsotYaml()}
            >
              {ssot.saving ? '保存中...' : ssot.dirty ? '保存 SSOT YAML *' : '保存 SSOT YAML'}
            </button>
          </div>
        )}
      </header>

      <EvidenceUpgradeCard
        evidenceTier={evidenceTier}
        upstreamStale={upstreamStale}
        receipt={receipt}
      />

      <div role="tablist" aria-label="三层渐进能力工作台" style={{ display: 'flex', gap: 8 }}>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'strategy'}
          data-testid="workbench-tab-strategy"
          className={activeTab === 'strategy' ? 'btn-sm' : 'btn-secondary btn-sm'}
          onClick={() => setActiveTab('strategy')}
        >
          L1 业务策略
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'contract'}
          data-testid="workbench-tab-contract"
          className={activeTab === 'contract' ? 'btn-sm' : 'btn-secondary btn-sm'}
          onClick={() => setActiveTab('contract')}
        >
          L2 契约与真机验真
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'escape'}
          data-testid="workbench-tab-escape"
          className={activeTab === 'escape' ? 'btn-sm' : 'btn-secondary btn-sm'}
          onClick={() => setActiveTab('escape')}
        >
          L3 SSOT YAML / 逃生舱
        </button>
      </div>

      {activeTab === 'strategy' && (
        <StrategyTab
          strategy={ssot.strategy}
          lockedFields={ssot.lockedFields}
          onToggleLockField={ssot.handleToggleLockField}
          onChange={ssot.handleStrategyChange}
        />
      )}

      {activeTab === 'contract' && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          {ssot.pipelineSteps.length > 0 && (
            <PipelineStrip steps={ssot.pipelineSteps} permissionUnion={ssot.permissionUnion} compact />
          )}
          {(ssot.inputMappings.length > 0 || ssot.outputMappings.length > 0) && (
            <SemanticMappingTable
              capabilityId={capabilityId}
              actionKind={actionKind}
              inputMappings={ssot.inputMappings}
              outputMappings={ssot.outputMappings}
              prunedFieldCount={ssot.prunedFieldCount}
              onToggleLock={(fp) => ssot.handleToggleLockField(fp)}
            />
          )}
          <ContractTab yamlText={ssot.yamlText} onChangeYaml={ssot.handleYamlChange} />
        </div>
      )}

      {activeTab === 'escape' && (
        <EscapeHatchTab
          executionMode={ssot.executionMode}
          delegate={delegate}
          escalationReasons={ssot.escalationReasons}
          onChangeMode={ssot.setExecutionMode}
          onChangeDelegate={setDelegate}
        />
      )}

      <LiveVerifyRunner
        packDir={packDir}
        capabilityId={capabilityId}
        actionKind={actionKind}
        sideEffectClass={ssot.sideEffectClass}
        postReadOnlyConfirmed={ssot.postReadOnlyConfirmed}
        stagingProfile={stagingProfile}
        onChangePostReadOnlyConfirmed={ssot.setPostReadOnlyConfirmed}
        onRunLiveVerify={onRunLiveVerify}
        onReceiptPromoted={(res) => {
          setEvidenceTier(res.evidenceTier);
          if (res.receipt) setReceipt(res.receipt);
        }}
      />

      <PreflightGatePanel
        preflight={preflight}
        busy={preflightBusy}
        onRunPreflight={onRunSevenGates ? handleRunPreflight : undefined}
      />
    </main>
  );
};
