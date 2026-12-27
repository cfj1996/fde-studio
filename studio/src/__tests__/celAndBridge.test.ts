import { afterEach, describe, expect, it, vi } from 'vitest';
import { INITIAL_SAMPLE_PACK } from '../data/samplePack';
import { celToVisualConditions, evaluateCelLocally, visualConditionsToCel } from '../utils/celSync';
import { validateBusinessPack } from '../utils/packValidator';
import { ERR_PROD_WRITE_FORBIDDEN, fdeCliBridge, isTauriRuntime } from '../ipc/fdeCliBridge';

const invokeMock = vi.fn();
vi.mock('@tauri-apps/api/core', () => ({
  invoke: (...args: unknown[]) => invokeMock(...args),
}));

afterEach(() => {
  invokeMock.mockReset();
  delete (window as unknown as Record<string, unknown>).__TAURI_INTERNALS__;
});

describe('celSync bidirectional Visual <-> cel-go conversion', () => {
  it('round-trips visual condition blocks to cel-go and back losslessly', () => {
    const conditions = [
      { id: '1', field: 'draft.discount_rate', op: '>=' as const, value: '0.8', valueType: 'number' as const },
      { id: '2', field: 'draft.store_tier', op: '==' as const, value: 'flagship', valueType: 'string' as const },
    ];
    const cel = visualConditionsToCel(conditions, '&&');
    expect(cel).toBe('draft.discount_rate >= 0.8 && draft.store_tier == "flagship"');

    const parsed = celToVisualConditions(cel);
    expect(parsed.synced).toBe(true);
    expect(parsed.combinator).toBe('&&');
    expect(parsed.conditions).toHaveLength(2);
    expect(parsed.conditions[0]).toMatchObject({
      field: 'draft.discount_rate',
      op: '>=',
      value: '0.8',
      valueType: 'number',
    });
    expect(parsed.conditions[1]).toMatchObject({
      field: 'draft.store_tier',
      op: '==',
      value: 'flagship',
      valueType: 'string',
    });
  });

  it('gracefully reports non-visualizable mixed && / || expressions without crashing', () => {
    const parsed = celToVisualConditions('draft.a > 1 && draft.b < 2 || draft.c == 3');
    expect(parsed.synced).toBe(false);
    expect(parsed.reason).toContain('Mixed');
  });

  it('evaluates CEL expressions locally without eval()', () => {
    const res = evaluateCelLocally('draft.discount_rate >= 0.8 && draft.total_qty <= 500', {
      draft: { discount_rate: 0.85, total_qty: 120 },
    });
    expect(res.ok).toBe(true);
    expect(res.value).toBe(true);

    const failRes = evaluateCelLocally('draft.discount_rate >= 0.8 && draft.total_qty <= 500', {
      draft: { discount_rate: 0.6, total_qty: 120 },
    });
    expect(failRes.ok).toBe(true);
    expect(failRes.value).toBe(false);
  });
});

describe('validateBusinessPack static red lines', () => {
  it('passes on the default benchmark pack with 0 errors', () => {
    const issues = validateBusinessPack(INITIAL_SAMPLE_PACK);
    expect(issues.filter((i) => i.severity === 'error')).toHaveLength(0);
  });

  it('rejects for_each >50 items, concurrency >5, paginate >10, SSRF raw URL, and DAG cycles', () => {
    const broken = structuredClone(INITIAL_SAMPLE_PACK);
    broken.capability.id = 'wrong_ns.replenish';
    broken.capability.requiredPermissions = ['unscoped_perm'];
    broken.capability.pipeline[0].maxPages = 15;
    broken.capability.pipeline[1].maxItems = 80;
    broken.capability.pipeline[1].concurrency = 8;
    broken.capability.pipeline[1].rawUrlOverride = 'http://169.254.169.254/metadata';
    broken.capability.pipeline[0].dependsOn = [broken.capability.pipeline[1].id];
    broken.capability.surface.customWidgetSlot.maxGzipKb = 450;
    broken.capability.surface.customWidgetSlot.cspPolicy = "default-src '*'";

    const codes = validateBusinessPack(broken).map((i) => i.code);
    expect(codes).toContain('NAMESPACE_VIOLATION');
    expect(codes).toContain('PERMISSION_NAMESPACE_VIOLATION');
    expect(codes).toContain('PAGINATE_MAX_PAGES_EXCEEDED');
    expect(codes).toContain('FOR_EACH_MAX_ITEMS_EXCEEDED');
    expect(codes).toContain('FOR_EACH_CONCURRENCY_EXCEEDED');
    expect(codes).toContain('SSRF_RAW_URL_FORBIDDEN');
    expect(codes).toContain('PIPELINE_CYCLE_DETECTED');
    expect(codes).toContain('WIDGET_SIZE_BUDGET_EXCEEDED');
    expect(codes).toContain('WIDGET_CSP_NETWORK_FORBIDDEN');
  });

  it('forbids mutation endpoints inside query pipeline for_each or retry', () => {
    const broken = structuredClone(INITIAL_SAMPLE_PACK);
    broken.capability.pipeline[1].connectorId = 'wms-api';
    broken.capability.pipeline[1].endpointId = 'submit_replenish_order';
    broken.capability.pipeline[1].retryReadOnly = true;

    const codes = validateBusinessPack(broken).map((i) => i.code);
    expect(codes).toContain('MUTATION_IN_FOR_EACH_FORBIDDEN');
    expect(codes).toContain('MUTATION_IN_RETRY_FORBIDDEN');
    expect(codes).toContain('QUERY_PIPELINE_MUTATION_FORBIDDEN');
  });
});

describe('fdeCliBridge local simulator & prod mutation physical lock', () => {
  it('returns detailed StepTrace with duration, nullFields, fallbackUsed, and celTrace', async () => {
    const result = await fdeCliBridge.runPipeline({
      pack: INITIAL_SAMPLE_PACK,
      input: { draft: { discount_rate: 0.85, total_qty: 120, total_amount: 24500, store_tier: 'flagship' } },
      mode: 'query',
      tier: 'L3',
    });

    expect(result.ok).toBe(true);
    expect(result.engine).toBe('local-fallback');
    expect(result.steps).toHaveLength(4);

    const fallbackStep = result.steps.find((s) => s.operator === 'timeout_fallback');
    expect(fallbackStep?.fallbackUsed).toBe(true);
    expect(fallbackStep?.nullFields).toContain('dcSecondaryStock');
    expect(fallbackStep?.durationMs).toBeGreaterThan(0);

    const switchStep = result.steps.find((s) => s.operator === 'switch');
    expect(switchStep?.celTrace?.matched).toBe(true);
  });

  it('physically blocks mutation execution when save connector env is prod', async () => {
    const prodPack = structuredClone(INITIAL_SAMPLE_PACK);
    const wms = prodPack.connectors.find((c) => c.id === 'wms-api')!;
    wms.env = 'prod';

    const result = await fdeCliBridge.runPipeline({
      pack: prodPack,
      input: { draft: { discount_rate: 0.85, total_qty: 120 } },
      mode: 'mutation',
      tier: 'L3',
    });

    expect(result.ok).toBe(false);
    expect(result.errorCode).toBe(ERR_PROD_WRITE_FORBIDDEN);
    expect(result.errorMessage).toContain(ERR_PROD_WRITE_FORBIDDEN);
  });

  it('exports Git-friendly YAML pack files and review bundle with zero prod secrets', async () => {
    const exported = await fdeCliBridge.exportGitPack(INITIAL_SAMPLE_PACK, './packs/store-replenish');
    expect(exported.written).toContain('pack.yaml');
    expect(exported.written).toContain('connectors/wms-api.yaml');
    expect(exported.written).toContain('capabilities/store.replenish_markdown.yaml');

    const bundle = await fdeCliBridge.buildReviewSubmission(
      INITIAL_SAMPLE_PACK,
      'https://hub-admin.internal.corp',
    );
    expect(bundle.validationPassed).toBe(true);
    expect(bundle.containsProdSecrets).toBe(false);
    expect(bundle.checksumSha256).toMatch(/^sha256-/);
  });

  it('dispatches to Tauri IPC commands when running inside Tauri and still blocks prod mutations before IPC', async () => {
    (window as unknown as Record<string, unknown>).__TAURI_INTERNALS__ = {};
    expect(isTauriRuntime()).toBe(true);

    invokeMock.mockResolvedValueOnce({
      exitCode: 0,
      stdout: '',
      stderr: '',
      binaryPath: 'fde-cli',
    });
    const valRes = await fdeCliBridge.validatePack(INITIAL_SAMPLE_PACK, './packs/store');
    expect(valRes.valid).toBe(true);
    expect(valRes.engine).toBe('tauri-fde-cli');
    expect(invokeMock).toHaveBeenCalledWith('fde_cli_validate', { packDir: './packs/store' });

    invokeMock.mockResolvedValueOnce({
      exitCode: 0,
      stdout: JSON.stringify({ value: true, type: 'bool' }),
      stderr: '',
      binaryPath: 'fde-cli',
    });
    const celRes = await fdeCliBridge.evalCel('draft.discount_rate >= 0.8', {
      draft: { discount_rate: 0.85 },
    });
    expect(celRes.ok).toBe(true);
    expect(celRes.engine).toBe('tauri-fde-cli');
    expect(invokeMock).toHaveBeenCalledWith('fde_cli_eval_cel', {
      expr: 'draft.discount_rate >= 0.8',
      dataJson: JSON.stringify({ draft: { discount_rate: 0.85 } }),
    });

    // Even inside Tauri runtime, prod mutation must be blocked BEFORE calling invoke
    invokeMock.mockReset();
    const prodPack = structuredClone(INITIAL_SAMPLE_PACK);
    prodPack.connectors.find((c) => c.id === 'wms-api')!.env = 'prod';
    const prodRes = await fdeCliBridge.runPipeline({
      pack: prodPack,
      input: { draft: { discount_rate: 0.85 } },
      mode: 'mutation',
      tier: 'L3',
    });
    expect(prodRes.ok).toBe(false);
    expect(prodRes.errorCode).toBe(ERR_PROD_WRITE_FORBIDDEN);
    expect(invokeMock).not.toHaveBeenCalled();
  });
});
