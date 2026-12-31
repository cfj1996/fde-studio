import { useState, type FormEvent } from 'react';
import {
  A2UIFormPanel,
  A2UIViewRenderer,
  type A2UIViewActionPayload,
  type DraftRowPatch,
  type UploadMediaResult,
  type ValueSetQueryParams,
  type ValueSetQueryResult,
} from '@fde/a2ui-kit';
import '@fde/a2ui-kit/styles.css';
import type {
  LocalEnvView,
  SimTraceStep,
  SimulateTurnRequest,
  SimulateTurnResponse,
  SimulateUploadRequest,
  SimulateValueSetRequest,
} from '../bizPackStudioTypes';
import { toSimulateValueSetRequest } from '../client/simulateAssetsClient';

export interface OpsSimulatorDrawerProps {
  packDir: string;
  localEnv: LocalEnvView;
  open: boolean;
  fullscreen: boolean;
  inline?: boolean;
  onToggleOpen: () => void;
  onToggleFullscreen: () => void;
  onOpenLocalEnv: () => void;
  onSimulateTurn: (req: SimulateTurnRequest) => Promise<SimulateTurnResponse>;
  onSimulateValueSet?: (req: SimulateValueSetRequest) => Promise<ValueSetQueryResult>;
  onSimulateUpload?: (req: SimulateUploadRequest, file: File) => Promise<UploadMediaResult>;
}

interface SimChatItem { id: string; role: 'ops' | 'agent'; text: string; }

function TracePanel({ trace }: { trace: SimTraceStep[] }) {
  return (
    <div className="sub-card step-panel" aria-label="引擎执行轨迹">
      <div className="inline-header">
        <strong className="small">透明引擎执行轨迹（{trace.length} 步）</strong>
        <span className="muted small">权限裁剪 → 草稿合表 → FlowLang 规则求值 → 差异确认 → HTTP → 回读</span>
      </div>
      {trace.length === 0 ? (
        <p className="muted small">发起一次运营对话后，此处实时展示引擎每一步内部决策与校验。</p>
      ) : (
        <div className="trace-step-list">
          {trace.map((step, i) => (
            <div key={`${step.stage}-${i}`} className={`sub-card small ${step.status === 'ok' ? 'gate-pass' : step.status === 'warn' ? 'gate-warn' : 'gate-fail'}`}>
              <div className="inline-header" style={{ marginBottom: 4 }}>
                <strong>{i + 1}. {step.stage}</strong>
                <span className={`pill ${step.status === 'ok' ? 'pill-ok' : step.status === 'warn' ? 'pill-warn' : 'pill-danger'}`}>{step.status}</span>
              </div>
              <div className="muted">{step.summary}</div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

interface SimPreviewPanelProps {
  lastResp: SimulateTurnResponse | null;
  busy: boolean;
  onPatchDraft: (expectedRevision: number, sectionAspect: string, values: Record<string, unknown>) => Promise<number | void>;
  onPatchRows: (expectedRevision: number, patches: DraftRowPatch[]) => Promise<number | void>;
  onFinishDraft: () => Promise<void> | void;
  onConfirmExecute: (token: string) => void;
  onViewAction: (payload: A2UIViewActionPayload) => void;
  onQueryValueSet?: (params: ValueSetQueryParams) => Promise<ValueSetQueryResult>;
  onUploadMedia?: (channelId: string, file: File) => Promise<UploadMediaResult>;
}

function SimPreviewPanel({
  lastResp, busy, onPatchDraft, onPatchRows, onFinishDraft, onConfirmExecute, onViewAction, onQueryValueSet, onUploadMedia,
}: SimPreviewPanelProps) {
  if (!lastResp) return null;
  return (
    <div className="step-panel">
      {lastResp.a2ui_view && (
        <div className="sub-card step-panel" data-testid="sim-a2ui-view">
          <A2UIViewRenderer view={lastResp.a2ui_view} onAction={onViewAction} />
        </div>
      )}
      {lastResp.raw_a2ui_form ? (
        <div className="sub-card step-panel" data-testid="sim-a2ui-form">
          <A2UIFormPanel
            form={lastResp.raw_a2ui_form}
            busy={busy}
            debounceMs={200}
            onPatchDraft={onPatchDraft}
            onPatchRows={onPatchRows}
            onFinishDraft={onFinishDraft}
            onQueryValueSet={onQueryValueSet}
            onUploadMedia={onUploadMedia}
          />
        </div>
      ) : lastResp.a2ui_form ? (
        <div className="sub-card step-panel" data-testid="sim-a2ui-form">
          <div className="inline-header">
            <strong className="small">A2UI 合表预览：{lastResp.a2ui_form.title}</strong>
            <button type="button" className="btn-secondary btn-sm" disabled={busy} onClick={() => void onFinishDraft()}>完成填写</button>
          </div>
          {lastResp.a2ui_form.sections.map((sec) => (
            <div key={sec.aspect} className="bound-box small">
              <strong>{sec.title}</strong> <code className="mono muted">({sec.aspect})</code>
              <div className="muted">字段：{sec.fields.join('、')}</div>
            </div>
          ))}
        </div>
      ) : null}
      {lastResp.confirm && (
        <div className="sub-card single-write-card step-panel" data-testid="sim-confirm-card">
          <div className="inline-header">
            <strong className="small">差异确认卡：{lastResp.confirm.title}</strong>
            <span className="pill pill-warn">写操作强制真人确认</span>
          </div>
          <div className="action-list">
            {lastResp.confirm.diffs.map((d, i) => (
              <div key={`${d.field}-${i}`} className="catalog-item small mono">
                <strong>{d.field}</strong>
                <span>{d.before} → <strong>{d.after}</strong></span>
              </div>
            ))}
          </div>
          <button type="button" disabled={busy} onClick={() => onConfirmExecute(lastResp.confirm!.confirm_token)}>确认保存</button>
        </div>
      )}
      {lastResp.execution_report && (
        <div className={`sub-card small ${lastResp.execution_report.status === 'succeeded' ? 'notice-ok' : 'notice-danger'}`} data-testid="sim-execution-report">
          <strong>执行结果：{lastResp.execution_report.status === 'succeeded' ? '提交成功' : '执行失败'}</strong>
          <div>回读校验：{lastResp.execution_report.readback_ok ? '回读校验 ✓' : '回读不一致 ✕'}</div>
          {lastResp.execution_report.http_calls.map((c, i) => <div key={i} className="mono">{c}</div>)}
        </div>
      )}
    </div>
  );
}

interface SimChatColumnProps {
  messages: SimChatItem[];
  input: string;
  busy: boolean;
  lastResp: SimulateTurnResponse | null;
  onInputChange: (v: string) => void;
  onSend: (e: FormEvent) => void;
  onQuickPrompt: (message: string, label: string) => void;
  onPatchDraft: (expectedRevision: number, sectionAspect: string, values: Record<string, unknown>) => Promise<number | void>;
  onPatchRows: (expectedRevision: number, patches: DraftRowPatch[]) => Promise<number | void>;
  onFinishDraft: () => Promise<void> | void;
  onConfirmExecute: (token: string) => void;
  onViewAction: (payload: A2UIViewActionPayload) => void;
  onQueryValueSet?: (params: ValueSetQueryParams) => Promise<ValueSetQueryResult>;
  onUploadMedia?: (channelId: string, file: File) => Promise<UploadMediaResult>;
}

function SimChatColumn(p: SimChatColumnProps) {
  return (
    <div className="step-panel">
      <div className="button-strip">
        <button type="button" className="btn-secondary btn-sm" disabled={p.busy} onClick={() => p.onQuickPrompt('帮我补齐热卖手冲礼盒的会员等级价，VIP 设为 99，SVIP 设为 89', '场景 1：补齐热卖手冲礼盒的 VIP/SVIP 等级价')}>
          场景 1：补齐等级价
        </button>
        <button type="button" className="btn-secondary btn-sm" disabled={p.busy} onClick={() => p.onQuickPrompt('帮我创建新商品「秋季限定手冲礼盒」，原价 129 并配置 VIP 价 99', '场景 2：创建商品并带等级价')}>
          场景 2：创建商品并带等级价
        </button>
      </div>
      <div className="sub-card action-list" style={{ maxHeight: 160, overflowY: 'auto' }}>
        {p.messages.length === 0 ? (
          <span className="muted small">以真实运营口吻发消息或点击上方快捷场景，验证合表、差异确认卡与引擎轨迹。</span>
        ) : p.messages.map((m) => (
          <div key={m.id} className="small"><strong>{m.role === 'ops' ? '运营' : '助理'}：</strong>{m.text}</div>
        ))}
      </div>
      <form onSubmit={p.onSend} className="input-row">
        <input type="text" placeholder="输入运营指令，例如：把该商品的 VIP 价调为 99..." value={p.input} onChange={(e) => p.onInputChange(e.target.value)} />
        <button type="submit" className="btn-sm" disabled={p.busy || !p.input.trim()}>发送</button>
      </form>
      <SimPreviewPanel
        lastResp={p.lastResp}
        busy={p.busy}
        onPatchDraft={p.onPatchDraft}
        onPatchRows={p.onPatchRows}
        onFinishDraft={p.onFinishDraft}
        onConfirmExecute={p.onConfirmExecute}
        onViewAction={p.onViewAction}
        onQueryValueSet={p.onQueryValueSet}
        onUploadMedia={p.onUploadMedia}
      />
    </div>
  );
}

export function OpsSimulatorDrawer({
  packDir, localEnv, open, fullscreen, inline = false,
  onToggleOpen, onToggleFullscreen, onOpenLocalEnv, onSimulateTurn, onSimulateValueSet, onSimulateUpload,
}: OpsSimulatorDrawerProps) {
  const [input, setInput] = useState('');
  const [messages, setMessages] = useState<SimChatItem[]>([]);
  const [sessionId, setSessionId] = useState<string | undefined>(undefined);
  const [lastResp, setLastResp] = useState<SimulateTurnResponse | null>(null);
  const [trace, setTrace] = useState<SimTraceStep[]>([]);
  const [busy, setBusy] = useState(false);

  const [msgSeq, setMsgSeq] = useState(0);

  async function runTurn(reqPatch: Partial<SimulateTurnRequest>, userLabel?: string): Promise<SimulateTurnResponse> {
    setBusy(true);
    const seq = msgSeq + 1;
    setMsgSeq(seq + 1);
    if (userLabel) setMessages((prev) => [...prev, { id: `u_${Date.now()}_${seq}`, role: 'ops', text: userLabel }]);
    try {
      const resp = await onSimulateTurn({
        pack_dir: packDir, session_id: sessionId, message: reqPatch.message ?? '',
        base_url: localEnv.baseUrl || undefined, context_params: localEnv.contextDefaults, ...reqPatch,
      });
      setSessionId(resp.session_id); setLastResp(resp); setTrace(resp.trace);
      setMessages((prev) => [...prev, { id: `a_${Date.now()}_${seq + 1}`, role: 'agent', text: resp.reply }]);
      return resp;
    } finally { setBusy(false); }
  }

  function handleSend(e: FormEvent) {
    e.preventDefault();
    if (!input.trim()) return;
    const text = input.trim();
    setInput('');
    void runTurn({ message: text }, text);
  }

  const handlePatchDraft = async (_rev: number, sectionAspect: string, values: Record<string, unknown>) => {
    const resp = await runTurn({ draft_patch: { section_aspect: sectionAspect, values } });
    return resp.raw_a2ui_form?.revision;
  };

  const handlePatchRows = async (_rev: number, patches: DraftRowPatch[]) => {
    const resp = await runTurn({ draft_patch: { patches } });
    return resp.raw_a2ui_form?.revision;
  };

  const handleQueryValueSet = onSimulateValueSet
    ? (params: ValueSetQueryParams) =>
        onSimulateValueSet(
          toSimulateValueSetRequest(packDir, params, {
            sessionId,
            baseUrl: localEnv.baseUrl,
            contextParams: localEnv.contextDefaults,
          }),
        )
    : undefined;

  const handleUploadMedia = onSimulateUpload
    ? (channelId: string, file: File) =>
        onSimulateUpload(
          {
            pack_dir: packDir,
            session_id: sessionId,
            base_url: localEnv.baseUrl || undefined,
            context_params: localEnv.contextDefaults,
            channel_id: channelId,
            filename: file.name,
          },
          file,
        )
    : undefined;

  const chatCol = (
    <SimChatColumn
      messages={messages} input={input} busy={busy} lastResp={lastResp}
      onInputChange={setInput} onSend={handleSend}
      onQuickPrompt={(msg, label) => void runTurn({ message: msg }, label)}
      onPatchDraft={handlePatchDraft}
      onPatchRows={handlePatchRows}
      onFinishDraft={async () => { await runTurn({ message: '完成填写', finish_draft: true }, '完成表单填写'); }}
      onConfirmExecute={(token) => void runTurn({ message: lastResp?.confirm?.title || '确认保存', confirm_token: token }, '点击确认保存')}
      onViewAction={(payload) => void runTurn({ message: `${payload.label} (${payload.opId})` }, payload.label)}
      onQueryValueSet={handleQueryValueSet}
      onUploadMedia={handleUploadMedia}
    />
  );

  if (inline) {
    return (
      <section className="bp-inline-sim" aria-label="试跑验证工作区">
        <div className="inline-header">
          <div className="button-strip">
            <span className="pill pill-info">环境：{localEnv.baseUrl || '本地演示回退'}</span>
            <span className={`pill ${localEnv.hasToken ? 'pill-ok' : 'pill-warn'}`}>{localEnv.hasToken ? '钥匙串令牌已启用' : '无本地令牌'}</span>
            {Object.keys(localEnv.contextDefaults ?? {}).length > 0 && (
              <span className="pill">环境变量 {Object.keys(localEnv.contextDefaults).length} 项</span>
            )}
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onOpenLocalEnv}>切换 / 管理环境</button>
        </div>
        <div className="simulator-layout">{chatCol}<TracePanel trace={trace} /></div>
      </section>
    );
  }

  return (
    <section className={`bp-drawer ${open ? 'bp-drawer-open' : ''} ${fullscreen ? 'bp-drawer-fullscreen' : ''}`} aria-label="运营模拟抽屉">
      <div className="bp-drawer-bar">
        <div className="button-strip">
          <button type="button" className="btn-sm" onClick={onToggleOpen}>{open ? '收起运营模拟' : '展开运营模拟'}</button>
          <span className="pill pill-info">环境：{localEnv.baseUrl || '本地演示回退'}</span>
          <span className={`pill ${localEnv.hasToken ? 'pill-ok' : 'pill-warn'}`}>{localEnv.hasToken ? '钥匙串令牌已启用' : '无本地令牌'}</span>
        </div>
        <div className="button-strip">
          <button type="button" className="btn-secondary btn-sm" onClick={onOpenLocalEnv}>本地环境覆盖</button>
          {open && <button type="button" className="btn-secondary btn-sm" onClick={onToggleFullscreen}>{fullscreen ? '退出全屏' : '全屏'}</button>}
        </div>
      </div>
      {open && <div className="bp-drawer-body simulator-layout">{chatCol}<TracePanel trace={trace} /></div>}
    </section>
  );
}
