import React, { useMemo, useState } from 'react';
import {
  A2UISurfaceRenderer,
  CustomWidgetSlot,
  EmptyState,
  NextNodesBanner,
  type A2UIComponentNode as UiComponentNode,
  type A2UISurfaceTemplate,
  type CustomWidgetComponent,
  type DataModel,
  type GuardrailResult as UiGuardrailResult,
  type SuggestedNextNode,
} from '@fde-studio/ui';
import {
  ERR_PROD_WRITE_FORBIDDEN,
  FdeSidecarUnavailableError,
  fdeCliV2Bridge,
  isProdBlocklistedUrl,
  type FdeCliV2Bridge,
} from '../../ipc/fdeCliBridge';
import type {
  A2UIComponentNode,
  A2UISurface,
  BusinessPack,
  Capability,
  HandoffCandidate,
  LocalOverrides,
  PackEnvTarget,
  RunPipelineReport,
} from '../../types/packContract';
import { DEFAULT_PROD_DOMAIN_BLOCKLIST } from './LocalOverrideModal';
import { StepInspectorPanel } from './StepInspectorPanel';

export type SimulatorViewTier = 'L3' | 'L2' | 'APPROVAL_READONLY' | 'L0';

export const L0_PAYLOAD_BUDGET_BYTES = 16 * 1024;

export interface SimulationFixtureCase {
  id: string;
  name: string;
  capabilityId: string;
  input: Record<string, unknown>;
  save: boolean;
  simulateWriteTimeout?: boolean;
  expectOk?: boolean;
  expectErrorCode?: string;
  expectManualReviewLock?: boolean;
  expectGuardrailFailed?: boolean;
}

export interface SimulationFixtureRunResult {
  fixtureId: string;
  name: string;
  passed: boolean;
  ok: boolean;
  errorCode?: string;
  manualReviewLocked?: boolean;
  message: string;
}

export interface SimulationRegressionSummary {
  capabilityId: string;
  ranAt: string;
  total: number;
  passed: number;
  failed: number;
  results: SimulationFixtureRunResult[];
}

export interface MultiTierSimulatorProps {
  pack: BusinessPack;
  capabilityId: string;
  packDir?: string;
  overrides: LocalOverrides;
  onChangeOverrides?: (next: LocalOverrides) => void;
  onOpenLocalOverrides?: () => void;
  onHandoffNavigate?: (node: SuggestedNextNode) => void;
  onSimulationSummaryChange?: (summary: SimulationRegressionSummary) => void;
  bridge?: Pick<
    FdeCliV2Bridge,
    'runPipeline' | 'readLocalOverrides' | 'writeLocalOverrides' | 'writeLocalGitPack'
  >;
}

const CrashingDemoWidget: CustomWidgetComponent = () => {
  throw new Error('Simulated CustomWidgetSlot runtime exception');
};

function convertNodeToUi(node: A2UIComponentNode): UiComponentNode {
  return {
    id: node.id,
    type: node.type,
    props: node.props,
    bind: node.bind,
    children: node.children?.map(convertNodeToUi),
  };
}

function buildUiSurfaceTemplate(
  pack: BusinessPack,
  capability: Capability,
  surface: A2UISurface | undefined,
  readOnly: boolean,
): A2UISurfaceTemplate {
  const root: UiComponentNode = surface?.root
    ? convertNodeToUi(surface.root)
    : {
        id: 'sim_fallback_root',
        type: 'Stack',
        children: [
          {
            id: 'sim_fallback_diff',
            type: 'DiffViewer',
            props: { title: `${capability.name || capability.id || 'Capability'} Preview` },
          },
          {
            id: 'sim_fallback_next',
            type: 'NextNodesBanner',
            bind: 'suggested_next_nodes',
            props: { title: 'Recommended Next Steps' },
          },
        ],
      };

  const actions = (surface?.actions ?? []).map((act) => ({
    id: act.id,
    label: act.label,
    variant: (act.variant as 'primary' | 'secondary' | 'danger' | 'ghost') || 'primary',
    actionType: act.action_type,
    requiresConfirm: act.requires_confirm,
    confirmTitle: act.confirm_title,
    confirmMessage: act.confirm_message,
  }));

  return {
    surfaceId: surface?.id ?? capability.surface_id ?? 'default_surface',
    surfaceVersion: surface?.version ?? '1.0.0',
    packVersion: pack.manifest.version || '0.0.0-draft',
    namespace: pack.manifest.namespace,
    title: surface?.title ?? capability.name ?? capability.id ?? 'Capability Workbench',
    description: capability.description,
    readOnly,
    root,
    actions,
  };
}

function defaultFixturesForCapability(capabilityId: string): SimulationFixtureCase[] {
  if (capabilityId === 'order.refund') {
    return [
      {
        id: 'refund_120_normal',
        name: '¥120 Normal Commit + Handoff',
        capabilityId,
        input: {
          order_id: 'ORD-20261227-001',
          sku_id: 'SKU-1001',
          refund_amount: 120,
          reason: 'Outer package damaged',
        },
        save: true,
        expectOk: true,
      },
      {
        id: 'refund_1500_cel_block',
        name: '¥1500 CEL Hard Block (rule-refund-2026#section-2)',
        capabilityId,
        input: {
          order_id: 'ORD-20261227-001',
          sku_id: 'SKU-1001',
          refund_amount: 1500,
          reason: 'Exceeds ¥1000 single-order cap',
        },
        save: true,
        expectOk: false,
        expectGuardrailFailed: true,
      },
      {
        id: 'refund_600_finance_approval',
        name: '¥600 Finance Approval Route (>¥500)',
        capabilityId,
        input: {
          order_id: 'ORD-20261227-001',
          sku_id: 'SKU-1001',
          refund_amount: 600,
          reason: 'Partial shipment damaged (>500 finance approval)',
        },
        save: true,
        expectOk: true,
      },
      {
        id: 'refund_write_timeout_lock',
        name: 'Non-Idempotent Write Timeout (manual_review, retry=0)',
        capabilityId,
        input: {
          order_id: 'ORD-20261227-001',
          sku_id: 'SKU-1001',
          refund_amount: 120,
          reason: 'Simulate settlement write timeout',
        },
        save: true,
        simulateWriteTimeout: true,
        expectOk: false,
        expectManualReviewLock: true,
      },
    ];
  }

  return [
    {
      id: `${capabilityId.replace(/[^a-zA-Z0-9_]/g, '_')}_default`,
      name: `Default ${capabilityId} Query`,
      capabilityId,
      input: {
        order_id: 'ORD-20261227-001',
        store_id: 'STORE-042',
        sku_id: 'SKU-1001',
        refund_amount: 120,
      },
      save: false,
      expectOk: true,
    },
  ];
}

function handoffCandidatesToSuggestedNodes(candidates: HandoffCandidate[]): SuggestedNextNode[] {
  return candidates.map((c) => ({
    capabilityId: c.capability_id || c.target,
    packId: c.pack_id,
    title: c.title || c.target,
    mappedParams: c.mapped_params,
    intentHints: c.intent_hints,
    preferenceWeight: c.preference_weight,
    reason: 'Permission-filtered handoff candidate',
  }));
}

function resolveApprovalRoute(
  capability: Capability,
  input: Record<string, unknown>,
  report: RunPipelineReport | null,
): string {
  const fromOutput = report?.output?.approval_route;
  if (typeof fromOutput === 'string' && fromOutput.trim()) {
    return fromOutput;
  }
  const amount = Number(input.refund_amount ?? 0);
  if (capability.approval_route_expr?.includes('500')) {
    return amount > 500 ? 'finance_approver' : 'after_sales_self_confirm';
  }
  return 'self_confirm';
}

function byteLengthUtf8(text: string): number {
  if (typeof TextEncoder !== 'undefined') {
    return new TextEncoder().encode(text).length;
  }
  return text.length;
}

export const MultiTierSimulator: React.FC<MultiTierSimulatorProps> = ({
  pack,
  capabilityId,
  packDir = './pack',
  overrides,
  onChangeOverrides,
  onOpenLocalOverrides,
  onHandoffNavigate,
  onSimulationSummaryChange,
  bridge = fdeCliV2Bridge,
}) => {
  const capability = pack.capabilities[capabilityId];
  const surface = capability?.surface_id ? pack.surfaces?.[capability.surface_id] : undefined;

  const [tier, setTier] = useState<SimulatorViewTier>('L3');
  const [simulateEmptyState, setSimulateEmptyState] = useState(false);
  const [simulateWidgetCrash, setSimulateWidgetCrash] = useState(false);
  const [allowProdReadonly, setAllowProdReadonly] = useState(false);

  const [inputState, setInputState] = useState<Record<string, unknown>>(() => ({
    order_id: 'ORD-20261227-001',
    sku_id: 'SKU-1001',
    refund_amount: 120,
    reason: 'Outer package damaged',
  }));
  const [inputJsonText, setInputJsonText] = useState<string>(() =>
    JSON.stringify(
      {
        order_id: 'ORD-20261227-001',
        sku_id: 'SKU-1001',
        refund_amount: 120,
        reason: 'Outer package damaged',
      },
      null,
      2,
    ),
  );
  const [inputJsonError, setInputJsonError] = useState<string | null>(null);

  const [report, setReport] = useState<RunPipelineReport | null>(null);
  const [running, setRunning] = useState(false);
  const [sidecarError, setSidecarError] = useState<string | null>(null);
  const [activeHandoffBanner, setActiveHandoffBanner] = useState<{
    target: string;
    title: string;
    params: Record<string, unknown>;
  } | null>(null);

  const [fixtures, setFixtures] = useState<SimulationFixtureCase[]>(() =>
    defaultFixturesForCapability(capabilityId),
  );
  const [fixtureSaveStatus, setFixtureSaveStatus] = useState<string | null>(null);
  const [regressionSummary, setRegressionSummary] = useState<SimulationRegressionSummary | null>(
    null,
  );
  const [runningRegression, setRunningRegression] = useState(false);

  // Determine effective write connector env & override prod blocklist status (Review Focus #2)
  const saveConnId =
    capability?.save_endpoint?.connector_id ?? Object.keys(pack.connectors ?? {})[0];
  const saveConnector = saveConnId ? pack.connectors?.[saveConnId] : undefined;
  const effectiveConnectorEnv: PackEnvTarget = saveConnector?.env ?? 'dev';
  const prodBlocklist =
    overrides.prod_domain_blocklist && overrides.prod_domain_blocklist.length > 0
      ? overrides.prod_domain_blocklist
      : DEFAULT_PROD_DOMAIN_BLOCKLIST;
  const saveOverrideUrl = saveConnId ? overrides.connector_urls?.[saveConnId] : undefined;
  const anyBlockedOverrideUrl = useMemo(() => {
    for (const [cid, url] of Object.entries(overrides.connector_urls ?? {})) {
      if (url && isProdBlocklistedUrl(url, prodBlocklist)) {
        return { connectorId: cid, url };
      }
    }
    return null;
  }, [overrides.connector_urls, prodBlocklist]);

  const isProdWriteLocked =
    effectiveConnectorEnv === 'prod' ||
    Boolean(saveOverrideUrl && isProdBlocklistedUrl(saveOverrideUrl, prodBlocklist)) ||
    Boolean(anyBlockedOverrideUrl);

  const prodLockReason = useMemo(() => {
    if (effectiveConnectorEnv === 'prod') {
      return `${ERR_PROD_WRITE_FORBIDDEN}: Write connector "${saveConnId ?? 'unknown'}" has env="prod". Local mutations are physically disabled.`;
    }
    if (anyBlockedOverrideUrl) {
      return `${ERR_PROD_WRITE_FORBIDDEN}: Local override URL "${anyBlockedOverrideUrl.url}" for "${anyBlockedOverrideUrl.connectorId}" hits prod_domain_blocklist. Local mutations are physically disabled.`;
    }
    return null;
  }, [effectiveConnectorEnv, saveConnId, anyBlockedOverrideUrl]);

  const updateInput = (next: Record<string, unknown>) => {
    setInputState(next);
    setInputJsonText(JSON.stringify(next, null, 2));
    setInputJsonError(null);
  };

  const handleJsonChange = (raw: string) => {
    setInputJsonText(raw);
    try {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        setInputState(parsed as Record<string, unknown>);
        setInputJsonError(null);
      } else {
        setInputJsonError('Input payload must be a JSON object');
      }
    } catch (err) {
      setInputJsonError(`Invalid JSON: ${err instanceof Error ? err.message : String(err)}`);
    }
  };

  const executeRun = async (opts: {
    input: Record<string, unknown>;
    save: boolean;
    simulateWriteTimeout?: boolean;
  }): Promise<RunPipelineReport | null> => {
    if (!capability) return null;
    if (opts.save && isProdWriteLocked) {
      const blockedReport: RunPipelineReport = {
        ok: false,
        error_code: ERR_PROD_WRITE_FORBIDDEN,
        error_message:
          prodLockReason ?? `${ERR_PROD_WRITE_FORBIDDEN}: Local write to prod is forbidden.`,
        output: {},
        steps: {},
        traces: [],
        guardrail_results: [],
        handoff_candidates: [],
      };
      setReport(blockedReport);
      return blockedReport;
    }

    setRunning(true);
    setSidecarError(null);
    try {
      const effectiveOverrides: LocalOverrides = opts.simulateWriteTimeout
        ? {
            ...overrides,
            step_overrides: {
              ...(overrides.step_overrides ?? {}),
              save_endpoint: {
                ...(overrides.step_overrides?.save_endpoint ?? {}),
                simulate_timeout: true,
              },
            },
          }
        : overrides;

      if (opts.simulateWriteTimeout && onChangeOverrides) {
        onChangeOverrides(effectiveOverrides);
      }

      const res = await bridge.runPipeline({
        packDir,
        capabilityId,
        input: opts.input,
        connectorEnv: effectiveConnectorEnv,
        isMutation: opts.save,
        save: opts.save,
        allowProdReadonly: effectiveConnectorEnv === 'prod' ? allowProdReadonly : false,
        overrideFile: `${packDir}/.fde-local.json`,
        perms: effectiveOverrides.simulated_permissions,
        overrideUrl: saveOverrideUrl ?? anyBlockedOverrideUrl?.url,
        prodDomainBlocklist: prodBlocklist,
      });
      setReport(res);
      return res;
    } catch (err) {
      if (err instanceof FdeSidecarUnavailableError) {
        setSidecarError(err.message);
      } else {
        setSidecarError(err instanceof Error ? err.message : String(err));
      }
      return null;
    } finally {
      setRunning(false);
    }
  };

  const handleRunPreset = async (preset: SimulationFixtureCase) => {
    updateInput(preset.input);
    const res = await executeRun({
      input: preset.input,
      save: preset.save,
      simulateWriteTimeout: preset.simulateWriteTimeout,
    });
    if (res && preset.id === 'refund_600_finance_approval') {
      // Keep approval context visible right away
      setActiveHandoffBanner(null);
    }
  };

  const handleSelectNextNode = (node: SuggestedNextNode) => {
    const mapped = node.mappedParams ?? {};
    const mergedInput = { ...inputState, ...mapped };
    updateInput(mergedInput);
    setActiveHandoffBanner({
      target: node.capabilityId,
      title: node.title,
      params: mapped,
    });
    onHandoffNavigate?.(node);
  };

  const handleSaveCurrentFixture = async () => {
    const amountSuffix =
      inputState.refund_amount !== undefined ? `_amt_${String(inputState.refund_amount)}` : '';
    const newFixture: SimulationFixtureCase = {
      id: `fixture_${Date.now()}${amountSuffix}`,
      name: `${capabilityId} (${
        inputState.refund_amount !== undefined ? `¥${String(inputState.refund_amount)}` : 'custom'
      })`,
      capabilityId,
      input: structuredClone(inputState),
      save: Boolean(capability?.save_endpoint),
      expectOk: report ? report.ok : true,
      expectErrorCode: report?.error_code,
      expectManualReviewLock: Boolean(report?.manual_review_lock?.locked),
      expectGuardrailFailed: Boolean(report?.guardrail_results.some((g) => !g.passed)),
    };
    const nextFixtures = [...fixtures, newFixture];
    setFixtures(nextFixtures);

    const fixturePath = `fixtures/${capabilityId}.json`;
    try {
      await bridge.writeLocalGitPack(packDir, {
        [fixturePath]: JSON.stringify(
          { capability_id: capabilityId, cases: nextFixtures },
          null,
          2,
        ),
      });
      setFixtureSaveStatus(`Saved ${nextFixtures.length} case(s) to ${fixturePath}.`);
    } catch {
      setFixtureSaveStatus(
        `Saved ${nextFixtures.length} case(s) in suite (${fixturePath} will flush on Git export).`,
      );
    }
  };

  const handleRunAllRegression = async () => {
    if (!capability) return;
    setRunningRegression(true);
    setSidecarError(null);
    const results: SimulationFixtureRunResult[] = [];
    for (const fx of fixtures) {
      const res = await executeRun({
        input: fx.input,
        save: fx.save,
        simulateWriteTimeout: fx.simulateWriteTimeout,
      });
      if (!res) {
        results.push({
          fixtureId: fx.id,
          name: fx.name,
          passed: false,
          ok: false,
          message: 'Sidecar invocation failed',
        });
        continue;
      }
      const guardrailFailed = res.guardrail_results.some((g) => !g.passed);
      const locked = Boolean(res.manual_review_lock?.locked);
      const checks: boolean[] = [];
      if (fx.expectOk !== undefined) checks.push(res.ok === fx.expectOk);
      if (fx.expectErrorCode !== undefined) checks.push(res.error_code === fx.expectErrorCode);
      if (fx.expectManualReviewLock !== undefined) checks.push(locked === fx.expectManualReviewLock);
      if (fx.expectGuardrailFailed !== undefined) {
        checks.push(guardrailFailed === fx.expectGuardrailFailed);
      }
      const passed = checks.every(Boolean);
      results.push({
        fixtureId: fx.id,
        name: fx.name,
        passed,
        ok: res.ok,
        errorCode: res.error_code,
        manualReviewLocked: locked,
        message: passed
          ? 'All assertions passed'
          : `Assertion mismatch (ok=${String(res.ok)}, error=${res.error_code ?? 'none'}, lock=${String(locked)})`,
      });
    }
    const passedCount = results.filter((r) => r.passed).length;
    const summary: SimulationRegressionSummary = {
      capabilityId,
      ranAt: new Date().toISOString(),
      total: results.length,
      passed: passedCount,
      failed: results.length - passedCount,
      results,
    };
    setRegressionSummary(summary);
    onSimulationSummaryChange?.(summary);
    setRunningRegression(false);
  };

  if (!capability) {
    return (
      <section className="card" data-testid="simulator-missing-capability">
        <h3>Local Override Simulator</h3>
        <p className="small muted">Select a capability from the left Asset Tree to simulate.</p>
      </section>
    );
  }

  const approvalRoute = resolveApprovalRoute(capability, inputState, report);
  const suggestedNextNodes = handoffCandidatesToSuggestedNodes(report?.handoff_candidates ?? []);

  const baseSnapshot: DataModel = {
    refundable_balance: Number(report?.output?.refundable_balance ?? 800),
    order_id: inputState.order_id ?? 'ORD-20261227-001',
    draft: {
      order_id: inputState.order_id ?? 'ORD-20261227-001',
      refund_amount: 0,
      reason: '',
    },
  };

  const draftState: DataModel = {
    refundable_balance: Number(report?.output?.refundable_balance ?? 800),
    order_id: inputState.order_id ?? 'ORD-20261227-001',
    sku_id: report?.output?.sku_id ?? inputState.sku_id ?? 'SKU-1001',
    wms_reserved_qty: report?.output?.wms_reserved_qty ?? 3,
    draft: { ...inputState },
    approval: {
      route: approvalRoute,
      requiresApproval: approvalRoute === 'finance_approver',
      approverConfirmed: Boolean(overrides.simulate_approver_confirm),
      status:
        approvalRoute === 'finance_approver'
          ? overrides.simulate_approver_confirm
            ? 'approved'
            : 'pending_approval'
          : 'auto_approved',
    },
    suggested_next_nodes: suggestedNextNodes,
    ...(report?.output ?? {}),
  };

  const uiGuardrails: UiGuardrailResult[] = (report?.guardrail_results ?? []).map((g) => ({
    ruleId: g.rule_id,
    name: g.rule_id,
    passed: g.passed,
    severity: g.passed ? 'warning' : 'hard_block',
    message: g.source_doc_ref ? `${g.message} [${g.source_doc_ref}]` : g.message,
    celExpr: g.expr,
    sourceDocRef: g.source_doc_ref,
  }));

  const isApprovalReadOnly = tier === 'APPROVAL_READONLY';
  const surfaceTemplate = buildUiSurfaceTemplate(pack, capability, surface, isApprovalReadOnly);

  // Build L0 plain-text degradation payload & measure ≤16KB budget
  const resolvedDeepLink = (capability.deep_link_url || `https://hub.internal/workspaces/${capabilityId}`)
    .replace('${input.order_id}', String(inputState.order_id ?? 'ORD-1001'));
  const l0PayloadText = useMemo(() => {
    const statusLine = report?.manual_review_lock?.locked
      ? `STATUS: MANUAL_REVIEW_REQUIRED (retry_count=${report.manual_review_lock.retry_count}, key=${report.manual_review_lock.business_object_key ?? 'n/a'})`
      : report
        ? report.ok
          ? `STATUS: OK (approval_route=${approvalRoute})`
          : `STATUS: BLOCKED [${report.error_code ?? 'ERROR'}] ${report.error_message ?? ''}`
        : 'STATUS: READY (run simulation to populate L0 response)';
    const guardrailLines = (report?.guardrail_results ?? []).map(
      (g) => `- [${g.passed ? 'PASS' : 'BLOCKED'}] ${g.rule_id}: ${g.message} (${g.source_doc_ref ?? 'no-ref'})`,
    );
    const handoffLines = suggestedNextNodes.map(
      (n) => `- Next: ${n.title} (${n.capabilityId}) params=${JSON.stringify(n.mappedParams ?? {})}`,
    );
    return [
      `[L0 MCP Text Degradation] ${capability.name || capabilityId}`,
      statusLine,
      `Order: ${String(inputState.order_id ?? 'n/a')} | Refund Amount: ¥${String(inputState.refund_amount ?? 0)}`,
      ...(guardrailLines.length > 0 ? ['Guardrails:', ...guardrailLines] : []),
      ...(handoffLines.length > 0 ? ['Suggested Next Nodes:', ...handoffLines] : []),
      `One-Time Confirmation Link: ${resolvedDeepLink}?token=otk_sim_2026`,
    ].join('\n');
  }, [report, approvalRoute, capability.name, capabilityId, inputState, suggestedNextNodes, resolvedDeepLink]);

  const l0Bytes = byteLengthUtf8(l0PayloadText);
  const l0Pct = Math.min(100, Math.round((l0Bytes / L0_PAYLOAD_BUDGET_BYTES) * 100));
  const l0OverBudget = l0Bytes > L0_PAYLOAD_BUDGET_BYTES;

  const quickPresets = useMemo(
    () => defaultFixturesForCapability(capabilityId),
    [capabilityId],
  );

  return (
    <div className="simulator-layout" data-testid="multi-tier-simulator">
      {/* Top Action & Lock Banner Bar */}
      <div className="card" style={{ gridColumn: '1 / -1' }}>
        <div className="card-header-row" style={{ marginBottom: 8 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 16 }}>
              Local Override Simulator — <code className="mono">{capabilityId}</code>
            </h2>
            <div className="small muted">
              Left: Real <code className="mono">@fde-studio/ui</code> multi-tier preview (L3 / L2 /
              Approval Read-Only / L0) · Right: X-Ray Step Inspector
            </div>
          </div>
          <div className="button-strip">
            <span
              className={`env-lock-badge env-${effectiveConnectorEnv}`}
              data-testid="simulator-env-badge"
            >
              WRITE ENV: {effectiveConnectorEnv.toUpperCase()}
              {isProdWriteLocked ? ' · WRITE LOCKED' : ''}
            </span>
            {onOpenLocalOverrides && (
              <button
                type="button"
                className="btn-secondary btn-sm"
                data-testid="simulator-open-overrides-btn"
                onClick={onOpenLocalOverrides}
              >
                Edit .fde-local.json Overrides
              </button>
            )}
          </div>
        </div>

        {/* Physical Prod Write Lock Banner (Review Focus #2) */}
        {isProdWriteLocked ? (
          <div
            className="prod-block-banner"
            role="alert"
            data-testid="prod-mutation-lock-banner"
          >
            <strong>LOCAL PROD WRITE LOCKED ({ERR_PROD_WRITE_FORBIDDEN})</strong>
            <p>{prodLockReason}</p>
            {effectiveConnectorEnv === 'prod' && (
              <label className="checkbox-row top-gap" style={{ color: '#fde68a' }}>
                <input
                  type="checkbox"
                  checked={allowProdReadonly}
                  onChange={(e) => setAllowProdReadonly(e.target.checked)}
                />
                <span>
                  Confirm explicit <code className="mono">--allow-prod-readonly</code> for read-only
                  queries only (writes remain physically disabled)
                </span>
              </label>
            )}
          </div>
        ) : (
          <div className="env-safe-banner">
            Local write simulation unlocked for <code className="mono">{effectiveConnectorEnv}</code>{' '}
            connector <code className="mono">{saveConnId ?? 'none'}</code>
            {saveOverrideUrl ? ` (overridden → ${saveOverrideUrl})` : ''}.
          </div>
        )}

        {/* Quick Scenario Presets + Manual Run Controls */}
        <div className="button-strip top-gap" data-testid="simulator-scenario-presets">
          <span className="small muted">Quick Scenarios:</span>
          {quickPresets.map((preset) => (
            <button
              key={preset.id}
              type="button"
              className="btn-secondary btn-sm"
              data-testid={`preset-btn-${preset.id}`}
              disabled={running || (preset.save && isProdWriteLocked)}
              onClick={() => void handleRunPreset(preset)}
            >
              {preset.name}
            </button>
          ))}
        </div>

        <div className="form-grid-3 top-gap">
          <label>
            <span>Order ID / Target Entity</span>
            <input
              type="text"
              aria-label="Simulation order_id"
              value={String(inputState.order_id ?? '')}
              onChange={(e) => updateInput({ ...inputState, order_id: e.target.value })}
            />
          </label>
          <label>
            <span>Refund Amount (¥)</span>
            <input
              type="number"
              aria-label="Simulation refund_amount"
              data-testid="simulator-refund-amount-input"
              value={Number(inputState.refund_amount ?? 0)}
              onChange={(e) =>
                updateInput({ ...inputState, refund_amount: Number(e.target.value) })
              }
            />
          </label>
          <div className="button-strip align-bottom">
            <button
              type="button"
              className="btn-secondary"
              data-testid="simulate-query-btn"
              disabled={
                running ||
                Boolean(inputJsonError) ||
                (effectiveConnectorEnv === 'prod' && !allowProdReadonly)
              }
              onClick={() => void executeRun({ input: inputState, save: false })}
            >
              Run Query (--trace)
            </button>
            <button
              type="button"
              className="btn-primary"
              data-testid="simulate-mutation-btn"
              disabled={isProdWriteLocked || running || Boolean(inputJsonError)}
              onClick={() => void executeRun({ input: inputState, save: true })}
            >
              Submit Write (--save)
            </button>
          </div>
        </div>

        <details className="top-gap">
          <summary className="small muted" style={{ cursor: 'pointer' }}>
            Raw Input Payload JSON
          </summary>
          <textarea
            rows={3}
            className="mono top-gap"
            aria-label="Simulation input JSON"
            value={inputJsonText}
            onChange={(e) => handleJsonChange(e.target.value)}
          />
          {inputJsonError && <div className="inline-error">{inputJsonError}</div>}
        </details>
      </div>

      {/* LEFT PANE: Real Multi-Tier Surface Preview */}
      <section className="card" data-testid="simulator-left-pane">
        <div className="card-header-row">
          <div role="tablist" aria-label="Multi-tier preview switcher" className="button-strip">
            {(
              [
                { id: 'L3', label: 'L3 Desktop (420px)' },
                { id: 'L2', label: 'L2 WeCom + 375px H5' },
                { id: 'APPROVAL_READONLY', label: 'Approval Read-Only' },
                { id: 'L0', label: 'L0 Plain Text (<=16KB)' },
              ] as Array<{ id: SimulatorViewTier; label: string }>
            ).map((t) => (
              <button
                key={t.id}
                type="button"
                role="tab"
                aria-selected={tier === t.id}
                data-testid={`tier-tab-${t.id}`}
                className={tier === t.id ? 'btn-sm' : 'btn-secondary btn-sm'}
                onClick={() => setTier(t.id)}
              >
                {t.label}
              </button>
            ))}
          </div>

          <div className="button-strip">
            <label className="checkbox-row small">
              <input
                type="checkbox"
                data-testid="toggle-empty-state"
                checked={simulateEmptyState}
                onChange={(e) => setSimulateEmptyState(e.target.checked)}
              />
              <span>Empty State</span>
            </label>
            <label className="checkbox-row small">
              <input
                type="checkbox"
                data-testid="toggle-widget-crash"
                checked={simulateWidgetCrash}
                onChange={(e) => setSimulateWidgetCrash(e.target.checked)}
              />
              <span>Widget Crash Fallback</span>
            </label>
          </div>
        </div>

        {/* Approval routing status chip */}
        <div className="inline-header" data-testid="approval-route-indicator">
          <span className="small muted">
            Approval Route:{' '}
            <strong className="mono" style={{ color: approvalRoute === 'finance_approver' ? '#fcd34d' : '#6ee7b7' }}>
              {approvalRoute}
            </strong>
          </span>
          {approvalRoute === 'finance_approver' && (
            <button
              type="button"
              className="btn-secondary btn-sm"
              data-testid="jump-approval-readonly-btn"
              onClick={() => setTier('APPROVAL_READONLY')}
            >
              Inspect Approval Read-Only Snapshot →
            </button>
          )}
        </div>

        {/* Active Handoff Jump Banner */}
        {activeHandoffBanner && (
          <div className="notice-ok" role="status" data-testid="handoff-jump-banner">
            <strong>Handoff Jumped →</strong>{' '}
            <code className="mono">{activeHandoffBanner.target}</code> ({activeHandoffBanner.title}) ·
            Pre-filled params:{' '}
            <code className="mono">{JSON.stringify(activeHandoffBanner.params)}</code>
          </div>
        )}

        {/* Fallback Toggles Preview */}
        {simulateEmptyState ? (
          <div className="tier-preview-box top-gap" data-testid="empty-state-fallback-preview">
            <EmptyState
              title="No matching business records"
              description="Simulated empty query result to verify graceful L3/L2 degradation."
            />
          </div>
        ) : simulateWidgetCrash ? (
          <div className="tier-preview-box top-gap" data-testid="widget-crash-fallback-preview">
            <div className="notice-warn">
              Testing <code className="mono">CustomWidgetSlot</code> ErrorBoundary degradation to{' '}
              <code className="mono">DiffViewer</code> + <code className="mono">JsonFallbackView</code>:
            </div>
            <CustomWidgetSlot
              widgetId="sim_crash_widget"
              packId={pack.manifest.id}
              expectedIntegrity="sha256-simcrashwidget00000000000000000000000000000="
              WidgetComponent={CrashingDemoWidget}
              baseSnapshot={baseSnapshot}
              draftState={draftState}
              sdk={{
                workspaceId: 'sim-ws-01',
                namespace: pack.manifest.namespace,
                readOnly: isApprovalReadOnly,
                getSnapshot: () => ({ version: 1, baseSnapshot, draftState }),
                dispatchAtomicAction: async () => undefined,
                subscribe: () => () => undefined,
              }}
            />
          </div>
        ) : (
          <>
            {/* L3 Desktop Sidebar (420px + Handoff NextNodesBanner) */}
            {tier === 'L3' && (
              <div
                className="tier-preview-box simulator-frame-l3 top-gap"
                style={{ maxWidth: 420 }}
                data-testid="l3-preview"
              >
                <div className="inline-header">
                  <strong className="small">L3 Desktop Sidebar (420px)</strong>
                  <span className="pill pill-ok">Interactive</span>
                </div>
                <A2UISurfaceRenderer
                  surface={surfaceTemplate}
                  baseSnapshot={baseSnapshot}
                  draftState={draftState}
                  workspaceId="sim-ws-l3"
                  ownerId="fde-local"
                  readOnly={false}
                  guardrails={uiGuardrails}
                  onSelectNextNode={handleSelectNextNode}
                  onDispatchAction={(action) => {
                    if (action.type === 'commit' || action.type === 'submit') {
                      void executeRun({ input: inputState, save: true });
                    } else if (action.payload && typeof action.payload === 'object') {
                      updateInput({ ...inputState, ...action.payload });
                    }
                  }}
                />
                {suggestedNextNodes.length > 0 && (
                  <div className="top-gap" data-testid="l3-handoff-banner">
                    <NextNodesBanner
                      title="Post-Commit Handoff (Click to Pre-fill Next Node)"
                      nodes={suggestedNextNodes}
                      onSelectNode={handleSelectNextNode}
                    />
                  </div>
                )}
              </div>
            )}

            {/* L2 WeCom Card + 375px Mobile H5 */}
            {tier === 'L2' && (
              <div className="tier-preview-box top-gap" data-testid="l2-preview">
                <div className="sub-card" style={{ marginBottom: 12 }} data-testid="wecom-card-preview">
                  <div className="inline-header">
                    <strong>WeCom Interactive Card (L2)</strong>
                    <span className="pill pill-info">{approvalRoute}</span>
                  </div>
                  <div className="small">
                    <strong>{capability.name || capabilityId}</strong> · Order{' '}
                    <code className="mono">{String(inputState.order_id ?? 'n/a')}</code> · Amount ¥
                    {String(inputState.refund_amount ?? 0)}
                  </div>
                  <div className="small muted top-gap">
                    Deep Link: <code className="mono">{resolvedDeepLink}</code>
                  </div>
                </div>
                <div
                  className="simulator-frame-mobile"
                  style={{ maxWidth: 375 }}
                  data-testid="mobile-h5-375-frame"
                >
                  <div className="inline-header">
                    <strong className="small">375px Mobile H5 Preview</strong>
                    <span className="pill pill-info">375px</span>
                  </div>
                  <A2UISurfaceRenderer
                    surface={surfaceTemplate}
                    baseSnapshot={baseSnapshot}
                    draftState={draftState}
                    workspaceId="sim-ws-l2"
                    ownerId="fde-local"
                    readOnly={false}
                    guardrails={uiGuardrails}
                    onSelectNextNode={handleSelectNextNode}
                  />
                </div>
              </div>
            )}

            {/* Approval Read-Only Frozen Snapshot */}
            {tier === 'APPROVAL_READONLY' && (
              <div
                className="tier-preview-box top-gap"
                data-testid="approval-readonly-preview"
              >
                <div className="notice-warn">
                  <strong>Approval Read-Only Frozen Snapshot (readOnly=true)</strong> — Approver
                  route: <code className="mono">{approvalRoute}</code> · Approver confirm flag:{' '}
                  <code className="mono">{String(Boolean(overrides.simulate_approver_confirm))}</code>
                </div>
                <A2UISurfaceRenderer
                  surface={surfaceTemplate}
                  baseSnapshot={baseSnapshot}
                  draftState={draftState}
                  workspaceId="sim-ws-approval"
                  ownerId="finance-approver"
                  readOnly={true}
                  guardrails={uiGuardrails}
                  onSelectNextNode={handleSelectNextNode}
                />
              </div>
            )}

            {/* L0 Plain Text Degradation (<=16KB Payload Budget Gauge) */}
            {tier === 'L0' && (
              <div className="tier-preview-box top-gap" data-testid="l0-preview">
                <div className="inline-header">
                  <strong>L0 Plain Text Degradation (MCP Text-Only)</strong>
                  <span
                    className={`pill ${l0OverBudget ? 'pill-danger' : 'pill-ok'} mono`}
                    data-testid="l0-payload-budget-badge"
                  >
                    {l0Bytes} / {L0_PAYLOAD_BUDGET_BYTES} B ({l0Pct}%)
                  </span>
                </div>
                <div className="payload-gauge-track" aria-label="L0 payload budget gauge">
                  <div
                    className={`payload-gauge-fill ${l0OverBudget ? 'over' : ''}`}
                    style={{ width: `${l0Pct}%` }}
                  />
                </div>
                <pre className="mono preview-code" data-testid="l0-text-payload">
                  {l0PayloadText}
                </pre>
              </div>
            )}
          </>
        )}

        {/* Fixture Regression Suite */}
        <div className="sub-card top-gap" data-testid="fixture-regression-suite">
          <div className="inline-header">
            <div>
              <strong>Fixture Regression Suite</strong>{' '}
              <code className="mono small muted">fixtures/{capabilityId}.json</code>
            </div>
            <div className="button-strip">
              <button
                type="button"
                className="btn-secondary btn-sm"
                data-testid="save-fixture-btn"
                onClick={() => void handleSaveCurrentFixture()}
              >
                + Save Scenario to Fixture
              </button>
              <button
                type="button"
                className="btn-primary btn-sm"
                data-testid="run-all-fixtures-btn"
                disabled={runningRegression || running || isProdWriteLocked}
                onClick={() => void handleRunAllRegression()}
              >
                {runningRegression ? 'Running Suite...' : `Run All Regression Cases (${fixtures.length})`}
              </button>
            </div>
          </div>

          {fixtureSaveStatus && (
            <div className="small muted" style={{ marginBottom: 6 }} data-testid="fixture-save-status">
              {fixtureSaveStatus}
            </div>
          )}

          {regressionSummary && (
            <div
              className={regressionSummary.failed === 0 ? 'notice-ok' : 'notice-danger'}
              data-testid="regression-summary-card"
            >
              <strong>
                Regression Summary: {regressionSummary.passed}/{regressionSummary.total} passed
              </strong>
              <ul className="issue-list">
                {regressionSummary.results.map((r) => (
                  <li key={r.fixtureId}>
                    <strong>[{r.passed ? 'PASS' : 'FAIL'}]</strong> {r.name} — {r.message}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      </section>

      {/* RIGHT PANE: X-Ray Step Inspector */}
      <StepInspectorPanel
        report={report}
        capability={capability}
        knowledgeDocs={pack.knowledge_docs}
        running={running}
        sidecarError={sidecarError}
      />
    </div>
  );
};
