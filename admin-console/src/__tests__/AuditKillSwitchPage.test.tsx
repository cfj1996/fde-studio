import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { createControlClient } from '../api/controlClient';
import { AuditKillSwitchPage } from '../pages/AuditKillSwitchPage';

describe('AuditKillSwitchPage — 3-level kill-switch, manual_review unlock & audit trace filter', () => {
  it('toggles Global, Pack, and Capability kill-switches through confirmation guards', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo' });
    const onMutated = vi.fn();

    render(<AuditKillSwitchPage client={client} onDataMutated={onMutated} />);
    await screen.findByTestId('killswitch-card-ks-global');

    // 1. Level 1 Global kill-switch (requires typing GLOBAL + reason)
    await user.selectOptions(
      screen.getByLabelText('Kill-switch mode for ks-global'),
      'disabled',
    );
    await user.click(screen.getByTestId('killswitch-activate-ks-global'));

    const globalDialog = screen.getByRole('dialog', {
      name: /Trip GLOBAL Kill-Switch \(DISABLED\)/i,
    });
    const confirmGlobalBtn = within(globalDialog).getByRole('button', {
      name: 'Confirm Trip Kill-Switch',
    });
    expect(confirmGlobalBtn).toBeDisabled();

    await user.type(
      within(globalDialog).getByLabelText(/Audit Reason/i),
      'Core DB failover maintenance',
    );
    expect(confirmGlobalBtn).toBeDisabled(); // still missing GLOBAL phrase

    await user.type(within(globalDialog).getByLabelText(/Type/i), 'GLOBAL');
    expect(confirmGlobalBtn).toBeEnabled();
    await user.click(confirmGlobalBtn);

    expect(await screen.findByTestId('killswitch-status-ks-global')).toHaveTextContent(
      'ACTIVE · DISABLED',
    );

    // 2. Level 2 Pack kill-switch (readonly)
    await user.click(screen.getByTestId('killswitch-activate-ks-pack-store-replenish'));
    const packDialog = screen.getByRole('dialog', {
      name: /Trip PACK Kill-Switch \(READONLY\)/i,
    });
    await user.type(
      within(packDialog).getByLabelText(/Audit Reason/i),
      'WMS upstream slowdown',
    );
    await user.click(
      within(packDialog).getByRole('button', { name: 'Confirm Trip Kill-Switch' }),
    );
    expect(
      await screen.findByTestId('killswitch-status-ks-pack-store-replenish'),
    ).toHaveTextContent('ACTIVE · READONLY');

    // 3. Level 3 Capability kill-switch (disabled)
    await user.click(screen.getByTestId('killswitch-activate-ks-cap-adjust-price'));
    const capDialog = screen.getByRole('dialog', {
      name: /Trip CAPABILITY Kill-Switch \(DISABLED\)/i,
    });
    await user.type(
      within(capDialog).getByLabelText(/Audit Reason/i),
      'Pricing rule hotfix',
    );
    await user.click(
      within(capDialog).getByRole('button', { name: 'Confirm Trip Kill-Switch' }),
    );
    expect(
      await screen.findByTestId('killswitch-status-ks-cap-adjust-price'),
    ).toHaveTextContent('ACTIVE · DISABLED');

    // Clear the global kill-switch
    await user.click(screen.getByTestId('killswitch-clear-ks-global'));
    const clearDialog = screen.getByRole('dialog', { name: /Clear GLOBAL Kill-Switch/i });
    await user.click(within(clearDialog).getByRole('button', { name: 'Confirm Clear' }));
    expect(await screen.findByTestId('killswitch-status-ks-global')).toHaveTextContent('NOMINAL');
    expect(onMutated).toHaveBeenCalled();
  });

  it('reconciles and unlocks a non-idempotent manual_review object lock with confirmation guard', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo' });

    render(<AuditKillSwitchPage client={client} onDataMutated={vi.fn()} />);

    expect(await screen.findByTestId('manual-lock-status-chg-77210')).toHaveTextContent(
      'OBJECT LOCKED (409)',
    );

    await user.click(screen.getByTestId('reconcile-unlock-btn-chg-77210'));
    const modal = screen.getByRole('dialog', { name: /Reconcile & Unlock: chg-77210/i });
    const confirmUnlockBtn = within(modal).getByRole('button', {
      name: 'Confirm Reconcile & Unlock',
    });
    expect(confirmUnlockBtn).toBeDisabled();

    await user.selectOptions(
      within(modal).getByLabelText('Reconciliation Verdict'),
      'confirm_downstream_committed',
    );
    await user.type(
      within(modal).getByLabelText(/Reconciliation Ticket/i),
      'INC-9921 confirmed committed in WMS Oracle DB',
    );
    await user.type(
      within(modal).getByLabelText(/Type/i),
      'wms:replenish_order:PO-20261227-0088',
    );
    expect(confirmUnlockBtn).toBeEnabled();
    await user.click(confirmUnlockBtn);

    expect(await screen.findByTestId('manual-lock-status-chg-77210')).toHaveTextContent(
      'resolved_confirmed',
    );
  });

  it('filters immutable audit logs by X-Hub-Trace-Id and expands PII-masked diff snapshots', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo' });

    render(<AuditKillSwitchPage client={client} onDataMutated={vi.fn()} />);
    await screen.findByTestId('audit-row-hub-tr-882410');
    expect(screen.getByTestId('audit-row-hub-tr-882301')).toBeInTheDocument();

    // Filter by X-Hub-Trace-Id
    await user.type(
      screen.getByLabelText(/Search X-Hub-Trace-Id/i),
      'hub-tr-882410',
    );
    await user.click(screen.getByRole('button', { name: /Filter Logs/i }));

    expect(await screen.findByTestId('audit-row-hub-tr-882410')).toBeInTheDocument();
    expect(screen.queryByTestId('audit-row-hub-tr-882301')).not.toBeInTheDocument();

    // Expand Diff snapshot and check PII masking + header stripping
    await user.click(screen.getByRole('button', { name: 'Inspect Diff' }));
    const diffSection = await screen.findByTestId('audit-diff-aud-5001');
    expect(diffSection).toHaveTextContent('138****9021');
    expect(diffSection).toHaveTextContent('contactPhone, supplierBankAccount');
    expect(diffSection).toHaveTextContent('Authorization, X-Hub-Sig, Cookie');
  });
});
