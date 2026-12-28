import React, { useCallback, useEffect, useState } from 'react';
import { isTauriRuntime } from '../../../ipc/fdeCliBridge';
import type {
  IngestionProgressEvent,
  LocalPathInspection,
  SourceKind,
  SourceRecord,
} from '../../../types/workbench';
import { fallbackInspectLocalPaths } from './sourceCommandUtils';
import { SourceRecordCard } from './SourceRecordCard';

export interface LocalSourcesTabProps {
  active: boolean;
  sources: SourceRecord[];
  activeJobs: Record<string, IngestionProgressEvent>;
  busy?: boolean;
  onAddSource: (input: { kind: SourceKind; name: string; locator: string }) => Promise<void> | void;
  onRemoveSource?: (sourceId: string) => Promise<void> | void;
  onPickLocalPaths?: (mode: 'folder' | 'files') => Promise<string[]>;
  onInspectLocalPaths?: (paths: string[]) => Promise<LocalPathInspection[]>;
  onControlJob: (jobId: string, action: 'pause' | 'resume' | 'cancel') => Promise<void> | void;
}

export const LocalSourcesTab: React.FC<LocalSourcesTabProps> = ({
  active,
  sources,
  activeJobs,
  busy = false,
  onAddSource,
  onRemoveSource,
  onPickLocalPaths,
  onInspectLocalPaths,
  onControlJob,
}) => {
  const [isDragging, setIsDragging] = useState(false);
  const [localStatus, setLocalStatus] = useState<string | null>(null);
  const [manualLocalPath, setManualLocalPath] = useState('');
  const [localError, setLocalError] = useState<string | null>(null);

  const ingestLocalPaths = useCallback(
    async (paths: string[]) => {
      const cleaned = paths.map((p) => p.trim()).filter(Boolean);
      if (cleaned.length === 0) return;
      setLocalError(null);
      try {
        const inspected = onInspectLocalPaths
          ? await onInspectLocalPaths(cleaned)
          : fallbackInspectLocalPaths(cleaned);
        for (const item of inspected) {
          await onAddSource({ kind: item.detectedKind, name: item.name, locator: item.path });
        }
        setLocalStatus(`已识别并开始接入 ${inspected.length} 项本地资源`);
      } catch (err) {
        setLocalError(err instanceof Error ? err.message : String(err));
      }
    },
    [onInspectLocalPaths, onAddSource],
  );

  useEffect(() => {
    if (!active || !isTauriRuntime()) return;
    let disposed = false;
    let unlistenFn: (() => void) | null = null;

    void import('@tauri-apps/api/webview')
      .then(({ getCurrentWebview }) =>
        getCurrentWebview().onDragDropEvent((event) => {
          if (disposed) return;
          const payload = event.payload;
          if (payload.type === 'enter' || payload.type === 'over') {
            setIsDragging(true);
          } else if (payload.type === 'leave') {
            setIsDragging(false);
          } else if (payload.type === 'drop') {
            setIsDragging(false);
            if (Array.isArray(payload.paths) && payload.paths.length > 0) {
              void ingestLocalPaths(payload.paths);
            }
          }
        }),
      )
      .then((unlisten) => {
        if (disposed) unlisten();
        else unlistenFn = unlisten;
      })
      .catch(() => {});

    return () => {
      disposed = true;
      unlistenFn?.();
      setIsDragging(false);
    };
  }, [active, ingestLocalPaths]);

  const handlePickLocal = async (mode: 'folder' | 'files') => {
    setLocalError(null);
    if (!onPickLocalPaths) {
      setLocalError('当前预览环境不支持系统文件选择器，请在下方手动输入路径或拖放文件。');
      return;
    }
    try {
      const picked = await onPickLocalPaths(mode);
      if (picked.length > 0) await ingestLocalPaths(picked);
    } catch (err) {
      setLocalError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleHtml5Drop: React.DragEventHandler<HTMLDivElement> = (e) => {
    e.preventDefault();
    setIsDragging(false);
    const paths: string[] = [];
    const customPaths = e.dataTransfer?.getData('text/fde-local-paths');
    if (customPaths) {
      try {
        const parsed = JSON.parse(customPaths);
        if (Array.isArray(parsed)) {
          for (const item of parsed) {
            if (typeof item === 'string' && item.trim()) paths.push(item.trim());
          }
        }
      } catch {
        paths.push(...customPaths.split('\n').map((s) => s.trim()).filter(Boolean));
      }
    }
    if (paths.length === 0) {
      const uriList = e.dataTransfer?.getData('text/uri-list') || e.dataTransfer?.getData('text/plain');
      if (uriList) {
        for (const line of uriList.split('\n')) {
          const trimmed = line.trim();
          if (trimmed && !trimmed.startsWith('#')) paths.push(trimmed.replace(/^file:\/\//, ''));
        }
      }
    }
    if (paths.length === 0 && e.dataTransfer?.files && e.dataTransfer.files.length > 0) {
      for (const f of Array.from(e.dataTransfer.files)) {
        const fileWithPath = f as File & { path?: string };
        paths.push(fileWithPath.path || f.name);
      }
    }
    if (paths.length > 0) void ingestLocalPaths(paths);
  };

  return (
    <div data-testid="sources-panel-local" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <div
        data-testid="local-dropzone"
        data-drag-active={isDragging ? 'true' : 'false'}
        onDragOver={(e) => {
          e.preventDefault();
          setIsDragging(true);
        }}
        onDragLeave={() => setIsDragging(false)}
        onDrop={handleHtml5Drop}
        style={{
          border: `2px dashed ${isDragging ? '#38bdf8' : '#475569'}`,
          background: isDragging ? 'rgba(56, 189, 248, 0.12)' : 'rgba(15, 23, 42, 0.55)',
          borderRadius: 12,
          padding: '22px 18px',
          textAlign: 'center',
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          gap: 10,
          transition: 'all 140ms ease',
        }}
      >
        <div style={{ fontSize: 28, lineHeight: 1 }}>📂</div>
        <strong style={{ fontSize: 15 }}>将本地文件夹或文件拖放到这里</strong>
        <div className="small muted">
          自动识别代码仓库（并同时扫描内含 OpenAPI 与文档）、接口契约、Markdown/PDF 文档与原型图片
        </div>
        <div className="button-strip" style={{ justifyContent: 'center', marginTop: 4 }}>
          <button
            type="button"
            data-testid="pick-local-folder-btn"
            disabled={busy}
            onClick={() => void handlePickLocal('folder')}
          >
            📁 选择文件夹
          </button>
          <button
            type="button"
            className="btn-secondary"
            data-testid="pick-local-files-btn"
            disabled={busy}
            onClick={() => void handlePickLocal('files')}
          >
            📄 选择文件
          </button>
        </div>
      </div>

      <details className="sub-card" data-testid="manual-local-path-details">
        <summary className="small muted" style={{ cursor: 'pointer' }}>
          手动输入本地路径（备用）
        </summary>
        <form
          onSubmit={async (e) => {
            e.preventDefault();
            if (!manualLocalPath.trim()) {
              setLocalError('请输入本地文件夹或文件路径');
              return;
            }
            await ingestLocalPaths([manualLocalPath.trim()]);
            setManualLocalPath('');
          }}
          className="input-row top-gap"
        >
          <input
            type="text"
            className="mono"
            data-testid="manual-local-path-input"
            placeholder="/Users/dev/repos/order-service 或 ./specs/mall.yaml"
            value={manualLocalPath}
            onChange={(e) => setManualLocalPath(e.target.value)}
          />
          <button
            type="submit"
            className="btn-secondary btn-sm"
            data-testid="manual-local-path-submit"
            disabled={busy}
          >
            识别并接入
          </button>
        </form>
      </details>

      {localStatus && (
        <div className="notice-ok" data-testid="local-ingest-status">
          {localStatus}
        </div>
      )}
      {localError && (
        <div className="notice-danger" role="alert">
          {localError}
        </div>
      )}

      <section style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <strong>已接入本地资源（{sources.length}）</strong>
        {sources.length === 0 ? (
          <div className="small muted">拖入任意项目文件夹或点击上方按钮即可开始抽取。</div>
        ) : (
          sources.map((src) => (
            <SourceRecordCard
              key={src.sourceId}
              source={src}
              job={src.activeJobId ? activeJobs[src.activeJobId] : undefined}
              busy={busy}
              onRemove={onRemoveSource ? (id) => void onRemoveSource(id) : undefined}
              onControlJob={(jobId, act) => void onControlJob(jobId, act)}
            />
          ))
        )}
      </section>
    </div>
  );
};
