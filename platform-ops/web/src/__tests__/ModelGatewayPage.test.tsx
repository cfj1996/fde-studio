import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { createPlatformClient } from '../api/platformClient';
import { App } from '../App';

describe('ModelGatewayPage: Multimodal Provider Registry, Masked Keys & Scene Routing', () => {
  it('adds an upstream provider account, strictly hides plaintext API key, and renders masked preview only', async () => {
    const user = userEvent.setup();
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_super_admin' });
    render(<App initialClient={client} initialTab="gateway" />);

    await user.click(await screen.findByTestId('add-provider-account-btn'));

    const drawer = await screen.findByRole('dialog');
    const plaintextSecret = 'sk-prod-DO-NOT-RENDER-PLAINTEXT-7c4d';
    await user.clear(within(drawer).getByLabelText(/服务商名称/));
    await user.type(within(drawer).getByLabelText(/服务商名称/), 'Qwen-Plus 备用强脑');
    await user.clear(within(drawer).getByLabelText(/厂商标识/));
    await user.type(within(drawer).getByLabelText(/厂商标识/), 'qwen');
    await user.type(within(drawer).getByLabelText(/API Key/), plaintextSecret);

    await user.click(within(drawer).getByRole('button', { name: /保存服务商凭证/ }));

    await waitFor(() => {
      expect(screen.getByText('Qwen-Plus 备用强脑')).toBeInTheDocument();
    });

    // CRITICAL SECURITY ASSERTION: Plaintext API key MUST NEVER appear in document
    expect(document.body.textContent).not.toContain(plaintextSecret);
    expect(screen.getAllByText(/sk-\.\.\.7c4d|sk-\*+7c4d/).length).toBeGreaterThan(0);
  });

  it('switches across remote model catalog, CNY FX rates, and scene routing tabs', async () => {
    const user = userEvent.setup();
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_ops' });
    render(<App initialClient={client} initialRole="vendor_ops" initialTab="gateway" />);

    expect(await screen.findByTestId('multimodal-registry-panel')).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /模型目录/ }));
    const pricingBtns = await screen.findAllByRole('button', { name: /CNY 计价版本/ });
    expect(pricingBtns.length).toBeGreaterThan(0);

    await user.click(screen.getByRole('tab', { name: /汇率配置（CNY 基准）/ }));
    expect(await screen.findByText(/平台账本统一以人民币（CNY）为基准币种入账/)).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /场景路由/ }));
    expect(await screen.findByTestId('add-scene-btn')).toBeEnabled();
  });

  it('disables provider account and scene routing mutations for vendor_billing role', async () => {
    const user = userEvent.setup();
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_billing' });
    render(<App initialClient={client} initialRole="vendor_billing" initialTab="gateway" />);

    expect(await screen.findByTestId('add-provider-account-btn')).toBeDisabled();
    await user.click(screen.getByRole('tab', { name: /场景路由/ }));
    expect(await screen.findByTestId('add-scene-btn')).toBeDisabled();
  });
});
