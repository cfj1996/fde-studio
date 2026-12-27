import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { createPlatformClient } from '../api/platformClient';
import { App } from '../App';

describe('BillingQuotaPage: Circuit-Breaker Visual State & Threshold Updates', () => {
  it('displays tripped hard-cutoff, near-limit, and OK statuses and recovers tripped tenant when threshold is raised', async () => {
    const user = userEvent.setup();
    // Explicitly test as vendor_billing to confirm billing operators CAN edit budget thresholds
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_billing' });
    render(<App initialClient={client} initialRole="vendor_billing" initialTab="billing" />);

    // Initial seed: tenant-acmecorp-retail has $104.80 / $100.00 and 3.18M / 3.0M tokens -> TRIPPED_HARD_CUTOFF
    expect(
      await screen.findByTestId('breaker-status-tenant-acmecorp-retail'),
    ).toHaveTextContent('TRIPPED_HARD_CUTOFF');
    expect(screen.getByTestId('breaker-status-tenant-huadong-fin')).toHaveTextContent(
      'NEAR_LIMIT',
    );
    expect(screen.getByTestId('breaker-status-tenant-xingchen-mfg')).toHaveTextContent(
      'OK',
    );
    expect(screen.getByTestId('tripped-tenants-count')).toHaveTextContent('1');

    // Open inline budget threshold editor for the tripped tenant
    await user.click(screen.getByTestId('edit-budget-tenant-acmecorp-retail'));

    const dailyUsdInput = screen.getByLabelText('tenant-acmecorp-retail 日预算上限 USD');
    const dailyTokenInput = screen.getByLabelText('tenant-acmecorp-retail 日 Token 硬上限');

    await user.clear(dailyUsdInput);
    await user.type(dailyUsdInput, '250');
    await user.clear(dailyTokenInput);
    await user.type(dailyTokenInput, '6000000');

    await user.click(screen.getByTestId('save-budget-tenant-acmecorp-retail'));

    await waitFor(() => {
      expect(
        screen.getByTestId('breaker-status-tenant-acmecorp-retail'),
      ).toHaveTextContent('OK');
      expect(screen.getByTestId('tripped-tenants-count')).toHaveTextContent('0');
    });
  });
});
