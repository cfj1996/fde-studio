import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { App } from '../App';
import { createAgentClient } from '../api/agentClient';

describe('AutomationsView — Cloud Scheduled Automations & Read/Stage-Only Guard', () => {
  it('displays read/stage-only safety badge, auto-paused revoked state, creation, pause/resume, and run-now', async () => {
    const user = userEvent.setup();
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    render(<App client={client} initialView="automations" />);

    expect(screen.getByTestId('automations-view')).toBeInTheDocument();
    expect(screen.getByTestId('automation-safety-badge')).toHaveTextContent(
      '仅限只读/生成草稿（禁止夜间自动写库）',
    );

    // Scope dropdown strictly allows only read and stage (never approve/write)
    const scopeSelect = screen.getByLabelText('权限封顶（严禁夜间写库/审批）') as HTMLSelectElement;
    const optionValues = Array.from(scopeSelect.options).map((o) => o.value);
    expect(optionValues).toEqual(['read', 'stage']);

    // Auto-paused revoked automation clearly surfaced and cannot be blindly resumed
    expect(screen.getByTestId('revoked-banner-auto-revoked-south')).toHaveTextContent(
      'pe revoked',
    );
    expect(screen.getByTestId('toggle-automation-auto-revoked-south')).toBeDisabled();

    // Pause an active automation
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

    // Create a new cloud Cron automation
    await user.type(screen.getByLabelText('任务名称'), '每日午间冷链临期复查');
    await user.type(
      screen.getByLabelText('巡检业务指令'),
      '检查上海徐汇店冷链效期并生成只读异常简报',
    );
    await user.click(screen.getByRole('button', { name: /创建云端定时任务/ }));

    await waitFor(() => {
      expect(screen.getByText('每日午间冷链临期复查')).toBeInTheDocument();
    });

    // Run now pushes new Triage Inbox result
    await user.click(screen.getByTestId('run-now-auto-morning-stock'));
    await waitFor(() => {
      expect(screen.getByTestId('automation-card-auto-morning-stock')).toHaveTextContent(
        '云端手动触发完成',
      );
    });
  });
});
