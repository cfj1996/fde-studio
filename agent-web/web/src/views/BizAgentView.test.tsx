import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { BizApiError, createBizSessionClient } from '../api/bizSessionClient';
import { BizAgentView } from './BizAgentView';

describe('BizAgentView — Session-First, A2UI Multi-Section, OAuth & Degraded Flows (A1-A5, A7)', () => {
  it('A1: shows pack version & slot badge, handles 401 OAuth reconnect banner and callback auto-exchange', async () => {
    const client = createBizSessionClient({ mode: 'demo' });
    client.getDemoEngine().simulateOAuth401(true);
    window.history.replaceState({}, '', '/agent/');

    render(<BizAgentView client={client} packId="kp-mall" mobileMode={false} />);

    expect(await screen.findByTestId('oauth-prompt-card')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '重新授权' })).toBeInTheDocument();
    expect(screen.getByTestId('pack-slot-badge')).toHaveTextContent('候选验收版');

    // Simulate OAuth callback URL auto-exchange
    window.history.replaceState(
      {},
      '',
      '/agent/oauth/callback?code=cb_code_1&state=cb_state_1&iss=https://kp-mall.demo',
    );
    const client2 = createBizSessionClient({ mode: 'demo' });
    client2.getDemoEngine().simulateOAuth401(true);
    render(<BizAgentView client={client2} packId="kp-mall" mobileMode={false} />);

    await waitFor(() => {
      expect(client2.getDemoEngine().getOAuthStatus('kp-mall').connected).toBe(true);
    });
    expect(window.location.search).toBe('');
  });

  it('A2: Scenario 1 step-by-step level price syncs manual edit + chat dictation -> finish -> confirm -> readback + recommend', async () => {
    const client = createBizSessionClient({ mode: 'demo' });
    render(<BizAgentView client={client} packId="kp-mall" mobileMode={false} />);

    const input = await screen.findByPlaceholderText(/输入业务指令/);
    fireEvent.change(input, { target: { value: '配置等级价格' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));

    const panel = await screen.findByTestId('a2ui-form-panel');
    const sSilver = await screen.findByLabelText('S码-银卡');
    fireEvent.change(sSilver, { target: { value: '188' } });
    await waitFor(() => expect(within(panel).getByText('v2')).toBeInTheDocument());

    // Chat dictation updates the same draft & increments revision
    fireEvent.change(input, { target: { value: '把黑卡价改成 158' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => expect(within(panel).getByText('v3')).toBeInTheDocument());

    // Finish draft -> conversation ConfirmDiffCard -> Confirm -> ExecutionReport + Recommendation
    fireEvent.click(screen.getByRole('button', { name: '完成填写' }));
    const confirmBtn = await screen.findByRole('button', { name: '确认保存' });
    fireEvent.click(confirmBtn);

    expect(await screen.findByText(/回读已核实/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /继续调整会员等级价/ })).toBeInTheDocument();
  });

  it('A3 & A4: Scenario 2 unified 2-section form, refuses text 确认, supersedes old card on edit, and executes on button confirm', async () => {
    const client = createBizSessionClient({ mode: 'demo' });
    render(<BizAgentView client={client} packId="kp-mall" mobileMode={false} />);

    const input = await screen.findByPlaceholderText(/输入业务指令/);
    fireEvent.change(input, { target: { value: '创建商品并带等级价格' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));

    expect(await screen.findByText('基本信息')).toBeInTheDocument();
    expect(screen.getByText('等级价格')).toBeInTheDocument();
    expect(screen.queryByLabelText('商品ID')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '完成填写' }));
    expect(await screen.findByRole('button', { name: '确认保存' })).toBeInTheDocument();

    // Text "确认" must NOT execute
    fireEvent.change(input, { target: { value: '确认' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    expect(await screen.findByText(/不会执行写入/)).toBeInTheDocument();
    expect(screen.queryByText(/回读已核实/)).not.toBeInTheDocument();

    // Editing form supersedes previous confirm card
    fireEvent.change(screen.getByLabelText(/商品名称/), { target: { value: '春季防风外套Pro' } });
    expect(await screen.findAllByText('已失效（草稿已更新）')).not.toHaveLength(0);

    // Finish again and confirm latest card
    fireEvent.click(screen.getByRole('button', { name: '完成填写' }));
    const confirmBtns = await screen.findAllByRole('button', { name: '确认保存' });
    fireEvent.click(confirmBtns[confirmBtns.length - 1]);
    expect(await screen.findByText(/回读已核实/)).toBeInTheDocument();
  });

  it('A5: degraded mode hides A2UI form and completes draft via sequential FallbackPrompt Q&A', async () => {
    const client = createBizSessionClient({ mode: 'demo' });
    render(<BizAgentView client={client} packId="kp-mall" mobileMode={false} />);

    await screen.findByPlaceholderText(/输入业务指令/);
    fireEvent.click(screen.getByRole('button', { name: '纯对话降级' }));

    const input = screen.getByPlaceholderText(/输入业务指令/);
    fireEvent.change(input, { target: { value: '创建商品' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));

    const firstCard = await screen.findByTestId('fallback-question-card');
    expect(firstCard).toHaveTextContent('请输入商品名称');
    expect(screen.queryByTestId('a2ui-form-panel')).not.toBeInTheDocument();

    fireEvent.change(input, { target: { value: '纯对话测试外套' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    await waitFor(() => {
      const cards = screen.getAllByTestId('fallback-question-card');
      expect(cards[cards.length - 1]).toHaveTextContent('请输入商品原价');
    });

    fireEvent.change(input, { target: { value: '199' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));
    expect(await screen.findByText(/必填字段已齐备/)).toBeInTheDocument();
  });

  it('A7: renders disambiguation candidate picker and recovers cleanly from 409 draft_revision_conflict', async () => {
    const client = createBizSessionClient({ mode: 'demo' });
    render(<BizAgentView client={client} packId="kp-mall" mobileMode={false} />);

    const input = await screen.findByPlaceholderText(/输入业务指令/);
    fireEvent.change(input, { target: { value: '春季外套同名消歧' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));

    const pickBtn = await screen.findByRole('button', { name: /春季休闲外套（炭黑）/ });
    fireEvent.click(pickBtn);
    expect(await screen.findByTestId('a2ui-form-panel')).toBeInTheDocument();

    // Simulate 409 draft_revision_conflict on patchDraft
    const patchSpy = vi.spyOn(client, 'patchDraft').mockRejectedValueOnce(
      new BizApiError(409, 'draft_revision_conflict', 'revision mismatch'),
    );
    const sSilver = await screen.findByLabelText('S码-银卡');
    fireEvent.change(sSilver, { target: { value: '166' } });

    expect(await screen.findByRole('alert')).toHaveTextContent(/草稿版本冲突/);
    patchSpy.mockRestore();
  });
});
