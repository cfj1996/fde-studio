import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AcceptInvitePage } from '../pages/AcceptInvitePage';

describe('AcceptInvitePage', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('shows unavailable result immediately when invite inspect fails', async () => {
    const onDone = vi.fn();
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          error: { code: 'invite_invalid', message: '邀请已过期或已使用' },
        }),
        { status: 401, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    render(
      <ConfigProvider locale={zhCN}>
        <AcceptInvitePage inviteId="inv_exp" token="bad" onDone={onDone} />
      </ConfigProvider>,
    );

    expect(await screen.findByText('邀请链接不可用')).toBeInTheDocument();
    expect(screen.getByText('邀请已过期或已使用')).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: '返回登录页' }));
    expect(onDone).toHaveBeenCalledWith();
  });

  it('inspects valid invite, activates account, and passes tenantId + email back to login', async () => {
    const user = userEvent.setup();
    const onDone = vi.fn();
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            invite_id: 'inv_ok',
            tenant_id: 'ten_acme',
            email: 'alice@acme.com',
            display_name: 'Alice',
            role: 'fde_developer',
            status: 'pending',
            expires_at: '2026-12-31T10:00:00Z',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            user: {
              user_id: 'usr_1',
              tenant_id: 'ten_acme',
              email: 'alice@acme.com',
            },
          }),
          { status: 201, headers: { 'Content-Type': 'application/json' } },
        ),
      );

    render(
      <ConfigProvider locale={zhCN}>
        <AcceptInvitePage inviteId="inv_ok" token="tok_ok" onDone={onDone} />
      </ConfigProvider>,
    );

    expect(await screen.findByText('alice@acme.com')).toBeInTheDocument();
    expect(screen.getByText('Studio 开发者')).toBeInTheDocument();
    expect(screen.getByDisplayValue('Alice')).toBeInTheDocument();

    await user.type(screen.getByLabelText('设置登录密码'), 'StrongPass123!');
    await user.type(screen.getByLabelText('确认密码'), 'StrongPass123!');
    await user.click(screen.getByRole('button', { name: /确认激活/ }));

    await waitFor(() => {
      expect(screen.getByText('账号激活成功')).toBeInTheDocument();
    });
    expect(fetchMock).toHaveBeenCalledTimes(2);

    await user.click(screen.getByRole('button', { name: '前往登录' }));
    expect(onDone).toHaveBeenCalledWith({
      tenantId: 'ten_acme',
      email: 'alice@acme.com',
    });
  });
});
