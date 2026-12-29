import React from 'react';
import type { StrategyModel } from './dualLayerSync';

export interface StrategyTabProps {
  strategy: StrategyModel;
  onChange: (next: StrategyModel) => void;
}

/**
 * L1 Business Strategy editor (Spec Kit 006 · T047).
 * Allows operators to adjust approval/DLP/threshold policies with zero exposure to raw YAML/JSON,
 * while rendering hand-written complex CEL guardrails as read-only protected blocks.
 */
export const StrategyTab: React.FC<StrategyTabProps> = ({ strategy, onChange }) => {
  return (
    <div data-testid="strategy-tab" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13 }}>
        <input
          type="checkbox"
          data-testid="strategy-require-approval"
          checked={strategy.requireApproval}
          onChange={(e) => onChange({ ...strategy, requireApproval: e.target.checked })}
        />
        启用两阶段人工审批确认（Prepare → Confirm → Readback）
      </label>

      <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13 }}>
        <input
          type="checkbox"
          data-testid="strategy-mask-pii"
          checked={strategy.maskSensitivePii}
          onChange={(e) => onChange({ ...strategy, maskSensitivePii: e.target.checked })}
        />
        出站入模前自动脱敏敏感字段（手机号 / 身份证 / 凭证）
      </label>

      <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 13 }}>
        <span>单次变更数量红线阈值</span>
        <input
          type="number"
          data-testid="strategy-max-delta"
          min={1}
          max={10000}
          value={strategy.maxDeltaLimit}
          onChange={(e) =>
            onChange({ ...strategy, maxDeltaLimit: Math.max(1, Number(e.target.value) || 1) })
          }
          style={{ width: 160, padding: '4px 8px' }}
        />
      </label>

      <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 13 }}>
        <span>写后权威回读核验字段（逗号分隔）</span>
        <input
          type="text"
          data-testid="strategy-readback-fields"
          value={strategy.readbackFields.join(', ')}
          onChange={(e) =>
            onChange({
              ...strategy,
              readbackFields: e.target.value
                .split(',')
                .map((s) => s.trim())
                .filter(Boolean),
            })
          }
          style={{ width: '100%', padding: '4px 8px' }}
        />
      </label>

      {strategy.protectedCelBlocks.length > 0 && (
        <div
          data-testid="protected-cel-blocks"
          style={{
            border: '1px dashed #d97706',
            borderRadius: 8,
            padding: 10,
            background: 'rgba(217, 119, 6, 0.06)',
          }}
        >
          <div style={{ fontWeight: 600, fontSize: 12, marginBottom: 6 }}>
            受保护高阶 CEL 规则块（{strategy.protectedCelBlocks.length} 项，切回契约源码可编辑，L1 改动零丢失）
          </div>
          {strategy.protectedCelBlocks.map((blk) => (
            <div
              key={blk.id}
              data-testid={`protected-cel-${blk.id}`}
              style={{ fontFamily: 'monospace', fontSize: 11, padding: '3px 0' }}
            >
              [{blk.id}] {blk.expr}
            </div>
          ))}
        </div>
      )}
    </div>
  );
};
