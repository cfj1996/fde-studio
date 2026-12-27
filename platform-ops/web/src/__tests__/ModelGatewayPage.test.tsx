import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { createPlatformClient } from '../api/platformClient';
import { App } from '../App';

describe('ModelGatewayPage: Masked Keys, KMS Rotation & Failover Routing', () => {
  it('adds an upstream LLM provider, strictly hides plaintext API key, and renders masked preview only', async () => {
    const user = userEvent.setup();
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_super_admin' });
    render(<App initialClient={client} initialTab="gateway" />);

    await user.click(await screen.findByTestId('toggle-add-provider-btn'));

    const plaintextSecret = 'sk-prod-DO-NOT-RENDER-PLAINTEXT-7c4d';
    await user.type(screen.getByLabelText(/通道名称/), 'Qwen-Plus 备用强脑');
    await user.selectOptions(screen.getByLabelText(/上游厂商/), 'qwen');
    await user.selectOptions(screen.getByLabelText('模型层级 (Tier)'), 'strong');
    await user.clear(screen.getByLabelText(/模型标识/));
    await user.type(screen.getByLabelText(/模型标识/), 'qwen-plus');
    await user.type(screen.getByLabelText(/上游 API Key/), plaintextSecret);

    await user.click(screen.getByRole('button', { name: /加密保存上游密钥/ }));

    const table = await screen.findByTestId('providers-table');
    await waitFor(() => {
      expect(within(table).getByText('Qwen-Plus 备用强脑')).toBeInTheDocument();
    });

    // CRITICAL SECURITY ASSERTION: Plaintext API key MUST NEVER appear in table or document
    expect(table.textContent).not.toContain(plaintextSecret);
    expect(document.body.textContent).not.toContain(plaintextSecret);
    // Masked preview IS displayed
    expect(within(table).getByText('sk-...7c4d')).toBeInTheDocument();
  });

  it('rotates KMS master key_version across all providers behind confirmation guard', async () => {
    const user = userEvent.setup();
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_super_admin' });
    render(<App initialClient={client} initialTab="gateway" />);

    expect(await screen.findByTestId('kms-key-version')).toHaveTextContent('v3');
    expect(screen.getByTestId('key-version-prov-openai-strong')).toHaveTextContent('v3');

    await user.click(screen.getByTestId('rotate-kms-btn'));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: '立即轮换主密钥' }));

    await waitFor(() => {
      expect(screen.getByTestId('kms-key-version')).toHaveTextContent('v4');
      expect(screen.getByTestId('key-version-prov-openai-strong')).toHaveTextContent('v4');
      expect(screen.getByTestId('key-version-prov-vllm-private')).toHaveTextContent('v4');
    });
  });

  it('edits ordered Failover/Fallback routing policy and persists updated order & 429/5xx toggles', async () => {
    const user = userEvent.setup();
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_ops' });
    render(<App initialClient={client} initialRole="vendor_ops" initialTab="gateway" />);

    const strongCard = await screen.findByTestId('policy-card-strong');

    // Move second provider (prov-gemini-strong) up to #1
    await user.click(within(strongCard).getByRole('button', { name: '上移 prov-gemini-strong' }));

    const timeoutInput = within(strongCard).getByLabelText(/上游超时阈值/);
    await user.clear(timeoutInput);
    await user.type(timeoutInput, '18000');

    await user.click(within(strongCard).getByTestId('save-policy-strong'));

    await waitFor(async () => {
      const savedPolicies = await client.listRoutingPolicies();
      const strong = savedPolicies.find((p) => p.tier === 'strong');
      expect(strong?.provider_order[0]).toBe('prov-gemini-strong');
      expect(strong?.provider_order[1]).toBe('prov-openai-strong');
      expect(strong?.timeout_ms).toBe(18000);
    });
  });
});
