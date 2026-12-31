import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createControlClient } from '../api/controlClient';
import { setActiveLocale } from '../i18n';
import { IdentityOpsPage } from '../pages/IdentityOpsPage';

beforeEach(() => {
  setActiveLocale('en-US');
});

describe('IdentityOpsPage — Zero business role table, Mode 2 mappings & 3s pe revocation', () => {
  it('enforces zero business roles and exposes only platform_admin / operator / auditor', async () => {
    const client = createControlClient({ mode: 'demo' });
    render(<IdentityOpsPage client={client} onDataMutated={vi.fn()} />);

    const banner = await screen.findByTestId('zero-business-rbac-banner');
    expect(banner).toHaveTextContent(/Zero Business Role Table/i);

    const roleSelect = screen.getByLabelText('Platform role for sec-admin-01') as HTMLSelectElement;
    const optionValues = Array.from(roleSelect.options).map((o) => o.value);
    expect(optionValues).toEqual(['platform_admin', 'operator', 'auditor']);
  });

  it('adds a Mode 2 legacy user-ID mapping and executes 3-second pe emergency revocation', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo' });
    const onMutated = vi.fn();

    render(<IdentityOpsPage client={client} onDataMutated={onMutated} />);
    await screen.findByText('WMS_EMP_88012');

    // Add legacy mapping
    await user.type(screen.getByLabelText('Hub User ID'), 'u-buyer-77');
    await user.type(screen.getByLabelText('Display Name'), 'He Buyer');
    await user.type(screen.getByLabelText('Legacy Employee ID'), 'WMS_EMP_77001');
    await user.type(screen.getByLabelText('X-Site-Id'), 'STORE-BJ-07');
    await user.click(screen.getByRole('button', { name: 'Add Mapping' }));

    expect(await screen.findByText('WMS_EMP_77001')).toBeInTheDocument();

    // Trigger 3-second pe emergency revocation
    await user.type(screen.getByLabelText('Target Hub User ID'), 'u-store-mgr-08');
    await user.click(screen.getByRole('button', { name: /Revoke User Tokens/i }));

    const dialog = screen.getByRole('dialog', {
      name: /Emergency 3-Second Revocation: u-store-mgr-08/i,
    });
    const confirmBtn = within(dialog).getByRole('button', { name: 'Confirm pe Revocation' });
    expect(confirmBtn).toBeDisabled();

    await user.type(
      within(dialog).getByLabelText('Security Revocation Reason'),
      'Compromised mobile device INC-901',
    );
    expect(confirmBtn).toBeEnabled();
    await user.click(confirmBtn);

    const revokeBanner = await screen.findByTestId('pe-revocation-banner');
    expect(revokeBanner).toHaveTextContent('u-store-mgr-08');
    expect(revokeBanner).toHaveTextContent('pe 3 → 4');
    expect(onMutated).toHaveBeenCalled();
  });
});
