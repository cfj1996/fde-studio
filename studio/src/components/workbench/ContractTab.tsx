import React from 'react';

export interface ContractTabProps {
  yamlText: string;
  onChangeYaml: (nextYaml: string) => void;
}

/**
 * L2 FDE Contract YAML / CEL editor (Spec Kit 006 · T047).
 * Synchronizes losslessly with L1 StrategyTab.
 */
export const ContractTab: React.FC<ContractTabProps> = ({ yamlText, onChangeYaml }) => {
  return (
    <div data-testid="contract-tab" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      <div className="small muted">
        单一真相源（SSOT）能力契约与 Google CEL 护栏源码，与 L1 业务策略双向无损同步。
      </div>
      <textarea
        aria-label="契约源码编辑器"
        data-testid="contract-yaml-editor"
        value={yamlText}
        onChange={(e) => onChangeYaml(e.target.value)}
        rows={14}
        style={{
          width: '100%',
          fontFamily: 'monospace',
          fontSize: 12,
          padding: 10,
          borderRadius: 8,
          border: '1px solid var(--border, #d1d5db)',
        }}
      />
    </div>
  );
};
