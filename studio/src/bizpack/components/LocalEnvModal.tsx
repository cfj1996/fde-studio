import { useEffect, useState, type FormEvent } from 'react';
import type { AuthBindingDraft, LocalEnvView, ProjectEnvKind, ProjectEnvironmentProfile } from '../bizPackStudioTypes';
import { AuthBindingEditor, DEFAULT_AUTH_BINDING, EnvKvEditor, recordToRows, rowsToRecord, type EnvKvRow } from './EnvConfigEditors';

export interface LocalEnvModalProps {
  open: boolean;
  localEnv: LocalEnvView;
  environments: ProjectEnvironmentProfile[];
  onClose: () => void;
  onSave: (baseUrl: string, contextDefaults: Record<string, string>, tokenOpt?: string) => Promise<void>;
  onSaveEnvironments: (next: ProjectEnvironmentProfile[]) => Promise<void>;
}

const ENV_KIND_LABELS: Record<ProjectEnvKind, string> = {
  local: '本地（仅调试，禁发布）',
  test: '测试环境',
  staging: '预发环境',
  prod: '生产环境',
};

function parseContextJson(raw: string): Record<string, string> | null {
  const trimmed = raw.trim();
  if (!trimmed) return {};
  try {
    const parsed = JSON.parse(trimmed) as Record<string, unknown>;
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null;
    const result: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed)) result[k] = String(v);
    return result;
  } catch {
    return null;
  }
}

function AddEnvForm({ onAdd, onCancel }: { onAdd: (env: ProjectEnvironmentProfile) => Promise<void>; onCancel: () => void }) {
  const [name, setName] = useState('');
  const [kind, setKind] = useState<Exclude<ProjectEnvKind, 'local'>>('staging');
  const [baseUrl, setBaseUrl] = useState('');
  const [hubUrl, setHubUrl] = useState('http://127.0.0.1:8090');
  const [err, setErr] = useState('');

  async function handleAdd(e: FormEvent) {
    e.preventDefault();
    if (!name.trim() || !baseUrl.trim()) { setErr('请填写环境名称与业务系统 Base URL'); return; }
    setErr('');
    await onAdd({
      id: `env_${Date.now().toString(36)}`, name: name.trim(), kind,
      baseUrl: baseUrl.trim(), hubUrl: hubUrl.trim() || undefined,
      authBinding: { ...DEFAULT_AUTH_BINDING },
      contextDefaults: {}, hasToken: false, updatedAt: new Date().toISOString(),
    });
  }

  return (
    <form onSubmit={(e) => void handleAdd(e)} className="sub-card step-panel" aria-label="新增环境表单">
      <div className="inline-header">
        <strong className="small">新增发布 / 联调环境</strong>
        <button type="button" className="btn-secondary btn-sm" onClick={onCancel}>取消</button>
      </div>
      <div className="form-grid-2">
        <label>环境名称<input type="text" placeholder="例如：预发环境 / 生产环境" value={name} onChange={(e) => setName(e.target.value)} /></label>
        <label>
          环境类型
          <select aria-label="环境类型" value={kind} onChange={(e) => setKind(e.target.value as Exclude<ProjectEnvKind, 'local'>)}>
            <option value="test">测试环境（可发布）</option>
            <option value="staging">预发环境（可发布）</option>
            <option value="prod">生产环境（可发布）</option>
          </select>
        </label>
      </div>
      <div className="form-grid-2">
        <label>业务系统 Base URL<input type="text" className="mono" placeholder="https://staging-api.example.com" value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} /></label>
        <label>目标 Hub 地址（发布用）<input type="text" className="mono" placeholder="http://127.0.0.1:8090" value={hubUrl} onChange={(e) => setHubUrl(e.target.value)} /></label>
      </div>
      {err && <div className="inline-error">{err}</div>}
      <div className="button-strip"><button type="submit" className="btn-sm">确认添加环境</button></div>
    </form>
  );
}

export function LocalEnvModal({ open, localEnv, environments, onClose, onSave, onSaveEnvironments }: LocalEnvModalProps) {
  const [selectedId, setSelectedId] = useState(environments[0]?.id ?? 'env_local');
  const [adding, setAdding] = useState(false);
  const selected = environments.find((e) => e.id === selectedId) ?? environments[0];

  const [envName, setEnvName] = useState(selected?.name ?? '本地环境');
  const [baseUrl, setBaseUrl] = useState(selected?.baseUrl ?? localEnv.baseUrl);
  const [hubUrl, setHubUrl] = useState(selected?.hubUrl ?? '');
  const [authBinding, setAuthBinding] = useState<AuthBindingDraft>(selected?.authBinding ?? { ...DEFAULT_AUTH_BINDING });
  const [kvRows, setKvRows] = useState<EnvKvRow[]>(recordToRows(selected?.contextDefaults ?? localEnv.contextDefaults ?? {}));
  const [jsonMode, setJsonMode] = useState(false);
  const [contextJson, setContextJson] = useState(JSON.stringify(selected?.contextDefaults ?? localEnv.contextDefaults ?? {}, null, 2));
  const [token, setToken] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!selected) return;
    const defaults = selected.contextDefaults ?? {};
    setEnvName(selected.name);
    setBaseUrl(selected.kind === 'local' ? (selected.baseUrl || localEnv.baseUrl) : selected.baseUrl);
    setHubUrl(selected.hubUrl ?? '');
    setAuthBinding(selected.authBinding ? { ...selected.authBinding } : { ...DEFAULT_AUTH_BINDING });
    setKvRows(recordToRows(defaults));
    setContextJson(JSON.stringify(defaults, null, 2));
    setToken('');
    setError('');
  }, [selected?.id, open, localEnv.baseUrl]);

  if (!open || !selected) return null;

  const isLocal = selected.kind === 'local';
  const effectiveHasToken = isLocal ? (localEnv.hasToken || selected.hasToken) : selected.hasToken;

  function handleToggleJsonMode() {
    if (!jsonMode) {
      setContextJson(JSON.stringify(rowsToRecord(kvRows), null, 2));
      setJsonMode(true);
    } else {
      const parsed = parseContextJson(contextJson);
      if (!parsed) { setError('JSON 格式无效，请修正后再切换表格视图'); return; }
      setError('');
      setKvRows(recordToRows(parsed));
      setJsonMode(false);
    }
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    const ctx = jsonMode ? parseContextJson(contextJson) : rowsToRecord(kvRows);
    if (!ctx) { setError('上下文默认参数必须为合法 JSON 对象'); return; }
    if (!authBinding.name.trim()) { setError('请填写 Connector 鉴权头或字段名'); return; }
    setBusy(true); setError('');
    try {
      const nextList = environments.map((item) => (
        item.id === selected.id
          ? {
            ...item, name: envName.trim() || item.name, baseUrl: baseUrl.trim(),
            hubUrl: isLocal ? undefined : (hubUrl.trim() || undefined),
            authBinding: { ...authBinding, name: authBinding.name.trim() },
            contextDefaults: ctx, hasToken: token.trim() ? true : item.hasToken, updatedAt: new Date().toISOString(),
          }
          : item
      ));
      await onSaveEnvironments(nextList);
      if (isLocal) await onSave(baseUrl.trim(), ctx, token.trim() ? token.trim() : undefined);
      setToken('');
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存环境配置失败');
    } finally {
      setBusy(false);
    }
  }

  async function handleClearToken() {
    setBusy(true);
    try {
      const ctx = jsonMode ? (parseContextJson(contextJson) ?? {}) : rowsToRecord(kvRows);
      if (isLocal) await onSave(baseUrl.trim(), ctx, '');
      await onSaveEnvironments(environments.map((item) => (item.id === selected.id ? { ...item, hasToken: false } : item)));
      setToken('');
    } finally { setBusy(false); }
  }

  async function handleDeleteEnv(id: string) {
    const nextList = environments.filter((item) => item.id !== id || item.kind === 'local');
    await onSaveEnvironments(nextList);
    setSelectedId(nextList[0]?.id ?? 'env_local');
  }

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label="本地测试环境覆盖">
      <div className="modal-panel bp-modal-md">
        <div className="card-header-row">
          <div>
            <h3>多环境与 Connector 凭证管理</h3>
            <p className="muted small">各环境独立维护地址、Connector 凭证注入协议、环境变量与加密密钥，与包源码彻底隔离</p>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>关闭</button>
        </div>

        <div className="env-safe-banner small" role="note">
          安全红线：令牌<strong>仅存入加密密钥库，不写 .fde-local.json，不进包</strong>；保存后界面仅展示托管状态，绝不回显明文。
        </div>

        <div className="button-strip" style={{ justifyContent: 'space-between' }}>
          <div className="button-strip" role="tablist" aria-label="项目环境列表">
            {environments.map((env) => (
              <button key={env.id} type="button" role="tab" aria-selected={env.id === selected.id} className={env.id === selected.id ? 'btn-sm' : 'btn-secondary btn-sm'} onClick={() => { setSelectedId(env.id); setAdding(false); }}>
                {env.name} {env.kind === 'local' ? '(本地)' : ''}
              </button>
            ))}
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={() => setAdding((v) => !v)}>+ 添加环境</button>
        </div>

        {adding && (
          <AddEnvForm
            onCancel={() => setAdding(false)}
            onAdd={async (env) => {
              const next = [...environments, env];
              await onSaveEnvironments(next);
              setSelectedId(env.id);
              setAdding(false);
            }}
          />
        )}

        <div className="inline-header small">
          <span>当前环境类型：<strong>{ENV_KIND_LABELS[selected.kind]}</strong></span>
          <span className={`pill ${effectiveHasToken ? 'pill-ok' : 'pill-warn'}`} data-testid="local-env-token-status">
            {effectiveHasToken ? '钥匙串已托管令牌（密文不可回显）' : '未配置本地令牌'}
          </span>
        </div>

        <form onSubmit={(e) => void handleSubmit(e)} className="step-panel">
          <div className="form-grid-2">
            <label>环境名称<input type="text" value={envName} onChange={(e) => setEnvName(e.target.value)} /></label>
            <label>测试环境 Base URL<input type="text" className="mono" placeholder="例如：http://127.0.0.1:18080" value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} /></label>
          </div>
          {!isLocal && (
            <label>目标 Hub 地址（发布时使用）<input type="text" className="mono" placeholder="http://127.0.0.1:8090" value={hubUrl} onChange={(e) => setHubUrl(e.target.value)} /></label>
          )}
          <AuthBindingEditor value={authBinding} onChange={setAuthBinding} />
          <label>
            本地测试令牌（Bearer / Access Token）
            <input type="password" autoComplete="off" placeholder="留空保持现有密钥不变；输入新值将加密写入钥匙串" value={token} onChange={(e) => setToken(e.target.value)} />
          </label>
          <EnvKvEditor rows={kvRows} jsonMode={jsonMode} contextJson={contextJson} onRowsChange={setKvRows} onJsonChange={setContextJson} onToggleJsonMode={handleToggleJsonMode} />
          {error && <div className="inline-error">{error}</div>}
          <div className="button-strip">
            <button type="submit" disabled={busy}>{busy ? '保存中...' : '保存本地覆盖配置'}</button>
            {effectiveHasToken && <button type="button" className="btn-danger btn-sm" disabled={busy} onClick={() => void handleClearToken()}>清空密钥库令牌</button>}
            {!isLocal && <button type="button" className="btn-secondary btn-sm" disabled={busy} onClick={() => void handleDeleteEnv(selected.id)}>删除此环境</button>}
            <button type="button" className="btn-secondary" onClick={onClose}>取消</button>
          </div>
        </form>
      </div>
    </div>
  );
}
