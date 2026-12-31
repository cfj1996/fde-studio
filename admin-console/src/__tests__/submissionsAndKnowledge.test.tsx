import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createControlClient } from '../api/controlClient';
import { setActiveLocale } from '../i18n';
import { App } from '../App';
import { KnowledgeBasePage } from '../pages/KnowledgeBasePage';

beforeEach(() => {
  setActiveLocale('en-US');
});

describe('Governed Rule Knowledge Base', () => {
  it('KnowledgeBasePage edits Markdown and required_permissions, blocks empty permissions, saves hot-edit revision, and renders audit history', async () => {
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });
    const onMutated = vi.fn();

    render(<KnowledgeBasePage client={client} onDataMutated={onMutated} />);

    await screen.findByTestId('kb-doc-item-rule-refund-2026');
    expect(screen.getByTestId('kb-revision-list')).toHaveTextContent('v2');
    expect(screen.getByTestId('kb-revision-list')).toHaveTextContent('v1');

    const removeButtons = screen.getAllByRole('button', { name: /Remove permission/i });
    for (const btn of removeButtons) {
      fireEvent.click(btn);
    }
    expect(await screen.findByTestId('kb-permissions-error')).toHaveTextContent(
      /required_permissions/i,
    );
    expect(screen.getByTestId('save-kb-doc-btn')).toBeDisabled();

    const permInput = screen.getByTestId('kb-permission-input');
    fireEvent.change(permInput, { target: { value: 'mall-api::order:refund:read' } });
    fireEvent.click(screen.getByTestId('add-kb-permission-btn'));
    fireEvent.change(permInput, { target: { value: 'finance-api::refund:approve' } });
    fireEvent.click(screen.getByTestId('add-kb-permission-btn'));

    const mdEditor = screen.getByTestId('kb-markdown-editor');
    fireEvent.change(mdEditor, {
      target: {
        value:
          '# 2026 Refund Policy (Hot-Edit v3)\n\nFinance approval threshold updated to ¥200 for Spring Festival.',
      },
    });

    const noteInput = screen.getByTestId('kb-change-note-input');
    fireEvent.change(noteInput, {
      target: { value: 'Spring Festival tightened refund threshold to ¥200' },
    });

    const saveBtn = screen.getByTestId('save-kb-doc-btn');
    expect(saveBtn).toBeEnabled();
    fireEvent.click(saveBtn);

    expect(await screen.findByTestId('kb-revision-3')).toHaveTextContent(
      'Spring Festival tightened refund threshold to ¥200',
    );
    expect(screen.getByTestId('kb-doc-item-rule-refund-2026')).toHaveTextContent('v3');
    expect(onMutated).toHaveBeenCalled();
  });

  it('calls exact /control/v1/knowledge/docs routes in live mode', async () => {
    const fetchMock = vi.fn<typeof fetch>();
    const jsonResponse = (body: unknown) =>
      new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });

    fetchMock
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

    await liveClient.listKnowledgeDocs();
    await liveClient.upsertKnowledgeDoc('rule-1', {
      title: 'Rule 1',
      content_md: '# Rule 1',
      required_permissions: ['mall-api::rule:read'],
    });
    await liveClient.listKnowledgeRevisions('rule-1');

    expect(fetchMock.mock.calls.map(([url, init]) => `${init?.method} ${url}`)).toEqual([
      'GET https://hub.internal/control/v1/knowledge/docs',
      'PUT https://hub.internal/control/v1/knowledge/docs/rule-1',
      'GET https://hub.internal/control/v1/knowledge/docs/rule-1/revisions',
    ]);
  });

  it('wires Rule Knowledge Base tab into App sidebar navigation', async () => {
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });

    render(<App client={client} />);

    fireEvent.click(screen.getByRole('button', { name: /Rule Knowledge Base/i }));
    expect(
      await screen.findByRole('heading', { name: /Governed Rule Knowledge Base/i }),
    ).toBeInTheDocument();
  });
});
