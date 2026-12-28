import React, { useEffect, useMemo, useState } from 'react';
import type {
  ApplyPlanResult,
  IngestionProgressEvent,
  LocalPathInspection,
  MapPlanPreview,
  MapPlanRequest,
  McpProbeInput,
  McpProbeResult,
  RecognitionApplyResult,
  RecognitionPreview,
  RecognitionPreviewRequest,
  SourceKind,
  SourceRecord,
  SourceRole,
  SourcesDrawerTab,
} from '../../types/workbench';
import { isRemoteLocator } from './sources/sourceCommandUtils';
import { LocalSourcesTab } from './sources/LocalSourcesTab';
import { RemoteSourcesTab } from './sources/RemoteSourcesTab';
import { McpConfigTab } from './sources/McpConfigTab';
import { AiMapGeneratorPanel } from './sources/AiMapGeneratorPanel';
import { RecognitionPreviewPanel } from './sources/RecognitionPreviewPanel';

export interface SourcesDrawerProps {
  open: boolean;
  packDir?: string;
  initialTab?: SourcesDrawerTab;
  sources: SourceRecord[];
  activeJobs: Record<string, IngestionProgressEvent>;
  hubUrl?: string;
  accessToken?: string;
  busy?: boolean;
  onClose: () => void;
  onAddSource: (input: {
    kind: SourceKind;
    name: string;
    locator: string;
    options?: Record<string, unknown>;
  }) => Promise<void> | void;
  onRemoveSource?: (sourceId: string) => Promise<void> | void;
  onSetSourceRole?: (sourceId: string, role: SourceRole) => Promise<void> | void;
  onPickLocalPaths?: (mode: 'folder' | 'files') => Promise<string[]>;
  onInspectLocalPaths?: (paths: string[]) => Promise<LocalPathInspection[]>;
  onProbeMcp?: (input: McpProbeInput) => Promise<McpProbeResult>;
  onControlJob: (jobId: string, action: 'pause' | 'resume' | 'cancel') => Promise<void> | void;
  onGenerateMap: (
    mode: 'initialize' | 'incremental_diff',
    aiMode: 'deterministic_only' | 'ai_assisted',
  ) => Promise<void> | void;
  onPlanMapWithAi?: (request: MapPlanRequest) => Promise<MapPlanPreview>;
  onApplyPlanPreview?: (preview: MapPlanPreview) => Promise<ApplyPlanResult>;
  onPreviewRecognition?: (request: RecognitionPreviewRequest) => Promise<RecognitionPreview>;
  onApplyRecognition?: (previewId: string) => Promise<RecognitionApplyResult>;
  onOpenRecognitionSettings?: () => void;
}

export const SourcesDrawer: React.FC<SourcesDrawerProps> = ({
  open,
  packDir = '',
  initialTab = 'local',
  sources,
  activeJobs,
  hubUrl,
  accessToken,
  busy = false,
  onClose,
  onAddSource,
  onRemoveSource,
  onSetSourceRole,
  onPickLocalPaths,
  onInspectLocalPaths,
  onProbeMcp,
  onControlJob,
  onGenerateMap,
  onPlanMapWithAi,
  onApplyPlanPreview,
  onPreviewRecognition,
  onApplyRecognition,
  onOpenRecognitionSettings,
}) => {
  const [activeTab, setActiveTab] = useState<SourcesDrawerTab>(initialTab);
  const [aiMode, setAiMode] = useState<'deterministic_only' | 'ai_assisted'>('deterministic_only');

  useEffect(() => {
    if (open) setActiveTab(initialTab);
  }, [open, initialTab]);

  const localSources = useMemo(
    () => sources.filter((s) => s.kind !== 'mcp_dev' && !isRemoteLocator(s.locator)),
    [sources],
  );
  const remoteSources = useMemo(
    () => sources.filter((s) => s.kind !== 'mcp_dev' && isRemoteLocator(s.locator)),
    [sources],
  );
  const mcpSources = useMemo(() => sources.filter((s) => s.kind === 'mcp_dev'), [sources]);

  if (!open) return null;

  return (
    <div
      className="ai-drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="资料源与 MCP 服务配置"
      data-testid="sources-drawer"
      onClick={onClose}
    >
      <div
        className="ai-drawer"
        style={{
          width: 'min(720px, 96vw)',
          display: 'flex',
          flexDirection: 'column',
          gap: 12,
          height: '100vh',
          overflow: 'hidden',
        }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="card-header-row" style={{ marginBottom: 0 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 18 }}>资料源与 MCP 服务接入</h2>
            <div className="small muted">
              支持本地文件夹拖放自动识别、远程地址拉取、与独立 MCP 服务探测配置
            </div>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            关闭
          </button>
        </div>

        <div
          role="tablist"
          aria-label="资料接入模式"
          className="button-strip"
          style={{ borderBottom: '1px solid var(--border)', paddingBottom: 10 }}
        >
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'local'}
            data-testid="sources-tab-local"
            className={activeTab === 'local' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => setActiveTab('local')}
          >
            📁 本地资源 ({localSources.length})
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'remote'}
            data-testid="sources-tab-remote"
            className={activeTab === 'remote' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => setActiveTab('remote')}
          >
            🌐 远程资源 ({remoteSources.length})
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'mcp'}
            data-testid="sources-tab-mcp"
            className={activeTab === 'mcp' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => setActiveTab('mcp')}
          >
            🔌 MCP 配置 ({mcpSources.length})
          </button>
          {onPlanMapWithAi && onApplyPlanPreview && (
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === 'ai_plan'}
              data-testid="sources-tab-ai-plan"
              className={activeTab === 'ai_plan' ? 'btn-sm' : 'btn-secondary btn-sm'}
              onClick={() => setActiveTab('ai_plan')}
            >
              ✨ AI 意图建图
            </button>
          )}
        </div>

        <div
          style={{
            flex: 1,
            overflowY: 'auto',
            display: 'flex',
            flexDirection: 'column',
            gap: 12,
            paddingRight: 2,
          }}
        >
          {activeTab === 'local' && (
            <LocalSourcesTab
              active={open && activeTab === 'local'}
              sources={localSources}
              activeJobs={activeJobs}
              busy={busy}
              onAddSource={onAddSource}
              onRemoveSource={onRemoveSource}
              onPickLocalPaths={onPickLocalPaths}
              onInspectLocalPaths={onInspectLocalPaths}
              onControlJob={onControlJob}
            />
          )}

          {activeTab === 'remote' && (
            <RemoteSourcesTab
              sources={remoteSources}
              activeJobs={activeJobs}
              busy={busy}
              onAddSource={onAddSource}
              onRemoveSource={onRemoveSource}
              onControlJob={onControlJob}
            />
          )}

          {activeTab === 'mcp' && (
            <McpConfigTab
              sources={mcpSources}
              activeJobs={activeJobs}
              busy={busy}
              onAddSource={onAddSource}
              onRemoveSource={onRemoveSource}
              onSetSourceRole={onSetSourceRole}
              onProbeMcp={onProbeMcp}
              onControlJob={onControlJob}
            />
          )}

          {activeTab === 'ai_plan' && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              {onPreviewRecognition && onApplyRecognition && (
                <RecognitionPreviewPanel
                  packDir={packDir}
                  busy={busy}
                  onPreview={onPreviewRecognition}
                  onApply={onApplyRecognition}
                  onOpenSettings={onOpenRecognitionSettings}
                />
              )}
              {onPlanMapWithAi && onApplyPlanPreview && (
                <AiMapGeneratorPanel
                  packDir={packDir}
                  sources={sources}
                  hubUrl={hubUrl}
                  accessToken={accessToken}
                  busy={busy}
                  onPlanMapWithAi={onPlanMapWithAi}
                  onApplyPlanPreview={onApplyPlanPreview}
                />
              )}
            </div>
          )}
        </div>

        {activeTab !== 'ai_plan' && (
        <footer
          className="sub-card"
          data-testid="sources-generate-footer"
          style={{
            marginTop: 'auto',
            display: 'flex',
            flexDirection: 'column',
            gap: 8,
            borderColor: '#3b82f6',
          }}
        >
          <div className="inline-header" style={{ marginBottom: 0 }}>
            <strong className="small">地图初始化与三方增量更新（已接入 {sources.length} 个资料源）</strong>
            <select
              aria-label="建图模式"
              data-testid="map-generate-ai-mode"
              value={aiMode}
              onChange={(e) => setAiMode(e.target.value as 'deterministic_only' | 'ai_assisted')}
              style={{ width: 'auto' }}
            >
              <option value="deterministic_only">纯确定性离线建图（零 LLM）</option>
              <option value="ai_assisted">确定性分桶 + 智能归并（防幻觉外键校验）</option>
            </select>
          </div>
          <div className="button-strip">
            {onPlanMapWithAi && onApplyPlanPreview && (
              <button
                type="button"
                data-testid="open-ai-intent-plan-btn"
                disabled={busy || sources.length === 0}
                onClick={() => setActiveTab('ai_plan')}
              >
                ✨ 输入意图 · AI 智能建图
              </button>
            )}
            <button
              type="button"
              className={onPlanMapWithAi ? 'btn-secondary' : undefined}
              data-testid="trigger-initialize-map-btn"
              disabled={busy || sources.length === 0}
              onClick={() => void onGenerateMap('initialize', aiMode)}
            >
              {busy ? '生成中…' : '生成初始地图'}
            </button>
            <button
              type="button"
              className="btn-secondary"
              data-testid="trigger-incremental-diff-btn"
              disabled={busy || sources.length === 0}
              onClick={() => void onGenerateMap('incremental_diff', aiMode)}
            >
              {busy ? '比对中…' : '⚡ 增量比对并生成变更提案'}
            </button>
          </div>
        </footer>
        )}
      </div>
    </div>
  );
};
