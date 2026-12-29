import React, { useState } from 'react';
import type {
  CatalogSearchUnitsResponse,
  ColdCatalogFacet,
  ColdCatalogUnitView,
} from '../../types/workbench/enrollment';

export interface ColdCatalogNavPanelProps {
  catalog: CatalogSearchUnitsResponse | null;
  query: string;
  facet: ColdCatalogFacet;
  selectedUnitIds: string[];
  loading?: boolean;
  onChangeQuery: (q: string) => void;
  onChangeFacet: (f: ColdCatalogFacet) => void;
  onSelectUnit: (unit: ColdCatalogUnitView) => void;
}

const FACET_TABS: Array<{ id: ColdCatalogFacet; label: string }> = [
  { id: 'route', label: '菜单/路由' },
  { id: 'directory', label: '目录' },
  { id: 'openapi_tag', label: 'OpenAPI Tag' },
  { id: 'traffic_prefix', label: '流量前缀' },
];

function getFacetCount(catalog: CatalogSearchUnitsResponse | null, facet: ColdCatalogFacet): number {
  if (!catalog) return 0;
  if (facet === 'route') return catalog.facets.route;
  if (facet === 'directory') return catalog.facets.directory;
  if (facet === 'openapi_tag') return catalog.facets.openapiTag;
  if (facet === 'traffic_prefix') return catalog.facets.trafficPrefix;
  return catalog.total;
}

/**
 * Left Panel of Dual-Track Enrollment Drawer (Spec 008):
 * Chinese substring search + adaptive multi-facet tabs + light links for unresolved/failed files.
 */
export const ColdCatalogNavPanel: React.FC<ColdCatalogNavPanelProps> = ({
  catalog,
  query,
  facet,
  selectedUnitIds,
  loading = false,
  onChangeQuery,
  onChangeFacet,
  onSelectUnit,
}) => {
  const [diagView, setDiagView] = useState<'none' | 'unresolved' | 'failed'>('none');
  const units = catalog?.items ?? [];
  const unresolved = catalog?.unresolvedCallSites ?? [];
  const failedFiles = catalog?.failedFiles ?? [];
  const selectedSet = new Set(selectedUnitIds);

  return (
    <aside
      aria-label="冷底账多面导航"
      data-testid="cold-catalog-nav-panel"
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 8,
        borderRight: '1px solid #e2e8f0',
        padding: 10,
        background: '#f8fafc',
        overflowY: 'auto',
        minHeight: 0,
      }}
    >
      <input
        type="search"
        data-testid="enrollment-catalog-search"
        placeholder="搜索业务模块（支持中文子串，如 商品/运费）..."
        value={query}
        onChange={(e) => onChangeQuery(e.target.value)}
        style={{
          width: '100%',
          padding: '6px 8px',
          fontSize: 12,
          borderRadius: 6,
          border: '1px solid #cbd5e1',
          background: '#ffffff',
          color: '#0f172a',
        }}
      />

      <div role="tablist" aria-label="冷底账维度" style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
        <button
          type="button"
          role="tab"
          aria-selected={facet === 'all'}
          data-testid="facet-tab-all"
          onClick={() => onChangeFacet('all')}
          className={facet === 'all' ? 'btn-sm' : 'btn-secondary btn-sm'}
          style={{ fontSize: 11, padding: '3px 7px' }}
        >
          全部 ({catalog?.total ?? 0})
        </button>
        {FACET_TABS.map((tab) => (
          <button
            key={tab.id}
            type="button"
            role="tab"
            aria-selected={facet === tab.id}
            data-testid={`facet-tab-${tab.id}`}
            onClick={() => onChangeFacet(tab.id)}
            className={facet === tab.id ? 'btn-sm' : 'btn-secondary btn-sm'}
            style={{ fontSize: 11, padding: '3px 7px' }}
          >
            {tab.label} ({getFacetCount(catalog, tab.id)})
          </button>
        ))}
      </div>

      <div style={{ flex: 1, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 6 }}>
        {loading ? (
          <div className="small muted">检索冷底账中...</div>
        ) : units.length === 0 ? (
          <div className="small muted" data-testid="cold-catalog-empty">
            未找到匹配的候选业务模块。
          </div>
        ) : (
          units.map((unit) => {
            const active = selectedSet.has(unit.unitId);
            return (
              <button
                key={unit.unitId}
                type="button"
                data-testid={`cold-unit-${unit.unitId}`}
                onClick={() => onSelectUnit(unit)}
                style={{
                  textAlign: 'left',
                  padding: '8px 9px',
                  borderRadius: 8,
                  border: active ? '1.5px solid #2563eb' : '1px solid #e2e8f0',
                  background: active ? '#eff6ff' : '#ffffff',
                  color: '#0f172a',
                  cursor: 'pointer',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 4,
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 4 }}>
                  <strong style={{ fontSize: 12.5 }}>{unit.title}</strong>
                  {unit.enrolled && (
                    <span
                      style={{
                        fontSize: 10,
                        background: '#f0fdf4',
                        color: '#15803d',
                        borderRadius: 999,
                        padding: '1px 6px',
                      }}
                    >
                      已收编
                    </span>
                  )}
                </div>
                <div style={{ fontSize: 11, color: '#64748b' }}>
                  主属 {unit.primaryOpCount} · 共享 {unit.sharedOpCount} · 外链 {unit.externalOpCount}
                </div>
                <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap', fontSize: 10.5 }}>
                  {unit.sourceKinds.map((sk) => (
                    <span
                      key={sk}
                      style={{
                        background: '#f1f5f9',
                        color: '#334155',
                        borderRadius: 4,
                        padding: '1px 5px',
                      }}
                    >
                      {sk === 'code_repo' ? '✅源码' : sk === 'openapi' ? '✅OpenAPI' : `✅${sk}`}
                    </span>
                  ))}
                </div>
              </button>
            );
          })
        )}
      </div>

      <div
        style={{
          borderTop: '1px solid #e2e8f0',
          paddingTop: 8,
          display: 'flex',
          flexDirection: 'column',
          gap: 6,
          fontSize: 11,
        }}
      >
        <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
          <button
            type="button"
            data-testid="toggle-unresolved-link"
            onClick={() => setDiagView((v) => (v === 'unresolved' ? 'none' : 'unresolved'))}
            style={{
              background: 'none',
              border: 'none',
              padding: 0,
              color: '#475569',
              cursor: 'pointer',
              textDecoration: 'underline',
              fontSize: 11,
            }}
          >
            未归属/动态接口 ({catalog?.summary.unresolvedCount ?? unresolved.length})
          </button>
          <button
            type="button"
            data-testid="toggle-failed-files-link"
            onClick={() => setDiagView((v) => (v === 'failed' ? 'none' : 'failed'))}
            style={{
              background: 'none',
              border: 'none',
              padding: 0,
              color: '#b45309',
              cursor: 'pointer',
              textDecoration: 'underline',
              fontSize: 11,
            }}
          >
            解析失败文件 ({catalog?.summary.failedFilesCount ?? failedFiles.length})
          </button>
        </div>

        {diagView === 'unresolved' && (
          <div
            data-testid="unresolved-callsites-list"
            style={{
              maxHeight: 130,
              overflowY: 'auto',
              background: '#ffffff',
              border: '1px solid #e2e8f0',
              borderRadius: 6,
              padding: 6,
            }}
          >
            {unresolved.length === 0 ? (
              <span className="muted">无未归属/动态调用点。</span>
            ) : (
              unresolved.map((u) => (
                <div key={u.siteId} className="mono" style={{ fontSize: 10.5, marginBottom: 4 }}>
                  {u.method} {u.rawUrl} ({u.filePath}:{u.line}) — {u.reason}
                </div>
              ))
            )}
          </div>
        )}

        {diagView === 'failed' && (
          <div
            data-testid="failed-files-list"
            style={{
              maxHeight: 130,
              overflowY: 'auto',
              background: '#fffbeb',
              border: '1px solid #fde68a',
              borderRadius: 6,
              padding: 6,
            }}
          >
            {failedFiles.length === 0 ? (
              <span className="muted">无解析失败文件。</span>
            ) : (
              failedFiles.map((f) => (
                <div key={`${f.sourceId}-${f.filePath}`} className="mono" style={{ fontSize: 10.5, marginBottom: 4 }}>
                  {f.filePath}: {f.reason}
                </div>
              ))
            )}
          </div>
        )}
      </div>
    </aside>
  );
};
