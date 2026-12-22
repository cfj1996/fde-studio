import YAML from "yaml";
import { stableId, type SourceFact } from "./facts.js";

const HTTP_METHODS = new Set(["get", "post", "put", "patch", "delete", "head", "options"]);

interface JsonSchemaLike {
  type?: string;
  required?: string[];
  properties?: Record<string, JsonSchemaLike>;
  enum?: Array<string | number | boolean>;
  minimum?: number;
  maximum?: number;
  exclusiveMinimum?: number;
  default?: unknown;
  description?: string;
  items?: JsonSchemaLike;
}

function nowIso(): string {
  return new Date().toISOString();
}

function tryParseJson(raw: unknown): Record<string, unknown> | null {
  if (typeof raw === "object" && raw !== null) {
    return raw as Record<string, unknown>;
  }
  if (typeof raw === "string") {
    try {
      const parsed = JSON.parse(raw);
      if (typeof parsed === "object" && parsed !== null) {
        return parsed as Record<string, unknown>;
      }
    } catch {
      return null;
    }
  }
  return null;
}

function extractSchemaFieldFacts(
  schema: JsonSchemaLike | undefined,
  kind: "request_field" | "response_field",
  sourceRef: string,
  endpointRef: string,
  capturedAt: string,
): SourceFact[] {
  const facts: SourceFact[] = [];
  if (!schema || typeof schema !== "object") return facts;

  const props = schema.properties;
  if (!props || typeof props !== "object") return facts;

  const requiredSet = new Set(Array.isArray(schema.required) ? schema.required : []);
  const prefix = kind === "request_field" ? "field" : "response_field";

  for (const [fieldName, propSchema] of Object.entries(props)) {
    if (!propSchema || typeof propSchema !== "object") continue;

    const fieldType = propSchema.type ?? "string";
    const schemaClaim: Record<string, unknown> = {
      name: fieldName,
      type: fieldType,
      ...(propSchema.enum ? { enum: propSchema.enum } : {}),
      ...(propSchema.minimum !== undefined ? { minimum: propSchema.minimum } : {}),
      ...(propSchema.exclusiveMinimum !== undefined
        ? { exclusiveMinimum: propSchema.exclusiveMinimum }
        : {}),
      ...(propSchema.maximum !== undefined ? { maximum: propSchema.maximum } : {}),
      ...(propSchema.default !== undefined ? { default: propSchema.default } : {}),
      ...(propSchema.description ? { description: propSchema.description } : {}),
    };

    facts.push({
      fact_id: stableId("fact", `${sourceRef}|${endpointRef}|${prefix}:${fieldName}|field_schema`),
      kind,
      subject_key: `${prefix}:${fieldName}`,
      claim_type: "field_schema",
      claim_value: schemaClaim,
      evidence_level: "P3_API_SPEC",
      source_ref: `${sourceRef}#${endpointRef}.${fieldName}`,
      summary: `${kind === "request_field" ? "Request" : "Response"} field '${fieldName}' (${fieldType})`,
      captured_at: capturedAt,
      metadata: { endpoint: endpointRef, field_name: fieldName },
    });

    if (kind === "request_field") {
      const isRequired = requiredSet.has(fieldName);
      facts.push({
        fact_id: stableId("fact", `${sourceRef}|${endpointRef}|field:${fieldName}|required`),
        kind: "request_field",
        subject_key: `field:${fieldName}`,
        claim_type: "required",
        claim_value: isRequired,
        evidence_level: "P3_API_SPEC",
        source_ref: `${sourceRef}#${endpointRef}.${fieldName}`,
        summary: `OpenAPI declares '${fieldName}' as ${isRequired ? "required" : "optional"}`,
        captured_at: capturedAt,
        metadata: { endpoint: endpointRef, field_name: fieldName },
      });

      if (propSchema.maximum !== undefined) {
        facts.push({
          fact_id: stableId("fact", `${sourceRef}|${endpointRef}|field:${fieldName}|max_rule`),
          kind: "request_field",
          subject_key: `field:${fieldName}`,
          claim_type: "max_rule",
          claim_value: propSchema.maximum,
          evidence_level: "P3_API_SPEC",
          source_ref: `${sourceRef}#${endpointRef}.${fieldName}`,
          summary: `OpenAPI declares max value ${propSchema.maximum} for '${fieldName}'`,
          captured_at: capturedAt,
          metadata: { endpoint: endpointRef, field_name: fieldName },
        });
      }
    }
  }

  return facts;
}

/**
 * Parses JSON or YAML OpenAPI 3.x or YApi-like endpoint definitions and extracts
 * api_endpoint, request_field, and response_field facts with P3_API_SPEC evidence level.
 */
export function importOpenApiSpec(content: string, sourceRef: string): SourceFact[] {
  const trimmed = content.trim();
  if (!trimmed) {
    throw new Error("OpenAPI content must not be empty");
  }

  let doc: unknown;
  try {
    doc = YAML.parse(trimmed);
  } catch (err) {
    throw new Error(
      `Failed to parse OpenAPI JSON/YAML: ${err instanceof Error ? err.message : String(err)}`,
    );
  }

  if (!doc || typeof doc !== "object") {
    throw new Error("OpenAPI document must be a JSON/YAML object or array");
  }

  const capturedAt = nowIso();
  const facts: SourceFact[] = [];

  // Case 1: OpenAPI 3.x document with `paths`
  const record = doc as Record<string, unknown>;
  if (record.paths && typeof record.paths === "object" && !Array.isArray(record.paths)) {
    const paths = record.paths as Record<string, Record<string, unknown>>;
    for (const [routePath, pathItem] of Object.entries(paths)) {
      if (!pathItem || typeof pathItem !== "object") continue;

      for (const [methodKey, rawOp] of Object.entries(pathItem)) {
        if (!HTTP_METHODS.has(methodKey.toLowerCase())) continue;
        if (!rawOp || typeof rawOp !== "object") continue;

        const method = methodKey.toUpperCase();
        const op = rawOp as Record<string, unknown>;
        const operationId = typeof op.operationId === "string" ? op.operationId : undefined;
        const summary = typeof op.summary === "string" ? op.summary : undefined;
        const endpointRef = `${method}:${routePath}`;

        facts.push({
          fact_id: stableId("fact", `${sourceRef}|endpoint:${endpointRef}`),
          kind: "api_endpoint",
          subject_key: `endpoint:${endpointRef}`,
          claim_type: "endpoint",
          claim_value: {
            method,
            path: routePath,
            ...(operationId ? { operationId } : {}),
            ...(summary ? { summary } : {}),
          },
          evidence_level: "P3_API_SPEC",
          source_ref: `${sourceRef}#${endpointRef}`,
          summary: `Endpoint ${method} ${routePath}${summary ? ` (${summary})` : ""}`,
          captured_at: capturedAt,
        });

        // Query/path parameters
        if (Array.isArray(op.parameters)) {
          for (const rawParam of op.parameters) {
            if (!rawParam || typeof rawParam !== "object") continue;
            const param = rawParam as Record<string, unknown>;
            const name = typeof param.name === "string" ? param.name : "";
            if (!name) continue;
            const paramSchema = (param.schema as JsonSchemaLike | undefined) ?? { type: "string" };
            const isRequired = Boolean(param.required);

            facts.push({
              fact_id: stableId("fact", `${sourceRef}|${endpointRef}|field:${name}|field_schema`),
              kind: "request_field",
              subject_key: `field:${name}`,
              claim_type: "field_schema",
              claim_value: {
                name,
                type: paramSchema.type ?? "string",
                in: param.in ?? "query",
                ...(paramSchema.enum ? { enum: paramSchema.enum } : {}),
              },
              evidence_level: "P3_API_SPEC",
              source_ref: `${sourceRef}#${endpointRef}.param.${name}`,
              summary: `Request parameter '${name}' (${paramSchema.type ?? "string"})`,
              captured_at: capturedAt,
              metadata: { endpoint: endpointRef, field_name: name },
            });

            facts.push({
              fact_id: stableId("fact", `${sourceRef}|${endpointRef}|field:${name}|required`),
              kind: "request_field",
              subject_key: `field:${name}`,
              claim_type: "required",
              claim_value: isRequired,
              evidence_level: "P3_API_SPEC",
              source_ref: `${sourceRef}#${endpointRef}.param.${name}`,
              summary: `OpenAPI declares parameter '${name}' as ${isRequired ? "required" : "optional"}`,
              captured_at: capturedAt,
              metadata: { endpoint: endpointRef, field_name: name },
            });
          }
        }

        // Request body schema
        const reqBody = op.requestBody as Record<string, unknown> | undefined;
        const reqContent = reqBody?.content as Record<string, Record<string, unknown>> | undefined;
        const reqJsonSchema = reqContent?.["application/json"]?.schema as
          | JsonSchemaLike
          | undefined;
        if (reqJsonSchema) {
          facts.push(
            ...extractSchemaFieldFacts(
              reqJsonSchema,
              "request_field",
              sourceRef,
              endpointRef,
              capturedAt,
            ),
          );
        }

        // 200 / 201 response schema
        const responses = op.responses as Record<string, Record<string, unknown>> | undefined;
        const okResp = responses?.["200"] ?? responses?.["201"];
        const respContent = okResp?.content as Record<string, Record<string, unknown>> | undefined;
        const respJsonSchema = respContent?.["application/json"]?.schema as
          | JsonSchemaLike
          | undefined;
        if (respJsonSchema) {
          facts.push(
            ...extractSchemaFieldFacts(
              respJsonSchema,
              "response_field",
              sourceRef,
              endpointRef,
              capturedAt,
            ),
          );
        }
      }
    }
    return facts;
  }

  // Case 2: YApi-like endpoint object or array of endpoint objects
  const yapiItems = Array.isArray(doc) ? doc : [record];
  for (const item of yapiItems) {
    if (!item || typeof item !== "object") continue;
    const ep = item as Record<string, unknown>;
    if (typeof ep.path !== "string" || typeof ep.method !== "string") continue;

    const method = ep.method.toUpperCase();
    const routePath = ep.path;
    const summary = typeof ep.title === "string" ? ep.title : undefined;
    const endpointRef = `${method}:${routePath}`;

    facts.push({
      fact_id: stableId("fact", `${sourceRef}|endpoint:${endpointRef}`),
      kind: "api_endpoint",
      subject_key: `endpoint:${endpointRef}`,
      claim_type: "endpoint",
      claim_value: {
        method,
        path: routePath,
        ...(summary ? { summary } : {}),
      },
      evidence_level: "P3_API_SPEC",
      source_ref: `${sourceRef}#${endpointRef}`,
      summary: `YApi endpoint ${method} ${routePath}${summary ? ` (${summary})` : ""}`,
      captured_at: capturedAt,
    });

    const reqSchema = tryParseJson(ep.req_body_other) as JsonSchemaLike | null;
    if (reqSchema) {
      facts.push(
        ...extractSchemaFieldFacts(reqSchema, "request_field", sourceRef, endpointRef, capturedAt),
      );
    }

    const resSchema = tryParseJson(ep.res_body) as JsonSchemaLike | null;
    if (resSchema) {
      facts.push(
        ...extractSchemaFieldFacts(resSchema, "response_field", sourceRef, endpointRef, capturedAt),
      );
    }
  }

  if (facts.length === 0) {
    throw new Error("No OpenAPI 3.x paths or YApi endpoints found in document");
  }

  return facts;
}

function extractBacktickTokens(line: string): string[] {
  const tokens: string[] = [];
  const regex = /`([^`]+)`/g;
  let match: RegExpExecArray | null;
  while ((match = regex.exec(line)) !== null) {
    tokens.push(match[1].trim());
  }
  return tokens;
}

/**
 * Extracts business rules, null semantics, conditional field rules, requiredness/max rules,
 * and keywords from a business knowledge base markdown document (evidence_level: P4_KB).
 */
export function importKnowledgeDoc(markdown: string, sourceRef: string): SourceFact[] {
  const trimmed = markdown.trim();
  if (!trimmed) {
    throw new Error("Knowledge doc markdown must not be empty");
  }

  const capturedAt = nowIso();
  const facts: SourceFact[] = [];
  const lines = markdown.split(/\r?\n/);

  for (let i = 0; i < lines.length; i++) {
    const rawLine = lines[i];
    const lineNo = i + 1;
    const line = rawLine.trim();
    if (!line || line.startsWith("#")) continue;

    const cleanLine = line.replace(/^[-*+]\s+/, "").replace(/^\d+\.\s+/, "").trim();
    if (!cleanLine) continue;

    const lineRef = `${sourceRef}#L${lineNo}`;
    const tokens = extractBacktickTokens(cleanLine);

    // 1. Keywords line: e.g. "关键词：退款、部分退款、全额退款" or "keywords: refund, partial"
    const kwMatch = /^(?:关键词|keywords?)\s*[:：]\s*(.+)$/i.exec(cleanLine);
    if (kwMatch) {
      const keywords = kwMatch[1]
        .split(/[,，、;；]+/)
        .map((k) => k.trim())
        .filter(Boolean);
      for (const kw of keywords) {
        facts.push({
          fact_id: stableId("fact", `${lineRef}|keyword:${kw}`),
          kind: "keyword",
          subject_key: `keyword:${kw}`,
          claim_type: "keyword",
          claim_value: kw,
          evidence_level: "P4_KB",
          source_ref: lineRef,
          summary: `Keyword '${kw}' from knowledge doc`,
          captured_at: capturedAt,
        });
      }
      continue;
    }

    // 2. Null semantics: mentions null / 空值 / 未核实 / 不能当成 0 / block_with_alert
    if (/(?:\bnull\b|空值|未核实|不能当成\s*0|block_with_alert)/i.test(cleanLine)) {
      const targetField =
        tokens.find((t) => /^[a-z][a-z0-9_]*$/.test(t) && t !== "null" && t !== "block_with_alert") ??
        null;
      const subjectKey = targetField ? `field:${targetField}` : "rule:null_semantics";
      facts.push({
        fact_id: stableId("fact", `${lineRef}|${subjectKey}|null_policy`),
        kind: "null_semantics",
        subject_key: subjectKey,
        claim_type: "null_policy",
        claim_value: "block_with_alert",
        evidence_level: "P4_KB",
        source_ref: lineRef,
        summary: cleanLine,
        captured_at: capturedAt,
        metadata: targetField ? { field_name: targetField } : undefined,
      });
    }

    // 3. Conditional visibility rule (visible_when)
    // Patterns:
    //   - 当 `refund_mode` 为 `partial` 时显示 `refund_amount`
    //   - `refund_amount` visible_when `refund_mode` = `partial`
    //   - `refund_amount` visible_when `refund_mode=partial`
    let matchedConditional = false;
    const cnCond =
      /当\s*`([a-z0-9_]+)`\s*(?:为|等于|=)\s*`([^`]+)`\s*时.*?(?:显示|可见|填写)\s*`([a-z0-9_]+)`/i.exec(
        cleanLine,
      );
    if (cnCond) {
      const [, condField, condValue, targetField] = cnCond;
      facts.push({
        fact_id: stableId("fact", `${lineRef}|field:${targetField}|visible_when`),
        kind: "conditional_rule",
        subject_key: `field:${targetField}`,
        claim_type: "visible_when",
        claim_value: { field: condField, equals: condValue },
        evidence_level: "P4_KB",
        source_ref: lineRef,
        summary: cleanLine,
        captured_at: capturedAt,
        metadata: { field_name: targetField },
      });
      matchedConditional = true;
    }

    const enCond =
      /`([a-z0-9_]+)`\s+visible_when\s+`([a-z0-9_]+)\s*=\s*([^`]+)`/i.exec(cleanLine) ??
      /`([a-z0-9_]+)`\s+visible_when\s+`([a-z0-9_]+)`\s*=\s*`([^`]+)`/i.exec(cleanLine);
    if (!matchedConditional && enCond) {
      const [, targetField, condField, condValue] = enCond;
      facts.push({
        fact_id: stableId("fact", `${lineRef}|field:${targetField}|visible_when`),
        kind: "conditional_rule",
        subject_key: `field:${targetField}`,
        claim_type: "visible_when",
        claim_value: { field: condField, equals: condValue.trim() },
        evidence_level: "P4_KB",
        source_ref: lineRef,
        summary: cleanLine,
        captured_at: capturedAt,
        metadata: { field_name: targetField },
      });
      matchedConditional = true;
    }

    // 4. Field requiredness claim (enables conflict detection with OpenAPI P3_API_SPEC)
    const fieldToken = tokens.find(
      (t) => /^[a-z][a-z0-9_]*$/.test(t) && t !== "null" && t !== "block_with_alert",
    );
    if (fieldToken && !matchedConditional) {
      const saysOptional = /(?:非必填|可选|选填|\boptional\b)/i.test(cleanLine);
      const saysRequired = !saysOptional && /(?:必填|必须填写|必传|\brequired\b)/i.test(cleanLine);

      if (saysOptional || saysRequired) {
        facts.push({
          fact_id: stableId("fact", `${lineRef}|field:${fieldToken}|required`),
          kind: "business_rule",
          subject_key: `field:${fieldToken}`,
          claim_type: "required",
          claim_value: saysRequired,
          evidence_level: "P4_KB",
          source_ref: lineRef,
          summary: cleanLine,
          captured_at: capturedAt,
          metadata: { field_name: fieldToken },
        });
      }

      // 5. Field max_rule claim (numeric cap or upstream binding)
      const upstreamBinding = tokens.find((t) => t.startsWith("upstream."));
      const numericMax = /(?:上限|最大(?:值|金额)?|不超过|\bmax(?:imum)?\b)\s*(?:为|是|:|：|<=|=)?\s*(\d+(?:\.\d+)?)/i.exec(
        cleanLine,
      );
      if (upstreamBinding && /(?:上限|最大|不超过|\bmax\b)/i.test(cleanLine)) {
        facts.push({
          fact_id: stableId("fact", `${lineRef}|field:${fieldToken}|max_rule`),
          kind: "business_rule",
          subject_key: `field:${fieldToken}`,
          claim_type: "max_rule",
          claim_value: upstreamBinding,
          evidence_level: "P4_KB",
          source_ref: lineRef,
          summary: cleanLine,
          captured_at: capturedAt,
          metadata: { field_name: fieldToken },
        });
      } else if (numericMax) {
        facts.push({
          fact_id: stableId("fact", `${lineRef}|field:${fieldToken}|max_rule`),
          kind: "business_rule",
          subject_key: `field:${fieldToken}`,
          claim_type: "max_rule",
          claim_value: Number(numericMax[1]),
          evidence_level: "P4_KB",
          source_ref: lineRef,
          summary: cleanLine,
          captured_at: capturedAt,
          metadata: { field_name: fieldToken },
        });
      }
    }

    // 6. General business rule for bulleted or numbered lines
    if (/^[-*+]\s+/.test(line) || /^\d+\.\s+/.test(line)) {
      facts.push({
        fact_id: stableId("fact", `${lineRef}|rule:${cleanLine}`),
        kind: "business_rule",
        subject_key: `rule:${stableId("r", cleanLine)}`,
        claim_type: "business_rule",
        claim_value: cleanLine,
        evidence_level: "P4_KB",
        source_ref: lineRef,
        summary: cleanLine,
        captured_at: capturedAt,
      });
    }
  }

  return facts;
}
