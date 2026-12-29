import React, { useState } from 'react';
import type { AssembleCapabilityRequest, AssembleCapabilityResponse } from '../../types/workbench/ir';

export interface AiAssembleModalProps {
  open: boolean;
  packDir: string;
  objectId: string;
  seedOpIds: string[];
  onClose: () => void;
  onAssemble: (req: AssembleCapabilityRequest) => Promise<AssembleCapabilityResponse>;
}

/**
 * Single-capability O(1) Tool-Use AI assembler modal (Spec Kit 006 · T047 · FR-003).
 * Replaces all 3 legacy full-map auto-generation flows.
 */
export const AiAssembleModal: React.FC<AiAssembleModalProps> = ({
  open,
  packDir,
  objectId,
  seedOpIds,
  onClose,
  onAssemble,
}) => {
  const [intent, setIntent] = useState('');
  const [codeSource, setCodeSource] = useState<'auto' | 'external_mcp' | 'local_graph'>('auto');
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<AssembleCapabilityResponse | null>(null);
  const [error, setError] = useState<string | null>(null);

  if (!open) return null;

  const submit = async () => {
    if (!intent.trim()) return;
    setBusy(true);
    setError(null);
    try {
      const res = await onAssemble({
        packDir,
        objectId,
        intent: intent.trim(),
        seedOpIds,
        codeEvidenceSource: codeSource,
        llm: { mode: 'hub_gateway', thinkingLevel: 'medium' },
      });
      setResult(res);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="单能力 AI 取证综合"
      data-testid="ai-assemble-modal"
      style={{ padding: 16, border: '1px solid var(--border, #d1d5db)', borderRadius: 10 }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10 }}>
        <strong>单能力 AI 取证综合 · {objectId}</strong>
        <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
          关闭
        </button>
      </div>
      <div className="small muted" style={{ marginBottom: 8 }}>
        严格 O(1) 预算（上限 8 轮 / 16k tokens），围绕单个业务目标按需检索代码规则并生成实心 SSOT YAML。
      </div>
      <textarea
        data-testid="assemble-intent-input"
        rows={3}
        placeholder="描述单个业务动作目标、红线约束与写后回读字段..."
        value={intent}
        onChange={(e) => setIntent(e.target.value)}
        style={{ width: '100%', padding: 8, marginBottom: 8 }}
      />
      <div style={{ display: 'flex', gap: 8, alignItems: 'center', marginBottom: 8 }}>
        <label className="small">
          代码取证源：
          <select
            value={codeSource}
            onChange={(e) => setCodeSource(e.target.value as 'auto' | 'external_mcp' | 'local_graph')}
          >
            <option value="auto">自动（优先外部图谱，离线降级本地）</option>
            <option value="external_mcp">外部只读代码图谱 MCP</option>
            <option value="local_graph">本地只读 AST/源码切片</option>
          </select>
        </label>
        <button
          type="button"
          className="btn-sm"
          data-testid="assemble-submit-btn"
          disabled={busy || !intent.trim()}
          onClick={submit}
        >
          {busy ? '综合中...' : '生成实心能力草稿'}
        </button>
      </div>
      {error && (
        <div role="alert" style={{ color: '#dc2626', fontSize: 12 }}>
          {error}
        </div>
      )}
      {result && (
        <div data-testid="assemble-result" className="small" style={{ color: '#16a34a' }}>
          已生成 {result.capabilityId}（{result.yamlPath}，耗时 {result.toolTurnsUsed} 轮 / {result.tokensUsed} tokens）
        </div>
      )}
    </div>
  );
};
