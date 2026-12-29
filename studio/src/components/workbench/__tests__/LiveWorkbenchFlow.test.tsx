import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { FullscreenMapStage } from '../../map/FullscreenMapStage';
import { createInMemoryStudioEngineBridge } from '../../../ipc/studioEngineBridge';
import type { StudioIrClient } from '../../../ipc/bridge/irClient';
import type { BusinessPack } from '../../../types/packContract';
import type { ProjectCardSummary } from '../../../types/workbench';
import type { OperationIRView } from '../../../types/workbench/ir';
import type { EnrolledModuleView } from '../../../types/workbench/enrollment';

const PROJECT: ProjectCardSummary = {
  projectId: 'proj_wms_01',
  tenantId: 'tenant_a',
  name: 'WMS 库存域',
  namespace: 'wms',
  packDir: '/tmp/wms-pack',
  sourceCount: 1,
  litCount: 0,
  totalCount: 1,
  pendingProposalCount: 0,
  updatedAt: '2026-12-29T00:00:00Z',
};

const PACK: BusinessPack = {
  manifest: {
    id: 'pack.wms',
    version: '0.1.0-draft',
    namespace: 'wms',
    name: 'WMS Pack',
    description: 'WMS capabilities',
    owner: 'alice',
  },
  connectors: {},
  capabilities: {
    'wms.inventory.adjust': {
      id: 'wms.inventory.adjust',
      description: '修改库存可用量并写后回读',
      required_permissions: ['wms::inventory:write'],
      save_endpoint: { connector_id: 'wms-api', endpoint_id: 'adjust', call: 'wms-api.adjust' },
      approval: {
        required: true,
        policy: 'owner',
        summary_template: '调整库存',
        idempotent: true,
      },
    } as never,
  },
  triggers: [],
  knowledge_docs: {},
};

describe('LiveWorkbenchFlow (End-to-End Studio Runtime Wiring)', () => {
  it('renders clean 3-pane workbench (NO nested OutlineTree or permanent OperationCatalog) and wires traffic import -> CapabilityWorkbench -> LiveVerify -> 7 Gates -> Canvas toggle', async () => {
    const user = userEvent.setup();
    const engineBridge = createInMemoryStudioEngineBridge();

    const ops: OperationIRView[] = [
      {
        opId: 'op:POST /api/inventory/adjust',
        connectorId: 'wms-api',
        method: 'POST',
        normPath: '/api/inventory/adjust',
        encoding: 'json',
        mutation: true,
        successCodes: ['0000'],
        requestSchema: {},
        responseSchema: {},
        contractHash: 'sha256:op1',
        evidenceTier: 'source_confirmed',
        upstreamStale: false,
        sourceRefs: [],
        updatedAt: '2026-12-29T07:00:00Z',
      },
    ];

    const modules: EnrolledModuleView[] = [
      {
        moduleId: 'mod_wms_inventory',
        title: '库存台账',
        slug: 'inventory',
        objectId: 'wms.inventory',
        statusLight: 'yellow',
        driftStatus: 'clean',
        driftCount: 0,
        sourceGlobs: ['src/wms/inventory/**'],
        connectors: ['wms-api'],
        capabilities: [
          {
            capabilityId: 'wms.inventory.adjust',
            name: '修改库存可用量并写后回读',
            actionKind: 'mutation',
            executionMode: 'declarative',
            evidenceTier: 'source_confirmed',
            sideEffectClass: 'mutation',
            driftStatus: 'clean',
            lockedFields: [],
          },
        ],
        objectLinks: [],
        sharedDependencies: [],
        externalDependencies: [],
      },
    ];

    const irClient: StudioIrClient = {
      irImportTraffic: vi.fn(async () => ({
        sourceId: 'src_curl_1',
        importedCount: 1,
        mergedCount: 0,
        skippedStaticAssets: 0,
        scrubbedHeadersDropped: 2,
        operations: ops,
      })),
      irListOperations: vi.fn(async () => ({ items: [...ops], total: ops.length })),
      irUpsertObject: vi.fn(async (_dir, obj) => obj),
      irListObjects: vi.fn(async () => ({ objects: [] })),
      irAssembleCapability: vi.fn(),
      enrollmentListModules: vi.fn(async () => ({
        modules,
        coldCatalogCount: 42,
        unresolvedCount: 1,
      })),
      catalogSearchUnits: vi.fn(async () => ({
        summary: {
          codeRepoCount: 1,
          openapiCount: 0,
          trafficCount: 1,
          candidateUnitCount: 1,
          totalOpsCount: 42,
          enrolledModuleCount: 1,
          unresolvedCount: 1,
          failedFilesCount: 0,
        },
        facets: { route: 1, directory: 1, openapiTag: 0, trafficPrefix: 0 },
        items: [],
        total: 0,
        unresolvedCallSites: [],
        failedFiles: [],
      })),
      stagingAuthGetProfile: vi.fn(async () => ({
        env: 'staging' as const,
        allowedTestHosts: ['test-wms.internal'],
        connectorUrls: { 'wms-api': 'https://test-wms.internal' },
        connectorHeaders: {},
      })),
      irLoadCapabilityYaml: vi.fn(async () => ({
        capabilityId: 'wms.inventory.adjust',
        yamlPath: 'capabilities/wms.inventory.adjust.yaml',
        yamlText: 'policy:\n  require_approval: true\n  mask_sensitive_pii: true\n',
        specHash: 'sha256:spec1',
        lockedFields: [],
        sideEffectClass: 'mutation' as const,
        postReadOnlyConfirmed: false,
        escalationReasons: [],
      })),
      irSaveCapabilityYaml: vi.fn(async (_d, id, yamlText) => ({
        capabilityId: id,
        yamlPath: `capabilities/${id}.yaml`,
        yamlText,
        specHash: 'sha256:spec2',
        lockedFields: [],
        sideEffectClass: 'mutation' as const,
        postReadOnlyConfirmed: false,
        escalationReasons: [],
      })),
      irLiveVerifyCapability: vi.fn(async () => ({
        promoted: true,
        evidenceTier: 'runtime_validated' as const,
        receipt: {
          receiptId: 'rcpt_live_1',
          opId: 'op:POST /api/inventory/adjust',
          capabilityId: 'wms.inventory.adjust',
          env: 'staging' as const,
          boundContractHash: 'sha256:op1',
          boundSpecHash: 'sha256:spec1',
          traceDigest: 'sha256:clean_trace_hash',
          readbackMatched: true,
          matchedFields: ['available_qty'],
          scrubbedSummary: { code: '0000' },
          validatedAt: '2026-12-29T07:03:00Z',
        },
      })),
      irRunIncrementalInvalidation: vi.fn(async () => ({
        earlyCutoffFiles: 1,
        invalidatedOps: [],
        staleCapabilities: [],
        proposalsCreated: 0,
        changedFiles: [],
        driftItems: [],
      })),
      packagerPreflightSevenGates: vi.fn(async () => ({
        ok: true,
        checks: [
          { id: 'gate_1_schema', passed: true, details: [] },
          { id: 'gate_6_runtime_validated', passed: true, details: [] },
          { id: 'gate_7_consumer_purity', passed: true, details: [] },
        ],
      })),
    };

    render(
      <FullscreenMapStage
        project={PROJECT}
        pack={PACK}
        globalDocs={[]}
        localOverrides={{}}
        engineBridge={engineBridge}
        irClient={irClient}
        initialCenterMode="workbench"
        onPackChange={vi.fn()}
        onLocalOverridesChange={vi.fn()}
        onBackToProjects={vi.fn()}
        onOpenGlobalKb={vi.fn()}
        onPromoteToGlobalKb={vi.fn()}
      />,
    );

    // 1. Clean 3-pane workbench mounted with SINGLE header (NO legacy ide-step-bar, NO stacked mode bar, NO nested OutlineTree or permanent OperationCatalogPane)
    await waitFor(() => {
      expect(screen.getByTestId('studio-ir-workbench-pane')).toBeInTheDocument();
      expect(screen.getByTestId('workbench-topbar')).toBeInTheDocument();
      expect(screen.getByTestId('enrolled-modules-sidebar')).toBeInTheDocument();
      expect(screen.getByTestId('enrolled-module-item-mod_wms_inventory')).toBeInTheDocument();
    });
    expect(screen.queryByTestId('ide-step-bar')).toBeNull();
    expect(screen.queryByTestId('workbench-center-mode-bar')).toBeNull();
    expect(screen.queryByTestId('outline-tree-panel')).toBeNull();
    expect(screen.queryByTestId('operation-catalog-pane')).toBeNull();

    // 2. Open HAR/cURL traffic import drawer from workbench TopBar
    await user.click(screen.getByTestId('workbench-import-traffic-btn'));
    expect(screen.getByTestId('sources-drawer')).toBeInTheDocument();
    await user.type(
      screen.getByTestId('traffic-raw-input'),
      'curl https://test-wms.internal/api/inventory/detail?sku=SKU-1',
    );
    await user.click(screen.getByTestId('traffic-import-submit-btn'));
    await waitFor(() => expect(irClient.irImportTraffic).toHaveBeenCalledTimes(1));
    await user.click(within(screen.getByTestId('sources-drawer')).getByRole('button', { name: '关闭' }));

    // 3. Click enrolled capability -> opens light-themed Slide-Over CapabilityDetailDrawer -> LiveVerify -> 7 Gates
    await user.click(screen.getByTestId('enrolled-cap-item-wms.inventory.adjust'));
    await waitFor(() => {
      expect(screen.getByTestId('capability-detail-drawer')).toBeInTheDocument();
      expect(screen.getByTestId('capability-workbench')).toBeInTheDocument();
    });

    await user.click(screen.getByTestId('live-verify-confirm-write'));
    await user.click(screen.getByTestId('live-verify-run-btn'));
    await waitFor(() => {
      expect(irClient.irLiveVerifyCapability).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('evidence-tier-badge').textContent).toContain('runtime_validated');
    });

    await user.click(screen.getByTestId('run-seven-gates-btn'));
    await waitFor(() => {
      expect(irClient.packagerPreflightSevenGates).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('gate-check-gate_6_runtime_validated')).toBeInTheDocument();
      expect(screen.getByTestId('gate-check-gate_7_consumer_purity')).toBeInTheDocument();
    });
    await user.click(screen.getByTestId('close-capability-detail-drawer-btn'));

    // 4. Open "更多视图 ▾" dropdown and toggle to high-level PixiMapCanvas
    await user.click(screen.getByTestId('more-views-menu-btn'));
    await user.click(screen.getByTestId('center-mode-canvas-btn'));
    expect(screen.queryByTestId('studio-ir-workbench-pane')).toBeNull();
    expect(screen.getByTestId('pixi-map-canvas')).toBeInTheDocument();
  });
});
