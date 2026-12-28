import React, { useState } from 'react';
import type { ProjectCardSummary } from '../../types/workbench';

export interface ProjectCardProps {
  project: ProjectCardSummary;
  onOpenProject: (project: ProjectCardSummary) => void;
  onRenameProject: (projectId: string, newName: string) => Promise<void> | void;
  onRemoveProject: (projectId: string) => Promise<void> | void;
  onOpenProjectHistory?: (project: ProjectCardSummary) => void;
}

export const ProjectCard: React.FC<ProjectCardProps> = ({
  project,
  onOpenProject,
  onRenameProject,
  onRemoveProject,
  onOpenProjectHistory,
}) => {
  const [isRenaming, setIsRenaming] = useState(false);
  const [renameDraft, setRenameDraft] = useState(project.name);
  const [menuOpen, setMenuOpen] = useState(false);

  const pct =
    project.totalCount > 0
      ? Math.min(100, Math.round((project.litCount / project.totalCount) * 100))
      : 0;

  return (
    <article
      className="card"
      data-testid={`project-card-${project.projectId}`}
      style={{
        display: 'flex',
        flexDirection: 'column',
        justifyContent: 'space-between',
        gap: 12,
        minHeight: 204,
        position: 'relative',
      }}
    >
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <div className="card-header-row" style={{ marginBottom: 0, alignItems: 'flex-start' }}>
          <div style={{ minWidth: 0, flex: 1 }}>
            {isRenaming ? (
              <div className="input-row">
                <input
                  type="text"
                  aria-label="重命名项目"
                  data-testid={`rename-input-${project.projectId}`}
                  value={renameDraft}
                  onChange={(e) => setRenameDraft(e.target.value)}
                />
                <button
                  type="button"
                  className="btn-sm"
                  data-testid={`rename-confirm-${project.projectId}`}
                  onClick={() => {
                    if (renameDraft.trim()) {
                      void onRenameProject(project.projectId, renameDraft.trim());
                    }
                    setIsRenaming(false);
                  }}
                >
                  保存
                </button>
              </div>
            ) : (
              <button
                type="button"
                data-testid={`open-project-${project.projectId}`}
                onClick={() => onOpenProject(project)}
                style={{
                  background: 'transparent',
                  border: 'none',
                  padding: 0,
                  textAlign: 'left',
                  color: 'var(--text)',
                  fontSize: 16,
                  fontWeight: 700,
                }}
              >
                {project.name}
              </button>
            )}
            <div className="button-strip" style={{ marginTop: 4 }}>
              <span className="pill pill-info mono">ns: {project.namespace}</span>
              {project.latestReleaseVersion ? (
                <span className="pill pill-ok mono" data-testid={`release-badge-${project.projectId}`}>
                  v{project.latestReleaseVersion.replace(/^v/, '')}
                </span>
              ) : (
                <span className="pill" data-testid={`release-badge-${project.projectId}`}>
                  草稿
                </span>
              )}
              {project.readOnly && <span className="pill pill-warn">只读预览</span>}
            </div>
          </div>

          <div style={{ position: 'relative' }}>
            <button
              type="button"
              className="btn-secondary btn-sm"
              aria-label={`项目 ${project.name} 更多操作`}
              data-testid={`project-menu-btn-${project.projectId}`}
              onClick={() => setMenuOpen((o) => !o)}
            >
              ⋯
            </button>
            {menuOpen && (
              <div
                className="card"
                data-testid={`project-menu-${project.projectId}`}
                style={{
                  position: 'absolute',
                  right: 0,
                  top: 32,
                  zIndex: 20,
                  minWidth: 132,
                  padding: 6,
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 4,
                }}
              >
                <button
                  type="button"
                  className="btn-secondary btn-sm"
                  onClick={() => {
                    setMenuOpen(false);
                    setRenameDraft(project.name);
                    setIsRenaming(true);
                  }}
                >
                  重命名
                </button>
                {onOpenProjectHistory && (
                  <button
                    type="button"
                    className="btn-secondary btn-sm"
                    onClick={() => {
                      setMenuOpen(false);
                      onOpenProjectHistory(project);
                    }}
                  >
                    版本历史
                  </button>
                )}
                <button
                  type="button"
                  className="btn-danger-ghost btn-sm"
                  data-testid={`remove-project-${project.projectId}`}
                  onClick={() => {
                    setMenuOpen(false);
                    void onRemoveProject(project.projectId);
                  }}
                >
                  移出列表
                </button>
              </div>
            )}
          </div>
        </div>

        <div className="small muted" style={{ display: 'flex', justifyContent: 'space-between', gap: 8 }}>
          <span>资料源：{project.sourceSummary || `${project.sourceCount} 个资料源`}</span>
          {project.pendingProposalCount > 0 && (
            <span className="pill pill-warn" data-testid={`proposal-badge-${project.projectId}`}>
              ⚡ {project.pendingProposalCount} 待合并
            </span>
          )}
        </div>

        <div>
          <div className="small" style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 4 }}>
            <span className="muted">点亮进度</span>
            <span className="mono" data-testid={`lighting-progress-${project.projectId}`}>
              {project.litCount} / {project.totalCount} ({pct}%)
            </span>
          </div>
          <div className="payload-gauge-track" style={{ margin: 0 }}>
            <div className="payload-gauge-fill" style={{ width: `${pct}%` }} />
          </div>
        </div>
      </div>

      <div
        className="small muted"
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          borderTop: '1px solid var(--border)',
          paddingTop: 8,
        }}
      >
        <span className="mono" title={project.packDir}>
          {project.packDir}
        </span>
        <button type="button" className="btn-sm" onClick={() => onOpenProject(project)}>
          进入地图
        </button>
      </div>
    </article>
  );
};
