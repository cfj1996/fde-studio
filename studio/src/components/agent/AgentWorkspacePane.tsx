import React, { useState } from 'react';
import type {
  AgentActionCard,
  AgentChatResponse,
} from '../../types/workbench/agentChat';
import type {
  ColdCatalogSummary,
  ColdCatalogUnitView,
  EnrollmentProposalEnvelope,
  ProposalToolTraceItem,
  StagingAuthProfile,
} from '../../types/workbench/enrollment';
import type { IncludeDecision } from '../enrollment/ProposalCapabilityChecklist';
import { AgentWelcomeSection } from './AgentWelcomeSection';
import { AgentEnrollmentCard } from './AgentEnrollmentCard';
import { AgentStagingAuthCard } from './AgentStagingAuthCard';
import { AgentResultCards } from './AgentResultCards';

export interface AgentChatMessage {
  id: string;
  role: 'user' | 'assistant';
  text: string;
  toolTrace?: ProposalToolTraceItem[];
  card?: AgentActionCard;
  suggestedPrompts?: string[];
  accepted?: boolean;
}

export interface AgentWorkspacePaneProps {
  projectTitle: string;
  catalogSummary: ColdCatalogSummary | null;
  candidateUnits: ColdCatalogUnitView[];
  messages: AgentChatMessage[];
  busy: boolean;
  stagingProfile: StagingAuthProfile | null;
  onSendMessage: (text: string) => Promise<void> | void;
  onConfirmPostReadOnly: (proposalId: string, capabilityId: string, confirmed: boolean) => Promise<void> | void;
  onToggleInclude: (proposalId: string, decisions: IncludeDecision[]) => Promise<void> | void;
  onAcceptProposal: (envelope: EnrollmentProposalEnvelope, messageId: string) => Promise<void> | void;
  onSaveStagingAndRetry: (profile: StagingAuthProfile) => Promise<void> | void;
  onOpenFullEnrollmentDrawer: () => void;
  onTriggerRelease?: () => void;
}

/**
 * Cursor / Claude Code style Agent-First Center Workspace (Spec 008):
 * Centered scrollable conversation stream (`maxWidth: 820px`), compact inline Action Cards,
 * collapsed-by-default tool trace pills, and sticky bottom natural-language composer.
 */
export const AgentWorkspacePane: React.FC<AgentWorkspacePaneProps> = ({
  projectTitle,
  catalogSummary,
  candidateUnits,
  messages,
  busy,
  stagingProfile,
  onSendMessage,
  onConfirmPostReadOnly,
  onToggleInclude,
  onAcceptProposal,
  onSaveStagingAndRetry,
  onOpenFullEnrollmentDrawer,
  onTriggerRelease,
}) => {
  const [draft, setDraft] = useState('');
  const [expandedTraceIds, setExpandedTraceIds] = useState<Record<string, boolean>>({});

  const handleSubmit = async (e?: React.FormEvent) => {
    e?.preventDefault();
    const trimmed = draft.trim();
    if (!trimmed || busy) return;
    setDraft('');
    await onSendMessage(trimmed);
  };

  return (
    <main
      aria-label="Agent 对话工作台"
      data-testid="agent-workspace-pane"
      style={{
        flex: 1,
        minWidth: 0,
        minHeight: 0,
        display: 'flex',
        flexDirection: 'column',
        background: '#f8fafc',
        color: '#0f172a',
      }}
    >
      <div style={{ flex: 1, overflowY: 'auto', padding: '20px 20px 16px' }}>
        <div style={{ maxWidth: 820, margin: '0 auto', display: 'flex', flexDirection: 'column', gap: 16 }}>
          {messages.length === 0 ? (
            <AgentWelcomeSection
              projectTitle={projectTitle}
              catalogSummary={catalogSummary}
              candidateUnits={candidateUnits}
              busy={busy}
              onSelectStarter={(chip) => void onSendMessage(chip)}
            />
          ) : (
            messages.map((msg) => {
              const totalMs = (msg.toolTrace ?? []).reduce((acc, t) => acc + (t.durationMs || 0), 0);
              const traceOpen = Boolean(expandedTraceIds[msg.id]);
              return (
                <div
                  key={msg.id}
                  data-testid={`agent-msg-${msg.role}`}
                  style={{
                    display: 'flex',
                    flexDirection: 'column',
                    alignItems: msg.role === 'user' ? 'flex-end' : 'flex-start',
                    gap: 8,
                  }}
                >
                  {msg.role === 'assistant' && msg.toolTrace && msg.toolTrace.length > 0 && (
                    <div style={{ width: '100%' }}>
                      <button
                        type="button"
                        data-testid={`agent-trace-toggle-${msg.id}`}
                        onClick={() =>
                          setExpandedTraceIds((prev) => ({ ...prev, [msg.id]: !prev[msg.id] }))
                        }
                        style={{
                          background: '#ffffff',
                          color: '#475569',
                          border: '1px solid #e2e8f0',
                          borderRadius: 999,
                          padding: '2px 10px',
                          fontSize: 11.5,
                          cursor: 'pointer',
                        }}
                      >
                        🔎 已查证 {msg.toolTrace.length} 步 ({totalMs} ms) {traceOpen ? '▴' : '▾'}
                      </button>
                      {traceOpen && (
                        <div
                          data-testid={`agent-trace-body-${msg.id}`}
                          style={{
                            marginTop: 6,
                            padding: 8,
                            borderRadius: 8,
                            background: '#ffffff',
                            border: '1px solid #e2e8f0',
                            fontSize: 11.5,
                            color: '#334155',
                          }}
                        >
                          {msg.toolTrace.map((t) => (
                            <div key={`${t.step}-${t.toolName}`} className="mono" style={{ marginBottom: 3 }}>
                              #{t.step} {t.toolName} ({t.durationMs}ms) — {t.resultSummary}
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  )}

                  <div
                    style={{
                      maxWidth: msg.role === 'user' ? '78%' : '100%',
                      padding: msg.role === 'user' ? '10px 14px' : '12px 14px',
                      borderRadius: 12,
                      background: msg.role === 'user' ? '#2563eb' : '#ffffff',
                      color: msg.role === 'user' ? '#ffffff' : '#0f172a',
                      border: msg.role === 'user' ? 'none' : '1px solid #e2e8f0',
                      fontSize: 13.5,
                      lineHeight: 1.55,
                      whiteSpace: 'pre-wrap',
                    }}
                  >
                    {msg.text}
                  </div>

                  {msg.card && msg.card.kind !== 'none' && (
                    <div style={{ width: '100%' }}>
                      {msg.card.kind === 'enrollment_proposal' && msg.card.proposalEnvelope && (
                        <AgentEnrollmentCard
                          envelope={msg.card.proposalEnvelope}
                          accepted={msg.accepted}
                          busy={busy}
                          onConfirmPostReadOnly={onConfirmPostReadOnly}
                          onToggleInclude={onToggleInclude}
                          onAcceptProposal={(env) => onAcceptProposal(env, msg.id)}
                          onOpenFullDrawer={onOpenFullEnrollmentDrawer}
                        />
                      )}
                      {msg.card.kind === 'staging_auth_prompt' && msg.card.stagingAuthPrompt && (
                        <AgentStagingAuthCard
                          prompt={msg.card.stagingAuthPrompt}
                          currentProfile={stagingProfile}
                          busy={busy}
                          onSaveAndRetry={onSaveStagingAndRetry}
                        />
                      )}
                      <AgentResultCards card={msg.card} onTriggerRelease={onTriggerRelease} />
                    </div>
                  )}

                  {msg.role === 'assistant' && msg.suggestedPrompts && msg.suggestedPrompts.length > 0 && (
                    <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                      {msg.suggestedPrompts.map((sp, i) => (
                        <button
                          key={i}
                          type="button"
                          className="btn-secondary btn-sm"
                          disabled={busy}
                          onClick={() => void onSendMessage(sp)}
                          style={{ borderRadius: 999, fontSize: 11.5 }}
                        >
                          {sp}
                        </button>
                      ))}
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>
      </div>

      <form
        onSubmit={(e) => void handleSubmit(e)}
        style={{
          borderTop: '1px solid #e2e8f0',
          background: '#ffffff',
          padding: '12px 20px',
          flexShrink: 0,
        }}
      >
        <div style={{ maxWidth: 820, margin: '0 auto', display: 'flex', gap: 8, alignItems: 'center' }}>
          <input
            type="text"
            data-testid="agent-chat-input"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            placeholder="💬 直接告诉 Agent 你想做什么，例如：帮我收录商品管理的核心功能..."
            disabled={busy}
            style={{
              flex: 1,
              padding: '10px 12px',
              borderRadius: 10,
              border: '1px solid #cbd5e1',
              background: '#ffffff',
              color: '#0f172a',
              fontSize: 13.5,
            }}
          />
          <button
            type="submit"
            data-testid="agent-chat-send-btn"
            disabled={busy || !draft.trim()}
            style={{ padding: '10px 18px', borderRadius: 10, fontWeight: 600 }}
          >
            {busy ? '思考中...' : '发送'}
          </button>
        </div>
      </form>
    </main>
  );
};

export type { AgentChatResponse };
