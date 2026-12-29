/**
 * Lossless bidirectional L1 (StrategyTab) <-> L2 (ContractTab YAML/CEL) synchronization engine (T047 · US5).
 * Preserves hand-written complex CEL rules as protected blocks when toggling back to L1 business strategy view.
 */

export interface ProtectedCelBlock {
  id: string;
  expr: string;
  message: string;
}

export interface StrategyModel {
  requireApproval: boolean;
  maxDeltaLimit: number;
  maskSensitivePii: boolean;
  readbackFields: string[];
  protectedCelBlocks: ProtectedCelBlock[];
}

export interface DualLayerContractState {
  strategy: StrategyModel;
  yamlText: string;
}

const THRESHOLD_EXPR_RE = /^input\.delta\s*>=\s*-(\d+)\s*&&\s*input\.delta\s*<=\s*(\d+)$/;

/** Parses L2 YAML/CEL contract text into L1 StrategyModel while preserving complex CEL rules losslessly. */
export function parseContractYamlToStrategy(yamlText: string, prev?: StrategyModel): StrategyModel {
  const requireApproval = /require_approval:\s*true/i.test(yamlText);
  const maskSensitivePii = /mask_sensitive_pii:\s*true/i.test(yamlText);

  let maxDeltaLimit = prev?.maxDeltaLimit ?? 50;
  const readbackFields: string[] = [];
  const rbMatch = yamlText.match(/readback_match_fields:\s*\[([^\]]*)\]/);
  if (rbMatch) {
    for (const part of rbMatch[1].split(',')) {
      const cleaned = part.trim().replace(/^['"]|['"]$/g, '');
      if (cleaned) readbackFields.push(cleaned);
    }
  }

  const protectedCelBlocks: ProtectedCelBlock[] = [];
  const lines = yamlText.split('\n');
  for (let i = 0; i < lines.length; i++) {
    const exprMatch = lines[i].match(/^\s*-?\s*expr:\s*["']?(.+?)["']?\s*$/);
    if (!exprMatch) continue;
    const expr = exprMatch[1].trim();
    const thresh = expr.match(THRESHOLD_EXPR_RE);
    if (thresh) {
      maxDeltaLimit = Number(thresh[1]);
      continue;
    }
    let id = `cel_${protectedCelBlocks.length + 1}`;
    let message = '自定义高阶 CEL 护栏';
    if (i > 0) {
      const idM = lines[i - 1].match(/^\s*-?\s*id:\s*["']?([^"']+)["']?\s*$/);
      if (idM) id = idM[1].trim();
    }
    if (i + 1 < lines.length) {
      const msgM = lines[i + 1].match(/^\s*message:\s*["']?([^"']+)["']?\s*$/);
      if (msgM) message = msgM[1].trim();
    }
    protectedCelBlocks.push({ id, expr, message });
  }

  return {
    requireApproval,
    maxDeltaLimit,
    maskSensitivePii,
    readbackFields,
    protectedCelBlocks,
  };
}

/** Serializes L1 StrategyModel back into L2 YAML/CEL without dropping any protected hand-written CEL blocks. */
export function serializeStrategyToContractYaml(strategy: StrategyModel): string {
  const rbList = strategy.readbackFields.map((f) => `"${f}"`).join(', ');
  const guardrailLines: string[] = [
    `  - id: delta_threshold`,
    `    expr: "input.delta >= -${strategy.maxDeltaLimit} && input.delta <= ${strategy.maxDeltaLimit}"`,
    `    message: "单次调账绝对值不可超过 ${strategy.maxDeltaLimit}"`,
  ];
  for (const blk of strategy.protectedCelBlocks) {
    guardrailLines.push(`  - id: ${blk.id}`);
    guardrailLines.push(`    expr: "${blk.expr.replace(/"/g, '\\"')}"`);
    guardrailLines.push(`    message: "${blk.message.replace(/"/g, '\\"')}"`);
  }

  return [
    `policy:`,
    `  require_approval: ${strategy.requireApproval ? 'true' : 'false'}`,
    `  mask_sensitive_pii: ${strategy.maskSensitivePii ? 'true' : 'false'}`,
    `  readback_match_fields: [${rbList}]`,
    `guardrails:`,
    ...guardrailLines,
    '',
  ].join('\n');
}
