import React, { useState } from 'react';
import type { StagingAuthProfile } from '../../types/workbench/enrollment';
import type {
  LocalLlmSettingsInput,
  LocalLlmSettingsView,
} from '../../types/workbench/agentChat';
import { StagingAuthCapsule } from './StagingAuthCapsule';
import { LlmSettingsPopover } from './LlmSettingsPopover';

export type WorkbenchViewTab = 'workbench' | 'relations';

export interface WorkbenchTopBarProps {
  projectTitle: string;
  packDir: string;
  activeView: WorkbenchViewTab;
  sourcesCount?: number;
  stagingProfile: StagingAuthProfile | null;
  llmSettings: LocalLlmSettingsView | null;
  onChangeView: (view: WorkbenchViewTab) => void;
  onSaveStagingProfile: (profile: StagingAuthProfile) => Promise<StagingAuthProfile>;
  onSaveLlmSettings: (input: LocalLlmSettingsInput) => Promise<LocalLlmSettingsView>;
  onOpenTrafficImport: () => void;
  onOpenColdCatalog?: () => void;
  onOpenManualEnrollment?: () => void;
  onOpenRelease?: () => void;
  onBackToProjects?: () => void;
  onSwitchToCanvas?: () => void;
  onOpenSimulate?: () => void;
  onOpenCommandPalette?: () => void;
  onOpenSettings?: () => void;
}

const MENU_ITEM_STYLE: React.CSSProperties = {
  textAlign: 'left',
  width: '100%',
  background: 'transparent',
  color: '#0f172a',
  border: 'none',
  borderRadius: 6,
  padding: '7px 10px',
  fontSize: 12.5,
  cursor: 'pointer',
};

/**
 * Minimal 48px TopBar for Agent-First Studio:
 * `← 项目列表` | Project Name | `🔌 资料源` | `🔑 测试站鉴权` | `🤖 模型设置` | `更多视图 ▾`.
 */
export const WorkbenchTopBar: React.FC<WorkbenchTopBarProps> = ({
  projectTitle,
  packDir,
  activeView,
  sourcesCount,
  stagingProfile,
  llmSettings,
  onChangeView,
  onSaveStagingProfile,
  onSaveLlmSettings,
  onOpenTrafficImport,
  onOpenColdCatalog,
  onOpenManualEnrollment,
  onOpenRelease,
  onBackToProjects,
  onSwitchToCanvas,
  onOpenSimulate,
  onOpenCommandPalette,
  onOpenSettings,
}) => {
  const [moreOpen, setMoreOpen] = useState(false);

  const runAndClose = (fn?: () => void) => {
    setMoreOpen(false);
    fn?.();
  };

  return (
    <header
      data-testid="workbench-topbar"
      style={{
        height: 48,
        padding: '0 14px',
        background: '#ffffff',
        color: '#0f172a',
        borderBottom: '1px solid #e2e8f0',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        gap: 10,
        flexShrink: 0,
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
        {onBackToProjects && (
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="workbench-back-btn"
            onClick={onBackToProjects}
          >
            ← 项目列表
          </button>
        )}
        <strong
          data-testid="workbench-project-title"
          style={{
            fontSize: 14.5,
            whiteSpace: 'nowrap',
            overflow: 'hidden',
            textOverflow: 'ellipsis',
            maxWidth: 220,
          }}
        >
          {projectTitle}
        </strong>
        {activeView === 'relations' && (
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="view-switch-workbench"
            onClick={() => onChangeView('workbench')}
          >
            ← 返回 Agent 对话
          </button>
        )}
      </div>

      <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="workbench-import-traffic-btn"
          onClick={onOpenTrafficImport}
        >
          🔌 资料源{sourcesCount !== undefined ? ` (${sourcesCount})` : ''}
        </button>

        <StagingAuthCapsule
          packDir={packDir}
          profile={stagingProfile}
          onSaveProfile={onSaveStagingProfile}
        />

        <LlmSettingsPopover settings={llmSettings} onSave={onSaveLlmSettings} />

        <div style={{ position: 'relative' }}>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="more-views-menu-btn"
            aria-expanded={moreOpen}
            onClick={() => setMoreOpen((v) => !v)}
          >
            更多视图 ▾
          </button>

          {moreOpen && (
            <div
              role="menu"
              data-testid="more-views-dropdown"
              style={{
                position: 'absolute',
                top: 'calc(100% + 6px)',
                right: 0,
                zIndex: 60,
                width: 185,
                background: '#ffffff',
                border: '1px solid #cbd5e1',
                borderRadius: 10,
                padding: 6,
                boxShadow: '0 12px 28px rgba(15, 23, 42, 0.16)',
                display: 'flex',
                flexDirection: 'column',
                gap: 2,
              }}
            >
              <button
                type="button"
                role="menuitem"
                data-testid="view-switch-relations"
                style={MENU_ITEM_STYLE}
                onClick={() => runAndClose(() => onChangeView('relations'))}
              >
                🕸️ 已收编关系图
              </button>
              {onOpenColdCatalog && (
                <button
                  type="button"
                  role="menuitem"
                  data-testid="menu-open-cold-catalog"
                  style={MENU_ITEM_STYLE}
                  onClick={() => runAndClose(onOpenColdCatalog)}
                >
                  📚 冷底账浏览
                </button>
              )}
              {onOpenManualEnrollment && (
                <button
                  type="button"
                  role="menuitem"
                  data-testid="menu-open-manual-enroll"
                  style={MENU_ITEM_STYLE}
                  onClick={() => runAndClose(onOpenManualEnrollment)}
                >
                  🧩 双轨手动收录抽屉
                </button>
              )}
              {onSwitchToCanvas && (
                <button
                  type="button"
                  role="menuitem"
                  data-testid="center-mode-canvas-btn"
                  style={MENU_ITEM_STYLE}
                  onClick={() => runAndClose(onSwitchToCanvas)}
                >
                  🗺️ 对象画布
                </button>
              )}
              {onOpenSimulate && (
                <button
                  type="button"
                  role="menuitem"
                  data-testid="workbench-simulate-btn"
                  style={MENU_ITEM_STYLE}
                  onClick={() => runAndClose(onOpenSimulate)}
                >
                  ▶ 全局试跑仿真
                </button>
              )}
              {onOpenCommandPalette && (
                <button
                  type="button"
                  role="menuitem"
                  data-testid="map-search-trigger"
                  style={MENU_ITEM_STYLE}
                  onClick={() => runAndClose(onOpenCommandPalette)}
                >
                  ⌘K 命令与搜索
                </button>
              )}
              {onOpenSettings && (
                <button
                  type="button"
                  role="menuitem"
                  data-testid="step-bar-settings-btn"
                  style={MENU_ITEM_STYLE}
                  onClick={() => runAndClose(onOpenSettings)}
                >
                  ⚙ 项目设置
                </button>
              )}
              {onOpenRelease && (
                <button
                  type="button"
                  role="menuitem"
                  data-testid="workbench-release-btn"
                  style={{ ...MENU_ITEM_STYLE, color: '#1d4ed8', fontWeight: 600 }}
                  onClick={() => runAndClose(onOpenRelease)}
                >
                  🚀 发布能力包
                </button>
              )}
            </div>
          )}
        </div>
      </div>
    </header>
  );
};
