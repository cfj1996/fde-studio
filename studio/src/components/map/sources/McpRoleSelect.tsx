import React from 'react';
import type { SourceRole } from '../../../types/workbench';

export interface McpRoleSelectProps {
  sourceId: string;
  kind: string;
  role?: SourceRole;
  effectiveRole?: Exclude<SourceRole, 'auto'>;
  disabled?: boolean;
  onChangeRole: (sourceId: string, role: SourceRole) => Promise<void> | void;
}

const ROLE_LABEL: Record<string, string> = {
  structure: '骨架来源',
  contract: '接口契约来源',
  knowledge: '知识文档',
  tooling: '仅开发辅助',
};

export const McpRoleSelect: React.FC<McpRoleSelectProps> = ({
  sourceId,
  kind,
  role = 'auto',
  effectiveRole,
  disabled = false,
  onChangeRole,
}) => {
  if (kind === 'mcp_dev') {
    const isContract = (effectiveRole ?? (role === 'contract' ? 'contract' : 'tooling')) === 'contract';
    return (
      <label
        className="small"
        style={{ display: 'inline-flex', alignItems: 'center', gap: 6, marginTop: 4 }}
      >
        <input
          type="checkbox"
          data-testid={`mcp-contract-toggle-${sourceId}`}
          checked={isContract}
          disabled={disabled}
          onChange={(e) => void onChangeRole(sourceId, e.target.checked ? 'contract' : 'tooling')}
        />
        <span>
          作为业务接口契约来源（{isContract ? '参与接口对齐' : '默认仅开发辅助，不进地图'}）
        </span>
      </label>
    );
  }

  const label = ROLE_LABEL[effectiveRole ?? ''] ?? role;
  return (
    <span className="pill" data-testid={`source-role-badge-${sourceId}`}>
      角色：{label}
    </span>
  );
};
