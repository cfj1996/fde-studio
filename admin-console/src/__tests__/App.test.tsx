import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { createControlClient } from '../api/controlClient';
import { App } from '../App';

describe('App — Sidebar navigation & topbar operational status indicators', () => {
  it('renders env lock badge, Fail-Closed health, circuit breaker state, and navigates all 4 workspaces', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });

    render(<App client={client} />);

    // Topbar health badges
    expect(await screen.findByTestId('topbar-perm-health')).toHaveTextContent(
      'Fail-Closed Perms: 3/4 Healthy',
    );
    expect(screen.getByTestId('topbar-cb-health')).toHaveTextContent(
      'Circuit Breakers: 1 OPEN',
    );
    expect(screen.getByTestId('topbar-connection-mode')).toHaveTextContent('Demo Fallback');

    // Workspace 1 default
    expect(
      screen.getByRole('heading', { name: /System Connectors & KMS Secrets/i }),
    ).toBeInTheDocument();

    // Navigate to Workspace 2: Packs & Releases
    await user.click(screen.getByRole('button', { name: /Packs & Releases/i }));
    expect(
      await screen.findByRole('heading', { name: /Packs & Release Governance/i }),
    ).toBeInTheDocument();

    // Navigate to Workspace 3: Identity & Platform Ops
    await user.click(screen.getByRole('button', { name: /Identity & Platform Ops/i }));
    expect(
      await screen.findByRole('heading', { name: /Identity Mapping & Platform Ops/i }),
    ).toBeInTheDocument();

    // Navigate to Workspace 4: Audit, Locks & Kill-Switch and trip a pack switch to verify live topbar counter
    await user.click(screen.getByRole('button', { name: /Audit, Locks & Kill-Switch/i }));
    expect(
      await screen.findByRole('heading', {
        name: /Audit, Manual Review & 3-Level Kill-Switch/i,
      }),
    ).toBeInTheDocument();

    await user.click(screen.getByTestId('killswitch-activate-ks-pack-store-replenish'));
    const dialog = screen.getByRole('dialog');
    await user.type(within(dialog).getByLabelText(/Audit Reason/i), 'Emergency drill');
    await user.click(within(dialog).getByRole('button', { name: 'Confirm Trip Kill-Switch' }));

    expect(await screen.findByTestId('topbar-active-killswitches')).toHaveTextContent(
      '1 Kill-Switch Active',
    );
  });
});
