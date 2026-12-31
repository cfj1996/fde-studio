import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { createControlClient } from '../api/controlClient';
import { setActiveLocale } from '../i18n';
import { App } from '../App';

beforeEach(() => {
  setActiveLocale('en-US');
});

describe('App — Unified FDE Hub navigation & operational status indicators', () => {
  it('defaults to 业务包与灰度 and navigates across unified FDE Hub tabs', async () => {
    const user = userEvent.setup();
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });

    render(<App client={client} />);

    // Topbar health badges
    expect(await screen.findByTestId('topbar-perm-health')).toHaveTextContent(
      'Fail-Closed Perms: 3/4 Healthy',
    );
    expect(screen.getByTestId('topbar-connection-mode')).toHaveTextContent('Demo Fallback');

    // Default unified workspace: 业务包与灰度
    expect(await screen.findByText('业务包与灰度发布')).toBeInTheDocument();

    // Navigate to Knowledge Base
    await user.click(screen.getByRole('button', { name: /Rule Knowledge Base|规则知识库/i }));
    expect(
      await screen.findByRole('heading', { name: /Governed Rule Knowledge Base/i }),
    ).toBeInTheDocument();

    // Navigate to Identity & Platform Ops
    await user.click(screen.getByRole('button', { name: /Identity & Platform Ops/i }));
    expect(
      await screen.findByRole('heading', { name: /Identity Mapping & Platform Ops/i }),
    ).toBeInTheDocument();
  });
});
