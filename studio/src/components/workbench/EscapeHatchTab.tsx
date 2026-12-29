import React from 'react';
import type { DelegateSpec, ExecutionMode } from '../../types/workbench/ir';
import type { EscalationReasonView } from '../../types/workbench/enrollment';

export interface EscapeHatchTabProps {
  executionMode: ExecutionMode;
  delegate?: DelegateSpec;
  escalationReasons?: EscalationReasonView[];
  onChangeMode: (mode: ExecutionMode) => void;
  onChangeDelegate: (delegate: DelegateSpec) => void;
}

const LIGHT_FIELD: React.CSSProperties = {
  background: '#ffffff',
  color: '#0f172a',
  border: '1px solid #cbd5e1',
  borderRadius: 6,
  padding: '5px 8px',
};

/**
 * L3 Developer Escape Hatch tab (Spec Kit 006/008) with crisp light contrast.
 */
export const EscapeHatchTab: React.FC<EscapeHatchTabProps> = ({
  executionMode,
  delegate = { connectorId: '', remoteTool: '' },
  escalationReasons = [],
  onChangeMode,
  onChangeDelegate,
}) => {
  return (
    <div
      data-testid="escape-hatch-tab"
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
      {escalationReasons.length > 0 && (
        <div
          role="alert"
          data-testid="escape-hatch-escalation-warnings"
          style={{
            background: '#fffbeb',
            border: '1px solid #f59e0b',
            color: '#92400e',
            borderRadius: 8,
            padding: 10,
            fontSize: 12,
          }}
        >
          <strong>⚠ 已触发受管代码逃生舱自动升级规则：</strong>
          <ul style={{ margin: '4px 0 0 18px', padding: 0 }}>
            {escalationReasons.map((r, i) => (
              <li key={`${r.code}-${i}`}>
                <code>{r.code}</code> — {r.message}
                {r.opId ? ` (${r.opId})` : ''}
              </li>
            ))}
          </ul>
        </div>
      )}

      <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 13, color: '#0f172a' }}>
        <span style={{ fontWeight: 500 }}>执行内核模式</span>
        <select
          data-testid="escape-hatch-mode"
          value={executionMode}
          onChange={(e) => onChangeMode(e.target.value as ExecutionMode)}
          style={{ ...LIGHT_FIELD, width: 320 }}
        >
          <option value="declarative">声明式 6 算子有界 DAG + CEL (declarative)</option>
          <option value="managed_mcp">受管代码型 MCP 代理 (managed_mcp)</option>
          <option value="wasm_extension">WASM Component 扩展（预留，运行时返回 501）</option>
        </select>
      </label>

      {executionMode !== 'declarative' && (
        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
          <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12, color: '#0f172a' }}>
            <span>托管连接器 ID</span>
            <input
              data-testid="escape-delegate-connector"
              value={delegate.connectorId}
              onChange={(e) => onChangeDelegate({ ...delegate, connectorId: e.target.value })}
              placeholder="例如 sese-business-mcp"
              style={LIGHT_FIELD}
            />
          </label>
          <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12, color: '#0f172a' }}>
            <span>远端工具名</span>
            <input
              data-testid="escape-delegate-tool"
              value={delegate.remoteTool}
              onChange={(e) => onChangeDelegate({ ...delegate, remoteTool: e.target.value })}
              placeholder="例如 products.publish"
              style={LIGHT_FIELD}
            />
          </label>
          <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12, color: '#0f172a' }}>
            <span>暂存工具 (prepare_tool)</span>
            <input
              value={delegate.prepareTool ?? ''}
              onChange={(e) => onChangeDelegate({ ...delegate, prepareTool: e.target.value || undefined })}
              placeholder="可选，遵循 CAP v1"
              style={LIGHT_FIELD}
            />
          </label>
          <label style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12, color: '#0f172a' }}>
            <span>回读工具 (readback_tool)</span>
            <input
              value={delegate.readbackTool ?? ''}
              onChange={(e) => onChangeDelegate({ ...delegate, readbackTool: e.target.value || undefined })}
              placeholder="写操作回读核验"
              style={LIGHT_FIELD}
            />
          </label>
        </div>
      )}
    </div>
  );
};
