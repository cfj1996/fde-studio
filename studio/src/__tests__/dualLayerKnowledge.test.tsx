import React, { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { GlobalKnowledgePage } from '../components/kb/GlobalKnowledgePage';
import { PackKnowledgeDrawer } from '../components/kb/PackKnowledgeDrawer';
import { StudioAuthClient, createMemoryCredentialStore } from '../auth/studioAuth';
import { HubKnowledgeClient } from '../ipc/hubKnowledgeClient';
import type { BusinessPack } from '../types/packContract';
import type {
  GlobalKnowledgeDoc,
  GlobalKnowledgeDraft,
  GlobalKnowledgeImpact,
  TenantProfile,
} from '../types/workbench';

const SAMPLE_DOCS: GlobalKnowledgeDoc[] = [
  {
    doc_id: 'refund-compliance-2026',
    tenant_id: 'tenant_acme',
    scope: 'global',
    category: 'compliance',
    override_policy: 'locked',
    title: '退款合规红线（2026）',
    revision: 5,
    content: '## §1 单笔退款不可超过 1000 元',
    required_permissions: { match: 'ALL', keys: ['order:refund'] },
    data_scopes: ['store_ids'],
    anchors: ['section-1'],
    updated_by: 'admin@acme.com',
    updated_at: '2026-12-28T10:00:00Z',
  },
];

const SAMPLE_IMPACTS: Record<string, GlobalKnowledgeImpact> = {
  'refund-compliance-2026': {
    doc_id: 'refund-compliance-2026',
    live_revision: 5,
    override_policy: 'locked',
    references: [
      {
        pack_id: 'mall-pack',
        pack_version: '1.0.0',
        base_revision: 4,
        stale: true,
        capabilities: ['mall.orders.refund'],
      },
    ],
  },
};

const SAMPLE_DRAFTS: GlobalKnowledgeDraft[] = [
  {
    draft_id: 'kbd_01',
    tenant_id: 'tenant_acme',
    doc_id: 'refund-compliance-2026',
    base_revision: 5,
    title: '退款合规红线（2026 补充版）',
    category: 'compliance',
    override_policy: 'locked',
    content: '补充虚拟卡券不可退',
    required_permissions: { match: 'ALL', keys: ['order:refund'] },
    data_scopes: ['store_ids'],
    change_note: '补充虚拟卡券条款',
    status: 'pending',
    submitted_by: 'dev@acme.com',
    submitted_at: '2026-12-28T11:00:00Z',
  },
];

describe('US6: GlobalKnowledgePage (D2 Role Enforcement & Impact) & PackKnowledgeDrawer (One-Click Promote)', () => {
  it('restricts fde_developer to draft submission only (no direct publish or approve), while allowing tenant_admin to publish & approve', async () => {
    const user = userEvent.setup();
    const onSubmitDraft = vi.fn();
    const onDirectPublish = vi.fn();
    const onApproveDraft = vi.fn();
    const onRejectDraft = vi.fn();

    const devTenant: TenantProfile = {
      tenantId: 'tenant_acme',
      tenantName: '星辰零售',
      hubUrl: 'https://hub.acme.internal',
      role: 'fde_developer',
    };

    const { rerender } = render(
      <GlobalKnowledgePage
        tenant={devTenant}
        docs={SAMPLE_DOCS}
        drafts={SAMPLE_DRAFTS}
        impacts={SAMPLE_IMPACTS}
        onSubmitDraft={onSubmitDraft}
        onDirectPublish={onDirectPublish}
        onApproveDraft={onApproveDraft}
        onRejectDraft={onRejectDraft}
      />,
    );

    // Impact sidebar shows referencing pack & stale warning
    expect(screen.getByTestId('kb-impact-ref-mall-pack')).toHaveTextContent('mall.orders.refund');
    expect(screen.getByTestId('kb-impact-ref-mall-pack')).toHaveTextContent('待同步');

    // Developer CANNOT see direct publish or draft approval buttons (D2 enforcement)
    expect(screen.queryByTestId('kb-direct-publish-btn')).toBeNull();
    expect(screen.queryByTestId('kb-approve-draft-kbd_01')).toBeNull();

    // Developer submits a draft
    await user.click(screen.getByTestId('kb-submit-draft-btn'));
    expect(onSubmitDraft).toHaveBeenCalledWith(
      expect.objectContaining({
        doc_id: 'refund-compliance-2026',
        override_policy: 'locked',
      }),
    );

    // Switch role to tenant_admin -> direct publish & approve buttons appear and work
    const adminTenant: TenantProfile = { ...devTenant, role: 'tenant_admin' };
    rerender(
      <GlobalKnowledgePage
        tenant={adminTenant}
        docs={SAMPLE_DOCS}
        drafts={SAMPLE_DRAFTS}
        impacts={SAMPLE_IMPACTS}
        onSubmitDraft={onSubmitDraft}
        onDirectPublish={onDirectPublish}
        onApproveDraft={onApproveDraft}
        onRejectDraft={onRejectDraft}
      />,
    );

    expect(screen.getByTestId('kb-direct-publish-btn')).toBeInTheDocument();
    await user.click(screen.getByTestId('kb-direct-publish-btn'));
    expect(onDirectPublish).toHaveBeenCalledTimes(1);

    await user.click(screen.getByTestId('kb-approve-draft-kbd_01'));
    expect(onApproveDraft).toHaveBeenCalledWith('kbd_01', expect.any(String));
  });

  it('binds global_kb_refs without copying body and promotes pack-exclusive knowledge doc to Global KB in one click', async () => {
    const user = userEvent.setup();
    const onPromote = vi.fn();

    const initialPack: BusinessPack = {
      manifest: { id: 'mall-pack', name: '商城', namespace: 'mall', version: '0.0.0-draft' },
      capabilities: { 'mall.orders.refund': { id: 'mall.orders.refund', name: '退款' } },
      knowledge_docs: {
        'mall-vip-rules': {
          doc_id: 'mall-vip-rules',
          title: 'VIP 客户通用退款规范',
          required_permissions: { match: 'ALL', keys: ['order:refund'] },
          content: '## §1 VIP 免审核额度',
          source_path: 'knowledge/mall-vip-rules.md',
        },
      },
      global_kb_refs: [],
    };

    const Wrapper: React.FC = () => {
      const [pack, setPack] = useState<BusinessPack>(initialPack);
      return (
        <div>
          <div data-testid="global-refs-count">{pack.global_kb_refs?.length ?? 0}</div>
          <div data-testid="pack-docs-count">{Object.keys(pack.knowledge_docs ?? {}).length}</div>
          <PackKnowledgeDrawer
            open
            pack={pack}
            globalDocs={SAMPLE_DOCS}
            onClose={vi.fn()}
            onChangePack={setPack}
            onPromoteToGlobalKb={onPromote}
          />
        </div>
      );
    };

    render(<Wrapper />);

    // Bind global KB doc into global_kb_refs
    await user.click(screen.getByTestId('bind-global-kb-refund-compliance-2026'));
    expect(screen.getByTestId('global-refs-count')).toHaveTextContent('1');

    // One-click promote pack-exclusive doc to Global KB -> moves to global_kb_refs & removes local copy
    await user.click(screen.getByTestId('promote-pack-kb-mall-vip-rules'));
    await waitFor(() => {
      expect(onPromote).toHaveBeenCalledWith(
        expect.objectContaining({ doc_id: 'mall-vip-rules' }),
      );
    });
    expect(screen.getByTestId('pack-docs-count')).toHaveTextContent('0');
    expect(screen.getByTestId('global-refs-count')).toHaveTextContent('2');
    expect(screen.getByTestId('pack-kb-promoted-notice')).toBeInTheDocument();
  });

  it('aligns HubKnowledgeClient endpoints and JSON payloads 1:1 with contracts/hub-kb-api.md', async () => {
    const auth = new StudioAuthClient(createMemoryCredentialStore());
    auth.connectWithToken('https://hub.acme.internal', 'fdetok_dev_123', 'tenant_acme');
    const client = new HubKnowledgeClient(auth);

    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ docs: SAMPLE_DOCS }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify(SAMPLE_IMPACTS['refund-compliance-2026']), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            draft_id: SAMPLE_DRAFTS[0].draft_id,
            status: 'pending',
            doc_id: SAMPLE_DRAFTS[0].doc_id,
            base_revision: SAMPLE_DRAFTS[0].base_revision,
            draft: SAMPLE_DRAFTS[0],
          }),
          { status: 201, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ doc: SAMPLE_DOCS[0], draft: { ...SAMPLE_DRAFTS[0], status: 'approved' } }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ error: 'stale base_revision', live_revision: 6 }),
          { status: 409, headers: { 'Content-Type': 'application/json' } },
        ),
      );

    const listed = await client.listDocs({ scope: 'global', category: 'compliance' });
    expect(listed.docs).toHaveLength(1);
    expect(fetchSpy.mock.calls[0][0]).toBe(
      'https://hub.acme.internal/control/v1/knowledge/docs?scope=global&category=compliance',
    );

    const impact = await client.getImpact('refund-compliance-2026');
    expect(impact.live_revision).toBe(5);
    expect(fetchSpy.mock.calls[1][0]).toBe(
      'https://hub.acme.internal/control/v1/knowledge/docs/refund-compliance-2026/impact',
    );

    const draft = await client.submitDraft({
      doc_id: 'refund-compliance-2026',
      base_revision: 5,
      title: '退款合规红线',
      category: 'compliance',
      override_policy: 'locked',
      content: '规则正文',
      required_permissions: { match: 'ALL', keys: ['order:refund'] },
      data_scopes: ['store_ids'],
      change_note: '测试草稿',
    });
    // Verify submitDraft unwraps { draft_id, status, ..., draft: GlobalKnowledgeDraft }
    expect(draft.draft_id).toBe('kbd_01');
    expect(draft.submitted_by).toBe('dev@acme.com');
    expect(draft.content).toBe('补充虚拟卡券不可退');
    expect(fetchSpy.mock.calls[2][0]).toBe('https://hub.acme.internal/control/v1/knowledge/drafts');

    const approved = await client.approveDraft('kbd_01', { review_comment: 'OK' });
    expect(approved.draft.status).toBe('approved');
    expect(fetchSpy.mock.calls[3][0]).toBe(
      'https://hub.acme.internal/control/v1/knowledge/drafts/kbd_01/approve',
    );

    await expect(client.approveDraft('kbd_stale')).rejects.toMatchObject({
      status: 409,
      body: { error: 'stale base_revision', live_revision: 6 },
    });

    fetchSpy.mockRestore();
  });

  it('surfaces propagated 403/409 API errors cleanly in GlobalKnowledgePage', async () => {
    const user = userEvent.setup();
    const adminTenant: TenantProfile = {
      tenantId: 'tenant_acme',
      tenantName: '星辰零售',
      hubUrl: 'https://hub.acme.internal',
      role: 'tenant_admin',
    };
    render(
      <GlobalKnowledgePage
        tenant={adminTenant}
        docs={SAMPLE_DOCS}
        drafts={SAMPLE_DRAFTS}
        impacts={SAMPLE_IMPACTS}
        onSubmitDraft={vi.fn()}
        onApproveDraft={async () => {
          throw new Error('[HTTP 409] 草稿基线已过期（当前线上版本 rev.6）');
        }}
        onRejectDraft={vi.fn()}
      />,
    );

    await user.click(screen.getByTestId('kb-approve-draft-kbd_01'));
    await waitFor(() => {
      expect(screen.getByTestId('kb-form-error')).toHaveTextContent('HTTP 409');
    });
  });
});
