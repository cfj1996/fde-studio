import { A2UIViewRenderer, type A2UIViewActionPayload } from '@fde/a2ui-kit';
import {
  AlertCircle,
  CheckCircle2,
  KeyRound,
  ListChecks,
  MessageSquareText,
  Sparkles,
} from 'lucide-react';
import type {
  BizSessionMessage,
  DisambiguateCandidate,
  ExecutionReport,
  FallbackPrompt,
} from '../../api/bizSessionTypes';
import { ConfirmDiffCard } from './ConfirmDiffCard';

export interface MessageCardListProps {
  messages: BizSessionMessage[];
  confirmingToken?: string | null;
  onAuthorizeOAuth: () => void;
  onSelectCandidate: (candidateId: string, label: string) => void;
  onQuickReply: (text: string) => void;
  onConfirmToken: (confirmToken: string) => void;
  onTriggerRecommendation: (opId: string, title: string) => void;
  onTriggerViewAction?: (payload: A2UIViewActionPayload) => void;
}

function OAuthPromptCard({ onAuthorize }: { onAuthorize: () => void }) {
  return (
    <div className="biz-card biz-card-oauth" data-testid="oauth-prompt-card">
      <div className="biz-card-head">
        <KeyRound size={15} aria-hidden="true" />
        <strong>需要业务平台 OAuth 授权</strong>
      </div>
      <p className="biz-card-desc">请先完成个人身份 OAuth 2.1 授权（令牌仅存服务端 BFF），再继续业务查询或写入。</p>
      <button type="button" className="biz-btn-primary" onClick={onAuthorize}>
        去授权 / 重新授权
      </button>
    </div>
  );
}

function DisambiguateCard({
  candidates,
  onSelect,
}: {
  candidates: DisambiguateCandidate[];
  onSelect: (id: string, label: string) => void;
}) {
  return (
    <div className="biz-card biz-card-disambiguate" data-testid="disambiguate-card">
      <div className="biz-card-head">
        <ListChecks size={15} aria-hidden="true" />
        <strong>请选择目标对象（同名消歧）</strong>
      </div>
      <div className="biz-candidate-list">
        {candidates.map((cand) => (
          <button
            key={cand.id}
            type="button"
            className="biz-candidate-btn"
            onClick={() => onSelect(cand.id, cand.label)}
          >
            <div className="biz-candidate-label">{cand.label}</div>
            <div className="biz-candidate-fields">
              {Object.entries(cand.fields ?? {}).map(([k, v]) => (
                <span key={k} className="biz-meta-tag">{k}: {v}</span>
              ))}
            </div>
          </button>
        ))}
      </div>
    </div>
  );
}

function FallbackQuestionCard({
  prompt,
  onQuickReply,
}: {
  prompt: FallbackPrompt;
  onQuickReply: (text: string) => void;
}) {
  return (
    <div className="biz-card biz-card-fallback" data-testid="fallback-question-card">
      <div className="biz-card-head">
        <MessageSquareText size={15} aria-hidden="true" />
        <strong>纯对话逐项补参 · {prompt.title}</strong>
      </div>
      {prompt.hint && <p className="biz-card-desc">{prompt.hint}</p>}
      {prompt.options && prompt.options.length > 0 && (
        <div className="biz-chip-list">
          {prompt.options.map((opt) => (
            <button key={opt} type="button" className="biz-chip-btn" onClick={() => onQuickReply(opt)}>
              {opt}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

function ExecutionReportCard({
  report,
  onTrigger,
}: {
  report: ExecutionReport;
  onTrigger: (opId: string, title: string) => void;
}) {
  return (
    <div className="biz-card biz-card-report" data-testid="execution-report-card">
      <div className="biz-card-head">
        <CheckCircle2 size={15} aria-hidden="true" />
        <strong>执行结果：{report.status}</strong>
        <span className={`biz-pill ${report.readback_verified ? 'is-success' : 'is-warn'}`}>
          {report.readback_verified ? '回读已核实' : '回读待确认'}
        </span>
      </div>
      <ul className="biz-step-list">
        {report.steps.map((step) => (
          <li key={`${step.aspect}-${step.op_id}`} className="biz-step-item">
            <span>{step.op_id}</span>
            <span className="biz-meta-tag">{step.status}</span>
          </li>
        ))}
      </ul>
      {report.recommendations && report.recommendations.length > 0 && (
        <div className="biz-recommend-bar">
          <div className="biz-recommend-title">
            <Sparkles size={13} aria-hidden="true" />
            <span>推荐下一步</span>
          </div>
          <div className="biz-chip-list">
            {report.recommendations.map((rec) => {
              const label = rec.title || rec.reason || rec.op_id;
              return (
                <button
                  key={rec.id}
                  type="button"
                  className="biz-chip-btn"
                  onClick={() => onTrigger(rec.op_id, label)}
                >
                  {label}
                </button>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}

export function MessageCardList({
  messages,
  confirmingToken,
  onAuthorizeOAuth,
  onSelectCandidate,
  onQuickReply,
  onConfirmToken,
  onTriggerRecommendation,
  onTriggerViewAction,
}: MessageCardListProps) {
  return (
    <div className="biz-message-list" data-testid="biz-message-list">
      {messages.map((msg) => (
        <article key={msg.id} className={`biz-msg is-${msg.role}`}>
          <div className={`biz-bubble is-${msg.role}${msg.kind === 'error' ? ' is-error' : ''}`}>
            {msg.kind === 'error' && <AlertCircle size={14} aria-hidden="true" />}
            <span>{msg.content}</span>
          </div>
          {msg.kind === 'oauth_prompt' && <OAuthPromptCard onAuthorize={onAuthorizeOAuth} />}
          {msg.kind === 'disambiguate' && msg.candidates && msg.candidates.length > 0 && (
            <DisambiguateCard candidates={msg.candidates} onSelect={onSelectCandidate} />
          )}
          {msg.kind === 'fallback_question' && msg.fallback_prompt && (
            <FallbackQuestionCard prompt={msg.fallback_prompt} onQuickReply={onQuickReply} />
          )}
          {msg.kind === 'confirm_diff' && msg.confirm && (
            <ConfirmDiffCard
              confirm={msg.confirm}
              superseded={msg.confirm_superseded}
              executed={msg.confirm_executed}
              confirming={confirmingToken === msg.confirm.confirm_token}
              onConfirm={onConfirmToken}
            />
          )}
          {msg.kind === 'execution_report' && msg.execution_report && (
            <ExecutionReportCard report={msg.execution_report} onTrigger={onTriggerRecommendation} />
          )}
          {msg.kind === 'a2ui_view' && msg.a2ui_view && (
            <div className="biz-card biz-card-a2ui-view" data-testid="a2ui-view-card">
              <A2UIViewRenderer view={msg.a2ui_view} onAction={onTriggerViewAction} />
            </div>
          )}
        </article>
      ))}
    </div>
  );
}
