import { useState, type FormEvent } from 'react';
import type { LocalEnvView } from '../bizPackStudioTypes';

export interface LocalEnvModalProps {
  open: boolean;
  localEnv: LocalEnvView;
  onClose: () => void;
  onSave: (baseUrl: string, contextDefaults: Record<string, string>, tokenOpt?: string) => Promise<void>;
}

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

interface LocalEnvFormProps {
  baseUrl: string;
  token: string;
  contextJson: string;
  hasToken: boolean;
  busy: boolean;
  error: string;
  onBaseUrlChange: (v: string) => void;
  onTokenChange: (v: string) => void;
  onContextChange: (v: string) => void;
  onSubmit: (e: FormEvent) => void;
  onClearToken: () => void;
  onClose: () => void;
}

function LocalEnvForm(p: LocalEnvFormProps) {
  return (
    <form onSubmit={p.onSubmit} className="step-panel">
      <label>
        测试环境 Base URL
        <input type="text" className="mono" placeholder="例如：http://127.0.0.1:18080" value={p.baseUrl} onChange={(e) => p.onBaseUrlChange(e.target.value)} />
      </label>
      <label>
        本地测试令牌（Bearer / Access Token）
        <input type="password" autoComplete="off" placeholder="留空保持现有密钥不变；输入新值将加密写入钥匙串" value={p.token} onChange={(e) => p.onTokenChange(e.target.value)} />
      </label>
      <label>
        默认上下文参数（JSON）
        <textarea rows={3} className="mono" value={p.contextJson} onChange={(e) => p.onContextChange(e.target.value)} />
      </label>
      {p.error && <div className="inline-error">{p.error}</div>}
      <div className="button-strip">
        <button type="submit" disabled={p.busy}>{p.busy ? '保存中...' : '保存本地覆盖配置'}</button>
        {p.hasToken && (
          <button type="button" className="btn-danger btn-sm" disabled={p.busy} onClick={p.onClearToken}>清空密钥库令牌</button>
        )}
        <button type="button" className="btn-secondary" onClick={p.onClose}>取消</button>
      </div>
    </form>
  );
}

export function LocalEnvModal({ open, localEnv, onClose, onSave }: LocalEnvModalProps) {
  const [baseUrl, setBaseUrl] = useState(localEnv.baseUrl);
  const [contextJson, setContextJson] = useState(JSON.stringify(localEnv.contextDefaults ?? {}, null, 2));
  const [token, setToken] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  if (!open) return null;

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    const ctx = parseContextJson(contextJson);
    if (!ctx) { setError('上下文默认参数必须为合法 JSON 对象'); return; }
    setBusy(true); setError('');
    try {
      await onSave(baseUrl.trim(), ctx, token.trim() ? token.trim() : undefined);
      setToken('');
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存本地覆盖环境失败');
    } finally {
      setBusy(false);
    }
  }

  async function handleClearToken() {
    setBusy(true);
    try { await onSave(baseUrl.trim(), parseContextJson(contextJson) ?? {}, ''); setToken(''); }
    finally { setBusy(false); }
  }

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label="本地测试环境覆盖">
      <div className="modal-panel bp-modal-sm">
        <div className="card-header-row">
          <div>
            <h3>本地测试环境覆盖（钥匙串托管）</h3>
            <p className="muted small">仅用于本机实测与运营模拟，与 BizPack 包源码彻底隔离</p>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>关闭</button>
        </div>
        <div className="env-safe-banner small" role="note">
          安全红线：令牌<strong>仅存入加密密钥库，不写 .fde-local.json，不进包</strong>；保存后界面仅展示托管状态，绝不回显明文。
        </div>
        <div className="inline-header small">
          <span>当前密钥库状态：</span>
          <span className={`pill ${localEnv.hasToken ? 'pill-ok' : 'pill-warn'}`} data-testid="local-env-token-status">
            {localEnv.hasToken ? '钥匙串已托管令牌（密文不可回显）' : '未配置本地令牌'}
          </span>
        </div>
        <LocalEnvForm
          baseUrl={baseUrl} token={token} contextJson={contextJson} hasToken={localEnv.hasToken}
          busy={busy} error={error} onBaseUrlChange={setBaseUrl} onTokenChange={setToken}
          onContextChange={setContextJson} onSubmit={(e) => void handleSubmit(e)}
          onClearToken={() => void handleClearToken()} onClose={onClose}
        />
      </div>
    </div>
  );
}
