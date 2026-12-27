import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import {
  A2UISurfaceRenderer,
  NextNodesBanner,
  type A2UISurfaceTemplate,
  type SuggestedNextNode,
} from '../index';

const SAMPLE_NEXT_NODES: SuggestedNextNode[] = [
  {
    capabilityId: 'wms.set_stock',
    packId: 'wms-core',
    title: 'Update Warehouse Stock',
    mappedParams: {
      sku_id: 'SKU-1001',
      warehouse: 'WH-EAST-01',
      target_qty: 50,
    },
    intentHints: ['inventory-ops', 'post-listing'],
    reason: 'SKU stock is currently 0 after listing update',
    preferenceWeight: 0.92,
    entityType: 'sku',
  },
  {
    capabilityId: 'mall.schedule_promo',
    packId: 'mall-listing',
    title: 'Schedule Fresh Flash Sale',
    mappedParams: {
      sku_id: 'SKU-1001',
      category: 'fresh',
    },
    intentHints: ['merchandising'],
    reason: 'Fresh category SKUs qualify for same-day promotion',
    preferenceWeight: 0.78,
    entityType: 'sku',
  },
];

describe('NextNodesBanner & A2UISurfaceRenderer integration', () => {
  it('renders recommended next nodes with pre-mapped entity params and fires onSelectNode on click', async () => {
    const user = userEvent.setup();
    const onSelectNode = vi.fn();

    render(
      <NextNodesBanner
        title="Follow-Up Actions for SKU-1001"
        nodes={SAMPLE_NEXT_NODES}
        onSelectNode={onSelectNode}
      />,
    );

    expect(screen.getByTestId('next-nodes-banner')).toBeInTheDocument();
    expect(screen.getByText('Follow-Up Actions for SKU-1001')).toBeInTheDocument();
    expect(screen.getByText('Update Warehouse Stock')).toBeInTheDocument();
    expect(screen.getByText('Schedule Fresh Flash Sale')).toBeInTheDocument();

    // Displays cross-pack badge and pre-mapped entity parameters
    expect(screen.getByText('wms-core')).toBeInTheDocument();
    expect(screen.getByText(/warehouse=WH-EAST-01/)).toBeInTheDocument();
    expect(screen.getByText(/target_qty=50/)).toBeInTheDocument();
    expect(screen.getByText(/category=fresh/)).toBeInTheDocument();
    expect(screen.getByText('SKU stock is currently 0 after listing update')).toBeInTheDocument();

    await user.click(screen.getByTestId('next-node-wms.set_stock'));
    expect(onSelectNode).toHaveBeenCalledTimes(1);
    expect(onSelectNode).toHaveBeenCalledWith(SAMPLE_NEXT_NODES[0]);

    await user.click(screen.getByTestId('next-node-mall.schedule_promo'));
    expect(onSelectNode).toHaveBeenCalledTimes(2);
    expect(onSelectNode).toHaveBeenLastCalledWith(SAMPLE_NEXT_NODES[1]);
  });

  it('renders cleanly when there are no suggested next nodes', () => {
    render(<NextNodesBanner nodes={[]} emptyText="No follow-up actions available." />);

    expect(screen.getByTestId('next-nodes-banner')).toBeInTheDocument();
    expect(screen.getByText('No follow-up actions available.')).toBeInTheDocument();
  });

  it('renders via A2UISurfaceRenderer when node type is NextNodesBanner (supporting camelCase & snake_case MCP data)', async () => {
    const user = userEvent.setup();
    const onSelectNextNode = vi.fn();

    const surface: A2UISurfaceTemplate = {
      surfaceId: 'order.refund.surface.v1',
      surfaceVersion: '1.0.0',
      packVersion: '1.0.0',
      namespace: 'order',
      title: 'Order Refund Completed',
      root: {
        id: 'root-stack',
        type: 'Stack',
        children: [
          {
            id: 'post-commit-next-nodes',
            type: 'NextNodesBanner',
            bind: 'suggested_next_nodes',
            props: {
              title: 'Continue Order Workflow',
            },
          },
        ],
      },
    };

    // Simulate raw Hub MCP snake_case payload in draftState
    const draftState = {
      suggested_next_nodes: [
        {
          capability_id: 'wms.release_stock',
          pack_id: 'wms-core',
          title: 'Release Reserved Stock',
          mapped_params: {
            order_id: 'ORD-8899',
            sku_id: 'SKU-1001',
          },
          intent_hints: ['post-refund'],
          reason: 'Order refunded; reserved warehouse inventory can be released',
          preference_weight: 0.95,
        },
      ],
    };

    render(
      <A2UISurfaceRenderer
        surface={surface}
        baseSnapshot={{}}
        draftState={draftState}
        workspaceId="ws-refund-1"
        ownerId="ops-1"
        onSelectNextNode={onSelectNextNode}
      />,
    );

    expect(screen.getByTestId('next-nodes-banner')).toBeInTheDocument();
    expect(screen.getByText('Continue Order Workflow')).toBeInTheDocument();
    expect(screen.getByText('Release Reserved Stock')).toBeInTheDocument();
    expect(screen.getByText(/order_id=ORD-8899/)).toBeInTheDocument();

    await user.click(screen.getByTestId('next-node-wms.release_stock'));
    expect(onSelectNextNode).toHaveBeenCalledTimes(1);
    expect(onSelectNextNode).toHaveBeenCalledWith(
      expect.objectContaining({
        capabilityId: 'wms.release_stock',
        packId: 'wms-core',
        title: 'Release Reserved Stock',
        mappedParams: { order_id: 'ORD-8899', sku_id: 'SKU-1001' },
      }),
    );
  });

  it('dispatches navigate_handoff atomic action through A2UISurfaceRenderer when onSelectNextNode is omitted', async () => {
    const user = userEvent.setup();
    const onDispatchAction = vi.fn();

    const surface: A2UISurfaceTemplate = {
      surfaceId: 'mall.sku.surface.v1',
      surfaceVersion: '1.0.0',
      packVersion: '1.0.0',
      namespace: 'mall',
      title: 'SKU Updated',
      root: {
        id: 'next-nodes',
        type: 'NextNodesBanner',
        props: {
          title: 'Next Actions',
          nodes: [SAMPLE_NEXT_NODES[0]],
        },
      },
    };

    render(
      <A2UISurfaceRenderer
        surface={surface}
        baseSnapshot={{}}
        draftState={{}}
        workspaceId="ws-mall-1"
        ownerId="ops-2"
        onDispatchAction={onDispatchAction}
      />,
    );

    await user.click(screen.getByTestId('next-node-wms.set_stock'));
    expect(onDispatchAction).toHaveBeenCalledWith({
      type: 'navigate_handoff',
      targetId: 'wms.set_stock',
      payload: {
        capabilityId: 'wms.set_stock',
        packId: 'wms-core',
        title: 'Update Warehouse Stock',
        mappedParams: {
          sku_id: 'SKU-1001',
          warehouse: 'WH-EAST-01',
          target_qty: 50,
        },
      },
    });
  });
});
