import React, { useState } from 'react';
import type {
  DraftSnapshotRecord,
  ReleaseRecord,
} from '../../types/workbench';

export interface VersionHistoryDrawerProps {
  open: boolean;
  drafts: DraftSnapshotRecord[];
  releases: ReleaseRecord[];
  currentCapabilityIds: string[];
  onClose: () => void;
  onPreviewVersion: (versionOrSnapshotId: string) => Promise<void> | void;
  onForkVersion: (versionOrSnapshotId: string) => Promise<void> | void;
}

export const VersionHistoryDrawer: React.FC<VersionHistoryDrawerProps> = ({
  open,
  drafts,
  releases,
  currentCapabilityIds,
  onClose,
  onPreviewVersion,
  onForkVersion,
}) => {
  const [tab, setTab] = useState<'releases' | 'drafts'>('releases');
  const [diffTarget, setDiffTarget] = useState<ReleaseRecord | null>(null);
  const [statusNotice, setStatusNotice] = useState<string | null>(null);

  if (!open) return null;

  const currentSet = new Set(currentCapabilityIds);

  return (
    <div
      className="ai-drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="双层版本历史"
      data-testid="version-history-drawer"
      onClick={onClose}
    >
      <div
        className="ai-drawer"
        style={{ width: 'min(720px, 95vw)', display: 'flex', flexDirection: 'column', gap: 14 }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="card-header-row" style={{ marginBottom: 0 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 18 }}>🕘 双层版本历史</h2>
            <div className="small muted">
              清晰区分「正式发布版本 (SemVer)」与「本地草稿修订」，支持只读预览、差异对比与回滚 Fork
            </div>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            关闭
          </button>
        </div>

        <div className="button-strip">
          <button
            type="button"
            data-testid="history-tab-releases"
            className={tab === 'releases' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => setTab('releases')}
          >
            正式发布版本 ({releases.length})
          </button>
          <button
            type="button"
            data-testid="history-tab-drafts"
            className={tab === 'drafts' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => setTab('drafts')}
          >
            草稿修订快照 ({drafts.length})
          </button>
        </div>

        {statusNotice && (
          <div className="notice-ok" data-testid="history-action-notice">
            {statusNotice}
          </div>
        )}

        {tab === 'releases' ? (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            {releases.length === 0 ? (
              <div className="sub-card small muted">尚无正式发布记录。点亮能力后点击右上角「打包发布」生成 v1.0.0。</div>
            ) : (
              releases.map((rel) => (
                <article
                  key={rel.version}
                  className="sub-card"
                  data-testid={`history-release-${rel.version}`}
                >
                  <div className="inline-header" style={{ marginBottom: 4 }}>
                    <div className="button-strip">
                      <span className="pill pill-ok mono">v{rel.version.replace(/^v/, '')}</span>
                      <strong>{rel.releaseNotes || '正式版本发布'}</strong>
                    </div>
                    <span className="small muted mono">{rel.releasedAt}</span>
                  </div>
                  <div className="small muted">
                    包含能力（{rel.capabilityIds.length}）：
                    <span className="mono">{rel.capabilityIds.join(', ')}</span>
                  </div>
                  <div className="small muted mono" style={{ marginTop: 2 }}>
                    SHA-256: {rel.sha256} · 资料指纹: {rel.sourcesDigest}
                  </div>
                  <div className="button-strip top-gap">
                    <button
                      type="button"
                      className="btn-secondary btn-sm"
                      data-testid={`history-preview-${rel.version}`}
                      onClick={async () => {
                        await onPreviewVersion(rel.version);
                        setStatusNotice(`已开启 v${rel.version} 只读地图预览`);
                      }}
                    >
                      只读预览
                    </button>
                    <button
                      type="button"
                      className="btn-secondary btn-sm"
                      data-testid={`history-diff-${rel.version}`}
                      onClick={() => setDiffTarget(diffTarget?.version === rel.version ? null : rel)}
                    >
                      与当前草稿对比
                    </button>
                    <button
                      type="button"
                      className="btn-sm"
                      data-testid={`history-fork-${rel.version}`}
                      onClick={async () => {
                        await onForkVersion(rel.version);
                        setStatusNotice(`已基于 v${rel.version} 创建回滚草稿分支`);
                      }}
                    >
                      基于此版本回滚 Fork
                    </button>
                  </div>
                </article>
              ))
            )}

            {diffTarget && (
              <section className="sub-card" data-testid="history-diff-panel" style={{ borderColor: '#3b82f6' }}>
                <div className="inline-header">
                  <strong>差异对比：v{diffTarget.version} vs 当前草稿</strong>
                  <button
                    type="button"
                    className="btn-secondary btn-sm"
                    onClick={() => setDiffTarget(null)}
                  >
                    收起对比
                  </button>
                </div>
                <div className="small">
                  <div>
                    当前草稿新增能力：
                    <span className="mono">
                      {currentCapabilityIds
                        .filter((id) => !diffTarget.capabilityIds.includes(id))
                        .join(', ') || '无'}
                    </span>
                  </div>
                  <div>
                    仅历史版本包含能力：
                    <span className="mono">
                      {diffTarget.capabilityIds.filter((id) => !currentSet.has(id)).join(', ') || '无'}
                    </span>
                  </div>
                </div>
              </section>
            )}
          </div>
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            {drafts.length === 0 ? (
              <div className="sub-card small muted">暂无本地草稿修订快照。</div>
            ) : (
              drafts.map((snap) => (
                <article
                  key={snap.snapshotId}
                  className="sub-card"
                  data-testid={`history-draft-${snap.snapshotId}`}
                >
                  <div className="inline-header" style={{ marginBottom: 4 }}>
                    <div className="button-strip">
                      <span className="pill mono">{snap.commitHash}</span>
                      <strong>{snap.message}</strong>
                    </div>
                    <span className="small muted mono">{snap.createdAt}</span>
                  </div>
                  <div className="small muted mono">
                    变更文件：{snap.changedFiles.join(', ')}
                  </div>
                  <div className="button-strip top-gap">
                    <button
                      type="button"
                      className="btn-secondary btn-sm"
                      onClick={async () => {
                        await onForkVersion(snap.snapshotId);
                        setStatusNotice(`已基于草稿快照 ${snap.commitHash} 恢复工作区`);
                      }}
                    >
                      恢复此草稿快照
                    </button>
                  </div>
                </article>
              ))
            )}
          </div>
        )}
      </div>
    </div>
  );
};
