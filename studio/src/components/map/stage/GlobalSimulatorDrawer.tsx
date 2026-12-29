import React from 'react';
import type { BusinessPack, LocalOverrides } from '../../../types/packContract';
import type { FdeCliV2Bridge } from '../../../ipc/fdeCliBridge';
import { createStudioIrClient } from '../../../ipc/studioEngineBridge';
import { LiveVerifyRunner } from '../../workbench/LiveVerifyRunner';

export interface GlobalSimulatorDrawerProps {
  open: boolean;
  pack: BusinessPack;
  packDir: string;
  activeSimCapId: string;
  highlightedNodeIds: string[];
  localOverrides: LocalOverrides;
  cliBridge?: FdeCliV2Bridge;
  onChangeOverrides: (next: LocalOverrides) => void;
  onOpenLocalOverrides: () => void;
  onHandoffNavigate: (capabilityId: string) => void;
  onClose: () => void;
}

/**
 * Whitelisted Live Verification Drawer replacing legacy hardcoded `MultiTierSimulator` (T048/T049).
 */
export const GlobalSimulatorDrawer: React.FC<GlobalSimulatorDrawerProps> = ({
  open,
  pack,
  packDir,
  activeSimCapId,
  onClose,
}) => {
  if (!open) return null;
  const cap = activeSimCapId ? pack.capabilities[activeSimCapId] : undefined;
  const actionKind = cap?.save_endpoint ? 'mutation' : 'query';
  const irClient = createStudioIrClient();

  return (
    <div
      className="ai-drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="白名单真机验真抽屉"
      data-testid="global-simulator-drawer"
      onClick={onClose}
    >
      <div
        className="ai-drawer"
        style={{ width: 'min(920px, 95vw)', display: 'flex', flexDirection: 'column', gap: 12 }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="card-header-row" style={{ marginBottom: 0 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 17 }}>白名单测站真机验真</h2>
            <div className="small muted">
              严禁生产写入；写操作必须通过独立权威回读全键匹配方可签发 runtime_validated 回执。
            </div>
          </div>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="close-global-simulator-btn"
            onClick={onClose}
          >
            关闭
          </button>
        </div>
        {activeSimCapId && cap ? (
          <LiveVerifyRunner
            packDir={packDir}
            capabilityId={activeSimCapId}
            actionKind={actionKind}
            onRunLiveVerify={(req) => irClient.irLiveVerifyCapability(req)}
          />
        ) : (
          <div className="sub-card small muted">请先在对象本体工作台选择一个能力后再执行真机验真。</div>
        )}
      </div>
    </div>
  );
};
