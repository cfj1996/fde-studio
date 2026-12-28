import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  DRAFT_VERSION_SENTINEL,
  type BusinessPack,
  type LocalOverrides,
} from '../types/packContract';
import {
  parseModularPack,
  serializeModularPack,
} from '../utils/packSerializer';
import {
  ERR_PROD_WRITE_FORBIDDEN,
  FdeSidecarUnavailableError,
  createFdeCliV2Bridge,
  fdeCliV2Bridge,
  isProdBlocklistedUrl,
} from '../ipc/fdeCliBridge';
import { normalizeLightingCheckItem } from '../ipc/bridge/normalizers';
import { STATE_COLORS } from '../components/map/pixi/pixiDrawHelpers';
import { zhCN } from '../i18n/locales/zh-CN';

const invokeMock = vi.fn();
vi.mock('@tauri-apps/api/core', () => ({
  invoke: (...args: unknown[]) => invokeMock(...args),
}));

afterEach(() => {
  invokeMock.mockReset();
  delete (window as unknown as Record<string, unknown>).__TAURI_INTERNALS__;
});

function createCanonicalBenchmarkPack(): BusinessPack {
  return {
    manifest: {
      id: 'mall-refund-ops',
      name: 'Mall Refund & Inventory Ops',
      namespace: 'mall',
      version: DRAFT_VERSION_SENTINEL,
      description: 'Multi-capability modular pack with cross-pack export, Rule KB, and A2UI tree',
      owner: 'merchant-fde-team',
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
        name: 'Mall Order System',
        env: 'dev',
        base_url: 'https://mall.dev.internal',
        auth_mode: 'hub_signed_header',
        auth_config: {
          header_prefix: 'X-Mall',
          // Must be stripped during Git serialization (zero secrets)
          client_secret: 'super-secret-value-1234567890',
          api_token: 'Bearer leaked_token_abc123456',
        },
        permission_provider: {
          endpoint_id: 'get_user_perms',
          permissions_expr: 'resp.permissions',
          data_scopes_expr: 'resp.stores',
          cache_ttl_seconds: 120,
        },
        resilience: {
          circuit_breaker: {
            failure_threshold: 5,
            open_timeout_seconds: 30,
            half_open_max_requests: 2,
          },
          bulkhead: { max_concurrent: 20 },
          rate_limit: { requests_per_second: 50, burst: 10 },
        },
        endpoints: {
          get_user_perms: {
            id: 'get_user_perms',
            method: 'GET',
            path: '/api/v1/perms',
            kind: 'query',
            timeout: '3s',
          },
          get_order: {
            id: 'get_order',
            method: 'GET',
            path: '/api/v1/orders/{order_id}',
            kind: 'query',
            timeout: '5s',
          },
          list_order_items: {
            id: 'list_order_items',
            method: 'GET',
            path: '/api/v1/orders/{order_id}/items',
            kind: 'query',
            timeout: '5s',
          },
          submit_refund: {
            id: 'submit_refund',
            method: 'POST',
            path: '/api/v1/orders/{order_id}/refund',
            kind: 'mutation',
            idempotent: false,
            timeout: '10s',
          },
        },
      },
    },
    asset_policies: {
      'refund-evidence': {
        id: 'refund-evidence',
        mode: 'r2_hub_staging',
        staging_prefix: 'refund-proof/',
        allowed_mimes: ['image/png', 'image/jpeg'],
        max_size_bytes: 5 * 1024 * 1024,
        max_count: 4,
        ttl_seconds: 3600,
      },
    },
    capabilities: {
      'mall.order_refund': {
        id: 'mall.order_refund',
        name: 'Order Refund Workbench',
        description: 'Inspect order + cross-pack stock, validate refund rules, and execute single-write refund',
        domain: 'after_sales',
        entities: ['order', 'sku'],
        required_permissions: {
          connector_id: 'mall-api',
          match: 'ALL',
          keys: ['order:read', 'order:refund'],
        },
        approval_permissions: {
          connector_id: 'mall-api',
          match: 'ANY',
          keys: ['finance:approve'],
        },
        surface_id: 'refund_surface',
        asset_policy: 'refund-evidence',
        query_pipeline: {
          timeout: '15s',
          steps: [
            {
              id: 'parallel_fetch',
              op: 'parallel',
              steps: [
                {
                  id: 'fetch_order',
                  op: 'call',
                  connector_id: 'mall-api',
                  endpoint_id: 'get_order',
                  params: { order_id: 'input.order_id' },
                  timeout: '4s',
                  retry: 1,
                },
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
              ],
            },
            {
              id: 'check_wms_stock',
              op: 'for_each',
              items_expr: 'steps.fetch_items.items',
              item_var: 'sku',
              max_items: 20,
              concurrency: 4,
              steps: [
                {
                  id: 'wms_stock_call',
                  op: 'call',
                  pack_ref: 'wms',
                  export_id: 'wms.avail_stock',
                  params: { sku_id: 'item.sku_id' },
                  on_error: 'fallback',
                  fallback: { avail_qty: 0 },
                },
              ],
            },
            {
              id: 'route_tier',
              op: 'switch',
              cases: [
                {
                  when: 'steps.fetch_order.amount > 500',
                  steps: [
                    {
                      id: 'high_value_lookup',
                      op: 'call',
                      call: 'mall-api.get_order',
                    },
                  ],
                },
              ],
              default: [],
            },
          ],
          output: {
            order_id: 'steps.fetch_order.order_id',
            refundable_balance: 'steps.fetch_order.balance',
          },
        },
        atomic_actions: [
          {
            id: 'set_refund_amount',
            description: 'Update refund amount by semantic order_id',
            target_path: 'draft.refund_amount',
            update_expr: 'input.refund_amount',
          },
        ],
        guardrails: [
          {
            id: 'refund_within_balance',
            expr: 'draft.refund_amount <= steps.fetch_order.balance && draft.refund_amount <= 1000',
            message: 'Refund amount exceeds balance or ¥1000 hard ceiling',
            source_doc_ref: 'rule-refund-2026#section-2',
          },
        ],
        handoff_edges: [
          {
            id: 'release_stock_after_refund',
            target: 'wms::wms.release_stock',
            title: 'Release Reserved Stock',
            when_expr: 'output.refundable_balance >= 0',
            param_mapping: {
              sku_id: 'output.sku_id',
            },
            intent_hints: ['after_sales_clerk', 'inventory_ops'],
            preference_weight: 0.9,
          },
        ],
        approval_route_expr: 'draft.refund_amount > 500 ? "FINANCE_APPROVER" : "SELF_CONFIRM"',
        save_endpoint: {
          connector_id: 'mall-api',
          endpoint_id: 'submit_refund',
        },
        business_object_key_expr: '"refund:" + input.order_id',
        idempotent: false,
        dlp_rules: [
          {
            id: 'mask_buyer_phone',
            condition: 'true',
            path: 'buyer.phone',
            action: 'mask',
            mask_value: '***',
          },
        ],
        deep_link_url: 'https://mall.corp.internal/orders/${input.order_id}',
      },
      'mall.order_summary': {
        id: 'mall.order_summary',
        name: 'Order Summary Query',
        entities: ['order'],
        required_permissions: {
          connector_id: 'mall-api',
          match: 'ALL',
          keys: ['order:read'],
        },
        query_pipeline: {
          timeout: '5s',
          steps: [
            {
              id: 'get_ord',
              op: 'call',
              call: 'mall-api.get_order',
            },
          ],
        },
      },
    },
    exports: {
      'mall.order_snapshot': {
        id: 'mall.order_snapshot',
        name: 'Read-Only Order Snapshot',
        description: 'Reusable cross-pack read-only order lookup',
        required_permissions: {
          connector_id: 'mall-api',
          match: 'ALL',
          keys: ['order:read'],
        },
        capability_id: 'mall.order_summary',
        sample_response: {
          order_id: 'ORD-1001',
          balance: 800,
        },
      },
    },
    surfaces: {
      refund_surface: {
        id: 'refund_surface',
        version: '1.0.0',
        title: 'Order Refund Workbench',
        catalog: 'fde-core-v1',
        root: {
          id: 'root_stack',
          type: 'Stack',
          props: { gap: 'md' },
          children: [
            {
              id: 'refund_form',
              type: 'FormRenderer',
              bind: 'draft',
              props: { submitLabel: 'Submit Refund' },
            },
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
            variant: 'primary',
            action_type: 'set_refund_amount',
            requires_confirm: true,
            confirm_title: 'Confirm Refund Submission',
            confirm_message: 'Submit refund to Mall Order System?',
          },
        ],
        custom_widget: {
          url: 'widget://refund_heatmap/bundle.js',
          sri_hash: 'sha256-47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=',
          max_gzip_bytes: 307200,
        },
      },
    },
    knowledge_docs: {
      'rule-refund-2026': {
        doc_id: 'rule-refund-2026',
        title: '2026 Refund Policy Rules',
        base_revision: 2,
        required_permissions: {
          connector_id: 'mall-api',
          match: 'ALL',
          keys: ['order:refund'],
        },
        linked_entities: ['order'],
        linked_capabilities: ['mall.order_refund'],
        anchors: ['section-1', 'section-2'],
        content: '# Refund Rules\n\n## section-2\nRefunds above ¥500 require Finance Manager approval.',
      },
    },
    triggers: [
      {
        id: 'high_refund_spike',
        type: 'cron',
        schedule: '0 */1 * * *',
        pipeline: {
          timeout: '10s',
          steps: [
            {
              id: 'poll_order',
              op: 'call',
              call: 'mall-api.get_order',
            },
          ],
        },
        alert_condition: 'steps.poll_order.refund_count > 50',
        capability_id: 'mall.order_refund',
        channel: 'wecom',
      },
    ],
  };
}

describe('packSerializer modular multi-file YAML/Markdown round-trip', () => {
  it('serializes and round-trips a multi-capability modular BusinessPack with nested StepSpec, A2UI tree, Rule KB, Exports, and zero secrets', () => {
    const original = createCanonicalBenchmarkPack();
    const files = serializeModularPack(original);

    // Exact modular directory structure matching hub/internal/pack/loader.go
    expect(Object.keys(files)).toContain('pack.yaml');
    expect(Object.keys(files)).toContain('connectors/mall-api.yaml');
    expect(Object.keys(files)).toContain('policies/refund-evidence.yaml');
    expect(Object.keys(files)).toContain('capabilities/mall.order_refund.yaml');
    expect(Object.keys(files)).toContain('capabilities/mall.order_summary.yaml');
    expect(Object.keys(files)).toContain('exports/mall.order_snapshot.yaml');
    expect(Object.keys(files)).toContain('surfaces/refund_surface.yaml');
    expect(Object.keys(files)).toContain('knowledge/rule-refund-2026.md');
    expect(Object.keys(files)).toContain('triggers/high_refund_spike.yaml');

    // Never emits .fde-local.json or leaked secrets (Review Focus #2)
    expect(files['.fde-local.json']).toBeUndefined();
    expect(files['connectors/mall-api.yaml']).not.toContain('super-secret-value-1234567890');
    expect(files['connectors/mall-api.yaml']).not.toContain('leaked_token_abc123456');
    expect(files['connectors/mall-api.yaml']).toContain('header_prefix: X-Mall');

    // Knowledge Markdown contains YAML frontmatter + body
    expect(files['knowledge/rule-refund-2026.md']).toMatch(/^---\n/);
    expect(files['knowledge/rule-refund-2026.md']).toContain('base_revision: 2');
    expect(files['knowledge/rule-refund-2026.md']).toContain('## section-2');

    // Inject a `.fde-local.json` file to verify parseModularPack strictly ignores it
    const withLocalOverride = {
      ...files,
      '.fde-local.json': JSON.stringify({
        connector_urls: { 'mall-api': 'http://localhost:9999' },
      }),
    };

    const parsed = parseModularPack(withLocalOverride);

    expect(parsed.manifest).toEqual(original.manifest);
    expect(parsed.connector_refs).toEqual(original.connector_refs);
    expect(parsed.pack_refs).toEqual(original.pack_refs);

    // Verify nested 6-op pipeline steps survived round-trip losslessly
    const refundCap = parsed.capabilities['mall.order_refund'];
    expect(refundCap.entities).toEqual(['order', 'sku']);
    expect(refundCap.query_pipeline?.timeout).toBe('15s');
    expect(refundCap.query_pipeline?.steps).toHaveLength(3);
    expect(refundCap.query_pipeline?.steps[0].op).toBe('parallel');
    expect(refundCap.query_pipeline?.steps[0].steps?.[1].max_pages).toBe(5);
    expect(refundCap.query_pipeline?.steps[1].op).toBe('for_each');
    expect(refundCap.query_pipeline?.steps[1].steps?.[0].pack_ref).toBe('wms');
    expect(refundCap.query_pipeline?.steps[1].steps?.[0].export_id).toBe('wms.avail_stock');
    expect(refundCap.query_pipeline?.steps[2].cases?.[0].when).toBe(
      'steps.fetch_order.amount > 500',
    );
    expect(refundCap.guardrails?.[0].source_doc_ref).toBe('rule-refund-2026#section-2');
    expect(refundCap.handoff_edges?.[0].target).toBe('wms::wms.release_stock');
    expect(refundCap.handoff_edges?.[0].preference_weight).toBe(0.9);
    expect(refundCap.idempotent).toBe(false);

    // Verify A2UI tree, actions, and custom widget SRI
    const surface = parsed.surfaces?.refund_surface;
    expect(surface?.root?.children).toHaveLength(2);
    expect(surface?.root?.children?.[1].type).toBe('NextNodesBanner');
    expect(surface?.actions?.[0].requires_confirm).toBe(true);
    expect(surface?.custom_widget?.url).toBe('widget://refund_heatmap/bundle.js');
    expect(surface?.custom_widget?.sri_hash).toBe(
      'sha256-47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=',
    );

    // Verify Exports, KnowledgeDocs, Triggers
    expect(parsed.exports?.['mall.order_snapshot'].sample_response).toEqual({
      order_id: 'ORD-1001',
      balance: 800,
    });
    expect(parsed.knowledge_docs?.['rule-refund-2026'].base_revision).toBe(2);
    expect(parsed.knowledge_docs?.['rule-refund-2026'].required_permissions.keys).toEqual([
      'order:refund',
    ]);
    expect(parsed.knowledge_docs?.['rule-refund-2026'].content).toContain('¥500');
    expect(parsed.knowledge_docs?.['rule-refund-2026'].source_path).toBe(
      'knowledge/rule-refund-2026.md',
    );
    expect(parsed.triggers?.[0].schedule).toBe('0 */1 * * *');
  });
});

describe('fdeCliV2Bridge exact Go fde-cli JSON contract & Tauri command alignment', () => {
  it('refuses silent fake-simulator fallback when Tauri runtime is unavailable', async () => {
    await expect(fdeCliV2Bridge.validatePack('/packs/mall')).rejects.toThrow(
      FdeSidecarUnavailableError,
    );
    await expect(
      fdeCliV2Bridge.evalCel('draft.amount <= 1000', { draft: { amount: 200 } }, 'bool'),
    ).rejects.toThrow(FdeSidecarUnavailableError);
    await expect(
      fdeCliV2Bridge.runPipeline({
        packDir: '/packs/mall',
        capabilityId: 'mall.order_refund',
        input: { order_id: 'ORD-1' },
        connectorEnv: 'dev',
        isMutation: false,
      }),
    ).rejects.toThrow(FdeSidecarUnavailableError);
  });

  it('blocks prod mutations and prod_domain_blocklist overrides BEFORE invoking Tauri IPC (Review Focus #2)', async () => {
    const spy = vi.fn();
    const bridge = createFdeCliV2Bridge(spy);

    expect(isProdBlocklistedUrl('https://erp.prod.corp.internal/api', ['*.prod.corp.internal'])).toBe(
      true,
    );
    expect(isProdBlocklistedUrl('http://localhost:8080', ['*.prod.corp.internal'])).toBe(false);

    // 1. env == prod mutation blocked
    const prodRes = await bridge.runPipeline({
      packDir: '/packs/mall',
      capabilityId: 'mall.order_refund',
      input: { order_id: 'ORD-1' },
      connectorEnv: 'prod',
      isMutation: true,
      save: true,
    });
    expect(prodRes.ok).toBe(false);
    expect(prodRes.error_code).toBe(ERR_PROD_WRITE_FORBIDDEN);
    expect(spy).not.toHaveBeenCalled();

    // 2. env == dev overridden to prod_domain_blocklist host blocked
    const overrideRes = await bridge.runPipeline({
      packDir: '/packs/mall',
      capabilityId: 'mall.order_refund',
      input: { order_id: 'ORD-1' },
      connectorEnv: 'dev',
      isMutation: false,
      save: true,
      overrideUrl: 'https://mall.prod.corp.internal/v1',
      prodDomainBlocklist: ['*.prod.corp.internal'],
    });
    expect(overrideRes.ok).toBe(false);
    expect(overrideRes.error_code).toBe(ERR_PROD_WRITE_FORBIDDEN);
    expect(spy).not.toHaveBeenCalled();
  });

  it('parses exact Go ValidateReport, EvalCELReport, RunPipelineReport, and PackageReport payloads', async () => {
    const mockInvoke = vi.fn();
    const bridge = createFdeCliV2Bridge(mockInvoke);

    // 1. ValidateReport (failing pack with exact Go ValidationError fields)
    mockInvoke.mockResolvedValueOnce({
      exitCode: 1,
      stdout: JSON.stringify({
        valid: false,
        pack_id: 'mall-refund-ops',
        namespace: 'mall',
        version: '0.0.0-draft',
        error_count: 1,
        errors: [
          {
            code: 'CROSS_PACK_CYCLE',
            path: 'pack_refs[0]',
            message: 'transitive cycle detected: mall-refund-ops -> wms-core -> mall-refund-ops',
          },
        ],
      }),
      stderr: '',
      binaryPath: 'fde-cli',
    });

    const valReport = await bridge.validatePack('/packs/mall', { draft: true });
    expect(valReport.valid).toBe(false);
    expect(valReport.version).toBe('0.0.0-draft');
    expect(valReport.error_count).toBe(1);
    expect(valReport.errors[0].code).toBe('CROSS_PACK_CYCLE');
    expect(mockInvoke).toHaveBeenLastCalledWith('fde_cli_validate', {
      packDir: '/packs/mall',
      draft: true,
      format: 'json',
    });

    // 2. EvalCELReport
    mockInvoke.mockResolvedValueOnce({
      exitCode: 0,
      stdout: JSON.stringify({
        ok: true,
        kind: 'bool',
        result: true,
        type: 'bool',
      }),
      stderr: '',
      binaryPath: 'fde-cli',
    });

    const celReport = await bridge.evalCel(
      'draft.refund_amount <= 1000',
      { draft: { refund_amount: 400 } },
      'bool',
    );
    expect(celReport).toEqual({
      ok: true,
      kind: 'bool',
      result: true,
      type: 'bool',
      error: undefined,
    });
    expect(mockInvoke).toHaveBeenLastCalledWith('fde_cli_eval_cel', {
      expr: 'draft.refund_amount <= 1000',
      dataJson: JSON.stringify({ draft: { refund_amount: 400 } }),
      kind: 'bool',
    });

    // 3. RunPipelineReport (nested traces, authorization_stripped, guardrails, handoffs, manual_review_lock)
    mockInvoke.mockResolvedValueOnce({
      exitCode: 1,
      stdout: JSON.stringify({
        ok: false,
        error_code: 'MANUAL_REVIEW_REQUIRED',
        error_message: 'non-idempotent save_endpoint timed out',
        output: { order_id: 'ORD-1001', balance: 800 },
        steps: { fetch_order: { order_id: 'ORD-1001', note: null } },
        traces: [
          {
            step_id: 'wms_stock_call',
            op: 'call',
            duration_ms: 45,
            null_fields: ['note'],
            request_url: 'http://localhost:8080/api/v1/stock',
            sanitized_headers: { 'X-Dev-Token': '***REDACTED***' },
            authorization_stripped: true,
            children: [
              {
                step_id: 'wms_query',
                op: 'call',
                duration_ms: 20,
              },
            ],
          },
        ],
        guardrail_results: [
          {
            rule_id: 'refund_within_balance',
            expr: 'draft.refund_amount <= 1000',
            passed: true,
            message: 'ok',
            source_doc_ref: 'rule-refund-2026#section-2',
          },
        ],
        handoff_candidates: [
          {
            target: 'wms::wms.release_stock',
            capability_id: 'wms.release_stock',
            pack_id: 'wms-core',
            title: 'Release Reserved Stock',
            mapped_params: { sku_id: 'SKU-1' },
          },
        ],
        manual_review_lock: {
          locked: true,
          status: 'manual_review',
          business_object_key: 'refund:ORD-1001',
          retry_count: 0,
          reason: 'non-idempotent write timed out; retries physically disabled (retry=0)',
        },
      }),
      stderr: '',
      binaryPath: 'fde-cli',
    });

    const runReport = await bridge.runPipeline({
      packDir: '/packs/mall',
      capabilityId: 'mall.order_refund',
      input: { order_id: 'ORD-1001' },
      connectorEnv: 'dev',
      isMutation: true,
      save: true,
      allowProdReadonly: false,
      overrideFile: '/packs/mall/.fde-local.json',
      perms: ['mall-api::order:refund', 'wms-api::stock:read'],
    });
    expect(runReport.ok).toBe(false);
    expect(runReport.error_code).toBe('MANUAL_REVIEW_REQUIRED');
    expect(runReport.traces[0].authorization_stripped).toBe(true);
    expect(runReport.traces[0].children?.[0].step_id).toBe('wms_query');
    expect(runReport.guardrail_results[0].source_doc_ref).toBe('rule-refund-2026#section-2');
    expect(runReport.handoff_candidates[0].mapped_params).toEqual({ sku_id: 'SKU-1' });
    expect(runReport.manual_review_lock?.retry_count).toBe(0);

    // 4. PackageReport
    mockInvoke.mockResolvedValueOnce({
      exitCode: 0,
      stdout: JSON.stringify({
        ok: true,
        archive_path: '/tmp/mall-refund-ops.fdepack.tar.gz',
        sha256: 'abc123def456',
        files_count: 9,
        checks: [
          { name: 'static_validate', passed: true, message: '0 errors' },
          { name: 'widget_security', passed: true, message: 'verified 1 widget' },
          { name: 'secret_and_dirty_scan', passed: true, message: 'local overrides excluded' },
          { name: 'knowledge_permissions', passed: true, message: 'all 1 docs protected' },
          { name: 'simulation_fixtures', passed: true, message: 'verified 4 fixtures' },
        ],
        errors: [],
      }),
      stderr: '',
      binaryPath: 'fde-cli',
    });

    const pkgReport = await bridge.packagePack(
      '/packs/mall',
      '/tmp/mall-refund-ops.fdepack.tar.gz',
      '/packs/mall/widgets',
    );
    expect(pkgReport.ok).toBe(true);
    expect(pkgReport.sha256).toBe('abc123def456');
    expect(pkgReport.checks).toHaveLength(5);
    expect(mockInvoke).toHaveBeenLastCalledWith('fde_cli_package', {
      packDir: '/packs/mall',
      outPath: '/tmp/mall-refund-ops.fdepack.tar.gz',
      widgetDistDir: '/packs/mall/widgets',
    });
  });

  it('wires widget build, local overrides, Git ops, Hub catalog sync/submit, and dev MCP commands to exact Tauri IPC names', async () => {
    const mockInvoke = vi.fn().mockResolvedValue({ ok: true });
    const bridge = createFdeCliV2Bridge(mockInvoke);

    const overrides: LocalOverrides = {
      connector_urls: { 'mall-api': 'http://localhost:8080' },
      prod_domain_blocklist: ['*.prod.corp.internal'],
    };

    await bridge.buildCustomWidget('/packs/mall', 'refund_heatmap', 307200);
    expect(mockInvoke).toHaveBeenLastCalledWith('build_custom_widget', {
      packDir: '/packs/mall',
      slotId: 'refund_heatmap',
      maxGzipBytes: 307200,
    });

    await bridge.readLocalOverrides('/packs/mall');
    expect(mockInvoke).toHaveBeenLastCalledWith('read_local_overrides', {
      packDir: '/packs/mall',
    });

    await bridge.writeLocalOverrides('/packs/mall', overrides);
    expect(mockInvoke).toHaveBeenLastCalledWith('write_local_overrides', {
      packDir: '/packs/mall',
      overrides,
    });

    await bridge.gitStatusDiff('/packs/mall');
    expect(mockInvoke).toHaveBeenLastCalledWith('git_status_diff', {
      packDir: '/packs/mall',
    });

    await bridge.gitCommitPush({
      packDir: '/packs/mall',
      message: 'feat: add refund guardrail',
      push: false,
    });
    expect(mockInvoke).toHaveBeenLastCalledWith('git_commit_push', {
      packDir: '/packs/mall',
      message: 'feat: add refund guardrail',
      push: false,
      remote: undefined,
      branch: undefined,
    });

    await bridge.syncHubCatalog({
      hubUrl: 'https://hub.corp.internal',
      token: 'submitter-pat',
      packDir: '/packs/mall',
    });
    expect(mockInvoke).toHaveBeenLastCalledWith('sync_hub_catalog', {
      hubUrl: 'https://hub.corp.internal',
      token: 'submitter-pat',
      packDir: '/packs/mall',
      policyCachePath: undefined,
    });

    await bridge.submitPackBundle({
      hubUrl: 'https://hub.corp.internal',
      token: 'submitter-pat',
      archivePath: '/tmp/mall.fdepack.tar.gz',
      packId: 'mall-refund-ops',
      summary: 'Ready for admin review',
    });
    expect(mockInvoke).toHaveBeenLastCalledWith('submit_pack_bundle', {
      hubUrl: 'https://hub.corp.internal',
      token: 'submitter-pat',
      archivePath: '/tmp/mall.fdepack.tar.gz',
      packId: 'mall-refund-ops',
      summary: 'Ready for admin review',
      simulationSummaryJson: undefined,
    });

    await bridge.mcpDevQuery({
      transport: 'http',
      method: 'tools/list',
      url: 'http://localhost:8090/mcp',
    });
    expect(mockInvoke).toHaveBeenLastCalledWith('mcp_dev_query', {
      request: {
        transport: 'http',
        method: 'tools/list',
        url: 'http://localhost:8090/mcp',
      },
    });
  });

  it('maps all 6 LightingCheckCodes to exact jump targets and Spec §5.10 engineer-facing copy', () => {
    const cases = [
      ['MISSING_PERMISSIONS', 'permissions', '缺权限标识'],
      ['WRITE_SAFETY_INCOMPLETE', 'surface_guardrails', '写操作缺审批或回读规则'],
      ['PIPELINE_CONTRACT_ERROR', 'pipeline', '接口调用链契约错误'],
      ['INVALID_ID_OR_DOMAIN', 'basic', '标识或所属域不合法'],
      ['LOCKED_GLOBAL_KB_VIOLATION', 'knowledge', '违反公司知识库锁定规则'],
      ['UNREVIEWED_CHANGES', 'review', '待人工确认'],
    ] as const;

    for (const [code, expectedJump, expectedLabel] of cases) {
      const normalized = normalizeLightingCheckItem({ code });
      expect(normalized.jumpSection).toBe(expectedJump);
      expect(normalized.label).toBe(expectedLabel);
    }

    expect(STATE_COLORS.dark.label).toBe('已忽略');
    expect(STATE_COLORS.warm.label).toBe('待处理');
    expect(STATE_COLORS.lit.label).toBe('已确认');
    expect(STATE_COLORS.released.label).toBe('已发布');
    expect((zhCN as Record<string, string>)['ide.action.confirmReady']).toBe('确认可用');
    expect((zhCN as Record<string, string>)['ide.action.detailConfig']).toBe('详细配置');
  });
});
