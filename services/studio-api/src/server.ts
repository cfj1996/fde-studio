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

export interface StudioApiOptions {
  store?: FactStore;
  workspaceRoot?: string;
}

export function createStudioApiServer(options: StudioApiOptions = {}): FastifyInstance {
  const app = Fastify({ logger: false });
  const store = options.store ?? new FactStore();
  const workspaceRoot = options.workspaceRoot ?? process.cwd();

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

  return app;
}
