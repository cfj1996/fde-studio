import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { App } from '../App';
import { createAgentClient } from '../api/agentClient';

describe('WorkspaceCopilotView — 70/30 Split, Direct Click-Edit, Isolated Context & Cross-Ref', () => {
  it('renders 70/30 split with collapsible copilot, direct click-edit updating Diff & CEL hard guardrail', async () => {
    const user = userEvent.setup();
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    render(<App client={client} initialView="workspace" />);

    expect(screen.getByTestId('workspace-70-30-layout')).toBeInTheDocument();
    expect(screen.getByTestId('main-workspace-70')).toBeInTheDocument();
    expect(screen.getByTestId('companion-copilot-30')).toBeInTheDocument();
    expect(screen.getByTestId('cel-guardrail-banner')).toHaveTextContent('PASS');

    // Direct manual click-edit below 80% cost floor (costPrice = 15.0 -> floor 12.0; set to 10.0)
    const priceInput = screen.getByLabelText('SKU-MILK-001 调后售价') as HTMLInputElement;
    fireEvent.change(priceInput, { target: { value: '10' } });

    await waitFor(() => {
      expect(screen.getByTestId('cel-guardrail-banner')).toHaveTextContent('HARD BLOCK');
      expect(screen.getByTestId('cel-guardrail-banner')).toHaveTextContent('SKU-MILK-001');
      expect(screen.getByTestId('submit-approval-btn')).toBeDisabled();
    });

    expect(screen.getByTestId('diff-preview-panel')).toHaveTextContent('¥10.00');

    // Restore valid price above 80% floor (13.5) -> guardrail passes & submit re-enabled
    fireEvent.change(priceInput, { target: { value: '13.5' } });
    await waitFor(() => {
      expect(screen.getByTestId('cel-guardrail-banner')).toHaveTextContent('PASS');
      expect(screen.getByTestId('submit-approval-btn')).not.toBeDisabled();
    });

    // Collapsible 30% copilot toggle
    await user.click(screen.getByTestId('toggle-copilot-btn'));
    expect(screen.queryByTestId('companion-copilot-30')).not.toBeInTheDocument();
    await user.click(screen.getByTestId('toggle-copilot-btn'));
    expect(screen.getByTestId('companion-copilot-30')).toBeInTheDocument();
  });

  it('automatically switches isolated sub-context across tabs and injects @cross-workspace summary only', async () => {
    const user = userEvent.setup();
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    render(<App client={client} initialView="workspace" />);

    // Initially on ws-replenish-001
    expect(screen.getByTestId('workspace-isolation-badge')).toHaveTextContent(
      '单据隔离上下文 · ws-replenish-001',
    );
    expect(screen.getByTestId('copilot-messages')).toHaveTextContent('store-replenish');
    expect(screen.getByTestId('copilot-messages')).not.toHaveTextContent('mall-listing');

    // Attach @cross-workspace summary reference to ws-mall-002
    await user.click(screen.getByTestId('cross-ref-picker-btn'));
    await user.click(screen.getByTestId('cross-ref-chip-ws-mall-002'));
    expect(screen.getByTestId('selected-cross-refs')).toHaveTextContent(
      '@春季大促·商城首页选品与主图草稿',
    );

    // Send copilot message with @summary ref
    const textarea = screen.getByLabelText('工作区副驾输入框');
    await user.type(textarea, '对比大促草稿的毛利策略调整乳品价格');
    await user.click(screen.getByTestId('copilot-send-btn'));

    await waitFor(() => {
      expect(screen.getByTestId('copilot-messages')).toHaveTextContent(
        '已仅注入跨工作区精简摘要',
      );
      expect(screen.getByTestId('copilot-messages')).toHaveTextContent(
        '[ws-replenish-001 隔离上下文]',
      );
    });

    // Switch tab to ws-mall-002 -> isolated sub-context switches immediately without leaking ws-replenish-001 chat
    await user.click(screen.getByTestId('ws-tab-ws-mall-002'));
    expect(screen.getByTestId('workspace-isolation-badge')).toHaveTextContent(
      '单据隔离上下文 · ws-mall-002',
    );
    expect(screen.getByTestId('copilot-messages')).toHaveTextContent('mall-listing');
    expect(screen.getByTestId('copilot-messages')).not.toHaveTextContent(
      '对比大促草稿的毛利策略调整乳品价格',
    );

    // R1 Direct-to-OSS upload attaches AssetRef cleanly
    const img = new File(['hero-bytes'], 'spring-tea.png', { type: 'image/png' });
    await user.upload(screen.getByTestId('r1-oss-file-input'), img);
    await waitFor(() => {
      expect(screen.getByTestId('r1-oss-uploader')).toHaveTextContent('spring-tea.png');
      expect(screen.getByTestId('r1-oss-uploader')).toHaveTextContent('r1_direct_oss');
    });
  });

  it('shows Last-Event-ID reconnect catch-up status in copilot UI when simulating mid-stream drop', async () => {
    const user = userEvent.setup();
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    render(<App client={client} initialView="workspace" />);

    const textarea = screen.getByLabelText('工作区副驾输入框');
    await user.type(textarea, '帮我复核临期鲜奶毛利红线');
    await user.click(screen.getByRole('button', { name: /模拟断线续传/ }));

    await waitFor(() => {
      expect(screen.getByTestId('copilot-sse-status')).toHaveTextContent('已无损续传');
      expect(screen.getByTestId('copilot-sse-status')).toHaveTextContent('Last-Event-ID #');
      expect(screen.getByTestId('copilot-messages')).toHaveTextContent(
        '所有价格与补货建议均已通过 CEL 80% 成本底线校验',
      );
    });
  });

  it('renders exit button inside the fullscreen workspace drawer so mobile users are never trapped', async () => {
    const user = userEvent.setup();
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    render(<App client={client} initialView="workspace" />);

    const drawer = screen.getByTestId('main-workspace-70');
    expect(drawer).toHaveAttribute('data-mobile-fullscreen', 'false');

    await user.click(screen.getByRole('button', { name: '切换全屏工作区抽屉' }));
    expect(drawer).toHaveAttribute('data-mobile-fullscreen', 'true');

    // Exit button must be contained INSIDE the fixed-overlay drawer element
    const inDrawerExitBtn = screen.getByTestId('exit-fullscreen-drawer-btn');
    expect(drawer.contains(inDrawerExitBtn)).toBe(true);

    await user.click(inDrawerExitBtn);
    expect(drawer).toHaveAttribute('data-mobile-fullscreen', 'false');
    expect(screen.queryByTestId('exit-fullscreen-drawer-btn')).not.toBeInTheDocument();
  });
});
