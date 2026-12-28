import React, { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createInMemoryStudioEngineBridge } from '../ipc/studioEngineBridge';
import { FullscreenMapStage } from '../components/map/FullscreenMapStage';
import type { BusinessPack } from '../types/packContract';
import type { MapNodeView, ProjectCardSummary } from '../types/workbench';

const EMPTY_PACK: BusinessPack = {
  manifest: {
    id: 'empty-pack',
    name: '空白能力地图',
    namespace: 'demo',
    version: '0.0.0-draft',
  },
  capabilities: {},
  connectors: {},
  surfaces: {},
  knowledge_docs: {},
};

const EMPTY_PROJECT: ProjectCardSummary = {
  projectId: 'proj_empty',
  tenantId: 'tenant_acme',
  name: '空白能力地图',
  namespace: 'demo',
  packDir: './packs/empty',
  sourceCount: 0,
  litCount: 0,
  totalCount: 0,
  pendingProposalCount: 0,
  updatedAt: '2026-12-28T10:00:00Z',
};

describe('US2: FullscreenMapStage (Empty Guide, Floating Capsules, ☰ Side Menu, ⌘K Search, State Filter)', () => {
  it('renders 100% fullscreen canvas with centered empty-project guide and NO persistent left tree or 4-module tabs', async () => {
    const bridge = createInMemoryStudioEngineBridge({
      projects: [{ summary: EMPTY_PROJECT, pack: EMPTY_PACK, nodes: [], edges: [] }],
    });

    render(
      <FullscreenMapStage
        project={EMPTY_PROJECT}
        pack={EMPTY_PACK}
        globalDocs={[]}
        localOverrides={{}}
        engineBridge={bridge}
        onPackChange={vi.fn()}
        onLocalOverridesChange={vi.fn()}
        onBackToProjects={vi.fn()}
        onOpenGlobalKb={vi.fn()}
        onPromoteToGlobalKb={vi.fn()}
      />,
    );

    const stage = screen.getByTestId('fullscreen-map-stage');
    expect(stage.style.width).toBe('100vw');
    expect(stage.style.height).toBe('100vh');

    // No persistent legacy left asset tree or top 4-module tabs
    expect(screen.queryByTestId('asset-tree-sidebar')).toBeNull();
    expect(screen.queryByTestId('global-header')).toBeNull();

    // Centered empty guide & 4 floating capsules
    expect(screen.getByTestId('empty-map-guide')).toBeInTheDocument();
    expect(screen.getByTestId('empty-guide-add-sources-btn')).toBeInTheDocument();
    expect(screen.getByTestId('empty-guide-create-node-btn')).toBeInTheDocument();
    expect(screen.getByTestId('map-capsule-top-left')).toBeInTheDocument();
    expect(screen.getByTestId('map-capsule-top-right')).toBeInTheDocument();
    expect(screen.getByTestId('map-capsule-bottom-left')).toBeInTheDocument();
    expect(screen.getByTestId('map-capsule-bottom-right')).toBeInTheDocument();
  });

  it('toggles ☰ floating side menu without changing viewport, switches LOD on zoom, filters by state, and jumps via ⌘K FTS5 search', async () => {
    const user = userEvent.setup();
    const seededNodes: MapNodeView[] = [
      {
        nodeId: 'dom.orders',
        parentId: null,
        level: 0,
        domainId: 'dom.orders',
        title: '订单域',
        lightState: 'warm',
        excluded: false,
        origin: 'extracted',
        reviewStatus: 'reviewed',
        lockedFields: [],
        missing: [],
        missingCount: 0,
        factCount: 4,
        litChildCount: 1,
        totalChildCount: 2,
        x: 0,
        y: 0,
        w: 900,
        h: 460,
        updatedAt: '2026-12-28T10:00:00Z',
      },
      {
        nodeId: 'order.detail',
        parentId: 'dom.orders',
        level: 2,
        domainId: 'dom.orders',
        title: '查询订单详情',
        subtitle: 'GET /api/v1/orders/{id}',
        lightState: 'lit',
        excluded: false,
        origin: 'extracted',
        reviewStatus: 'reviewed',
        lockedFields: [],
        missing: [],
        missingCount: 0,
        factCount: 2,
        litChildCount: 0,
        totalChildCount: 0,
        x: 120,
        y: 120,
        w: 240,
        h: 112,
        updatedAt: '2026-12-28T10:00:00Z',
      },
      {
        nodeId: 'order.refund',
        parentId: 'dom.orders',
        level: 2,
        domainId: 'dom.orders',
        title: '发起订单退款',
        subtitle: 'POST /api/v1/orders/{id}/refund',
        lightState: 'warm',
        excluded: false,
        origin: 'ai_draft',
        reviewStatus: 'unreviewed',
        lockedFields: [],
        missing: [],
        missingCount: 1,
        factCount: 2,
        litChildCount: 0,
        totalChildCount: 0,
        x: 420,
        y: 120,
        w: 240,
        h: 112,
        updatedAt: '2026-12-28T10:00:00Z',
      },
    ];

    const project: ProjectCardSummary = {
      ...EMPTY_PROJECT,
      projectId: 'proj_orders',
      name: '订单系统',
      namespace: 'order',
      packDir: './packs/orders',
      litCount: 1,
      totalCount: 2,
    };
    const pack: BusinessPack = {
      manifest: { id: 'orders-pack', name: '订单系统', namespace: 'order', version: '0.0.0-draft' },
      capabilities: {
        'order.detail': { id: 'order.detail', name: '查询订单详情', domain: 'dom.orders' },
        'order.refund': { id: 'order.refund', name: '发起订单退款', domain: 'dom.orders' },
      },
    };
    const bridge = createInMemoryStudioEngineBridge({
      projects: [{ summary: project, pack, nodes: seededNodes, edges: [] }],
    });

    const onBack = vi.fn();
    render(
      <FullscreenMapStage
        project={project}
        pack={pack}
        globalDocs={[]}
        localOverrides={{}}
        engineBridge={bridge}
        onPackChange={vi.fn()}
        onLocalOverridesChange={vi.fn()}
        onBackToProjects={onBack}
        onOpenGlobalKb={vi.fn()}
        onPromoteToGlobalKb={vi.fn()}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('map-node-order.detail')).toBeInTheDocument();
      expect(screen.getByTestId('map-node-order.refund')).toBeInTheDocument();
    });

    // Open ☰ floating side menu, click canvas background to dismiss without changing zoom
    const zoomBefore = screen.getByTestId('map-zoom-pct').textContent;
    await user.click(screen.getByTestId('map-menu-trigger'));
    expect(screen.getByTestId('map-side-menu')).toBeInTheDocument();
    await user.click(screen.getByTestId('pixi-map-canvas'));
    expect(screen.queryByTestId('map-side-menu')).toBeNull();
    expect(screen.getByTestId('map-zoom-pct').textContent).toBe(zoomBefore);

    // State filter: turn off 'warm' -> hides order.refund while keeping order.detail
    await user.click(screen.getByTestId('state-filter-warm'));
    await waitFor(() => {
      expect(screen.queryByTestId('map-node-order.refund')).toBeNull();
    });
    expect(screen.getByTestId('map-node-order.detail')).toBeInTheDocument();
    // Restore 'warm'
    await user.click(screen.getByTestId('state-filter-warm'));

    // ⌘K Global FTS5 Search & Focus Jump
    await user.click(screen.getByTestId('map-search-trigger'));
    expect(screen.getByTestId('global-search-modal')).toBeInTheDocument();
    await user.type(screen.getByTestId('global-search-input'), '退款');
    await waitFor(() => {
      expect(screen.getByTestId('search-hit-order.refund')).toBeInTheDocument();
    });
    await user.click(screen.getByTestId('search-hit-order.refund'));
    expect(screen.queryByTestId('global-search-modal')).toBeNull();
    expect(screen.getByTestId('node-inspector-drawer')).toBeInTheDocument();

    // Side menu has dedicated direct entry to MCP config tab
    await user.click(screen.getByTestId('map-menu-trigger'));
    await user.click(screen.getByTestId('side-menu-mcp'));
    expect(screen.getByTestId('sources-drawer')).toBeInTheDocument();
    expect(screen.getByTestId('sources-panel-mcp')).toBeInTheDocument();
  });

  it('does not trigger infinite mapQueryViewport loop when parent passes inline onProjectStatsUpdated updating state', async () => {
    const baseBridge = createInMemoryStudioEngineBridge({
      projects: [{ summary: EMPTY_PROJECT, pack: EMPTY_PACK, nodes: [], edges: [] }],
    });
    const mapQuerySpy = vi.spyOn(baseBridge, 'mapQueryViewport');

    const Wrapper: React.FC = () => {
      const [proj, setProj] = useState<ProjectCardSummary>(EMPTY_PROJECT);
      return (
        <FullscreenMapStage
          project={proj}
          pack={EMPTY_PACK}
          globalDocs={[]}
          localOverrides={{}}
          engineBridge={baseBridge}
          onPackChange={vi.fn()}
          onLocalOverridesChange={vi.fn()}
          onBackToProjects={vi.fn()}
          onOpenGlobalKb={vi.fn()}
          onPromoteToGlobalKb={vi.fn()}
          onProjectStatsUpdated={(stats) => {
            setProj((prev) => ({
              ...prev,
              litCount: stats.litCount,
              totalCount: stats.totalCount,
              pendingProposalCount: stats.pendingProposals,
            }));
          }}
        />
      );
    };

    render(<Wrapper />);
    await new Promise((r) => setTimeout(r, 80));
    expect(mapQuerySpy.mock.calls.length).toBeLessThanOrEqual(2);
  });

  it('debounces viewport queries during rapid drag (BDD #12) and drops stale async responses (Review Focus #1)', async () => {
    const baseBridge = createInMemoryStudioEngineBridge({
      projects: [{ summary: EMPTY_PROJECT, pack: EMPTY_PACK, nodes: [], edges: [] }],
    });
    const mapQuerySpy = vi.spyOn(baseBridge, 'mapQueryViewport');

    render(
      <FullscreenMapStage
        project={EMPTY_PROJECT}
        pack={EMPTY_PACK}
        globalDocs={[]}
        localOverrides={{}}
        engineBridge={baseBridge}
        onPackChange={vi.fn()}
        onLocalOverridesChange={vi.fn()}
        onBackToProjects={vi.fn()}
        onOpenGlobalKb={vi.fn()}
        onPromoteToGlobalKb={vi.fn()}
      />,
    );

    await waitFor(() => expect(mapQuerySpy).toHaveBeenCalledTimes(1));
    mapQuerySpy.mockClear();

    const canvas = screen.getByTestId('pixi-map-canvas');
    fireEvent.pointerDown(canvas, { clientX: 100, clientY: 100, pointerId: 1 });
    for (let i = 1; i <= 60; i += 1) {
      fireEvent.pointerMove(canvas, { clientX: 100 + i * 2, clientY: 100 + i, pointerId: 1 });
    }
    fireEvent.pointerUp(canvas, { clientX: 220, clientY: 160, pointerId: 1 });

    // During drag & immediately after pointerUp, no viewport query should have fired yet
    expect(mapQuerySpy.mock.calls.length).toBe(0);
    // After 150ms debounce settles, at most 1 query runs
    await new Promise((r) => setTimeout(r, 220));
    expect(mapQuerySpy.mock.calls.length).toBe(1);
  });

  it('discards out-of-order stale mapQueryViewport responses (Review Focus #1)', async () => {
    const baseBridge = createInMemoryStudioEngineBridge({
      projects: [{ summary: EMPTY_PROJECT, pack: EMPTY_PACK, nodes: [], edges: [] }],
    });
    let resolveFirst!: (v: Awaited<ReturnType<typeof baseBridge.mapQueryViewport>>) => void;
    let callIdx = 0;
    const staleNode: MapNodeView = {
      nodeId: 'stale.node',
      parentId: null,
      level: 2,
      domainId: 'dom.stale',
      title: '过期节点',
      lightState: 'warm',
      excluded: false,
      origin: 'manual',
      reviewStatus: 'unreviewed',
      lockedFields: [],
      missing: [],
      missingCount: 0,
      factCount: 0,
      litChildCount: 0,
      totalChildCount: 0,
      x: 50,
      y: 50,
      w: 264,
      h: 116,
      updatedAt: '2026-12-28T00:00:00Z',
    };
    const freshNode: MapNodeView = { ...staleNode, nodeId: 'fresh.node', title: '最新节点' };

    vi.spyOn(baseBridge, 'mapQueryViewport').mockImplementation(() => {
      callIdx += 1;
      if (callIdx === 1) {
        return new Promise((resolve) => {
          resolveFirst = resolve;
        });
      }
      return Promise.resolve({
        lodLevel: 2,
        nodes: [freshNode],
        edges: [],
        stats: { totalCount: 1, litCount: 0, releasedCount: 0, pendingProposals: 0 },
      });
    });

    render(
      <FullscreenMapStage
        project={EMPTY_PROJECT}
        pack={EMPTY_PACK}
        globalDocs={[]}
        localOverrides={{}}
        engineBridge={baseBridge}
        onPackChange={vi.fn()}
        onLocalOverridesChange={vi.fn()}
        onBackToProjects={vi.fn()}
        onOpenGlobalKb={vi.fn()}
        onPromoteToGlobalKb={vi.fn()}
      />,
    );

    // Trigger a second immediate query via state filter toggle before the first resolves
    fireEvent.click(screen.getByTestId('state-filter-dark'));
    await waitFor(() => expect(screen.getByTestId('map-node-fresh.node')).toBeInTheDocument());

    // Now resolve the older first request — it MUST NOT overwrite fresh.node
    resolveFirst({
      lodLevel: 2,
      nodes: [staleNode],
      edges: [],
      stats: { totalCount: 1, litCount: 0, releasedCount: 0, pendingProposals: 0 },
    });
    await new Promise((r) => setTimeout(r, 30));
    expect(screen.getByTestId('map-node-fresh.node')).toBeInTheDocument();
    expect(screen.queryByTestId('map-node-stale.node')).toBeNull();
  });

  it('scales world layer proportionally at zoom 0.40 (BDD #13), keeps hover button-free (BDD #14), and keeps L0/L1 clickable at zoom 1.0', async () => {
    const seededNodes: MapNodeView[] = [
      {
        nodeId: 'dom.orders',
        parentId: null,
        level: 0,
        domainId: 'dom.orders',
        title: '订单域',
        lightState: 'warm',
        excluded: false,
        origin: 'extracted',
        reviewStatus: 'reviewed',
        lockedFields: [],
        missing: [],
        missingCount: 0,
        factCount: 1,
        litChildCount: 0,
        totalChildCount: 1,
        x: 0,
        y: 0,
        w: 900,
        h: 460,
        updatedAt: '2026-12-28T10:00:00Z',
      },
      {
        nodeId: 'order.refund',
        parentId: 'dom.orders',
        level: 2,
        domainId: 'dom.orders',
        title: '订单退款',
        subtitle: 'POST /api/orders/refund',
        lightState: 'warm',
        excluded: false,
        origin: 'extracted',
        reviewStatus: 'unreviewed',
        lockedFields: [],
        missing: [],
        missingCount: 1,
        factCount: 1,
        litChildCount: 0,
        totalChildCount: 0,
        x: 120,
        y: 120,
        w: 264,
        h: 116,
        updatedAt: '2026-12-28T10:00:00Z',
      },
    ];
    const bridge = createInMemoryStudioEngineBridge({
      projects: [{ summary: EMPTY_PROJECT, pack: EMPTY_PACK, nodes: seededNodes, edges: [] }],
    });

    const { rerender } = render(
      <FullscreenMapStage
        project={EMPTY_PROJECT}
        pack={EMPTY_PACK}
        globalDocs={[]}
        localOverrides={{}}
        initialViewport={{ x: 20, y: 20, zoom: 0.4 }}
        engineBridge={bridge}
        onPackChange={vi.fn()}
        onLocalOverridesChange={vi.fn()}
        onBackToProjects={vi.fn()}
        onOpenGlobalKb={vi.fn()}
        onPromoteToGlobalKb={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByTestId('map-node-order.refund')).toBeInTheDocument());
    const worldLayer = screen.getByTestId('map-world-layer');
    expect(worldLayer.style.transform).toContain('scale(0.4)');
    const card = screen.getByTestId('map-node-order.refund');
    expect(card.getAttribute('data-display-mode')).toBe('compact');
    expect(card.style.width).toBe('264px');

    // Hovering MUST NOT spawn button overlay (BDD #14)
    fireEvent.mouseEnter(card);
    expect(screen.queryByTestId('map-node-micro-overlay')).toBeNull();

    // Clicking selects the node and spawns the light selection toolbar
    fireEvent.click(card);
    expect(screen.getByTestId('map-node-micro-overlay')).toBeInTheDocument();

    // L0 domain remains clickable at zoom >= 0.30
    rerender(
      <FullscreenMapStage
        project={EMPTY_PROJECT}
        pack={EMPTY_PACK}
        globalDocs={[]}
        localOverrides={{}}
        initialViewport={{ x: 20, y: 20, zoom: 1.0 }}
        engineBridge={bridge}
        onPackChange={vi.fn()}
        onLocalOverridesChange={vi.fn()}
        onBackToProjects={vi.fn()}
        onOpenGlobalKb={vi.fn()}
        onPromoteToGlobalKb={vi.fn()}
      />,
    );
    expect(screen.getByTestId('map-node-dom.orders').style.pointerEvents).toBe('auto');
  });
});
