import React from 'react';
import type { BusinessPack, LocalOverrides } from '../../../types/packContract';
import type { FdeCliV2Bridge } from '../../../ipc/fdeCliBridge';
import { MultiTierSimulator } from '../../simulator/MultiTierSimulator';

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

export const GlobalSimulatorDrawer: React.FC<GlobalSimulatorDrawerProps> = ({
  open,
  pack,
  packDir,
  activeSimCapId,
  highlightedNodeIds,
  localOverrides,
  cliBridge,
  onChangeOverrides,
  onOpenLocalOverrides,
  onHandoffNavigate,
  onClose,
}) => {
  if (!open) return null;

  return (
    <div
      className="ai-drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="全局试跑抽屉"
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
            <h2 style={{ margin: 0, fontSize: 17 }}>▶ 全局试跑与地图路径高亮</h2>
            <div className="small muted">
              背后大地图已同步高亮当前能力与流转路径（高亮节点：
              {highlightedNodeIds.join(', ') || '无'}）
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
        {activeSimCapId && pack.capabilities[activeSimCapId] ? (
          <MultiTierSimulator
            pack={pack}
            capabilityId={activeSimCapId}
            packDir={packDir}
            overrides={localOverrides}
            onChangeOverrides={onChangeOverrides}
            onOpenLocalOverrides={onOpenLocalOverrides}
            onHandoffNavigate={(nextNode) => onHandoffNavigate(nextNode.capabilityId)}
            bridge={cliBridge}
          />
        ) : (
          <div className="sub-card small muted">请先在地图上创建一个能力节点后再试跑。</div>
        )}
      </div>
    </div>
  );
};
