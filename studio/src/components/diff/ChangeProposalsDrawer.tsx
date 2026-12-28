import React, { useMemo, useState } from 'react';
import type {
  ChangeProposalView,
  ProposalKind,
  ProposalResolutionAction,
} from '../../types/workbench';

export interface ChangeProposalsDrawerProps {
  open: boolean;
  proposals: ChangeProposalView[];
  onClose: () => void;
  onResolve: (
    decisions: Array<{ proposalId: string; action: ProposalResolutionAction }>,
  ) => Promise<void> | void;
}

const KIND_META: Record<ProposalKind, { label: string; pillClass: string }> = {
  added: { label: '新增', pillClass: 'pill-ok' },
  modified: { label: '变更', pillClass: 'pill-info' },
  removed: { label: '源头移除', pillClass: 'pill-danger' },
  conflict: { label: '🔒 人工锁冲突', pillClass: 'pill-warn' },
};

function formatValue(val: unknown): string {
  if (val === undefined || val === null) return '（无）';
  if (typeof val === 'string') return val;
  return JSON.stringify(val, null, 2);
}

export const ChangeProposalsDrawer: React.FC<ChangeProposalsDrawerProps> = ({
  open,
  proposals,
  onClose,
  onResolve,
}) => {
  const [kindFilter, setKindFilter] = useState<'all' | ProposalKind>('all');
  const [resolving, setResolving] = useState(false);

  const pendingProposals = useMemo(
    () =>
      proposals.filter((p) => {
        if (p.status !== 'pending') return false;
        if (kindFilter !== 'all' && p.kind !== kindFilter) return false;
        return true;
      }),
    [proposals, kindFilter],
  );

  if (!open) return null;

  const nonConflictIds = pendingProposals
    .filter((p) => p.kind !== 'conflict' && !p.manualLocked)
    .map((p) => p.proposalId);

  const handleResolveOne = async (proposalId: string, action: ProposalResolutionAction) => {
    setResolving(true);
    try {
      await onResolve([{ proposalId, action }]);
    } finally {
      setResolving(false);
    }
  };

  const handleBatchAcceptNonConflicts = async () => {
    if (nonConflictIds.length === 0) return;
    setResolving(true);
    try {
      await onResolve(nonConflictIds.map((proposalId) => ({ proposalId, action: 'accept' })));
    } finally {
      setResolving(false);
    }
  };

  return (
    <div
      className="ai-drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="变更提案与三方冲突裁决"
      data-testid="change-proposals-drawer"
      onClick={onClose}
    >
      <div
        className="ai-drawer"
        style={{ width: 'min(760px, 96vw)', display: 'flex', flexDirection: 'column', gap: 14 }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="card-header-row" style={{ marginBottom: 0 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 18 }}>⚡ 变更提案（3-Way Diff 增量审核）</h2>
            <div className="small muted">
              绝不静默覆盖人工锁定字段（🔒），源头消失项仅告警不自动删节点
            </div>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            关闭
          </button>
        </div>

        <div className="inline-header" style={{ marginBottom: 0 }}>
          <div className="button-strip">
            {(['all', 'conflict', 'added', 'modified', 'removed'] as const).map((k) => (
              <button
                key={k}
                type="button"
                data-testid={`proposal-filter-${k}`}
                className={kindFilter === k ? 'btn-sm' : 'btn-secondary btn-sm'}
                onClick={() => setKindFilter(k)}
              >
                {k === 'all' ? '全部待审' : KIND_META[k].label}
              </button>
            ))}
          </div>
          <button
            type="button"
            className="btn-sm"
            data-testid="proposals-batch-accept-btn"
            disabled={resolving || nonConflictIds.length === 0}
            onClick={() => void handleBatchAcceptNonConflicts()}
          >
            批量接受非冲突项 ({nonConflictIds.length})
          </button>
        </div>

        {pendingProposals.length === 0 ? (
          <div className="sub-card small muted">当前筛选条件下无待审核的变更提案。</div>
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            {pendingProposals.map((p) => {
              const meta = KIND_META[p.kind];
              const isConflict = p.kind === 'conflict' || p.manualLocked;
              return (
                <article
                  key={p.proposalId}
                  className="sub-card"
                  data-testid={`proposal-item-${p.proposalId}`}
                  style={{
                    borderColor: isConflict ? '#f59e0b' : p.kind === 'removed' ? '#ef4444' : undefined,
                  }}
                >
                  <div className="inline-header" style={{ marginBottom: 6 }}>
                    <div className="button-strip">
                      <span className={`pill ${meta.pillClass}`}>{meta.label}</span>
                      <strong>{p.summary}</strong>
                    </div>
                    <span className="small muted mono">
                      {p.targetId}
                      {p.fieldPath ? `.${p.fieldPath}` : ''}
                    </span>
                  </div>

                  {p.kind === 'removed' && (
                    <div className="notice-danger" style={{ marginBottom: 8 }}>
                      引用资料已消失：系统已标红告警，绝不会自动删除该能力节点，请人工确认是否标记「未纳入」或忽略。
                    </div>
                  )}

                  {/* Side-by-side 3-Way Diff for locked conflicts or modifications */}
                  {(isConflict || p.beforeValue !== undefined || p.proposedValue !== undefined) && (
                    <div
                      className="dual-view-grid"
                      data-testid={`proposal-diff-${p.proposalId}`}
                      style={{ marginBottom: 10 }}
                    >
                      <div className="bound-box">
                        <div className="small muted" style={{ marginBottom: 4 }}>
                          {isConflict ? '当前人工锁定值 🔒' : '变更前值'}
                        </div>
                        <pre className="preview-code mono" style={{ margin: 0 }}>
                          {formatValue(p.beforeValue)}
                        </pre>
                      </div>
                      <div className="bound-box" style={{ borderColor: '#3b82f6' }}>
                        <div className="small muted" style={{ marginBottom: 4 }}>
                          新资料建议值
                        </div>
                        <pre className="preview-code mono" style={{ margin: 0 }}>
                          {formatValue(p.proposedValue)}
                        </pre>
                      </div>
                    </div>
                  )}

                  <div className="button-strip">
                    {isConflict ? (
                      <>
                        <button
                          type="button"
                          className="btn-sm"
                          data-testid={`proposal-keep-manual-${p.proposalId}`}
                          disabled={resolving}
                          onClick={() => void handleResolveOne(p.proposalId, 'keep_manual')}
                        >
                          保留人工锁定值 🔒
                        </button>
                        <button
                          type="button"
                          className="btn-secondary btn-sm"
                          data-testid={`proposal-accept-${p.proposalId}`}
                          disabled={resolving}
                          onClick={() => void handleResolveOne(p.proposalId, 'accept')}
                        >
                          采用新资料建议值
                        </button>
                      </>
                    ) : (
                      <>
                        <button
                          type="button"
                          className="btn-sm"
                          data-testid={`proposal-accept-${p.proposalId}`}
                          disabled={resolving}
                          onClick={() => void handleResolveOne(p.proposalId, 'accept')}
                        >
                          接受并合入
                        </button>
                        {p.kind === 'added' && (
                          <button
                            type="button"
                            className="btn-secondary btn-sm"
                            data-testid={`proposal-move-unmapped-${p.proposalId}`}
                            disabled={resolving}
                            onClick={() => void handleResolveOne(p.proposalId, 'move_unmapped')}
                          >
                            放入未归类池
                          </button>
                        )}
                        <button
                          type="button"
                          className="btn-danger-ghost btn-sm"
                          data-testid={`proposal-reject-${p.proposalId}`}
                          disabled={resolving}
                          onClick={() => void handleResolveOne(p.proposalId, 'reject')}
                        >
                          忽略
                        </button>
                      </>
                    )}
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
};
