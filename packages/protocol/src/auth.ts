import { z } from "zod";
import { MODULE_ID_REGEX } from "./module.js";

export const ScopeActionSchema = z.enum(["read", "stage", "approve"]);
export type ScopeAction = z.infer<typeof ScopeActionSchema>;

export interface ParsedScope {
  moduleId: string;
  action: ScopeAction;
}

export function formatScope(moduleId: string, action: ScopeAction): string {
  return `mod:${moduleId}:${action}`;
}

export function parseScope(scope: string): ParsedScope[] {
  const tokens = scope.trim().split(/\s+/).filter(Boolean);
  const parsed: ParsedScope[] = [];
  for (const token of tokens) {
    const match = /^mod:([a-z0-9-]+\.[a-z0-9-]+\.[a-z0-9-]+):(read|stage|approve)$/.exec(token);
    if (!match) {
      throw new Error(`Invalid scope token: ${token}`);
    }
    parsed.push({
      moduleId: match[1],
      action: match[2] as ScopeAction,
    });
  }
  return parsed;
}

export const AgentJwtClaimsSchema = z
  .object({
    iss: z.string().url(),
    sub: z.string().min(1),
    aud: z.string().regex(/^[a-z0-9-]+$/),
    act: z.object({
      client_id: z.string().min(1),
    }),
    site: z.string().min(1),
    data_scope: z.object({
      site_ids: z.array(z.string().min(1)).min(1),
    }),
    scope: z.string().min(1),
    pe: z.number().int().nonnegative(),
    exp: z.number().int().positive(),
    jti: z.string().min(1),
  })
  .refine((claims) => claims.data_scope.site_ids.includes(claims.site), {
    message: "Active site must be included in data_scope.site_ids",
    path: ["site"],
  })
  .refine(
    (claims) => {
      try {
        const scopes = parseScope(claims.scope);
        return (
          scopes.length > 0 &&
          scopes.every(
            (s) => s.action !== "approve" && s.moduleId.startsWith(`${claims.aud}.`),
          )
        );
      } catch {
        return false;
      }
    },
    {
      message: "Agent JWT scope must target aud system with mod:<aud>.*:<read|stage> and never approve",
      path: ["scope"],
    },
  );
export type AgentJwtClaims = z.infer<typeof AgentJwtClaimsSchema>;

export const GrantSchema = z.object({
  grant_id: z.string().min(1),
  org_node_id: z.string().min(1),
  module_id: z.string().regex(MODULE_ID_REGEX),
  actions: z.array(ScopeActionSchema).min(1),
  site_ids: z.array(z.string().min(1)).min(1),
  granted_by: z.string().min(1),
  granted_at: z.string().min(1),
});
export type Grant = z.infer<typeof GrantSchema>;

export const KillSwitchRuleSchema = z.object({
  rule_id: z.string().min(1),
  scope_type: z.enum(["system", "module", "site"]),
  target_id: z.string().min(1),
  mode: z.enum(["readonly", "disabled"]),
  reason: z.string().min(1),
  created_by: z.string().min(1),
  created_at: z.string().min(1),
});
export type KillSwitchRule = z.infer<typeof KillSwitchRuleSchema>;
