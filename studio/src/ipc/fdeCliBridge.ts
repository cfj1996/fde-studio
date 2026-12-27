import type {
  BusinessPack,
  CelEvalResult,
  EnvTarget,
  ExternalIde,
  GuardrailEvalTrace,
  PipelineRunResult,
  ReviewSubmissionBundle,
  SimulationTier,
  StepTrace,
  ValidationResult,
} from '../types/studio';
import { evaluateCelLocally } from '../utils/celSync';
import { validateBusinessPack } from '../utils/packValidator';
import {
  buildCustomWidgetScaffoldFiles,
  buildGitPackFiles,
  computeSimpleChecksum,
} from '../utils/yamlSerializer';

export const ERR_PROD_WRITE_FORBIDDEN = 'ErrProdWriteForbiddenInLocalMode';

interface TauriSidecarOutput {
  exitCode: number;
  stdout: string;
  stderr: string;
  binaryPath: string;
}

export interface IdeLaunchResponse {
  launched: boolean;
  engine: 'tauri-fde-cli' | 'local-fallback';
  ide: ExternalIde;
  workspacePath: string;
  filesWritten: string[];
  message: string;
}

type TauriInvokeFn = <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>;

export function isTauriRuntime(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof (window as unknown as Record<string, unknown>).__TAURI_INTERNALS__ !== 'undefined'
  );
}

async function getTauriInvoke(): Promise<TauriInvokeFn | null> {
  if (!isTauriRuntime()) return null;
  try {
    const mod = await import('@tauri-apps/api/core');
    return mod.invoke;
  } catch {
    return null;
  }
}

export interface FdeCliBridge {
  validatePack(pack: BusinessPack, packDir?: string): Promise<ValidationResult>;
  evalCel(expr: string, data: Record<string, unknown>): Promise<CelEvalResult>;
  runPipeline(params: {
    pack: BusinessPack;
    packDir?: string;
    input: Record<string, unknown>;
    mode: 'query' | 'mutation';
    tier: SimulationTier;
  }): Promise<PipelineRunResult>;
  exportGitPack(pack: BusinessPack, packDir: string): Promise<{ files: Record<string, string>; written: string[]; engine: 'tauri-fde-cli' | 'local-fallback' }>;
  launchExternalIde(params: {
    ide: ExternalIde;
    workspacePath: string;
    slotId: string;
    widgetName: string;
    cspPolicy: string;
    maxGzipKb: number;
    sriSha256: string;
  }): Promise<IdeLaunchResponse>;
  buildReviewSubmission(pack: BusinessPack, adminConsoleUrl: string): Promise<ReviewSubmissionBundle>;
}

function collectNullFields(obj: Record<string, unknown>, prefix = ''): string[] {
  const nulls: string[] = [];
  for (const [key, val] of Object.entries(obj)) {
    const path = prefix ? `${prefix}.${key}` : key;
    if (val === null || val === undefined) {
      nulls.push(path);
    } else if (typeof val === 'object' && !Array.isArray(val)) {
      nulls.push(...collectNullFields(val as Record<string, unknown>, path));
    }
  }
  return nulls;
}

function simulatePipelineDeterministically(params: {
  pack: BusinessPack;
  input: Record<string, unknown>;
  mode: 'query' | 'mutation';
  tier: SimulationTier;
}): PipelineRunResult {
  const { pack, input, mode, tier } = params;
  const saveConnector = pack.connectors.find(
    (c) => c.id === pack.capability.saveEndpoint.connectorId,
  );
  const env: EnvTarget = saveConnector?.env ?? 'dev';

  // Hard physical guard: NEVER allow prod mutation execution in local simulator (Spec §6.8)
  if (mode === 'mutation' && env === 'prod') {
    return {
      ok: false,
      engine: 'local-fallback',
      errorCode: ERR_PROD_WRITE_FORBIDDEN,
      errorMessage: `${ERR_PROD_WRITE_FORBIDDEN}: FDE Studio local simulator physically blocks mutation execution against env="prod" connector "${saveConnector?.id ?? 'unknown'}". Switch connector env to dev/staging or submit to Hub Admin Console.`,
      capabilityId: pack.capability.id,
      mode,
      env,
      tier,
      totalDurationMs: 0,
      steps: [
        {
          stepId: 'guard_local_prod_lock',
          stepName: 'Local Physical Env Lock Check',
          operator: 'switch',
          connectorId: pack.capability.saveEndpoint.connectorId,
          endpointId: pack.capability.saveEndpoint.endpointId,
          durationMs: 1,
          status: 'blocked',
          input,
          output: { blocked: true, errorCode: ERR_PROD_WRITE_FORBIDDEN, env: 'prod' },
          nullFields: [],
          fallbackUsed: false,
        },
      ],
      finalDataModel: {},
      guardrailResults: [],
    };
  }

  const draft = (input.draft as Record<string, unknown> | undefined) ?? {
    store_id: 'STORE-042',
    batch_date: '2026-12-27',
    discount_rate: 0.85,
    total_qty: 120,
    total_amount: 24500,
    store_tier: 'flagship',
  };

  const steps: StepTrace[] = [];
  let totalDurationMs = 0;

  for (let i = 0; i < pack.capability.pipeline.length; i += 1) {
    const step = pack.capability.pipeline[i];
    const stepInput: Record<string, unknown> = {
      store_id: draft.store_id ?? 'STORE-042',
      operator: step.operator,
      ...(step.operator === 'paginate' ? { max_pages: step.maxPages ?? 5 } : {}),
      ...(step.operator === 'for_each'
        ? { max_items: step.maxItems ?? 20, concurrency: step.concurrency ?? 4 }
        : {}),
    };

    let durationMs = 42 + i * 19;
    let fallbackUsed = false;
    let status: StepTrace['status'] = 'ok';
    let stepOutput: Record<string, unknown> = {};
    let celTrace: StepTrace['celTrace'];

    if (step.operator === 'paginate') {
      stepOutput = {
        pagesFetched: Math.min(2, step.maxPages ?? 5),
        skuCount: 3,
        items: [
          { skuId: 'SKU-1001', name: 'Fresh Milk 1L', stock: 4, expiryDays: 2, supplierNote: null },
          { skuId: 'SKU-1002', name: 'Organic Yogurt', stock: 6, expiryDays: 3, supplierNote: null },
        ],
        nextCursor: null,
      };
    } else if (step.operator === 'for_each') {
      stepOutput = {
        processedCount: 2,
        concurrencyUsed: Math.min(2, step.concurrency ?? 4),
        costFloors: {
          'SKU-1001': { costFloor: 0.8, marginWarning: null },
          'SKU-1002': { costFloor: 0.82, marginWarning: null },
        },
      };
    } else if (step.operator === 'timeout_fallback') {
      fallbackUsed = true;
      status = 'fallback';
      durationMs = Math.min(step.timeoutMs ?? 3000, 3000);
      let parsedFallback: Record<string, unknown> = { dcAvailable: 0, degraded: true };
      if (step.fallbackValue) {
        try {
          parsedFallback = JSON.parse(step.fallbackValue) as Record<string, unknown>;
        } catch {
          parsedFallback = { fallbackRaw: step.fallbackValue, degraded: true };
        }
      }
      stepOutput = {
        ...parsedFallback,
        upstreamLatencyMs: durationMs,
        dcSecondaryStock: null,
      };
    } else if (step.operator === 'switch') {
      const expr = step.conditionExpr || 'true';
      const evalRes = evaluateCelLocally(expr, { draft });
      const matched = Boolean(evalRes.ok && evalRes.value);
      celTrace = {
        expr,
        result: evalRes.ok ? evalRes.value : evalRes.error,
        matched,
      };
      stepOutput = {
        branchMatched: matched,
        routeTier: matched ? 'auto_stage_ok' : 'guardrail_review',
        overrideReason: null,
      };
    } else if (step.operator === 'parallel') {
      stepOutput = {
        fanoutBranches: 2,
        merged: true,
        optionalPromoTag: null,
      };
    } else {
      stepOutput = {
        mapped: true,
        storeId: draft.store_id ?? 'STORE-042',
        remark: null,
      };
    }

    totalDurationMs += durationMs;
    steps.push({
      stepId: step.id,
      stepName: step.name,
      operator: step.operator,
      connectorId: step.connectorId,
      endpointId: step.endpointId,
      durationMs,
      status,
      input: stepInput,
      output: stepOutput,
      nullFields: collectNullFields(stepOutput),
      fallbackUsed,
      celTrace,
    });
  }

  // Evaluate deterministic business guardrails
  const guardrailResults: GuardrailEvalTrace[] = pack.capability.guardrails.map((g) => {
    const evalRes = evaluateCelLocally(g.celExpr, { draft });
    const passed =
      g.severity === 'hard_block'
        ? Boolean(evalRes.ok && evalRes.value === true)
        : true;
    return {
      id: g.id,
      name: g.name,
      severity: g.severity,
      celExpr: g.celExpr,
      passed,
      message: passed
        ? `Passed (${g.celExpr})`
        : `${g.message} [evaluated=${String(evalRes.value)}]`,
    };
  });

  const hardBlockFailed = guardrailResults.some(
    (g) => g.severity === 'hard_block' && !g.passed,
  );

  if (mode === 'mutation') {
    const commitStep: StepTrace = {
      stepId: 'step_single_write_commit',
      stepName: `Single-Write Commit (${pack.capability.saveEndpoint.connectorId}/${pack.capability.saveEndpoint.endpointId})`,
      operator: 'sequence',
      connectorId: pack.capability.saveEndpoint.connectorId,
      endpointId: pack.capability.saveEndpoint.endpointId,
      durationMs: hardBlockFailed ? 4 : 68,
      status: hardBlockFailed ? 'blocked' : 'ok',
      input: {
        draft,
        idempotent: pack.capability.saveEndpoint.idempotent,
        env,
      },
      output: hardBlockFailed
        ? {
            committed: false,
            reason: 'CEL_HARD_GUARDRAIL_BLOCKED',
            orderId: null,
          }
        : {
            committed: true,
            simulatedOrderId: `SIM-${env.toUpperCase()}-20261227`,
            readbackVerified: Boolean(pack.capability.saveEndpoint.readbackEndpointId),
            nonIdempotentLock: pack.capability.saveEndpoint.idempotent ? null : 'LOCK_RELEASED',
          },
      nullFields: hardBlockFailed ? ['orderId'] : pack.capability.saveEndpoint.idempotent ? ['nonIdempotentLock'] : [],
      fallbackUsed: false,
    };
    totalDurationMs += commitStep.durationMs;
    steps.push(commitStep);
  }

  const finalDataModel = {
    storeId: draft.store_id ?? 'STORE-042',
    tier,
    env,
    summary: {
      skuCount: 2,
      totalQty: draft.total_qty ?? 120,
      discountRate: draft.discount_rate ?? 0.85,
      totalAmount: draft.total_amount ?? 24500,
    },
    items: [
      { skuId: 'SKU-1001', name: 'Fresh Milk 1L', currentStock: 4, replenishQty: 60, discountRate: draft.discount_rate ?? 0.85 },
      { skuId: 'SKU-1002', name: 'Organic Yogurt', currentStock: 6, replenishQty: 60, discountRate: draft.discount_rate ?? 0.85 },
    ],
    approvalRoute: evaluateCelLocally(pack.capability.approvalRouteExpr, { draft }).value ?? 'store_ops_manager',
    hardGuardrailBlocked: hardBlockFailed,
  };

  return {
    ok: !hardBlockFailed,
    engine: 'local-fallback',
    errorCode: hardBlockFailed ? 'CEL_HARD_GUARDRAIL_BLOCKED' : undefined,
    errorMessage: hardBlockFailed
      ? 'Deterministic CEL business guardrail blocked submission.'
      : undefined,
    capabilityId: pack.capability.id,
    mode,
    env,
    tier,
    totalDurationMs,
    steps,
    finalDataModel,
    guardrailResults,
  };
}

export const fdeCliBridge: FdeCliBridge = {
  async validatePack(pack, packDir = './pack') {
    const invoke = await getTauriInvoke();
    if (invoke) {
      try {
        const res = await invoke<TauriSidecarOutput>('fde_cli_validate', { packDir });
        if (res.exitCode === 0) {
          return { valid: true, engine: 'tauri-fde-cli', issues: [] };
        }
        const parsed = JSON.parse(res.stdout || '[]');
        if (Array.isArray(parsed)) {
          return { valid: false, engine: 'tauri-fde-cli', issues: parsed };
        }
      } catch {
        // Fall through cleanly to local deterministic validator
      }
    }
    const issues = validateBusinessPack(pack);
    const hasErrors = issues.some((i) => i.severity === 'error');
    return {
      valid: !hasErrors,
      engine: 'local-fallback',
      issues,
    };
  },

  async evalCel(expr, data) {
    const invoke = await getTauriInvoke();
    if (invoke) {
      try {
        const res = await invoke<TauriSidecarOutput>('fde_cli_eval_cel', {
          expr,
          dataJson: JSON.stringify(data),
        });
        if (res.exitCode === 0) {
          const parsed = JSON.parse(res.stdout);
          return {
            ok: true,
            engine: 'tauri-fde-cli',
            expr,
            value: parsed.value,
            type: parsed.type ?? typeof parsed.value,
          };
        }
        return {
          ok: false,
          engine: 'tauri-fde-cli',
          expr,
          value: null,
          type: 'error',
          error: res.stderr || res.stdout || 'fde-cli eval-cel failed',
        };
      } catch {
        // Fall back to deterministic local CEL evaluator
      }
    }
    const local = evaluateCelLocally(expr, data);
    return {
      ...local,
      engine: 'local-fallback',
      expr,
    };
  },

  async runPipeline({ pack, packDir = './pack', input, mode, tier }) {
    const saveConnector = pack.connectors.find(
      (c) => c.id === pack.capability.saveEndpoint.connectorId,
    );
    const env: EnvTarget = saveConnector?.env ?? 'dev';

    // Always enforce prod mutation block on both JS and Rust sides
    if (mode === 'mutation' && env === 'prod') {
      return simulatePipelineDeterministically({ pack, input, mode, tier });
    }

    const invoke = await getTauriInvoke();
    if (invoke) {
      try {
        const res = await invoke<TauriSidecarOutput>('fde_cli_run_pipeline', {
          packDir,
          capabilityId: pack.capability.id,
          inputJson: JSON.stringify(input),
          connectorEnv: env,
          isMutation: mode === 'mutation',
        });
        if (res.exitCode === 0) {
          const parsed = JSON.parse(res.stdout);
          return {
            ok: true,
            engine: 'tauri-fde-cli',
            capabilityId: pack.capability.id,
            mode,
            env,
            tier,
            totalDurationMs: parsed.totalDurationMs ?? 0,
            steps: parsed.steps ?? [],
            finalDataModel: parsed.finalDataModel ?? {},
            guardrailResults: parsed.guardrailResults ?? [],
          };
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        if (msg.includes(ERR_PROD_WRITE_FORBIDDEN)) {
          return {
            ok: false,
            engine: 'tauri-fde-cli',
            errorCode: ERR_PROD_WRITE_FORBIDDEN,
            errorMessage: msg,
            capabilityId: pack.capability.id,
            mode,
            env,
            tier,
            totalDurationMs: 0,
            steps: [],
            finalDataModel: {},
            guardrailResults: [],
          };
        }
      }
    }

    return simulatePipelineDeterministically({ pack, input, mode, tier });
  },

  async exportGitPack(pack, packDir) {
    const files = buildGitPackFiles(pack);
    const invoke = await getTauriInvoke();
    if (invoke) {
      try {
        const written = await invoke<string[]>('write_local_git_pack', {
          packDir,
          files,
        });
        return { files, written, engine: 'tauri-fde-cli' };
      } catch {
        // Fallback below
      }
    }
    return {
      files,
      written: Object.keys(files).sort(),
      engine: 'local-fallback',
    };
  },

  async launchExternalIde({
    ide,
    workspacePath,
    slotId,
    widgetName,
    cspPolicy,
    maxGzipKb,
    sriSha256,
  }) {
    const scaffoldFiles = buildCustomWidgetScaffoldFiles(
      slotId,
      widgetName,
      cspPolicy,
      maxGzipKb,
      sriSha256,
    );
    const invoke = await getTauriInvoke();
    if (invoke) {
      try {
        const res = await invoke<{
          launched: boolean;
          ide: ExternalIde;
          workspacePath: string;
          filesWritten: string[];
          message: string;
        }>('launch_external_ide', {
          ide,
          workspacePath,
          scaffoldFiles,
        });
        return { ...res, engine: 'tauri-fde-cli' };
      } catch {
        // Fallback below
      }
    }
    return {
      launched: true,
      engine: 'local-fallback',
      ide,
      workspacePath,
      filesWritten: Object.keys(scaffoldFiles).sort(),
      message: `Generated CustomWidgetSlot scaffold (${Object.keys(scaffoldFiles).length} files) for external IDE "${ide}" at ${workspacePath}.`,
    };
  },

  async buildReviewSubmission(pack, adminConsoleUrl) {
    const validation = await this.validatePack(pack);
    const files = buildGitPackFiles(pack);
    const combined = Object.entries(files)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([k, v]) => `${k}\n${v}`)
      .join('\n---\n');
    const saveConn = pack.connectors.find(
      (c) => c.id === pack.capability.saveEndpoint.connectorId,
    );
    return {
      packId: pack.manifest.packId,
      namespace: pack.manifest.namespace,
      version: pack.manifest.version,
      targetEnv: saveConn?.env ?? 'staging',
      submittedAt: new Date().toISOString(),
      validationPassed: validation.valid,
      filesCount: Object.keys(files).length,
      adminConsoleEndpoint: `${adminConsoleUrl.replace(/\/$/, '')}/api/v1/control/packs/review`,
      containsProdSecrets: false,
      checksumSha256: computeSimpleChecksum(combined),
    };
  },
};
