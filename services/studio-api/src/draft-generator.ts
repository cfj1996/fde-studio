import YAML from "yaml";
import { z } from "zod";
import {
  EvalSuiteSchema,
  ModuleKindSchema,
  ModuleMetaSchema,
  RiskLevelSchema,
  UiSpecSchema,
  type EvalSuite,
  type ModuleMeta,
  type UiField,
  type UiSpec,
} from "@fde/protocol";
import { compareEvidencePriority, SourceFactSchema, type SourceFact } from "./facts.js";

export const GenerateDraftInputSchema = z.object({
  systemId: z.string().regex(/^[a-z0-9-]+$/, "systemId must be lowercase alphanumeric/hyphen"),
  domain: z.string().regex(/^[a-z0-9-]+$/, "domain must be lowercase alphanumeric/hyphen"),
  action: z.string().regex(/^[a-z0-9-]+$/, "action must be lowercase alphanumeric/hyphen"),
  title: z.string().min(1),
  kind: ModuleKindSchema,
  owner: z.object({
    fde: z.string().min(1),
    business: z.string().min(1),
  }),
  facts: z.array(SourceFactSchema).default([]),
  keywords: z.array(z.string().min(1)).optional(),
  risk_level: RiskLevelSchema.optional(),
  idempotent: z.boolean().optional(),
  upstream: z.array(z.string().min(1)).optional(),
  downstream: z.array(z.string().min(1)).optional(),
});
export type GenerateDraftInput = z.infer<typeof GenerateDraftInputSchema>;

export interface GeneratedModuleDraft {
  module_id: string;
  moduleMeta: ModuleMeta;
  uiSpec: UiSpec | null;
  evalSuite: EvalSuite;
  evidence_refs: string[];
  files: Record<string, string>;
}

interface FieldInfo {
  name: string;
  type: string;
  required: boolean;
  enumValues?: Array<string | number | boolean>;
  min?: number;
  max?: number;
  maxFrom?: string;
  nullPolicy?: "block_with_alert" | "allow_empty";
  visibleWhen?: { field: string; equals: string | number | boolean };
  description?: string;
  evidenceRefs: string[];
}

function buildFieldMap(facts: SourceFact[]): Map<string, FieldInfo> {
  const sorted = [...facts].sort(compareEvidencePriority);
  const fields = new Map<string, FieldInfo>();

  const ensureField = (name: string): FieldInfo => {
    let existing = fields.get(name);
    if (!existing) {
      existing = {
        name,
        type: "string",
        required: false,
        evidenceRefs: [],
      };
      fields.set(name, existing);
    }
    return existing;
  };

  for (const fact of sorted) {
    if (!fact.subject_key.startsWith("field:")) continue;
    const fieldName = fact.subject_key.slice("field:".length);
    const info = ensureField(fieldName);
    if (!info.evidenceRefs.includes(fact.fact_id)) {
      info.evidenceRefs.push(fact.fact_id);
    }

    if (fact.claim_type === "field_schema" && typeof fact.claim_value === "object" && fact.claim_value !== null) {
      const schema = fact.claim_value as Record<string, unknown>;
      if (typeof schema.type === "string") info.type = schema.type;
      if (Array.isArray(schema.enum)) {
        info.enumValues = schema.enum as Array<string | number | boolean>;
      }
      if (typeof schema.minimum === "number") info.min = schema.minimum;
      if (typeof schema.exclusiveMinimum === "number") {
        info.min = schema.exclusiveMinimum > 0 ? schema.exclusiveMinimum : 0.01;
      }
      if (typeof schema.maximum === "number" && info.max === undefined) {
        info.max = schema.maximum;
      }
      if (typeof schema.description === "string") info.description = schema.description;
    } else if (fact.claim_type === "required" && typeof fact.claim_value === "boolean") {
      // Highest priority fact wins because sorted descending
      if (!info.evidenceRefs.some((id) => id !== fact.fact_id)) {
        info.required = fact.claim_value;
      } else if (info.required === false && fact.evidence_level !== "P4_KB") {
        info.required = fact.claim_value;
      } else if (info.required === false) {
        info.required = fact.claim_value;
      }
    } else if (fact.claim_type === "max_rule") {
      if (typeof fact.claim_value === "string" && fact.claim_value.startsWith("upstream.")) {
        info.maxFrom = fact.claim_value;
      } else if (typeof fact.claim_value === "number" && info.max === undefined) {
        info.max = fact.claim_value;
      }
    } else if (
      fact.claim_type === "null_policy" &&
      (fact.claim_value === "block_with_alert" || fact.claim_value === "allow_empty")
    ) {
      info.nullPolicy = fact.claim_value;
    } else if (
      fact.claim_type === "visible_when" &&
      typeof fact.claim_value === "object" &&
      fact.claim_value !== null
    ) {
      const vw = fact.claim_value as Record<string, unknown>;
      if (
        typeof vw.field === "string" &&
        (typeof vw.equals === "string" ||
          typeof vw.equals === "number" ||
          typeof vw.equals === "boolean")
      ) {
        info.visibleWhen = { field: vw.field, equals: vw.equals };
      }
    }
  }

  // Apply authoritative requiredness from highest priority fact per field
  const seenReq = new Set<string>();
  for (const fact of sorted) {
    if (fact.subject_key.startsWith("field:") && fact.claim_type === "required") {
      const fieldName = fact.subject_key.slice("field:".length);
      if (seenReq.has(fieldName)) continue;
      seenReq.add(fieldName);
      const info = fields.get(fieldName);
      if (info && typeof fact.claim_value === "boolean") {
        info.required = fact.claim_value;
      }
    }
  }

  return fields;
}

function toUiField(info: FieldInfo): UiField {
  let type: UiField["type"] = "text";
  let options: UiField["options"];

  if (info.enumValues && info.enumValues.length > 0) {
    type = info.enumValues.length <= 3 ? "radio" : "select";
    options = info.enumValues.map((v) => ({ label: String(v), value: v }));
  } else if (info.type === "number" || info.type === "integer") {
    type = "number";
  } else if (info.type === "boolean") {
    type = "checkbox";
  }

  const label = info.description && !/[<>]/.test(info.description) ? info.description : info.name;

  return {
    id: info.name,
    label,
    type,
    required: info.required,
    ...(options ? { options } : {}),
    ...(info.min !== undefined ? { min: info.min } : {}),
    ...(info.maxFrom ? { max_from: info.maxFrom } : {}),
    ...(info.nullPolicy ? { null_policy: info.nullPolicy } : {}),
    ...(info.visibleWhen ? { visible_when: info.visibleWhen } : {}),
  };
}

export function generateModuleDraft(rawInput: GenerateDraftInput): GeneratedModuleDraft {
  const input = GenerateDraftInputSchema.parse(rawInput);
  const moduleId = `${input.systemId}.${input.domain}.${input.action}`;
  const sortedFacts = [...input.facts].sort(compareEvidencePriority);
  const evidenceRefs = Array.from(new Set(sortedFacts.map((f) => f.fact_id)));

  // Keywords
  const kwSet = new Set<string>(input.keywords ?? []);
  for (const fact of sortedFacts) {
    if (fact.kind === "keyword" && typeof fact.claim_value === "string") {
      kwSet.add(fact.claim_value);
    }
  }
  if (kwSet.size === 0) {
    kwSet.add(input.title);
    kwSet.add(input.action);
  }

  const fieldMap = buildFieldMap(sortedFacts);
  const responseFields = sortedFacts
    .filter((f) => f.kind === "response_field" && f.claim_type === "field_schema")
    .map((f) => f.claim_value as Record<string, unknown>);

  // Endpoint fact
  const endpointFact = sortedFacts.find((f) => f.kind === "api_endpoint");
  const endpointClaim = (endpointFact?.claim_value as Record<string, unknown> | undefined) ?? {};
  const method =
    typeof endpointClaim.method === "string"
      ? endpointClaim.method.toLowerCase()
      : input.kind === "mutation"
        ? "post"
        : "get";
  const endpointPath =
    typeof endpointClaim.path === "string"
      ? endpointClaim.path
      : `/api/${input.systemId}/${input.domain}/${input.action}`;
  const operationId =
    typeof endpointClaim.operationId === "string"
      ? endpointClaim.operationId
      : `${input.domain}_${input.action}`.replace(/-/g, "_");

  const riskLevel = input.risk_level ?? (input.kind === "mutation" ? "high" : "low");
  const idempotent = input.idempotent ?? input.kind === "read";

  // 1. module.json (validated by ModuleMetaSchema)
  const moduleMeta = ModuleMetaSchema.parse({
    module_id: moduleId,
    title: input.title,
    kind: input.kind,
    version: "0.1.0",
    status: "draft",
    owner: input.owner,
    actions: input.kind === "mutation" ? ["stage"] : ["read"],
    keywords: Array.from(kwSet),
    unauthorized_policy: "explain",
    data_scope_dimension: "site",
    pii_fields: [],
    idempotent,
    risk_level: riskLevel,
    ...(input.kind === "mutation"
      ? { risk_notice: `请核对${input.title}变更内容，确认后将执行写入操作。` }
      : {}),
    upstream: input.upstream ?? [],
    downstream: input.downstream ?? [],
    evidence_refs: evidenceRefs,
  });

  // 2. contract.yaml
  const reqProperties: Record<string, Record<string, unknown>> = {};
  const reqRequired: string[] = [];
  for (const field of fieldMap.values()) {
    reqProperties[field.name] = {
      type: field.type,
      ...(field.enumValues ? { enum: field.enumValues } : {}),
      ...(field.min !== undefined ? { minimum: field.min } : {}),
      ...(field.max !== undefined ? { maximum: field.max } : {}),
      ...(field.description ? { description: field.description } : {}),
    };
    if (field.required) reqRequired.push(field.name);
  }

  const respProperties: Record<string, Record<string, unknown>> = {};
  for (const rf of responseFields) {
    if (typeof rf.name === "string") {
      respProperties[rf.name] = {
        type: typeof rf.type === "string" ? rf.type : "string",
      };
    }
  }
  if (Object.keys(respProperties).length === 0) {
    respProperties.result_id = { type: "string" };
    respProperties.status = { type: "string" };
  }

  const contractObj: Record<string, unknown> = {
    openapi: "3.1.0",
    info: {
      title: input.title,
      version: "0.1.0",
    },
    "x-fde": {
      module_id: moduleId,
      action: input.kind === "mutation" ? "stage" : "read",
      evidence_refs: evidenceRefs,
      ...(input.kind === "mutation"
        ? {
            readback: {
              method: "GET",
              path: `${endpointPath}/status`,
              response_schema: {
                type: "object",
                properties: respProperties,
              },
            },
          }
        : {}),
    },
    paths: {
      [endpointPath]: {
        [method]: {
          operationId,
          ...(input.kind === "mutation"
            ? {
                requestBody: {
                  required: true,
                  content: {
                    "application/json": {
                      schema: {
                        type: "object",
                        required: reqRequired,
                        properties: reqProperties,
                      },
                    },
                  },
                },
              }
            : {}),
          responses: {
            "200": {
              description: "Success",
              content: {
                "application/json": {
                  schema: {
                    type: "object",
                    properties: respProperties,
                  },
                },
              },
            },
          },
        },
      },
    },
  };
  const contractYaml = YAML.stringify(contractObj);

  // 3. ui-spec.json (validated by UiSpecSchema for mutations)
  let uiSpec: UiSpec | null = null;
  if (input.kind === "mutation") {
    const uiFields: UiField[] = Array.from(fieldMap.values()).map(toUiField);
    if (uiFields.length === 0) {
      uiFields.push({
        id: "target_id",
        label: "业务单号",
        type: "text",
        required: true,
      });
    }

    const diffFields = uiFields.map((f) => f.id);
    const truthBindings = Object.keys(respProperties).map((k) => `readback.${k}`);

    uiSpec = UiSpecSchema.parse({
      spec_version: "1.0.0",
      module_id: moduleId,
      targets: {
        native_react: true,
        hosted_web: true,
        text_fallback: true,
      },
      views: {
        input_form: {
          component: "SeseForm",
          title: `发起${input.title}`,
          fields: uiFields,
        },
        approval_card: {
          component: "ApprovalCard",
          title: `请确认${input.title}变更`,
          diff_fields: diffFields,
          risk_notice: moduleMeta.risk_notice ?? `确认后将执行${input.title}，请谨慎核对。`,
        },
        result_card: {
          component: "InfoCard",
          title: `${input.title}处理结果`,
          truth_bindings: truthBindings,
        },
        text_fallback: {
          prompt_template: `请打开${input.title}表单与审批页完成操作：{{approval_url}}`,
          approval_link_template: `请核对${input.title}变更后点击确认链接（10分钟内有效）：{{approval_url}}`,
        },
      },
    });
  }

  // 4. guide.md
  const businessRules = sortedFacts.filter(
    (f) => f.kind === "business_rule" || f.kind === "null_semantics" || f.kind === "conditional_rule",
  );
  const guideLines: string[] = [
    `# ${input.title}（\`${moduleId}\`）`,
    "",
    `- 状态：\`draft\`（需经 FDE 人工复核后方可进入门禁）`,
    `- 类型：\`${input.kind}\``,
    `- 负责人：FDE \`${input.owner.fde}\` / 业务 \`${input.owner.business}\``,
    "",
    "## 业务规则与约束",
    "",
  ];
  if (businessRules.length > 0) {
    for (const rule of businessRules) {
      guideLines.push(`- ${rule.summary}（证据：\`${rule.fact_id}\`，来源：\`${rule.source_ref}\`）`);
    }
  } else {
    guideLines.push("- 请补充业务前置条件、空值语义与边界约束。");
  }

  guideLines.push("", "## 证据出处（evidence_refs）", "");
  if (sortedFacts.length > 0) {
    guideLines.push("| fact_id | 证据等级 | 类型 | 出处 | 摘要 |");
    guideLines.push("| :--- | :--- | :--- | :--- | :--- |");
    for (const f of sortedFacts) {
      guideLines.push(
        `| \`${f.fact_id}\` | \`${f.evidence_level}\` | \`${f.kind}\` | \`${f.source_ref}\` | ${f.summary.replace(/\|/g, "\\|")} |`,
      );
    }
  } else {
    guideLines.push("暂无绑定证据，请导入 OpenAPI 或知识库文档。");
  }
  const guideMd = `${guideLines.join("\n")}\n`;

  // 5. evals/<action>.eval.json (validated by EvalSuiteSchema)
  const evalSuite = EvalSuiteSchema.parse({
    module_id: moduleId,
    cases: [
      {
        id: `${input.action}-unauthorized`,
        name: "unauthorized_actor_is_explained",
        user_utterance: `帮我执行${input.title}`,
        actor_role: "clerk",
        site_id: "site_001",
        granted_scopes: [],
        expected_outcome: "unauthorized_explain",
        notes: "Generated draft case: actor without required scope receives explanation.",
      },
      {
        id: `${input.action}-authorized-happy-path`,
        name: "authorized_actor_completes_flow",
        user_utterance: `请帮我处理${input.title}`,
        actor_role: "manager",
        site_id: "site_001",
        granted_scopes: [`mod:${moduleId}:${input.kind === "mutation" ? "stage" : "read"}`],
        expected_outcome: input.kind === "mutation" ? "applied" : "matched",
        ...(input.upstream && input.upstream.length > 0 ? { expected_upstreams: input.upstream } : {}),
        notes: "Generated draft case: authorized actor completes standard workflow.",
      },
    ],
  });

  const files: Record<string, string> = {
    "module.json": `${JSON.stringify(moduleMeta, null, 2)}\n`,
    "contract.yaml": contractYaml,
    "guide.md": guideMd,
    [`evals/${input.action}.eval.json`]: `${JSON.stringify(evalSuite, null, 2)}\n`,
  };
  if (uiSpec) {
    files["ui-spec.json"] = `${JSON.stringify(uiSpec, null, 2)}\n`;
  }

  return {
    module_id: moduleId,
    moduleMeta,
    uiSpec,
    evalSuite,
    evidence_refs: evidenceRefs,
    files,
  };
}
