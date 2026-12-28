import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { OutlineTree } from '../workbench/OutlineTree';
import { StepBar } from '../workbench/StepBar';
import type { OutlineChildItem } from '../../../types/workbench';

describe('OutlineTree & StepBar (BDD #7, #8, #10, #11)', () => {
  it('loads L0 roots lazily once, expands children on click, and follows canvas selection (BDD #7 & #8)', async () => {
    const loadChildren = vi.fn(async (parentId: string | null): Promise<OutlineChildItem[]> => {
      if (parentId === null) {
        return [
          { nodeId: 'dom.orders', level: 0, title: '订单域', lightState: 'warm', problemCount: 2, childCount: 1 },
          { nodeId: 'dom.stock', level: 0, title: '库存域', lightState: 'lit', problemCount: 0, childCount: 0 },
        ];
      }
      if (parentId === 'dom.orders') {
        return [
          { nodeId: 'mod.orders.refund', level: 1, title: '售后模块', lightState: 'warm', problemCount: 2, childCount: 1 },
        ];
      }
      return [
        { nodeId: 'order.refund', level: 2, title: '发起退款', lightState: 'warm', problemCount: 2, childCount: 0 },
      ];
    });
    const onSelect = vi.fn();
    const onOpenDetail = vi.fn();

    const { rerender } = render(
      <OutlineTree
        open
        width={260}
        loadChildren={loadChildren}
        selectedNodeId={null}
        selectedAncestors={[]}
        refreshToken={0}
        onSelectNode={onSelect}
        onOpenDetail={onOpenDetail}
        onClose={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByTestId('outline-node-dom.orders')).toBeInTheDocument());
    expect(loadChildren).toHaveBeenCalledTimes(1);
    expect(loadChildren).toHaveBeenCalledWith(null);
    expect(screen.getByTestId('outline-node-dom.orders').textContent).toContain('2');

    // Follow canvas selection auto-expands ancestor chain (BDD #8)
    rerender(
      <OutlineTree
        open
        width={260}
        loadChildren={loadChildren}
        selectedNodeId="order.refund"
        selectedAncestors={['dom.orders', 'mod.orders.refund']}
        refreshToken={0}
        onSelectNode={onSelect}
        onOpenDetail={onOpenDetail}
        onClose={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByTestId('outline-node-order.refund')).toBeInTheDocument());
    expect(screen.getByTestId('outline-node-order.refund')).toHaveAttribute('data-selected', 'true');

    fireEvent.doubleClick(screen.getByTestId('outline-node-order.refund'));
    expect(onOpenDetail).toHaveBeenCalledWith('order.refund');
  });

  it('shows non-blocking 5-step bar with dynamic primary CTA and allows jumping to Release at any step (BDD #10 & #11)', () => {
    const onOpenRelease = vi.fn();
    const onPrimaryAction = vi.fn();

    render(
      <StepBar
        projectName="商城售后退款"
        sourcesCount={2}
        totalNodes={10}
        litCount={4}
        releasedCount={0}
        unreleasedLitCount={4}
        configMissingNodes={3}
        unreviewedOnlyNodes={2}
        pendingProposals={0}
        simulatedPassedInSession={false}
        onBackToProjects={vi.fn()}
        onOpenSources={vi.fn()}
        onGenerateOrFitMap={vi.fn()}
        onFocusProblems={onPrimaryAction}
        onOpenSimulate={vi.fn()}
        onOpenRelease={onOpenRelease}
        onOpenCommandPalette={vi.fn()}
        onOpenSettings={vi.fn()}
      />,
    );

    expect(screen.getByTestId('step-bar-step-1')).toHaveAttribute('data-step-state', 'done');
    expect(screen.getByTestId('step-bar-step-2')).toHaveAttribute('data-step-state', 'done');
    expect(screen.getByTestId('step-bar-step-3')).toHaveAttribute('data-step-state', 'active');
    expect(screen.getByTestId('step-bar-primary-cta').textContent).toContain('下一个问题');

    // Non-blocking: clicking step 5 Release still opens release modal
    fireEvent.click(screen.getByTestId('step-bar-step-5'));
    expect(onOpenRelease).toHaveBeenCalledTimes(1);
  });
});
