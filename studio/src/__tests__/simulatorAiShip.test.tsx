import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { setLocale } from '../i18n';

beforeAll(() => {
  setLocale('en-US');
});

afterAll(() => {
  setLocale('zh-CN');
});
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { App } from '../App';
import { createPackFromTemplate } from '../data/benchmarkTemplates';
import { ERR_PROD_WRITE_FORBIDDEN, type FdeCliV2Bridge } from '../ipc/fdeCliBridge';
import type {
  EffectiveStudioPolicy,
  LocalOverrides,
  RunPipelineReport,
  ValidateReport,
} from '../types/packContract';
import { LocalOverrideModal } from '../components/simulator/LocalOverrideModal';
import {
  MultiTierSimulator,
  type SimulationRegressionSummary,
} from '../components/simulator/MultiTierSimulator';
import {
  AiDraftDrawer,
  scrubCloudPromptSecrets,
} from '../components/AiDraftDrawer';
import { GitSubmitPanel } from '../components/ship/GitSubmitPanel';

function buildOrderRefundMockReport(
  input: Record<string, unknown>,
  opts: { simulateWriteTimeout?: boolean } = {},
): RunPipelineReport {
  const amount = Number(input.refund_amount ?? 120);
  const orderId = String(input.order_id ?? 'ORD-20261227-001');
  const skuId = String(input.sku_id ?? 'SKU-1001');

  const baseQueryTraces: RunPipelineReport['traces'] = [
    {
      step_id: 'fetch_refund_context',
      op: 'parallel',
      duration_ms: 88,
      input: { order_id: orderId, sku_id: skuId },
      output: { ok: true },
      children: [
        {
          step_id: 'fetch_order',
          op: 'call',
          duration_ms: 41,
          request_url: 'http://localhost:8080/api/v1/orders/ORD-20261227-001',
          authorization_stripped: true,
          sanitized_headers: { 'X-Order-Hub-Sig': 'sha256:redacted', 'X-Act-As-User': 'dev-fde-01' },
          null_fields: ['buyer_vip_tag'],
          input: { order_id: orderId },
          output: { order_id: orderId, primary_sku_id: skuId, balance: 800, buyer_vip_tag: null },
        },
        {
          step_id: 'fetch_wms_stock',
          op: 'call',
          duration_ms: 47,
          request_url: 'cross-pack://wms-core/wms.avail_stock',
          authorization_stripped: true,
          input: { sku_id: skuId },
          output: { avail_qty: 24, reserved_qty: 3 },
          children: [
            {
              step_id: 'wms.query_stock_db',
              op: 'call',
              duration_ms: 35,
              request_url: 'http://localhost:8090/wms/v1/stock/SKU-1001',
              authorization_stripped: true,
              sanitized_headers: { 'X-Wms-Hub': 'redacted' },
              null_fields: ['warehouse_remark'],
              input: { sku_id: skuId },
              output: { avail_qty: 24, reserved_qty: 3, warehouse_remark: null },
            },
          ],
        },
      ],
    },
  ];

  // Scenario 2: ¥1500 CEL Hard Block (0 downstream write calls)
  if (amount > 1000) {
    return {
      ok: false,
      error_code: 'CEL_HARD_GUARDRAIL_BLOCKED',
      error_message: 'Refund amount ¥1500 exceeds single-order ceiling ¥1000.',
      trace_id: '4bf92f3577b34da6a3ce929d0e0e1500',
      output: {
        order_id: orderId,
        sku_id: skuId,
        refundable_balance: 800,
        wms_reserved_qty: 3,
      },
      steps: { fetch_order: { balance: 800 } },
      traces: baseQueryTraces,
      guardrail_results: [
        {
          rule_id: 'refund_balance_and_1000_ceiling',
          expr: 'draft.refund_amount > 0 && draft.refund_amount <= steps.fetch_order.balance && draft.refund_amount <= 1000',
          passed: false,
          message: '退款金额必须大于 0，不得超过订单可退余额，且单笔硬上限为 ¥1000',
          source_doc_ref: 'rule-refund-2026#section-2',
        },
      ],
      handoff_candidates: [],
    };
  }

  // Scenario 4: Non-idempotent write timeout -> manual_review lock (retry_count: 0)
  if (opts.simulateWriteTimeout) {
    return {
      ok: false,
      error_code: 'WRITE_TIMEOUT_MANUAL_REVIEW',
      error_message: 'Non-idempotent write timed out; locked for manual review with 0 retries.',
      trace_id: '4bf92f3577b34da6a3ce929d0e0e9999',
      output: {
        order_id: orderId,
        sku_id: skuId,
        refundable_balance: 800,
      },
      steps: {},
      traces: [
        ...baseQueryTraces,
        {
          step_id: 'save_endpoint',
          op: 'call',
          duration_ms: 10000,
          request_url: 'http://localhost:8080/api/v1/orders/ORD-20261227-001/refund',
          authorization_stripped: true,
          error: 'context deadline exceeded (non-idempotent write not retried)',
          input: { order_id: orderId, refund_amount: amount },
          output: {},
        },
      ],
      guardrail_results: [
        {
          rule_id: 'refund_balance_and_1000_ceiling',
          expr: 'draft.refund_amount > 0 && draft.refund_amount <= steps.fetch_order.balance && draft.refund_amount <= 1000',
          passed: true,
          message: 'Guardrail passed',
          source_doc_ref: 'rule-refund-2026#section-2',
        },
      ],
      handoff_candidates: [],
      manual_review_lock: {
        locked: true,
        status: 'manual_review',
        business_object_key: `order-refund:${orderId}`,
        retry_count: 0,
        reason: 'Non-idempotent settlement mutation timed out; anti-duplicate lock engaged (retry_count=0).',
      },
    };
  }

  // Scenario 1 (¥120 normal) & Scenario 3 (¥600 finance approval)
  const approvalRoute = amount > 500 ? 'finance_approver' : 'after_sales_self_confirm';
  return {
    ok: true,
    trace_id: amount > 500 ? '4bf92f3577b34da6a3ce929d0e0e0600' : '4bf92f3577b34da6a3ce929d0e0e0120',
    output: {
      order_id: orderId,
      sku_id: skuId,
      refundable_balance: 800,
      wms_reserved_qty: 3,
      approval_route: approvalRoute,
      committed: approvalRoute === 'after_sales_self_confirm',
    },
    steps: { fetch_order: { balance: 800 } },
    traces: [
      ...baseQueryTraces,
      {
        step_id: 'save_endpoint',
        op: 'call',
        duration_ms: 52,
        request_url: 'http://localhost:8080/api/v1/orders/ORD-20261227-001/refund',
        authorization_stripped: true,
        sanitized_headers: { 'X-Order-Hub-Sig': 'sha256:redacted' },
        input: { order_id: orderId, refund_amount: amount },
        output: { receipt_id: 'RCPT-2026-001', approval_route: approvalRoute },
      },
    ],
    guardrail_results: [
      {
        rule_id: 'refund_balance_and_1000_ceiling',
        expr: 'draft.refund_amount > 0 && draft.refund_amount <= steps.fetch_order.balance && draft.refund_amount <= 1000',
        passed: true,
        message: 'Guardrail passed',
        source_doc_ref: 'rule-refund-2026#section-2',
      },
    ],
    handoff_candidates: [
      {
        id: 'edge_wms_release_stock',
        target: 'wms::wms.release_stock',
        capability_id: 'wms::wms.release_stock',
        pack_id: 'wms-core',
        title: '释放预占库存 (WMS)',
        mapped_params: {
          order_id: orderId,
          sku_id: skuId,
        },
        intent_hints: ['after_sales_clerk', 'warehouse_ops'],
        preference_weight: 0.92,
      },
    ],
  };
}

function createMockV2Bridge(overrides?: Partial<FdeCliV2Bridge>): FdeCliV2Bridge {
  let lastLocalOverrides: LocalOverrides = {
    connector_urls: {},
    connector_headers: {},
    prod_domain_blocklist: ['*.prod.internal', 'prod.api.internal'],
    pack_mounts: {},
    step_overrides: {},
    simulated_permissions: ['order-api::order:read', 'order-api::order:refund', 'wms-api::stock:read'],
    simulated_data_scopes: { store_ids: ['STORE-042'] },
    simulate_approver_confirm: false,
  };

  return {
    validatePack: vi.fn(async (): Promise<ValidateReport> => ({
      valid: true,
      pack_id: 'order-refund-pack',
      namespace: 'order',
      version: '0.0.0-draft',
      error_count: 0,
      errors: [],
    })),
    evalCel: vi.fn(async () => ({ ok: true, kind: 'bool', result: true, type: 'bool' })),
    runPipeline: vi.fn(async (params) => {
      const timeoutOverride = Boolean(lastLocalOverrides.step_overrides?.save_endpoint?.simulate_timeout);
      const isTimeoutReason = String(params.input.reason ?? '').toLowerCase().includes('timeout');
      return buildOrderRefundMockReport(params.input, {
        simulateWriteTimeout: timeoutOverride || isTimeoutReason,
      });
    }),
    packagePack: vi.fn(async (_packDir, outPath) => ({
      ok: true,
      archive_path: outPath,
      sha256: 'sha256-9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08',
      files_count: 9,
      checks: [
        { name: 'validate_draft', passed: true },
        { name: 'widgets', passed: true },
        { name: 'secrets', passed: true },
        { name: 'knowledge_permissions', passed: true },
      ],
      errors: [],
    })),
    buildCustomWidget: vi.fn(async () => ({
      ok: true,
      slotId: 'custom_widget',
      bundlePath: 'widgets/custom_widget/dist/bundle.js',
      logicalUrl: 'widget://custom_widget/bundle.js',
      sriHash: 'sha256-abcdef1234567890abcdef1234567890',
      rawBytes: 42000,
      gzipBytes: 14000,
      maxGzipBytes: 307200,
      forbiddenApis: [],
      buildStdout: '',
      buildStderr: '',
      errors: [],
    })),
    watchWidgetDir: vi.fn(async (widgetDir, slotId) => ({
      watching: true,
      widgetDir,
      slotId,
      eventName: 'widget:changed',
      initialFingerprint: 'abc',
    })),
    readLocalOverrides: vi.fn(async () => lastLocalOverrides),
    writeLocalOverrides: vi.fn(async (packDir, next) => {
      lastLocalOverrides = next;
      return `${packDir}/.fde-local.json`;
    }),
    secretScanPack: vi.fn(async () => ({
      clean: true,
      filesScanned: 10,
      excludedLocalOverride: true,
      findings: [],
    })),
    gitStatusDiff: vi.fn(async () => ({
      isGitRepo: true,
      branch: 'feat/order-refund-draft',
      files: [{ path: 'capabilities/order.refund.yaml', status: 'M' }],
      diff: 'diff --git a/capabilities/order.refund.yaml b/capabilities/order.refund.yaml\n+  idempotent: false',
      clean: false,
    })),
    gitCommitPush: vi.fn(async (params) => ({
      committed: true,
      pushed: Boolean(params.push),
      commitHash: 'a1b2c3d',
      stdout: '',
      stderr: '',
      message: params.push ? 'Committed and pushed to origin.' : 'Committed locally.',
    })),
    syncHubCatalog: vi.fn(async (params) => ({
      connectors: {},
      exports: {},
      knowledgeDocs: {},
      studioPolicy: {
        allow_personal_byo_key: true,
        enforced_offline: false,
        tampered: false,
        source: 'hub_sync',
        hub_url: params.hubUrl,
        updated_at: '2026-12-27T13:00:00Z',
        reason: 'Synced from Hub.',
      },
      lockfilePath: `${params.packDir}/pack-deps.lock.yaml`,
      policyCachePath: '/tmp/studio-policy.json',
    })),
    getCachedStudioPolicy: vi.fn(async () => ({
      allow_personal_byo_key: true,
      enforced_offline: false,
      tampered: false,
      source: 'default',
      hub_url: '',
      updated_at: '',
      reason: 'Default policy.',
    })),
    submitPackBundle: vi.fn(async (params) => ({
      id: 'sub_20261227_001',
      pack_id: params.packId,
      status: 'pending_review',
      sha256: 'sha256-9f86d081884c7d659a2feaa0c55ad015',
      review_url: `${params.hubUrl}/admin/submissions/sub_20261227_001`,
      knowledge_conflicts: [],
    })),
    mcpDevQuery: vi.fn(async (req) => ({
      ok: true,
      transport: req.transport,
      method: req.method,
      result: { resources: [{ uri: 'file:///OrderRefundController.java', name: 'OrderRefundController' }] },
    })),
    readLocalGitPack: vi.fn(async () => ({})),
    writeLocalGitPack: vi.fn(async (_dir, files) => Object.keys(files)),
    launchExternalIde: vi.fn(async (params) => ({
      launched: true,
      engine: 'tauri-fde-cli' as const,
      ide: params.ide,
      workspacePath: params.workspacePath,
      filesWritten: Object.keys(params.scaffoldFiles),
      message: 'Launched IDE',
    })),
    ...overrides,
  };
}

describe('Task 12: LocalOverrideModal (.fde-local.json & Review Focus #2)', () => {
  it('reads/writes .fde-local.json, warns on prod_domain_blocklist URL, and configures cross-pack mounts & approver confirm', async () => {
    const user = userEvent.setup();
    const pack = createPackFromTemplate('order-refund-pack');
    const writeSpy = vi.fn(async (dir: string) => `${dir}/.fde-local.json`);
    const readSpy = vi.fn(async (): Promise<LocalOverrides> => ({}));
    const onChangeOverrides = vi.fn();
    const onClose = vi.fn();

    render(
      <LocalOverrideModal
        pack={pack}
        capabilityId="order.refund"
        packDir="./packs/order-refund-pack"
        overrides={{}}
        onChangeOverrides={onChangeOverrides}
        onClose={onClose}
        bridge={{ readLocalOverrides: readSpy, writeLocalOverrides: writeSpy }}
      />,
    );

    // Override order-api base_url to a prod blocklist host -> immediate prod write lock warning (Review Focus #2)
    const urlInput = screen.getByTestId('override-url-order-api');
    await user.type(urlInput, 'https://orders.prod.internal');
    expect(screen.getByTestId('override-prod-warning-order-api')).toHaveTextContent(
      /ErrProdWriteForbiddenInLocalMode/i,
    );

    // Mount sibling pack ../wms-core and toggle simulate_approver_confirm
    await user.click(screen.getByRole('button', { name: /\.\.\/wms-core/i }));
    expect(screen.getByTestId('override-mount-wms-core')).toHaveValue('../wms-core');

    await user.click(screen.getByTestId('override-simulate-approver-checkbox'));
    await user.click(screen.getByTestId('save-local-overrides-btn'));

    await waitFor(() => expect(writeSpy).toHaveBeenCalledTimes(1));
    expect(onChangeOverrides).toHaveBeenCalledWith(
      expect.objectContaining({
        connector_urls: { 'order-api': 'https://orders.prod.internal' },
        pack_mounts: { 'wms-core': '../wms-core' },
        simulate_approver_confirm: true,
      }),
    );
    expect(screen.getByTestId('local-override-status')).toHaveTextContent(/\.gitignore/i);
  });
});

describe('Task 12: MultiTierSimulator & StepInspectorPanel (order.refund E2E + Review Focus #2)', () => {
  it('executes ¥120 normal commit + NextNodesBanner handoff jump, ¥1500 CEL hard block with rule-refund-2026#section-2, ¥600 approval routing + Approval Read-Only toggle, write timeout manual_review lock (retry=0), and fixture regression suite', async () => {
    const user = userEvent.setup();
    const pack = createPackFromTemplate('order-refund-pack');
    const mockBridge = createMockV2Bridge();
    const onHandoffNavigate = vi.fn();
    const onSummary = vi.fn();

    render(
      <MultiTierSimulator
        pack={pack}
        capabilityId="order.refund"
        packDir="./packs/order-refund-pack"
        overrides={{
          connector_urls: { 'order-api': 'http://localhost:8080' },
          simulated_permissions: ['order-api::order:read', 'order-api::order:refund', 'wms-api::stock:read'],
        }}
        onHandoffNavigate={onHandoffNavigate}
        onSimulationSummaryChange={onSummary}
        bridge={mockBridge}
      />,
    );

    // 1. ¥120 Normal Commit + nested cross-pack trace + Authorization STRIPPED + null_fields + NextNodesBanner handoff jump
    await user.click(screen.getByTestId('preset-btn-refund_120_normal'));
    const inspector = screen.getByTestId('step-inspector');
    await waitFor(() =>
      expect(within(inspector).getByTestId('inspector-status-pill')).toHaveTextContent(
        /SIMULATION PASSED/i,
      ),
    );
    expect(within(inspector).getByTestId('trace-step-fetch_refund_context')).toBeInTheDocument();
    expect(within(inspector).getByTestId('trace-children-fetch_refund_context')).toBeInTheDocument();
    expect(within(inspector).getByTestId('auth-stripped-badge-fetch_order')).toHaveTextContent(
      /Authorization: STRIPPED \(No Token Passthrough\)/i,
    );
    // Expand nested child trace fetch_order to verify request_url, sanitized_headers, and yellow null_fields
    await user.click(within(inspector).getByTestId('trace-toggle-fetch_order'));
    expect(within(inspector).getByTestId('trace-url-fetch_order')).toHaveTextContent(
      'http://localhost:8080/api/v1/orders/ORD-20261227-001',
    );
    expect(within(inspector).getByTestId('trace-null-fields-fetch_order')).toHaveTextContent(
      /buyer_vip_tag/i,
    );
    // Expand cross-pack child trace fetch_wms_stock to verify nested wms.query_stock_db
    await user.click(within(inspector).getByTestId('trace-toggle-fetch_wms_stock'));
    expect(within(inspector).getByTestId('trace-step-wms.query_stock_db')).toBeInTheDocument();

    // Click handoff node inside real @fde-studio/ui NextNodesBanner -> pre-fills mapped params
    const handoffContainer = screen.getByTestId('l3-handoff-banner');
    await user.click(within(handoffContainer).getByRole('button', { name: /释放预占库存/i }));
    expect(screen.getByTestId('handoff-jump-banner')).toHaveTextContent(/wms::wms\.release_stock/i);
    expect(onHandoffNavigate).toHaveBeenCalledWith(
      expect.objectContaining({
        capabilityId: 'wms::wms.release_stock',
        mappedParams: { order_id: 'ORD-20261227-001', sku_id: 'SKU-1001' },
      }),
    );

    // 2. ¥1500 CEL Hard Block -> shows rule-refund-2026#section-2 & 0 downstream write calls
    await user.click(screen.getByTestId('preset-btn-refund_1500_cel_block'));
    await waitFor(() =>
      expect(within(inspector).getByTestId('inspector-status-pill')).toHaveTextContent(
        /SIMULATION BLOCKED/i,
      ),
    );
    expect(
      within(inspector).getByTestId('guardrail-citation-refund_balance_and_1000_ceiling'),
    ).toHaveTextContent('rule-refund-2026#section-2');
    expect(within(inspector).getByTestId('zero-downstream-write-badge')).toHaveTextContent(
      /0 downstream write calls executed/i,
    );

    // 3. ¥600 Finance Approval -> route shows finance_approver & switches to Approval Read-Only Snapshot
    await user.click(screen.getByTestId('preset-btn-refund_600_finance_approval'));
    await waitFor(() =>
      expect(screen.getByTestId('approval-route-indicator')).toHaveTextContent('finance_approver'),
    );
    await user.click(screen.getByTestId('tier-tab-APPROVAL_READONLY'));
    expect(screen.getByTestId('approval-readonly-preview')).toHaveTextContent(
      /Approval Read-Only Frozen Snapshot \(readOnly=true\)/i,
    );

    // Verify L2 WeCom + 375px Mobile H5 & L0 Plain Text <=16KB Payload Budget Gauge
    await user.click(screen.getByTestId('tier-tab-L2'));
    expect(screen.getByTestId('wecom-card-preview')).toBeInTheDocument();
    expect(screen.getByTestId('mobile-h5-375-frame')).toBeInTheDocument();

    await user.click(screen.getByTestId('tier-tab-L0'));
    expect(screen.getByTestId('l0-payload-budget-badge')).toHaveTextContent(/\/ 16384 B/i);
    expect(screen.getByTestId('l0-text-payload')).toHaveTextContent(/One-Time Confirmation Link/i);

    // Verify Empty State & Widget Crash ErrorBoundary fallback toggles
    await user.click(screen.getByTestId('toggle-empty-state'));
    expect(screen.getByTestId('empty-state-fallback-preview')).toBeInTheDocument();
    await user.click(screen.getByTestId('toggle-empty-state'));

    const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    await user.click(screen.getByTestId('toggle-widget-crash'));
    expect(screen.getByTestId('widget-crash-fallback-preview')).toBeInTheDocument();
    await user.click(screen.getByTestId('toggle-widget-crash'));
    consoleErrorSpy.mockRestore();

    // 4. Write timeout -> anti-duplicate manual_review lock with retry_count: 0
    await user.click(screen.getByTestId('preset-btn-refund_write_timeout_lock'));
    await waitFor(() =>
      expect(within(inspector).getByTestId('manual-review-lock-card')).toHaveTextContent(
        /manual_review/i,
      ),
    );
    expect(within(inspector).getByTestId('manual-review-lock-card')).toHaveTextContent(
      /retry_count:\s*0/i,
    );

    // 5. Fixture Regression Suite: Save + 1-click Run All Regression Cases
    await user.click(screen.getByTestId('save-fixture-btn'));
    expect(screen.getByTestId('fixture-save-status')).toHaveTextContent(/fixtures\/order\.refund\.json/i);

    await user.click(screen.getByTestId('run-all-fixtures-btn'));
    await waitFor(() => expect(screen.getByTestId('regression-summary-card')).toBeInTheDocument());
    expect(onSummary).toHaveBeenCalledWith(
      expect.objectContaining({
        capabilityId: 'order.refund',
        failed: 0,
      }),
    );
  });

  it('physically disables write submit button when connector env is prod or override URL hits prod_domain_blocklist (Review Focus #2)', () => {
    const prodPack = createPackFromTemplate('order-refund-pack');
    prodPack.connectors!['order-api'].env = 'prod';

    const { rerender } = render(
      <MultiTierSimulator
        pack={prodPack}
        capabilityId="order.refund"
        overrides={{}}
        bridge={createMockV2Bridge()}
      />,
    );

    expect(screen.getByTestId('prod-mutation-lock-banner')).toHaveTextContent(
      ERR_PROD_WRITE_FORBIDDEN,
    );
    expect(screen.getByTestId('simulate-mutation-btn')).toBeDisabled();

    // Now test dev connector whose override URL points to a prod blocklist host (Review Focus #2)
    const devPack = createPackFromTemplate('order-refund-pack');
    rerender(
      <MultiTierSimulator
        pack={devPack}
        capabilityId="order.refund"
        overrides={{
          connector_urls: { 'order-api': 'https://orders.prod.internal' },
          prod_domain_blocklist: ['*.prod.internal'],
        }}
        bridge={createMockV2Bridge()}
      />,
    );

    expect(screen.getByTestId('prod-mutation-lock-banner')).toHaveTextContent(
      /prod_domain_blocklist/i,
    );
    expect(screen.getByTestId('simulate-mutation-btn')).toBeDisabled();
  });
});

describe('Task 12: Upgraded AiDraftDrawer (Review Focus #4: Offline BYO Ban & Mandatory Validate Gate)', () => {
  it('enforces cached offline allow_personal_byo_key=false policy, scrubs cloud secrets, queries read-only dev MCP, locks Apply on validate errors, auto-fixes up to 2 rounds, and marks cherry-picked nodes ai_drafted', async () => {
    const user = userEvent.setup();
    const pack = createPackFromTemplate('order-refund-pack');
    const offlineBanPolicy: EffectiveStudioPolicy = {
      allow_personal_byo_key: false,
      enforced_offline: true,
      tampered: false,
      source: 'signed_offline_cache',
      hub_url: 'https://hub.internal.example.com',
      updated_at: '2026-12-27T12:00:00Z',
      reason: 'Enterprise Hub policy disables personal BYO keys.',
    };

    // First validate call fails (unsafe loop); second validate call (after auto-fix) passes
    const validatePack = vi
      .fn()
      .mockResolvedValueOnce({
        valid: false,
        pack_id: 'order-refund-pack',
        error_count: 2,
        errors: [
          {
            code: 'CAP_EXCEEDED',
            path: 'capabilities.order.refund.query_pipeline.steps[1].max_items',
            message: 'for_each max_items (120) exceeds 50',
          },
          {
            code: 'CAP_EXCEEDED',
            path: 'capabilities.order.refund.query_pipeline.steps[1].concurrency',
            message: 'for_each concurrency (9) exceeds 5',
          },
        ],
      } satisfies ValidateReport)
      .mockResolvedValueOnce({
        valid: true,
        pack_id: 'order-refund-pack',
        error_count: 0,
        errors: [],
      } satisfies ValidateReport)
      .mockResolvedValueOnce({
        valid: true,
        pack_id: 'order-refund-pack',
        error_count: 0,
        errors: [],
      } satisfies ValidateReport);

    const mockBridge = createMockV2Bridge({ validatePack });
    const onApplyDraft = vi.fn();

    render(
      <AiDraftDrawer
        embedded
        pack={pack}
        packDir="./packs/order-refund-pack"
        selectedCapabilityId="order.refund"
        studioPolicy={offlineBanPolicy}
        onApplyDraft={onApplyDraft}
        bridge={mockBridge}
      />,
    );

    // Review Focus #4: Offline BYO key ban enforced
    expect(screen.getByTestId('byo-key-policy-banner')).toHaveTextContent(
      /Enforced offline via signed policy cache/i,
    );
    expect(screen.getByTestId('ai-byo-key-input')).toBeDisabled();
    const byoOption = screen
      .getByTestId('ai-provider-select')
      .querySelector('option[value="personal_byo"]') as HTMLOptionElement;
    expect(byoOption.disabled).toBe(true);

    // Verify cloud secret scrubber unit behavior
    const scrubbed = scrubCloudPromptSecrets(
      'Use sk-live-secret123456 with Bearer eyJhbGciOiJIUzI1NiJ9 and host 10.20.30.40',
    );
    expect(scrubbed.scrubbedText).not.toContain('sk-live-secret123456');
    expect(scrubbed.scrubbedText).not.toContain('eyJhbGciOiJIUzI1NiJ9');
    expect(scrubbed.scrubbedText).not.toContain('10.20.30.40');
    expect(scrubbed.totalRedacted).toBe(3);

    // Query read-only dev MCP
    await user.click(screen.getByTestId('query-dev-mcp-btn'));
    await waitFor(() => expect(screen.getByTestId('dev-mcp-result')).toHaveTextContent(/OK/i));

    // Stage unsafe candidate -> Apply starts disabled
    await user.click(screen.getByTestId('ai-generate-unsafe-btn'));
    expect(screen.getByTestId('ai-apply-draft-btn')).toBeDisabled();

    // Run fde-cli validate -> fails with 2 errors -> Apply stays physically disabled (Review Focus #4)
    await user.click(screen.getByTestId('ai-validate-draft-btn'));
    await waitFor(() =>
      expect(screen.getByTestId('ai-validation-status')).toHaveTextContent(/2 validation error/i),
    );
    expect(screen.getByTestId('ai-apply-draft-btn')).toBeDisabled();

    // Run Auto-Fix loop (round 1/2) -> repairs candidate & re-validates cleanly -> unlocks Apply
    await user.click(screen.getByTestId('ai-autofix-btn'));
    await waitFor(() =>
      expect(screen.getByTestId('ai-validation-status')).toHaveTextContent(/PASSED \(0 errors\)/i),
    );
    expect(screen.getByTestId('ai-apply-draft-btn')).toBeEnabled();

    // Now test Cherry-Pick with multi-section valid draft (guardrail + handoff edge)
    await user.click(screen.getByTestId('ai-generate-draft-btn'));
    expect(screen.getByTestId('diff-citation-sec_cel_guardrail')).toHaveTextContent(
      /knowledge\/rule-refund-2026\.md#section-2/i,
    );
    // Uncheck handoff edge so only guardrail is cherry-picked
    await user.click(screen.getByTestId('cherry-pick-sec_handoff_edge'));
    expect(screen.getByTestId('ai-apply-draft-btn')).toBeDisabled();

    await user.click(screen.getByTestId('ai-validate-draft-btn'));
    await waitFor(() => expect(screen.getByTestId('ai-apply-draft-btn')).toBeEnabled());

    await user.click(screen.getByTestId('ai-apply-draft-btn'));
    expect(onApplyDraft).toHaveBeenCalledTimes(1);
    const [appliedPack, appliedNodes] = onApplyDraft.mock.calls[0];
    expect(appliedPack.capabilities['order.refund'].guardrails?.some((g: { id: string }) => g.id === 'ai_rule_min_amount')).toBe(true);
    expect(appliedPack.capabilities['order.refund'].handoff_edges?.some((e: { id?: string }) => e.id === 'ai_edge_audit_receipt')).toBe(false);
    expect(appliedNodes).toEqual(['order.refund.guardrails.ai_rule_min_amount']);
    expect(screen.getByTestId('ai-applied-notice')).toHaveTextContent(/ai_drafted/i);
  });
});

describe('Task 12: GitSubmitPanel (5-Gate Pre-Submission Check & Dual Submit Channels)', () => {
  it('blocks submission when any of the 5 health checks fail, succeeds online & offline when all 5 pass, and exposes zero release/rollback/env-pull controls', async () => {
    const user = userEvent.setup();
    const pack = createPackFromTemplate('order-refund-pack');
    const mockBridge = createMockV2Bridge();

    const passingSimSummary: SimulationRegressionSummary = {
      capabilityId: 'order.refund',
      ranAt: '2026-12-27T13:05:00Z',
      total: 4,
      passed: 4,
      failed: 0,
      results: [],
    };

    // 1. Render WITHOUT simulation summary (Gate 5 blocked) -> both submit & export disabled
    const { rerender } = render(
      <GitSubmitPanel
        pack={pack}
        packDir="./packs/order-refund-pack"
        hubConfig={{
          hubUrl: 'https://hub.internal.example.com',
          profile: 'dev',
          submitterToken: 'sub-token-123',
        }}
        simulationSummary={null}
        aiDraftedNodes={['order.refund.guardrails.ai_rule_min_amount']}
        bridge={mockBridge}
      />,
    );

    await waitFor(() =>
      expect(screen.getByTestId('health-gate-validate')).toHaveAttribute('data-gate-passed', 'true'),
    );
    expect(screen.getByTestId('health-gate-simulation')).toHaveAttribute(
      'data-gate-passed',
      'false',
    );
    expect(screen.getByTestId('submit-online-hub-btn')).toBeDisabled();
    expect(screen.getByTestId('export-offline-tarball-btn')).toBeDisabled();
    expect(screen.getByTestId('ai-drafted-review-callout')).toHaveTextContent(
      /order\.refund\.guardrails\.ai_rule_min_amount/i,
    );

    // 2. Render with a knowledge doc missing required_permissions (Gate 4 blocked)
    const brokenKbPack = createPackFromTemplate('order-refund-pack');
    brokenKbPack.knowledge_docs!['rule-refund-2026'].required_permissions.keys = [];
    rerender(
      <GitSubmitPanel
        pack={brokenKbPack}
        packDir="./packs/order-refund-pack"
        hubConfig={{
          hubUrl: 'https://hub.internal.example.com',
          profile: 'dev',
          submitterToken: 'sub-token-123',
        }}
        simulationSummary={passingSimSummary}
        bridge={mockBridge}
      />,
    );
    expect(screen.getByTestId('health-gate-knowledge')).toHaveAttribute('data-gate-passed', 'false');
    expect(screen.getByTestId('submit-online-hub-btn')).toBeDisabled();

    // 3. Render with all 5 gates green -> toggle Structured/Raw Git diff, Commit & Push, Online Submit, Offline Export
    rerender(
      <GitSubmitPanel
        pack={pack}
        packDir="./packs/order-refund-pack"
        hubConfig={{
          hubUrl: 'https://hub.internal.example.com',
          profile: 'dev',
          submitterToken: 'sub-token-123',
        }}
        simulationSummary={passingSimSummary}
        bridge={mockBridge}
      />,
    );

    await waitFor(() => expect(screen.getByTestId('submit-online-hub-btn')).toBeEnabled());
    expect(screen.getByTestId('export-offline-tarball-btn')).toBeEnabled();

    // Toggle Structured <-> Raw diff & Commit & Push
    expect(screen.getByTestId('structured-business-diff')).toBeInTheDocument();
    await user.click(screen.getByTestId('diff-mode-raw-btn'));
    expect(screen.getByTestId('raw-git-diff')).toHaveTextContent(/order\.refund\.yaml/i);

    await user.click(screen.getByTestId('git-commit-push-btn'));
    await waitFor(() =>
      expect(screen.getByTestId('git-commit-result')).toHaveTextContent(/Committed and pushed/i),
    );

    // Online submission -> returns pending_review link
    await user.click(screen.getByTestId('submit-online-hub-btn'));
    await waitFor(() =>
      expect(screen.getByTestId('online-submission-receipt')).toHaveTextContent(/pending_review/i),
    );
    expect(screen.getByTestId('submission-review-link')).toHaveAttribute(
      'href',
      'https://hub.internal.example.com/admin/submissions/sub_20261227_001',
    );

    // Offline .fdepack.tar.gz export
    await user.click(screen.getByTestId('export-offline-tarball-btn'));
    await waitFor(() =>
      expect(screen.getByTestId('offline-package-receipt')).toHaveTextContent(/\.fdepack\.tar\.gz/i),
    );

    // Zero version-release, canary, rollback, or env-pull buttons anywhere in GitSubmitPanel
    const panelButtons = within(screen.getByTestId('git-submit-panel')).getAllByRole('button');
    const forbiddenButtonText = /(publish release|release version|rollback|canary|pull from prod|promote to prod)/i;
    for (const btn of panelButtons) {
      expect(btn.textContent ?? '').not.toMatch(forbiddenButtonText);
    }
  });
});

describe('Task 12: Full App Integration (Dual-Entry -> Fullscreen Map -> L3 Editor + Simulator + Overrides + AI + Release)', () => {
  it('opens a project from ProjectGridPage into FullscreenMapStage and opens L3 Node Editor, Global Simulator, Local Overrides, AI Copilot, and Subset Release Modal', async () => {
    const user = userEvent.setup();
    const mockBridge = createMockV2Bridge();

    render(<App bridge={mockBridge} requireLogin={false} />);

    // Starts on TopEntryShell + ProjectGridPage; enter seeded order-refund project into 100% fullscreen map
    await waitFor(() => {
      expect(screen.getByTestId('open-project-proj_mall_refund')).toBeInTheDocument();
    });
    await user.click(screen.getByTestId('open-project-proj_mall_refund'));
    await waitFor(() => {
      expect(screen.getByTestId('fullscreen-map-stage')).toBeInTheDocument();
    });

    // Open Global Simulator drawer via Step 4
    await user.click(screen.getByTestId('step-bar-step-4'));
    expect(screen.getByTestId('global-simulator-drawer')).toBeInTheDocument();
    expect(screen.getByTestId('multi-tier-simulator')).toBeInTheDocument();
    await user.click(screen.getByTestId('close-global-simulator-btn'));

    // Open Local Overrides modal via ⚙ Project Settings
    await user.click(screen.getByTestId('step-bar-settings-btn'));
    await user.click(screen.getByTestId('settings-open-overrides'));
    expect(screen.getByTestId('local-override-modal')).toBeInTheDocument();
    await user.click(screen.getByTestId('close-local-overrides-btn'));

    // Open AI Copilot drawer via ⌘K Command Palette
    await user.click(screen.getByTestId('map-search-trigger'));
    await user.click(screen.getByTestId('palette-cmd-ai'));
    expect(screen.getByTestId('ai-draft-drawer')).toBeInTheDocument();

    // Open Subset Release modal via Step 5
    await user.click(screen.getByTestId('step-bar-step-5'));
    expect(screen.getByTestId('subset-release-modal')).toBeInTheDocument();
  });
});
