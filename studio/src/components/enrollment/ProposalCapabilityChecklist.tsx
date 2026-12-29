import React, { useMemo, useState } from 'react';
import type { ProposalCapabilityDraft } from '../../types/workbench/enrollment';

export interface IncludeDecision {
  capabilityId: string;
  included: boolean;
}

export interface ProposalCapabilityChecklistProps {
  capabilities: ProposalCapabilityDraft[];
  selectedCapId: string;
  busy?: boolean;
  onSelectCap: (capabilityId: string) => void;
  onToggleInclude: (decisions: IncludeDecision[]) => Promise<void> | void;
}

const JUNK_NAME_RE = /(^|[._/\-\s])(test\d*|flush|demo|ping|health|debug)($|[._/\-\s])/i;

function isCoreCandidate(cap: ProposalCapabilityDraft): boolean {
  if (cap.alreadyEnrolled) return false;
  const path = cap.pipelineSteps[0]?.normPath ?? '';
  return !JUNK_NAME_RE.test(cap.name) && !JUNK_NAME_RE.test(path) && !JUNK_NAME_RE.test(cap.capabilityId);
}

const METHOD_COLOR: Record<string, string> = {
  GET: '#0284c7',
  POST: '#d97706',
  PUT: '#7c3aed',
  PATCH: '#7c3aed',
  DELETE: '#dc2626',
};

/**
 * Compact scrollable capability checklist (Spec 008):
 * Prevents 60+ capability pills from flooding the viewport while enabling quick select-all /
 * deselect-all / core-only selection, inline filtering, and instant inspection below.
 */
export const ProposalCapabilityChecklist: React.FC<ProposalCapabilityChecklistProps> = ({
  capabilities,
  selectedCapId,
  busy = false,
  onSelectCap,
  onToggleInclude,
}) => {
  const [filterText, setFilterText] = useState('');

  const selectable = useMemo(
    () => capabilities.filter((c) => !c.alreadyEnrolled),
    [capabilities],
  );
  const includedCount = useMemo(
    () => selectable.filter((c) => c.included !== false).length,
    [selectable],
  );

  const visibleCaps = useMemo(() => {
    const q = filterText.trim().toLowerCase();
    if (!q) return capabilities;
    return capabilities.filter((c) => {
      const path = c.pipelineSteps[0]?.normPath ?? '';
      return (
        c.name.toLowerCase().includes(q) ||
        c.capabilityId.toLowerCase().includes(q) ||
        path.toLowerCase().includes(q)
      );
    });
  }, [capabilities, filterText]);

  const handleSelectAll = () => {
    const decisions = selectable.map((c) => ({ capabilityId: c.capabilityId, included: true }));
    if (decisions.length > 0) void onToggleInclude(decisions);
  };

  const handleSelectNone = () => {
    const decisions = selectable.map((c) => ({ capabilityId: c.capabilityId, included: false }));
    if (decisions.length > 0) void onToggleInclude(decisions);
  };

  const handleSelectCoreOnly = () => {
    let picked = 0;
    const decisions = selectable.map((c) => {
      const core = isCoreCandidate(c) && picked < 8;
      if (core) picked += 1;
      return { capabilityId: c.capabilityId, included: core };
    });
    if (decisions.length > 0) void onToggleInclude(decisions);
  };

  return (
    <section
      aria-label="候选能力勾选列表"
      data-testid="proposal-capability-checklist"
      style={{
        border: '1px solid #cbd5e1',
        borderRadius: 8,
        background: '#f8fafc',
        display: 'flex',
        flexDirection: 'column',
        overflow: 'hidden',
        flexShrink: 0,
      }}
    >
      <div
        style={{
          padding: '6px 8px',
          borderBottom: '1px solid #e2e8f0',
          background: '#ffffff',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 6,
          flexWrap: 'wrap',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
          <strong data-testid="proposal-included-count" style={{ fontSize: 12 }}>
            已勾选 {includedCount} / {selectable.length} 项
          </strong>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="checklist-select-all-btn"
            disabled={busy || selectable.length === 0}
            onClick={handleSelectAll}
            style={{ fontSize: 11, padding: '1px 7px' }}
          >
            全选
          </button>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="checklist-select-none-btn"
            disabled={busy || selectable.length === 0}
            onClick={handleSelectNone}
            style={{ fontSize: 11, padding: '1px 7px' }}
          >
            全不选
          </button>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="checklist-select-core-btn"
            disabled={busy || selectable.length === 0}
            onClick={handleSelectCoreOnly}
            style={{ fontSize: 11, padding: '1px 7px' }}
          >
            仅选核心
          </button>
        </div>

        <input
          type="search"
          data-testid="checklist-filter-input"
          value={filterText}
          onChange={(e) => setFilterText(e.target.value)}
          placeholder="筛选动作名称或路径..."
          style={{
            width: 190,
            padding: '2px 7px',
            fontSize: 11.5,
            borderRadius: 5,
            border: '1px solid #cbd5e1',
          }}
        />
      </div>

      <div
        data-testid="proposal-checklist-scroll"
        style={{
          maxHeight: 170,
          overflowY: 'auto',
          display: 'flex',
          flexDirection: 'column',
        }}
      >
        {visibleCaps.length === 0 ? (
          <div className="small muted" style={{ padding: 10 }}>
            无匹配动作。
          </div>
        ) : (
          visibleCaps.map((cap, idx) => {
            const isIncluded = !cap.alreadyEnrolled && cap.included !== false;
            const isSelected = cap.capabilityId === selectedCapId;
            const method = (cap.pipelineSteps[0]?.method ?? (cap.actionKind === 'mutation' ? 'POST' : 'GET')).toUpperCase();
            const needsPostConfirm =
              isIncluded && cap.requiresPostReadOnlyConfirm && !cap.postReadOnlyConfirmed;
            const hasBlocker =
              isIncluded &&
              (cap.writeBlockers.length > 0 ||
                (cap.actionKind === 'mutation' && cap.outputMappings.some((m) => !m.reversible)));

            return (
              <div
                key={`${cap.capabilityId}_${idx}`}
                data-testid={`proposal-cap-tab-${cap.capabilityId}`}
                onClick={() => onSelectCap(cap.capabilityId)}
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 8,
                  padding: '5px 8px',
                  borderBottom: '1px solid #e2e8f0',
                  background: isSelected ? '#eff6ff' : cap.alreadyEnrolled ? '#f1f5f9' : '#ffffff',
                  opacity: cap.alreadyEnrolled ? 0.72 : isIncluded ? 1 : 0.65,
                  cursor: 'pointer',
                  fontSize: 12,
                }}
              >
                <input
                  type="checkbox"
                  aria-label={`勾选收录 ${cap.name}`}
                  data-testid={`proposal-cap-checkbox-${cap.capabilityId}`}
                  checked={cap.alreadyEnrolled ? true : isIncluded}
                  disabled={busy || cap.alreadyEnrolled}
                  onClick={(e) => e.stopPropagation()}
                  onChange={(e) => {
                    e.stopPropagation();
                    void onToggleInclude([
                      { capabilityId: cap.capabilityId, included: e.target.checked },
                    ]);
                  }}
                />
                <span
                  className="mono"
                  style={{
                    fontSize: 10.5,
                    fontWeight: 700,
                    minWidth: 42,
                    color: METHOD_COLOR[method] ?? '#475569',
                  }}
                >
                  {method}
                </span>
                <span
                  style={{
                    fontWeight: isSelected ? 600 : 500,
                    color: '#0f172a',
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                    whiteSpace: 'nowrap',
                    flex: 1,
                  }}
                  title={cap.pipelineSteps[0]?.normPath ?? cap.capabilityId}
                >
                  {cap.name}
                </span>
                {cap.alreadyEnrolled && (
                  <span style={{ fontSize: 10.5, color: '#475569' }}>已收编 🔒</span>
                )}
                {needsPostConfirm && (
                  <span
                    data-testid={`cap-post-badge-${cap.capabilityId}`}
                    style={{
                      fontSize: 10.5,
                      background: '#fef3c7',
                      color: '#b45309',
                      borderRadius: 999,
                      padding: '1px 6px',
                      fontWeight: 600,
                    }}
                  >
                    POST待确认
                  </span>
                )}
                {hasBlocker && (
                  <span
                    style={{
                      fontSize: 10.5,
                      background: '#fee2e2',
                      color: '#b91c1c',
                      borderRadius: 999,
                      padding: '1px 6px',
                      fontWeight: 600,
                    }}
                  >
                    ⛔阻断
                  </span>
                )}
              </div>
            );
          })
        )}
      </div>
    </section>
  );
};
