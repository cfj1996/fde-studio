import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { createPlatformClient } from '../api/platformClient';
import { App } from '../App';

describe('Ops Commercial Billing Tabs (CNY Ledger, Pricing/SKU, Corporate Orders)', () => {
  it('renders CNY profit ledger, retail pricing/packages, and approves corporate transfer order', async () => {
    const user = userEvent.setup();
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_billing' });
    render(<App initialClient={client} initialRole="vendor_billing" initialTab="billing" />);

    // Wait for billing page to render
    expect(await screen.findByText('CNY 账本与毛利')).toBeInTheDocument();

    // Tab 2: CNY Ledger & Profit
    await user.click(screen.getByText('CNY 账本与毛利'));
    expect(await screen.findByText('30日平台毛利')).toBeInTheDocument();
    expect(await screen.findByText('Acme Retail')).toBeInTheDocument();

    // Tab 3: Retail Pricing & Packages
    await user.click(screen.getByText('场景零售定价与套餐'));
    expect(await screen.findByText('Studio 全能规划与建模')).toBeInTheDocument();
    expect(await screen.findByText('团队标准包')).toBeInTheDocument();

    // Tab 4: Corporate Orders Review & Approve
    await user.click(screen.getByText('对公订单审核'));
    expect(await screen.findByText('ord_demo_001')).toBeInTheDocument();
    await user.click(screen.getByTestId('approve-order-ord_demo_001'));
    // Confirm AntD Popconfirm
    const confirmBtn = await screen.findByRole('button', { name: /确认入账/ });
    await user.click(confirmBtn);

    await waitFor(() => {
      expect(screen.getByText('已到账入账')).toBeInTheDocument();
    });
  }, 15000);
});
