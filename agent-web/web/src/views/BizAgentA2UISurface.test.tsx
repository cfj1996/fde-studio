import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { createApprovalClient, createTimelineClient } from '@fde/a2ui-kit';
import { BizAgentView } from './BizAgentView';

function jsonRes(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('BizAgentView A2UI Artifact Drawer & DataTableBlock v2', () => {
  it('routes inline_card into timeline stream and renders side_panel drawer cleanly', async () => {
    const fetchMock: typeof fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.includes('/timeline')) {
        return jsonRes({
          timeline: {
            timeline_id: 'tl_inline',
            last_topic_seq: 0,
            version: 1,
            active_draft_ref: { draft_id: 'dr_inline', pack_id: 'kp-mall', revision: 1 },
            a2ui_form: {
              draft_id: 'dr_inline',
              revision: 1,
              preferred_surface: 'inline_card',
              submit_action: '完成填写',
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
          },
          messages: [],
          has_more: false,
          latest_seq: 0,
        });
      }
      if (url.includes('/approvals')) return jsonRes({ approvals: [] });
      return jsonRes({ packs: [] });
    });

    render(
      <BizAgentView
        timelineClient={createTimelineClient({ fetchImpl: fetchMock })}
        approvalClient={createApprovalClient({ fetchImpl: fetchMock })}
        mobileMode={false}
      />,
    );

    expect(await screen.findByTestId('biz-inline-form-surface')).toBeInTheDocument();
    expect(screen.queryByTestId('biz-hosted-view-surface')).not.toBeInTheDocument();
  });

  it('renders a2ui_view with DataTableBlock v2 (CSV export + data source) and dispatches row action via timeline run', async () => {
    let runBody: Record<string, unknown> | null = null;
    const fetchMock: typeof fetch = vi.fn(async (input, init) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (method === 'GET' && url.includes('/timeline')) {
        return jsonRes({
          timeline: { timeline_id: 'tl_view', last_topic_seq: 0, version: 1 },
          messages: [
            {
              msg_id: 'm_view',
              seq: 1,
              role: 'assistant',
              kind: 'a2ui_view',
              content: '已为您查询到待处理订单',
              created_at: '2027-01-01T09:00:00Z',
              payload: {
                a2ui_view: {
                  view_id: 'mall.orders.overview',
                  title: '异常订单视图',
                  blocks: [
                    {
                      id: 'tbl',
                      type: 'data_table',
                      title: '异常单',
                      row_key: 'id',
                      data_source: 'OMS 订单中心',
                      fetched_at: '2027-01-01 09:00:00',
                      columns: [{ field: 'id', label: '单号' }],
                      rows: [{ id: 'ORD-88' }],
                      row_actions: [
                        { id: 'fix', label: '一键改价', op: 'mall.order.reprice', prefill: { order_id: 'row.id' } },
                      ],
                    },
                  ],
                },
              },
            },
          ],
          has_more: false,
          latest_seq: 1,
        });
      }
      if (method === 'POST' && url.endsWith('/timeline/runs')) {
        runBody = JSON.parse(String(init?.body ?? '{}'));
        return jsonRes({ run_id: 'r_act', user_msg_seq: 2, status: 'running' }, 202);
      }
      if (method === 'GET' && url.includes('/timeline/runs/r_act/stream')) {
        return new Response('event: final\ndata: {"timeline":{"timeline_id":"tl_view","last_topic_seq":0,"version":2}}\n\n', {
          status: 200,
          headers: { 'Content-Type': 'text/event-stream' },
        });
      }
      if (url.includes('/approvals')) return jsonRes({ approvals: [] });
      return jsonRes({ packs: [] });
    });

    render(
      <BizAgentView
        timelineClient={createTimelineClient({ fetchImpl: fetchMock })}
        approvalClient={createApprovalClient({ fetchImpl: fetchMock })}
        mobileMode={false}
      />,
    );

    const btn = await screen.findByRole('button', { name: '一键改价' });
    // Expand view in right artifact drawer
    fireEvent.click(screen.getByRole('button', { name: '在右侧展开' }));
    expect(await screen.findByTestId('artifact-view-drawer')).toBeInTheDocument();

    fireEvent.click(btn);
    await waitFor(() => {
      expect(runBody).toMatchObject({
        content: '一键改价',
        trigger_op_id: 'mall.order.reprice',
        prefill: { order_id: 'ORD-88' },
      });
    });
  });
});
