import React, { useState } from 'react';
import type {
  RecognitionApplyResult,
  RecognitionPreview,
  RecognitionPreviewRequest,
  TitleSource,
} from '../../../types/workbench';
import { RecognitionReportPanel } from './RecognitionReportPanel';

export interface RecognitionPreviewPanelProps {
  packDir: string;
  busy?: boolean;
  onPreview: (request: RecognitionPreviewRequest) => Promise<RecognitionPreview>;
  onApply: (previewId: string) => Promise<RecognitionApplyResult>;
  onOpenSettings?: () => void;
}

const TITLE_SOURCE_LABEL: Record<TitleSource, string> = {
  route_title: '路由标题',
  route_name: '路由名',
  router_file: '路由文件',
  directory: '目录',
  lexicon: '词典',
  heuristic: '启发式',
  ai: 'AI 精修',
  manual: '人工锁定',
};

export const RecognitionPreviewPanel: React.FC<RecognitionPreviewPanelProps> = ({
  packDir,
  busy = false,
  onPreview,
  onApply,
  onOpenSettings,
}) => {
  const [preview, setPreview] = useState<RecognitionPreview | null>(null);
  const [loading, setLoading] = useState(false);
  const [applying, setApplying] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [applyMsg, setApplyMsg] = useState<string | null>(null);

  const handleScan = async () => {
    setError(null);
    setApplyMsg(null);
    setLoading(true);
    try {
      const res = await onPreview({ packDir });
      setPreview(res);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  };

  const handleApply = async () => {
    if (!preview) return;
    setError(null);
    setApplying(true);
    try {
      const res = await onApply(preview.previewId);
      setApplyMsg(
        `已写入地图：新增 ${res.createdNodes}、更新 ${res.updatedNodes}、保护人工锁定 ${res.preservedManualNodes}（模式：${res.appliedMode}）`,
      );
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setApplying(false);
    }
  };

  return (
    <div
      className="sub-card"
      data-testid="recognition-preview-panel"
      style={{ display: 'flex', flexDirection: 'column', gap: 10 }}
    >
      <div className="inline-header" style={{ marginBottom: 0 }}>
        <div>
          <strong>业务骨架识别（入口 → 路由 → 功能页 → 接口）</strong>
          <div className="small muted">
            以代码仓库为骨架真相源，功能页为地图卡片，接口归属至卡片内部
          </div>
        </div>
        <div className="button-strip">
          {onOpenSettings && (
            <button
              type="button"
              className="btn-secondary btn-sm"
              data-testid="recognition-open-settings-btn"
              onClick={onOpenSettings}
            >
              识别规则
            </button>
          )}
          <button
            type="button"
            className="btn-primary btn-sm"
            data-testid="recognition-scan-preview-btn"
            disabled={busy || loading}
            onClick={() => void handleScan()}
          >
            {loading ? '扫描识别中…' : '扫描并预览骨架'}
          </button>
        </div>
      </div>

      {error && (
        <div className="notice-danger" role="alert" data-testid="recognition-error">
          {error}
        </div>
      )}
      {applyMsg && (
        <div className="notice-ok" data-testid="recognition-apply-msg">
          {applyMsg}
        </div>
      )}

      {preview && (
        <>
          <RecognitionReportPanel report={preview.report} />

          {preview.warnings.length > 0 && (
            <div className="notice-warn small">
              {preview.warnings.slice(0, 4).map((w, idx) => (
                <div key={idx}>⚠ {w}</div>
              ))}
            </div>
          )}

          <div
            data-testid="recognition-preview-tree"
            style={{
              maxHeight: 280,
              overflowY: 'auto',
              display: 'flex',
              flexDirection: 'column',
              gap: 8,
            }}
          >
            {preview.domains.map((dom) => (
              <div key={dom.key} className="sub-card" style={{ padding: 8 }}>
                <div className="inline-header" style={{ marginBottom: 4 }}>
                  <strong>🗂️ {dom.title}</strong>
                  <span className="pill">{TITLE_SOURCE_LABEL[dom.titleSource] ?? dom.titleSource}</span>
                </div>
                {dom.modules.map((mod) => (
                  <div key={mod.key} style={{ marginLeft: 10, marginTop: 4 }}>
                    <div className="small" style={{ fontWeight: 600 }}>
                      📦 {mod.title}（{mod.features.length} 个功能页）
                    </div>
                    <div style={{ display: 'flex', flexDirection: 'column', gap: 3, marginTop: 4 }}>
                      {mod.features.map((feat) => (
                        <div
                          key={feat.key}
                          style={{
                            display: 'flex',
                            justifyContent: 'space-between',
                            fontSize: 12,
                            padding: '2px 6px',
                            borderRadius: 6,
                            background: 'rgba(148,163,184,0.08)',
                          }}
                        >
                          <span>
                            {feat.title}{' '}
                            <span className="muted mono">{feat.routePath}</span>
                          </span>
                          <span className="muted">
                            ⚡{feat.ownedOperationCount} 接口
                            {feat.subPages.length > 0 ? ` · ${feat.subPages.length} 子页` : ''}
                            {feat.knowledgeCount > 0 ? ` · 📄${feat.knowledgeCount}` : ''}
                          </span>
                        </div>
                      ))}
                    </div>
                  </div>
                ))}
              </div>
            ))}

            {preview.unassignedOperations.length > 0 && (
              <div className="sub-card" style={{ padding: 8 }}>
                <div className="small" style={{ fontWeight: 600 }}>
                  ⚠️ 未归属接口（{preview.unassignedOperations.length}）
                </div>
                <div className="small muted mono" style={{ marginTop: 4 }}>
                  {preview.unassignedOperations
                    .slice(0, 6)
                    .map((op) => `${op.method} ${op.path}`)
                    .join(' · ')}
                </div>
              </div>
            )}
          </div>

          <div className="button-strip" style={{ justifyContent: 'flex-end' }}>
            <button
              type="button"
              className="btn-primary"
              data-testid="recognition-apply-btn"
              disabled={busy || applying}
              onClick={() => void handleApply()}
            >
              {applying
                ? '写入地图中…'
                : preview.isExistingMap
                  ? '增量合并到地图（保留人工锁定）'
                  : '确认生成地图'}
            </button>
          </div>
        </>
      )}
    </div>
  );
};
