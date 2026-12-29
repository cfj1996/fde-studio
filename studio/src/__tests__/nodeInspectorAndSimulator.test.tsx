import React, { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createInMemoryStudioEngineBridge } from '../ipc/studioEngineBridge';
import { FullscreenMapStage } from '../components/map/FullscreenMapStage';
import { InspectorPanel } from '../components/map/workbench/InspectorPanel';
import type { BusinessPack } from '../types/packContract';
import type { MapNodeView, ProjectCardSummary } from '../types/workbench';

function createUs4Fixture() {
  const project: ProjectCardSummary = {
    projectId: 'proj_us4',
    tenantId: 'tenant_acme',
    name: '售后点亮测试项目',
    namespace: 'order',
    packDir: './packs/us4',
    sourceCount: 2,
    litCount: 0,
    totalCount: 1,
    pendingProposalCount: 0,
    updatedAt: '2026-12-28T10:00:00Z',
  };

  const pack: BusinessPack = {
    manifest: {
      id: 'us4-pack',
      name: '售后点亮测试项目',
      namespace: 'order',
      version: '0.0.0-draft',
    },
    connectors: {
      'order-api': {
        id: 'order-api',
        name: 'Order API',
        env: 'dev',
        base_url: 'https://order.dev.internal',
        auth_mode: 'hub_signed_header',
        endpoints: {
          get_order: { id: 'get_order', method: 'GET', path: '/orders/{id}', kind: 'query', idempotent: true },
          submit_refund: { id: 'submit_refund', method: 'POST', path: '/orders/{id}/refund', kind: 'mutation', idempotent: false },
        },
      },
    },
    capabilities: {
      'order.refund': {
        id: 'order.refund',
        name: '发起退款',
        domain: 'dom.orders',
        required_permissions: { connector_id: 'order-api', match: 'ALL', keys: ['order:refund'] },
        query_pipeline: {
          timeout: '10s',
          steps: [
            { id: 'fetch_order', op: 'call', connector_id: 'order-api', endpoint_id: 'get_order' },
          ],
        },
        save_endpoint: { connector_id: 'order-api', endpoint_id: 'submit_refund' },
        // Initially MISSING readback_endpoint & surface_id -> blocks lighting!
      },
    },
  };

  const nodes: MapNodeView[] = [
    {
      nodeId: 'order.refund',
      parentId: 'mod.order.core',
      level: 2,
      domainId: 'dom.orders',
      title: '发起退款',
      subtitle: 'POST /orders/{id}/refund',
      lightState: 'warm',
      excluded: false,
      origin: 'ai_draft',
      reviewStatus: 'unreviewed',
      lockedFields: [],
      missing: [],
      missingCount: 2,
      factCount: 2,
      litChildCount: 0,
      totalChildCount: 0,
      x: 120,
      y: 120,
      w: 240,
      h: 112,
      updatedAt: '2026-12-28T10:00:00Z',
    },
  ];

  return { project, pack, nodes };
}

describe('US4: NodeInspectorDrawer, 4-State Lighting, L3 Viewport Restore & Global Simulator Path Highlight', () => {
  it('blocks lighting when write safety is incomplete, jumps to L3 to fix and restores viewport on back, runs inline & global simulate with path highlight, and lights / marks dark', async () => {
    const user = userEvent.setup();
    const { project, pack: initialPack, nodes } = createUs4Fixture();
    const bridge = createInMemoryStudioEngineBridge({
      projects: [{ summary: project, pack: initialPack, nodes, edges: [] }],
    });

    const Harness: React.FC = () => {
      const [pack, setPack] = useState<BusinessPack>(initialPack);
      return (
        <div>
          <button
            type="button"
            data-testid="test-fix-write-safety-btn"
            onClick={() =>
              setPack((prev) => ({
                ...prev,
                capabilities: {
                  ...prev.capabilities,
                  'order.refund': {
                    ...prev.capabilities['order.refund'],
                    readback_endpoint: { connector_id: 'order-api', endpoint_id: 'get_order' },
                    surface_id: 'refund_surface',
                  },
                },
              }))
            }
          >
            Fix Write Safety
          </button>
          <FullscreenMapStage
            project={project}
            pack={pack}
            globalDocs={[]}
            localOverrides={{}}
            initialViewport={{ x: 88, y: 66, zoom: 1.15 }}
            engineBridge={bridge}
            onPackChange={setPack}
            onLocalOverridesChange={vi.fn()}
            onBackToProjects={vi.fn()}
            onOpenGlobalKb={vi.fn()}
            onPromoteToGlobalKb={vi.fn()}
          />
        </div>
      );
    };

    render(<Harness />);
    await waitFor(() => {
      expect(screen.getByTestId('map-node-order.refund')).toBeInTheDocument();
    });

    // 1. Single-click node opens right floating inspector showing WRITE_SAFETY_INCOMPLETE & disabled light button
    await user.click(screen.getByTestId('map-node-order.refund'));
    expect(screen.getByTestId('node-inspector-drawer')).toBeInTheDocument();
    expect(screen.getByTestId('lighting-check-WRITE_SAFETY_INCOMPLETE')).toHaveAttribute(
      'data-passed',
      'false',
    );
    expect(screen.getByTestId('inspector-light-btn')).toBeDisabled();

    // 2. Click jump-to-fix -> enters split-screen L3 CapabilityNodeEditor; clicking back restores exact viewport zoom (115%)
    await user.click(screen.getByTestId('jump-fix-WRITE_SAFETY_INCOMPLETE'));
    expect(screen.getByTestId('l3-split-editor')).toBeInTheDocument();
    expect(screen.getByTestId('capability-node-editor')).toBeInTheDocument();

    await user.click(screen.getByTestId('l2-back-to-graph-btn'));
    expect(screen.getByTestId('fullscreen-map-stage')).toBeInTheDocument();
    expect(screen.getByTestId('map-zoom-pct')).toHaveTextContent('115%');

    // 3. Fix write safety -> light button becomes enabled; run in-place simulate; click confirm ready
    await user.click(screen.getByTestId('test-fix-write-safety-btn'));
    await user.click(screen.getByTestId('map-node-order.refund'));
    expect(screen.getByTestId('lighting-check-WRITE_SAFETY_INCOMPLETE')).toHaveAttribute(
      'data-passed',
      'true',
    );
    expect(screen.getByTestId('inspector-light-btn')).toBeEnabled();

    await user.click(screen.getByTestId('inspector-inline-simulate-btn'));
    expect(screen.getByTestId('global-simulator-drawer')).toBeInTheDocument();
    expect(screen.getByTestId('live-verify-runner')).toBeInTheDocument();
    await user.click(screen.getByTestId('close-global-simulator-btn'));

    await user.click(screen.getByTestId('inspector-light-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('map-node-order.refund')).toHaveAttribute('data-light-state', 'lit');
    });
    expect(screen.getByTestId('map-lighting-counter')).toHaveTextContent('已确认 1 / 1');

    // 4. Global Simulate drawer opens via Step 4 and highlights active node on underlying map
    await user.click(screen.getByTestId('step-bar-step-4'));
    expect(screen.getByTestId('global-simulator-drawer')).toBeInTheDocument();
    expect(screen.getByTestId('map-node-order.refund')).toHaveAttribute('data-highlighted', 'true');
    await user.click(screen.getByTestId('close-global-simulator-btn'));

    // 5. Mark dark (已忽略) transitions node to dark
    await user.click(screen.getByTestId('inspector-toggle-dark-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('map-node-order.refund')).toHaveAttribute('data-light-state', 'dark');
    });

    // Double-click also enters split-screen L3 editor cleanly
    fireEvent.doubleClick(screen.getByTestId('map-node-order.refund'));
    expect(screen.getByTestId('l3-split-editor')).toBeInTheDocument();
  });

  it('renders docked InspectorPanel with sticky top actions and scrolls/focuses target section anchor', async () => {
    const { nodes } = createUs4Fixture();
    const { rerender } = render(
      <InspectorPanel
        node={nodes[0]}
        evaluation={null}
        focusSection="basic"
        focusRequestId={1}
        onClose={vi.fn()}
        onUpdateNode={vi.fn()}
        onMarkReviewedAndLight={vi.fn()}
        onToggleExcluded={vi.fn()}
        onJumpToFix={vi.fn()}
        onEnterL3={vi.fn()}
        onRunInlineSimulate={vi.fn()}
        onLoadFeatureDetail={async () => ({
          key: 'order.refund',
          nodeId: 'order.refund',
          title: '发起退款',
          titleSource: 'manual',
          routePath: '/orders/refund',
          permissionKey: 'order:refund',
          lockedFields: [],
          operations: [],
          subPages: [],
          knowledge: [],
        })}
        onUpdatePermissionKey={async () => ({ permissionKey: 'order:refund', lockedFields: [] })}
      />,
    );

    expect(screen.getByTestId('inspector-sticky-actions')).toBeInTheDocument();
    expect(screen.getByTestId('inspector-light-btn').textContent).toContain('确认可用');
    expect(screen.getByTestId('inspector-section-basic')).toHaveAttribute('data-focused', 'true');

    await waitFor(() =>
      expect(screen.getByTestId('inspector-section-permissions')).toBeInTheDocument(),
    );

    rerender(
      <InspectorPanel
        node={nodes[0]}
        evaluation={null}
        focusSection="permissions"
        focusRequestId={2}
        onClose={vi.fn()}
        onUpdateNode={vi.fn()}
        onMarkReviewedAndLight={vi.fn()}
        onToggleExcluded={vi.fn()}
        onJumpToFix={vi.fn()}
        onEnterL3={vi.fn()}
        onRunInlineSimulate={vi.fn()}
        onLoadFeatureDetail={async () => ({
          key: 'order.refund',
          nodeId: 'order.refund',
          title: '发起退款',
          titleSource: 'manual',
          routePath: '/orders/refund',
          permissionKey: 'order:refund',
          lockedFields: [],
          operations: [],
          subPages: [],
          knowledge: [],
        })}
        onUpdatePermissionKey={async () => ({ permissionKey: 'order:refund', lockedFields: [] })}
      />,
    );

    expect(screen.getByTestId('inspector-section-permissions')).toHaveAttribute('data-focused', 'true');
  });

  it('keeps canvas visible in split-screen on double-click, restores viewport on Esc (BDD #15), and opens CallChainNode in IDE with clipboard fallback (BDD #16 & #18)', async () => {
    Object.defineProperty(window, 'innerWidth', { value: 1440, configurable: true });
    const { project, pack, nodes } = createUs4Fixture();
    const bridge = createInMemoryStudioEngineBridge({
      projects: [{ summary: project, pack, nodes, edges: [] }],
    });
    vi.spyOn(bridge, 'codeGraphGetCallChain').mockResolvedValue({
      nodeId: 'order.refund',
      entrySymbols: [
        {
          symbolId: 'sym_1',
          sourceId: 'src_backend',
          kind: 'method',
          name: 'RefundHandler',
          qualifiedName: 'refund.RefundHandler',
          filePath: 'src/refund.go',
          startLine: 42,
          hop: 0,
          confidence: 'high',
          edgeKind: 'ENTRY',
        },
      ],
      chain: [],
      totalSymbolsInGraph: 1,
      lowConfidenceCount: 0,
    });
    const openSpy = vi.spyOn(bridge, 'openInEditor');

    render(
      <FullscreenMapStage
        project={project}
        pack={pack}
        globalDocs={[]}
        localOverrides={{}}
        initialViewport={{ x: 40, y: 40, zoom: 1.15 }}
        engineBridge={bridge}
        onPackChange={vi.fn()}
        onLocalOverridesChange={vi.fn()}
        onBackToProjects={vi.fn()}
        onOpenGlobalKb={vi.fn()}
        onPromoteToGlobalKb={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByTestId('map-node-order.refund')).toBeInTheDocument());

    // Double-click opens split-screen while canvas stays mounted (BDD #15)
    fireEvent.doubleClick(screen.getByTestId('map-node-order.refund'));
    expect(screen.getByTestId('l3-split-editor')).toBeInTheDocument();
    expect(screen.getByTestId('pixi-map-canvas')).toBeInTheDocument();

    // Esc exits split-screen and restores viewport
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByTestId('l3-split-editor')).toBeNull();
    expect(screen.getByTestId('map-zoom-pct')).toHaveTextContent('115%');

    // Click node -> expand call chain -> click "↗ 在 IDE 中打开" (BDD #16 & #18)
    fireEvent.click(screen.getByTestId('map-node-order.refund'));
    await waitFor(() => expect(screen.getByTestId('toggle-call-chain-btn')).toBeInTheDocument());
    fireEvent.click(screen.getByTestId('toggle-call-chain-btn'));
    await waitFor(() => expect(screen.getByTestId('call-chain-open-ide-sym_1')).toBeInTheDocument());
    fireEvent.click(screen.getByTestId('call-chain-open-ide-sym_1'));

    await waitFor(() =>
      expect(openSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          packDir: project.packDir,
          sourceId: 'src_backend',
          filePath: 'src/refund.go',
          line: 42,
        }),
      ),
    );
    await waitFor(() =>
      expect(screen.getByTestId('workbench-toast').textContent).toContain('已复制路径'),
    );
  });
});
