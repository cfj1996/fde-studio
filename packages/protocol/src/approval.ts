import { z } from "zod";
import { MODULE_ID_REGEX } from "./module.js";

export const ChangePlanStatusSchema = z.enum([
  "awaiting_input",
  "awaiting_approval",
  "applied",
  "uncertain",
  "rejected",
  "expired",
  "manual_review",
]);
export type ChangePlanStatus = z.infer<typeof ChangePlanStatusSchema>;

export const ALLOWED_CHANGE_TRANSITIONS: Readonly<Record<ChangePlanStatus, readonly ChangePlanStatus[]>> = {
  awaiting_input: ["awaiting_approval", "rejected", "expired"],
  awaiting_approval: ["applied", "rejected", "uncertain", "expired"],
  uncertain: ["applied", "rejected", "manual_review"],
  manual_review: ["applied", "rejected"],
  applied: [],
  rejected: [],
  expired: [],
};

export function canTransition(from: ChangePlanStatus, to: ChangePlanStatus): boolean {
  return ALLOWED_CHANGE_TRANSITIONS[from].includes(to);
}

export const ChangePlanSchema = z.object({
  change_id: z.string().min(1),
  module_id: z.string().regex(MODULE_ID_REGEX),
  module_version: z.string().min(1),
  contract_digest: z.string().regex(/^sha256:[0-9a-f]{16}$/),
  actor_id: z.string().min(1),
  client_id: z.string().min(1),
  site_id: z.string().min(1),
  business_object_key: z.string().min(1),
  status: ChangePlanStatusSchema,
  arguments: z.record(z.unknown()),
  upstream_context: z.record(z.unknown()).default({}),
  snapshot_hash: z.string().min(1),
  idempotent: z.boolean(),
  approval_url: z.string().url().optional(),
  expires_at: z.string().min(1),
  readback: z.record(z.unknown()).nullable().default(null),
  decided_by: z.string().optional(),
  decided_at: z.string().optional(),
  rejection_reason: z.string().optional(),
});
export type ChangePlan = z.infer<typeof ChangePlanSchema>;

export const AuditRecordSchema = z.object({
  audit_id: z.string().min(1),
  event_type: z.enum(["grant_changed", "change_staged", "change_approved", "change_rejected", "kill_switch_changed"]),
  actor_id: z.string().min(1),
  client_id: z.string().optional(),
  site_id: z.string().optional(),
  target_id: z.string().min(1),
  timestamp: z.string().min(1),
  detail: z.record(z.unknown()),
});
export type AuditRecord = z.infer<typeof AuditRecordSchema>;
