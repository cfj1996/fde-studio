import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { FullscreenMapStage } from '../../map/FullscreenMapStage';
import { createInMemoryStudioEngineBridge } from '../../../ipc/studioEngineBridge';
import type { StudioIrClient } from '../../../ipc/bridge/irClient';
import type { BusinessPack } from '../../../types/packContract';
import type { ProjectCardSummary } from '../../../types/workbench';
import type { BusinessObjectSummary, OperationIRView } from '../../../types/workbench/ir';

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
  it('wires HAR/cURL import -> OntologyTree -> OperationCatalog -> AI Assemble -> LiveVerify -> 7 Gates -> Canvas toggle inside FullscreenMapStage', async () => {
    const user = userEvent.setup();
    const engineBridge = createInMemoryStudioEngineBridge();

    const objects: BusinessObjectSummary[] = [
      {
        objectId: 'wms.inventory',
        systemId: 'wms',
        title: '库存台账',
        primaryKey: 'sku_id',
        states: ['in_stock'],
        links: [],
        capabilityCount: 1,
        validatedCount: 0,
        staleCount: 0,
        updatedAt: '2026-12-29T07:00:00Z',
      },
    ];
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

    const irClient: StudioIrClient = {
      irImportTraffic: vi.fn(async () => {
        const added: OperationIRView = {
          opId: 'op:GET /api/inventory/detail',
          connectorId: 'wms-api',
          method: 'GET',
          normPath: '/api/inventory/detail',
          encoding: 'query',
          mutation: false,
          successCodes: ['0000'],
          requestSchema: {},
          responseSchema: {},
          contractHash: 'sha256:op2',
          evidenceTier: 'source_confirmed',
          upstreamStale: false,
          sourceRefs: [],
          updatedAt: '2026-12-29T07:01:00Z',
        };
        ops.push(added);
        return {
          sourceId: 'src_curl_1',
          importedCount: 1,
          mergedCount: 0,
          skippedStaticAssets: 0,
          scrubbedHeadersDropped: 2,
          operations: [added],
        };
      }),
      irListOperations: vi.fn(async () => ({ items: [...ops], total: ops.length })),
      irUpsertObject: vi.fn(async (_packDir, obj) => {
        objects.push({
          ...obj,
          capabilityCount: 0,
          validatedCount: 0,
          staleCount: 0,
          updatedAt: '2026-12-29T07:02:00Z',
        });
        return obj;
      }),
      irListObjects: vi.fn(async () => ({ objects: [...objects] })),
      irAssembleCapability: vi.fn(async () => ({
        capabilityId: 'wms.inventory.adjust',
        yamlPath: 'capabilities/wms.inventory.adjust.yaml',
        specHash: 'sha256:spec1',
        validationPassed: true,
        toolTurnsUsed: 3,
        tokensUsed: 4200,
        evidenceRefs: ['op:POST /api/inventory/adjust'],
        warnings: [],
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
      })),
      packagerPreflightSevenGates: vi.fn(async () => ({
        ok: true,
        checks: [
          { id: 'gate_1_schema', passed: true, details: [] },
          { id: 'gate_2_cel', passed: true, details: [] },
          { id: 'gate_3_perms', passed: true, details: [] },
          { id: 'gate_4_guardrails', passed: true, details: [] },
          { id: 'gate_5_closure', passed: true, details: [] },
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

    // 1. Default center stage renders StudioIrWorkbenchPane + OntologyTree + OperationCatalogPane + CapabilityWorkbench
    await waitFor(() => {
      expect(screen.getByTestId('studio-ir-workbench-pane')).toBeInTheDocument();
      expect(screen.getByTestId('ontology-item-wms.inventory')).toBeInTheDocument();
      expect(screen.getByTestId('operation-catalog-pane')).toBeInTheDocument();
    });

    // 2. Open HAR/cURL traffic import drawer directly from workbench and import a cURL command
    await user.click(screen.getByTestId('workbench-import-traffic-btn'));
    expect(screen.getByTestId('sources-drawer')).toBeInTheDocument();
    await user.type(
      screen.getByTestId('traffic-raw-input'),
      'curl https://test-wms.internal/api/inventory/detail?sku=SKU-1',
    );
    await user.click(screen.getByTestId('traffic-import-submit-btn'));
    await waitFor(() => {
      expect(irClient.irImportTraffic).toHaveBeenCalledTimes(1);
    });
    await user.click(within(screen.getByTestId('sources-drawer')).getByRole('button', { name: '关闭' }));

    // 3. Register a new BusinessObject in OntologyTree
    await user.click(screen.getByTestId('ontology-create-object-btn'));
    await user.type(screen.getByTestId('new-object-id-input'), 'wms.warehouse');
    await user.type(screen.getByTestId('new-object-title-input'), '仓库主档');
    await user.click(screen.getByTestId('new-object-submit-btn'));
    await waitFor(() => {
      expect(irClient.irUpsertObject).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('ontology-item-wms.warehouse')).toBeInTheDocument();
    });

    // 4. Open AI Single-Capability Assembler Modal and invoke irAssembleCapability
    await user.click(screen.getByTestId('assemble-cap-btn-wms.inventory'));
    await user.type(screen.getByTestId('assemble-intent-input'), '调整库存并回读可用数量');
    await user.click(screen.getByTestId('assemble-submit-btn'));
    await waitFor(() => {
      expect(irClient.irAssembleCapability).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('assemble-result').textContent).toContain('wms.inventory.adjust');
    });

    // 5. Run LiveVerifyRunner (mutation requires explicit confirmation checkbox) -> upgrades to runtime_validated
    await user.clear(screen.getByTestId('live-verify-hosts'));
    await user.type(screen.getByTestId('live-verify-hosts'), 'test-wms.internal');
    await user.click(screen.getByTestId('live-verify-confirm-write'));
    await user.click(screen.getByTestId('live-verify-run-btn'));
    await waitFor(() => {
      expect(irClient.irLiveVerifyCapability).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('evidence-tier-badge').textContent).toContain('runtime_validated');
    });

    // 6. Run 7-gate PreflightGatePanel
    await user.click(screen.getByTestId('run-seven-gates-btn'));
    await waitFor(() => {
      expect(irClient.packagerPreflightSevenGates).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('gate-check-gate_6_runtime_validated')).toBeInTheDocument();
      expect(screen.getByTestId('gate-check-gate_7_consumer_purity')).toBeInTheDocument();
    });

    // 7. Toggle top mode bar to high-level PixiMapCanvas lineage heatmap
    await user.click(screen.getByTestId('center-mode-canvas-btn'));
    expect(screen.queryByTestId('studio-ir-workbench-pane')).toBeNull();
    expect(screen.getByTestId('pixi-map-canvas')).toBeInTheDocument();
  });
});
