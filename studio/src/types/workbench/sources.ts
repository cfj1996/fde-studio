/**
 * Multimodal sources, local inspection, MCP probing, unmapped facts, and 3-Way Diff types
 * (contracts/tauri-ipc.md §3).
 */

export type SourceKind =
  | 'openapi'
  | 'mcp_dev'
  | 'code_repo'
  | 'doc_file'
  | 'image'
  | 'pack_kb'
  | 'global_kb_ref';

export type SourceStatus = 'ready' | 'indexing' | 'paused' | 'error';

import type { EffectiveSourceRole, SourceRole } from './recognition';

export interface SourceRecord {
  sourceId: string;
  kind: SourceKind;
  name: string;
  locator: string;
  digest: string;
  baseRevision?: number | null;
  status: SourceStatus;
  errorMessage?: string | null;
  factCount: number;
  lastSyncedAt: string;
  activeJobId?: string | null;
  role?: SourceRole;
  effectiveRole?: EffectiveSourceRole;
}

export type SourcesDrawerTab = 'local' | 'remote' | 'mcp' | 'traffic' | 'ai_plan';

export interface LocalPathInspection {
  path: string;
  name: string;
  isDir: boolean;
  detectedKind: SourceKind;
  summary: string;
}

export type McpTransport = 'http' | 'stdio';

export interface McpProbeInput {
  transport: McpTransport;
  endpoint?: string;
  command?: string;
  args?: string[];
  headers?: Record<string, string>;
  bearerToken?: string;
  env?: Record<string, string>;
  timeoutSecs?: number;
}

export interface McpDiscoveredTool {
  name: string;
  description?: string;
}

export interface McpProbeResult {
  ok: boolean;
  serverName?: string;
  toolsCount: number;
  resourcesCount: number;
  tools: McpDiscoveredTool[];
  error?: string;
}

export type IngestionJobStatus =
  | 'queued'
  | 'running'
  | 'paused'
  | 'completed'
  | 'cancelled'
  | 'failed';

export interface IngestionProgressEvent {
  jobId: string;
  sourceId: string;
  status: IngestionJobStatus;
  processed: number;
  total: number;
  currentItem?: string;
}

export type SourceFactType =
  | 'endpoint'
  | 'rpc_method'
  | 'mcp_tool'
  | 'mcp_resource'
  | 'rule_chunk'
  | 'table_dict'
  | 'visual_flow'
  | 'ui_form_hint'
  | 'entity_schema';

export interface SourceFactView {
  factId: string;
  sourceId: string;
  factType: SourceFactType;
  title: string;
  anchor?: string | null;
  digest: string;
  payload: Record<string, unknown>;
  mappedCount: number;
  ignored: boolean;
}

export interface UnmappedFactsPage {
  items: SourceFactView[];
  total: number;
}

export type ProposalKind = 'added' | 'modified' | 'removed' | 'conflict';
export type ProposalStatus = 'pending' | 'accepted' | 'rejected';
export type ProposalResolutionAction = 'accept' | 'reject' | 'keep_manual' | 'move_unmapped';

export interface ChangeProposalView {
  proposalId: string;
  sourceId: string;
  domainId: string;
  kind: ProposalKind;
  targetType: 'node' | 'edge' | 'fact' | 'guardrail' | string;
  targetId: string;
  fieldPath?: string | null;
  summary: string;
  beforeValue?: unknown;
  proposedValue?: unknown;
  manualLocked: boolean;
  status: ProposalStatus;
  createdAt: string;
}

export interface GenerateOrDiffResult {
  createdNodes: number;
  proposalSummary: {
    added: number;
    modified: number;
    removed: number;
    conflict: number;
  };
}
