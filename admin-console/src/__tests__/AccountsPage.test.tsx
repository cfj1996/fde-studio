import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { describe, expect, it } from 'vitest';
import { AccountsPage } from '../pages/AccountsPage';

describe('AccountsPage', () => {
  it('renders members, invites, developer tokens, access requests, and security sessions tabs in demo mode', async () => {
    const user = userEvent.setup();
    render(
      <ConfigProvider locale={zhCN}>
        <AccountsPage mode="demo" />
      </ConfigProvider>,
    );

    expect(await screen.findByText('账号与邀请管理')).toBeInTheDocument();
    expect(await screen.findByText('陈管理员')).toBeInTheDocument();

    // Switch to invites tab
    await user.click(screen.getByRole('tab', { name: /邀请记录/i }));
    expect(await screen.findByText('ops@acme.com')).toBeInTheDocument();

    // Switch to developer tokens tab
    await user.click(screen.getByRole('tab', { name: /Studio 开发者令牌/i }));
    expect(await screen.findByText('MacBook Studio')).toBeInTheDocument();

    // Switch to access requests tab
    await user.click(screen.getByRole('tab', { name: /权限申请审批/i }));
    expect(await screen.findByText('mall.orders.refund')).toBeInTheDocument();

    // Switch to security & sessions tab
    await user.click(screen.getByRole('tab', { name: /安全与设备/i }));
    expect(await screen.findByText('Chrome on macOS')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /一键退出全部设备/i })).toBeInTheDocument();
  }, 15000);
});
