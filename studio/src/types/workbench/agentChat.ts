/**
 * Canonical TypeScript contracts for Agent-First Studio Chat & Local LLM Settings
 * (1:1 aligned with Rust Tauri IPC #32: `agent_chat_turn`, `llm_settings_get`, `llm_settings_set`).
 */
import type {
  IncrementalInvalidationResponse,
  LiveVerifyCapabilityResponse,
  PreflightSevenGatesResponse,
} from './ir';
import type {
  EnrollmentProposalEnvelope,
  ProposalToolTraceItem,
} from './enrollment';

export type AgentChatIntent =
  | 'enroll_module'
  | 'revise_proposal'
  | 'modify_policy'
  | 'live_verify'
  | 'check_drift'
  | 'preflight_release'
  | 'need_staging_auth'
  | 'general_help';

export type AgentActionCardKind =
  | 'enrollment_proposal'
  | 'policy_diff'
  | 'live_verify_result'
  | 'staging_auth_prompt'
  | 'drift_summary'
  | 'release_readiness'
  | 'none';

export interface AgentPolicyChangeItem {
  field: string;
  before?: string | null;
  after: string;
}

export interface AgentPolicyDiffCardData {
  capabilityId: string;
  yamlPath: string;
  summary: string;
  changes: AgentPolicyChangeItem[];
}

export interface AgentLiveVerifyCardData {
  capabilityId: string;
  capabilityName: string;
  response: LiveVerifyCapabilityResponse;
}

export interface AgentStagingAuthPromptData {
  capabilityId?: string | null;
  connectorIds: string[];
  reason: string;
}

export interface AgentReleaseReadinessData {
  version: string;
  capabilityIds: string[];
  preflight: PreflightSevenGatesResponse;
}

export interface AgentActionCard {
  kind: AgentActionCardKind;
  proposalEnvelope?: EnrollmentProposalEnvelope | null;
  policyDiff?: AgentPolicyDiffCardData | null;
  liveVerify?: AgentLiveVerifyCardData | null;
  stagingAuthPrompt?: AgentStagingAuthPromptData | null;
  drift?: IncrementalInvalidationResponse | null;
  release?: AgentReleaseReadinessData | null;
}

export type LocalLlmMode =
  | 'deterministic_only'
  | 'hub_gateway'
  | 'openai_compatible'
  | 'ollama_local';

export interface LocalLlmSettingsView {
  mode: LocalLlmMode;
  baseUrl?: string | null;
  model?: string | null;
  thinkingLevel: string;
  hasApiKey: boolean;
  apiKeyMasked?: string | null;
}

export interface LocalLlmSettingsInput {
  mode: LocalLlmMode;
  baseUrl?: string;
  apiKey?: string;
  clearApiKey?: boolean;
  model?: string;
  thinkingLevel?: string;
}

export interface AgentChatTurnRequest {
  packDir: string;
  message: string;
  activeProposalId?: string;
  activeModuleId?: string;
  llm?: Record<string, unknown>;
}

export interface AgentChatResponse {
  reply: string;
  intent: AgentChatIntent;
  toolTrace: ProposalToolTraceItem[];
  card: AgentActionCard;
  suggestedPrompts: string[];
}
