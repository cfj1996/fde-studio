import React from 'react';
import type { IncrementalInvalidationResponse } from '../../types/workbench/ir';

export interface WorkbenchRightCopilotPaneProps {
  collapsed: boolean;
  scanning: boolean;
  lastScan: IncrementalInvalidationResponse | null;
  onToggleCollapse: () => void;
  onRunDriftScan: () => Promise<void> | void;
  onOpenEnrollmentAssistant: () => void;
  onOpenProposalsDrawer?: () => void;
}

/**
 * Collapsible Right Pane of the 3-Pane Workbench (Spec 008):
 * Displays AI Copilot entry and real Drift Proposal Diff (showing real `changedFiles` & field-level
 * `driftItems`, NEVER faking empty `changedFiles: []`).
 */
export const WorkbenchRightCopilotPane: React.FC<WorkbenchRightCopilotPaneProps> = ({
  collapsed,
  scanning,
  lastScan,
  onToggleCollapse,
  onRunDriftScan,
  onOpenEnrollmentAssistant,
  onOpenProposalsDrawer,
}) => {
  if (collapsed) {
    return (
      <div
        data-testid="workbench-right-pane-collapsed"
        style={{
          width: 36,
          flexShrink: 0,
          borderLeft: '1px solid #e2e8f0',
          background: '#f8fafc',
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          paddingTop: 10,
        }}
      >
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="toggle-right-pane-btn"
          title="展开 AI 副驾驶与漂移面板"
          onClick={onToggleCollapse}
          style={{ padding: '4px 6px' }}
        >
          ◀
        </button>
      </div>
    );
  }

  const changedFiles = lastScan?.changedFiles ?? [];
  const driftItems = lastScan?.driftItems ?? [];

  return (
    <aside
      aria-label="AI 副驾驶与漂移变更 Diff 面板"
      data-testid="workbench-right-copilot-pane"
      style={{
        width: 310,
        flexShrink: 0,
        borderLeft: '1px solid #e2e8f0',
        background: '#ffffff',
        color: '#0f172a',
        display: 'flex',
        flexDirection: 'column',
        minHeight: 0,
      }}
    >
      <div
        style={{
          padding: '10px 12px',
          borderBottom: '1px solid #e2e8f0',
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
        }}
      >
        <strong style={{ fontSize: 13 }}>🤖 AI 副驾驶 & 漂移 Diff</strong>
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="toggle-right-pane-btn"
          onClick={onToggleCollapse}
          style={{ fontSize: 11, padding: '2px 7px' }}
        >
          收起 ▶
        </button>
      </div>

      <div style={{ padding: 12, display: 'flex', flexDirection: 'column', gap: 12, overflowY: 'auto', flex: 1 }}>
        <div
          style={{
            border: '1px solid #e2e8f0',
            borderRadius: 8,
            padding: 10,
            background: '#f8fafc',
            display: 'flex',
            flexDirection: 'column',
            gap: 8,
          }}
        >
          <div style={{ fontSize: 12.5, fontWeight: 600 }}>双轨 AI 收录助手</div>
          <div className="small muted">
            按业务模块从冷底账取证，自动生成多接口编排链路与零 JSONPath 语义映射提案。
          </div>
          <button
            type="button"
            className="btn-sm"
            data-testid="right-pane-open-enrollment-btn"
            onClick={onOpenEnrollmentAssistant}
          >
            打开 AI 模块收录抽屉
          </button>
        </div>

        <div
          style={{
            border: '1px solid #e2e8f0',
            borderRadius: 8,
            padding: 10,
            display: 'flex',
            flexDirection: 'column',
            gap: 8,
          }}
        >
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
            <strong style={{ fontSize: 12.5 }}>字段级漂移检测 (Salsa)</strong>
            <button
              type="button"
              className="btn-secondary btn-sm"
              data-testid="workbench-run-invalidation-btn"
              disabled={scanning}
              onClick={() => void onRunDriftScan()}
              style={{ fontSize: 11, padding: '2px 8px' }}
            >
              {scanning ? '扫描中...' : '检测漂移'}
            </button>
          </div>

          {!lastScan ? (
            <div className="small muted">
              点击「检测漂移」对比上游源码与契约变更，精准识别 stale / endpoint_removed / mapping_broken。
            </div>
          ) : (
            <div data-testid="invalidation-notice" style={{ display: 'flex', flexDirection: 'column', gap: 8, fontSize: 12 }}>
              <div style={{ color: '#0f766e' }}>
                变更文件 {changedFiles.length} · 失效接口 {lastScan.invalidatedOps.length} · 漂移能力{' '}
                {lastScan.staleCapabilities.length} · Early Cutoff {lastScan.earlyCutoffFiles}
              </div>

              {changedFiles.length > 0 && (
                <div data-testid="drift-changed-files-list">
                  <div style={{ fontWeight: 600, fontSize: 11.5, marginBottom: 4 }}>真实变更文件：</div>
                  {changedFiles.map((f) => (
                    <div key={f} className="mono" style={{ fontSize: 11, color: '#334155' }}>
                      • {f}
                    </div>
                  ))}
                </div>
              )}

              {driftItems.length > 0 && (
                <div data-testid="drift-items-list" style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  {driftItems.map((d, i) => (
                    <div
                      key={`${d.driftKind}-${d.capabilityId ?? d.opId ?? i}`}
                      style={{
                        background: '#fffbeb',
                        border: '1px solid #fde68a',
                        borderRadius: 6,
                        padding: '6px 8px',
                        fontSize: 11.5,
                      }}
                    >
                      <div style={{ fontWeight: 600, color: '#b45309' }}>[{d.driftKind}]</div>
                      <div>{d.summary}</div>
                      {d.filePath && (
                        <div className="mono" style={{ fontSize: 10.5, color: '#64748b' }}>
                          {d.filePath}
                          {d.fieldPath ? ` · ${d.fieldPath}` : ''}
                        </div>
                      )}
                    </div>
                  ))}
                </div>
              )}

              {onOpenProposalsDrawer && lastScan.proposalsCreated > 0 && (
                <button
                  type="button"
                  className="btn-secondary btn-sm"
                  data-testid="open-drift-proposals-btn"
                  onClick={onOpenProposalsDrawer}
                >
                  查看全部变更提案 ({lastScan.proposalsCreated})
                </button>
              )}
            </div>
          )}
        </div>
      </div>
    </aside>
  );
};
