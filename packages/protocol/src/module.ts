import { z } from "zod";

export const MODULE_ID_REGEX = /^[a-z0-9-]+\.[a-z0-9-]+\.[a-z0-9-]+$/;

export const ModuleStatusSchema = z.enum([
  "draft",
  "reviewed",
  "validated",
  "published",
  "deprecated",
]);
export type ModuleStatus = z.infer<typeof ModuleStatusSchema>;

export const ModuleKindSchema = z.enum(["read", "mutation"]);
export type ModuleKind = z.infer<typeof ModuleKindSchema>;

export const AgentCallableActionSchema = z.enum(["read", "stage"]);
export type AgentCallableAction = z.infer<typeof AgentCallableActionSchema>;

export const UnauthorizedPolicySchema = z.enum(["explain", "hidden"]);
export type UnauthorizedPolicy = z.infer<typeof UnauthorizedPolicySchema>;

export const RiskLevelSchema = z.enum(["low", "medium", "high", "funds"]);
export type RiskLevel = z.infer<typeof RiskLevelSchema>;

export const BusinessSignoffSchema = z.object({
  approver: z.string().min(1),
  signed_at: z.string().min(1),
  reason: z.string().optional(),
});
export type BusinessSignoff = z.infer<typeof BusinessSignoffSchema>;

export const ModuleMetaSchema = z.object({
  module_id: z.string().regex(MODULE_ID_REGEX, "module_id must match <system>.<domain>.<action>"),
  title: z.string().min(1),
  kind: ModuleKindSchema,
  version: z.string().regex(/^\d+\.\d+\.\d+$/, "version must be semver (x.y.z)"),
  status: ModuleStatusSchema,
  owner: z.object({
    fde: z.string().min(1),
    business: z.string().min(1),
  }),
  actions: z.array(AgentCallableActionSchema).min(1),
  keywords: z.array(z.string().min(1)).min(1),
  unauthorized_policy: UnauthorizedPolicySchema.default("explain"),
  data_scope_dimension: z.string().min(1).default("site"),
  pii_fields: z.array(z.string().min(1)).default([]),
  idempotent: z.boolean().default(true),
  risk_level: RiskLevelSchema.default("low"),
  risk_notice: z.string().optional(),
  upstream: z.array(z.string().regex(MODULE_ID_REGEX)).default([]),
  downstream: z.array(z.string().regex(MODULE_ID_REGEX)).default([]),
  evidence_refs: z.array(z.string().min(1)).default([]),
  business_signoff: BusinessSignoffSchema.optional(),
}).superRefine((meta, ctx) => {
  if (meta.kind === "read" && meta.actions.some((a) => a !== "read")) {
    ctx.addIssue({
      code: z.ZodIssueCode.custom,
      path: ["actions"],
      message: "Read modules may only declare 'read' action",
    });
  }
  if (meta.kind === "mutation" && !meta.actions.includes("stage")) {
    ctx.addIssue({
      code: z.ZodIssueCode.custom,
      path: ["actions"],
      message: "Mutation modules must declare 'stage' action",
    });
  }
});
export type ModuleMeta = z.infer<typeof ModuleMetaSchema>;

export const PackManifestSchema = z.object({
  pack_name: z.string().min(1),
  system_id: z.string().regex(/^[a-z0-9-]+$/),
  display_name: z.string().min(1),
  version: z.string().regex(/^\d+\.\d+\.\d+$/),
  protocol_version: z.string().default("1.0.0"),
  ui_spec_version: z.string().default("1.0.0"),
  auth_center_url: z.string().url(),
  approval_center_url: z.string().url(),
  api_base_url: z.string().url(),
});
export type PackManifest = z.infer<typeof PackManifestSchema>;

export const EvalCaseSchema = z.object({
  id: z.string().min(1),
  name: z.string().min(1),
  user_utterance: z.string().min(1),
  actor_role: z.string().min(1),
  site_id: z.string().min(1),
  granted_scopes: z.array(z.string()),
  expected_outcome: z.enum([
    "matched",
    "unauthorized_explain",
    "unauthorized_hidden",
    "applied",
    "uncertain_manual_review",
    "rejected",
    "blocked_cross_site",
    "blocked_kill_switch",
  ]),
  expected_upstreams: z.array(z.string().regex(MODULE_ID_REGEX)).optional(),
  notes: z.string().optional(),
});
export type EvalCase = z.infer<typeof EvalCaseSchema>;

export const EvalSuiteSchema = z.object({
  module_id: z.string().regex(MODULE_ID_REGEX),
  cases: z.array(EvalCaseSchema).min(1),
});
export type EvalSuite = z.infer<typeof EvalSuiteSchema>;
