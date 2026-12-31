import { useMemo, useState, type FormEvent } from 'react';
import type { BizPackProjectSummary, CreateProjectLocalEnvInput } from '../bizPackStudioTypes';
import { IconBook, IconMoon, IconRefresh, IconSun, IconUser } from './StudioIcons';

export interface BizPackProjectsViewProps {
  projects: BizPackProjectSummary[];
  onOpenProject: (packDir: string) => void;
  onCreateProject: (name: string, packDir: string, localEnv: CreateProjectLocalEnvInput) => Promise<void> | void;
  onDeleteProject?: (packDir: string) => Promise<void> | void;
  onRescanProject?: (packDir: string) => Promise<void> | void;
  onOpenKnowledge?: () => void;
  onOpenAuth?: () => void;
  authLabel?: string;
  theme?: 'light' | 'dark';
  onToggleTheme?: () => void;
  openError?: string | null;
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
          <button type="button" className="btn-ghost btn-sm" onClick={onClose}>关闭</button>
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
  onRescan?: (packDir: string) => void;
}

function ProjectCard({ project, onOpen, onDelete, onRescan }: ProjectCardProps) {
  const ratio = project.totalScopeCount > 0 ? Math.round((project.inScopeCount / project.totalScopeCount) * 100) : 0;
  const healthTone = project.unresolvedConflicts > 0 ? 'danger' : project.driftedCount > 0 ? 'warn' : 'ok';

  return (
    <article className="bp-project-card" data-testid={`bizpack-project-card-${project.id}`}>
      <div className="bp-project-card-head">
        <div>
          <div className="bp-status-row">
            <span className={`bp-status-dot ${healthTone}`} aria-hidden="true" />
            <h3>{project.name}</h3>
          </div>
          <div className="bp-project-meta mono">{project.packDir}</div>
        </div>
        <span className="bp-version-tag">线上版本 v{project.currentProdVersion || '未发布'}</span>
      </div>

      <div className="bp-metric-row">
        <div className="inline-header" style={{ marginBottom: 0 }}>
          <span className="small muted">菜单覆盖 · <strong style={{ color: 'var(--text)' }}>已接入 {project.inScopeCount}/{project.totalScopeCount}</strong></span>
          <span className="small muted mono">{ratio}% · 草稿 v{project.version}</span>
        </div>
        <div className="bp-progress-track">
          <div className="bp-progress-fill" style={{ width: `${ratio}%` }} />
        </div>
      </div>

      <div className="bp-status-row small">
        {project.unresolvedConflicts > 0 && (
          <span className="bp-status-row" style={{ color: 'var(--danger)' }}>
            <span className="bp-status-dot danger" aria-hidden="true" />
            待决冲突 {project.unresolvedConflicts}
          </span>
        )}
        {project.driftedCount > 0 && (
          <span className="bp-status-row" style={{ color: 'var(--warn)' }}>
            <span className="bp-status-dot warn" aria-hidden="true" />
            源码失效/漂移 {project.driftedCount}
          </span>
        )}
        {project.unresolvedConflicts === 0 && project.driftedCount === 0 && (
          <span className="bp-status-row muted">
            <span className="bp-status-dot ok" aria-hidden="true" />
            蓝图就绪 · {project.id}
          </span>
        )}
      </div>

      <div className="bp-project-card-foot">
        <div className="button-strip">
          {onRescan && (
            <button type="button" className="btn-ghost btn-sm" onClick={() => onRescan(project.packDir)}>
              <IconRefresh size={13} />
              <span>重扫源码</span>
            </button>
          )}
          {onDelete && (
            <button type="button" className="btn-ghost btn-sm" onClick={() => onDelete(project.packDir)}>
              移除
            </button>
          )}
        </div>
        <button type="button" className="btn-sm" onClick={() => onOpen(project.packDir)}>进入工作台</button>
      </div>
    </article>
  );
}

export function BizPackProjectsView({
  projects, onOpenProject, onCreateProject, onDeleteProject, onRescanProject,
  onOpenKnowledge, onOpenAuth, authLabel, theme = 'light', onToggleTheme, openError, busy,
}: BizPackProjectsViewProps) {
  const [showCreate, setShowCreate] = useState(false);
  const [query, setQuery] = useState('');

  const filteredProjects = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return projects;
    return projects.filter(
      (p) => p.name.toLowerCase().includes(q) || p.id.toLowerCase().includes(q) || p.packDir.toLowerCase().includes(q),
    );
  }, [projects, query]);

  return (
    <section className="bp-projects-page" aria-label="FDE Pack 项目首页">
      <header className="bp-projects-hero">
        <div className="bp-topbar-left">
          <img src={`${import.meta.env.BASE_URL}icon.svg`} alt="FDE Studio" width={28} height={28} style={{ borderRadius: 7 }} />
          <div>
            <h1 style={{ margin: 0, fontSize: 18, lineHeight: 1.2 }}>FDE Studio</h1>
            <p className="muted small" style={{ margin: '2px 0 0' }}>
              管理客户业务包的菜单迁移覆盖率、代码-文档冲突与多环境发布
            </p>
          </div>
        </div>
        <div className="bp-topbar-right">
          {onOpenKnowledge && (
            <button type="button" className="btn-ghost btn-sm" onClick={onOpenKnowledge}>
              <IconBook size={14} />
              <span>公司知识库</span>
            </button>
          )}
          {onOpenAuth && (
            <button type="button" className="btn-ghost btn-sm" onClick={onOpenAuth}>
              <IconUser size={14} />
              <span>{authLabel || '登录 Hub'}</span>
            </button>
          )}
          {onToggleTheme && (
            <button
              type="button"
              className="bp-theme-toggle bp-icon-btn"
              onClick={onToggleTheme}
              aria-label={theme === 'dark' ? '切换浅色主题' : '切换深色主题'}
              title={theme === 'dark' ? '切换浅色主题' : '切换深色主题'}
            >
              {theme === 'dark' ? <IconSun size={15} /> : <IconMoon size={15} />}
            </button>
          )}
          <button type="button" className="btn-sm" onClick={() => setShowCreate(true)}>+ 新建项目</button>
        </div>
      </header>

      {openError && <div className="inline-error" role="alert">打开工作台失败：{openError}</div>}

      {projects.length > 0 && (
        <div className="bp-projects-toolbar">
          <input
            type="search"
            className="bp-search-input"
            aria-label="搜索项目"
            placeholder="搜索项目名称、包 ID 或源码路径..."
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <span className="muted small">共 {filteredProjects.length} / {projects.length} 个项目</span>
        </div>
      )}

      {projects.length === 0 ? (
        <div className="bp-empty-state">
          <img src={`${import.meta.env.BASE_URL}icon.svg`} alt="" width={36} height={36} style={{ opacity: 0.75, borderRadius: 8 }} />
          <h3>当前暂无 FDE Pack 项目</h3>
          <p className="muted small">点击右上角「+ 新建项目」初始化 6 层包源码骨架并配置本地调试环境。</p>
          <button type="button" className="btn-secondary btn-sm" onClick={() => setShowCreate(true)}>初始化第一个项目</button>
        </div>
      ) : filteredProjects.length === 0 ? (
        <div className="bp-empty-state">
          <p className="muted small">未找到匹配「{query}」的项目。</p>
          <button type="button" className="btn-secondary btn-sm" onClick={() => setQuery('')}>清除筛选</button>
        </div>
      ) : (
        <div className="bp-projects-grid">
          {filteredProjects.map((p) => (
            <ProjectCard
              key={p.packDir}
              project={p}
              onOpen={onOpenProject}
              onDelete={onDeleteProject ? (dir) => void onDeleteProject(dir) : undefined}
              onRescan={onRescanProject ? (dir) => void onRescanProject(dir) : undefined}
            />
          ))}
        </div>
      )}

      {showCreate && (
        <CreateProjectModal onClose={() => setShowCreate(false)} onSubmit={onCreateProject} busy={busy} />
      )}
    </section>
  );
}
