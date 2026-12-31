import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { UNKNOWN_VALUE_LABEL, type ConfirmMessage } from '../../api/bizSessionTypes';
import { ConfirmDiffCard } from './ConfirmDiffCard';

const sampleConfirm: ConfirmMessage = {
  draft_id: 'draft_1',
  draft_revision: 4,
  confirm_token: 'tok_confirm_xyz',
  expires_at: '2026-12-31T02:00:00Z',
  summary_title: '创建商品并配置等级价格',
  has_high_risk: true,
  rows: [
    {
      section_aspect: 'basic',
      field: 'title',
      label: '商品名称',
      before: UNKNOWN_VALUE_LABEL,
      after: '春季防风外套',
      high_risk: false,
    },
    {
      section_aspect: 'level_price',
      field: 'items.default.black_card',
      label: '默认规格 / 黑卡',
      before: '199',
      after: '119',
      high_risk: true,
      risk_reason: '折扣幅度超过 30%',
    },
  ],
};

describe('ConfirmDiffCard (A4)', () => {
  it('renders before -> after rows, explicit 未设置/未核实 label, high-risk highlight, and triggers onConfirm with confirm_token', () => {
    const onConfirm = vi.fn();
    render(<ConfirmDiffCard confirm={sampleConfirm} onConfirm={onConfirm} />);

    expect(screen.getByText('创建商品并配置等级价格')).toBeInTheDocument();
    expect(screen.getByText(/v4/)).toBeInTheDocument();
    expect(screen.getByText(UNKNOWN_VALUE_LABEL)).toBeInTheDocument();
    expect(screen.getByText('折扣幅度超过 30%')).toBeInTheDocument();
    expect(screen.getByText('含高风险变更')).toBeInTheDocument();

    const btn = screen.getByRole('button', { name: '确认保存' });
    expect(btn).toBeEnabled();
    fireEvent.click(btn);
    expect(onConfirm).toHaveBeenCalledWith('tok_confirm_xyz');
  });

  it('disables button and shows superseded state when draft was edited after card generation', () => {
    const onConfirm = vi.fn();
    render(<ConfirmDiffCard confirm={sampleConfirm} superseded={true} onConfirm={onConfirm} />);

    expect(screen.getAllByText('已失效（草稿已更新）').length).toBeGreaterThan(0);
    const btn = screen.getByRole('button', { name: /已失效/ });
    expect(btn).toBeDisabled();
    fireEvent.click(btn);
    expect(onConfirm).not.toHaveBeenCalled();
  });

  it('disables button and shows executed state once confirmed', () => {
    const onConfirm = vi.fn();
    render(<ConfirmDiffCard confirm={sampleConfirm} executed={true} onConfirm={onConfirm} />);

    expect(screen.getAllByText('已确认执行').length).toBeGreaterThan(0);
    const btn = screen.getByRole('button', { name: /已确认执行/ });
    expect(btn).toBeDisabled();
  });
});
