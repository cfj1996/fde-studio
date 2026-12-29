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
import {
  parseContractYamlToStrategy,
  serializeStrategyToContractYaml,
  type StrategyModel,
} from './dualLayerSync';
import { StrategyTab } from './StrategyTab';
import { ContractTab } from './ContractTab';
import { EscapeHatchTab } from './EscapeHatchTab';
import { EvidenceUpgradeCard } from './EvidenceUpgradeCard';
import { LiveVerifyRunner } from './LiveVerifyRunner';
import { PreflightGatePanel } from './PreflightGatePanel';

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
 * Three-tier progressive Capability Workbench (Spec Kit 006 · T047 · US5):
 * L1 Business Strategy <-> L2 Contract YAML/CEL (lossless sync) + L3 Escape Hatch + LiveVerifyRunner.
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
  onRunLiveVerify,
  onRunSevenGates,
}) => {
  const [activeTab, setActiveTab] = useState<'strategy' | 'contract' | 'escape'>('strategy');
  const [strategy, setStrategy] = useState<StrategyModel>(initialStrategy);
  const [yamlText, setYamlText] = useState<string>(() =>
    serializeStrategyToContractYaml(initialStrategy),
  );
  const [executionMode, setExecutionMode] = useState<ExecutionMode>(initialExecutionMode);
  const [delegate, setDelegate] = useState<DelegateSpec>({ connectorId: '', remoteTool: '' });
  const [evidenceTier, setEvidenceTier] = useState<EvidenceTier>(initialEvidenceTier);
  const [receipt, setReceipt] = useState<RuntimeReceiptView | null>(initialReceipt);
  const [preflight, setPreflight] = useState<PreflightSevenGatesResponse | null>(null);
  const [preflightBusy, setPreflightBusy] = useState(false);

  const handleStrategyChange = (next: StrategyModel) => {
    setStrategy(next);
    setYamlText(serializeStrategyToContractYaml(next));
  };

  const handleYamlChange = (nextYaml: string) => {
    setYamlText(nextYaml);
    setStrategy((prev) => parseContractYamlToStrategy(nextYaml, prev));
  };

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
      data-testid="capability-workbench"
      style={{ display: 'flex', flexDirection: 'column', gap: 14, padding: 14 }}
    >
      <header style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <div>
          <h2 style={{ margin: 0, fontSize: 16 }}>{title}</h2>
          <div className="small muted" style={{ fontFamily: 'monospace' }}>
            {capabilityId} · {actionKind} · {executionMode}
          </div>
        </div>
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
          L2 契约源码 (YAML/CEL)
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'escape'}
          data-testid="workbench-tab-escape"
          className={activeTab === 'escape' ? 'btn-sm' : 'btn-secondary btn-sm'}
          onClick={() => setActiveTab('escape')}
        >
          L3 代码逃生舱
        </button>
      </div>

      {activeTab === 'strategy' && (
        <StrategyTab strategy={strategy} onChange={handleStrategyChange} />
      )}
      {activeTab === 'contract' && (
        <ContractTab yamlText={yamlText} onChangeYaml={handleYamlChange} />
      )}
      {activeTab === 'escape' && (
        <EscapeHatchTab
          executionMode={executionMode}
          delegate={delegate}
          onChangeMode={setExecutionMode}
          onChangeDelegate={setDelegate}
        />
      )}

      <LiveVerifyRunner
        packDir={packDir}
        capabilityId={capabilityId}
        actionKind={actionKind}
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
