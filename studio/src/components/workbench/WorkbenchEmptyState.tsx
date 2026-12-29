import React, { useMemo, useState } from 'react';
import type {
  ColdCatalogSummary,
  ColdCatalogUnitView,
} from '../../types/workbench/enrollment';

export interface WorkbenchEmptyStateProps {
  summary: ColdCatalogSummary | null;
  candidateUnits: ColdCatalogUnitView[];
  onStartEnrollFirst: (seedUnitId?: string) => void;
  onOpenSources: () => void;
}

/**
 * Center Pane Empty State when 0 modules are enrolled (Spec 008):
 * Displays Cold Catalog summary card, Chinese substring search, primary CTA
 * `[+ 收录首个业务模块]`, and quick high-cohesion module chips.
 */
export const WorkbenchEmptyState: React.FC<WorkbenchEmptyStateProps> = ({
  summary,
  candidateUnits,
  onStartEnrollFirst,
  onOpenSources,
}) => {
  const [search, setSearch] = useState('');

  const filteredChips = useMemo(() => {
    const q = search.trim().toLowerCase();
    const sorted = [...candidateUnits].sort((a, b) => b.primaryOpCount - a.primaryOpCount);
    if (!q) return sorted.slice(0, 8);
    return sorted
      .filter(
        (u) =>
          u.title.toLowerCase().includes(q) ||
          u.slug.toLowerCase().includes(q) ||
          u.samplePaths.some((p) => p.toLowerCase().includes(q)),
      )
      .slice(0, 8);
  }, [candidateUnits, search]);

  const codeCount = summary?.codeRepoCount ?? 0;
  const openapiCount = summary?.openapiCount ?? 0;
  const candidateCount = summary?.candidateUnitCount ?? candidateUnits.length;

  return (
    <section
      aria-label="工作台空态引导"
      data-testid="workbench-empty-state"
      style={{
        maxWidth: 760,
        margin: '32px auto',
        padding: 24,
        background: '#ffffff',
        color: '#0f172a',
        border: '1px solid #e2e8f0',
        borderRadius: 12,
        display: 'flex',
        flexDirection: 'column',
        gap: 16,
      }}
    >
      <div>
        <h2 style={{ margin: '0 0 6px', fontSize: 18 }}>按业务模块渐进收编，告别接口爆炸</h2>
        <div
          data-testid="cold-catalog-summary-card"
          style={{
            background: '#f8fafc',
            border: '1px solid #e2e8f0',
            borderRadius: 8,
            padding: '10px 12px',
            fontSize: 13,
            color: '#334155',
          }}
        >
          冷底账已索引：<strong>{codeCount}</strong> 源码 · <strong>{openapiCount}</strong> OpenAPI ·{' '}
          <strong>{candidateCount}</strong> 候选模块
          {summary && summary.totalOpsCount > 0 && (
            <span className="muted">（底层接口底账 {summary.totalOpsCount} 个，保持安静待命）</span>
          )}
        </div>
      </div>

      <div style={{ display: 'flex', gap: 8 }}>
        <input
          type="search"
          data-testid="empty-state-search-input"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="搜索候选业务模块（支持中文，如 商品管理、运费模板、订单）..."
          style={{
            flex: 1,
            padding: '8px 10px',
            borderRadius: 8,
            border: '1px solid #cbd5e1',
            fontSize: 13,
          }}
        />
        <button
          type="button"
          className="btn-sm"
          data-testid="enroll-first-module-btn"
          onClick={() => onStartEnrollFirst(filteredChips[0]?.unitId)}
        >
          + 收录首个业务模块
        </button>
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="empty-state-import-sources-btn"
          onClick={onOpenSources}
        >
          接入资料源 / 流量
        </button>
      </div>

      <div>
        <div style={{ fontSize: 12, fontWeight: 600, color: '#64748b', marginBottom: 8 }}>
          高内聚候选模块速选（点击立即打开双轨 AI 收录提案）：
        </div>
        {filteredChips.length === 0 ? (
          <div className="small muted">
            暂无匹配候选模块；请先接入源码仓库 / OpenAPI / HAR 流量，或放宽搜索关键词。
          </div>
        ) : (
          <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
            {filteredChips.map((u) => (
              <button
                key={u.unitId}
                type="button"
                data-testid={`quick-module-chip-${u.unitId}`}
                onClick={() => onStartEnrollFirst(u.unitId)}
                style={{
                  border: '1px solid #bfdbfe',
                  background: '#eff6ff',
                  color: '#1d4ed8',
                  borderRadius: 999,
                  padding: '5px 12px',
                  fontSize: 12.5,
                  cursor: 'pointer',
                  fontWeight: 500,
                }}
              >
                {u.title} ({u.primaryOpCount} 接口)
              </button>
            ))}
          </div>
        )}
      </div>
    </section>
  );
};
