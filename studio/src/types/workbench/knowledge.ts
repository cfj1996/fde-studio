/**
 * Company Global Knowledge Base types (contracts/hub-kb-api.md).
 */

import type { GlobalKBOverridePolicy, PermissionRequirement } from '../packContract';

export interface GlobalKnowledgeDoc {
  doc_id: string;
  tenant_id: string;
  scope: 'global' | 'pack';
  category: string;
  override_policy: GlobalKBOverridePolicy;
  title: string;
  revision: number;
  content: string;
  required_permissions: PermissionRequirement;
  data_scopes: string[];
  anchors: string[];
  updated_by: string;
  updated_at: string;
}

export interface GlobalKnowledgeDraft {
  draft_id: string;
  tenant_id: string;
  doc_id: string;
  base_revision: number;
  title: string;
  category: string;
  override_policy: GlobalKBOverridePolicy;
  content: string;
  required_permissions: PermissionRequirement;
  data_scopes: string[];
  change_note: string;
  status: 'pending' | 'approved' | 'rejected';
  submitted_by: string;
  submitted_at: string;
  reviewed_by?: string | null;
  reviewed_at?: string | null;
  review_comment?: string | null;
}

export interface GlobalKnowledgeImpactRef {
  pack_id: string;
  pack_version: string;
  base_revision: number;
  stale: boolean;
  capabilities: string[];
}

export interface GlobalKnowledgeImpact {
  doc_id: string;
  live_revision: number;
  override_policy: GlobalKBOverridePolicy;
  references: GlobalKnowledgeImpactRef[];
}
