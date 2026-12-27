import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { createControlClient } from '../api/controlClient';
import { PacksPage } from '../pages/PacksPage';

describe('PacksPage — Env-mismatch install block, canary & 1-click rollback', () => {
  it('displays ErrEnvMismatch warning and blocks install when connector.env != hub.env', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });

    render(<PacksPage client={client} onDataMutated={vi.fn()} />);

    // Mismatched pack (rel-20261227-02 has mall-api: dev on a prod Hub)
    const warning = await screen.findByTestId('env-mismatch-warning-rel-20261227-02');
    expect(warning).toHaveTextContent('ErrEnvMismatch');
    expect(warning).toHaveTextContent('mall-api (dev != prod)');

    const blockedBtn = screen.getByTestId('install-btn-rel-20261227-02');
    expect(blockedBtn).toBeDisabled();
    expect(blockedBtn).toHaveTextContent('Blocked (Env Mismatch)');

    // Matched pack (rel-20261227-01 has prod connectors) is enabled and installs cleanly
    const matchedBadge = screen.getByTestId('env-check-ok-rel-20261227-01');
    expect(matchedBadge).toHaveTextContent('Env Match Passed (PROD)');

    const approveBtn = screen.getByTestId('install-btn-rel-20261227-01');
    expect(approveBtn).toBeEnabled();
    await user.click(approveBtn);

    const installedRow = await screen.findByTestId('installed-pack-store-replenish');
    expect(installedRow).toHaveTextContent('v2.2.0');
  });

  it('performs 1-click rollback behind confirmation guard and shows version-pinned workspaces', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });

    render(<PacksPage client={client} onDataMutated={vi.fn()} />);
    await screen.findByTestId('installed-pack-store-replenish');

    // Version-pinned workspaces are visible
    expect(screen.getByText('ws-90418a')).toBeInTheDocument();
    expect(screen.getByText(/pack v2\.1\.0 · surface v2\.1\.0/)).toBeInTheDocument();

    // Trigger 1-click rollback on store-replenish (2.1.0 -> 2.0.3)
    await user.click(screen.getByRole('button', { name: 'Rollback store-replenish' }));
    const dialog = screen.getByRole('dialog', { name: /1-Click Rollback: store-replenish/i });
    await user.click(within(dialog).getByRole('button', { name: 'Confirm Rollback' }));

    const updatedRow = await screen.findByTestId('installed-pack-store-replenish');
    expect(updatedRow).toHaveTextContent('v2.0.3');
    expect(updatedRow).toHaveTextContent('rolled_back');
  });
});
