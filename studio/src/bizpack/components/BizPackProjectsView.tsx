import { useState, type FormEvent } from 'react';
import type { BizPackProjectSummary } from '../bizPackStudioTypes';

export interface BizPackProjectsViewProps {
  projects: BizPackProjectSummary[];
  onOpenProject: (packDir: string) => void;
  onCreateProject: (name: string, packDir: string) => Promise<void> | void;
  busy?: boolean;
}

interface CreateProjectModalProps {
  onClose: () => void;
  onSubmit: (name: string, packDir: string) => Promise<void> | void;
  busy?: boolean;
}

function CreateProjectModal({ onClose, onSubmit, busy }: CreateProjectModalProps) {
  const [name, setName] = useState('');
  const [packDir, setPackDir] = useState('');
  const [error, setError] = useState('');

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    const trimmedName = name.trim();
    const trimmedDir = packDir.trim();
    if (!trimmedName || !trimmedDir) {
      setError('请填写项目名称和 Git 包源码目录');
      return;
    }
    setError('');
    try {
      await onSubmit(trimmedName, trimmedDir);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '新建项目失败');
    }
  }

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label="新建 BizPack 项目">
      <div className="modal-panel bp-modal-sm">
        <div className="card-header-row">
          <div>
            <h3>极简新建项目</h3>
            <p className="muted small">仅需项目名称与 Git 包源码目录，无需预绑客户源码或测试环境（按需引入）</p>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>关闭</button>
        </div>
        <form onSubmit={handleSubmit} className="step-panel">
          <label>
            项目名称
            <input
              type="text"
              placeholder="例如：KP 商城 · 订单管理"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </label>
          <label>
            Git 包源码目录
            <input
              type="text"
              className="mono"
              placeholder="例如：/workspace/packs/kp-order"
              value={packDir}
              onChange={(e) => setPackDir(e.target.value)}
            />
          </label>
          {error && <div className="inline-error">{error}</div>}
          <div className="button-strip">
            <button type="submit" disabled={busy}>{busy ? '创建中...' : '创建空白 BizPack v0.2 项目'}</button>
            <button type="button" className="btn-secondary" onClick={onClose}>取消</button>
          </div>
        </form>
      </div>
    </div>
  );
}

interface ProjectCardProps {
  project: BizPackProjectSummary;
  onOpen: (packDir: string) => void;
}

function ProjectCard({ project, onOpen }: ProjectCardProps) {
  const ratio = project.totalScopeCount > 0 ? Math.round((project.inScopeCount / project.totalScopeCount) * 100) : 0;

  return (
    <article className="card bp-project-card" data-testid={`bizpack-project-card-${project.id}`}>
      <div className="card-header-row">
        <div>
          <h3>{project.name}</h3>
          <div className="muted small mono">{project.packDir}</div>
        </div>
        <span className="pill pill-info">线上版本 v{project.currentProdVersion}</span>
      </div>
      <div className="bp-metric-row">
        <span className="small">
          菜单覆盖：<strong>已接入 {project.inScopeCount}/{project.totalScopeCount}</strong>（{ratio}%）
        </span>
        <div className="payload-gauge-track">
          <div className="payload-gauge-fill" style={{ width: `${ratio}%` }} />
        </div>
      </div>
      <div className="tag-list">
        <span className={`pill ${project.unresolvedConflicts > 0 ? 'pill-danger' : 'pill-ok'}`}>
          待决冲突 {project.unresolvedConflicts}
        </span>
        <span className={`pill ${project.driftedCount > 0 ? 'pill-warn' : 'pill-ok'}`}>
          源码失效/漂移 {project.driftedCount}
        </span>
        <span className="pill">草稿 v{project.version}</span>
      </div>
      <div className="card-header-row">
        <span className="muted small">包 ID: {project.id}</span>
        <button type="button" onClick={() => onOpen(project.packDir)}>进入工作台</button>
      </div>
    </article>
  );
}

export function BizPackProjectsView({ projects, onOpenProject, onCreateProject, busy }: BizPackProjectsViewProps) {
  const [showCreate, setShowCreate] = useState(false);

  return (
    <section className="step-panel bp-projects-view" aria-label="BizPack 项目首页">
      <div className="panel-header">
        <div>
          <h2>BizPack v0.2 项目工作台</h2>
          <p className="muted small">管理客户业务包的菜单迁移覆盖率、代码-文档待决冲突与源码证据漂移状态</p>
        </div>
        <button type="button" onClick={() => setShowCreate(true)}>+ 新建项目</button>
      </div>

      {projects.length === 0 ? (
        <div className="card">
          <p className="muted">当前暂无 BizPack 项目，点击右上角「+ 新建项目」立即初始化 6 层包骨架。</p>
        </div>
      ) : (
        <div className="dual-view-grid">
          {projects.map((p) => (
            <ProjectCard key={p.packDir} project={p} onOpen={onOpenProject} />
          ))}
        </div>
      )}

      {showCreate && (
        <CreateProjectModal
          onClose={() => setShowCreate(false)}
          onSubmit={onCreateProject}
          busy={busy}
        />
      )}
    </section>
  );
}
