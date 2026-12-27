import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import {
  A2UISurfaceRenderer,
  DiffViewer,
  FloorSlotBoard,
  SkuDataTable,
  computeStructuredDiff,
  createDemoWorkspaces,
} from '../index';
import type { A2UISurfaceTemplate } from '../types/a2ui';

describe('A2UI Surface Renderer, Stable-ID Selection, FloorSlotBoard & DiffViewer', () => {
  it('renders a declarative A2UI surface and dispatches semantic field & stable-ID SKU actions', async () => {
    const user = userEvent.setup();
    const [storeWs] = createDemoWorkspaces();
    const onDispatch = vi.fn();

    render(
      <A2UISurfaceRenderer
        surface={storeWs.surface}
        baseSnapshot={storeWs.baseSnapshot}
        draftState={storeWs.draftState}
        workspaceId={storeWs.workspaceId}
        ownerId={storeWs.ownerId}
        onDispatchAction={onDispatch}
      />,
    );

    expect(screen.getByTestId('a2ui-surface-store.replenish.surface.v1')).toBeInTheDocument();
    expect(screen.getByText('Store Morning Replenishment & Near-Expiry Discount')).toBeInTheDocument();

    // Stable-ID SKU row selection
    const yogurtCheckbox = screen.getByLabelText('Select SKU SKU-YOGURT-009');
    await user.click(yogurtCheckbox);
    expect(onDispatch).toHaveBeenCalledWith({
      type: 'select_sku_rows',
      payload: { selectedIds: ['SKU-MILK-001', 'SKU-YOGURT-009'] },
    });

    // Inline SKU price edit dispatches semantic targetId = skuId
    const priceInput = screen.getByLabelText('Sale Price for SKU-MILK-001');
    await user.clear(priceInput);
    await user.type(priceInput, '18');
    expect(onDispatch).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'update_sku_row',
        targetId: 'SKU-MILK-001',
      }),
    );
  });

  it('degrades unknown/LLM-invented component types safely to JsonFallbackView', () => {
    const unknownSurface: A2UISurfaceTemplate = {
      surfaceId: 'unknown.test',
      surfaceVersion: '1.0.0',
      packVersion: '1.0.0',
      namespace: 'store',
      title: 'Unknown Node Surface',
      root: {
        id: 'mystery-1',
        type: 'ArbitraryLlmWidget',
        bind: 'payload',
      },
    };

    render(
      <A2UISurfaceRenderer
        surface={unknownSurface}
        baseSnapshot={{ payload: { x: 1 } }}
        draftState={{ payload: { x: 2 } }}
        workspaceId="ws-1"
        ownerId="u-1"
      />,
    );

    expect(screen.getByTestId('json-fallback-view')).toBeInTheDocument();
    expect(screen.getByText(/Unsupported A2UI component "ArbitraryLlmWidget"/)).toBeInTheDocument();
  });

  it('supports stable-ID row selection in SkuDataTable without relying on array indices', async () => {
    const user = userEvent.setup();
    const onSelectionChange = vi.fn();

    render(
      <SkuDataTable
        rows={[
          { skuId: 'SKU-A10', name: 'Apples', currentStock: 10, costPrice: 5, salePrice: 8, suggestedQty: 12 },
          { skuId: 'SKU-B20', name: 'Bananas', currentStock: 4, costPrice: 3, salePrice: 6, suggestedQty: 20 },
        ]}
        selectedIds={['SKU-A10']}
        onSelectionChange={onSelectionChange}
      />,
    );

    expect(screen.getByLabelText('Select SKU SKU-A10')).toBeChecked();
    await user.click(screen.getByLabelText('Select SKU SKU-B20'));
    expect(onSelectionChange).toHaveBeenCalledWith(['SKU-A10', 'SKU-B20']);
  });

  it('focuses and reorders FloorSlotBoard items using stable slotIds', async () => {
    const user = userEvent.setup();
    const onFocus = vi.fn();
    const onReorder = vi.fn();

    render(
      <FloorSlotBoard
        slots={[
          { slotId: 'slot-hero-01', label: 'Hero A', position: 1, skuId: 'SKU-1', skuName: 'Cherry' },
          { slotId: 'slot-grid-02', label: 'Grid B', position: 2, skuId: 'SKU-2', skuName: 'Milk' },
        ]}
        focusedSlotId="slot-hero-01"
        onFocusSlot={onFocus}
        onReorderSlot={onReorder}
      />,
    );

    await user.click(screen.getByText('Grid B'));
    expect(onFocus).toHaveBeenCalledWith('slot-grid-02');

    await user.click(screen.getByLabelText('Move slot-grid-02 up'));
    expect(onReorder).toHaveBeenCalledWith('slot-grid-02', 'slot-hero-01');
  });

  it('computes and renders semantic stable-ID diffs in DiffViewer (baseSnapshot vs draftState)', () => {
    const baseSnapshot = {
      note: 'Original note',
      skus: [
        { skuId: 'SKU-MILK-001', salePrice: 22, suggestedQty: 24 },
        { skuId: 'SKU-YOGURT-009', salePrice: 28, suggestedQty: 16 },
      ],
    };
    const draftState = {
      note: 'Updated clearance note',
      skus: [
        { skuId: 'SKU-MILK-001', salePrice: 16.5, suggestedQty: 30 },
        { skuId: 'SKU-YOGURT-009', salePrice: 28, suggestedQty: 16 },
      ],
    };

    const diffs = computeStructuredDiff(baseSnapshot, draftState);
    expect(diffs.map((d) => d.path)).toEqual([
      'note',
      'skus[SKU-MILK-001].salePrice',
      'skus[SKU-MILK-001].suggestedQty',
    ]);

    render(<DiffViewer baseSnapshot={baseSnapshot} draftState={draftState} />);
    expect(screen.getByTestId('diff-viewer')).toBeInTheDocument();
    expect(screen.getByText('skus[SKU-MILK-001].salePrice')).toBeInTheDocument();
    expect(screen.getByText('16.5')).toBeInTheDocument();
  });
});
