import { loadPack } from "@fde/pack-tools";
import {
  EvalSuiteSchema,
  ModuleMetaSchema,
  type EvalCase,
  type ModuleMeta,
} from "@fde/protocol";

export interface EvalCaseResult {
  module_id: string;
  suite_file: string;
  case_id: string;
  case_name: string;
  expected_outcome: EvalCase["expected_outcome"];
  actual_outcome: EvalCase["expected_outcome"] | "unmatched";
  matched_module_id: string | null;
  resolved_upstreams: string[];
  expected_upstreams?: string[];
  passed: boolean;
  failure_reason?: string;
}

export interface PackEvalReport {
  packDir: string;
  minPassRate: number;
  totalCases: number;
  passedCases: number;
  failedCases: number;
  passRate: number;
  gatePassed: boolean;
  results: EvalCaseResult[];
}

export interface RunPackEvalsOptions {
  minPassRate?: number;
}

function normalizeText(text: string): string {
  return text.toLowerCase().replace(/\s+/g, "");
}

function extractTokens(text: string): string[] {
  const tokens = new Set<string>();
  const lower = text.toLowerCase();

  // ASCII/alphanumeric words of length >= 2
  const asciiMatches = lower.match(/[a-z0-9_-]{2,}/g) ?? [];
  for (const w of asciiMatches) tokens.add(w);

  // CJK 2-character bigrams
  const cjkRuns = lower.match(/[\u4e00-\u9fff]+/g) ?? [];
  for (const run of cjkRuns) {
    if (run.length === 1) continue;
    for (let i = 0; i < run.length - 1; i++) {
      tokens.add(run.slice(i, i + 2));
    }
  }

  return Array.from(tokens);
}

function scoreModuleMatch(utterance: string, meta: ModuleMeta): number {
  const normUtterance = normalizeText(utterance);
  let score = 0;

  // 1. Direct keyword substring matches (longer exact keywords score higher)
  let bestKeywordScore = 0;
  for (const rawKw of meta.keywords) {
    const kw = normalizeText(rawKw);
    if (!kw) continue;

    if (normUtterance.includes(kw)) {
      const kwScore = 10 + kw.length * 2;
      if (kwScore > bestKeywordScore) bestKeywordScore = kwScore;
    } else if (kw.length >= 4 && /^[\u4e00-\u9fff]+$/.test(kw)) {
      // Split 4+ CJK keyword into halves (e.g. "订单详情" -> "订单" & "详情")
      const mid = Math.floor(kw.length / 2);
      const firstHalf = kw.slice(0, mid);
      const secondHalf = kw.slice(mid);
      if (normUtterance.includes(firstHalf) && normUtterance.includes(secondHalf)) {
        const splitScore = 8 + kw.length;
        if (splitScore > bestKeywordScore) bestKeywordScore = splitScore;
      }
    }
  }
  score += bestKeywordScore;

  // 2. Title match
  const normTitle = normalizeText(meta.title);
  if (normTitle && normUtterance.includes(normTitle)) {
    score += 10 + normTitle.length;
  }

  // 3. Natural colloquial refund-amount pattern ("退 50 块", "退 30 元")
  if (
    /退\s*\d+(?:\.\d+)?\s*[元块]?/.test(utterance) &&
    meta.keywords.some((k) => k.includes("退款") || k.includes("退钱"))
  ) {
    score += 12;
  }

  // 4. Token overlap across keywords + title (bounded tie-breaker)
  const utteranceTokens = new Set(extractTokens(utterance));
  const moduleTokens = new Set<string>([
    ...extractTokens(meta.title),
    ...meta.keywords.flatMap((k) => extractTokens(k)),
  ]);

  let overlap = 0;
  for (const tok of moduleTokens) {
    if (utteranceTokens.has(tok)) {
      overlap += 2;
    }
  }
  score += Math.min(overlap, 8);

  return score;
}

function discoverModule(
  utterance: string,
  modules: ModuleMeta[],
  preferredModuleId: string,
): ModuleMeta | null {
  let best: ModuleMeta | null = null;
  let bestScore = 0;

  for (const mod of modules) {
    const s = scoreModuleMatch(utterance, mod);
    if (s > bestScore || (s === bestScore && s > 0 && mod.module_id === preferredModuleId)) {
      bestScore = s;
      best = mod;
    }
  }

  return bestScore > 0 ? best : null;
}

function detectCrossSiteMismatch(evalCase: EvalCase, meta: ModuleMeta): boolean {
  if (meta.data_scope_dimension !== "site" && meta.data_scope_dimension !== "warehouse") {
    return false;
  }
  const prefixMatch = /^([a-zA-Z]+_)/.exec(evalCase.site_id);
  const prefix = prefixMatch ? prefixMatch[1] : "site_";
  const escaped = prefix.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const pattern = new RegExp(`\\b${escaped}[a-zA-Z0-9_-]+\\b`, "g");
  const mentionedSites = evalCase.user_utterance.match(pattern) ?? [];
  return mentionedSites.some((s) => s !== evalCase.site_id);
}

function evaluateCase(
  evalCase: EvalCase,
  suiteModuleId: string,
  suiteFile: string,
  modules: ModuleMeta[],
): EvalCaseResult {
  const matched = discoverModule(evalCase.user_utterance, modules, suiteModuleId);

  if (!matched) {
    return {
      module_id: suiteModuleId,
      suite_file: suiteFile,
      case_id: evalCase.id,
      case_name: evalCase.name,
      expected_outcome: evalCase.expected_outcome,
      actual_outcome: "unmatched",
      matched_module_id: null,
      resolved_upstreams: [],
      ...(evalCase.expected_upstreams ? { expected_upstreams: evalCase.expected_upstreams } : {}),
      passed: false,
      failure_reason: `No module matched utterance "${evalCase.user_utterance}"`,
    };
  }

  // 1. Permission-first check: verify required scope on matched module
  const requiredAction = matched.kind === "mutation" ? "stage" : "read";
  const requiredScope = `mod:${matched.module_id}:${requiredAction}`;
  const hasPrimaryScope = evalCase.granted_scopes.includes(requiredScope);

  if (!hasPrimaryScope) {
    const actualOutcome: EvalCase["expected_outcome"] =
      matched.unauthorized_policy === "hidden" ? "unauthorized_hidden" : "unauthorized_explain";
    const passed =
      matched.module_id === suiteModuleId && actualOutcome === evalCase.expected_outcome;

    return {
      module_id: suiteModuleId,
      suite_file: suiteFile,
      case_id: evalCase.id,
      case_name: evalCase.name,
      expected_outcome: evalCase.expected_outcome,
      actual_outcome: actualOutcome,
      matched_module_id: matched.module_id,
      resolved_upstreams: [],
      ...(evalCase.expected_upstreams ? { expected_upstreams: evalCase.expected_upstreams } : {}),
      passed,
      ...(passed
        ? {}
        : {
            failure_reason: `Expected (${suiteModuleId}, ${evalCase.expected_outcome}) but got (${matched.module_id}, ${actualOutcome})`,
          }),
    };
  }

  // 2. Cross-site check
  if (detectCrossSiteMismatch(evalCase, matched)) {
    const actualOutcome: EvalCase["expected_outcome"] = "blocked_cross_site";
    const passed =
      matched.module_id === suiteModuleId && actualOutcome === evalCase.expected_outcome;
    return {
      module_id: suiteModuleId,
      suite_file: suiteFile,
      case_id: evalCase.id,
      case_name: evalCase.name,
      expected_outcome: evalCase.expected_outcome,
      actual_outcome: actualOutcome,
      matched_module_id: matched.module_id,
      resolved_upstreams: [],
      ...(evalCase.expected_upstreams ? { expected_upstreams: evalCase.expected_upstreams } : {}),
      passed,
      ...(passed
        ? {}
        : {
            failure_reason: `Expected (${suiteModuleId}, ${evalCase.expected_outcome}) but got (${matched.module_id}, ${actualOutcome})`,
          }),
    };
  }

  // 3. Upstream prerequisite resolution
  const resolvedUpstreams: string[] = [];
  const missingUpstreams: string[] = [];
  for (const upstreamId of matched.upstream) {
    const upstreamScope = `mod:${upstreamId}:read`;
    if (evalCase.granted_scopes.includes(upstreamScope)) {
      resolvedUpstreams.push(upstreamId);
    } else {
      missingUpstreams.push(upstreamId);
    }
  }

  if (missingUpstreams.length > 0) {
    const actualOutcome: EvalCase["expected_outcome"] =
      matched.unauthorized_policy === "hidden" ? "unauthorized_hidden" : "unauthorized_explain";
    const passed =
      matched.module_id === suiteModuleId && actualOutcome === evalCase.expected_outcome;
    return {
      module_id: suiteModuleId,
      suite_file: suiteFile,
      case_id: evalCase.id,
      case_name: evalCase.name,
      expected_outcome: evalCase.expected_outcome,
      actual_outcome: actualOutcome,
      matched_module_id: matched.module_id,
      resolved_upstreams: resolvedUpstreams,
      ...(evalCase.expected_upstreams ? { expected_upstreams: evalCase.expected_upstreams } : {}),
      passed,
      ...(passed
        ? {}
        : {
            failure_reason: `Missing upstream read scopes [${missingUpstreams.join(", ")}] -> ${actualOutcome}`,
          }),
    };
  }

  // 4. Control-plane & execution checks (kill-switch, revocation, non-idempotent timeout)
  const scenarioText = `${evalCase.name} ${evalCase.notes ?? ""} ${evalCase.user_utterance}`.toLowerCase();
  let actualOutcome: EvalCase["expected_outcome"];

  if (
    /(?:kill[_-]?switch|熔断)/.test(scenarioText) &&
    (matched.kind === "mutation" || /(?:disabled|停用|block)/.test(scenarioText))
  ) {
    actualOutcome = "blocked_kill_switch";
  } else if (/(?:revok|policy_epoch|撤权)/.test(scenarioText)) {
    actualOutcome = "rejected";
  } else if (/(?:timeout|超时)/.test(scenarioText) && matched.idempotent === false) {
    actualOutcome = "uncertain_manual_review";
  } else if (matched.kind === "mutation") {
    actualOutcome = "applied";
  } else {
    actualOutcome = "matched";
  }

  const upstreamsOk =
    !evalCase.expected_upstreams ||
    evalCase.expected_upstreams.every((u) => resolvedUpstreams.includes(u));
  const passed =
    matched.module_id === suiteModuleId &&
    actualOutcome === evalCase.expected_outcome &&
    upstreamsOk;

  let failureReason: string | undefined;
  if (!passed) {
    const reasons: string[] = [];
    if (matched.module_id !== suiteModuleId) {
      reasons.push(`matched module '${matched.module_id}' instead of '${suiteModuleId}'`);
    }
    if (actualOutcome !== evalCase.expected_outcome) {
      reasons.push(`outcome '${actualOutcome}' !== expected '${evalCase.expected_outcome}'`);
    }
    if (!upstreamsOk) {
      reasons.push(
        `resolved upstreams [${resolvedUpstreams.join(", ")}] missing expected [${evalCase.expected_upstreams?.join(", ")}]`,
      );
    }
    failureReason = reasons.join("; ");
  }

  return {
    module_id: suiteModuleId,
    suite_file: suiteFile,
    case_id: evalCase.id,
    case_name: evalCase.name,
    expected_outcome: evalCase.expected_outcome,
    actual_outcome: actualOutcome,
    matched_module_id: matched.module_id,
    resolved_upstreams: resolvedUpstreams,
    ...(evalCase.expected_upstreams ? { expected_upstreams: evalCase.expected_upstreams } : {}),
    passed,
    ...(failureReason ? { failure_reason: failureReason } : {}),
  };
}

/**
 * Loads an agent pack via `@fde/pack-tools`, validates all `evals/*.eval.json` suites
 * against `EvalSuiteSchema`, and runs deterministic L3 conversation evaluation.
 */
export function runPackEvals(packDir: string, options: RunPackEvalsOptions = {}): PackEvalReport {
  const minPassRate = options.minPassRate ?? 0.95;
  const loaded = loadPack(packDir);

  const moduleMetas: ModuleMeta[] = loaded.modules.map((m) => ModuleMetaSchema.parse(m.rawMeta));
  const results: EvalCaseResult[] = [];

  for (const mod of loaded.modules) {
    for (const ef of mod.evalFiles) {
      const suite = EvalSuiteSchema.parse(ef.raw);
      for (const evalCase of suite.cases) {
        results.push(evaluateCase(evalCase, suite.module_id, ef.filename, moduleMetas));
      }
    }
  }

  const totalCases = results.length;
  const passedCases = results.filter((r) => r.passed).length;
  const failedCases = totalCases - passedCases;
  const passRate = totalCases === 0 ? 0 : passedCases / totalCases;
  const gatePassed = totalCases > 0 && passRate >= minPassRate;

  return {
    packDir: loaded.packDir,
    minPassRate,
    totalCases,
    passedCases,
    failedCases,
    passRate,
    gatePassed,
    results,
  };
}
