import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { RegisterPage } from '../pages/RegisterPage';

describe('RegisterPage', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('completes the full self-service flow: company+email -> link -> inspect -> set password -> pending review', async () => {
    const onBackToLogin = vi.fn();

    vi.spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            registration: {
              reg_id: 'reg_123',
              company_name: '星云科技',
              email: 'ceo@nebula.com',
              status: 'link_issued',
            },
            register_token: 'regtok_abc',
            register_url: '/hub/?reg_id=reg_123&token=regtok_abc',
          }),
          { status: 201, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            reg_id: 'reg_123',
            company_name: '星云科技',
            email: 'ceo@nebula.com',
            status: 'link_issued',
            expires_at: '2026-12-31T08:00:00Z',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            registration: {
              reg_id: 'reg_123',
              company_name: '星云科技',
              email: 'ceo@nebula.com',
              status: 'pending_review',
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      );

    render(
      <ConfigProvider locale={zhCN}>
        <RegisterPage onBackToLogin={onBackToLogin} />
      </ConfigProvider>,
    );

    fireEvent.change(screen.getByLabelText('企业名称'), { target: { value: '星云科技' } });
    fireEvent.change(screen.getByLabelText('管理员邮箱'), { target: { value: 'ceo@nebula.com' } });
    fireEvent.click(screen.getByRole('button', { name: /登记并获取注册链接/ }));

    expect(await screen.findByText('登记成功，已生成一次性注册链接')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /立即打开注册链接/ }));

    expect(await screen.findByText('ceo@nebula.com')).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText('负责人姓名 / 显示名称'), { target: { value: '张星云' } });
    fireEvent.change(screen.getByLabelText('设置登录密码'), { target: { value: 'NebulaPass123!' } });
    fireEvent.change(screen.getByLabelText('确认密码'), { target: { value: 'NebulaPass123!' } });
    fireEvent.click(screen.getByRole('button', { name: /提交注册并等待审核/ }));

    await waitFor(() => {
      expect(screen.getByText('注册已提交，等待审核')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: '返回登录页' }));
    expect(onBackToLogin).toHaveBeenCalledTimes(1);
  });
});
