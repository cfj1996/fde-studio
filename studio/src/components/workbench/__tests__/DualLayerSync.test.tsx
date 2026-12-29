import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { CapabilityWorkbench } from '../CapabilityWorkbench';

describe('DualLayerSync (T043 · US5 BDD #2)', () => {
  it('synchronizes L1 StrategyTab <-> L2 ContractTab YAML/CEL losslessly while protecting complex CEL blocks', () => {
    render(
      <CapabilityWorkbench
        packDir="/tmp/pack"
        capabilityId="wms.inventory.adjust"
        title="仓储库存调账"
        actionKind="mutation"
        onRunLiveVerify={vi.fn()}
      />,
    );

    // 1. Adjust threshold on L1 StrategyTab
    const maxInput = screen.getByTestId('strategy-max-delta') as HTMLInputElement;
    fireEvent.change(maxInput, { target: { value: '80' } });

    // 2. Switch to L2 ContractTab and verify YAML updated, then append a complex hand-written CEL rule
    fireEvent.click(screen.getByTestId('workbench-tab-contract'));
    const editor = screen.getByTestId('contract-yaml-editor') as HTMLTextAreaElement;
    expect(editor.value).toContain('input.delta >= -80 && input.delta <= 80');

    const complexRule = [
      editor.value.trimEnd(),
      '  - id: vip_warehouse_guard',
      '    expr: "input.warehouse_id != \'wh_frozen\' && size(input.reason) >= 6"',
      '    message: "冻结仓禁止调账且必须填写不少于6字原因"',
      '',
    ].join('\n');
    fireEvent.change(editor, { target: { value: complexRule } });

    // 3. Switch back to L1 StrategyTab: complex CEL rule MUST be shown as a protected block
    fireEvent.click(screen.getByTestId('workbench-tab-strategy'));
    expect(screen.getByTestId('protected-cel-blocks')).toBeTruthy();
    expect(screen.getByTestId('protected-cel-vip_warehouse_guard').textContent).toContain(
      "input.warehouse_id != 'wh_frozen'",
    );

    // 4. Modify L1 threshold again (80 -> 30) and switch back to L2: hand-written CEL MUST survive 100% intact!
    fireEvent.change(screen.getByTestId('strategy-max-delta'), { target: { value: '30' } });
    fireEvent.click(screen.getByTestId('workbench-tab-contract'));
    const finalYaml = (screen.getByTestId('contract-yaml-editor') as HTMLTextAreaElement).value;
    expect(finalYaml).toContain('input.delta >= -30 && input.delta <= 30');
    expect(finalYaml).toContain('vip_warehouse_guard');
    expect(finalYaml).toContain("input.warehouse_id != 'wh_frozen' && size(input.reason) >= 6");
  });
});
