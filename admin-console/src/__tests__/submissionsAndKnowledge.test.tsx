import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { createControlClient } from '../api/controlClient';
import { App } from '../App';
import { SubmissionsReviewPage } from '../pages/SubmissionsReviewPage';
import { KnowledgeBasePage } from '../pages/KnowledgeBasePage';

describe('Task 7 & Review Focus #1 — Submissions Review Queue & Governed Rule KB', () => {
  it('displays pending FDE submissions with 5-gate validation, simulation summary, yellow KB conflict alert defaulting to keep_live, and semver gate before Approve & Publish', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });
    const onMutated = vi.fn();

    render(<SubmissionsReviewPage client={client} onDataMutated={onMutated} />);

    // Queue renders pending submission order-aftersales
    const queueItem = await screen.findByTestId('submission-item-sub-20261227-001');
    expect(queueItem).toHaveTextContent('order-aftersales');
    expect(queueItem).toHaveTextContent('1 KB Conflict');

    // 5-gate validation checks & simulation summary visible
    const checksSection = screen.getByTestId('submission-validation-checks');
    expect(checksSection).toHaveTextContent('5/5 Passed');
    expect(checksSection).toHaveTextContent('fde-cli validate');
    expect(checksSection).toHaveTextContent('CustomWidgetSlot');
    expect(checksSection).toHaveTextContent('Secret & Dirty-File Scan');

    const simSection = screen.getByTestId('submission-simulation-summary');
    expect(simSection).toHaveTextContent('4/4');

    // Yellow Rule KB conflict alert comparing base_revision < live_revision
    const conflictCard = screen.getByTestId('kb-conflict-rule-refund-2026');
    expect(conflictCard).toHaveTextContent(/base_revision:\s*v1/i);
    expect(conflictCard).toHaveTextContent(/live_revision:\s*v2/i);

    const keepLiveRadio = within(conflictCard).getByRole('radio', {
      name: /Keep Live Hot-Edited Version/i,
    }) as HTMLInputElement;
    const overwriteRadio = within(conflictCard).getByRole('radio', {
      name: /Overwrite with Submitted Doc/i,
    }) as HTMLInputElement;
    expect(keepLiveRadio.checked).toBe(true);
    expect(overwriteRadio.checked).toBe(false);

    // Approve & Publish disabled until formal semver is provided (and rejects 0.0.0-draft)
    const approveBtn = screen.getByTestId('approve-submission-btn');
    expect(approveBtn).toBeDisabled();

    const versionInput = screen.getByTestId('formal-version-input');
    await user.type(versionInput, '0.0.0-draft');
    expect(approveBtn).toBeDisabled();

    await user.clear(versionInput);
    await user.type(versionInput, '1.2.0');
    expect(approveBtn).toBeEnabled();

    // Approve with default keep_live resolution
    const approveSpy = vi.spyOn(client, 'approveSubmission');
    await user.click(approveBtn);

    expect(approveSpy).toHaveBeenCalledWith('sub-20261227-001', {
      formal_version: '1.2.0',
      env: 'prod',
      knowledge_resolutions: {
        'rule-refund-2026': 'keep_live',
      },
    });

    // Status updates to approved with stamped formal version
    expect(await screen.findByTestId('submission-status-badge')).toHaveTextContent(/approved/i);
    expect(screen.getByTestId('submission-detail')).toHaveTextContent('v1.2.0');
    expect(onMutated).toHaveBeenCalled();

    // Verify Review Focus #1: live hot-edited Rule KB doc remains untouched at rev 2 (¥300)
    const docs = await client.listKnowledgeDocs();
    const refundDoc = docs.find((d) => d.doc_id === 'rule-refund-2026')!;
    expect(refundDoc.revision).toBe(2);
    expect(refundDoc.content_md).toContain('¥300');
  });

  it('allows admin to explicitly select overwrite on a Rule KB conflict and creates a new revision', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });

    render(<SubmissionsReviewPage client={client} onDataMutated={vi.fn()} />);

    const conflictCard = await screen.findByTestId('kb-conflict-rule-refund-2026');
    const overwriteRadio = within(conflictCard).getByRole('radio', {
      name: /Overwrite with Submitted Doc/i,
    });
    await user.click(overwriteRadio);

    await user.type(screen.getByTestId('formal-version-input'), '1.3.0');
    await user.click(screen.getByTestId('approve-submission-btn'));

    expect(await screen.findByTestId('submission-status-badge')).toHaveTextContent(/approved/i);

    const docs = await client.listKnowledgeDocs();
    const refundDoc = docs.find((d) => d.doc_id === 'rule-refund-2026')!;
    expect(refundDoc.revision).toBe(3);
    expect(refundDoc.content_md).toContain('¥500');
  });

  it('supports rejecting a submission with a required reason', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });

    render(<SubmissionsReviewPage client={client} onDataMutated={vi.fn()} />);
    await screen.findByTestId('submission-item-sub-20261227-002');

    await user.click(screen.getByTestId('submission-item-sub-20261227-002'));
    const rejectBtn = screen.getByTestId('reject-submission-btn');
    expect(rejectBtn).toBeDisabled();

    await user.type(
      screen.getByTestId('reject-reason-input'),
      'Missing warehouse stock boundary fixture for cold-chain SKUs',
    );
    expect(rejectBtn).toBeEnabled();
    await user.click(rejectBtn);

    expect(await screen.findByTestId('submission-status-badge')).toHaveTextContent(/rejected/i);
    expect(screen.getByTestId('submission-detail')).toHaveTextContent(
      'Missing warehouse stock boundary fixture for cold-chain SKUs',
    );
  });

  it('KnowledgeBasePage edits Markdown and required_permissions, blocks empty permissions, saves hot-edit revision, and renders audit history', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });
    const onMutated = vi.fn();

    render(<KnowledgeBasePage client={client} onDataMutated={onMutated} />);

    // Select rule-refund-2026 (loaded by default)
    await screen.findByTestId('kb-doc-item-rule-refund-2026');
    expect(screen.getByTestId('kb-revision-list')).toHaveTextContent('v2');
    expect(screen.getByTestId('kb-revision-list')).toHaveTextContent('v1');

    // Removing all required_permissions disables Save and shows Fail-Closed error
    const removeButtons = screen.getAllByRole('button', { name: /Remove permission/i });
    for (const btn of removeButtons) {
      await user.click(btn);
    }
    expect(screen.getByTestId('kb-permissions-error')).toHaveTextContent(
      /required_permissions/i,
    );
    expect(screen.getByTestId('save-kb-doc-btn')).toBeDisabled();

    // Add permission key back + new key
    const permInput = screen.getByTestId('kb-permission-input');
    await user.type(permInput, 'mall-api::order:refund:read');
    await user.click(screen.getByTestId('add-kb-permission-btn'));
    await user.type(permInput, 'finance-api::refund:approve');
    await user.click(screen.getByTestId('add-kb-permission-btn'));

    // Edit Markdown content and change note
    const mdEditor = screen.getByTestId('kb-markdown-editor');
    await user.clear(mdEditor);
    await user.type(
      mdEditor,
      '# 2026 Refund Policy (Hot-Edit v3)\n\nFinance approval threshold updated to ¥200 for Spring Festival.',
    );

    const noteInput = screen.getByTestId('kb-change-note-input');
    await user.clear(noteInput);
    await user.type(noteInput, 'Spring Festival tightened refund threshold to ¥200');

    const saveBtn = screen.getByTestId('save-kb-doc-btn');
    expect(saveBtn).toBeEnabled();
    await user.click(saveBtn);

    // Revision incremented to v3 and visible in audit timeline
    expect(await screen.findByTestId('kb-revision-3')).toHaveTextContent(
      'Spring Festival tightened refund threshold to ¥200',
    );
    expect(screen.getByTestId('kb-doc-item-rule-refund-2026')).toHaveTextContent('v3');
    expect(onMutated).toHaveBeenCalled();
  });

  it('Review Focus #1: rolling back a pack version NEVER reverts hot-edited Rule KB docs', async () => {
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });

    // 1. Approve submission to publish order-aftersales v1.2.0 (keeping live rev 2)
    const approved = await client.approveSubmission('sub-20261227-001', {
      formal_version: '1.2.0',
      env: 'prod',
      knowledge_resolutions: { 'rule-refund-2026': 'keep_live' },
    });
    expect(approved.status).toBe('approved');
    expect(approved.formal_version).toBe('1.2.0');

    // 2. Admin online hot-edits rule-refund-2026 to revision 3 (¥250)
    const hotEdited = await client.upsertKnowledgeDoc('rule-refund-2026', {
      title: '2026 After-Sales Refund Policy (order.refund)',
      content_md: '# Refund Policy v3\nFinance approval required above ¥250.',
      required_permissions: ['mall-api::order:refund:read', 'finance-api::refund:policy:read'],
      data_scopes: ['store_ids'],
      linked_entities: ['order', 'refund_ticket'],
      change_note: 'Hot-edit ¥250 threshold',
    });
    expect(hotEdited.revision).toBe(3);

    // 3. Rollback order-aftersales from 1.2.0 back to previous version 1.0.0
    const rolledBack = await client.rollbackPack('order-aftersales');
    expect(rolledBack.activeVersion).toBe('1.0.0');
    expect(rolledBack.status).toBe('rolled_back');

    // 4. Rule KB doc must remain completely untouched at hot-edited revision 3
    const docsAfterRollback = await client.listKnowledgeDocs();
    const refundDoc = docsAfterRollback.find((d) => d.doc_id === 'rule-refund-2026')!;
    expect(refundDoc.revision).toBe(3);
    expect(refundDoc.content_md).toContain('¥250');
    expect(refundDoc.source).toBe('admin_hot_edit');

    // 5. Hot-editing rule-promo-2026 dynamically flags a conflict on sub-20261227-002 (base_revision=1 < live_revision=2)
    //    and approving with omitted knowledge_resolutions defaults strictly to keep_live
    await client.upsertKnowledgeDoc('rule-promo-2026', {
      title: '2026 Mega Promo Pricing & Floor Policy',
      content_md: '# Promo Policy v2\nMargin floor raised to 85% for Q1.',
      required_permissions: ['mall-api::pricing:rule'],
      change_note: 'Q1 floor hot-edit',
    });
    const sub2 = await client.getSubmission('sub-20261227-002');
    expect(sub2.knowledge_conflicts).toHaveLength(1);
    expect(sub2.knowledge_conflicts[0].base_revision).toBe(1);
    expect(sub2.knowledge_conflicts[0].live_revision).toBe(2);
    expect(sub2.knowledge_conflicts[0].default_resolution).toBe('keep_live');

    const approvedSub2 = await client.approveSubmission('sub-20261227-002', {
      formal_version: '1.6.0',
      env: 'prod',
    });
    expect(approvedSub2.applied_knowledge_resolutions?.['rule-promo-2026']).toBe('keep_live');
    const promoDoc = (await client.listKnowledgeDocs()).find((d) => d.doc_id === 'rule-promo-2026')!;
    expect(promoDoc.revision).toBe(2);
    expect(promoDoc.content_md).toContain('85%');
  });

  it('calls exact /control/v1/submissions and /control/v1/knowledge/docs routes in live mode', async () => {
    const fetchMock = vi.fn<typeof fetch>();
    const jsonResponse = (body: unknown) =>
      new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });

    fetchMock
      .mockResolvedValueOnce(jsonResponse([]))
      .mockResolvedValueOnce(jsonResponse({ id: 'sub-1', status: 'pending_review' }))
      .mockResolvedValueOnce(jsonResponse({ id: 'sub-1', status: 'approved', formal_version: '1.2.0' }))
      .mockResolvedValueOnce(jsonResponse({ id: 'sub-2', status: 'rejected' }))
      .mockResolvedValueOnce(jsonResponse([]))
      .mockResolvedValueOnce(jsonResponse({ doc_id: 'rule-1', revision: 2 }))
      .mockResolvedValueOnce(jsonResponse([]));

    const liveClient = createControlClient({
      baseUrl: 'https://hub.internal',
      adminToken: 'sec-token',
      mode: 'live',
      fallbackToDemoOnNetworkError: false,
      fetchImpl: fetchMock,
    });

    await liveClient.listSubmissions();
    await liveClient.getSubmission('sub-1');
    await liveClient.approveSubmission('sub-1', {
      formal_version: '1.2.0',
      env: 'prod',
      knowledge_resolutions: { 'rule-1': 'keep_live' },
    });
    await liveClient.rejectSubmission('sub-2', 'Needs fixtures');
    await liveClient.listKnowledgeDocs();
    await liveClient.upsertKnowledgeDoc('rule-1', {
      title: 'Rule 1',
      content_md: '# Rule 1',
      required_permissions: ['mall-api::rule:read'],
    });
    await liveClient.listKnowledgeRevisions('rule-1');

    expect(fetchMock.mock.calls.map(([url, init]) => `${init?.method} ${url}`)).toEqual([
      'GET https://hub.internal/control/v1/submissions',
      'GET https://hub.internal/control/v1/submissions/sub-1',
      'POST https://hub.internal/control/v1/submissions/sub-1/approve',
      'POST https://hub.internal/control/v1/submissions/sub-2/reject',
      'GET https://hub.internal/control/v1/knowledge/docs',
      'PUT https://hub.internal/control/v1/knowledge/docs/rule-1',
      'GET https://hub.internal/control/v1/knowledge/docs/rule-1/revisions',
    ]);

    const approveBody = JSON.parse(String(fetchMock.mock.calls[2][1]?.body));
    expect(approveBody).toEqual({
      formal_version: '1.2.0',
      env: 'prod',
      knowledge_resolutions: { 'rule-1': 'keep_live' },
    });
  });

  it('wires Submissions Review and Rule Knowledge Base tabs into App sidebar navigation', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });

    render(<App client={client} />);

    await user.click(screen.getByRole('button', { name: /Submissions Review/i }));
    expect(
      await screen.findByRole('heading', { name: /Pack Submissions Review Queue/i }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: /Rule Knowledge Base/i }));
    expect(
      await screen.findByRole('heading', { name: /Governed Rule Knowledge Base/i }),
    ).toBeInTheDocument();
  });
});
