import { useEffect, useState } from 'react';
import type { StudioAuthSession } from '../../auth/studioAuth';
import { getPublishableEnvironments } from '../client/envStore';
import type {
  HubReleaseRequest,
  HubUploadResult,
  OAuthConformanceReport,
  PackBuildResponse,
  ProjectEnvironmentProfile,
  RescanReport,
  TestRunResponse,
  ValidateResponse,
} from '../bizPackStudioTypes';
import { PublishApprovalBanner } from './PublishApprovalBanner';

export interface PublishAndRescanModalProps {
  open: boolean;
  packDir: string;
  unresolvedConflicts: number;
  environments: ProjectEnvironmentProfile[];
  hubSession?: StudioAuthSession | null;
  onClose: () => void;
  onJumpToConflicts: () => void;
  onOpenEnvManager: () => void;
  onValidate: () => Promise<ValidateResponse>;
  onRescan: (sourceRoot?: string) => Promise<RescanReport>;
  onRunTests: (runOnline: boolean) => Promise<TestRunResponse>;
  onRunOAuth: (discoveryUrl: string, baseUrl: string, clientId: string) => Promise<OAuthConformanceReport>;
  onBuildPack: () => Promise<PackBuildResponse>;
  onUploadToHub: (
    hubUrl: string,
    authToken: string,
    archiveBase64: string,
    targetEnv?: ProjectEnvironmentProfile,
    opts?: { autoDeploy?: boolean; releaseNotes?: string },
  ) => Promise<HubUploadResult>;
  onListReleaseRequests?: (
    hubUrl: string,
    authToken: string,
    packId: string,
    envId?: string,
  ) => Promise<HubReleaseRequest[]>;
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
          <strong>Step 1 静态校验：{validateRes.publishable ? '可发布 ✓' : '未通过 ✕'}</strong>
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
        </div>
      )}
    </div>
  );
}

interface PackOutputPanelProps {
  packRes: PackBuildResponse;
  environments: ProjectEnvironmentProfile[];
  selectedEnvId: string;
  hubSession?: StudioAuthSession | null;
  hubUrl: string;
  hubToken: string;
  autoDeploy: boolean;
  releaseNotes: string;
  uploadRes: HubUploadResult | null;
  busy: boolean;
  onSelectEnv: (envId: string) => void;
  onOpenEnvManager: () => void;
  onHubUrlChange: (v: string) => void;
  onHubTokenChange: (v: string) => void;
  onAutoDeployChange: (v: boolean) => void;
  onReleaseNotesChange: (v: string) => void;
  onUpload: () => void;
  onListReleaseRequests?: PublishAndRescanModalProps['onListReleaseRequests'];
}

function PackOutputPanel({
  packRes, environments, selectedEnvId, hubSession, hubUrl, hubToken, autoDeploy, releaseNotes,
  uploadRes, busy, onSelectEnv, onOpenEnvManager, onHubUrlChange, onHubTokenChange,
  onAutoDeployChange, onReleaseNotesChange, onUpload, onListReleaseRequests,
}: PackOutputPanelProps) {
  const publishable = getPublishableEnvironments(environments);
  const selectedEnv = publishable.find((e) => e.id === selectedEnvId) ?? null;
  const hasBreaking = packRes.diff.some((d) => d.breaking);
  const isProdTarget = selectedEnv?.kind === 'prod';

  return (
    <div className="sub-card step-panel" data-testid="publish-pack-result">
      <div className="inline-header">
        <strong>Step 2–3 已签发签名包：<code className="mono">{packRes.filename}</code></strong>
        <span className="pill pill-ok">SHA-256: {packRes.bundle_sha256.slice(0, 12)}… ({packRes.size_bytes} B)</span>
      </div>
      {hasBreaking && (
        <div className="notice-warn small">
          检测到破坏性变更（Breaking Change）：上传入库后，企业管理员在 Hub 发布时需进行二次确认。
        </div>
      )}
      <div className="action-list">
        {packRes.diff.map((d, i) => (
          <div key={`${d.id}-${i}`} className="catalog-item small">
            <span><span className="op-badge">{d.action}</span><code className="mono">{d.kind}:{d.id}</code> — {d.reason}</span>
            <span className={`pill ${d.breaking ? 'pill-danger' : 'pill-info'}`}>{d.breaking ? 'Breaking' : '兼容'}</span>
          </div>
        ))}
      </div>
      <div className="step-panel">
        <label>
          发布目标环境（禁止选择本地环境）
          <select
            aria-label="发布目标环境"
            data-testid="publish-env-select"
            value={selectedEnv?.id ?? ''}
            onChange={(e) => onSelectEnv(e.target.value)}
          >
            {publishable.length === 0 && <option value="">暂无可发布环境（请先新增非本地环境）</option>}
            {environments.map((env) => (
              <option key={env.id} value={env.id} disabled={env.kind === 'local'}>
                {env.name}{env.kind === 'local' ? '（本地环境，禁止发布）' : ` (${env.kind})`}
              </option>
            ))}
          </select>
        </label>
        {publishable.length === 0 && (
          <div className="notice-warn small" data-testid="publish-no-target-env">
            本地环境仅用于调试，禁止用于发布。请先添加一个测试 / 预发 / 生产环境。
            <button type="button" className="btn-secondary btn-sm" style={{ marginLeft: 8 }} onClick={onOpenEnvManager}>+ 添加发布环境</button>
          </div>
        )}
        {selectedEnv && !isProdTarget && (
          <label className="small" style={{ display: 'flex', alignItems: 'center', gap: 6, marginTop: 6 }}>
            <input type="checkbox" checked={autoDeploy} onChange={(e) => onAutoDeployChange(e.target.checked)} />
            <span>上传后自动部署到 {selectedEnv.name}（{selectedEnv.kind} 轨道，免切 Hub）</span>
          </label>
        )}
        {isProdTarget && (
          <div className="muted small" style={{ marginTop: 6 }}>
            生产环境（prod）仅支持上传入库，需企业管理员在 FDE 中台「业务包详情」审批发布。
          </div>
        )}
      </div>
      <label>
        发布说明（Release Notes）
        <input type="text" placeholder="简要说明本次变更内容（随版本入库展示）" value={releaseNotes} onChange={(e) => onReleaseNotesChange(e.target.value)} />
      </label>
      {hubSession ? (
        <div className="notice-ok small" data-testid="publish-session-reused">
          已自动复用登录会话（{hubSession.user?.email ?? hubSession.hubUrl}），无需手填令牌
        </div>
      ) : (
        <div className="form-grid-2">
          <label>Hub 上传地址<input type="text" className="mono" value={hubUrl} onChange={(e) => onHubUrlChange(e.target.value)} /></label>
          <label>发布者令牌（离线模式回退）<input type="password" placeholder="Hub Bearer Token" value={hubToken} onChange={(e) => onHubTokenChange(e.target.value)} /></label>
        </div>
      )}
      <div className="button-strip">
        <button type="button" disabled={busy || !selectedEnv} onClick={onUpload}>一键上传至 Hub</button>
        <a className="btn-secondary btn-sm" download={packRes.filename} href={`data:application/octet-stream;base64,${packRes.archive_base64}`}>导出 .fdepack 文件</a>
      </div>
      {uploadRes && (
        <>
          <div className="notice-ok small" data-testid="publish-upload-result">
            {uploadRes.message}（{uploadRes.packId} v{uploadRes.version}）
          </div>
          <PublishApprovalBanner
            uploadRes={uploadRes}
            hubUrl={hubSession?.hubUrl || hubUrl}
            authToken={hubSession?.accessToken || hubToken}
            envId={selectedEnv?.kind}
            onListReleaseRequests={onListReleaseRequests}
          />
        </>
      )}
    </div>
  );
}

function ConflictBlockerBanner({ count, onJump }: { count: number; onJump: () => void }) {
  if (count <= 0) return null;
  return (
    <div className="prod-block-banner" role="alert" data-testid="publish-conflict-blocker">
      <strong>发布已阻断：存在 {count} 条未裁决的代码-文档冲突</strong>
      <p>所有冲突必须在「待决冲突」人工裁决清零后，方可签发签名 `.fdepack`。</p>
      <button type="button" className="btn-secondary btn-sm top-gap" onClick={onJump}>前往裁决冲突</button>
    </div>
  );
}

export function PublishAndRescanModal({
  open, packDir, unresolvedConflicts, environments, hubSession, onClose, onJumpToConflicts, onOpenEnvManager,
  onValidate, onRescan, onRunTests, onRunOAuth, onBuildPack, onUploadToHub, onListReleaseRequests,
}: PublishAndRescanModalProps) {
  const publishable = getPublishableEnvironments(environments);
  const [selectedEnvId, setSelectedEnvId] = useState(publishable[0]?.id ?? '');
  const [sourceRoot, setSourceRoot] = useState('');
  const [hubUrl, setHubUrl] = useState(hubSession?.hubUrl || publishable[0]?.hubUrl || 'http://127.0.0.1/hub/api');
  const [hubToken, setHubToken] = useState(hubSession?.accessToken || '');
  const [autoDeploy, setAutoDeploy] = useState(true);
  const [releaseNotes, setReleaseNotes] = useState('');
  const [validateRes, setValidateRes] = useState<ValidateResponse | null>(null);
  const [rescanRes, setRescanRes] = useState<RescanReport | null>(null);
  const [testRes, setTestRes] = useState<TestRunResponse | null>(null);
  const [oauthRes, setOAuthRes] = useState<OAuthConformanceReport | null>(null);
  const [packRes, setPackRes] = useState<PackBuildResponse | null>(null);
  const [uploadRes, setUploadRes] = useState<HubUploadResult | null>(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!open) return;
    const valid = publishable.find((e) => e.id === selectedEnvId) ?? publishable[0];
    setSelectedEnvId(valid?.id ?? '');
    setHubUrl(hubSession?.hubUrl || valid?.hubUrl || 'http://127.0.0.1/hub/api');
    if (hubSession?.accessToken) setHubToken(hubSession.accessToken);
    setAutoDeploy(valid?.kind === 'test');
    // Step 1: automatic pre-flight validation on open (zero extra clicks)
    void onValidate().then(setValidateRes).catch(() => {});
  }, [environments, open, hubSession]);

  if (!open) return null;

  async function runAction(fn: () => Promise<void>) {
    setBusy(true); setError('');
    try { await fn(); } catch (err) { setError(err instanceof Error ? err.message : '操作执行失败'); }
    finally { setBusy(false); }
  }

  function handleSelectEnv(envId: string) {
    setSelectedEnvId(envId);
    const chosen = publishable.find((e) => e.id === envId);
    if (chosen?.hubUrl && !hubSession?.hubUrl) setHubUrl(chosen.hubUrl);
    setAutoDeploy(chosen?.kind === 'test');
  }

  const targetEnv = publishable.find((e) => e.id === selectedEnvId);
  const oauthBase = targetEnv?.baseUrl || environments[0]?.baseUrl || '';

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label="校验、重扫与发布">
      <div className="modal-panel">
        <div className="card-header-row">
          <div><h3>三步极简发布：自动预检 → 签发制品 → 上传 Hub</h3><p className="muted small mono">{packDir}</p></div>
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
          <button
            type="button"
            className="btn-secondary btn-sm"
            disabled={busy || !oauthBase}
            onClick={() => void runAction(async () => setOAuthRes(await onRunOAuth(`${oauthBase.replace(/\/+$/, '')}/.well-known/oauth-authorization-server`, oauthBase, 'fde-studio')))}
          >
            OAuth 2.1 六项自检
          </button>
          <button
            type="button"
            disabled={busy || unresolvedConflicts > 0 || (validateRes !== null && !validateRes.publishable)}
            onClick={() => void runAction(async () => {
              const res = await onBuildPack();
              setPackRes(res);
              if (!releaseNotes && res.diff.length > 0) {
                setReleaseNotes(res.diff.slice(0, 3).map((d) => `${d.action} ${d.id}`).join('；'));
              }
            })}
          >
            签发签名 .fdepack
          </button>
        </div>
        {error && <div className="notice-danger small">{error}</div>}
        <GateChecksSummary validateRes={validateRes} testRes={testRes} oauthRes={oauthRes} rescanRes={rescanRes} />
        {packRes && (
          <PackOutputPanel
            packRes={packRes} environments={environments} selectedEnvId={selectedEnvId}
            hubSession={hubSession} hubUrl={hubUrl} hubToken={hubToken}
            autoDeploy={autoDeploy} releaseNotes={releaseNotes} uploadRes={uploadRes} busy={busy}
            onSelectEnv={handleSelectEnv}
            onOpenEnvManager={() => { onClose(); onOpenEnvManager(); }}
            onHubUrlChange={setHubUrl} onHubTokenChange={setHubToken}
            onAutoDeployChange={setAutoDeploy} onReleaseNotesChange={setReleaseNotes}
            onUpload={() => void runAction(async () => setUploadRes(await onUploadToHub(
              hubSession?.hubUrl || hubUrl,
              hubSession?.accessToken || hubToken,
              packRes.archive_base64,
              targetEnv,
              { autoDeploy: targetEnv?.kind !== 'prod' && autoDeploy, releaseNotes },
            )))}
            onListReleaseRequests={onListReleaseRequests}
          />
        )}
      </div>
    </div>
  );
}
