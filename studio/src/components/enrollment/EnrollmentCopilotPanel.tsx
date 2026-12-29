import React, { useState } from 'react';
import type {
  ProposalPatchItem,
  ProposalToolTraceItem,
} from '../../types/workbench/enrollment';

export interface EnrollmentCopilotPanelProps {
  jobId?: string;
  busy?: boolean;
  tokensUsed?: number;
  toolTrace: ProposalToolTraceItem[];
  pendingPatches: ProposalPatchItem[];
  onSendPrompt: (prompt: string) => Promise<void> | void;
  onCancelJob?: () => Promise<void> | void;
  onApplyPatches: (patches: ProposalPatchItem[]) => Promise<void> | void;
}

/**
 * Right Panel of Dual-Track Enrollment Drawer (Spec 008):
 * Natural language prompt input, streaming cancellable Tool Trace timeline,
 * and incremental Patch Diff cards respecting 🔒 locked_fields.
 */
export const EnrollmentCopilotPanel: React.FC<EnrollmentCopilotPanelProps> = ({
  jobId,
  busy = false,
  tokensUsed = 0,
  toolTrace,
  pendingPatches,
  onSendPrompt,
  onCancelJob,
  onApplyPatches,
}) => {
  const [prompt, setPrompt] = useState('');

  const applicablePatches = pendingPatches.filter((p) => !p.touchesLockedField);

  const handleSubmit = async () => {
    const trimmed = prompt.trim();
    if (!trimmed) return;
    setPrompt('');
    await onSendPrompt(trimmed);
  };

  return (
    <aside
      aria-label="透明收录副驾驶"
      data-testid="enrollment-copilot-panel"
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
        borderLeft: '1px solid #e2e8f0',
        padding: 10,
        background: '#f8fafc',
        overflowY: 'auto',
        minHeight: 0,
        color: '#0f172a',
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <strong style={{ fontSize: 13 }}>🤖 收录副驾驶 (只读沙箱)</strong>
        <span className="small muted">{tokensUsed} tokens</span>
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        <textarea
          data-testid="copilot-prompt-input"
          rows={3}
          placeholder="自然语言修订提案，例如：把商品分组拆成独立模块、价格转元并脱敏手机号..."
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
          style={{
            width: '100%',
            padding: 8,
            fontSize: 12,
            borderRadius: 6,
            border: '1px solid #cbd5e1',
            background: '#ffffff',
            color: '#0f172a',
          }}
        />
        <div style={{ display: 'flex', gap: 6 }}>
          <button
            type="button"
            className="btn-sm"
            data-testid="copilot-send-btn"
            disabled={busy || !prompt.trim()}
            onClick={() => void handleSubmit()}
          >
            {busy ? '分析取证中...' : '发送修订'}
          </button>
          {busy && onCancelJob && jobId && (
            <button
              type="button"
              className="btn-secondary btn-sm"
              data-testid="copilot-cancel-btn"
              onClick={() => void onCancelJob()}
            >
              取消
            </button>
          )}
        </div>
      </div>

      <section aria-label="工具取证轨迹" data-testid="copilot-tool-trace">
        <div style={{ fontSize: 11.5, fontWeight: 600, color: '#475569', marginBottom: 4 }}>
          🔎 只读工具取证轨迹 ({toolTrace.length})
        </div>
        {toolTrace.length === 0 ? (
          <div className="small muted">选择左侧候选模块后将自动展示只读取证步骤。</div>
        ) : (
          <ol
            style={{
              listStyle: 'none',
              margin: 0,
              padding: 0,
              display: 'flex',
              flexDirection: 'column',
              gap: 6,
              maxHeight: 200,
              overflowY: 'auto',
            }}
          >
            {toolTrace.map((t) => (
              <li
                key={`${t.step}-${t.toolName}`}
                data-testid={`tool-trace-step-${t.step}`}
                style={{
                  background: '#ffffff',
                  border: '1px solid #e2e8f0',
                  borderRadius: 6,
                  padding: '6px 8px',
                  fontSize: 11,
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', fontWeight: 600 }}>
                  <span className="mono">
                    #{t.step} {t.toolName}
                  </span>
                  <span className="muted">{t.durationMs}ms</span>
                </div>
                <div className="mono" style={{ fontSize: 10.5, color: '#475569' }}>
                  {t.argsSummary}
                </div>
                <div style={{ color: '#0f766e', marginTop: 2 }}>{t.resultSummary}</div>
              </li>
            ))}
          </ol>
        )}
      </section>

      <section aria-label="增量修订 Patch Diff" data-testid="copilot-patch-list" style={{ flex: 1 }}>
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            marginBottom: 6,
          }}
        >
          <span style={{ fontSize: 11.5, fontWeight: 600, color: '#475569' }}>
            🧩 增量修订 Patch ({pendingPatches.length})
          </span>
          {pendingPatches.length > 0 && (
            <button
              type="button"
              className="btn-sm"
              data-testid="apply-all-patches-btn"
              disabled={busy || applicablePatches.length === 0}
              onClick={() => void onApplyPatches(applicablePatches)}
              style={{ fontSize: 11, padding: '2px 8px' }}
            >
              全部应用 ({applicablePatches.length})
            </button>
          )}
        </div>

        {pendingPatches.length === 0 ? (
          <div className="small muted">当前无待应用的增量修订补丁。</div>
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            {pendingPatches.map((patch) => (
              <article
                key={patch.patchId}
                data-testid={`patch-card-${patch.patchId}`}
                style={{
                  background: patch.touchesLockedField ? '#fffbeb' : '#ffffff',
                  border: patch.touchesLockedField ? '1px solid #f59e0b' : '1px solid #cbd5e1',
                  borderRadius: 6,
                  padding: 8,
                  fontSize: 11.5,
                }}
              >
                <div style={{ fontWeight: 600 }}>{patch.summary}</div>
                <div className="mono" style={{ fontSize: 10.5, color: '#64748b', marginTop: 2 }}>
                  {patch.op.toUpperCase()} {patch.path}
                </div>
                {patch.value !== undefined && (
                  <pre
                    className="mono"
                    style={{
                      margin: '4px 0',
                      padding: 4,
                      background: '#f8fafc',
                      borderRadius: 4,
                      fontSize: 10.5,
                      whiteSpace: 'pre-wrap',
                    }}
                  >
                    {typeof patch.value === 'string' ? patch.value : JSON.stringify(patch.value)}
                  </pre>
                )}
                {patch.touchesLockedField ? (
                  <div
                    data-testid={`patch-locked-warning-${patch.patchId}`}
                    style={{ color: '#b45309', fontWeight: 600, fontSize: 11 }}
                  >
                    🔒 命中人工锁定字段，绝不覆盖
                  </div>
                ) : (
                  <button
                    type="button"
                    className="btn-secondary btn-sm"
                    data-testid={`apply-patch-btn-${patch.patchId}`}
                    disabled={busy}
                    onClick={() => void onApplyPatches([patch])}
                    style={{ marginTop: 4, fontSize: 11, padding: '2px 8px' }}
                  >
                    逐条应用
                  </button>
                )}
              </article>
            ))}
          </div>
        )}
      </section>
    </aside>
  );
};
