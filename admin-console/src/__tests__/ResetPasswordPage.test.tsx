import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ResetPasswordPage } from '../pages/ResetPasswordPage';

describe('ResetPasswordPage', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('shows unavailable result when reset link is invalid or expired', async () => {
    const onDone = vi.fn();
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          error: { code: 'reset_invalid', message: '重置链接已过期' },
        }),
        { status: 401, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    render(
      <ConfigProvider locale={zhCN}>
        <ResetPasswordPage resetId="rst_bad" token="bad" onDone={onDone} />
      </ConfigProvider>,
    );

    expect(await screen.findByText('重置链接不可用')).toBeInTheDocument();
    expect(screen.getByText('重置链接已过期')).toBeInTheDocument();
  });

  it('inspects valid link, resets password, and returns tenantId + email to login', async () => {
    const user = userEvent.setup();
    const onDone = vi.fn();
    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            reset_id: 'rst_1',
            tenant_id: 'ten_acme',
            email: 'bob@acme.com',
            expires_at: '2026-12-31T10:00:00Z',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({ status: 'password_reset' }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      );

    render(
      <ConfigProvider locale={zhCN}>
        <ResetPasswordPage resetId="rst_1" token="tok_1" onDone={onDone} />
      </ConfigProvider>,
    );

    expect(await screen.findByText('bob@acme.com')).toBeInTheDocument();
    await user.type(screen.getByLabelText('新密码'), 'NewResetPass123!');
    await user.type(screen.getByLabelText('确认新密码'), 'NewResetPass123!');
    await user.click(screen.getByRole('button', { name: /确认重置密码/ }));

    await waitFor(() => {
      expect(screen.getByText('密码重置成功')).toBeInTheDocument();
    });

    await user.click(screen.getByRole('button', { name: '前往登录' }));
    expect(onDone).toHaveBeenCalledWith({
      tenantId: 'ten_acme',
      email: 'bob@acme.com',
    });
  });
});
