import { createHash } from "node:crypto";
import { z } from "zod";

export const EvidenceLevelSchema = z.enum([
  "P1_HAR",
  "P2_SOURCE_AST",
  "P3_API_SPEC",
  "P4_KB",
]);
export type EvidenceLevel = z.infer<typeof EvidenceLevelSchema>;

export const EVIDENCE_PRIORITY: Readonly<Record<EvidenceLevel, number>> = {
  P1_HAR: 4,
  P2_SOURCE_AST: 3,
  P3_API_SPEC: 2,
  P4_KB: 1,
};

export const FactKindSchema = z.enum([
  "api_endpoint",
  "request_field",
  "response_field",
  "business_rule",
  "null_semantics",
  "conditional_rule",
  "keyword",
  "permission",
  "form_rule",
  "state_enum",
  "route",
]);
export type FactKind = z.infer<typeof FactKindSchema>;

export const SourceFactSchema = z.object({
  fact_id: z.string().min(1),
  kind: FactKindSchema,
  subject_key: z.string().min(1),
  claim_type: z.string().min(1),
  claim_value: z.unknown(),
  evidence_level: EvidenceLevelSchema,
  source_ref: z.string().min(1),
  summary: z.string().min(1),
  captured_at: z.string().min(1),
  metadata: z.record(z.unknown()).optional(),
});
export type SourceFact = z.infer<typeof SourceFactSchema>;

export const ConflictResolutionSchema = z.object({
  chosen_fact_id: z.string().min(1),
  resolved_by: z.string().min(1),
  reason: z.string().min(1),
  resolved_at: z.string().min(1),
  bound_source_ref: z.string().min(1),
});
export type ConflictResolution = z.infer<typeof ConflictResolutionSchema>;

export interface FactConflict {
  conflict_id: string;
  subject_key: string;
  claim_type: string;
  fact_ids: string[];
  facts: SourceFact[];
  recommended_fact_id: string;
  status: "open" | "resolved";
  resolution?: ConflictResolution;
}

export function stableId(prefix: string, seed: string): string {
  const hash = createHash("sha256").update(seed).digest("hex").slice(0, 12);
  return `${prefix}_${hash}`;
}

function canonicalValue(val: unknown): string {
  if (val === null) return "null";
  if (val === undefined) return "undefined";
  if (typeof val !== "object") return JSON.stringify(val);
  if (Array.isArray(val)) {
    return `[${val.map(canonicalValue).join(",")}]`;
  }
  const entries = Object.entries(val as Record<string, unknown>).sort(([a], [b]) =>
    a.localeCompare(b),
  );
  return `{${entries.map(([k, v]) => `${JSON.stringify(k)}:${canonicalValue(v)}`).join(",")}}`;
}

export function compareEvidencePriority(a: SourceFact, b: SourceFact): number {
  const diff = EVIDENCE_PRIORITY[b.evidence_level] - EVIDENCE_PRIORITY[a.evidence_level];
  if (diff !== 0) return diff;
  return a.fact_id.localeCompare(b.fact_id);
}

/**
 * Detects conflicts across SourceFacts sharing the same (subject_key, claim_type)
 * when their claim_values disagree. Facts are sorted by evidence priority descending.
 */
export function detectFactConflicts(
  facts: SourceFact[],
  resolutions: ReadonlyMap<string, ConflictResolution> = new Map(),
): FactConflict[] {
  const groups = new Map<string, SourceFact[]>();

  for (const fact of facts) {
    // Non-scalar general rules or keywords do not conflict with each other unless they share an exact subject_key + claim_type
    const groupKey = `${fact.subject_key}::${fact.claim_type}`;
    const list = groups.get(groupKey) ?? [];
    list.push(fact);
    groups.set(groupKey, list);
  }

  const conflicts: FactConflict[] = [];

  for (const [groupKey, groupFacts] of groups) {
    if (groupFacts.length < 2) continue;

    const distinctValues = new Set(groupFacts.map((f) => canonicalValue(f.claim_value)));
    if (distinctValues.size < 2) continue;

    const sorted = [...groupFacts].sort(compareEvidencePriority);
    const conflictId = stableId("conflict", groupKey);
    const resolution = resolutions.get(conflictId);

    conflicts.push({
      conflict_id: conflictId,
      subject_key: sorted[0].subject_key,
      claim_type: sorted[0].claim_type,
      fact_ids: sorted.map((f) => f.fact_id),
      facts: sorted,
      recommended_fact_id: sorted[0].fact_id,
      status: resolution ? "resolved" : "open",
      ...(resolution ? { resolution } : {}),
    });
  }

  return conflicts.sort((a, b) => a.conflict_id.localeCompare(b.conflict_id));
}

export interface FactFilter {
  evidence_level?: EvidenceLevel;
  kind?: FactKind;
  subject_key?: string;
}

export class FactStore {
  private readonly facts = new Map<string, SourceFact>();
  private readonly resolutions = new Map<string, ConflictResolution>();

  addFacts(newFacts: SourceFact[]): SourceFact[] {
    const added: SourceFact[] = [];
    for (const raw of newFacts) {
      const fact = SourceFactSchema.parse(raw);
      this.facts.set(fact.fact_id, fact);
      added.push(fact);
    }
    return added;
  }

  getFact(factId: string): SourceFact | undefined {
    return this.facts.get(factId);
  }

  listFacts(filter?: FactFilter): SourceFact[] {
    let all = Array.from(this.facts.values());
    if (filter?.evidence_level) {
      all = all.filter((f) => f.evidence_level === filter.evidence_level);
    }
    if (filter?.kind) {
      all = all.filter((f) => f.kind === filter.kind);
    }
    if (filter?.subject_key) {
      all = all.filter((f) => f.subject_key === filter.subject_key);
    }
    return all.sort(compareEvidencePriority);
  }

  listConflicts(status?: "open" | "resolved"): FactConflict[] {
    const all = detectFactConflicts(Array.from(this.facts.values()), this.resolutions);
    if (!status) return all;
    return all.filter((c) => c.status === status);
  }

  resolveConflict(
    conflictId: string,
    input: { chosen_fact_id: string; resolved_by: string; reason: string },
  ): FactConflict {
    const all = detectFactConflicts(Array.from(this.facts.values()), this.resolutions);
    const conflict = all.find((c) => c.conflict_id === conflictId);
    if (!conflict) {
      throw new Error(`Conflict '${conflictId}' not found`);
    }
    const chosen = conflict.facts.find((f) => f.fact_id === input.chosen_fact_id);
    if (!chosen) {
      throw new Error(
        `Fact '${input.chosen_fact_id}' is not part of conflict '${conflictId}'`,
      );
    }
    const resolution: ConflictResolution = {
      chosen_fact_id: chosen.fact_id,
      resolved_by: input.resolved_by,
      reason: input.reason,
      resolved_at: new Date().toISOString(),
      bound_source_ref: chosen.source_ref,
    };
    this.resolutions.set(conflictId, resolution);
    return {
      ...conflict,
      status: "resolved",
      resolution,
    };
  }

  /**
   * Returns facts with losing conflicted claims filtered out.
   * For resolved conflicts, the chosen fact wins; for open conflicts, the highest-priority fact wins.
   */
  getEffectiveFacts(): SourceFact[] {
    const allFacts = Array.from(this.facts.values());
    const conflicts = detectFactConflicts(allFacts, this.resolutions);
    const loserIds = new Set<string>();

    for (const conflict of conflicts) {
      const winnerId = conflict.resolution?.chosen_fact_id ?? conflict.recommended_fact_id;
      for (const fid of conflict.fact_ids) {
        if (fid !== winnerId) {
          loserIds.add(fid);
        }
      }
    }

    return allFacts
      .filter((f) => !loserIds.has(f.fact_id))
      .sort(compareEvidencePriority);
  }

  clear(): void {
    this.facts.clear();
    this.resolutions.clear();
  }
}
