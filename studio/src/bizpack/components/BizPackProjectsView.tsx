import { useState, type FormEvent } from 'react';
import type { BizPackProjectSummary, CreateProjectLocalEnvInput } from '../bizPackStudioTypes';

export interface BizPackProjectsViewProps {
  projects: BizPackProjectSummary[];
  onOpenProject: (packDir: string) => void;
  onCreateProject: (name: string, packDir: string, localEnv: CreateProjectLocalEnvInput) => Promise<void> | void;
  onDeleteProject?: (packDir: string) => Promise<void> | void;
  busy?: boolean;
}

interface CreateProjectModalProps {
  onClose: () => void;
  onSubmit: (name: string, packDir: string, localEnv: CreateProjectLocalEnvInput) => Promise<void> | void;
  busy?: boolean;
}

function isValidHttpUrl(raw: string): boolean {
  try {
    const u = new URL(raw);
    return u.protocol === 'http:' || u.protocol === 'https:';
  } catch {
    return false;
  }
}

function CreateProjectModal({ onClose, onSubmit, busy }: CreateProjectModalProps) {
  const [name, setName] = useState('');
  const [packDir, setPackDir] = useState('');
  const [localEnvName, setLocalEnvName] = useState('本地环境');
  const [localBaseUrl, setLocalBaseUrl] = useState('');
  const [localToken, setLocalToken] = useState('');
  const [error, setError] = useState('');

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    const trimmedName = name.trim();
    const trimmedDir = packDir.trim();
    const trimmedUrl = localBaseUrl.trim();
    if (!trimmedName || !trimmedDir) {
      setError('请填写项目名称和 Git 包源码目录');
      return;
    }
    if (!trimmedUrl || !isValidHttpUrl(trimmedUrl)) {
      setError('创建项目必须填写合法的本地环境地址（以 http:// 或 https:// 开头）');
      return;
    }
    setError('');
    try {
      await onSubmit(trimmedName, trimmedDir, {
        name: localEnvName.trim() || '本地环境',
        baseUrl: trimmedUrl,
        token: localToken.trim() || undefined,
      });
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
            <h3>新建 FDE Pack 项目</h3>
            <p className="muted small">初始化 6 层包源码骨架，并绑定必填的「本地环境」（仅存本机加密库，绝不写进包目录）</p>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>关闭</button>
        </div>
        <form onSubmit={handleSubmit} className="step-panel">
          <label>
            项目名称
            <input type="text" placeholder="例如：KP 商城 · 订单管理" value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          <label>
            Git 包源码目录
            <input type="text" className="mono" placeholder="例如：/Users/yourname/packs/kp-order" value={packDir} onChange={(e) => setPackDir(e.target.value)} />
          </label>
          <div className="sub-card step-panel">
            <div className="inline-header">
              <strong className="small">本地调试环境（必填 · 不可用于发布）</strong>
              <span className="pill pill-info">不进包</span>
            </div>
            <label>
              本地环境名称
              <input type="text" placeholder="本地环境" value={localEnvName} onChange={(e) => setLocalEnvName(e.target.value)} />
            </label>
            <label>
              本地环境 Base URL（必填）
              <input type="text" className="mono" placeholder="例如：http://127.0.0.1:18080" value={localBaseUrl} onChange={(e) => setLocalBaseUrl(e.target.value)} />
            </label>
            <label>
              本地测试令牌（选填，仅入加密钥匙串）
              <input type="password" autoComplete="off" placeholder="留空可稍后在环境管理中补充" value={localToken} onChange={(e) => setLocalToken(e.target.value)} />
            </label>
          </div>
          {error && <div className="inline-error" role="alert">{error}</div>}
          <div className="button-strip">
            <button type="submit" disabled={busy}>{busy ? '创建中...' : '创建空白 FDE Pack 项目'}</button>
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
  onDelete?: (packDir: string) => void;
}

function ProjectCard({ project, onOpen, onDelete }: ProjectCardProps) {
  const ratio = project.totalScopeCount > 0 ? Math.round((project.inScopeCount / project.totalScopeCount) * 100) : 0;

  return (
    <article className="card bp-project-card" data-testid={`bizpack-project-card-${project.id}`}>
      <div className="card-header-row">
        <div>
          <h3>{project.name}</h3>
          <div className="muted small mono">{project.packDir}</div>
        </div>
        <span className="pill pill-info">线上版本 v{project.currentProdVersion || '未发布'}</span>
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
        <div className="button-strip">
          {onDelete && (
            <button type="button" className="btn-secondary btn-sm" onClick={() => onDelete(project.packDir)}>
              移除
            </button>
          )}
          <button type="button" onClick={() => onOpen(project.packDir)}>进入工作台</button>
        </div>
      </div>
    </article>
  );
}

export function BizPackProjectsView({ projects, onOpenProject, onCreateProject, onDeleteProject, busy }: BizPackProjectsViewProps) {
  const [showCreate, setShowCreate] = useState(false);

  return (
    <section className="step-panel bp-projects-view" aria-label="FDE Pack 项目首页">
      <div className="panel-header">
        <div>
          <h2>FDE Pack 项目工作台</h2>
          <p className="muted small">管理客户业务包的菜单迁移覆盖率、代码-文档待决冲突与多环境接入状态</p>
        </div>
        <button type="button" onClick={() => setShowCreate(true)}>+ 新建项目</button>
      </div>

      {projects.length === 0 ? (
        <div className="card">
          <p className="muted">当前暂无 FDE Pack 项目，点击右上角「+ 新建项目」初始化项目并配置本地环境。</p>
        </div>
      ) : (
        <div className="dual-view-grid">
          {projects.map((p) => (
            <ProjectCard
              key={p.packDir}
              project={p}
              onOpen={onOpenProject}
              onDelete={onDeleteProject ? (dir) => void onDeleteProject(dir) : undefined}
            />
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
