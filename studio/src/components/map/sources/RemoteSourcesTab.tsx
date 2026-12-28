import React, { useState } from 'react';
import type {
  IngestionProgressEvent,
  SourceKind,
  SourceRecord,
} from '../../../types/workbench';
import { deriveNameFromUrl } from './sourceCommandUtils';
import { SourceRecordCard } from './SourceRecordCard';

export interface RemoteSourcesTabProps {
  sources: SourceRecord[];
  activeJobs: Record<string, IngestionProgressEvent>;
  busy?: boolean;
  onAddSource: (input: {
    kind: SourceKind;
    name: string;
    locator: string;
    options?: Record<string, unknown>;
  }) => Promise<void> | void;
  onRemoveSource?: (sourceId: string) => Promise<void> | void;
  onControlJob: (jobId: string, action: 'pause' | 'resume' | 'cancel') => Promise<void> | void;
}

export const RemoteSourcesTab: React.FC<RemoteSourcesTabProps> = ({
  sources,
  activeJobs,
  busy = false,
  onAddSource,
  onRemoveSource,
  onControlJob,
}) => {
  const [remoteKind, setRemoteKind] = useState<'openapi' | 'doc_file' | 'code_repo'>('openapi');
  const [remoteUrl, setRemoteUrl] = useState('');
  const [remoteName, setRemoteName] = useState('');
  const [remoteAuthMode, setRemoteAuthMode] = useState<'none' | 'bearer' | 'header'>('none');
  const [remoteBearer, setRemoteBearer] = useState('');
  const [remoteHeaderKey, setRemoteHeaderKey] = useState('X-API-Key');
  const [remoteHeaderVal, setRemoteHeaderVal] = useState('');
  const [remoteError, setRemoteError] = useState<string | null>(null);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const url = remoteUrl.trim();
    if (!url || !/^(https?:\/\/|git@|ssh:\/\/)/i.test(url)) {
      setRemoteError('请填写合法的远程地址（http://、https:// 或 git@）');
      return;
    }
    setRemoteError(null);
    const options: Record<string, unknown> = {};
    if (remoteAuthMode === 'bearer' && remoteBearer.trim()) {
      options.bearerToken = remoteBearer.trim();
    } else if (remoteAuthMode === 'header' && remoteHeaderKey.trim()) {
      options.headers = { [remoteHeaderKey.trim()]: remoteHeaderVal.trim() };
    }

    await onAddSource({
      kind: remoteKind,
      name: remoteName.trim() || deriveNameFromUrl(url),
      locator: url,
      options: Object.keys(options).length > 0 ? options : undefined,
    });
    setRemoteUrl('');
    setRemoteName('');
    setRemoteBearer('');
    setRemoteHeaderVal('');
  };

  return (
    <div data-testid="sources-panel-remote" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <form
        className="sub-card"
        data-testid="remote-source-form"
        onSubmit={(e) => void handleSubmit(e)}
        style={{ display: 'flex', flexDirection: 'column', gap: 10 }}
      >
        <strong>添加远程资源地址</strong>
        <div className="form-grid-2">
          <label>
            <span>远程资源类型</span>
            <select
              data-testid="remote-kind-select"
              value={remoteKind}
              onChange={(e) => setRemoteKind(e.target.value as 'openapi' | 'doc_file' | 'code_repo')}
            >
              <option value="openapi">远程 OpenAPI / Swagger JSON/YAML</option>
              <option value="doc_file">远程业务文档 URL (Markdown / 文本)</option>
              <option value="code_repo">远程 Git 仓库 (浅克隆扫描)</option>
            </select>
          </label>
          <label>
            <span>显示名称（留空自动推导）</span>
            <input
              type="text"
              data-testid="remote-name-input"
              placeholder="例如：商城订单 Swagger"
              value={remoteName}
              onChange={(e) => setRemoteName(e.target.value)}
            />
          </label>
        </div>

        <label>
          <span>远程地址 (URL) *</span>
          <input
            type="text"
            className="mono"
            data-testid="remote-url-input"
            placeholder={
              remoteKind === 'code_repo'
                ? 'https://git.corp.internal/mall/order-service.git'
                : 'https://api-docs.corp.internal/openapi.json'
            }
            value={remoteUrl}
            onChange={(e) => setRemoteUrl(e.target.value)}
          />
        </label>

        <details className="bound-box" data-testid="remote-auth-details">
          <summary className="small muted" style={{ cursor: 'pointer' }}>
            可选鉴权设置（凭证仅用于本次/本地拉取，绝不写入 Git 或 .fde/workspace.json）
          </summary>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 8 }}>
            <div className="button-strip">
              {(['none', 'bearer', 'header'] as const).map((mode) => (
                <button
                  key={mode}
                  type="button"
                  data-testid={`remote-auth-mode-${mode}`}
                  className={remoteAuthMode === mode ? 'btn-sm' : 'btn-secondary btn-sm'}
                  onClick={() => setRemoteAuthMode(mode)}
                >
                  {mode === 'none' ? '无鉴权' : mode === 'bearer' ? 'Bearer Token' : '自定义 Header'}
                </button>
              ))}
            </div>
            {remoteAuthMode === 'bearer' && (
              <input
                type="password"
                data-testid="remote-bearer-input"
                placeholder="输入 Bearer Token（不会落盘进 Git）"
                value={remoteBearer}
                onChange={(e) => setRemoteBearer(e.target.value)}
              />
            )}
            {remoteAuthMode === 'header' && (
              <div className="form-grid-2">
                <input
                  type="text"
                  className="mono"
                  data-testid="remote-header-key-input"
                  placeholder="Header 名称"
                  value={remoteHeaderKey}
                  onChange={(e) => setRemoteHeaderKey(e.target.value)}
                />
                <input
                  type="password"
                  data-testid="remote-header-val-input"
                  placeholder="Header 值"
                  value={remoteHeaderVal}
                  onChange={(e) => setRemoteHeaderVal(e.target.value)}
                />
              </div>
            )}
          </div>
        </details>

        {remoteError && (
          <div className="inline-error" role="alert">
            {remoteError}
          </div>
        )}

        <div className="button-strip">
          <button type="submit" data-testid="remote-add-btn" disabled={busy}>
            拉取远程资源并抽取事实
          </button>
        </div>
      </form>

      <section style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <strong>已配置远程资源（{sources.length}）</strong>
        {sources.length === 0 ? (
          <div className="small muted">尚未添加远程 OpenAPI、文档地址或远程 Git 仓库。</div>
        ) : (
          sources.map((src) => (
            <SourceRecordCard
              key={src.sourceId}
              source={src}
              job={src.activeJobId ? activeJobs[src.activeJobId] : undefined}
              busy={busy}
              allowRefresh
              onRefresh={(input) => void onAddSource(input)}
              onRemove={onRemoveSource ? (id) => void onRemoveSource(id) : undefined}
              onControlJob={(jobId, act) => void onControlJob(jobId, act)}
            />
          ))
        )}
      </section>
    </div>
  );
};
