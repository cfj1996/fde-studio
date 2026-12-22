import { randomUUID } from "node:crypto";
import { z } from "zod";
import { loadPack } from "@fde/pack-tools";
import { stableId } from "./facts.js";

export const LineageEntrySchema = z.object({
  lineage_id: z.string().min(1),
  repo: z.string().min(1),
  file_path: z.string().min(1),
  symbol: z.string().min(1).optional(),
  endpoint_path: z.string().min(1),
  module_id: z.string().min(1),
  owner_business: z.string().min(1),
  owner_fde: z.string().min(1),
});
export type LineageEntry = z.infer<typeof LineageEntrySchema>;

export const RegisterLineageInputSchema = LineageEntrySchema.extend({
  lineage_id: z.string().min(1).optional(),
});
export type RegisterLineageInput = z.infer<typeof RegisterLineageInputSchema>;

export const ChangeKindSchema = z.enum([
  "field_removed",
  "type_changed",
  "path_changed",
  "permission_changed",
  "optional_field_added",
  "copy_changed",
]);
export type ChangeKind = z.infer<typeof ChangeKindSchema>;

export const UpstreamChangeSchema = z.object({
  file_path: z.string().min(1),
  symbol: z.string().min(1).optional(),
  endpoint_path: z.string().min(1).optional(),
  change_kind: ChangeKindSchema,
  detail: z.string().min(1),
});
export type UpstreamChange = z.infer<typeof UpstreamChangeSchema>;

export const AnalyzeChangesInputSchema = z.object({
  repo: z.string().min(1),
  commit_sha: z.string().min(1),
  changes: z.array(UpstreamChangeSchema).min(1),
});
export type AnalyzeChangesInput = z.infer<typeof AnalyzeChangesInputSchema>;

export const AlertSeveritySchema = z.enum(["breaking", "advisory"]);
export type AlertSeverity = z.infer<typeof AlertSeveritySchema>;

export const AlertStatusSchema = z.enum(["open", "acknowledged", "resolved"]);
export type AlertStatus = z.infer<typeof AlertStatusSchema>;

export const RadarAlertSchema = z.object({
  alert_id: z.string().min(1),
  repo: z.string().min(1),
  commit_sha: z.string().min(1),
  module_id: z.string().min(1),
  severity: AlertSeveritySchema,
  change_kind: ChangeKindSchema,
  detail: z.string().min(1),
  notify_owners: z.array(z.string().min(1)),
  needs_review: z.boolean(),
  status: AlertStatusSchema,
  created_at: z.string().min(1),
  acknowledged_by: z.string().min(1).optional(),
  acknowledged_at: z.string().min(1).optional(),
  resolved_by: z.string().min(1).optional(),
  resolved_at: z.string().min(1).optional(),
});
export type RadarAlert = z.infer<typeof RadarAlertSchema>;

export interface AlertFilter {
  status?: AlertStatus;
  severity?: AlertSeverity;
  module_id?: string;
  repo?: string;
  needs_review?: boolean;
}

export interface IndexPackResult {
  pack_dir: string;
  repo: string;
  indexed_modules: number;
  indexed_entries: number;
  entries: LineageEntry[];
}

export interface AnalyzeChangesResult {
  repo: string;
  commit_sha: string;
  alerts: RadarAlert[];
  impacted_modules: string[];
}

const BREAKING_CHANGE_KINDS: ReadonlySet<ChangeKind> = new Set<ChangeKind>([
  "field_removed",
  "type_changed",
  "path_changed",
  "permission_changed",
]);

function normalizeEndpointPath(endpointPath: string): string {
  const trimmed = endpointPath.trim();
  if (trimmed.length > 1 && trimmed.endsWith("/")) {
    return trimmed.slice(0, -1);
  }
  return trimmed;
}

function classifyChange(changeKind: ChangeKind): {
  severity: AlertSeverity;
  needs_review: boolean;
} {
  if (BREAKING_CHANGE_KINDS.has(changeKind)) {
    return { severity: "breaking", needs_review: true };
  }
  return { severity: "advisory", needs_review: false };
}

function uniqueNonEmpty(values: Array<string | undefined>): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const val of values) {
    if (!val) continue;
    const trimmed = val.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

function matchesChange(entry: LineageEntry, change: UpstreamChange): boolean {
  if (
    change.endpoint_path &&
    normalizeEndpointPath(entry.endpoint_path) === normalizeEndpointPath(change.endpoint_path)
  ) {
    return true;
  }

  if (change.symbol && entry.symbol && entry.symbol === change.symbol) {
    return true;
  }

  if (entry.file_path === change.file_path) {
    if (change.symbol && entry.symbol) {
      return entry.symbol === change.symbol;
    }
    return true;
  }

  return false;
}

export class ChangeRadarStore {
  private readonly lineageById = new Map<string, LineageEntry>();
  private readonly alertsById = new Map<string, RadarAlert>();

  indexPack(packDir: string, repo: string): IndexPackResult {
    const loaded = loadPack(packDir);
    const entries: LineageEntry[] = [];
    const indexedModules = new Set<string>();

    for (const mod of loaded.modules) {
      const meta = mod.rawMeta as {
        module_id?: unknown;
        owner?: { business?: unknown; fde?: unknown };
      } | null;

      const moduleId = typeof meta?.module_id === "string" ? meta.module_id : undefined;
      const ownerBusiness =
        typeof meta?.owner?.business === "string" ? meta.owner.business : "unknown_business";
      const ownerFde = typeof meta?.owner?.fde === "string" ? meta.owner.fde : "unknown_fde";

      if (!moduleId || !mod.parsedContract) {
        continue;
      }

      const pathsObj = mod.parsedContract.paths;
      if (!pathsObj || typeof pathsObj !== "object" || Array.isArray(pathsObj)) {
        continue;
      }

      const contractFilePath = `${mod.relDir}/contract.yaml`;
      for (const endpointPath of Object.keys(pathsObj as Record<string, unknown>)) {
        if (!endpointPath.trim()) continue;
        const entry = this.registerLineage({
          repo,
          file_path: contractFilePath,
          endpoint_path: normalizeEndpointPath(endpointPath),
          module_id: moduleId,
          owner_business: ownerBusiness,
          owner_fde: ownerFde,
        });
        entries.push(entry);
        indexedModules.add(moduleId);
      }
    }

    return {
      pack_dir: loaded.packDir,
      repo,
      indexed_modules: indexedModules.size,
      indexed_entries: entries.length,
      entries,
    };
  }

  registerLineage(input: RegisterLineageInput): LineageEntry {
    const parsed = RegisterLineageInputSchema.parse(input);
    const normalizedEndpoint = normalizeEndpointPath(parsed.endpoint_path);
    const lineageId =
      parsed.lineage_id ??
      stableId(
        "lin",
        `${parsed.repo}::${parsed.file_path}::${parsed.symbol ?? ""}::${normalizedEndpoint}::${parsed.module_id}`,
      );

    const entry: LineageEntry = {
      lineage_id: lineageId,
      repo: parsed.repo,
      file_path: parsed.file_path,
      ...(parsed.symbol !== undefined ? { symbol: parsed.symbol } : {}),
      endpoint_path: normalizedEndpoint,
      module_id: parsed.module_id,
      owner_business: parsed.owner_business,
      owner_fde: parsed.owner_fde,
    };

    this.lineageById.set(entry.lineage_id, entry);
    return entry;
  }

  listLineage(filter?: {
    repo?: string;
    module_id?: string;
    endpoint_path?: string;
  }): LineageEntry[] {
    let entries = Array.from(this.lineageById.values());
    if (filter?.repo) {
      entries = entries.filter((e) => e.repo === filter.repo);
    }
    if (filter?.module_id) {
      entries = entries.filter((e) => e.module_id === filter.module_id);
    }
    if (filter?.endpoint_path) {
      const target = normalizeEndpointPath(filter.endpoint_path);
      entries = entries.filter((e) => normalizeEndpointPath(e.endpoint_path) === target);
    }
    return entries;
  }

  analyzeChanges(input: AnalyzeChangesInput): AnalyzeChangesResult {
    const parsed = AnalyzeChangesInputSchema.parse(input);
    const repoEntries = Array.from(this.lineageById.values()).filter(
      (entry) => entry.repo === parsed.repo,
    );

    const generatedAlerts: RadarAlert[] = [];
    const impactedModules = new Set<string>();

    for (const change of parsed.changes) {
      const matchedByModule = new Map<string, LineageEntry[]>();
      for (const entry of repoEntries) {
        if (matchesChange(entry, change)) {
          const list = matchedByModule.get(entry.module_id) ?? [];
          list.push(entry);
          matchedByModule.set(entry.module_id, list);
        }
      }

      const { severity, needs_review } = classifyChange(change.change_kind);

      for (const [moduleId, entries] of matchedByModule) {
        impactedModules.add(moduleId);
        const notifyOwners = uniqueNonEmpty(
          entries.flatMap((e) => [e.owner_business, e.owner_fde]),
        );

        const alert: RadarAlert = {
          alert_id: `alert_${randomUUID().slice(0, 12)}`,
          repo: parsed.repo,
          commit_sha: parsed.commit_sha,
          module_id: moduleId,
          severity,
          change_kind: change.change_kind,
          detail: change.detail,
          notify_owners: notifyOwners,
          needs_review,
          status: "open",
          created_at: new Date().toISOString(),
        };

        this.alertsById.set(alert.alert_id, alert);
        generatedAlerts.push(alert);
      }
    }

    return {
      repo: parsed.repo,
      commit_sha: parsed.commit_sha,
      alerts: generatedAlerts,
      impacted_modules: Array.from(impactedModules).sort(),
    };
  }

  listAlerts(filter?: AlertFilter): RadarAlert[] {
    let alerts = Array.from(this.alertsById.values());
    if (filter?.status) {
      alerts = alerts.filter((a) => a.status === filter.status);
    }
    if (filter?.severity) {
      alerts = alerts.filter((a) => a.severity === filter.severity);
    }
    if (filter?.module_id) {
      alerts = alerts.filter((a) => a.module_id === filter.module_id);
    }
    if (filter?.repo) {
      alerts = alerts.filter((a) => a.repo === filter.repo);
    }
    if (filter?.needs_review !== undefined) {
      alerts = alerts.filter((a) => a.needs_review === filter.needs_review);
    }
    return alerts;
  }

  getAlert(alertId: string): RadarAlert | undefined {
    return this.alertsById.get(alertId);
  }

  acknowledgeAlert(alertId: string, actorId: string): RadarAlert {
    const existing = this.alertsById.get(alertId);
    if (!existing) {
      throw new Error(`Alert not found: ${alertId}`);
    }
    const actor = actorId.trim();
    if (!actor) {
      throw new Error("actorId must be a non-empty string");
    }

    const updated: RadarAlert = {
      ...existing,
      status: "acknowledged",
      acknowledged_by: actor,
      acknowledged_at: new Date().toISOString(),
    };
    this.alertsById.set(alertId, updated);
    return updated;
  }

  resolveAlert(alertId: string, actorId: string): RadarAlert {
    const existing = this.alertsById.get(alertId);
    if (!existing) {
      throw new Error(`Alert not found: ${alertId}`);
    }
    const actor = actorId.trim();
    if (!actor) {
      throw new Error("actorId must be a non-empty string");
    }

    const updated: RadarAlert = {
      ...existing,
      status: "resolved",
      needs_review: false,
      resolved_by: actor,
      resolved_at: new Date().toISOString(),
    };
    this.alertsById.set(alertId, updated);
    return updated;
  }
}
