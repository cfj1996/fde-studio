/**
 * Typed HTTP client for FDE Hub Multi-Tenant Company Knowledge Base API.
 * 1:1 aligned with specs/004-studio-map-workbench/contracts/hub-kb-api.md
 * and hub/internal/control/api.go.
 */

import type { StudioAuthClient } from '../auth/studioAuth';
import type { GlobalKBOverridePolicy, PermissionRequirement } from '../types/packContract';
import type {
  GlobalKnowledgeDoc,
  GlobalKnowledgeDraft,
  GlobalKnowledgeImpact,
} from '../types/workbench';

export interface CreateKnowledgeDraftPayload {
  doc_id: string;
  base_revision: number;
  title: string;
  category: string;
  override_policy: GlobalKBOverridePolicy;
  content: string;
  required_permissions: PermissionRequirement;
  data_scopes: string[];
  change_note: string;
}

export interface UpsertKnowledgeDocPayload {
  title: string;
  scope?: 'global' | 'pack';
  category: string;
  override_policy: GlobalKBOverridePolicy;
  content: string;
  required_permissions: PermissionRequirement;
  data_scopes: string[];
}

export class HubKnowledgeApiError extends Error {
  readonly status: number;
  readonly body: unknown;

  constructor(message: string, status: number, body?: unknown) {
    super(message);
    this.name = 'HubKnowledgeApiError';
    this.status = status;
    this.body = body;
  }
}

export class HubKnowledgeClient {
  private readonly authClient: StudioAuthClient;

  constructor(authClient: StudioAuthClient) {
    this.authClient = authClient;
  }

  private async requestJson<T>(path: string, init?: RequestInit): Promise<T> {
    const resp = await this.authClient.authFetch(path, init);
    const data = (await resp.json().catch(() => ({}))) as Record<string, unknown>;
    if (!resp.ok) {
      const msg =
        (typeof data.error === 'string' && data.error) ||
        (typeof (data.error as { message?: string } | undefined)?.message === 'string' &&
          (data.error as { message?: string }).message) ||
        `Hub Knowledge API error (${resp.status})`;
      throw new HubKnowledgeApiError(msg, resp.status, data);
    }
    return data as T;
  }

  async listDocs(params?: {
    scope?: 'global' | 'pack';
    category?: string;
    q?: string;
  }): Promise<{ docs: GlobalKnowledgeDoc[] }> {
    const search = new URLSearchParams();
    if (params?.scope) search.set('scope', params.scope);
    if (params?.category) search.set('category', params.category);
    if (params?.q) search.set('q', params.q);
    const qs = search.toString();
    return this.requestJson<{ docs: GlobalKnowledgeDoc[] }>(
      `/control/v1/knowledge/docs${qs ? `?${qs}` : ''}`,
      { method: 'GET' },
    );
  }

  async getImpact(docId: string): Promise<GlobalKnowledgeImpact> {
    return this.requestJson<GlobalKnowledgeImpact>(
      `/control/v1/knowledge/docs/${encodeURIComponent(docId)}/impact`,
      { method: 'GET' },
    );
  }

  async submitDraft(payload: CreateKnowledgeDraftPayload): Promise<GlobalKnowledgeDraft> {
    const raw = await this.requestJson<
      GlobalKnowledgeDraft & { draft?: GlobalKnowledgeDraft }
    >('/control/v1/knowledge/drafts', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    return raw.draft ?? raw;
  }

  async listDrafts(status?: 'pending' | 'approved' | 'rejected'): Promise<{ drafts: GlobalKnowledgeDraft[] }> {
    const qs = status ? `?status=${encodeURIComponent(status)}` : '';
    return this.requestJson<{ drafts: GlobalKnowledgeDraft[] }>(
      `/control/v1/knowledge/drafts${qs}`,
      { method: 'GET' },
    );
  }

  async approveDraft(
    draftId: string,
    body: { review_comment?: string; force_overwrite_if_stale?: boolean } = {},
  ): Promise<{ doc: GlobalKnowledgeDoc; draft: GlobalKnowledgeDraft }> {
    return this.requestJson<{ doc: GlobalKnowledgeDoc; draft: GlobalKnowledgeDraft }>(
      `/control/v1/knowledge/drafts/${encodeURIComponent(draftId)}/approve`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          review_comment: body.review_comment ?? '',
          force_overwrite_if_stale: Boolean(body.force_overwrite_if_stale),
        }),
      },
    );
  }

  async rejectDraft(
    draftId: string,
    reviewComment: string,
  ): Promise<{ draft_id: string; status: 'rejected' }> {
    return this.requestJson<{ draft_id: string; status: 'rejected' }>(
      `/control/v1/knowledge/drafts/${encodeURIComponent(draftId)}/reject`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ review_comment: reviewComment }),
      },
    );
  }

  async upsertDocDirect(
    docId: string,
    payload: UpsertKnowledgeDocPayload,
  ): Promise<GlobalKnowledgeDoc> {
    return this.requestJson<GlobalKnowledgeDoc>(
      `/control/v1/knowledge/docs/${encodeURIComponent(docId)}`,
      {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ...payload, scope: payload.scope ?? 'global' }),
      },
    );
  }
}
