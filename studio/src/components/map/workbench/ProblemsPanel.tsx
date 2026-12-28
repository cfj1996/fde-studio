import React, { useEffect, useState } from 'react';
import type {
  ChangeProposalView,
  JumpSection,
  LightingCheckCode,
  ProblemNodeItem,
  ProblemsPageResult,
} from '../../../types/workbench';
import { normalizeLightingCheckItem } from '../../../ipc/bridge/normalizers';
import { useI18n } from '../../../i18n';
import { useVirtualList } from './useVirtualList';

export type ProblemsPanelTab = 'config_missing' | 'unreviewed_only' | 'proposals';

export interface ProblemsPanelProps {
  open: boolean;
  height: number;
  activeTab: ProblemsPanelTab;
  onTabChange: (tab: ProblemsPanelTab) => void;
  problemPage: ProblemsPageResult | null;
  proposals: ChangeProposalView[];
  loading: boolean;
  selectedNodeId: string | null;
  domainFilter: string;
  codeFilter: LightingCheckCode | '';
  domains: Array<{ id: string; title: string }>;
  onDomainFilterChange: (domainId: string) => void;
  onCodeFilterChange: (code: LightingCheckCode | '') => void;
  onLoadMore?: () => void;
  onSelectProblemNode: (item: ProblemNodeItem) => void;
  onFixProblemNode: (item: ProblemNodeItem, section: JumpSection) => void;
  onBatchConfirm: (nodeIds: string[]) => Promise<void> | void;
  onSelectProposal: (proposal: ChangeProposalView) => void;
  onOpenUnmapped: () => void;
  onClose: () => void;
}

const ROW_HEIGHT = 36;
const FILTER_CODES: LightingCheckCode[] = [
  'MISSING_PERMISSIONS',
  'WRITE_SAFETY_INCOMPLETE',
  'PIPELINE_CONTRACT_ERROR',
  'INVALID_ID_OR_DOMAIN',
  'LOCKED_GLOBAL_KB_VIOLATION',
];

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return (
    target.tagName === 'INPUT' ||
    target.tagName === 'TEXTAREA' ||
    target.tagName === 'SELECT' ||
    target.isContentEditable
  );
}

function primaryJumpOf(item: ProblemNodeItem): JumpSection {
  const first = item.issues.find((i) => i.code !== 'UNREVIEWED_CHANGES') ?? item.issues[0];
  if (!first) return 'review';
  return normalizeLightingCheckItem({ code: first.code }).jumpSection ?? 'review';
}

export const ProblemsPanel: React.FC<ProblemsPanelProps> = ({
  open,
  height,
  activeTab,
  onTabChange,
  problemPage,
  proposals,
  loading,
  selectedNodeId,
  domainFilter,
  codeFilter,
  domains,
  onDomainFilterChange,
  onCodeFilterChange,
  onLoadMore,
  onSelectProblemNode,
  onFixProblemNode,
  onBatchConfirm,
  onSelectProposal,
  onOpenUnmapped,
  onClose,
}) => {
  const { t } = useI18n();
  const [focusedIdx, setFocusedIdx] = useState(0);
  const [checkedIds, setCheckedIds] = useState<string[]>([]);

  const items = problemPage?.items ?? [];
  const totals = problemPage?.totals ?? {
    configMissingNodes: 0,
    unreviewedOnlyNodes: 0,
    pendingProposals: proposals.length,
    unmappedFacts: 0,
    byCode: {},
  };

  useEffect(() => {
    setFocusedIdx(0);
    setCheckedIds([]);
  }, [activeTab, domainFilter, codeFilter]);

  const listHeight = Math.max(96, height - 76);
  const virtual = useVirtualList(
    activeTab === 'proposals' ? proposals.length : items.length,
    ROW_HEIGHT,
    listHeight,
  );

  if (!open) return null;

  const handleKeyDown: React.KeyboardEventHandler<HTMLDivElement> = (e) => {
    if (e.nativeEvent.isComposing || isEditableTarget(e.target)) return;
    const count = activeTab === 'proposals' ? proposals.length : items.length;
    if (count === 0) return;

    if (e.key === 'j' || e.key === 'ArrowDown') {
      e.preventDefault();
      setFocusedIdx((i) => Math.min(count - 1, i + 1));
    } else if (e.key === 'k' || e.key === 'ArrowUp') {
      e.preventDefault();
      setFocusedIdx((i) => Math.max(0, i - 1));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (activeTab === 'proposals') {
        const prop = proposals[focusedIdx];
        if (prop) onSelectProposal(prop);
        return;
      }
      const item = items[focusedIdx];
      if (!item) return;
      onFixProblemNode(item, primaryJumpOf(item));
      if (e.metaKey || e.ctrlKey) {
        setFocusedIdx((i) => Math.min(count - 1, i + 1));
      }
    }
  };

  const toggleCheck = (nodeId: string) => {
    setCheckedIds((prev) =>
      prev.includes(nodeId) ? prev.filter((id) => id !== nodeId) : [...prev, nodeId],
    );
  };

  return (
    <section
      data-testid="problems-panel"
      tabIndex={0}
      onKeyDown={handleKeyDown}
      style={{
        height,
        borderTop: '1px solid #cbd5e1',
        background: '#ffffff',
        color: '#0f172a',
        display: 'flex',
        flexDirection: 'column',
        outline: 'none',
        flexShrink: 0,
      }}
    >
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 8,
          padding: '6px 12px',
          borderBottom: '1px solid #e2e8f0',
          background: '#f8fafc',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <button
            type="button"
            data-testid="problems-tab-config_missing"
            className={activeTab === 'config_missing' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => onTabChange('config_missing')}
          >
            {t('ide.problems.tabConfigMissing', { count: totals.configMissingNodes })}
          </button>
          <button
            type="button"
            data-testid="problems-tab-unreviewed_only"
            className={activeTab === 'unreviewed_only' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => onTabChange('unreviewed_only')}
          >
            {t('ide.problems.tabUnreviewed', { count: totals.unreviewedOnlyNodes })}
          </button>
          <button
            type="button"
            data-testid="problems-tab-proposals"
            className={activeTab === 'proposals' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => onTabChange('proposals')}
          >
            {t('ide.problems.tabProposals', { count: totals.pendingProposals })}
          </button>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          {activeTab === 'unreviewed_only' && items.length > 0 && (
            <button
              type="button"
              data-testid="problems-batch-confirm-btn"
              className="btn-sm"
              disabled={checkedIds.length === 0}
              onClick={() => {
                void onBatchConfirm(checkedIds);
                setCheckedIds([]);
              }}
            >
              {t('ide.action.batchConfirm')} ({checkedIds.length})
            </button>
          )}
          {activeTab !== 'proposals' && (
            <>
              <select
                aria-label="按业务域筛选"
                value={domainFilter}
                onChange={(e) => onDomainFilterChange(e.target.value)}
                style={{ fontSize: 12, padding: '2px 6px' }}
              >
                <option value="">{t('ide.problems.filterAll')}</option>
                {domains.map((d) => (
                  <option key={d.id} value={d.id}>
                    {d.title}
                  </option>
                ))}
              </select>
              {activeTab === 'config_missing' && (
                <select
                  aria-label="按问题类型筛选"
                  value={codeFilter}
                  onChange={(e) => onCodeFilterChange(e.target.value as LightingCheckCode | '')}
                  style={{ fontSize: 12, padding: '2px 6px' }}
                >
                  <option value="">{t('ide.problems.filterAll')}</option>
                  {FILTER_CODES.map((c) => (
                    <option key={c} value={c}>
                      {normalizeLightingCheckItem({ code: c }).label}
                    </option>
                  ))}
                </select>
              )}
            </>
          )}
          <button
            type="button"
            className="btn-secondary btn-sm"
            aria-label={t('common.close')}
            onClick={onClose}
          >
            ×
          </button>
        </div>
      </div>

      {totals.unmappedFacts > 0 && (
        <button
          type="button"
          data-testid="problems-unmapped-banner"
          onClick={onOpenUnmapped}
          style={{
            textAlign: 'left',
            padding: '5px 12px',
            fontSize: 12,
            background: '#eff6ff',
            color: '#1d4ed8',
            border: 'none',
            borderBottom: '1px solid #dbeafe',
            cursor: 'pointer',
          }}
        >
          ℹ {t('ide.problems.unmappedBanner', { count: totals.unmappedFacts })}
        </button>
      )}

      <div
        style={{ flex: 1, overflowY: 'auto', position: 'relative' }}
        onScroll={(e) => virtual.onScroll(e.currentTarget.scrollTop)}
      >
        {loading && <div className="small muted" style={{ padding: 10 }}>{t('common.loading')}</div>}
        {!loading && activeTab === 'proposals' && proposals.length === 0 && (
          <div className="small muted" style={{ padding: 10 }}>{t('ide.problems.empty')}</div>
        )}
        {!loading && activeTab !== 'proposals' && items.length === 0 && (
          <div className="small muted" style={{ padding: 10 }}>{t('ide.problems.empty')}</div>
        )}

        <div style={{ height: virtual.totalHeight, position: 'relative' }}>
          <div style={{ transform: `translateY(${virtual.offsetTop}px)` }}>
            {activeTab === 'proposals'
              ? proposals.slice(virtual.startIndex, virtual.endIndex).map((prop, offset) => {
                  const idx = virtual.startIndex + offset;
                  return (
                    <div
                      key={prop.proposalId}
                      data-testid={`problem-proposal-${prop.proposalId}`}
                      onClick={() => {
                        setFocusedIdx(idx);
                        onSelectProposal(prop);
                      }}
                      style={{
                        height: ROW_HEIGHT,
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        padding: '0 12px',
                        borderBottom: '1px solid #f1f5f9',
                        background: idx === focusedIdx ? '#eff6ff' : 'transparent',
                        cursor: 'pointer',
                        fontSize: 12.5,
                      }}
                    >
                      <span>⚡ {prop.summary}</span>
                      <span className="small muted mono">{prop.targetId}</span>
                    </div>
                  );
                })
              : items.slice(virtual.startIndex, virtual.endIndex).map((item, offset) => {
                  const idx = virtual.startIndex + offset;
                  const active = idx === focusedIdx || item.nodeId === selectedNodeId;
                  return (
                    <div
                      key={item.nodeId}
                      data-testid={`problem-row-${item.nodeId}`}
                      onClick={() => {
                        setFocusedIdx(idx);
                        onSelectProblemNode(item);
                      }}
                      style={{
                        height: ROW_HEIGHT,
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        gap: 8,
                        padding: '0 12px',
                        borderBottom: '1px solid #f1f5f9',
                        background: active ? '#eff6ff' : 'transparent',
                        cursor: 'pointer',
                        fontSize: 12.5,
                      }}
                    >
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                        {activeTab === 'unreviewed_only' && (
                          <input
                            type="checkbox"
                            data-testid={`problem-check-${item.nodeId}`}
                            checked={checkedIds.includes(item.nodeId)}
                            onClick={(e) => e.stopPropagation()}
                            onChange={() => toggleCheck(item.nodeId)}
                          />
                        )}
                        <strong style={{ whiteSpace: 'nowrap' }}>{item.nodeTitle}</strong>
                        <div style={{ display: 'flex', gap: 4, overflow: 'hidden' }}>
                          {item.issues.map((iss) => (
                            <span
                              key={iss.code}
                              className="pill pill-warn"
                              style={{ fontSize: 10.5, padding: '1px 6px' }}
                            >
                              {normalizeLightingCheckItem({ code: iss.code }).label}
                            </span>
                          ))}
                        </div>
                      </div>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexShrink: 0 }}>
                        <span className="small muted">{item.breadcrumb.join(' / ')}</span>
                        <button
                          type="button"
                          className="btn-secondary btn-sm"
                          data-testid={`problem-fix-${item.nodeId}`}
                          style={{ padding: '2px 8px', fontSize: 11 }}
                          onClick={(e) => {
                            e.stopPropagation();
                            onFixProblemNode(item, primaryJumpOf(item));
                          }}
                        >
                          ⏎ {t('ide.action.fix')}
                        </button>
                      </div>
                    </div>
                  );
                })}
          </div>
        </div>
        {activeTab !== 'proposals' && problemPage?.nextCursor && onLoadMore && (
          <div style={{ padding: 8, textAlign: 'center' }}>
            <button type="button" className="btn-secondary btn-sm" onClick={onLoadMore}>
              {t('ide.problems.loadMore')}
            </button>
          </div>
        )}
      </div>
    </section>
  );
};
