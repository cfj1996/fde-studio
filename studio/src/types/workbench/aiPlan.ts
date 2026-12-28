/**
 * Intent-driven AI map planning, company LLM gateway tiers, and Tree-sitter
 * 3-hop code call chain contracts (mirrors Rust `llm::types` & `code_graph::types`).
 */

export type ThinkingLevel = 'low' | 'medium' | 'high';
export type LlmConnectionMode = 'hub_gateway' | 'ollama_local' | 'deterministic_only';

export interface LlmConnectionConfig {
  mode: LlmConnectionMode;
  hubUrl?: string;
  accessToken?: string;
  ollamaUrl?: string;
  ollamaModel?: string;
  thinkingLevel: ThinkingLevel;
}

export interface MapPlanRequest {
  packDir: string;
  sourceIds?: string[];
  userIntent: string;
  llm: LlmConnectionConfig;
  verifyLowConfidenceEdges: boolean;
}

export interface PlannedDomainSummary {
  domainId: string;
  title: string;
  capabilityCount: number;
}

export interface PlannedCapabilityDraft {
  nodeId: string;
  domainId: string;
  domainTitle?: string;
  moduleId: string;
  moduleTitle?: string;
  title: string;
  subtitle?: string | null;
  factIds: string[];
  role: 'query' | 'save' | 'rule' | string;
  readbackFactId?: string | null;
  guardrailHints: string[];
}

export interface PlannedEdgeDraft {
  fromNodeId: string;
  toNodeId: string;
  title: string;
  reason?: string | null;
}

export interface MapPlanPreview {
  modeUsed: LlmConnectionMode | string;
  thinkingLevel: ThinkingLevel | string;
  userIntent: string;
  matchedFactsCount: number;
  graphSymbolsCount: number;
  alignedRoutesCount: number;
  verifiedEdgesCount: number;
  rejectedEdgesCount: number;
  isExistingMap: boolean;
  domains: PlannedDomainSummary[];
  capabilities: PlannedCapabilityDraft[];
  edges: PlannedEdgeDraft[];
  warnings: string[];
}

export interface ApplyPlanResult {
  createdNodes: number;
  createdEdges: number;
  proposalsCreated: number;
  appliedMode: string;
}

export interface CallChainNode {
  symbolId: string;
  sourceId?: string;
  kind: string;
  name: string;
  qualifiedName: string;
  filePath: string;
  startLine: number;
  hop: number;
  confidence: 'high' | 'low' | 'verified' | 'rejected' | string;
  edgeKind: string;
  httpMethod?: string | null;
  httpPath?: string | null;
  alignedFactTitle?: string | null;
}

export interface NodeCallChainResponse {
  nodeId: string;
  entrySymbols: CallChainNode[];
  chain: CallChainNode[];
  totalSymbolsInGraph: number;
  lowConfidenceCount: number;
}
