import React, { useMemo, useState } from 'react';
import type {
  CreateProjectInput,
  ImportArchiveInput,
  ProjectCardSummary,
  TenantProfile,
} from '../../types/workbench';
import { CreateProjectModal } from './CreateProjectModal';
import { ProjectCard } from './ProjectCard';

export type ProjectStatusFilter = 'all' | 'draft' | 'released' | 'has_proposals';

export interface ProjectGridPageProps {
  tenant: TenantProfile;
  projects: ProjectCardSummary[];
  isOffline?: boolean;
  loading?: boolean;
  errorMessage?: string | null;
  onCreateProject: (input: CreateProjectInput) => Promise<void> | void;
  onOpenProject: (project: ProjectCardSummary) => void;
  onImportArchive: (input: ImportArchiveInput) => Promise<void> | void;
  onRenameProject: (projectId: string, newName: string) => Promise<void> | void;
  onRemoveProject: (projectId: string) => Promise<void> | void;
  onOpenProjectHistory?: (project: ProjectCardSummary) => void;
  onOpenAuth?: () => void;
}

export const ProjectGridPage: React.FC<ProjectGridPageProps> = ({
  tenant,
  projects,
  isOffline = false,
  loading = false,
  errorMessage = null,
  onCreateProject,
  onOpenProject,
  onImportArchive,
  onRenameProject,
  onRemoveProject,
  onOpenProjectHistory,
  onOpenAuth,
}) => {
  const [search, setSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState<ProjectStatusFilter>('all');
  const [createOpen, setCreateOpen] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [archivePath, setArchivePath] = useState('./dist/mall-pack-v1.0.0.fdepack.tar.gz');
  const [importMode, setImportMode] = useState<'readonly_preview' | 'fork_new'>('readonly_preview');
  const [importName, setImportName] = useState('');

  const filteredProjects = useMemo(() => {
    const q = search.trim().toLowerCase();
    return projects.filter((p) => {
      if (q) {
        const hit =
          p.name.toLowerCase().includes(q) ||
          p.namespace.toLowerCase().includes(q) ||
          p.packDir.toLowerCase().includes(q);
        if (!hit) return false;
      }
      if (statusFilter === 'draft' && p.latestReleaseVersion) return false;
      if (statusFilter === 'released' && !p.latestReleaseVersion) return false;
      if (statusFilter === 'has_proposals' && p.pendingProposalCount <= 0) return false;
      return true;
    });
  }, [projects, search, statusFilter]);

  const handleImportSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!archivePath.trim()) return;
    await onImportArchive({
      tenantId: tenant.tenantId,
      archivePath: archivePath.trim(),
      mode: importMode,
      newName: importMode === 'fork_new' && importName.trim() ? importName.trim() : undefined,
    });
    setImportOpen(false);
  };

  return (
    <div data-testid="project-grid-page" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="card-header-row" style={{ marginBottom: 0 }}>
        <div>
          <h1 style={{ margin: 0, fontSize: 22 }}>项目管理 · {tenant.tenantName}</h1>
          <div className="small muted">
            以业务项目为单位管理能力地图与能力包交付（当前共 {projects.length} 个项目）
          </div>
        </div>

        <div className="button-strip">
          <input
            type="text"
            aria-label="搜索项目"
            data-testid="project-search-input"
            placeholder="搜索项目名 / 命名空间..."
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            style={{ width: 220 }}
          />
          <select
            aria-label="按状态筛选项目"
            data-testid="project-status-filter"
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value as ProjectStatusFilter)}
            style={{ width: 150 }}
          >
            <option value="all">全部状态</option>
            <option value="draft">仅草稿</option>
            <option value="released">已发布版本</option>
            <option value="has_proposals">有待合并变更</option>
          </select>
          <button
            type="button"
            className="btn-secondary"
            data-testid="import-archive-btn"
            onClick={() => setImportOpen(true)}
          >
            导入地图包 (.fdepack.tar.gz)
          </button>
        </div>
      </div>

      {isOffline && (
        <div
          className="notice-warn"
          role="status"
          data-testid="offline-mode-banner"
          style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 12 }}
        >
          <span>
            当前处于未登录离线态：可正常创建、打开并编辑本地项目；同步公司知识库或提交企业中台审核需先登录。
          </span>
          {onOpenAuth && (
            <button type="button" className="btn-sm" onClick={onOpenAuth}>
              立即登录
            </button>
          )}
        </div>
      )}

      {errorMessage && (
        <div className="notice-danger" role="alert">
          {errorMessage}
        </div>
      )}

      <div
        data-testid="project-card-grid"
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(auto-fill, minmax(300px, 1fr))',
          gap: 16,
        }}
      >
        <button
          type="button"
          data-testid="new-project-card"
          onClick={() => setCreateOpen(true)}
          disabled={loading}
          style={{
            minHeight: 204,
            background: 'rgba(30, 41, 59, 0.45)',
            border: '2px dashed #475569',
            borderRadius: 10,
            color: 'var(--text)',
            display: 'flex',
            flexDirection: 'column',
            alignItems: 'center',
            justifyContent: 'center',
            gap: 8,
            padding: 20,
            cursor: 'pointer',
          }}
        >
          <span style={{ fontSize: 28, lineHeight: 1, color: '#60a5fa' }}>＋</span>
          <strong style={{ fontSize: 16 }}>新增项目</strong>
          <span className="small muted">从空白画布或标杆模板创建新能力地图</span>
        </button>

        {filteredProjects.map((project) => (
          <ProjectCard
            key={project.projectId}
            project={project}
            onOpenProject={onOpenProject}
            onRenameProject={onRenameProject}
            onRemoveProject={onRemoveProject}
            onOpenProjectHistory={onOpenProjectHistory}
          />
        ))}
      </div>

      <CreateProjectModal
        open={createOpen}
        tenantId={tenant.tenantId}
        tenantName={tenant.tenantName}
        onClose={() => setCreateOpen(false)}
        onCreate={async (input) => {
          await onCreateProject(input);
          setCreateOpen(false);
        }}
      />

      {importOpen && (
        <div
          className="modal-backdrop"
          role="dialog"
          aria-modal="true"
          aria-label="导入历史地图包"
          data-testid="import-archive-modal"
        >
          <div className="modal-panel" style={{ maxWidth: 520 }}>
            <div className="card-header-row" style={{ marginBottom: 0 }}>
              <h3 style={{ margin: 0 }}>导入历史地图归档包</h3>
              <button type="button" className="btn-secondary btn-sm" onClick={() => setImportOpen(false)}>
                关闭
              </button>
            </div>
            <form onSubmit={(e) => void handleImportSubmit(e)} style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              <label>
                <span>归档包路径 (.fdepack.tar.gz)</span>
                <input
                  type="text"
                  className="mono"
                  data-testid="import-archive-path-input"
                  value={archivePath}
                  onChange={(e) => setArchivePath(e.target.value)}
                />
              </label>

              <div className="button-strip">
                <button
                  type="button"
                  data-testid="import-mode-readonly-btn"
                  className={importMode === 'readonly_preview' ? 'btn-sm' : 'btn-secondary btn-sm'}
                  onClick={() => setImportMode('readonly_preview')}
                >
                  只读预览
                </button>
                <button
                  type="button"
                  data-testid="import-mode-fork-btn"
                  className={importMode === 'fork_new' ? 'btn-sm' : 'btn-secondary btn-sm'}
                  onClick={() => setImportMode('fork_new')}
                >
                  基于此版本创建新项目
                </button>
              </div>

              {importMode === 'fork_new' && (
                <label>
                  <span>新项目名称</span>
                  <input
                    type="text"
                    data-testid="import-fork-name-input"
                    placeholder="例如：商城系统 v2 分支"
                    value={importName}
                    onChange={(e) => setImportName(e.target.value)}
                  />
                </label>
              )}

              <div className="button-strip" style={{ justifyContent: 'flex-end' }}>
                <button type="button" className="btn-secondary" onClick={() => setImportOpen(false)}>
                  取消
                </button>
                <button type="submit" data-testid="import-archive-submit-btn">
                  确认导入
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
};
