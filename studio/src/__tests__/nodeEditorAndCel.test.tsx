import React, { useState } from 'react';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { setLocale } from '../i18n';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import {
  DRAFT_VERSION_SENTINEL,
  type BusinessPack,
  type Capability,
  type EvalCELReport,
  type PackDepsLock,
} from '../types/packContract';
import { importOpenApiSpec } from '../utils/openapiImporter';
import { analyzeCelExpression } from '../utils/celSync';
import { NestedPipelineEditor } from '../components/editor/NestedPipelineEditor';
import { CelDualViewEditor } from '../components/editor/CelDualViewEditor';
import { PermissionsKnowledgeTab } from '../components/editor/PermissionsKnowledgeTab';
import { CapabilityNodeEditor } from '../components/editor/CapabilityNodeEditor';

function createTestPack(): BusinessPack {
  return {
    manifest: {
      id: 'mall-refund-ops',
      name: 'Mall Refund Ops',
      namespace: 'mall',
      version: DRAFT_VERSION_SENTINEL,
    },
    connector_refs: ['mall-api'],
    pack_refs: [
      {
        pack_id: 'wms-core',
        semver_range: '^1.2.0',
        alias: 'wms',
      },
    ],
    connectors: {
      'mall-api': {
        id: 'mall-api',
        name: 'Mall API',
        env: 'dev',
        base_url: 'https://mall.dev.internal',
        auth_mode: 'hub_signed_header',
        endpoints: {
          get_order: {
            id: 'get_order',
            method: 'GET',
            path: '/api/v1/orders/{order_id}',
            kind: 'query',
            idempotent: true,
          },
          list_order_items: {
            id: 'list_order_items',
            method: 'GET',
            path: '/api/v1/orders/{order_id}/items',
            kind: 'query',
            idempotent: true,
          },
          submit_refund: {
            id: 'submit_refund',
            method: 'POST',
            path: '/api/v1/orders/{order_id}/refund',
            kind: 'mutation',
            idempotent: false,
          },
          cancel_order: {
            id: 'cancel_order',
            method: 'DELETE',
            path: '/api/v1/orders/{order_id}',
            kind: 'mutation',
            idempotent: true,
          },
        },
      },
    },
    capabilities: {
      'mall.order_refund': {
        id: 'mall.order_refund',
        name: 'Order Refund',
        description: 'Refund orders within policy guardrails',
        entities: ['order'],
        required_permissions: {
          match: 'ALL',
          keys: ['mall-api::order:read', 'mall-api::order:refund'],
        },
        approval_permissions: {
          match: 'ANY',
          keys: ['mall-api::finance:approve'],
        },
        query_pipeline: {
          timeout: '15s',
          steps: [
            {
              id: 'fetch_items',
              op: 'paginate',
              connector_id: 'mall-api',
              endpoint_id: 'list_order_items',
              max_pages: 5,
              cursor_expr: 'resp.next_cursor',
              cursor_param: 'cursor',
              items_path: 'items',
            },
            {
              id: 'check_stock_loop',
              op: 'for_each',
              items_expr: 'steps.fetch_items.items',
              item_var: 'sku',
              max_items: 20,
              concurrency: 3,
              steps: [
                {
                  id: 'fetch_detail',
                  op: 'call',
                  connector_id: 'mall-api',
                  endpoint_id: 'get_order',
                  params: { order_id: 'input.order_id' },
                  timeout: '4s',
                  retry: 1,
                  on_error: 'fail',
                },
              ],
            },
          ],
          output: {
            refundable_balance: 'steps.fetch_detail.balance',
          },
        },
        atomic_actions: [
          {
            id: 'set_refund_amount',
            description: 'Set refund amount by semantic order_id',
            target_path: 'draft.refund_amount',
            update_expr: 'input.refund_amount',
          },
        ],
        guardrails: [
          {
            id: 'refund_limit',
            expr: 'draft.refund_amount <= 1000',
            message: 'Exceeds ¥1000 hard refund ceiling',
            source_doc_ref: 'rule-refund-2026#section-2',
          },
        ],
        handoff_edges: [
          {
            id: 'release_stock',
            target: 'wms::wms.release_stock',
            title: 'Release Reserved Stock',
            when_expr: 'output.refundable_balance >= 0',
            param_mapping: { sku_id: 'output.sku_id' },
            intent_hints: ['after_sales_clerk'],
          },
        ],
        approval_route_expr: 'draft.refund_amount > 500 ? "FINANCE_APPROVER" : "SELF_CONFIRM"',
        save_endpoint: {
          connector_id: 'mall-api',
          endpoint_id: 'submit_refund',
        },
        business_object_key_expr: '"refund:" + input.order_id',
        idempotent: false,
        surface_id: 'refund_surface',
      },
    },
    surfaces: {
      refund_surface: {
        id: 'refund_surface',
        version: '1.0.0',
        title: 'Order Refund Workbench',
        root: {
          id: 'root_stack',
          type: 'Stack',
          children: [
            {
              id: 'next_nodes',
              type: 'NextNodesBanner',
              bind: 'suggested_next_nodes',
            },
          ],
        },
        actions: [
          {
            id: 'btn_submit',
            label: 'Confirm Refund',
            action_type: 'set_refund_amount',
          },
        ],
      },
    },
    knowledge_docs: {
      'rule-refund-2026': {
        doc_id: 'rule-refund-2026',
        title: '2026 Refund Policy',
        base_revision: 2,
        required_permissions: {
          match: 'ALL',
          keys: ['mall-api::order:refund'],
        },
        anchors: ['section-1', 'section-2'],
        content: '# Refund Policy\n\n## section-2\nRefunds above ¥500 require Finance approval.',
      },
    },
  };
}

const TEST_DEPS_LOCK: PackDepsLock = {
  lock_version: 1,
  packs: {
    'wms-core': {
      pack_id: 'wms-core',
      version: '1.4.0',
      exports: {
        'wms.avail_stock': {
          pack_id: 'wms-core',
          export_id: 'wms.avail_stock',
          name: 'Available Stock',
          sample_response: { avail_qty: 42 },
        },
        'wms.release_stock': {
          pack_id: 'wms-core',
          export_id: 'wms.release_stock',
          name: 'Release Stock',
        },
      },
    },
  },
};

beforeAll(() => {
  setLocale('en-US');
});

afterAll(() => {
  setLocale('zh-CN');
});

afterEach(() => {
  vi.useRealTimers();
});

describe('openapiImporter deterministic OpenAPI 3 / Swagger JSON+YAML parser', () => {
  it('parses OpenAPI 3 JSON into query (GET/HEAD) and mutation (POST/PUT/DELETE) endpoints with schemas and zero raw URLs', () => {
    const oasJson = JSON.stringify({
      openapi: '3.0.3',
      info: { title: 'Mall Order API', version: '2.1.0' },
      servers: [{ url: 'https://mall.dev.internal' }],
      components: {
        schemas: {
          RefundRequest: {
            type: 'object',
            required: ['refund_amount'],
            properties: {
              refund_amount: { type: 'number' },
              reason: { type: 'string' },
            },
          },
          OrderResponse: {
            type: 'object',
            properties: {
              order_id: { type: 'string' },
              balance: { type: 'number' },
            },
          },
        },
      },
      paths: {
        '/api/v1/orders/{order_id}': {
          parameters: [{ name: 'order_id', in: 'path', required: true, schema: { type: 'string' } }],
          get: {
            operationId: 'getOrderById',
            summary: 'Fetch order details',
            responses: {
              '200': {
                content: {
                  'application/json': { schema: { $ref: '#/components/schemas/OrderResponse' } },
                },
              },
            },
          },
          put: {
            operationId: 'replaceOrder',
            requestBody: {
              content: {
                'application/json': { schema: { $ref: '#/components/schemas/RefundRequest' } },
              },
            },
            responses: { '200': { description: 'OK' } },
          },
        },
        'https://evil.internal/api/v1/orders/{order_id}/refund': {
          post: {
            operationId: 'submitRefund',
            requestBody: {
              content: {
                'application/json': { schema: { $ref: '#/components/schemas/RefundRequest' } },
              },
            },
            responses: { '201': { description: 'Created' } },
          },
        },
      },
    });

    const result = importOpenApiSpec(oasJson);
    expect(result.specFormat).toBe('openapi-3');
    expect(result.title).toBe('Mall Order API');
    expect(result.endpointDetails).toHaveLength(3);

    expect(result.endpoints.get_order_by_id).toMatchObject({
      method: 'GET',
      path: '/api/v1/orders/{order_id}',
      kind: 'query',
      idempotent: true,
    });
    expect(result.endpoints.replace_order).toMatchObject({
      method: 'PUT',
      path: '/api/v1/orders/{order_id}',
      kind: 'mutation',
      idempotent: true,
    });
    expect(result.endpoints.submit_refund).toMatchObject({
      method: 'POST',
      path: '/api/v1/orders/{order_id}/refund',
      kind: 'mutation',
      idempotent: false,
    });

    // Zero raw URL override fields on every generated EndpointSpec
    for (const ep of Object.values(result.endpoints)) {
      expect(ep.path.startsWith('/')).toBe(true);
      expect(ep.path).not.toContain('http://');
      expect(ep.path).not.toContain('https://');
      expect((ep as unknown as Record<string, unknown>).rawUrl).toBeUndefined();
      expect((ep as unknown as Record<string, unknown>).rawUrlOverride).toBeUndefined();
    }

    const submitDetail = result.endpointDetails.find((d) => d.id === 'submit_refund')!;
    expect(submitDetail.inputSchema.properties).toHaveProperty('refund_amount');
    const getDetail = result.endpointDetails.find((d) => d.id === 'get_order_by_id')!;
    expect(getDetail.outputSchema.properties).toHaveProperty('balance');
    expect(result.warnings.length).toBeGreaterThan(0);
  });

  it('parses OpenAPI 3 YAML deterministically', () => {
    const oasYaml = `
openapi: "3.0.1"
info:
  title: Inventory YAML API
  version: "1.0.0"
paths:
  /api/v1/stock:
    get:
      operationId: queryStock
      summary: Query stock levels
      responses:
        "200":
          description: ok
    post:
      operationId: adjustStock
      summary: Adjust stock level
      responses:
        "200":
          description: ok
`;
    const result = importOpenApiSpec(oasYaml);
    expect(result.endpoints.query_stock.kind).toBe('query');
    expect(result.endpoints.query_stock.method).toBe('GET');
    expect(result.endpoints.adjust_stock.kind).toBe('mutation');
    expect(result.endpoints.adjust_stock.method).toBe('POST');
    expect(result.endpoints.adjust_stock.idempotent).toBe(false);
  });
});

describe('NestedPipelineEditor 6-op tree, loop bounds, mutation guard & live YAML', () => {
  it('enforces for_each max_items <= 50 and concurrency <= 5, disables mutation endpoints inside loops/paginate, locks single-write to max 1 mutation, and syncs live YAML', () => {
    const StatefulWrapper: React.FC = () => {
      const [pack, setPack] = useState<BusinessPack>(() => createTestPack());
      const cap = pack.capabilities['mall.order_refund'];
      return (
        <NestedPipelineEditor
          pack={pack}
          capabilityId="mall.order_refund"
          capability={cap}
          packDepsLock={TEST_DEPS_LOCK}
          onChangeCapability={(nextCap: Capability) =>
            setPack((prev) => ({
              ...prev,
              capabilities: { ...prev.capabilities, 'mall.order_refund': nextCap },
            }))
          }
        />
      );
    };

    render(<StatefulWrapper />);

    // 1. Verify for_each sliders hard-capped at max_items <= 50 and concurrency <= 5
    const maxItemsSlider = screen.getByTestId('for-each-max-items-check_stock_loop') as HTMLInputElement;
    const concurrencySlider = screen.getByTestId('for-each-concurrency-check_stock_loop') as HTMLInputElement;
    expect(maxItemsSlider.max).toBe('50');
    expect(concurrencySlider.max).toBe('5');

    fireEvent.change(maxItemsSlider, { target: { value: '99' } });
    fireEvent.change(concurrencySlider, { target: { value: '12' } });
    expect(screen.getByTestId('for-each-max-items-val-check_stock_loop')).toHaveTextContent('50');
    expect(screen.getByTestId('for-each-concurrency-val-check_stock_loop')).toHaveTextContent('5');

    // Live YAML pane immediately reflects clamped bounds
    const yamlPane = screen.getByTestId('live-pipeline-yaml');
    expect(yamlPane.textContent).toContain('max_items: 50');
    expect(yamlPane.textContent).toContain('concurrency: 5');

    // 2. Verify paginate slider hard-capped at max_pages <= 10 and mutation options disabled
    const paginateSlider = screen.getByTestId('paginate-max-pages-fetch_items') as HTMLInputElement;
    expect(paginateSlider.max).toBe('10');

    const paginateSelect = screen.getByTestId('paginate-target-fetch_items');
    const paginateMutationOpt = within(paginateSelect)
      .getAllByRole('option')
      .find((opt) => opt.textContent?.includes('submit_refund')) as HTMLOptionElement;
    expect(paginateMutationOpt).toBeDefined();
    expect(paginateMutationOpt.disabled).toBe(true);

    // 3. Verify call inside for_each disables ALL mutation endpoints while allowing read-only query & cross-pack exports
    const loopCallSelect = screen.getByTestId('call-target-fetch_detail');
    const loopOptions = within(loopCallSelect).getAllByRole('option') as HTMLOptionElement[];
    const submitRefundOpt = loopOptions.find((o) => o.value === 'ep::mall-api::submit_refund')!;
    const cancelOrderOpt = loopOptions.find((o) => o.value === 'ep::mall-api::cancel_order')!;
    const getOrderOpt = loopOptions.find((o) => o.value === 'ep::mall-api::get_order')!;
    const crossPackExportOpt = loopOptions.find((o) => o.value === 'export::wms::wms.avail_stock')!;

    expect(submitRefundOpt.disabled).toBe(true);
    expect(cancelOrderOpt.disabled).toBe(true);
    expect(getOrderOpt.disabled).toBe(false);
    expect(crossPackExportOpt.disabled).toBe(false);

    // Select cross-pack export and verify YAML updates live
    fireEvent.change(loopCallSelect, { target: { value: 'export::wms::wms.avail_stock' } });
    expect(yamlPane.textContent).toContain('pack_ref: wms');
    expect(yamlPane.textContent).toContain('export_id: wms.avail_stock');

    // 4. Verify Single-Write section is physically separated and capped to max 1 mutation endpoint
    const singleWriteSection = screen.getByTestId('single-write-section');
    expect(within(singleWriteSection).getByTestId('single-write-cap-badge')).toHaveTextContent(
      'Max 1 Mutation Endpoint',
    );
    const saveSelect = screen.getByTestId('save-endpoint-select') as HTMLSelectElement;
    expect(saveSelect.multiple).toBe(false);
    expect(saveSelect.value).toBe('mall-api::submit_refund');

    // Switch single-write mutation endpoint and verify YAML updates cleanly (still only 1 save_endpoint)
    fireEvent.change(saveSelect, { target: { value: 'mall-api::cancel_order' } });
    expect(yamlPane.textContent).toContain('endpoint_id: cancel_order');
    expect(yamlPane.textContent).not.toContain('save_endpoints:');

    // 5. Adding a new root switch block updates live YAML immediately
    fireEvent.click(screen.getByTestId('add-root-step-switch'));
    expect(yamlPane.textContent).toContain('op: switch');

    // 6. Array-index patch in atomic_actions triggers an inline error
    const targetPathInput = screen.getByLabelText('Atomic Action 1 Target Path');
    fireEvent.change(targetPathInput, { target: { value: 'items[0].price' } });
    expect(screen.getByRole('alert')).toHaveTextContent('Array-index patch detected');
  });
});

describe('CelDualViewEditor bidirectional Visual <-> cel-go, Code Master protection & debounced evalCel', () => {
  it('bidirectionally syncs simple &&/|| conditions + source_doc_ref picker, protects advanced all() expression in Code Master mode, and runs debounced evalCel + boundary cases', async () => {
    const evalCelMock = vi.fn(
      async (expr: string, data: Record<string, unknown>, kind = 'any'): Promise<EvalCELReport> => {
        if (expr.includes('items.all')) {
          const items = (data.items as Array<{ price: number; cost: number }> | undefined) ?? [
            { price: 120, cost: 100 },
          ];
          const okAll = items.every((x) => x.price >= x.cost * 1.1);
          return { ok: true, kind, result: okAll, type: 'bool' };
        }
        const draft = (data.draft as Record<string, number> | undefined) ?? {};
        const amount = draft.refund_amount ?? 100;
        const okSimple = amount <= 1000;
        return { ok: true, kind, result: okSimple, type: 'bool' };
      },
    );

    const StatefulCel: React.FC = () => {
      const [expr, setExpr] = useState('draft.refund_amount <= 1000');
      const [docRef, setDocRef] = useState('rule-refund-2026#section-2');
      const pack = createTestPack();
      return (
        <CelDualViewEditor
          label="Refund Ceiling"
          value={expr}
          expectedKind="bool"
          onChange={setExpr}
          sourceDocRef={docRef}
          onChangeSourceDocRef={setDocRef}
          knowledgeDocs={pack.knowledge_docs}
          bridge={{ evalCel: evalCelMock }}
          debounceMs={20}
        />
      );
    };

    render(<StatefulCel />);

    // Starts in Visual Synced mode
    const root = screen.getByTestId('cel-dual-view-editor');
    expect(root.getAttribute('data-cel-mode')).toBe('visual_synced');
    expect(screen.getByTestId('cel-dual-view-editor-visual-builder')).toBeInTheDocument();

    // Verify Rule KB source_doc_ref picker
    const docSelect = screen.getByTestId('cel-dual-view-editor-source-doc-select') as HTMLSelectElement;
    expect(docSelect.value).toBe('rule-refund-2026#section-2');
    fireEvent.change(docSelect, { target: { value: 'rule-refund-2026#section-1' } });
    expect(docSelect.value).toBe('rule-refund-2026#section-1');

    // Add a second visual condition and switch combinator to || -> updates cel-go code live
    fireEvent.click(screen.getByTestId('cel-dual-view-editor-add-condition-btn'));
    fireEvent.change(screen.getByTestId('cel-dual-view-editor-combinator'), {
      target: { value: '||' },
    });
    const codeInput = screen.getByTestId('cel-dual-view-editor-code-input') as HTMLTextAreaElement;
    expect(codeInput.value).toContain('||');

    // Debounced evalCel fires automatically
    await waitFor(() => {
      expect(evalCelMock).toHaveBeenCalled();
    });
    await waitFor(() => {
      expect(screen.getByTestId('cel-dual-view-editor-compile-status')).toHaveTextContent(
        'Compiled OK',
      );
    });

    // Enter advanced CEL expression with all() + cross-field arithmetic
    const advancedExpr = 'items.all(x, x.price >= x.cost * 1.1)';
    expect(analyzeCelExpression(advancedExpr).mode).toBe('code_master');
    fireEvent.change(codeInput, { target: { value: advancedExpr } });

    // Must switch to Advanced Code Master mode and NEVER overwrite hand-written code
    expect(root.getAttribute('data-cel-mode')).toBe('code_master');
    expect(screen.getByTestId('cel-dual-view-editor-code-master-notice')).toBeInTheDocument();
    expect(codeInput.value).toBe(advancedExpr);

    // Run boundary test cases against real bridge.evalCel
    evalCelMock.mockClear();
    await act(async () => {
      fireEvent.click(screen.getByTestId('cel-dual-view-editor-run-cases-btn'));
    });
    await waitFor(() => {
      expect(evalCelMock).toHaveBeenCalledTimes(2);
    });
    expect(screen.getByTestId('cel-dual-view-editor-case-result-0')).toHaveTextContent('PASS');

    // Explicit Reset button restores Visual Synced mode
    fireEvent.click(screen.getByTestId('cel-dual-view-editor-reset-visual-btn'));
    expect(root.getAttribute('data-cel-mode')).toBe('visual_synced');
  });
});

describe('PermissionsKnowledgeTab & CapabilityNodeEditor 3-step L2 workflow', () => {
  it('manages federated permissions, handoff_edges, Rule KB docs with Hub sync callback, and switches across all 3 L2 steps', () => {
    const syncSpy = vi.fn();

    const Wrapper: React.FC = () => {
      const [pack, setPack] = useState<BusinessPack>(() => createTestPack());
      return (
        <CapabilityNodeEditor
          pack={pack}
          capabilityId="mall.order_refund"
          packDepsLock={TEST_DEPS_LOCK}
          onChangePack={setPack}
          onSyncKnowledgeFromHub={syncSpy}
          bridge={{
            evalCel: vi.fn(async () => ({ ok: true, kind: 'bool', result: true, type: 'bool' })),
            launchExternalIde: vi.fn(),
            buildCustomWidget: vi.fn(),
            watchWidgetDir: vi.fn(),
          }}
        />
      );
    };

    render(<Wrapper />);

    // Step 1 active by default
    expect(screen.getByTestId('permissions-knowledge-tab')).toBeInTheDocument();
    expect(screen.getByTestId('rule-doc-base-revision')).toHaveTextContent('base_revision: 2');

    // 1-click Hub Rule KB sync callback fires
    fireEvent.click(screen.getByTestId('sync-rule-kb-hub-btn'));
    expect(syncSpy).toHaveBeenCalledTimes(1);

    // Add federated required permission
    fireEvent.change(screen.getByLabelText('Add Required Permission Key'), {
      target: { value: 'order:audit' },
    });
    fireEvent.click(within(screen.getByTestId('permissions-knowledge-tab')).getAllByText('+ Add')[0]);
    expect(screen.getByTestId('required-permissions-list')).toHaveTextContent(
      'mall-api::order:audit',
    );

    // Switch to Step 2
    fireEvent.click(screen.getByTestId('l2-step-2-btn'));
    expect(screen.getByTestId('nested-pipeline-editor')).toBeInTheDocument();

    // Switch to Step 3 (A2UI + CustomWidgetPanel + Guardrails + Approval Route)
    fireEvent.click(screen.getByTestId('l2-step-3-btn'));
    expect(screen.getByTestId('l2-step-3-panel')).toBeInTheDocument();
    expect(screen.getByTestId('a2ui-template-editor')).toBeInTheDocument();
    expect(screen.getByTestId('custom-widget-panel')).toBeInTheDocument();
    expect(screen.getByTestId('cel-guardrails-section')).toBeInTheDocument();
    expect(screen.getByTestId('approval-route-section')).toBeInTheDocument();
  });

  it('flags empty required_permissions on Rule KB docs in PermissionsKnowledgeTab', () => {
    const pack = createTestPack();
    pack.knowledge_docs!['rule-refund-2026'].required_permissions = { match: 'ALL', keys: [] };

    render(
      <PermissionsKnowledgeTab
        pack={pack}
        capabilityId="mall.order_refund"
        capability={pack.capabilities['mall.order_refund']}
        onChangeCapability={vi.fn()}
        onChangeKnowledgeDocs={vi.fn()}
      />,
    );

    expect(screen.getByRole('alert')).toHaveTextContent('empty required_permissions');
  });
});
