import type { AuthBindingDraft } from '../bizPackStudioTypes';

export const DEFAULT_AUTH_BINDING: AuthBindingDraft = {
  source: 'user_oauth',
  key: 'token',
  in: 'header',
  name: 'Authorization',
  prefix: 'Bearer ',
};

export interface EnvKvRow {
  key: string;
  value: string;
}

export function recordToRows(rec: Record<string, string>): EnvKvRow[] {
  return Object.entries(rec).map(([key, value]) => ({ key, value }));
}

export function rowsToRecord(rows: EnvKvRow[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const r of rows) {
    const k = r.key.trim();
    if (k) out[k] = r.value;
  }
  return out;
}

interface EnvKvEditorProps {
  rows: EnvKvRow[];
  jsonMode: boolean;
  contextJson: string;
  onRowsChange: (next: EnvKvRow[]) => void;
  onJsonChange: (raw: string) => void;
  onToggleJsonMode: () => void;
}

export function EnvKvEditor({ rows, jsonMode, contextJson, onRowsChange, onJsonChange, onToggleJsonMode }: EnvKvEditorProps) {
  function updateRow(idx: number, field: 'key' | 'value', val: string) {
    onRowsChange(rows.map((r, i) => (i === idx ? { ...r, [field]: val } : r)));
  }

  function addPreset(key: string, value: string) {
    if (rows.some((r) => r.key.trim() === key)) return;
    onRowsChange([...rows, { key, value }]);
  }

  return (
    <div className="sub-card step-panel" aria-label="环境变量键值表">
      <div className="inline-header">
        <strong className="small">普通环境变量（path / query / headers / body 统一用 <code className="mono">env.变量名</code> 引用）</strong>
        <div className="button-strip">
          {!jsonMode && <button type="button" className="btn-secondary btn-sm" onClick={() => onRowsChange([...rows, { key: '', value: '' }])}>+ 添加变量</button>}
          <button type="button" className="btn-secondary btn-sm" onClick={onToggleJsonMode}>{jsonMode ? '切换表格视图' : 'JSON 视图'}</button>
        </div>
      </div>

      {jsonMode ? (
        <label className="small">
          默认上下文参数（JSON）
          <textarea rows={3} className="mono" value={contextJson} onChange={(e) => onJsonChange(e.target.value)} />
        </label>
      ) : (
        <>
          <div className="button-strip small">
            <span className="muted">常用变量快捷添加：</span>
            <button type="button" className="btn-secondary btn-sm" onClick={() => addPreset('shop_id', 'S001')}>+ shop_id</button>
            <button type="button" className="btn-secondary btn-sm" onClick={() => addPreset('tenant_code', 'dev_tenant')}>+ tenant_code</button>
            <button type="button" className="btn-secondary btn-sm" onClick={() => addPreset('api_ver', 'v2')}>+ api_ver</button>
          </div>
          {rows.length === 0 ? (
            <div className="muted small">暂未配置环境变量。添加后可在 4 个请求参数位置自由引用 <code className="mono">env.变量名</code>。</div>
          ) : (
            <div className="action-list">
              {rows.map((row, idx) => (
                <div key={idx} className="bp-kv-row">
                  <input type="text" className="mono" aria-label={`变量名 ${idx + 1}`} placeholder="变量名，如 shop_id" value={row.key} onChange={(e) => updateRow(idx, 'key', e.target.value)} />
                  <input type="text" className="mono" aria-label={`变量值 ${idx + 1}`} placeholder="当前环境值，如 S001" value={row.value} onChange={(e) => updateRow(idx, 'value', e.target.value)} />
                  <code className="mono muted small">{row.key.trim() ? `env.${row.key.trim()}` : 'env.?'}</code>
                  <button type="button" className="btn-secondary btn-sm" onClick={() => onRowsChange(rows.filter((_, i) => i !== idx))}>删除</button>
                </div>
              ))}
            </div>
          )}
        </>
      )}
    </div>
  );
}

interface AuthBindingEditorProps {
  value: AuthBindingDraft;
  onChange: (next: AuthBindingDraft) => void;
}

export function AuthBindingEditor({ value, onChange }: AuthBindingEditorProps) {
  return (
    <div className="sub-card step-panel" aria-label="Connector 凭证注入协议">
      <div className="inline-header">
        <strong className="small">Connector 凭证注入协议（结构化声明，不进表达式求值器）</strong>
        <span className="pill pill-info">禁 in=path</span>
      </div>
      <div className="form-grid-4">
        <label className="small">
          凭证来源
          <select aria-label="凭证来源" value={value.source} onChange={(e) => onChange({ ...value, source: e.target.value as AuthBindingDraft['source'] })}>
            <option value="user_oauth">员工本人 OAuth (user_oauth)</option>
            <option value="tenant_secret">租户共享密钥 (tenant_secret)</option>
          </select>
        </label>
        <label className="small">
          注入位置
          <select aria-label="注入位置" value={value.in} onChange={(e) => onChange({ ...value, in: e.target.value as AuthBindingDraft['in'] })}>
            <option value="header">Header 请求头（推荐）</option>
            <option value="query">Query 查询参数（带脱敏告警）</option>
            <option value="body">Body 请求体字段</option>
          </select>
        </label>
        <label className="small">
          字段 / 头名
          <input type="text" className="mono" aria-label="鉴权头或字段名" placeholder="如 x-c3-token" value={value.name} onChange={(e) => onChange({ ...value, name: e.target.value })} />
        </label>
        <label className="small">
          前缀（可空）
          <input type="text" className="mono" aria-label="鉴权前缀" placeholder="如 Bearer 或留空" value={value.prefix ?? ''} onChange={(e) => onChange({ ...value, prefix: e.target.value })} />
        </label>
      </div>
      {value.in === 'query' && (
        <div className="notice-warn small">安全提示：Query 传凭证存在代理日志暴露风险，引擎会自动脱敏报错，上游支持时优先改用 Header。</div>
      )}
    </div>
  );
}
