import type { ConditionOp, VisualConditionRule } from '../types/studio';

export type CelSyncMode = 'visual_synced' | 'code_master';

export interface CelParseResult {
  synced: boolean;
  combinator: '&&' | '||';
  conditions: VisualConditionRule[];
  reason?: string;
}

export interface CelExpressionAnalysis extends CelParseResult {
  mode: CelSyncMode;
  advancedFeatures: string[];
}

function formatValueForCel(value: string, valueType: VisualConditionRule['valueType']): string {
  const trimmed = value.trim();
  if (valueType === 'number') {
    const n = Number(trimmed);
    return Number.isFinite(n) && trimmed !== '' ? String(n) : '0';
  }
  if (valueType === 'boolean') {
    return trimmed === 'true' ? 'true' : 'false';
  }
  const escaped = trimmed.replace(/\\/g, '\\\\').replace(/"/g, '\\"');
  return `"${escaped}"`;
}

/**
 * Serializes Visual Condition Builder blocks into a deterministic `cel-go` expression.
 */
export function visualConditionsToCel(
  conditions: VisualConditionRule[],
  combinator: '&&' | '||',
): string {
  if (conditions.length === 0) {
    return 'true';
  }
  return conditions
    .map((rule) => {
      const field = rule.field.trim() || 'draft.value';
      const literal = formatValueForCel(rule.value, rule.valueType);
      if (rule.op === 'contains') {
        return `${field}.contains(${literal})`;
      }
      if (rule.op === 'in') {
        return `${field} in [${literal}]`;
      }
      return `${field} ${rule.op} ${literal}`;
    })
    .join(` ${combinator} `);
}

function inferLiteral(raw: string): {
  validLiteral: boolean;
  value: string;
  valueType: VisualConditionRule['valueType'];
} {
  const trimmed = raw.trim();
  if (trimmed === 'true' || trimmed === 'false') {
    return { validLiteral: true, value: trimmed, valueType: 'boolean' };
  }
  if (
    (trimmed.startsWith('"') && trimmed.endsWith('"') && trimmed.length >= 2) ||
    (trimmed.startsWith("'") && trimmed.endsWith("'") && trimmed.length >= 2)
  ) {
    const quote = trimmed[0];
    // Reject concatenated strings like `"a" + "b"`
    const inner = trimmed.slice(1, -1);
    const hasUnescapedQuote = new RegExp(`(?<!\\\\)${quote === '"' ? '"' : "'"}`).test(inner);
    if (!hasUnescapedQuote) {
      return { validLiteral: true, value: inner, valueType: 'string' };
    }
    return { validLiteral: false, value: trimmed, valueType: 'string' };
  }
  if (/^-?(?:0|[1-9]\d*)(?:\.\d+)?$/.test(trimmed)) {
    return { validLiteral: true, value: trimmed, valueType: 'number' };
  }
  return { validLiteral: false, value: trimmed, valueType: 'string' };
}

/**
 * Strips quoted string literals so structural CEL feature detection does not misfire on text inside strings.
 */
function stripStringLiterals(expr: string): string {
  return expr.replace(/"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'/g, '""');
}

/**
 * Detects advanced CEL constructs (macros, ternary, arithmetic, cross-field references,
 * mixed combinators) that must be edited in Advanced Code Master mode without overwriting.
 */
export function detectAdvancedCelFeatures(expr: string): string[] {
  const scrubbed = stripStringLiterals(expr.trim());
  const features: string[] = [];

  if (/\.\s*all\s*\(/.test(scrubbed)) features.push('all()');
  if (/\.\s*exists\s*\(/.test(scrubbed)) features.push('exists()');
  if (/\.\s*exists_one\s*\(/.test(scrubbed)) features.push('exists_one()');
  if (/\.\s*filter\s*\(/.test(scrubbed)) features.push('filter()');
  if (/\.\s*map\s*\(/.test(scrubbed)) features.push('map()');
  if (/\?[\s\S]+:/.test(scrubbed)) features.push('ternary');
  if (/[+*/%]|\s-\s/.test(scrubbed)) features.push('arithmetic');
  if (scrubbed.includes('&&') && scrubbed.includes('||')) features.push('mixed_combinators');
  if (/[()]/.test(scrubbed) && !/^[a-zA-Z_][\w.]*\.contains\(""\)$/.test(scrubbed)) {
    const withoutContains = scrubbed.replace(/\.contains\(""\)/g, '');
    if (/[()]/.test(withoutContains) && !features.some((f) => f.endsWith('()'))) {
      features.push('grouped_or_call');
    }
  }

  return features;
}

/**
 * Parses a `cel-go` expression back into Visual Condition Builder blocks when structurally compatible.
 * Preserves lossless sync for standard comparison/contains/in chains joined by `&&` or `||`,
 * and protects advanced expressions (all/exists/ternary/arithmetic/cross-field) from silent overwrite.
 */
export function celToVisualConditions(expr: string): CelParseResult {
  const trimmed = expr.trim();
  if (!trimmed || trimmed === 'true') {
    return { synced: true, combinator: '&&', conditions: [] };
  }

  const scrubbed = stripStringLiterals(trimmed);
  const hasAnd = scrubbed.includes('&&');
  const hasOr = scrubbed.includes('||');
  if (hasAnd && hasOr) {
    return {
      synced: false,
      combinator: '&&',
      conditions: [],
      reason: 'Mixed && and || expression — edit directly in cel-go code mode.',
    };
  }

  const advanced = detectAdvancedCelFeatures(trimmed);
  if (advanced.length > 0) {
    return {
      synced: false,
      combinator: hasOr ? '||' : '&&',
      conditions: [],
      reason: `Advanced CEL syntax (${advanced.join(', ')}) — locked in Code Master mode to prevent overwrite.`,
    };
  }

  const combinator: '&&' | '||' = hasOr ? '||' : '&&';
  const parts = trimmed
    .split(combinator)
    .map((p) => p.trim())
    .filter(Boolean);

  const conditions: VisualConditionRule[] = [];
  const binaryRegex = /^([a-zA-Z_][\w.]*)\s*(==|!=|>=|<=|>|<)\s*(.+)$/;
  const containsRegex = /^([a-zA-Z_][\w.]*)\.contains\((.+)\)$/;
  const inRegex = /^([a-zA-Z_][\w.]*)\s+in\s+\[(.+)\]$/;

  for (let i = 0; i < parts.length; i += 1) {
    const clause = parts[i];
    const containsMatch = clause.match(containsRegex);
    if (containsMatch) {
      const lit = inferLiteral(containsMatch[2]);
      if (!lit.validLiteral) {
        return {
          synced: false,
          combinator,
          conditions: [],
          reason: `Dynamic contains() argument in "${clause}" — locked in Code Master mode.`,
        };
      }
      conditions.push({
        id: `parsed_${i + 1}`,
        field: containsMatch[1],
        op: 'contains',
        value: lit.value,
        valueType: lit.valueType,
      });
      continue;
    }

    const inMatch = clause.match(inRegex);
    if (inMatch) {
      const lit = inferLiteral(inMatch[2]);
      if (!lit.validLiteral) {
        return {
          synced: false,
          combinator,
          conditions: [],
          reason: `Multi-item or dynamic in-list "${clause}" — locked in Code Master mode.`,
        };
      }
      conditions.push({
        id: `parsed_${i + 1}`,
        field: inMatch[1],
        op: 'in',
        value: lit.value,
        valueType: lit.valueType,
      });
      continue;
    }

    const binMatch = clause.match(binaryRegex);
    if (binMatch) {
      const lit = inferLiteral(binMatch[3]);
      if (!lit.validLiteral) {
        return {
          synced: false,
          combinator,
          conditions: [],
          reason: `Cross-field or dynamic right-hand expression in "${clause}" — locked in Code Master mode.`,
        };
      }
      conditions.push({
        id: `parsed_${i + 1}`,
        field: binMatch[1],
        op: binMatch[2] as ConditionOp,
        value: lit.value,
        valueType: lit.valueType,
      });
      continue;
    }

    return {
      synced: false,
      combinator,
      conditions: [],
      reason: `Custom CEL clause "${clause}" cannot be represented as a simple visual block.`,
    };
  }

  return {
    synced: true,
    combinator,
    conditions,
  };
}

/**
 * Full CEL expression analysis powering CelDualViewEditor's 80/20 Visual <-> Code Master switch.
 */
export function analyzeCelExpression(expr: string): CelExpressionAnalysis {
  const advancedFeatures = detectAdvancedCelFeatures(expr);
  const parsed = celToVisualConditions(expr);
  if (!parsed.synced && advancedFeatures.length === 0 && expr.trim().length > 0) {
    advancedFeatures.push('cross_field_or_custom');
  }
  return {
    ...parsed,
    mode: parsed.synced ? 'visual_synced' : 'code_master',
    advancedFeatures,
  };
}

function resolvePath(data: Record<string, unknown>, path: string): unknown {
  const segments = path.split('.');
  let cur: unknown = data;
  for (const seg of segments) {
    if (cur === null || cur === undefined || typeof cur !== 'object') {
      return undefined;
    }
    cur = (cur as Record<string, unknown>)[seg];
  }
  return cur;
}

/**
 * Deterministic safe local CEL evaluator used as browser/test fallback when Tauri `fde-cli eval-cel`
 * sidecar is unavailable. Zero `eval()` / `new Function()` usage.
 */
export function evaluateCelLocally(
  expr: string,
  data: Record<string, unknown>,
): { ok: boolean; value: unknown; type: string; error?: string } {
  const trimmed = expr.trim();
  if (!trimmed) {
    return { ok: false, value: null, type: 'error', error: 'Empty CEL expression' };
  }
  if (trimmed === 'true') return { ok: true, value: true, type: 'bool' };
  if (trimmed === 'false') return { ok: true, value: false, type: 'bool' };

  // Basic syntax sanity: balanced parens
  let depth = 0;
  for (const ch of trimmed) {
    if (ch === '(') depth += 1;
    if (ch === ')') depth -= 1;
    if (depth < 0) {
      return { ok: false, value: null, type: 'error', error: 'Unbalanced parentheses in CEL expression' };
    }
  }
  if (depth !== 0) {
    return { ok: false, value: null, type: 'error', error: 'Unbalanced parentheses in CEL expression' };
  }

  // Handle simple ternary: cond ? "a" : "b"
  const ternary = trimmed.match(/^(.+?)\s*\?\s*(.+?)\s*:\s*(.+)$/);
  if (ternary) {
    const condRes = evaluateCelLocally(ternary[1], data);
    if (!condRes.ok) return condRes;
    const branch = Boolean(condRes.value) ? ternary[2].trim() : ternary[3].trim();
    const lit = inferLiteral(branch);
    const val =
      lit.valueType === 'number'
        ? Number(lit.value)
        : lit.valueType === 'boolean'
          ? lit.value === 'true'
          : lit.value;
    return { ok: true, value: val, type: lit.valueType };
  }

  const parsed = celToVisualConditions(trimmed);
  if (!parsed.synced) {
    // Support direct field lookup (e.g. `resp.data.permKeys`)
    if (/^[a-zA-Z_][\w.]*$/.test(trimmed)) {
      const resolved = resolvePath(data, trimmed);
      return { ok: true, value: resolved ?? null, type: typeof resolved };
    }
    return {
      ok: false,
      value: null,
      type: 'error',
      error: parsed.reason ?? 'Unsupported CEL syntax in local fallback evaluator',
    };
  }

  const evalClause = (rule: VisualConditionRule): boolean => {
    const actual = resolvePath(data, rule.field);
    const expected =
      rule.valueType === 'number'
        ? Number(rule.value)
        : rule.valueType === 'boolean'
          ? rule.value === 'true'
          : rule.value;

    switch (rule.op) {
      case '==':
        return actual === expected;
      case '!=':
        return actual !== expected;
      case '>=':
        return Number(actual) >= Number(expected);
      case '<=':
        return Number(actual) <= Number(expected);
      case '>':
        return Number(actual) > Number(expected);
      case '<':
        return Number(actual) < Number(expected);
      case 'contains':
        return typeof actual === 'string' && actual.includes(String(expected));
      case 'in':
        return String(actual) === String(expected);
      default:
        return false;
    }
  };

  const result =
    parsed.combinator === '&&'
      ? parsed.conditions.every(evalClause)
      : parsed.conditions.some(evalClause);

  return { ok: true, value: result, type: 'bool' };
}
