import React from 'react';
import type { DelegateSpec, ExecutionMode } from '../../types/workbench/ir';

export interface EscapeHatchTabProps {
  executionMode: ExecutionMode;
  delegate?: DelegateSpec;
  onChangeMode: (mode: ExecutionMode) => void;
  onChangeDelegate: (delegate: DelegateSpec) => void;
}

/**
 * L3 Developer Escape Hatch tab (Spec Kit 006 · T047).
 * Allows binding `managed_mcp` code extensions under the same Hub GovernanceMiddleware.
 */
export const EscapeHatchTab: React.FC<EscapeHatchTabProps> = ({
  executionMode,
  delegate = { connectorId: '', remoteTool: '' },
  onChangeMode,
  onChangeDelegate,
}) => {
  return (
    <div data-testid="escape-hatch-tab" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 13 }}>
        <span>执行内核模式</span>
        <select
          data-testid="escape-hatch-mode"
          value={executionMode}
          onChange={(e) => onChangeMode(e.target.value as ExecutionMode)}
          style={{ width: 260, padding: '5px 8px' }}
        >
          <option value="declarative">声明式 6 算子有界 DAG + CEL (declarative)</option>
          <option value="managed_mcp">受管代码型 MCP 代理 (managed_mcp)</option>
          <option value="wasm_extension">WASM Component 扩展（预留，运行时返回 501）</option>
        </select>
      </label>

      {executionMode !== 'declarative' && (
        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
          <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
            <span>托管连接器 ID</span>
            <input
              data-testid="escape-delegate-connector"
              value={delegate.connectorId}
              onChange={(e) => onChangeDelegate({ ...delegate, connectorId: e.target.value })}
              placeholder="例如 sese-business-mcp"
            />
          </label>
          <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
            <span>远端工具名</span>
            <input
              data-testid="escape-delegate-tool"
              value={delegate.remoteTool}
              onChange={(e) => onChangeDelegate({ ...delegate, remoteTool: e.target.value })}
              placeholder="例如 products.publish"
            />
          </label>
          <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
            <span>暂存工具 (prepare_tool)</span>
            <input
              value={delegate.prepareTool ?? ''}
              onChange={(e) => onChangeDelegate({ ...delegate, prepareTool: e.target.value || undefined })}
              placeholder="可选，遵循 CAP v1"
            />
          </label>
          <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
            <span>回读工具 (readback_tool)</span>
            <input
              value={delegate.readbackTool ?? ''}
              onChange={(e) => onChangeDelegate({ ...delegate, readbackTool: e.target.value || undefined })}
              placeholder="写操作回读核验"
            />
          </label>
        </div>
      )}
    </div>
  );
};
