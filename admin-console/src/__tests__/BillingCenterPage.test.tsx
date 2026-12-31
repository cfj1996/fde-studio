import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { BillingCenterPage } from '../pages/billing/BillingCenterPage';

describe('Hub Admin Console: BillingCenterPage (账单与额度)', () => {
  it('renders balance overview, usage analytics, and submits corporate transfer order', async () => {
    const user = userEvent.setup();
    render(<BillingCenterPage accessToken={null} mode="demo" />);

    // 1. Overview shows CNY balance breakdown & 7-day gift expiry warning
    expect(await screen.findByText('账单与额度中心')).toBeInTheDocument();
    expect(await screen.findByText(/将在 7 天内到期/)).toBeInTheDocument();
    expect(screen.getByText('¥549.00')).toBeInTheDocument();

    // 2. Save internal controls
    await user.click(screen.getByTestId('save-billing-controls'));
    expect(await screen.findByText('企业内部消耗预警与单人日限额已保存')).toBeInTheDocument();

    // 3. Usage analytics renders scene usage without leaking upstream cost/model
    await user.click(screen.getByText('用量分析'));
    expect(await screen.findByText('多维度用量汇总')).toBeInTheDocument();
    expect(screen.getByText('studio_map_plan')).toBeInTheDocument();
    expect(screen.queryByText(/cost_cny_micros/)).not.toBeInTheDocument();

    // 4. Corporate transfer order submission (no online payment in Phase 1)
    await user.click(screen.getByText('套餐与对公充值'));
    expect(await screen.findByText('团队标准包')).toBeInTheDocument();
    await user.click(screen.getByTestId('order-pkg-pro-499'));

    const voucherInput = await screen.findByPlaceholderText(/CMB-20260401/);
    await user.type(voucherInput, 'BANK-2026-778899');
    await user.click(screen.getByRole('button', { name: '提交订单' }));

    await waitFor(() => {
      expect(screen.getByText('待财务审核')).toBeInTheDocument();
    });
  }, 15000);
});
