import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { createPlatformClient } from '../api/platformClient';
import { App } from '../App';

describe('Vendor Header Boundary & Tenants Provisioning Page', () => {
  it('renders strict Vendor Ops product boundary header, role badge, and privacy notice', async () => {
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_super_admin' });
    render(<App initialClient={client} initialTab="tenants" />);

    expect(
      await screen.findByRole('heading', { name: /平台厂商运营总控台 · VENDOR OPS/ }),
    ).toBeInTheDocument();
    expect(screen.getByTestId('vendor-role-badge')).toHaveTextContent(
      'vendor_super_admin',
    );
    expect(screen.getByTestId('privacy-boundary-notice')).toHaveTextContent(
      '严禁查看客户业务明文与内网私钥 · 仅汇总计量与健康指标',
    );
  });

  it('provisions a new enterprise tenant, reveals one-time gateway key & admin invite link, and hides secret upon dismissal', async () => {
    const user = userEvent.setup();
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_super_admin' });
    render(<App initialClient={client} initialTab="tenants" />);

    const openBtn = await screen.findByTestId('toggle-provision-btn');
    await user.click(openBtn);

    await user.type(screen.getByLabelText(/企业 \/ 子公司名称/), '华南智造子公司');
    await user.selectOptions(screen.getByLabelText(/订阅套餐/), 'pro');
    await user.selectOptions(screen.getByLabelText(/模型密钥模式/), 'byo_key');
    await user.clear(screen.getByLabelText(/席位上限/));
    await user.type(screen.getByLabelText(/席位上限/), '180');
    await user.clear(screen.getByLabelText(/日预算熔断上限/));
    await user.type(screen.getByLabelText(/日预算熔断上限/), '250');
    await user.clear(screen.getByLabelText(/月预算熔断上限/));
    await user.type(screen.getByLabelText(/月预算熔断上限/), '5000');
    await user.type(
      screen.getByLabelText(/初始企业管理员邮箱/),
      'admin@south-mfg.example.com',
    );

    await user.click(screen.getByRole('button', { name: /确认开通并生成一次性密钥/ }));

    const secretPanel = await screen.findByTestId('one-time-provision-panel');
    const gwKey = within(secretPanel).getByTestId('one-time-gateway-key').textContent;
    const inviteLink = within(secretPanel).getByTestId('one-time-invite-link').textContent;

    expect(gwKey).toMatch(/^fde_gw_live_/);
    expect(inviteLink).toContain('onboarding/accept');
    expect(screen.getByText('华南智造子公司')).toBeInTheDocument();

    // Dismiss one-time secret panel and ensure plaintext gateway key is gone
    await user.click(
      within(secretPanel).getByRole('button', { name: /我已安全保存，立即销毁展示/ }),
    );
    expect(screen.queryByTestId('one-time-provision-panel')).not.toBeInTheDocument();
    if (gwKey) {
      expect(document.body.textContent).not.toContain(gwKey);
    }
  });

  it('guards tenant freeze and resume behind confirmation modal', async () => {
    const user = userEvent.setup();
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_ops' });
    render(<App initialClient={client} initialRole="vendor_ops" initialTab="tenants" />);

    const suspendBtn = await screen.findByTestId('suspend-btn-tenant-huadong-fin');
    await user.click(suspendBtn);

    // Modal should appear; canceling keeps status active
    const dialog = await screen.findByRole('dialog');
    expect(dialog).toHaveTextContent('确认冻结企业租户网关访问');
    await user.click(within(dialog).getByRole('button', { name: '取消' }));
    expect(screen.getByTestId('tenant-status-tenant-huadong-fin')).toHaveTextContent(
      'active',
    );

    // Re-open and confirm freeze
    await user.click(screen.getByTestId('suspend-btn-tenant-huadong-fin'));
    const confirmDialog = await screen.findByRole('dialog');
    await user.click(within(confirmDialog).getByRole('button', { name: '确认冻结停服' }));

    await waitFor(() => {
      expect(screen.getByTestId('tenant-status-tenant-huadong-fin')).toHaveTextContent(
        'suspended',
      );
    });

    // Resume behind confirmation modal
    await user.click(screen.getByTestId('resume-btn-tenant-huadong-fin'));
    const resumeDialog = await screen.findByRole('dialog');
    await user.click(within(resumeDialog).getByRole('button', { name: '确认恢复服务' }));

    await waitFor(() => {
      expect(screen.getByTestId('tenant-status-tenant-huadong-fin')).toHaveTextContent(
        'active',
      );
    });
  });
});
