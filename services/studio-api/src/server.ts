import { existsSync } from "node:fs";
import path from "node:path";
import Fastify, { type FastifyInstance } from "fastify";
import cors from "@fastify/cors";
import { z } from "zod";
import { lintPack } from "@fde/pack-tools";
import {
  EvidenceLevelSchema,
  FactKindSchema,
  FactStore,
  type SourceFact,
} from "./facts.js";
import { importKnowledgeDoc, importOpenApiSpec } from "./importers.js";
import { GenerateDraftInputSchema, generateModuleDraft } from "./draft-generator.js";
import { parseJavaSpringSource } from "./collectors/java-spring.js";
import { parseVueRouterSource, parseVueSfcSource } from "./collectors/vue-sfc.js";
import { runPackEvals } from "./eval-runner.js";
import {
  AlertSeveritySchema,
  AlertStatusSchema,
  AnalyzeChangesInputSchema,
  ChangeRadarStore,
  RegisterLineageInputSchema,
} from "./change-radar.js";
import {
  GapTicketStatusSchema,
  ObservabilityEventSchema,
  ObservabilityStore,
  ReportGapInputSchema,
} from "./observability.js";

const ImportOpenApiBodySchema = z.object({
  content: z.string().min(1),
  source_ref: z.string().min(1).default("openapi-upload"),
});

const ImportKbBodySchema = z.object({
  markdown: z.string().min(1),
  source_ref: z.string().min(1).default("kb-doc"),
});

const ImportJavaSourceBodySchema = z.object({
  content: z.string().min(1),
  sourceRef: z.string().min(1).default("java-source.java"),
});

const ImportVueSourceBodySchema = z.object({
  content: z.string().min(1),
  sourceRef: z.string().min(1).default("component.vue"),
  kind: z.enum(["sfc", "router"]).default("sfc"),
});

const RunEvalsBodySchema = z.object({
  packDir: z.string().min(1),
  minPassRate: z.number().min(0).max(1).optional(),
});

const ResolveConflictBodySchema = z.object({
  chosen_fact_id: z.string().min(1),
  resolved_by: z.string().min(1),
  reason: z.string().min(1),
});

const GenerateDraftBodySchema = GenerateDraftInputSchema.extend({
  facts: GenerateDraftInputSchema.shape.facts.optional(),
  fact_ids: z.array(z.string().min(1)).optional(),
});

const LintPackBodySchema = z.object({
  packDir: z.string().min(1),
});

const IndexPackBodySchema = z.object({
  packDir: z.string().min(1),
  repo: z.string().min(1),
});

const AlertActionBodySchema = z
  .object({
    actor_id: z.string().min(1).optional(),
    actorId: z.string().min(1).optional(),
  })
  .refine((data) => Boolean(data.actor_id ?? data.actorId), {
    message: "actor_id is required",
  })
  .transform((data) => ({
    actor_id: (data.actor_id ?? data.actorId)!,
  }));

const DEFAULT_PACK_REPOS: ReadonlyArray<{ relDir: string; repo: string }> = [
  { relDir: "packs/mall-agent-pack", repo: "company/mall-backend" },
  { relDir: "packs/wms-agent-pack", repo: "company/wms-backend" },
];

export interface StudioApiOptions {
  store?: FactStore;
  radarStore?: ChangeRadarStore;
  observabilityStore?: ObservabilityStore;
  workspaceRoot?: string;
  autoIndexPacks?: boolean;
}

export function createStudioApiServer(options: StudioApiOptions = {}): FastifyInstance {
  const app = Fastify({ logger: false });
  const store = options.store ?? new FactStore();
  const radarStore = options.radarStore ?? new ChangeRadarStore();
  const observabilityStore = options.observabilityStore ?? new ObservabilityStore();
  const workspaceRoot = options.workspaceRoot ?? process.cwd();
  const autoIndexPacks = options.autoIndexPacks ?? true;

  if (autoIndexPacks) {
    for (const { relDir, repo } of DEFAULT_PACK_REPOS) {
      const directDir = path.resolve(workspaceRoot, relDir);
      const fallbackDir = !options.workspaceRoot
        ? path.resolve(workspaceRoot, "../..", relDir)
        : null;
      const packDir = existsSync(path.join(directDir, "manifest.json"))
        ? directDir
        : fallbackDir && existsSync(path.join(fallbackDir, "manifest.json"))
          ? fallbackDir
          : null;

      if (packDir) {
        try {
          radarStore.indexPack(packDir, repo);
        } catch {
          // Ignore invalid packs during startup auto-indexing; explicit indexing API surfaces errors.
        }
      }
    }
  }

  app.register(cors, { origin: true });

  app.get("/health", async () => {
    return { status: "ok", service: "studio-api" };
  });

  app.post("/api/v1/import/openapi", async (request, reply) => {
    const parsed = ImportOpenApiBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    try {
      const facts = importOpenApiSpec(parsed.data.content, parsed.data.source_ref);
      store.addFacts(facts);
      const conflicts = store.listConflicts();
      return reply.code(200).send({
        imported: facts.length,
        facts,
        conflicts,
      });
    } catch (err) {
      return reply.code(400).send({
        error: "OPENAPI_IMPORT_ERROR",
        message: err instanceof Error ? err.message : String(err),
      });
    }
  });

  app.post("/api/v1/import/kb", async (request, reply) => {
    const parsed = ImportKbBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    try {
      const facts = importKnowledgeDoc(parsed.data.markdown, parsed.data.source_ref);
      store.addFacts(facts);
      const conflicts = store.listConflicts();
      return reply.code(200).send({
        imported: facts.length,
        facts,
        conflicts,
      });
    } catch (err) {
      return reply.code(400).send({
        error: "KB_IMPORT_ERROR",
        message: err instanceof Error ? err.message : String(err),
      });
    }
  });

  app.get("/api/v1/facts", async (request, reply) => {
    const query = request.query as Record<string, string | undefined>;
    const evidenceLevel = query.evidence_level
      ? EvidenceLevelSchema.safeParse(query.evidence_level)
      : null;
    if (evidenceLevel && !evidenceLevel.success) {
      return reply.code(400).send({ error: "INVALID_EVIDENCE_LEVEL" });
    }

    const kind = query.kind ? FactKindSchema.safeParse(query.kind) : null;
    if (kind && !kind.success) {
      return reply.code(400).send({ error: "INVALID_FACT_KIND" });
    }

    const facts = store.listFacts({
      evidence_level: evidenceLevel?.data,
      kind: kind?.data,
      subject_key: query.subject_key,
    });
    return { facts, total: facts.length };
  });

  app.get("/api/v1/conflicts", async (request) => {
    const query = request.query as Record<string, string | undefined>;
    const statusFilter =
      query.status === "open" || query.status === "resolved" ? query.status : undefined;
    const all = store.listConflicts();
    const filtered = statusFilter ? all.filter((c) => c.status === statusFilter) : all;
    return {
      conflicts: filtered,
      open_count: all.filter((c) => c.status === "open").length,
      resolved_count: all.filter((c) => c.status === "resolved").length,
    };
  });

  app.post("/api/v1/conflicts/:conflictId/resolve", async (request, reply) => {
    const params = request.params as { conflictId: string };
    const parsed = ResolveConflictBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    try {
      const conflict = store.resolveConflict(params.conflictId, parsed.data);
      return reply.code(200).send({ conflict });
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      const code = message.includes("not found") ? 404 : 400;
      return reply.code(code).send({ error: "CONFLICT_RESOLVE_ERROR", message });
    }
  });

  app.post("/api/v1/drafts/generate", async (request, reply) => {
    const parsed = GenerateDraftBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    let facts: SourceFact[];
    if (parsed.data.facts && parsed.data.facts.length > 0) {
      facts = parsed.data.facts;
    } else if (parsed.data.fact_ids && parsed.data.fact_ids.length > 0) {
      facts = parsed.data.fact_ids
        .map((id) => store.getFact(id))
        .filter((f): f is SourceFact => Boolean(f));
    } else {
      facts = store.getEffectiveFacts();
    }

    try {
      const draft = generateModuleDraft({
        systemId: parsed.data.systemId,
        domain: parsed.data.domain,
        action: parsed.data.action,
        title: parsed.data.title,
        kind: parsed.data.kind,
        owner: parsed.data.owner,
        facts,
        keywords: parsed.data.keywords,
        risk_level: parsed.data.risk_level,
        idempotent: parsed.data.idempotent,
        upstream: parsed.data.upstream,
        downstream: parsed.data.downstream,
      });
      return reply.code(200).send(draft);
    } catch (err) {
      return reply.code(400).send({
        error: "DRAFT_GENERATION_ERROR",
        message: err instanceof Error ? err.message : String(err),
      });
    }
  });

  app.post("/api/v1/packs/lint", async (request, reply) => {
    const parsed = LintPackBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    const resolvedDir = path.isAbsolute(parsed.data.packDir)
      ? parsed.data.packDir
      : path.resolve(workspaceRoot, parsed.data.packDir);

    const report = lintPack(resolvedDir);
    return reply.code(200).send({
      packDir: resolvedDir,
      passed: report.errors.length === 0,
      errors: report.errors,
      warnings: report.warnings,
    });
  });

  app.post("/api/v1/import/java-source", async (request, reply) => {
    const parsed = ImportJavaSourceBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    try {
      const facts = parseJavaSpringSource(parsed.data.content, parsed.data.sourceRef);
      store.addFacts(facts);
      const conflicts = store.listConflicts();
      return reply.code(200).send({
        imported: facts.length,
        facts,
        conflicts,
      });
    } catch (err) {
      return reply.code(400).send({
        error: "JAVA_SOURCE_IMPORT_ERROR",
        message: err instanceof Error ? err.message : String(err),
      });
    }
  });

  app.post("/api/v1/import/vue-source", async (request, reply) => {
    const parsed = ImportVueSourceBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    try {
      const facts =
        parsed.data.kind === "router"
          ? parseVueRouterSource(parsed.data.content, parsed.data.sourceRef)
          : parseVueSfcSource(parsed.data.content, parsed.data.sourceRef);
      store.addFacts(facts);
      const conflicts = store.listConflicts();
      return reply.code(200).send({
        imported: facts.length,
        facts,
        conflicts,
      });
    } catch (err) {
      return reply.code(400).send({
        error: "VUE_SOURCE_IMPORT_ERROR",
        message: err instanceof Error ? err.message : String(err),
      });
    }
  });

  app.post("/api/v1/evals/run", async (request, reply) => {
    const parsed = RunEvalsBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    const resolvedDir = path.isAbsolute(parsed.data.packDir)
      ? parsed.data.packDir
      : path.resolve(workspaceRoot, parsed.data.packDir);

    try {
      const report = runPackEvals(resolvedDir, {
        ...(parsed.data.minPassRate !== undefined ? { minPassRate: parsed.data.minPassRate } : {}),
      });
      return reply.code(200).send(report);
    } catch (err) {
      return reply.code(400).send({
        error: "EVAL_RUN_ERROR",
        message: err instanceof Error ? err.message : String(err),
      });
    }
  });

  // ── Change Radar ──────────────────────────────────────────────────────────

  app.post("/api/v1/radar/index-pack", async (request, reply) => {
    const parsed = IndexPackBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    const resolvedDir = path.isAbsolute(parsed.data.packDir)
      ? parsed.data.packDir
      : path.resolve(workspaceRoot, parsed.data.packDir);

    try {
      const result = radarStore.indexPack(resolvedDir, parsed.data.repo);
      return reply.code(200).send(result);
    } catch (err) {
      return reply.code(400).send({
        error: "RADAR_INDEX_PACK_ERROR",
        message: err instanceof Error ? err.message : String(err),
      });
    }
  });

  app.post("/api/v1/radar/lineage", async (request, reply) => {
    const parsed = RegisterLineageInputSchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    const entry = radarStore.registerLineage(parsed.data);
    return reply.code(200).send({ entry });
  });

  app.post("/api/v1/radar/analyze", async (request, reply) => {
    const parsed = AnalyzeChangesInputSchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    const result = radarStore.analyzeChanges(parsed.data);
    return reply.code(200).send(result);
  });

  app.get("/api/v1/radar/alerts", async (request, reply) => {
    const query = request.query as Record<string, string | undefined>;

    const status = query.status ? AlertStatusSchema.safeParse(query.status) : null;
    if (status && !status.success) {
      return reply.code(400).send({ error: "INVALID_ALERT_STATUS" });
    }

    const severity = query.severity ? AlertSeveritySchema.safeParse(query.severity) : null;
    if (severity && !severity.success) {
      return reply.code(400).send({ error: "INVALID_ALERT_SEVERITY" });
    }

    let needsReview: boolean | undefined;
    if (query.needs_review !== undefined) {
      if (query.needs_review === "true") {
        needsReview = true;
      } else if (query.needs_review === "false") {
        needsReview = false;
      } else {
        return reply.code(400).send({ error: "INVALID_NEEDS_REVIEW" });
      }
    }

    const alerts = radarStore.listAlerts({
      status: status?.data,
      severity: severity?.data,
      module_id: query.module_id,
      repo: query.repo,
      needs_review: needsReview,
    });

    return reply.code(200).send({
      alerts,
      total: alerts.length,
      open_count: alerts.filter((a) => a.status === "open").length,
      breaking_count: alerts.filter((a) => a.severity === "breaking").length,
    });
  });

  app.post("/api/v1/radar/alerts/:alertId/ack", async (request, reply) => {
    const params = request.params as { alertId: string };
    const parsed = AlertActionBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    try {
      const alert = radarStore.acknowledgeAlert(params.alertId, parsed.data.actor_id);
      return reply.code(200).send({ alert });
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      const code = message.includes("not found") ? 404 : 400;
      return reply.code(code).send({ error: "ALERT_ACK_ERROR", message });
    }
  });

  app.post("/api/v1/radar/alerts/:alertId/resolve", async (request, reply) => {
    const params = request.params as { alertId: string };
    const parsed = AlertActionBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    try {
      const alert = radarStore.resolveAlert(params.alertId, parsed.data.actor_id);
      return reply.code(200).send({ alert });
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      const code = message.includes("not found") ? 404 : 400;
      return reply.code(code).send({ error: "ALERT_RESOLVE_ERROR", message });
    }
  });

  // ── Observability ─────────────────────────────────────────────────────────

  app.post("/api/v1/observability/events", async (request, reply) => {
    const parsed = ObservabilityEventSchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    const event = observabilityStore.recordEvent(parsed.data);
    return reply.code(200).send({ event });
  });

  app.get("/api/v1/observability/summary", async () => {
    return observabilityStore.getSummary();
  });

  app.post("/api/v1/observability/gaps", async (request, reply) => {
    const parsed = ReportGapInputSchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST",
        details: parsed.error.issues,
      });
    }

    const gap = observabilityStore.reportGap(parsed.data);
    return reply.code(200).send({ gap });
  });

  app.get("/api/v1/observability/gaps", async (request, reply) => {
    const query = request.query as Record<string, string | undefined>;
    const status = query.status ? GapTicketStatusSchema.safeParse(query.status) : null;
    if (status && !status.success) {
      return reply.code(400).send({ error: "INVALID_GAP_STATUS" });
    }

    const gaps = observabilityStore.listGaps({
      status: status?.data,
      system_id: query.system_id,
    });
    return reply.code(200).send({ gaps, total: gaps.length });
  });

  return app;
}
