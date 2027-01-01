import { useMemo, useState, type CSSProperties } from 'react';
import type { FlowLangFileEntry, FlowLangFileKind } from '../flowLangTypes';

export interface FlowLangFileTreeProps {
  apis: FlowLangFileEntry[];
  fns: FlowLangFileEntry[];
  flows: FlowLangFileEntry[];
  activeModulePath?: string;
  activeFlowPath?: string;
  dirtyPaths: Record<string, boolean>;
  onSelectFile: (kind: FlowLangFileKind, path: string) => void;
  onCreateFile: (kind: FlowLangFileKind, rawPath: string) => string | null;
}

interface FolderNode {
  name: string;
  fullPath: string;
  folders: FolderNode[];
  files: Array<{ name: string; path: string }>;
}

const ROOTS: Array<{ kind: FlowLangFileKind; dir: string; label: string; hint: string }> = [
  { kind: 'api', dir: 'apis', label: 'apis/', hint: '接口契约 .api' },
  { kind: 'fn', dir: 'fns', label: 'fns/', hint: '共享纯函数 .fn' },
  { kind: 'flow', dir: 'flows', label: 'flows/', hint: '声明式编排 .flow' },
];

const TREE_ROW_BASE: CSSProperties = {
  width: '100%', textAlign: 'left', fontSize: 12, border: 'none',
  display: 'flex', alignItems: 'center', gap: 4, cursor: 'pointer',
};

function buildFolderTree(rootDir: string, entries: FlowLangFileEntry[]): FolderNode {
  const root: FolderNode = { name: rootDir, fullPath: rootDir, folders: [], files: [] };
  for (const entry of entries) {
    const clean = entry.path.replace(/\\/g, '/').replace(/^\.\//, '');
    const rel = clean.startsWith(`${rootDir}/`) ? clean.slice(rootDir.length + 1) : clean;
    const segs = rel.split('/').filter(Boolean);
    if (segs.length === 0) continue;
    let cur = root;
    for (let i = 0; i < segs.length - 1; i += 1) {
      const seg = segs[i];
      let child = cur.folders.find((f) => f.name === seg);
      if (!child) {
        child = { name: seg, fullPath: `${cur.fullPath}/${seg}`, folders: [], files: [] };
        cur.folders.push(child);
      }
      cur = child;
    }
    cur.files.push({ name: segs[segs.length - 1], path: entry.path });
  }
  const sortRecursive = (node: FolderNode) => {
    node.folders.sort((a, b) => a.name.localeCompare(b.name));
    node.files.sort((a, b) => a.name.localeCompare(b.name));
    node.folders.forEach(sortRecursive);
  };
  sortRecursive(root);
  return root;
}

export function FlowLangFileTree({
  apis, fns, flows, activeModulePath, activeFlowPath, dirtyPaths, onSelectFile, onCreateFile,
}: FlowLangFileTreeProps) {
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  const [creating, setCreating] = useState(false);
  const [newKind, setNewKind] = useState<FlowLangFileKind>('fn');
  const [newPath, setNewPath] = useState('');
  const [createError, setCreateError] = useState('');

  const trees = useMemo(
    () => ({ api: buildFolderTree('apis', apis), fn: buildFolderTree('fns', fns), flow: buildFolderTree('flows', flows) }),
    [apis, fns, flows],
  );

  const toggleDir = (dirKey: string) => setCollapsed((prev) => ({ ...prev, [dirKey]: !prev[dirKey] }));

  function submitCreate() {
    const err = onCreateFile(newKind, newPath);
    if (err) {
      setCreateError(err);
      return;
    }
    setCreateError('');
    setNewPath('');
    setCreating(false);
  }

  function renderBranch(kind: FlowLangFileKind, node: FolderNode, depth: number) {
    return (
      <>
        {node.folders.map((sub) => {
          const isCollapsed = Boolean(collapsed[sub.fullPath]);
          return (
            <div key={sub.fullPath} data-testid={`flowlang-folder-${sub.fullPath}`}>
              <button
                type="button"
                aria-expanded={!isCollapsed}
                onClick={() => toggleDir(sub.fullPath)}
                className="mono"
                style={{ ...TREE_ROW_BASE, padding: `3px 6px 3px ${10 + depth * 12}px`, background: 'transparent', color: 'var(--text-secondary)' }}
              >
                <span>{isCollapsed ? '▸' : '▾'}</span>
                <span>{sub.name}/</span>
              </button>
              {!isCollapsed && renderBranch(kind, sub, depth + 1)}
            </div>
          );
        })}
        {node.files.map((file) => {
          const isActive = file.path === activeModulePath || file.path === activeFlowPath;
          return (
            <button
              key={file.path}
              type="button"
              data-testid={`flowlang-file-${file.path}`}
              onClick={() => onSelectFile(kind, file.path)}
              title={file.path}
              className="mono"
              style={{
                ...TREE_ROW_BASE,
                padding: `3px 6px 3px ${14 + depth * 12}px`,
                borderRadius: 5,
                background: isActive ? 'var(--accent-soft)' : 'transparent',
                color: isActive ? 'var(--text)' : 'var(--text-secondary)',
                fontWeight: isActive ? 600 : 400,
                justifyContent: 'space-between',
              }}
            >
              <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{file.name}</span>
              {dirtyPaths[file.path] && <span aria-label="未保存">●</span>}
            </button>
          );
        })}
      </>
    );
  }

  return (
    <aside data-testid="flowlang-file-tree" className="card" style={{ display: 'flex', flexDirection: 'column', gap: 8, minWidth: 0, padding: 10 }}>
      <div className="inline-header" style={{ marginBottom: 0, gap: 4 }}>
        <strong style={{ fontSize: 12.5 }}>模块文件树</strong>
        <button type="button" className="btn-ghost btn-sm" onClick={() => { setCreating((v) => !v); setCreateError(''); }}>
          + 新建文件
        </button>
      </div>

      {creating && (
        <div data-testid="flowlang-new-file-form" className="sub-card" style={{ display: 'flex', flexDirection: 'column', gap: 6, padding: 8 }}>
          <select
            aria-label="新建文件根目录"
            value={newKind}
            onChange={(e) => setNewKind(e.target.value as FlowLangFileKind)}
            className="mono"
            style={{ fontSize: 12, padding: '3px 6px' }}
          >
            <option value="api">apis/ (.api)</option>
            <option value="fn">fns/ (.fn)</option>
            <option value="flow">flows/ (.flow)</option>
          </select>
          <input
            type="text"
            aria-label="新建文件路径"
            placeholder="如 pricing/discount"
            value={newPath}
            onChange={(e) => { setNewPath(e.target.value); if (createError) setCreateError(''); }}
            onKeyDown={(e) => { if (e.key === 'Enter') submitCreate(); }}
            className="mono"
            style={{ fontSize: 12, padding: '4px 6px' }}
          />
          {createError && (
            <div data-testid="flowlang-new-file-error" className="notice-danger small" role="alert">{createError}</div>
          )}
          <div className="button-strip">
            <button type="button" className="btn-sm" onClick={submitCreate}>确认创建</button>
            <button type="button" className="btn-ghost btn-sm" onClick={() => setCreating(false)}>取消</button>
          </div>
        </div>
      )}

      <div style={{ display: 'flex', flexDirection: 'column', gap: 6, overflowY: 'auto', flex: 1 }}>
        {ROOTS.map(({ kind, dir, label, hint }) => {
          const isCollapsed = Boolean(collapsed[dir]);
          const count = kind === 'api' ? apis.length : kind === 'fn' ? fns.length : flows.length;
          return (
            <div key={dir} data-testid={`flowlang-root-${kind}`}>
              <button
                type="button"
                aria-expanded={!isCollapsed}
                onClick={() => toggleDir(dir)}
                style={{ ...TREE_ROW_BASE, padding: '4px 6px', borderRadius: 6, background: 'var(--surface-alt)', color: 'var(--text)', fontWeight: 600, justifyContent: 'space-between' }}
              >
                <span className="mono">
                  {isCollapsed ? '▸' : '▾'} {label}
                  <span className="muted" style={{ fontWeight: 400, marginLeft: 4, fontSize: 11 }}>{hint}</span>
                </span>
                <span className="pill pill-info" style={{ fontSize: 10 }}>{count}</span>
              </button>
              {!isCollapsed && (
                <div style={{ marginTop: 2 }}>
                  {count === 0 ? <div className="muted small" style={{ padding: '2px 14px' }}>（空目录）</div> : renderBranch(kind, trees[kind], 0)}
                </div>
              )}
            </div>
          );
        })}
      </div>
    </aside>
  );
}
