import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { setLocale } from '../i18n';

beforeAll(() => {
  setLocale('en-US');
});

afterAll(() => {
  setLocale('zh-CN');
});
import {
  BENCHMARK_TEMPLATES,
  createPackFromTemplate,
} from '../data/benchmarkTemplates';
import { DRAFT_VERSION_SENTINEL, type PackValidationError } from '../types/packContract';
import { parseModularPack, serializeModularPack } from '../utils/packSerializer';
import { WorkbenchShell, runQuickStaticChecks } from '../components/shell/WorkbenchShell';
import { parseDiagnosticTarget } from '../components/shell/RightDynamicDrawer';
import { buildTopologyGraphModel } from '../components/graph/PackTopologyGraph';

describe('Benchmark Templates (Task 9)', () => {
  it('provides 3 complete Go-aligned BusinessPack templates that round-trip cleanly with 0 static lint errors', () => {
    expect(BENCHMARK_TEMPLATES.map((t) => t.id)).toEqual([
      'order-refund-pack',
      'store-replenish-pack',
      'mall-listing-pack',
    ]);

    for (const tpl of BENCHMARK_TEMPLATES) {
      const pack = createPackFromTemplate(tpl.id);
      expect(pack.manifest.version).toBe(DRAFT_VERSION_SENTINEL);
      expect(runQuickStaticChecks(pack)).toEqual([]);

      const files = serializeModularPack(pack);
      expect(files['pack.yaml']).toBeTruthy();
      const reparsed = parseModularPack(files);
      expect(reparsed.manifest.id).toBe(pack.manifest.id);
      expect(Object.keys(reparsed.capabilities).sort()).toEqual(
        Object.keys(pack.capabilities).sort(),
      );
      expect(runQuickStaticChecks(reparsed)).toEqual([]);
    }
  });

  it('matches exact benchmark specs for order-refund-pack, store-replenish-pack, and mall-listing-pack', () => {
    // 1. order-refund-pack
    const refundPack = createPackFromTemplate('order-refund-pack');
    const refundCap = refundPack.capabilities['order.refund'];
    expect(refundCap).toBeDefined();
    expect(refundPack.connector_refs).toContain('order-api');
    expect(refundPack.pack_refs).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ pack_id: 'wms-core', semver_range: '^1.2.0' }),
      ]),
    );
    expect(refundCap.guardrails?.[0]?.expr).toContain('1000');
    expect(refundCap.guardrails?.[0]?.source_doc_ref).toBe('rule-refund-2026#section-2');
    expect(refundCap.approval_route_expr).toContain('500');
    expect(refundCap.handoff_edges).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ target: 'wms::wms.release_stock' }),
      ]),
    );
    const refundSurface = refundPack.surfaces?.[refundCap.surface_id!];
    expect(refundSurface?.root?.children?.some((c) => c.type === 'NextNodesBanner')).toBe(true);
    const refundDoc = refundPack.knowledge_docs?.['rule-refund-2026'];
    expect(refundDoc?.source_path).toBe('knowledge/rule-refund-2026.md');
    expect(refundDoc?.required_permissions.keys?.length).toBeGreaterThan(0);

    // 2. store-replenish-pack
    const storePack = createPackFromTemplate('store-replenish-pack');
    expect(Object.keys(storePack.capabilities)).toEqual(
      expect.arrayContaining(['store.replenish', 'store.expiry_discount']),
    );
    const replenishOps = storePack.capabilities['store.replenish'].query_pipeline?.steps.map(
      (s) => s.op,
    );
    expect(replenishOps).toEqual(expect.arrayContaining(['paginate', 'for_each']));
    expect((storePack.triggers ?? []).length).toBeGreaterThanOrEqual(2);
    expect(Object.keys(storePack.exports ?? {}).length).toBeGreaterThanOrEqual(1);

    // 3. mall-listing-pack
    const mallPack = createPackFromTemplate('mall-listing-pack');
    const mallCap = mallPack.capabilities['mall.upsert_sku'];
    expect(mallCap).toBeDefined();
    expect(mallCap.entities).toContain('sku');
    expect(mallCap.handoff_edges).toHaveLength(3);
    const topo = buildTopologyGraphModel(mallPack);
    expect(
      topo.edges.some(
        (e) => e.kind === 'read_dataflow' && e.label.includes('wms.avail_stock'),
      ),
    ).toBe(true);
  });
});

describe('ProjectLauncher, WorkbenchShell & 3-Column Navigation (Task 9)', () => {
  it('opens ProjectLauncher with local path, 3 templates, Hub read-only config, zero release controls, and loads 3-column workbench from order-refund-pack', async () => {
    const user = userEvent.setup();
    const onOpenLocalPack = vi.fn();
    const onCreateFromTemplate = vi.fn();

    render(
      <WorkbenchShell
        onOpenLocalPack={onOpenLocalPack}
        onCreateFromTemplate={onCreateFromTemplate}
      />,
    );

    const launcher = screen.getByTestId('project-launcher');
    expect(launcher).toBeInTheDocument();

    // Verify all 3 benchmark template cards are visible
    expect(screen.getByTestId('template-card-order-refund-pack')).toBeInTheDocument();
    expect(screen.getByTestId('template-card-store-replenish-pack')).toBeInTheDocument();
    expect(screen.getByTestId('template-card-mall-listing-pack')).toBeInTheDocument();

    // Configure Hub read-only URL, profile, and pack_submitter token
    const hubUrlInput = screen.getByTestId('launcher-hub-url-input');
    await user.clear(hubUrlInput);
    await user.type(hubUrlInput, 'https://hub.corp.internal');
    await user.selectOptions(screen.getByTestId('launcher-hub-profile-select'), 'staging');
    await user.type(screen.getByTestId('launcher-submitter-token-input'), 'pat_submitter_test_123');

    // Enforce Studio governance boundary: zero release/publish/rollback/env-pull buttons
    expect(screen.queryByRole('button', { name: /publish|release|rollback|deploy|pull env/i })).toBeNull();

    // Verify opening local Git path invokes callback
    const pathInput = screen.getByTestId('launcher-local-path-input');
    await user.clear(pathInput);
    await user.type(pathInput, '/workspace/my-pack');
    await user.click(screen.getByTestId('launcher-open-local-btn'));
    expect(onOpenLocalPack).toHaveBeenCalledWith('/workspace/my-pack');

    // Click order-refund-pack template to launch 3-column workbench
    await user.click(screen.getByTestId('create-template-order-refund-pack'));
    expect(onCreateFromTemplate).toHaveBeenCalledWith(
      'order-refund-pack',
      expect.objectContaining({
        manifest: expect.objectContaining({ id: 'order-refund-pack' }),
      }),
    );

    // 3-column workbench is now mounted
    expect(screen.getByTestId('global-header')).toBeInTheDocument();
    expect(screen.getByTestId('asset-tree-sidebar')).toBeInTheDocument();
    expect(screen.getByTestId('pack-topology-graph')).toBeInTheDocument();
    expect(screen.getByTestId('right-dynamic-drawer')).toBeInTheDocument();
  });

  it('GlobalHeader displays draft indicator (no release controls), physical env lock badge, live lint count, and quick actions', async () => {
    const user = userEvent.setup();
    const onSyncHubCatalog = vi.fn();
    const onOpenLocalOverrides = vi.fn();

    const prodPack = createPackFromTemplate('order-refund-pack');
    prodPack.connectors!['order-api'].env = 'prod';

    const sampleErrors: PackValidationError[] = [
      {
        code: 'INVALID_GUARDRAIL',
        path: 'capabilities.order.refund.guardrails[0].expr',
        message: 'Guardrail expression must evaluate to bool',
      },
    ];

    render(
      <WorkbenchShell
        initialPack={prodPack}
        gitBranch="feat/refund-rules"
        diagnostics={sampleErrors}
        onSyncHubCatalog={onSyncHubCatalog}
        onOpenLocalOverrides={onOpenLocalOverrides}
      />,
    );

    const header = screen.getByTestId('global-header');
    expect(within(header).getByTestId('header-pack-name')).toHaveTextContent('售后订单退款审批包');
    expect(within(header).getByTestId('header-git-branch')).toHaveTextContent('git:feat/refund-rules');
    expect(within(header).getByTestId('header-draft-indicator')).toHaveTextContent('0.0.0-draft');
    expect(within(header).getByTestId('header-env-lock-badge')).toHaveTextContent(
      'PROD · LOCAL WRITE LOCKED',
    );
    expect(within(header).getByTestId('header-lint-status-pill')).toHaveTextContent(
      'Lint Errors (1)',
    );
    expect(within(header).queryByRole('button', { name: /publish|release|rollback/i })).toBeNull();

    // Quick buttons
    await user.click(screen.getByTestId('header-sync-hub-btn'));
    expect(onSyncHubCatalog).toHaveBeenCalledTimes(1);

    await user.click(screen.getByTestId('header-local-overrides-btn'));
    expect(onOpenLocalOverrides).toHaveBeenCalledTimes(1);

    // Click AI Copilot opens mutually exclusive AI drawer
    await user.click(screen.getByTestId('header-ai-copilot-btn'));
    expect(screen.getByTestId('right-dynamic-drawer')).toHaveAttribute('data-drawer-mode', 'ai');

    // Click Pre-Submit Check switches drawer to git
    await user.click(screen.getByTestId('header-pre-submit-btn'));
    expect(screen.getByTestId('right-dynamic-drawer')).toHaveAttribute('data-drawer-mode', 'git');

    // Click live lint pill switches drawer to diagnostics
    await user.click(screen.getByTestId('header-lint-status-pill'));
    expect(screen.getByTestId('right-dynamic-drawer')).toHaveAttribute(
      'data-drawer-mode',
      'diagnostics',
    );
  });

  it('selecting nodes/edges in PackTopologyGraph or AssetTreeSidebar updates Right Inspector, and double-clicking capability drills into L2 node_editor', async () => {
    const user = userEvent.setup();
    const pack = createPackFromTemplate('order-refund-pack');

    render(<WorkbenchShell initialPack={pack} />);

    // Verify 4 lanes and visual edge legend are rendered
    expect(screen.getByTestId('topology-lane-1')).toBeInTheDocument();
    expect(screen.getByTestId('topology-lane-2')).toBeInTheDocument();
    expect(screen.getByTestId('topology-lane-3')).toBeInTheDocument();
    expect(screen.getByTestId('topology-lane-4')).toBeInTheDocument();
    const legend = screen.getByTestId('topology-edge-legend');
    expect(legend).toHaveTextContent('Read Dataflow');
    expect(legend).toHaveTextContent('Rule Citation');
    expect(legend).toHaveTextContent('Handoff Edge');

    // Click connector node in graph -> updates Right Inspector to connector view
    await user.click(screen.getByTestId('graph-node-connector-order-api'));
    expect(screen.getByTestId('inspector-connector')).toHaveTextContent('Order & Settlement API');

    // Click handoff edge in Lane 4 -> updates Right Inspector to handoff_edge view
    await user.click(screen.getByTestId('graph-edge-handoff-edge_wms_release_stock'));
    expect(screen.getByTestId('inspector-handoff-edge')).toHaveTextContent('wms::wms.release_stock');

    // Click knowledge doc in AssetTreeSidebar -> updates Right Inspector to knowledge_doc view
    await user.click(screen.getByTestId('tree-knowledge-rule-refund-2026'));
    expect(screen.getByTestId('inspector-knowledge-doc')).toHaveTextContent(
      '2026 商家平台售后退款与财务审批红线规范',
    );

    // Add & duplicate capability in AssetTreeSidebar
    await user.click(screen.getByTestId('tree-add-capability-btn'));
    expect(screen.getByTestId('tree-capability-order.capability_2')).toBeInTheDocument();
    await user.click(screen.getByTestId('tree-duplicate-capability-order.refund'));
    expect(screen.getByTestId('tree-capability-order.refund_copy')).toBeInTheDocument();

    // Double-click capability node in PackTopologyGraph -> switches to L2 node_editor
    fireEvent.doubleClick(screen.getByTestId('graph-node-capability-order.refund'));
    expect(screen.getByTestId('workbench-shell')).toHaveAttribute('data-active-view', 'node_editor');
    expect(screen.getByTestId('active-capability-indicator')).toHaveTextContent('order.refund');
  });

  it('clicking a diagnostic error jumps directly to the offending capability, L2 section, and field', async () => {
    const user = userEvent.setup();
    const pack = createPackFromTemplate('store-replenish-pack');
    const diagnostics: PackValidationError[] = [
      {
        code: 'CAP_EXCEEDED',
        path: 'capabilities.store.expiry_discount.query_pipeline.steps[1].max_items',
        message: 'for_each max_items (80) must be in [1, 50]',
      },
      {
        code: 'INVALID_CEL',
        path: 'capabilities.store.replenish.guardrails[0].expr',
        message: 'guardrail expression must return bool',
      },
    ];

    // Unit-check parseDiagnosticTarget on dotted capability IDs
    const parsed0 = parseDiagnosticTarget(diagnostics[0], pack);
    expect(parsed0.capabilityId).toBe('store.expiry_discount');
    expect(parsed0.fieldPath).toBe('query_pipeline.steps[1].max_items');
    expect(parsed0.l2Section).toBe('pipeline');

    const onDiagnosticJump = vi.fn();
    render(
      <WorkbenchShell
        initialPack={pack}
        diagnostics={diagnostics}
        onDiagnosticJump={onDiagnosticJump}
      />,
    );

    // Asset tree lint dots reflect per-capability error status
    expect(screen.getByTestId('tree-capability-lint-dot-store.expiry_discount')).toHaveAttribute(
      'data-lint-status',
      'error',
    );

    // Open diagnostics drawer via header lint pill
    await user.click(screen.getByTestId('header-lint-status-pill'));
    expect(screen.getByTestId('drawer-diagnostics-list')).toBeInTheDocument();

    // Click first diagnostic item -> jumps directly to store.expiry_discount L2 node editor + field
    await user.click(screen.getByTestId('diagnostic-item-0'));
    expect(onDiagnosticJump).toHaveBeenCalledWith(
      expect.objectContaining({
        capabilityId: 'store.expiry_discount',
        fieldPath: 'query_pipeline.steps[1].max_items',
        l2Section: 'pipeline',
      }),
    );
    expect(screen.getByTestId('workbench-shell')).toHaveAttribute('data-active-view', 'node_editor');
    expect(screen.getByTestId('active-capability-indicator')).toHaveTextContent(
      'store.expiry_discount',
    );
    expect(screen.getByTestId('diagnostic-focused-field')).toHaveTextContent(
      'query_pipeline.steps[1].max_items',
    );
  });

  it('mounts Wave 3B custom render slots for node_editor, simulator, ai drawer, and git drawer', async () => {
    const user = userEvent.setup();
    const pack = createPackFromTemplate('mall-listing-pack');

    render(
      <WorkbenchShell
        initialPack={pack}
        renderNodeEditor={(ctx) => (
          <div data-testid="custom-l2-slot">L2 Slot for {ctx.selectedCapabilityId}</div>
        )}
        renderSimulator={(ctx) => (
          <div data-testid="custom-sim-slot">Sim Slot for {ctx.pack.manifest.id}</div>
        )}
        renderAiDrawer={() => <div data-testid="custom-ai-slot">Custom AI Draft Drawer</div>}
        renderGitDrawer={() => <div data-testid="custom-git-slot">Custom Git Submit Panel</div>}
      />,
    );

    await user.click(screen.getByTestId('view-tab-node_editor'));
    expect(screen.getByTestId('custom-l2-slot')).toHaveTextContent('L2 Slot for mall.upsert_sku');

    await user.click(screen.getByTestId('view-tab-simulator'));
    expect(screen.getByTestId('custom-sim-slot')).toHaveTextContent('Sim Slot for mall-listing-pack');

    await user.click(screen.getByTestId('header-ai-copilot-btn'));
    expect(screen.getByTestId('custom-ai-slot')).toBeInTheDocument();

    await user.click(screen.getByTestId('tree-git-submit-btn'));
    expect(screen.getByTestId('custom-git-slot')).toBeInTheDocument();
  });
});
