import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { BusinessObjectSummary, OperationIRView } from '../../../types/workbench/ir';
import { OperationCatalogPane } from '../OperationCatalogPane';
import { OntologyTree } from '../OntologyTree';
import { CapabilityWorkbench } from '../CapabilityWorkbench';
import { buildObjectLineageProjection } from '../../map/pixi/lineageHeatmap';

function makeOperations(count: number): OperationIRView[] {
  return Array.from({ length: count }, (_, i) => ({
    opId: `wms-api::op_${i}`,
    connectorId: 'wms-api',
    method: i % 3 === 0 ? 'POST' : 'GET',
    normPath: i === 7777 ? '/api/wms/special_sku_reconcile' : `/api/wms/item/${i}`,
    encoding: 'json',
    mutation: i % 3 === 0,
    successCodes: ['0'],
    requestSchema: { type: 'object' },
    responseSchema: { type: 'object' },
    contractHash: `h_${i}`,
    evidenceTier: i % 10 === 0 ? 'runtime_validated' : 'source_confirmed',
    upstreamStale: false,
    sourceRefs: [{ kind: 'har', locator: 'capture.har' }],
    updatedAt: '2026-12-29T00:00:00Z',
  }));
}

describe('CatalogAndLiveVerify (T044 · SC-006 / US5)', () => {
  it('virtualizes 10,000 operations and filters in < 50ms while keeping raw ops off the spatial lineage canvas', () => {
    const ops = makeOperations(10_000);
    render(<OperationCatalogPane operations={ops} viewportHeight={360} />);

    // Virtualization invariant: DOM renders only windowed rows (~20), NOT 10,000!
    const renderedRows = screen.getAllByTestId(/^catalog-row-/);
    expect(renderedRows.length).toBeLessThan(40);

    // Filter latency at 10,000 ops MUST be < 50ms
    const search = screen.getByTestId('catalog-search-input');
    const t0 = performance.now();
    fireEvent.change(search, { target: { value: 'special_sku_reconcile' } });
    const elapsed = performance.now() - t0;
    expect(elapsed).toBeLessThan(50);
    expect(screen.getByTestId('catalog-row-wms-api::op_7777')).toBeTruthy();

    // Spatial canvas projection strictly includes ONLY registered BusinessObjects (zero raw operations!)
    const objects: BusinessObjectSummary[] = [
      {
        objectId: 'wms.inventory',
        systemId: 'wms-api',
        title: '仓储库存',
        primaryKey: 'sku_id',
        states: ['normal', 'frozen'],
        links: [{ name: 'orders', targetObject: 'mall.order', joinKey: 'sku_id', cardinality: 'one_to_many' }],
        capabilityCount: 4,
        validatedCount: 4,
        staleCount: 0,
        updatedAt: '2026-12-29T00:00:00Z',
      },
      {
        objectId: 'mall.order',
        systemId: 'mall-api',
        title: '商城订单',
        primaryKey: 'order_id',
        states: ['paid', 'shipped'],
        links: [],
        capabilityCount: 8,
        validatedCount: 5,
        staleCount: 1,
        updatedAt: '2026-12-29T00:00:00Z',
      },
    ];

    render(
      <OntologyTree
        objects={objects}
        selectedObjectId="wms.inventory"
        onSelectObject={vi.fn()}
      />,
    );
    expect(screen.getByTestId('ontology-item-wms.inventory')).toBeTruthy();

    const projection = buildObjectLineageProjection(objects);
    expect(projection.nodes).toHaveLength(2);
    expect(projection.edges).toHaveLength(1);
    expect(projection.nodes[0].heatColor).toBe('#16a34a'); // 100% validated
    expect(projection.nodes[1].heatColor).toBe('#d97706'); // has stale
  });

  it('promotes EvidenceUpgradeCard strictly via LiveVerifyRunner receipt issuance', async () => {
    const onRunLiveVerify = vi.fn().mockResolvedValue({
      promoted: true,
      evidenceTier: 'runtime_validated',
      receipt: {
        receiptId: 'rcpt_9988776655443322',
        opId: 'wms-api::inventory_adjust',
        capabilityId: 'wms.inventory.adjust',
        env: 'staging',
        boundContractHash: 'a'.repeat(64),
        boundSpecHash: 'b'.repeat(64),
        traceDigest: 'c'.repeat(64),
        readbackMatched: true,
        matchedFields: ['available_qty'],
        scrubbedSummary: { statusCode: 200 },
        validatedAt: '2026-12-29T06:00:00Z',
      },
      blockingReason: null,
    });

    render(
      <CapabilityWorkbench
        packDir="/tmp/pack"
        capabilityId="wms.inventory.adjust"
        title="仓储库存调账"
        actionKind="mutation"
        onRunLiveVerify={onRunLiveVerify}
      />,
    );

    expect(screen.getByTestId('evidence-tier-badge').textContent).toContain('source_confirmed');
    const runBtn = screen.getByTestId('live-verify-run-btn') as HTMLButtonElement;
    // Mutation requires explicit confirmWrite checkbox first
    expect(runBtn.disabled).toBe(true);

    fireEvent.click(screen.getByTestId('live-verify-confirm-write'));
    expect(runBtn.disabled).toBe(false);
    fireEvent.click(runBtn);

    await waitFor(() => {
      expect(screen.getByTestId('evidence-tier-badge').textContent).toContain('runtime_validated');
    });
    expect(screen.getByTestId('evidence-receipt-details').textContent).toContain(
      'rcpt_9988776655443322',
    );
  });
});
