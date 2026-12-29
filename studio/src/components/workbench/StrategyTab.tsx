import React from 'react';
import type { StrategyModel } from './dualLayerSync';

export interface StrategyTabProps {
  strategy: StrategyModel;
  lockedFields?: string[];
  onToggleLockField?: (fieldPath: string) => void;
  onChange: (next: StrategyModel) => void;
}

const INPUT_STYLE: React.CSSProperties = {
  background: '#ffffff',
  color: '#0f172a',
  border: '1px solid #cbd5e1',
  borderRadius: 6,
  padding: '5px 8px',
};

/**
 * L1 Business Strategy editor (Spec Kit 006/008):
 * Human-language policy controls with crisp high-contrast light surface,
 * 🔒 manual `locked_fields` toggles, and protected CEL blocks.
 */
export const StrategyTab: React.FC<StrategyTabProps> = ({
  strategy,
  lockedFields = [],
  onToggleLockField,
  onChange,
}) => {
  const lockedSet = new Set(lockedFields);

  const renderLockButton = (fieldPath: string, label: string) => {
    if (!onToggleLockField) return null;
    const isLocked = lockedSet.has(fieldPath);
    return (
      <button
        type="button"
        aria-label={`锁定策略字段 ${label}`}
        data-testid={`strategy-lock-${fieldPath}`}
        onClick={() => onToggleLockField(fieldPath)}
        style={{
          marginLeft: 8,
          border: '1px solid #cbd5e1',
          borderRadius: 4,
          padding: '2px 8px',
          fontSize: 11,
          background: isLocked ? '#fef3c7' : '#ffffff',
          color: isLocked ? '#92400e' : '#334155',
          cursor: 'pointer',
        }}
      >
        {isLocked ? '🔒 已锁定' : '🔓 锁定'}
      </button>
    );
  };

  return (
    <div
      data-testid="strategy-tab"
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 12,
        background: '#ffffff',
        color: '#0f172a',
        padding: 12,
        borderRadius: 8,
        border: '1px solid #e2e8f0',
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <label style={{ display: 'flex', flexDirection: 'row', alignItems: 'center', gap: 8, fontSize: 13, color: '#0f172a' }}>
          <input
            type="checkbox"
            data-testid="strategy-require-approval"
            checked={strategy.requireApproval}
            onChange={(e) => onChange({ ...strategy, requireApproval: e.target.checked })}
          />
          启用两阶段人工审批确认（Prepare → Confirm → Readback）
        </label>
        {renderLockButton('policy.require_approval', '审批开关')}
      </div>

      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <label style={{ display: 'flex', flexDirection: 'row', alignItems: 'center', gap: 8, fontSize: 13, color: '#0f172a' }}>
          <input
            type="checkbox"
            data-testid="strategy-mask-pii"
            checked={strategy.maskSensitivePii}
            onChange={(e) => onChange({ ...strategy, maskSensitivePii: e.target.checked })}
          />
          出站入模前自动脱敏敏感字段（手机号 / 身份证 / 凭证）
        </label>
        {renderLockButton('policy.mask_sensitive_pii', '敏感字段脱敏')}
      </div>

      <div style={{ display: 'flex', alignItems: 'flex-end', gap: 8 }}>
        <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 13, color: '#0f172a' }}>
          <span style={{ fontWeight: 500 }}>单次变更数量红线阈值</span>
          <input
            type="number"
            data-testid="strategy-max-delta"
            min={1}
            max={10000}
            value={strategy.maxDeltaLimit}
            onChange={(e) =>
              onChange({ ...strategy, maxDeltaLimit: Math.max(1, Number(e.target.value) || 1) })
            }
            style={{ ...INPUT_STYLE, width: 160 }}
          />
        </label>
        {renderLockButton('guardrails.delta_threshold', '变更阈值')}
      </div>

      <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 13, color: '#0f172a' }}>
        <span style={{ fontWeight: 500 }}>写后权威回读核验字段（逗号分隔）</span>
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
          style={{ ...INPUT_STYLE, width: '100%' }}
        />
      </label>

      {lockedFields.length > 0 && (
        <div
          data-testid="strategy-locked-fields-summary"
          style={{
            fontSize: 11.5,
            background: '#fffbeb',
            border: '1px solid #fde68a',
            color: '#92400e',
            borderRadius: 6,
            padding: '6px 10px',
          }}
        >
          🔒 当前人工锁定字段 ({lockedFields.length})：{lockedFields.join(', ')}（AI 修订与上游漂移绝不静默覆盖）
        </div>
      )}

      {strategy.protectedCelBlocks.length > 0 && (
        <div
          data-testid="protected-cel-blocks"
          style={{
            border: '1px dashed #d97706',
            borderRadius: 8,
            padding: 10,
            background: '#fffbeb',
            color: '#78350f',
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
