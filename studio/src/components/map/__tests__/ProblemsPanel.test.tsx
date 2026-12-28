import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { ProblemsPanel } from '../workbench/ProblemsPanel';
import type { ProblemNodeItem, ProblemsPageResult } from '../../../types/workbench';

function makeProblemItem(idx: number, unreviewedOnly = false): ProblemNodeItem {
  return {
    nodeId: `order.cap_${idx}`,
    nodeTitle: `功能节点 ${idx}`,
    domainId: 'dom.orders',
    breadcrumb: ['订单域', '售后模块'],
    issues: unreviewedOnly
      ? [{ code: 'UNREVIEWED_CHANGES', message: '待人工确认' }]
      : [
          { code: 'MISSING_PERMISSIONS', message: '缺少权限标识' },
          { code: 'UNREVIEWED_CHANGES', message: '待人工确认' },
        ],
  };
}

describe('ProblemsPanel (BDD #1-#6, Review Focus #2)', () => {
  it('renders 3 tabs, unmapped banner, node-merged issue badges, and handles J/K/Enter keyboard nav while ignoring input focus', () => {
    const onSelectNode = vi.fn();
    const onFixNode = vi.fn();
    const onOpenUnmapped = vi.fn();
    const page: ProblemsPageResult = {
      items: [makeProblemItem(1), makeProblemItem(2), makeProblemItem(3)],
      totals: {
        configMissingNodes: 3,
        unreviewedOnlyNodes: 2,
        pendingProposals: 1,
        unmappedFacts: 12,
        byCode: { MISSING_PERMISSIONS: 3, UNREVIEWED_CHANGES: 5 },
      },
    };

    render(
      <ProblemsPanel
        open
        height={220}
        activeTab="config_missing"
        onTabChange={vi.fn()}
        problemPage={page}
        proposals={[]}
        loading={false}
        selectedNodeId={null}
        domainFilter=""
        codeFilter=""
        domains={[{ id: 'dom.orders', title: '订单域' }]}
        onDomainFilterChange={vi.fn()}
        onCodeFilterChange={vi.fn()}
        onSelectProblemNode={onSelectNode}
        onFixProblemNode={onFixNode}
        onBatchConfirm={vi.fn()}
        onSelectProposal={vi.fn()}
        onOpenUnmapped={onOpenUnmapped}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByTestId('problems-tab-config_missing').textContent).toContain('3');
    expect(screen.getByTestId('problems-tab-unreviewed_only').textContent).toContain('2');
    expect(screen.getByTestId('problems-tab-proposals').textContent).toContain('1');
    expect(screen.getByTestId('problems-unmapped-banner').textContent).toContain('12');

    // Node-merged row displays both badges
    const row0 = screen.getByTestId('problem-row-order.cap_1');
    expect(row0.textContent).toContain('缺权限标识');

    // J moves focus to row 1, Enter fixes it with jumpSection = 'permissions'
    const panel = screen.getByTestId('problems-panel');
    fireEvent.keyDown(panel, { key: 'j' });
    fireEvent.keyDown(panel, { key: 'Enter' });
    expect(onFixNode).toHaveBeenCalledWith(expect.objectContaining({ nodeId: 'order.cap_2' }), 'permissions');

    // Review Focus #2: J inside an input MUST NOT move focus
    onFixNode.mockClear();
    const input = document.createElement('input');
    panel.appendChild(input);
    input.focus();
    fireEvent.keyDown(input, { key: 'j' });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onFixNode).not.toHaveBeenCalled();

    fireEvent.click(screen.getByTestId('problems-unmapped-banner'));
    expect(onOpenUnmapped).toHaveBeenCalledTimes(1);
  });

  it('supports batch confirm on unreviewed_only tab (BDD #4) and virtualizes 5,000 rows to <= 50 DOM nodes (BDD #5)', () => {
    const onBatchConfirm = vi.fn();
    const items5k = Array.from({ length: 5000 }, (_, i) => makeProblemItem(i, true));
    const page: ProblemsPageResult = {
      items: items5k,
      totals: {
        configMissingNodes: 0,
        unreviewedOnlyNodes: 5000,
        pendingProposals: 0,
        unmappedFacts: 0,
        byCode: { UNREVIEWED_CHANGES: 5000 },
      },
    };

    render(
      <ProblemsPanel
        open
        height={220}
        activeTab="unreviewed_only"
        onTabChange={vi.fn()}
        problemPage={page}
        proposals={[]}
        loading={false}
        selectedNodeId={null}
        domainFilter=""
        codeFilter=""
        domains={[{ id: 'dom.orders', title: '订单域' }]}
        onDomainFilterChange={vi.fn()}
        onCodeFilterChange={vi.fn()}
        onSelectProblemNode={vi.fn()}
        onFixProblemNode={vi.fn()}
        onBatchConfirm={onBatchConfirm}
        onSelectProposal={vi.fn()}
        onOpenUnmapped={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    const renderedRows = screen.getAllByTestId(/^problem-row-/);
    expect(renderedRows.length).toBeLessThanOrEqual(50);

    fireEvent.click(screen.getByTestId('problem-check-order.cap_0'));
    fireEvent.click(screen.getByTestId('problem-check-order.cap_1'));
    fireEvent.click(screen.getByTestId('problems-batch-confirm-btn'));
    expect(onBatchConfirm).toHaveBeenCalledWith(['order.cap_0', 'order.cap_1']);
  });
});
