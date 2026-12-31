import { useState } from 'react';
import type { BizObjectDraft, BizOperationDraft, ScopeItem, ScopeStatus } from '../bizPackStudioTypes';

export interface ScopeAndObjectsSidebarProps {
  scopes: ScopeItem[];
  objects: BizObjectDraft[];
  operations: BizOperationDraft[];
  selectedObjectId: string | null;
  onSelectObject: (objectId: string) => void;
  onSaveScopes: (scopes: ScopeItem[]) => void;
  onImportRoutes: (content: string, format: string) => Promise<ScopeItem[]>;
  onCreateObject: (title: string, scopeRef: string) => void;
}

interface RouteImportBoxProps {
  onImport: (content: string, format: string) => Promise<void>;
  onClose: () => void;
}

function RouteImportBox({ onImport, onClose }: RouteImportBoxProps) {
  const [content, setContent] = useState('[{"id":"order_mgmt","title":"订单管理/订单列表","path":"/admin/order/list"}]');
  const [format, setFormat] = useState('json');
  const [busy, setBusy] = useState(false);

  async function handleRun() {
    setBusy(true);
    try {
      await onImport(content, format);
      onClose();
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="sub-card bp-route-import" aria-label="导入前端路由">
      <div className="inline-header">
        <strong className="small">导入老后台前端路由</strong>
        <select aria-label="路由格式" value={format} onChange={(e) => setFormat(e.target.value)} style={{ width: 'auto' }}>
          <option value="json">JSON 路由</option>
          <option value="vue">Vue Router</option>
          <option value="react">React Router</option>
        </select>
      </div>
      <textarea rows={3} className="mono" aria-label="路由配置内容" value={content} onChange={(e) => setContent(e.target.value)} />
      <div className="button-strip top-gap">
        <button type="button" className="btn-sm" disabled={busy} onClick={handleRun}>{busy ? '解析中...' : '解析并写入菜单树'}</button>
        <button type="button" className="btn-secondary btn-sm" onClick={onClose}>取消</button>
      </div>
    </div>
  );
}

interface ScopeRowProps {
  item: ScopeItem;
  onToggleStatus: (id: string, next: ScopeStatus) => void;
  onUpdateFallback: (id: string, fallbackNote: string) => void;
}

function ScopeRow({ item, onToggleStatus, onUpdateFallback }: ScopeRowProps) {
  const isIn = item.status === 'in_scope';
  return (
    <div className="sub-card bp-scope-row" data-testid={`scope-item-${item.id}`}>
      <div className="inline-header">
        <div>
          <strong className="small">{item.menu}</strong>
          {item.path && <div className="muted small mono">{item.path}</div>}
        </div>
        <button
          type="button"
          className={`btn-sm ${isIn ? 'btn-secondary' : ''}`}
          onClick={() => onToggleStatus(item.id, isIn ? 'out_of_scope' : 'in_scope')}
        >
          {isIn ? '已纳入' : '范围外'}
        </button>
      </div>
      {!isIn && (
        <label className="small">
          范围外替代声明
          <input
            type="text"
            aria-label={`${item.menu} 替代声明`}
            placeholder="例如：本期直接上传"
            value={item.fallbackNote ?? ''}
            onChange={(e) => onUpdateFallback(item.id, e.target.value)}
          />
        </label>
      )}
    </div>
  );
}

interface ObjectListBoxProps {
  objects: BizObjectDraft[];
  operations: BizOperationDraft[];
  scopes: ScopeItem[];
  selectedObjectId: string | null;
  onSelectObject: (id: string) => void;
  onCreateObject: (title: string, scopeRef: string) => void;
}

function ObjectListBox({ objects, operations, scopes, selectedObjectId, onSelectObject, onCreateObject }: ObjectListBoxProps) {
  const [adding, setAdding] = useState(false);
  const [title, setTitle] = useState('');

  function submitObject() {
    if (!title.trim()) return;
    const defaultScope = scopes.find((s) => s.status === 'in_scope')?.id ?? 'default';
    onCreateObject(title.trim(), defaultScope);
    setTitle('');
    setAdding(false);
  }

  return (
    <div className="card bp-objects-box">
      <div className="inline-header">
        <h3>业务对象（{objects.length}）</h3>
        <button type="button" className="btn-secondary btn-sm" onClick={() => setAdding((v) => !v)}>+ 新建对象</button>
      </div>
      {adding && (
        <div className="input-row top-gap">
          <input type="text" placeholder="对象中文名，如：订单" value={title} onChange={(e) => setTitle(e.target.value)} />
          <button type="button" className="btn-sm" onClick={submitObject}>保存</button>
        </div>
      )}
      <div className="action-list top-gap">
        {objects.map((obj) => {
          const opCount = operations.filter((o) => o.object === obj.id).length;
          const allOk = obj.validation.structureOk && obj.validation.evidenceOk && obj.validation.testedOk;
          return (
            <button
              key={obj.id}
              type="button"
              className={`stepper-btn ${selectedObjectId === obj.id ? 'active' : ''}`}
              onClick={() => onSelectObject(obj.id)}
            >
              <div className="inline-header" style={{ width: '100%', marginBottom: 0 }}>
                <strong>{obj.title}</strong>
                <span className={`pill ${allOk ? 'pill-ok' : 'pill-warn'}`}>{allOk ? '就绪 ✓' : '待完善'}</span>
              </div>
              <span className="muted small mono">{obj.id} · {opCount} 操作</span>
            </button>
          );
        })}
      </div>
    </div>
  );
}

export function ScopeAndObjectsSidebar({
  scopes, objects, operations, selectedObjectId,
  onSelectObject, onSaveScopes, onImportRoutes, onCreateObject,
}: ScopeAndObjectsSidebarProps) {
  const [showImport, setShowImport] = useState(false);
  const [showManual, setShowManual] = useState(false);
  const [newMenu, setNewMenu] = useState('');
  const inCount = scopes.filter((s) => s.status === 'in_scope').length;

  function handleToggleStatus(id: string, next: ScopeStatus) {
    onSaveScopes(scopes.map((s) => (s.id === id ? { ...s, status: next, fallbackNote: next === 'out_of_scope' ? (s.fallbackNote || '本期直接上传') : s.fallbackNote } : s)));
  }

  function handleUpdateFallback(id: string, fallbackNote: string) {
    onSaveScopes(scopes.map((s) => (s.id === id ? { ...s, fallbackNote } : s)));
  }

  function handleManualAdd() {
    if (!newMenu.trim()) return;
    const slug = `menu_${Date.now().toString(36)}`;
    onSaveScopes([...scopes, { id: slug, menu: newMenu.trim(), status: 'in_scope', phase: 1, objectIds: [] }]);
    setNewMenu('');
    setShowManual(false);
  }

  async function handleRouteImport(content: string, format: string) {
    const imported = await onImportRoutes(content, format);
    const existingIds = new Set(scopes.map((s) => s.id));
    const merged = [...scopes, ...imported.filter((item) => !existingIds.has(item.id))];
    onSaveScopes(merged);
  }

  return (
    <aside className="step-panel bp-left-sidebar" aria-label="菜单范围树与业务对象">
      <div className="card">
        <div className="inline-header">
          <h3>老后台菜单范围树</h3>
          <span className="pill pill-info">已接入 {inCount}/{scopes.length}</span>
        </div>
        <div className="button-strip">
          <button type="button" className="btn-secondary btn-sm" onClick={() => setShowImport((v) => !v)}>导入路由</button>
          <button type="button" className="btn-secondary btn-sm" onClick={() => setShowManual((v) => !v)}>+ 手动添加</button>
        </div>
        {showImport && <RouteImportBox onImport={handleRouteImport} onClose={() => setShowImport(false)} />}
        {showManual && (
          <div className="input-row top-gap">
            <input type="text" placeholder="菜单路径，如：商品管理/分类" value={newMenu} onChange={(e) => setNewMenu(e.target.value)} />
            <button type="button" className="btn-sm" onClick={handleManualAdd}>添加</button>
          </div>
        )}
        <div className="action-list top-gap">
          {scopes.map((item) => (
            <ScopeRow key={item.id} item={item} onToggleStatus={handleToggleStatus} onUpdateFallback={handleUpdateFallback} />
          ))}
        </div>
      </div>

      <ObjectListBox
        objects={objects}
        operations={operations}
        scopes={scopes}
        selectedObjectId={selectedObjectId}
        onSelectObject={onSelectObject}
        onCreateObject={onCreateObject}
      />
    </aside>
  );
}
