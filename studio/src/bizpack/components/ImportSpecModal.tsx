import { useState, type FormEvent } from 'react';
import type { BizOperationDraft, BizRequestDraft, ImportDraftBundle } from '../bizPackStudioTypes';

export interface ImportSpecModalProps {
  open: boolean;
  defaultObjectId: string;
  onClose: () => void;
  onImportOpenApi: (content: string) => Promise<ImportDraftBundle>;
  onImportHarOrCurl: (content: string) => Promise<ImportDraftBundle>;
  onCommitBundle: (bundle: ImportDraftBundle) => void;
}

type ImportTab = 'manual' | 'openapi' | 'har_curl';

interface ManualTabFormProps {
  defaultObjectId: string;
  onCommit: (bundle: ImportDraftBundle) => void;
}

function ManualTabForm({ defaultObjectId, onCommit }: ManualTabFormProps) {
  const [opId, setOpId] = useState(`${defaultObjectId}.custom_action`);
  const [title, setTitle] = useState('');
  const [method, setMethod] = useState<BizRequestDraft['method']>('POST');
  const [path, setPath] = useState('/admin/product/custom');
  const [perm, setPerm] = useState('product:edit');

  function handleSave(e: FormEvent) {
    e.preventDefault();
    if (!opId.trim() || !title.trim() || !path.trim()) return;
    const isWrite = method !== 'GET';
    const reqId = `req.${opId.trim()}`;
    const req: BizRequestDraft = { id: reqId, effect: isWrite ? 'write' : 'read', method, path: path.trim(), contentType: isWrite ? 'json' : undefined, evidence: [] };
    const op: BizOperationDraft = {
      id: opId.trim(), object: defaultObjectId, role: isWrite ? 'action' : 'query', aspect: opId.split('.').pop() || 'custom',
      title: title.trim(), whenToUse: title.trim(), permissionKeys: perm.trim() ? [perm.trim()] : [],
      confirm: isWrite ? 'required' : 'none', commitMode: 'direct', commitCall: reqId, rules: [], evidence: [],
    };
    onCommit({ sourceFormat: 'manual', requests: [req], operations: [op], strippedHeaders: [], warnings: [] });
  }

  return (
    <form onSubmit={handleSave} className="step-panel">
      <div className="form-grid-2">
        <label>操作 ID<input type="text" className="mono" value={opId} onChange={(e) => setOpId(e.target.value)} /></label>
        <label>操作标题<input type="text" placeholder="例如：批量上架商品" value={title} onChange={(e) => setTitle(e.target.value)} /></label>
      </div>
      <div className="form-grid-3">
        <label>HTTP 方法
          <select value={method} onChange={(e) => setMethod(e.target.value as BizRequestDraft['method'])}>
            <option value="GET">GET</option><option value="POST">POST</option><option value="PUT">PUT</option><option value="PATCH">PATCH</option><option value="DELETE">DELETE</option>
          </select>
        </label>
        <label>接口路径<input type="text" className="mono" value={path} onChange={(e) => setPath(e.target.value)} /></label>
        <label>权限键<input type="text" className="mono" value={perm} onChange={(e) => setPerm(e.target.value)} /></label>
      </div>
      <div className="button-strip">
        <button type="submit">直接保存操作（无需 AI）</button>
      </div>
    </form>
  );
}

interface ParsedBundlePreviewProps {
  bundle: ImportDraftBundle;
  onCommit: () => void;
}

function ParsedBundlePreview({ bundle, onCommit }: ParsedBundlePreviewProps) {
  return (
    <div className="sub-card step-panel">
      {bundle.strippedHeaders.length > 0 && (
        <div className="notice-warn" role="alert">
          安全保护：已自动剥离敏感认证请求头（{bundle.strippedHeaders.join(', ')}），绝不写入 BizPack 源码。
        </div>
      )}
      {bundle.warnings.map((w, i) => <div key={i} className="inline-error">{w}</div>)}
      <div className="small">
        已解析 <strong>{bundle.requests.length}</strong> 条 Request、<strong>{bundle.operations.length}</strong> 条 Operation：
      </div>
      <div className="action-list">
        {bundle.requests.map((r) => (
          <div key={r.id} className="catalog-item small">
            <span><span className="op-badge">{r.method}</span><code className="mono">{r.path}</code></span>
            <span className="muted mono">{r.id}</span>
          </div>
        ))}
      </div>
      <button type="button" disabled={bundle.operations.length === 0} onClick={onCommit}>
        写入 operations / requests（零 AI 依赖）
      </button>
    </div>
  );
}

export function ImportSpecModal({ open, defaultObjectId, onClose, onImportOpenApi, onImportHarOrCurl, onCommitBundle }: ImportSpecModalProps) {
  const [tab, setTab] = useState<ImportTab>('manual');
  const [specInput, setSpecInput] = useState('');
  const [preview, setPreview] = useState<ImportDraftBundle | null>(null);
  const [busy, setBusy] = useState(false);

  if (!open) return null;

  async function handleParse() {
    setBusy(true);
    try {
      const res = tab === 'openapi' ? await onImportOpenApi(specInput) : await onImportHarOrCurl(specInput);
      const boundOps = res.operations.map((op) => ({ ...op, object: defaultObjectId || op.object }));
      setPreview({ ...res, operations: boundOps });
    } finally {
      setBusy(false);
    }
  }

  function handleCommit(bundle: ImportDraftBundle) {
    onCommitBundle(bundle);
    setPreview(null);
    setSpecInput('');
    onClose();
  }

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label="导入接口与操作">
      <div className="modal-panel">
        <div className="card-header-row">
          <div>
            <h3>添加操作 / 确定性导入（零 AI 依赖）</h3>
            <p className="muted small">支持纯手工建模，或从 OpenAPI / Swagger / HAR / curl 直接生成草稿</p>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>关闭</button>
        </div>
        <div className="button-strip" role="tablist">
          <button type="button" role="tab" aria-selected={tab === 'manual'} className={tab === 'manual' ? '' : 'btn-secondary'} onClick={() => { setTab('manual'); setPreview(null); }}>手动新建</button>
          <button type="button" role="tab" aria-selected={tab === 'openapi'} className={tab === 'openapi' ? '' : 'btn-secondary'} onClick={() => { setTab('openapi'); setPreview(null); }}>OpenAPI / Swagger</button>
          <button type="button" role="tab" aria-selected={tab === 'har_curl'} className={tab === 'har_curl' ? '' : 'btn-secondary'} onClick={() => { setTab('har_curl'); setPreview(null); }}>HAR / curl</button>
        </div>

        {tab === 'manual' ? (
          <ManualTabForm defaultObjectId={defaultObjectId} onCommit={handleCommit} />
        ) : (
          <div className="step-panel">
            <label>
              {tab === 'openapi' ? '粘贴 OpenAPI 3 / Swagger JSON' : '粘贴 HAR JSON 或 curl 命令（自动剥离 Authorization / Cookie / x-c3-token）'}
              <textarea
                rows={6}
                className="mono"
                placeholder={tab === 'openapi' ? '{"openapi":"3.0.3","paths":{"/admin/product/shelf":{"post":{"summary":"商品上架"}}}}' : 'curl -X POST https://api.kp.test/admin/product/save -H "Authorization: Bearer secret" -d "{}"'}
                value={specInput}
                onChange={(e) => setSpecInput(e.target.value)}
              />
            </label>
            <div className="button-strip">
              <button type="button" disabled={busy || !specInput.trim()} onClick={handleParse}>{busy ? '解析中...' : '确定性解析预览'}</button>
            </div>
            {preview && <ParsedBundlePreview bundle={preview} onCommit={() => handleCommit(preview)} />}
          </div>
        )}
      </div>
    </div>
  );
}
