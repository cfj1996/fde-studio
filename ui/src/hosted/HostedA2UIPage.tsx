import { useMemo, useState, type FormEvent } from 'react';
import {
  A2UIFormPanel,
  A2UIViewRenderer,
  type A2UIViewActionPayload,
  type ValueSetQueryParams,
} from '@fde/a2ui-kit';
import '@fde/a2ui-kit/styles.css';
import { AlertTriangle, RefreshCw } from 'lucide-react';
import { HostedConfirmCard } from './HostedConfirmCard';
import { HostedHistoryList } from './HostedHistoryList';
import {
  HostedDisambiguateCard,
  HostedExecutionBanner,
  HostedLoginCard,
  HostedOAuthPrompt,
} from './HostedSubCards';
import {
  HostedSessionApi,
  type HostedSessionMessage,
  type HostedSessionState,
} from './hostedSessionApi';
import { useHostedSession } from './useHostedSession';
import './hosted.css';

export interface HostedA2UIPageProps {
  api?: HostedSessionApi;
  debounceMs?: number;
}

function findLatestMessage(
  messages: HostedSessionMessage[],
  kind: HostedSessionMessage['kind'],
): HostedSessionMessage | null {
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    if (messages[i].kind === kind) return messages[i];
  }
  return null;
}

function HostedLaunchCard({ onLaunch }: { onLaunch: (packId: string) => void }) {
  const [packId, setPackId] = useState('');
  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (packId.trim()) onLaunch(packId.trim());
  };
  return (
    <section className="h5-card">
      <h2 className="h5-card-title">打开托管业务视图</h2>
      <p className="h5-card-desc">请通过含 session_id 或 pack_id 的业务链接访问，或输入能力包标识直接发起会话。</p>
      <form className="h5-launch-form" onSubmit={handleSubmit}>
        <label className="h5-field">
          <span>能力包 ID（pack_id）</span>
          <input
            type="text"
            placeholder="例如：kp-mall"
            value={packId}
            onChange={(e) => setPackId(e.target.value)}
          />
        </label>
        <button type="submit" className="h5-btn-primary h5-btn-full" disabled={!packId.trim()}>
          进入业务视图
        </button>
      </form>
    </section>
  );
}

interface HostedSessionBodyProps {
  session: HostedSessionState;
  api: HostedSessionApi;
  busy: boolean;
  debounceMs: number;
  confirmingToken: string | null;
  needsOAuth: boolean;
  onStartOAuth: () => void;
  onPatchDraft: (rev: number, aspect: string, vals: Record<string, unknown>) => Promise<number | void>;
  onPatchRows: (rev: number, patches: import('@fde/a2ui-kit').DraftRowPatch[]) => Promise<number | void>;
  onFinishDraft: () => Promise<void>;
  onConfirmToken: (token: string) => Promise<void>;
  onSendAction: (req: {
    content: string;
    trigger_op_id?: string;
    prefill?: Record<string, unknown>;
    select_candidate_id?: string;
  }) => Promise<void>;
}

function HostedSessionBody({
  session,
  api,
  busy,
  debounceMs,
  confirmingToken,
  needsOAuth,
  onStartOAuth,
  onPatchDraft,
  onPatchRows,
  onFinishDraft,
  onConfirmToken,
  onSendAction,
}: HostedSessionBodyProps) {
  const messages = session.messages ?? [];
  const latestViewMsg = findLatestMessage(messages, 'a2ui_view');
  const latestConfirmMsg = findLatestMessage(messages, 'confirm_diff');
  const latestReportMsg = findLatestMessage(messages, 'execution_report');
  const latestDisambiguateMsg = findLatestMessage(messages, 'disambiguate');
  const lastMsg = messages[messages.length - 1] ?? null;
  const activeConfirmMsg =
    latestConfirmMsg &&
    ((!latestConfirmMsg.confirm_executed && !latestConfirmMsg.confirm_superseded) ||
      lastMsg?.id === latestConfirmMsg.id)
      ? latestConfirmMsg
      : null;

  const activeIds = new Set<string>(
    [latestViewMsg?.id, activeConfirmMsg?.id, latestReportMsg?.id, latestDisambiguateMsg?.id].filter(
      (id): id is string => Boolean(id),
    ),
  );

  const handleViewAction = (payload: A2UIViewActionPayload) => {
    void onSendAction({
      content: payload.label,
      trigger_op_id: payload.opId,
      prefill: payload.prefill,
    });
  };

  return (
    <>
      {needsOAuth && <HostedOAuthPrompt busy={busy} onAuthorize={onStartOAuth} />}
      {latestReportMsg?.execution_report && (
        <HostedExecutionBanner
          report={latestReportMsg.execution_report}
          busy={busy}
          onTriggerRecommendation={(opId, title) =>
            void onSendAction({ content: title, trigger_op_id: opId })
          }
        />
      )}
      {latestDisambiguateMsg?.candidates && latestDisambiguateMsg.candidates.length > 0 && (
        <HostedDisambiguateCard
          candidates={latestDisambiguateMsg.candidates}
          busy={busy}
          onSelect={(id, label) => void onSendAction({ content: label, select_candidate_id: id })}
        />
      )}
      {latestViewMsg?.a2ui_view && (
        <section className="h5-card" data-testid="hosted-view-section">
          <A2UIViewRenderer view={latestViewMsg.a2ui_view} onAction={handleViewAction} />
        </section>
      )}
      {session.a2ui_form && (
        <section className="h5-card" data-testid="hosted-form-section">
          <A2UIFormPanel
            form={session.a2ui_form}
            busy={busy}
            debounceMs={debounceMs}
            onPatchDraft={onPatchDraft}
            onPatchRows={onPatchRows}
            onFinishDraft={onFinishDraft}
            onQueryValueSet={(q: ValueSetQueryParams) => api.queryValueSet(session.session_id, q)}
            onUploadMedia={(ch: string, file: File) => api.uploadMedia(session.session_id, ch, file)}
          />
        </section>
      )}
      {activeConfirmMsg?.confirm && (
        <HostedConfirmCard
          confirm={activeConfirmMsg.confirm}
          superseded={activeConfirmMsg.confirm_superseded}
          executed={activeConfirmMsg.confirm_executed}
          confirming={confirmingToken === activeConfirmMsg.confirm.confirm_token}
          onConfirm={onConfirmToken}
        />
      )}
      <HostedHistoryList messages={messages} excludeIds={activeIds} />
    </>
  );
}

export function HostedA2UIPage({ api: providedApi, debounceMs = 150 }: HostedA2UIPageProps) {
  const api = useMemo(() => providedApi ?? new HostedSessionApi(), [providedApi]);
  const state = useHostedSession(api);
  const needsOAuth = Boolean(state.oauthReconnect || state.session?.oauth_required);

  return (
    <div className="h5-shell" data-testid="hosted-a2ui-page">
      <header className="h5-topbar">
        <div className="h5-brand">
          <span className="h5-brand-title">
            {state.session?.pack_id || state.params.packId || 'FDE View'}
          </span>
          {state.session?.pack_version && (
            <span className="h5-meta-tag">v{state.session.pack_version}</span>
          )}
        </div>
        {state.session && (
          <button
            type="button"
            className="h5-btn-secondary"
            disabled={state.loading || state.busy}
            onClick={() =>
              void state.loadSession({ ...state.params, sessionId: state.session!.session_id })
            }
          >
            <RefreshCw size={14} aria-hidden="true" />
            <span>刷新</span>
          </button>
        )}
      </header>

      <main className="h5-container">
        {state.alertMsg && (
          <div className="h5-alert" role="alert">
            <AlertTriangle size={15} aria-hidden="true" />
            <span>{state.alertMsg}</span>
          </div>
        )}
        {state.authRequired && (
          <HostedLoginCard busy={state.busy} error={state.loginError} onSubmit={state.login} />
        )}
        {!state.authRequired && state.loading && !state.session && (
          <div className="h5-loading">正在加载业务视图…</div>
        )}
        {!state.authRequired &&
          !state.loading &&
          !state.session &&
          !state.params.sessionId &&
          !state.params.packId && (
            <HostedLaunchCard
              onLaunch={(packId) =>
                state.setParams({
                  sessionId: '',
                  packId,
                  opId: '',
                  oauthCode: '',
                  oauthState: '',
                  oauthIss: '',
                })
              }
            />
          )}
        {!state.authRequired && !state.session && state.oauthReconnect && (
          <HostedOAuthPrompt busy={state.busy} onAuthorize={() => void state.startOAuth()} />
        )}
        {!state.authRequired && state.session && (
          <HostedSessionBody
            session={state.session}
            api={api}
            busy={state.busy}
            debounceMs={debounceMs}
            confirmingToken={state.confirmingToken}
            needsOAuth={needsOAuth}
            onStartOAuth={() => void state.startOAuth()}
            onPatchDraft={state.patchDraft}
            onPatchRows={state.patchRows}
            onFinishDraft={state.finishDraft}
            onConfirmToken={state.confirmDraft}
            onSendAction={state.sendAction}
          />
        )}
      </main>
    </div>
  );
}
