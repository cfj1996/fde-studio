/**
 * Tenant & Project Workspace types (contracts/tauri-ipc.md §1).
 */

import type { ViewportState } from './map';

export type TopEntryTab = 'projects' | 'global_kb';

export interface TenantProfile {
  tenantId: string;
  tenantName: string;
  hubUrl: string;
  role?: 'tenant_admin' | 'operator' | 'auditor' | 'fde_developer' | 'member';
  displayName?: string;
  offline?: boolean;
}

export interface ProjectCardSummary {
  projectId: string;
  tenantId: string;
  name: string;
  namespace: string;
  packDir: string;
  description?: string;
  sourceCount: number;
  sourceSummary?: string;
  litCount: number;
  totalCount: number;
  pendingProposalCount: number;
  latestReleaseVersion?: string | null;
  readOnly?: boolean;
  updatedAt: string;
}

export interface CreateProjectInput {
  tenantId: string;
  name: string;
  namespace: string;
  packDir: string;
  templateId?: string;
  description?: string;
}

export interface OpenProjectResult {
  project: ProjectCardSummary;
  viewport: ViewportState;
}

export interface ImportArchiveInput {
  tenantId: string;
  archivePath: string;
  mode: 'readonly_preview' | 'fork_new';
  targetDir?: string;
  newName?: string;
}

export interface ImportArchiveResult {
  project: ProjectCardSummary;
  readOnly: boolean;
  viewport: ViewportState;
}
