import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { createBizSessionClient } from '../api/bizSessionClient';
import type { BizSessionState } from '../api/bizSessionTypes';
import { BizAgentView } from './BizAgentView';

function makeSession(overrides: Partial<BizSessionState> = {}): BizSessionState {
  return {
    session_id: 'sess_1',
    pack_id: 'kp-mall',
    pack_version: '0.2.1',
    slot: 'prod',
    degraded: false,
    oauth_required: false,
    messages: [],
    ...overrides,
  };
}

describe('BizAgentView A2UI 4-tier surfaces and read views', () => {
  it('routes inline_card into chat stream and hosted_view into wide drawer', async () => {
    const client = createBizSessionClient({ mode: 'demo' });
    vi.spyOn(client, 'createSession').mockResolvedValueOnce(
      makeSession({
        active_draft_id: 'dr_inline',
        active_draft_revision: 1,
        a2ui_form: {
          draft_id: 'dr_inline',
          revision: 1,
          preferred_surface: 'inline_card',
          submit_action: 'finish_draft',
          sections: [
            {
              op_id: 'mall.tag.add',
              aspect: 'tags',
              title: '快捷打标',
              preferred_surface: 'inline_card',
              missing: [],
              rule_errors: [],
              fields: [
                { name: 'tag', label: '标签', type: 'string', widget: 'text_input', required: true, value: '' },
              ],
            },
          ],
        },
      }),
    );

    render(<BizAgentView client={client} packId="kp-mall" mobileMode={false} />);
    expect(await screen.findByTestId('biz-inline-form-surface')).toBeInTheDocument();
    expect(screen.queryByTestId('biz-hosted-view-surface')).not.toBeInTheDocument();
  });

  it('renders a2ui_view message and dispatches declarative row action with prefill', async () => {
    const client = createBizSessionClient({ mode: 'demo' });
    const initial = makeSession({
      messages: [
        {
          id: 'm_view',
          role: 'assistant',
          kind: 'a2ui_view',
          content: '已为您查询到待处理订单',
          created_at: '2026-12-31T00:00:00Z',
          a2ui_view: {
            view_id: 'mall.orders.overview',
            title: '异常订单视图',
            blocks: [
              {
                id: 'tbl',
                type: 'data_table',
                title: '异常单',
                row_key: 'id',
                columns: [{ field: 'id', label: '单号' }],
                rows: [{ id: 'ORD-88' }],
                row_actions: [
                  { id: 'fix', label: '一键改价', op: 'mall.order.reprice', prefill: { order_id: 'row.id' } },
                ],
              },
            ],
          },
        },
      ],
    });
    vi.spyOn(client, 'createSession').mockResolvedValueOnce(initial);
    const sendSpy = vi.spyOn(client, 'sendMessage').mockResolvedValueOnce(initial);

    render(<BizAgentView client={client} packId="kp-mall" mobileMode={false} />);
    const btn = await screen.findByRole('button', { name: '一键改价' });
    fireEvent.click(btn);

    await waitFor(() =>
      expect(sendSpy).toHaveBeenCalledWith('sess_1', {
        content: '一键改价',
        trigger_op_id: 'mall.order.reprice',
        prefill: { order_id: 'ORD-88' },
      }),
    );
  });
});
