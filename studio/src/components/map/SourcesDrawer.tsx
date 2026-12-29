import React, { useEffect, useMemo, useState } from 'react';
import type {
  ApplyPlanResult,
  ImportTrafficRequest,
  ImportTrafficResponse,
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

export interface SourcesDrawerProps {
  open: boolean;
  packDir?: string;
  initialTab?: SourcesDrawerTab | 'traffic';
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
  onImportTraffic?: (req: ImportTrafficRequest) => Promise<ImportTrafficResponse>;
  onRemoveSource?: (sourceId: string) => Promise<void> | void;
  onSetSourceRole?: (sourceId: string, role: SourceRole) => Promise<void> | void;
  onPickLocalPaths?: (mode: 'folder' | 'files') => Promise<string[]>;
  onInspectLocalPaths?: (paths: string[]) => Promise<LocalPathInspection[]>;
  onProbeMcp?: (input: McpProbeInput) => Promise<McpProbeResult>;
  onControlJob: (jobId: string, action: 'pause' | 'resume' | 'cancel') => Promise<void> | void;
  // Retained as optional no-op compatibility props only; legacy 3-way map generation UI is retired (T049).
  onGenerateMap?: (mode: 'initialize' | 'incremental_diff', aiMode: 'deterministic_only' | 'ai_assisted') => Promise<void> | void;
  onPlanMapWithAi?: (request: MapPlanRequest) => Promise<MapPlanPreview>;
  onApplyPlanPreview?: (preview: MapPlanPreview) => Promise<ApplyPlanResult>;
  onPreviewRecognition?: (request: RecognitionPreviewRequest) => Promise<RecognitionPreview>;
  onApplyRecognition?: (previewId: string) => Promise<RecognitionApplyResult>;
  onOpenRecognitionSettings?: () => void;
}

type DrawerTab = 'local' | 'remote' | 'mcp' | 'traffic';

/**
 * Unified Evidence Sources & HAR/cURL Traffic Ingestion Drawer (Spec Kit 006 · T049 · FR-014).
 * All 3 legacy full-map auto-generation entries and `ai_plan` tab have been removed.
 */
export const SourcesDrawer: React.FC<SourcesDrawerProps> = ({
  open,
  packDir = '',
  initialTab = 'local',
  sources,
  activeJobs,
  busy = false,
  onClose,
  onAddSource,
  onImportTraffic,
  onRemoveSource,
  onSetSourceRole,
  onPickLocalPaths,
  onInspectLocalPaths,
  onProbeMcp,
  onControlJob,
}) => {
  const safeInitial: DrawerTab = initialTab === 'ai_plan' ? 'traffic' : (initialTab as DrawerTab);
  const [activeTab, setActiveTab] = useState<DrawerTab>(safeInitial);
  const [connectorId, setConnectorId] = useState('default-api');
  const [trafficFormat, setTrafficFormat] = useState<'har' | 'curl'>('har');
  const [rawTraffic, setRawTraffic] = useState('');
  const [trafficStatus, setTrafficStatus] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setActiveTab(initialTab === 'ai_plan' ? 'traffic' : (initialTab as DrawerTab));
    }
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

  const submitTraffic = async () => {
    if (!onImportTraffic || !rawTraffic.trim()) return;
    setTrafficStatus('正在执行白名单结构抽离（剥离所有凭证与敏感值）...');
    try {
      const res = await onImportTraffic({
        packDir,
        connectorId: connectorId.trim() || 'default-api',
        format: trafficFormat,
        rawContent: rawTraffic,
        sourceName: `${trafficFormat}-import`,
      });
      setTrafficStatus(
        `已入库 ${res.importedCount} 条底层操作（丢弃敏感头 ${res.scrubbedHeadersDropped} 个，过滤静态资源 ${res.skippedStaticAssets} 条）`,
      );
      setRawTraffic('');
    } catch (e) {
      setTrafficStatus(`导入失败: ${e instanceof Error ? e.message : String(e)}`);
    }
  };

  return (
    <div
      className="ai-drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="资料源与流量证据接入"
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
            <h2 style={{ margin: 0, fontSize: 18 }}>多源证据与底账采集</h2>
            <div className="small muted">
              采集契约文档、脱敏 HAR/cURL 流量与只读代码证据至底层操作底账（不再自动铺满空壳地图）
            </div>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            关闭
          </button>
        </div>

        <div
          role="tablist"
          aria-label="证据采集模式"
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
            本地代码/文档 ({localSources.length})
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'remote'}
            data-testid="sources-tab-remote"
            className={activeTab === 'remote' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => setActiveTab('remote')}
          >
            远程 OpenAPI ({remoteSources.length})
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'traffic'}
            data-testid="sources-tab-traffic"
            className={activeTab === 'traffic' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => setActiveTab('traffic')}
          >
            脱敏流量导入 (HAR/cURL)
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'mcp'}
            data-testid="sources-tab-mcp"
            className={activeTab === 'mcp' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => setActiveTab('mcp')}
          >
            代码图谱 MCP ({mcpSources.length})
          </button>
        </div>

        <div style={{ flex: 1, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 12 }}>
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
          {activeTab === 'traffic' && (
            <div data-testid="traffic-import-panel" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              <div className="small muted">
                白名单结构抽离：仅保留 Content-Type / Accept 与 JSON 类型骨架，任何 Cookie / Authorization / 真实敏感标量值零落盘。
              </div>
              <div style={{ display: 'flex', gap: 8 }}>
                <input
                  data-testid="traffic-connector-input"
                  value={connectorId}
                  onChange={(e) => setConnectorId(e.target.value)}
                  placeholder="连接器 ID (如 wms-api)"
                />
                <select
                  data-testid="traffic-format-select"
                  value={trafficFormat}
                  onChange={(e) => setTrafficFormat(e.target.value as 'har' | 'curl')}
                >
                  <option value="har">HAR 1.2 JSON</option>
                  <option value="curl">cURL 命令</option>
                </select>
              </div>
              <textarea
                data-testid="traffic-raw-input"
                rows={10}
                value={rawTraffic}
                onChange={(e) => setRawTraffic(e.target.value)}
                placeholder="粘贴 HAR 1.2 内容或 cURL 命令..."
                style={{ fontFamily: 'monospace', fontSize: 12, padding: 8 }}
              />
              <button
                type="button"
                className="btn-sm"
                data-testid="traffic-import-submit-btn"
                disabled={busy || !onImportTraffic || !rawTraffic.trim()}
                onClick={() => void submitTraffic()}
              >
                白名单脱敏导入底账
              </button>
              {trafficStatus && <div className="small">{trafficStatus}</div>}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
