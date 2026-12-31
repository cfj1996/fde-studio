import { useState } from 'react';
import type {
  HubUploadResult,
  OAuthConformanceReport,
  PackBuildResponse,
  RescanReport,
  TestRunResponse,
  ValidateResponse,
} from '../bizPackStudioTypes';

export interface PublishAndRescanModalProps {
  open: boolean;
  packDir: string;
  unresolvedConflicts: number;
  onClose: () => void;
  onJumpToConflicts: () => void;
  onValidate: () => Promise<ValidateResponse>;
  onRescan: (sourceRoot?: string) => Promise<RescanReport>;
  onRunTests: (runOnline: boolean) => Promise<TestRunResponse>;
  onRunOAuth: (discoveryUrl: string, baseUrl: string, clientId: string) => Promise<OAuthConformanceReport>;
  onBuildPack: () => Promise<PackBuildResponse>;
  onUploadToHub: (hubUrl: string, authToken: string, archiveBase64: string) => Promise<HubUploadResult>;
}

interface GateChecksResultProps {
  validateRes: ValidateResponse | null;
  testRes: TestRunResponse | null;
  oauthRes: OAuthConformanceReport | null;
  rescanRes: RescanReport | null;
}

function GateChecksSummary({ validateRes, testRes, oauthRes, rescanRes }: GateChecksResultProps) {
  return (
    <div className="step-panel">
      {validateRes && (
        <div className={`sub-card small ${validateRes.publishable ? 'notice-ok' : 'notice-danger'}`} data-testid="publish-validate-result">
          <strong>静态校验：{validateRes.publishable ? '可发布 ✓' : '未通过 ✕'}</strong>
          <span> · 未决冲突：{validateRes.unresolved_conflicts} · 问题数：{validateRes.issues.length}</span>
          {validateRes.issues.map((iss, i) => <div key={i} className="mono">{iss.code}: {iss.message}</div>)}
        </div>
      )}
      {testRes && (
        <div className={`sub-card small ${testRes.passed ? 'notice-ok' : 'notice-danger'}`} data-testid="publish-test-result">
          <strong>实测夹具：{testRes.passed ? '全部通过 ✓' : '存在失败 ✕'}</strong>
          <span>（离线 {testRes.offline_results.length} 项 / 在线 {testRes.online_results.length} 项）</span>
        </div>
      )}
      {oauthRes && (
        <div className={`sub-card small ${oauthRes.passed ? 'notice-ok' : 'notice-danger'}`} data-testid="publish-oauth-result">
          <strong>OAuth 2.1 自检：{oauthRes.checks.filter((c) => c.status === 'passed').length}/{oauthRes.checks.length} 通过</strong>
          <div className="tag-list top-gap">
            {oauthRes.checks.map((c) => <span key={c.id} className={`pill ${c.status === 'passed' ? 'pill-ok' : 'pill-danger'}`}>{c.title}</span>)}
          </div>
        </div>
      )}
      {rescanRes && (
        <div className="sub-card small" data-testid="publish-rescan-result">
          <div className="inline-header">
            <strong>源码重扫结果（共 {rescanRes.total_evidence} 条证据）</strong>
            <span>漂移 {rescanRes.drifted_count} · 行号偏移 {rescanRes.shifted_count}</span>
          </div>
          <div>受影响对象：{rescanRes.affected_objects.join(', ') || '无'} · 受影响操作：{rescanRes.affected_operations.join(', ') || '无'}</div>
          <div className="action-list top-gap">
            {rescanRes.entries.map((e) => (
              <div key={e.evidence_id} className="catalog-item mono">
                <span>{e.symbol} ({e.file})</span>
                <span className={`pill ${e.status === 'ok' ? 'pill-ok' : e.status === 'shifted' ? 'pill-info' : 'pill-danger'}`}>{e.status}</span>
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}

interface PackOutputPanelProps {
  packRes: PackBuildResponse;
  hubUrl: string;
  hubToken: string;
  uploadRes: HubUploadResult | null;
  busy: boolean;
  onHubUrlChange: (v: string) => void;
  onHubTokenChange: (v: string) => void;
  onUpload: () => void;
}

function PackOutputPanel({
  packRes, hubUrl, hubToken, uploadRes, busy, onHubUrlChange, onHubTokenChange, onUpload,
}: PackOutputPanelProps) {
  return (
    <div className="sub-card step-panel" data-testid="publish-pack-result">
      <div className="inline-header">
        <strong>已签发签名包：<code className="mono">{packRes.filename}</code></strong>
        <span className="pill pill-ok">SHA-256: {packRes.bundle_sha256.slice(0, 12)}… ({packRes.size_bytes} B)</span>
      </div>
      <div className="action-list">
        {packRes.diff.map((d, i) => (
          <div key={`${d.id}-${i}`} className="catalog-item small">
            <span><span className="op-badge">{d.action}</span><code className="mono">{d.kind}:{d.id}</code> — {d.reason}</span>
            <span className={`pill ${d.breaking ? 'pill-danger' : 'pill-info'}`}>{d.breaking ? 'Breaking' : '兼容'}</span>
          </div>
        ))}
      </div>
      <div className="form-grid-2">
        <label>Hub 上传地址<input type="text" className="mono" value={hubUrl} onChange={(e) => onHubUrlChange(e.target.value)} /></label>
        <label>发布者令牌<input type="password" placeholder="Hub Bearer Token" value={hubToken} onChange={(e) => onHubTokenChange(e.target.value)} /></label>
      </div>
      <div className="button-strip">
        <button type="button" disabled={busy} onClick={onUpload}>一键上传至 Hub</button>
        <a className="btn-secondary btn-sm" download={packRes.filename} href={`data:application/octet-stream;base64,${packRes.archive_base64}`}>导出 .fdepack 文件</a>
      </div>
      {uploadRes && <div className="notice-ok small" data-testid="publish-upload-result">{uploadRes.message}（{uploadRes.packId} v{uploadRes.version}）</div>}
    </div>
  );
}

function ConflictBlockerBanner({ count, onJump }: { count: number; onJump: () => void }) {
  if (count <= 0) return null;
  return (
    <div className="prod-block-banner" role="alert" data-testid="publish-conflict-blocker">
      <strong>发布已阻断：存在 {count} 条未裁决的代码-文档冲突</strong>
      <p>所有冲突必须在右栏「证据与冲突」人工裁决清零后，方可签发签名 `.fdepack`。</p>
      <button type="button" className="btn-secondary btn-sm top-gap" onClick={onJump}>前往裁决冲突</button>
    </div>
  );
}

export function PublishAndRescanModal({
  open, packDir, unresolvedConflicts, onClose, onJumpToConflicts,
  onValidate, onRescan, onRunTests, onRunOAuth, onBuildPack, onUploadToHub,
}: PublishAndRescanModalProps) {
  const [sourceRoot, setSourceRoot] = useState('');
  const [hubUrl, setHubUrl] = useState('http://127.0.0.1:8090');
  const [hubToken, setHubToken] = useState('');
  const [validateRes, setValidateRes] = useState<ValidateResponse | null>(null);
  const [rescanRes, setRescanRes] = useState<RescanReport | null>(null);
  const [testRes, setTestRes] = useState<TestRunResponse | null>(null);
  const [oauthRes, setOAuthRes] = useState<OAuthConformanceReport | null>(null);
  const [packRes, setPackRes] = useState<PackBuildResponse | null>(null);
  const [uploadRes, setUploadRes] = useState<HubUploadResult | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  if (!open) return null;

  async function runAction(fn: () => Promise<void>) {
    setBusy(true); setError('');
    try { await fn(); } catch (err) { setError(err instanceof Error ? err.message : '操作执行失败'); }
    finally { setBusy(false); }
  }

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label="校验、重扫与发布">
      <div className="modal-panel">
        <div className="card-header-row">
          <div><h3>校验 · 实测 · 源码重扫 · 签发 .fdepack</h3><p className="muted small mono">{packDir}</p></div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>关闭</button>
        </div>
        <ConflictBlockerBanner count={unresolvedConflicts} onJump={() => { onClose(); onJumpToConflicts(); }} />
        <div className="input-row">
          <input type="text" className="mono" placeholder="可选：客户源码根目录（用于 LF 规范化哈希重扫）" value={sourceRoot} onChange={(e) => setSourceRoot(e.target.value)} />
          <button type="button" className="btn-secondary btn-sm" disabled={busy} onClick={() => void runAction(async () => setRescanRes(await onRescan(sourceRoot || undefined)))}>触发源码重扫</button>
        </div>
        <div className="button-strip">
          <button type="button" className="btn-secondary btn-sm" disabled={busy} onClick={() => void runAction(async () => setValidateRes(await onValidate()))}>静态校验</button>
          <button type="button" className="btn-secondary btn-sm" disabled={busy} onClick={() => void runAction(async () => setTestRes(await onRunTests(true)))}>运行离线/在线实测</button>
          <button type="button" className="btn-secondary btn-sm" disabled={busy} onClick={() => void runAction(async () => setOAuthRes(await onRunOAuth('https://auth.kp.test/.well-known/openid-configuration', 'https://api.kp.test', 'fde-studio')))}>OAuth 2.1 六项自检</button>
          <button type="button" disabled={busy || unresolvedConflicts > 0} onClick={() => void runAction(async () => setPackRes(await onBuildPack()))}>签发签名 .fdepack</button>
        </div>
        {error && <div className="notice-danger small">{error}</div>}
        <GateChecksSummary validateRes={validateRes} testRes={testRes} oauthRes={oauthRes} rescanRes={rescanRes} />
        {packRes && (
          <PackOutputPanel
            packRes={packRes} hubUrl={hubUrl} hubToken={hubToken} uploadRes={uploadRes} busy={busy}
            onHubUrlChange={setHubUrl} onHubTokenChange={setHubToken}
            onUpload={() => void runAction(async () => setUploadRes(await onUploadToHub(hubUrl, hubToken, packRes.archive_base64)))}
          />
        )}
      </div>
    </div>
  );
}
