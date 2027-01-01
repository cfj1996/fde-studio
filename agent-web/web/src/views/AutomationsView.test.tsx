import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { createApprovalClient, createTimelineClient } from '@fde/a2ui-kit';
import { App } from '../App';
import { createAgentClient } from '../api/agentClient';

function makeSilentFetch(): typeof fetch {
  return vi.fn(async (input) => {
    const url = String(input);
    if (url.includes('/timeline')) {
      return new Response(
        JSON.stringify({
          timeline: { timeline_id: 'tl_1', last_topic_seq: 0, version: 1 },
          messages: [],
          has_more: false,
          latest_seq: 0,
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    }
    if (url.includes('/approvals')) {
      return new Response(
        JSON.stringify({ approvals: [], counts: { pending_approval: 0, active_drafts: 0 } }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    }
    return new Response(JSON.stringify({ packs: [] }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    });
  });
}

describe('AutomationsView — Personal Alert Subscriptions (No Raw Cron Authoring)', () => {
  it('removes raw Cron authoring form, shows read/stage safety badge, auto-paused revoked state, toggle, and run-now', async () => {
    const user = userEvent.setup();
    const fetchMock = makeSilentFetch();
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    render(
      <App
        client={client}
        timelineClient={createTimelineClient({ fetchImpl: fetchMock })}
        approvalClient={createApprovalClient({ fetchImpl: fetchMock })}
        initialView="reminders"
        authMode="demo"
      />,
    );

    expect(screen.getByTestId('automations-view')).toBeInTheDocument();
    expect(screen.getByTestId('automation-safety-badge')).toHaveTextContent(
      '仅限只读/生成草稿（禁止夜间自动写库）',
    );

    // Raw Cron authoring form MUST NOT exist in employee UI
    expect(screen.queryByTestId('create-automation-form')).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/Cron/)).not.toBeInTheDocument();

    // Auto-paused revoked subscription cannot be blindly resumed
    expect(screen.getByTestId('revoked-banner-auto-revoked-south')).toHaveTextContent('pe revoked');
    expect(screen.getByTestId('toggle-automation-auto-revoked-south')).toBeDisabled();

    // Pause an active personal alert subscription
    await user.click(screen.getByTestId('toggle-automation-auto-morning-stock'));
    await waitFor(() => {
      expect(screen.getByTestId('automation-card-auto-morning-stock')).toHaveTextContent('已暂停');
    });

    // Resume it
    await user.click(screen.getByTestId('toggle-automation-auto-morning-stock'));
    await waitFor(() => {
      expect(screen.getByTestId('automation-card-auto-morning-stock')).toHaveTextContent(
        '运行中（云端）',
      );
    });

    // Trigger manual check
    await user.click(screen.getByTestId('run-now-auto-morning-stock'));
    await waitFor(() => {
      expect(screen.getByTestId('automation-card-auto-morning-stock')).toHaveTextContent(
        '云端手动触发完成',
      );
    });
  });
});
