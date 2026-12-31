import { fireEvent, render, screen } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { describe, expect, it } from 'vitest';
import { AccountsPage } from '../pages/AccountsPage';

describe('AccountsPage', () => {
  it('renders members, invites, developer tokens, access requests, and security sessions tabs in demo mode', async () => {
    render(
      <ConfigProvider locale={zhCN}>
        <AccountsPage mode="demo" />
      </ConfigProvider>,
    );

    expect(await screen.findByText('账号与邀请管理')).toBeInTheDocument();
    expect(await screen.findByText('陈管理员')).toBeInTheDocument();

    fireEvent.click(screen.getByText(/邀请记录/i));
    expect(await screen.findByText('ops@acme.com')).toBeInTheDocument();

    const tokenTab = screen
      .getAllByText(/Studio 开发者令牌/i)
      .find((el) => el.closest('[role="tab"]'))!;
    fireEvent.click(tokenTab);
    expect(await screen.findByText('MacBook Studio')).toBeInTheDocument();

    fireEvent.click(screen.getByText(/权限申请审批/i));
    expect(await screen.findByText('mall.orders.refund')).toBeInTheDocument();

    fireEvent.click(screen.getByText(/安全与设备/i));
    expect(await screen.findByText('Chrome on macOS')).toBeInTheDocument();
    expect(screen.getByText(/一键退出全部设备/i)).toBeInTheDocument();
  });
});
