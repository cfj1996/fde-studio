import React from 'react';
import type {
  LightState,
  LodLevel,
  MapStatsSummary,
  ViewportState,
} from '../../../types/workbench';

export interface MapCornerControlsProps {
  projectName: string;
  stats: MapStatsSummary;
  stateFilter: LightState[];
  unmappedTotal: number;
  viewport: ViewportState;
  lodLevel: LodLevel;
  onToggleSideMenu: () => void;
  onOpenSearch: () => void;
  onToggleStateFilter: (state: LightState) => void;
  onOpenProposals: () => void;
  onOpenAi: () => void;
  onOpenGlobalSimulate: () => void;
  onOpenRelease: () => void;
  onToggleUnmapped: () => void;
  onZoomOut: () => void;
  onZoomIn: () => void;
  onFitViewport: () => void;
}

const LOD_LABEL: Record<LodLevel, string> = {
  0: 'L0 业务域热力',
  1: 'L1 子模块簇',
  2: 'L2 能力节点',
};

const STATE_FILTER_META: Array<{ state: LightState; label: string }> = [
  { state: 'dark', label: '未纳入' },
  { state: 'warm', label: '待完善' },
  { state: 'lit', label: '已点亮' },
  { state: 'released', label: '已发布' },
];

const CAPSULE_STYLE: React.CSSProperties = {
  background: 'rgba(255, 255, 255, 0.94)',
  border: '1px solid #cbd5e1',
  borderRadius: 999,
  color: '#0f172a',
  boxShadow: '0 6px 20px rgba(15, 23, 42, 0.08)',
  backdropFilter: 'blur(10px)',
};

export const MapCornerControls: React.FC<MapCornerControlsProps> = ({
  projectName,
  stats,
  stateFilter,
  unmappedTotal,
  viewport,
  lodLevel,
  onToggleSideMenu,
  onOpenSearch,
  onToggleStateFilter,
  onOpenProposals,
  onOpenAi,
  onOpenGlobalSimulate,
  onOpenRelease,
  onToggleUnmapped,
  onZoomOut,
  onZoomIn,
  onFitViewport,
}) => (
  <>
    {/* Top-Left Floating Capsule */}
    <div
      data-testid="map-capsule-top-left"
      style={{
        ...CAPSULE_STYLE,
        position: 'absolute',
        top: 12,
        left: 14,
        zIndex: 25,
        display: 'flex',
        alignItems: 'center',
        gap: 8,
        padding: '6px 12px',
      }}
    >
      <button
        type="button"
        className="btn-secondary btn-sm"
        aria-label="打开项目悬浮菜单"
        data-testid="map-menu-trigger"
        onClick={onToggleSideMenu}
      >
        ☰
      </button>
      <strong style={{ fontSize: 13 }}>{projectName}</strong>
      <span className="pill pill-ok mono" data-testid="map-lighting-counter">
        已点亮 {stats.litCount} / {stats.totalCount}
      </span>
      <button
        type="button"
        className="btn-secondary btn-sm"
        data-testid="map-search-trigger"
        onClick={onOpenSearch}
      >
        ⌘K 搜索
      </button>

      <div style={{ display: 'flex', gap: 4 }} role="group" aria-label="点亮状态筛选">
        {STATE_FILTER_META.map(({ state, label }) => {
          const active = stateFilter.includes(state);
          return (
            <button
              key={state}
              type="button"
              data-testid={`state-filter-${state}`}
              aria-pressed={active}
              className={active ? 'btn-sm' : 'btn-secondary btn-sm'}
              style={{ padding: '3px 8px', fontSize: 11, opacity: active ? 1 : 0.55 }}
              onClick={() => onToggleStateFilter(state)}
            >
              {label}
            </button>
          );
        })}
      </div>
    </div>

    {/* Top-Right Floating Capsule */}
    <div
      data-testid="map-capsule-top-right"
      style={{
        ...CAPSULE_STYLE,
        position: 'absolute',
        top: 12,
        right: 14,
        zIndex: 25,
        display: 'flex',
        alignItems: 'center',
        gap: 8,
        padding: '6px 12px',
      }}
    >
      <button
        type="button"
        className={stats.pendingProposals > 0 ? 'btn-sm' : 'btn-secondary btn-sm'}
        data-testid="map-proposals-trigger"
        onClick={onOpenProposals}
      >
        ⚡ 变更提案 {stats.pendingProposals > 0 ? `(${stats.pendingProposals})` : ''}
      </button>
      <button
        type="button"
        className="btn-secondary btn-sm"
        data-testid="map-ai-trigger"
        onClick={onOpenAi}
      >
        ✨ AI 助手
      </button>
      <button
        type="button"
        className="btn-secondary btn-sm"
        data-testid="map-simulate-trigger"
        onClick={onOpenGlobalSimulate}
      >
        ▶ 全局试跑
      </button>
      <button
        type="button"
        className="btn-sm"
        data-testid="map-release-trigger"
        onClick={onOpenRelease}
      >
        📦 打包发布
      </button>
    </div>

    {/* Bottom-Left Floating Capsule */}
    <div
      data-testid="map-capsule-bottom-left"
      style={{ position: 'absolute', left: 14, bottom: 14, zIndex: 25 }}
    >
      <button
        type="button"
        className="btn-secondary"
        data-testid="map-unmapped-trigger"
        onClick={onToggleUnmapped}
        style={{ borderRadius: 999 }}
      >
        📥 未归类资料池 {unmappedTotal > 0 ? `(${unmappedTotal})` : ''}
      </button>
    </div>

    {/* Bottom-Right Floating Capsule */}
    <div
      data-testid="map-capsule-bottom-right"
      style={{
        ...CAPSULE_STYLE,
        position: 'absolute',
        right: 14,
        bottom: 14,
        zIndex: 25,
        display: 'flex',
        alignItems: 'center',
        gap: 6,
        padding: '5px 10px',
      }}
    >
      <span className="pill pill-info" data-testid="map-lod-badge">
        {LOD_LABEL[lodLevel]}
      </span>
      <button
        type="button"
        className="btn-secondary btn-sm"
        data-testid="map-zoom-out-btn"
        onClick={onZoomOut}
      >
        −
      </button>
      <span className="mono small" data-testid="map-zoom-pct">
        {Math.round(viewport.zoom * 100)}%
      </span>
      <button
        type="button"
        className="btn-secondary btn-sm"
        data-testid="map-zoom-in-btn"
        onClick={onZoomIn}
      >
        ＋
      </button>
      <button
        type="button"
        className="btn-secondary btn-sm"
        data-testid="map-fit-btn"
        onClick={onFitViewport}
      >
        适配
      </button>
    </div>
  </>
);
