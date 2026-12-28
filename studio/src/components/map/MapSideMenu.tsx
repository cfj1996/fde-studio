import React, { useEffect } from 'react';
import type { ProjectCardSummary } from '../../types/workbench';

export interface MapSideMenuProps {
  open: boolean;
  project: ProjectCardSummary;
  pendingProposalCount: number;
  mcpSourceCount?: number;
  onClose: () => void;
  onBackToProjects: () => void;
  onOpenGlobalKb: () => void;
  onOpenSources: () => void;
  onOpenMcpConfig?: () => void;
  onOpenPackKb: () => void;
  onOpenProposals: () => void;
  onOpenVersionHistory: () => void;
  onOpenLocalOverrides: () => void;
  onOpenRecognitionSettings?: () => void;
  onRebuildMap?: () => Promise<void> | void;
}

export const MapSideMenu: React.FC<MapSideMenuProps> = ({
  open,
  project,
  pendingProposalCount,
  mcpSourceCount = 0,
  onClose,
  onBackToProjects,
  onOpenGlobalKb,
  onOpenSources,
  onOpenMcpConfig,
  onOpenPackKb,
  onOpenProposals,
  onOpenVersionHistory,
  onOpenLocalOverrides,
  onOpenRecognitionSettings,
  onRebuildMap,
}) => {
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <aside
      aria-label="项目悬浮侧边菜单"
      data-testid="map-side-menu"
      style={{
        position: 'absolute',
        top: 60,
        left: 14,
        width: 272,
        background: 'rgba(15, 23, 42, 0.96)',
        border: '1px solid var(--border)',
        borderRadius: 12,
        padding: 12,
        zIndex: 35,
        boxShadow: '0 18px 44px rgba(0, 0, 0, 0.55)',
        display: 'flex',
        flexDirection: 'column',
        gap: 6,
      }}
    >
      <div
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          paddingBottom: 8,
          borderBottom: '1px solid var(--border)',
        }}
      >
        <div>
          <strong style={{ fontSize: 14 }}>{project.name}</strong>
          <div className="small muted mono">ns: {project.namespace}</div>
        </div>
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="side-menu-close-btn"
          onClick={onClose}
        >
          ×
        </button>
      </div>

      <button
        type="button"
        className="btn-secondary"
        data-testid="side-menu-back-projects"
        style={{ textAlign: 'left' }}
        onClick={() => {
          onClose();
          onBackToProjects();
        }}
      >
        ← 返回项目管理
      </button>
      <button
        type="button"
        className="btn-secondary"
        data-testid="side-menu-global-kb"
        style={{ textAlign: 'left' }}
        onClick={() => {
          onClose();
          onOpenGlobalKb();
        }}
      >
        📚 切换至公司知识库
      </button>

      <div style={{ borderTop: '1px solid var(--border)', margin: '4px 0' }} />

      <button
        type="button"
        className="btn-secondary"
        data-testid="side-menu-sources"
        style={{ textAlign: 'left' }}
        onClick={() => {
          onClose();
          onOpenSources();
        }}
      >
        📂 资料源管理 (本地 / 远程)
      </button>
      <button
        type="button"
        className="btn-secondary"
        data-testid="side-menu-mcp"
        style={{ textAlign: 'left', display: 'flex', justifyContent: 'space-between' }}
        onClick={() => {
          onClose();
          if (onOpenMcpConfig) {
            onOpenMcpConfig();
          } else {
            onOpenSources();
          }
        }}
      >
        <span>🔌 MCP 服务配置</span>
        {mcpSourceCount > 0 && <span className="pill pill-info">{mcpSourceCount}</span>}
      </button>
      <button
        type="button"
        className="btn-secondary"
        data-testid="side-menu-pack-kb"
        style={{ textAlign: 'left' }}
        onClick={() => {
          onClose();
          onOpenPackKb();
        }}
      >
        📖 项目专属知识库
      </button>
      <button
        type="button"
        className="btn-secondary"
        data-testid="side-menu-proposals"
        style={{ textAlign: 'left', display: 'flex', justifyContent: 'space-between' }}
        onClick={() => {
          onClose();
          onOpenProposals();
        }}
      >
        <span>⚡ 变更提案审核</span>
        {pendingProposalCount > 0 && (
          <span className="pill pill-warn">{pendingProposalCount}</span>
        )}
      </button>
      <button
        type="button"
        className="btn-secondary"
        data-testid="side-menu-version-history"
        style={{ textAlign: 'left' }}
        onClick={() => {
          onClose();
          onOpenVersionHistory();
        }}
      >
        🕘 版本历史（草稿 / 正式版）
      </button>
      <button
        type="button"
        className="btn-secondary"
        data-testid="side-menu-local-overrides"
        style={{ textAlign: 'left' }}
        onClick={() => {
          onClose();
          onOpenLocalOverrides();
        }}
      >
        ⚙️ 环境与本地覆盖 (.fde-local.json)
      </button>
      {onOpenRecognitionSettings && (
        <button
          type="button"
          className="btn-secondary"
          data-testid="side-menu-recognition-settings"
          style={{ textAlign: 'left' }}
          onClick={() => {
            onClose();
            onOpenRecognitionSettings();
          }}
        >
          🧭 识别规则配置 (.fde/recognition.json)
        </button>
      )}
      {onRebuildMap && (
        <button
          type="button"
          className="btn-secondary"
          data-testid="side-menu-rebuild-map"
          style={{ textAlign: 'left' }}
          onClick={() => {
            onClose();
            void onRebuildMap();
          }}
        >
          🔄 重建地图（按新骨架算法）
        </button>
      )}
    </aside>
  );
};
