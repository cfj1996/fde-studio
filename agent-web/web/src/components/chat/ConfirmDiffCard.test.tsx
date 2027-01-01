import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ConfirmDiffCard, UNKNOWN_VALUE_LABEL, type ProtocolDiffRow } from '@fde/a2ui-kit';

const sampleRows: ProtocolDiffRow[] = [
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
];

describe('Shared @fde/a2ui-kit ConfirmDiffCard integration', () => {
  it('renders before -> after rows, high-risk badge, and triggers onConfirm with confirm_token', () => {
    const onConfirm = vi.fn();
    render(
      <ConfirmDiffCard
        title="创建商品并配置等级价格"
        subtitle="草稿 v4"
        rows={sampleRows}
        hasHighRisk={true}
        mode="confirm"
        confirmToken="tok_confirm_xyz"
        onConfirm={onConfirm}
      />,
    );

    expect(screen.getByText('创建商品并配置等级价格')).toBeInTheDocument();
    expect(screen.getByText(UNKNOWN_VALUE_LABEL)).toBeInTheDocument();
    expect(screen.getByText(/折扣幅度超过 30%/)).toBeInTheDocument();
    expect(screen.getByText(/高风险/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /确认/ }));
    expect(onConfirm).toHaveBeenCalledWith('tok_confirm_xyz', undefined);
  });

  it('disables confirmation when superseded or already executed', () => {
    const onConfirm = vi.fn();
    const { rerender } = render(
      <ConfirmDiffCard
        title="批量调价"
        rows={sampleRows}
        superseded={true}
        onConfirm={onConfirm}
      />,
    );
    expect(screen.getAllByText('已失效（草稿已更新）').length).toBeGreaterThan(0);

    rerender(
      <ConfirmDiffCard
        title="批量调价"
        rows={sampleRows}
        executed={true}
        onConfirm={onConfirm}
      />,
    );
    expect(screen.getAllByText('已确认执行').length).toBeGreaterThan(0);
  });
});
