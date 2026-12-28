import { useEffect, useMemo, useState } from 'react';
import type { StudioAuthSession } from '../auth/studioAuth';
import {
  HubKnowledgeApiError,
  type CreateKnowledgeDraftPayload,
  type HubKnowledgeClient,
  type UpsertKnowledgeDocPayload,
} from '../ipc/hubKnowledgeClient';
import type { KnowledgeDocSpec } from '../types/packContract';
import type {
  GlobalKnowledgeDoc,
  GlobalKnowledgeDraft,
  GlobalKnowledgeImpact,
  ProjectCardSummary,
  TenantProfile,
  TopEntryTab,
} from '../types/workbench';

const SEED_GLOBAL_DOCS: Record<string, GlobalKnowledgeDoc[]> = {
  tenant_acme: [
    {
      doc_id: 'refund-compliance-2026',
      tenant_id: 'tenant_acme',
      scope: 'global',
      category: 'compliance',
      override_policy: 'locked',
      title: '退款合规红线（2026 版）',
      revision: 5,
      content: '## §1 单笔退款上限\n单笔退款不得超过 ¥1000，超过 ¥500 需财务审批。',
      required_permissions: { connector_id: 'order-api', match: 'ALL', keys: ['order:refund'] },
      data_scopes: ['store_ids'],
      anchors: ['section-1'],
      updated_by: 'admin@acme.internal',
      updated_at: '2026-12-28T09:00:00Z',
    },
  ],
  tenant_nova: [
    {
      doc_id: 'wms-stock-safety',
      tenant_id: 'tenant_nova',
      scope: 'global',
      category: 'workflow',
      override_policy: 'overridable',
      title: '仓储安全库存补货指引',
      revision: 2,
      content: '## §1 补货建议\n临期商品优先触发促销折扣。',
      required_permissions: { connector_id: 'wms-api', match: 'ALL', keys: ['stock:read'] },
      data_scopes: ['warehouse_ids'],
      anchors: ['section-1'],
      updated_by: 'admin@nova.internal',
      updated_at: '2026-12-28T08:30:00Z',
    },
  ],
};

export interface UseGlobalKnowledgeControllerParams {
  activeTenant: TenantProfile;
  activeEntry: TopEntryTab;
  authSession: StudioAuthSession | null;
  kbClient: HubKnowledgeClient;
  projects: ProjectCardSummary[];
  activeProjectName?: string;
}

export function useGlobalKnowledgeController({
  activeTenant,
  activeEntry,
  authSession,
  kbClient,
  projects,
  activeProjectName,
}: UseGlobalKnowledgeControllerParams) {
  const [globalDocsByTenant, setGlobalDocsByTenant] =
    useState<Record<string, GlobalKnowledgeDoc[]>>(SEED_GLOBAL_DOCS);
  const [globalDraftsByTenant, setGlobalDraftsByTenant] = useState<
    Record<string, GlobalKnowledgeDraft[]>
  >({});
  const [kbApiError, setKbApiError] = useState<string | null>(null);

  useEffect(() => {
    if (!authSession || activeEntry !== 'global_kb') return;
    let cancelled = false;
    setKbApiError(null);
    (async () => {
      try {
        const [docsRes, draftsRes] = await Promise.all([
          kbClient.listDocs({ scope: 'global' }),
          kbClient.listDrafts('pending'),
        ]);
        if (cancelled) return;
        setGlobalDocsByTenant((prev) => ({ ...prev, [activeTenant.tenantId]: docsRes.docs ?? [] }));
        setGlobalDraftsByTenant((prev) => ({
          ...prev,
          [activeTenant.tenantId]: draftsRes.drafts ?? [],
        }));
      } catch (err) {
        if (!cancelled && err instanceof HubKnowledgeApiError) {
          setKbApiError(`[HTTP ${err.status}] ${err.message}`);
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [authSession, activeEntry, kbClient, activeTenant.tenantId]);

  const currentGlobalDocs = useMemo(
    () => globalDocsByTenant[activeTenant.tenantId] ?? [],
    [globalDocsByTenant, activeTenant.tenantId],
  );
  const currentGlobalDrafts = useMemo(
    () => globalDraftsByTenant[activeTenant.tenantId] ?? [],
    [globalDraftsByTenant, activeTenant.tenantId],
  );

  const impacts = useMemo<Record<string, GlobalKnowledgeImpact>>(() => {
    const out: Record<string, GlobalKnowledgeImpact> = {};
    for (const doc of currentGlobalDocs) {
      out[doc.doc_id] = {
        doc_id: doc.doc_id,
        live_revision: doc.revision,
        override_policy: doc.override_policy,
        references: projects.slice(0, 2).map((p) => ({
          pack_id: `${p.namespace}-pack`,
          pack_version: p.latestReleaseVersion || '0.0.0-draft',
          base_revision: Math.max(1, doc.revision - 1),
          stale: doc.revision > 1,
          capabilities: [`${p.namespace}.core`],
        })),
      };
    }
    return out;
  }, [currentGlobalDocs, projects]);

  const upsertLocalDoc = (doc: GlobalKnowledgeDoc) => {
    setGlobalDocsByTenant((prev) => {
      const list = prev[activeTenant.tenantId] ?? [];
      const exists = list.some((d) => d.doc_id === doc.doc_id);
      return {
        ...prev,
        [activeTenant.tenantId]: exists
          ? list.map((d) => (d.doc_id === doc.doc_id ? doc : d))
          : [doc, ...list],
      };
    });
  };

  const submitDraft = async (input: CreateKnowledgeDraftPayload) => {
    setKbApiError(null);
    if (authSession) {
      try {
        const created = await kbClient.submitDraft(input);
        setGlobalDraftsByTenant((prev) => ({
          ...prev,
          [activeTenant.tenantId]: [created, ...(prev[activeTenant.tenantId] ?? [])],
        }));
        return;
      } catch (err) {
        if (err instanceof HubKnowledgeApiError) {
          const msg = `[HTTP ${err.status}] ${err.message}`;
          setKbApiError(msg);
          throw new Error(msg);
        }
      }
    }
    const draft: GlobalKnowledgeDraft = {
      draft_id: `kbd_${Date.now()}`,
      tenant_id: activeTenant.tenantId,
      ...input,
      status: 'pending',
      submitted_by: authSession?.user?.email || activeTenant.displayName || 'dev@acme.internal',
      submitted_at: new Date().toISOString(),
    };
    setGlobalDraftsByTenant((prev) => ({
      ...prev,
      [activeTenant.tenantId]: [draft, ...(prev[activeTenant.tenantId] ?? [])],
    }));
  };

  const directPublish = async (input: UpsertKnowledgeDocPayload & { doc_id: string }) => {
    setKbApiError(null);
    if (authSession) {
      try {
        upsertLocalDoc(await kbClient.upsertDocDirect(input.doc_id, input));
        return;
      } catch (err) {
        if (err instanceof HubKnowledgeApiError) {
          const msg = `[HTTP ${err.status}] ${err.message}`;
          setKbApiError(msg);
          throw new Error(msg);
        }
      }
    }
    const existing = currentGlobalDocs.find((d) => d.doc_id === input.doc_id);
    upsertLocalDoc({
      doc_id: input.doc_id,
      tenant_id: activeTenant.tenantId,
      scope: 'global',
      category: input.category,
      override_policy: input.override_policy,
      title: input.title,
      revision: (existing?.revision ?? 0) + 1,
      content: input.content,
      required_permissions: input.required_permissions,
      data_scopes: input.data_scopes,
      anchors: existing?.anchors ?? ['section-1'],
      updated_by: authSession?.user?.email || activeTenant.displayName || 'admin@acme.internal',
      updated_at: new Date().toISOString(),
    });
  };

  const approveDraft = async (draftId: string, comment: string) => {
    setKbApiError(null);
    if (authSession) {
      try {
        const res = await kbClient.approveDraft(draftId, { review_comment: comment });
        setGlobalDraftsByTenant((prev) => ({
          ...prev,
          [activeTenant.tenantId]: (prev[activeTenant.tenantId] ?? []).map((d) =>
            d.draft_id === draftId ? res.draft : d,
          ),
        }));
        upsertLocalDoc(res.doc);
        return;
      } catch (err) {
        if (err instanceof HubKnowledgeApiError) {
          const liveRev = (err.body as { live_revision?: number } | undefined)?.live_revision;
          const msg =
            err.status === 409 && liveRev !== undefined
              ? `[HTTP 409] 草稿基线已过期（当前线上版本 rev.${liveRev}）：${err.message}`
              : `[HTTP ${err.status}] ${err.message}`;
          setKbApiError(msg);
          throw new Error(msg);
        }
      }
    }
    const target = currentGlobalDrafts.find((d) => d.draft_id === draftId);
    if (!target) return;
    setGlobalDraftsByTenant((prev) => ({
      ...prev,
      [activeTenant.tenantId]: (prev[activeTenant.tenantId] ?? []).map((d) =>
        d.draft_id === draftId
          ? {
              ...d,
              status: 'approved',
              reviewed_by: activeTenant.displayName || 'admin',
              reviewed_at: new Date().toISOString(),
              review_comment: comment,
            }
          : d,
      ),
    }));
    const existing = currentGlobalDocs.find((d) => d.doc_id === target.doc_id);
    upsertLocalDoc({
      doc_id: target.doc_id,
      tenant_id: activeTenant.tenantId,
      scope: 'global',
      category: target.category,
      override_policy: target.override_policy,
      title: target.title,
      revision: (existing?.revision ?? 0) + 1,
      content: target.content,
      required_permissions: target.required_permissions,
      data_scopes: target.data_scopes,
      anchors: existing?.anchors ?? ['section-1'],
      updated_by: activeTenant.displayName || 'admin',
      updated_at: new Date().toISOString(),
    });
  };

  const rejectDraft = async (draftId: string, comment: string) => {
    setKbApiError(null);
    if (authSession) {
      try {
        await kbClient.rejectDraft(draftId, comment);
      } catch (err) {
        if (err instanceof HubKnowledgeApiError) {
          const msg = `[HTTP ${err.status}] ${err.message}`;
          setKbApiError(msg);
          throw new Error(msg);
        }
      }
    }
    setGlobalDraftsByTenant((prev) => ({
      ...prev,
      [activeTenant.tenantId]: (prev[activeTenant.tenantId] ?? []).map((d) =>
        d.draft_id === draftId
          ? {
              ...d,
              status: 'rejected',
              reviewed_by: activeTenant.displayName || 'admin',
              reviewed_at: new Date().toISOString(),
              review_comment: comment,
            }
          : d,
      ),
    }));
  };

  const promoteToGlobalKb = async (doc: KnowledgeDocSpec) => {
    const draft: GlobalKnowledgeDraft = {
      draft_id: `kbd_${Date.now()}`,
      tenant_id: activeTenant.tenantId,
      doc_id: doc.doc_id,
      base_revision: 0,
      title: doc.title || doc.doc_id,
      category: 'general',
      override_policy: 'overridable',
      content: doc.content ?? '',
      required_permissions: doc.required_permissions,
      data_scopes: doc.data_scopes ?? [],
      change_note: `由项目「${activeProjectName ?? ''}」专属知识一键提升`,
      status: 'pending',
      submitted_by: authSession?.user?.email || activeTenant.displayName || 'dev@local',
      submitted_at: new Date().toISOString(),
    };
    setGlobalDraftsByTenant((prev) => ({
      ...prev,
      [activeTenant.tenantId]: [draft, ...(prev[activeTenant.tenantId] ?? [])],
    }));
  };

  return {
    currentGlobalDocs,
    currentGlobalDrafts,
    impacts,
    kbApiError,
    submitDraft,
    directPublish,
    approveDraft,
    rejectDraft,
    promoteToGlobalKb,
  };
}
