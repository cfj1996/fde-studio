import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { createPlatformClient } from '../api/platformClient';
import { App } from '../App';

describe('DistributionPage & Vendor RBAC Guards', () => {
  it('publishes an official FDE pack, toggles per-tenant entitlement matrix, and filters immutable audit logs', async () => {
    const user = userEvent.setup();
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_super_admin' });
    render(<App initialClient={client} initialTab="distribution" />);

    await user.type(await screen.findByLabelText(/Pack ID/), 'fde-supply-chain-pro');
    await user.type(screen.getByLabelText(/能力包名称/), '供应链智能协同官方包');
    await user.clear(screen.getByLabelText(/版本号/));
    await user.type(screen.getByLabelText(/版本号/), '3.1.0');
    await user.clear(screen.getByLabelText(/最低 Hub 版本/));
    await user.type(screen.getByLabelText(/最低 Hub 版本/), '2.0.0');
    await user.type(
      screen.getByLabelText(/制品 SHA-256/),
      'abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890',
    );
    await user.type(screen.getByLabelText(/发布说明/), '新增库存预警与供应商风险评估模板');

    await user.click(screen.getByTestId('publish-pack-btn'));

    const packsTable = await screen.findByTestId('packs-table');
    await waitFor(() => {
      expect(within(packsTable).getByText('fde-supply-chain-pro')).toBeInTheDocument();
      expect(within(packsTable).getByText('v3.1.0')).toBeInTheDocument();
    });

    // Toggle entitlement for tenant-xingchen-mfg on the newly published pack
    const checkbox = await screen.findByTestId(
      'entitlement-tenant-xingchen-mfg-fde-supply-chain-pro',
    );
    expect(checkbox).not.toBeChecked();
    await user.click(checkbox);

    await waitFor(() => {
      expect(checkbox).toBeChecked();
    });

    // Filter immutable Vendor Audit logs for entitlement.grant
    const searchInput = screen.getByLabelText('筛选审计日志');
    await user.type(searchInput, 'entitlement.grant');

    const auditTable = screen.getByTestId('vendor-audit-table');
    expect(within(auditTable).getByText('entitlement.grant')).toBeInTheDocument();
    expect(
      within(auditTable).getByText('tenant-xingchen-mfg:fde-supply-chain-pro'),
    ).toBeInTheDocument();
  });

  it('enforces vendor_billing read-only guards on tenant suspension, KMS key rotation, and pack distribution', async () => {
    const user = userEvent.setup();
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_super_admin' });
    render(<App initialClient={client} initialTab="tenants" />);

    // Switch role to vendor_billing via header selector
    await user.selectOptions(await screen.findByLabelText('切换厂商角色'), 'vendor_billing');
    expect(screen.getByTestId('vendor-role-badge')).toHaveTextContent('vendor_billing');

    // Tenants page: read-only guard active, provision & suspend buttons disabled
    expect(screen.getByTestId('tenants-rbac-guard')).toBeInTheDocument();
    expect(screen.getByTestId('toggle-provision-btn')).toBeDisabled();
    expect(screen.getByTestId('suspend-btn-tenant-huadong-fin')).toBeDisabled();

    // Navigate to Model Gateway: KMS rotate button & add provider & save policy disabled
    await user.click(screen.getByRole('button', { name: /模型密钥池与路由/ }));
    expect(await screen.findByTestId('gateway-rbac-guard')).toBeInTheDocument();
    expect(screen.getByTestId('rotate-kms-btn')).toBeDisabled();
    expect(screen.getByTestId('toggle-add-provider-btn')).toBeDisabled();
    expect(screen.getByTestId('save-policy-strong')).toBeDisabled();

    // Navigate to Distribution: publish & entitlement toggles disabled
    await user.click(screen.getByRole('button', { name: /能力包分发与审计/ }));
    expect(await screen.findByTestId('distribution-rbac-guard')).toBeInTheDocument();
    expect(screen.getByTestId('publish-pack-btn')).toBeDisabled();
    expect(
      screen.getByTestId('entitlement-tenant-huadong-fin-fde-erp-connector'),
    ).toBeDisabled();
  });
});
