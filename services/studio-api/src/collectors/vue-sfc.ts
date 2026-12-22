import { parse as parseSfc } from "@vue/compiler-sfc";
import { stableId, type SourceFact } from "../facts.js";

function nowIso(): string {
  return new Date().toISOString();
}

function lineNumberAt(source: string, index: number): number {
  let line = 1;
  for (let i = 0; i < index && i < source.length; i++) {
    if (source[i] === "\n") line++;
  }
  return line;
}

function extractStringLiterals(expr: string): string[] {
  const results: string[] = [];
  const regex = /['"`]([^'"`]+)['"`]/g;
  let match: RegExpExecArray | null;
  while ((match = regex.exec(expr)) !== null) {
    results.push(match[1]);
  }
  return results;
}

function parseVisibilityCondition(
  expr: string,
): { field: string; equals: string | number | boolean } | null {
  // Match e.g. `form.refund_mode === 'partial'` or `refund_mode == "partial"`
  const strMatch = /(?:[A-Za-z0-9_$.]+\.)?([A-Za-z_][A-Za-z0-9_]*)\s*={2,3}\s*['"]([^'"]+)['"]/.exec(
    expr,
  );
  if (strMatch) {
    return { field: strMatch[1], equals: strMatch[2] };
  }

  // Match boolean equality e.g. `form.is_partial === true`
  const boolMatch = /(?:[A-Za-z0-9_$.]+\.)?([A-Za-z_][A-Za-z0-9_]*)\s*={2,3}\s*(true|false)\b/.exec(
    expr,
  );
  if (boolMatch) {
    return { field: boolMatch[1], equals: boolMatch[2] === "true" };
  }

  // Match numeric equality e.g. `form.type === 2`
  const numMatch = /(?:[A-Za-z0-9_$.]+\.)?([A-Za-z_][A-Za-z0-9_]*)\s*={2,3}\s*(-?\d+(?:\.\d+)?)\b/.exec(
    expr,
  );
  if (numMatch) {
    return { field: numMatch[1], equals: Number(numMatch[2]) };
  }

  return null;
}

interface VueAstNodeLike {
  type?: number;
  tag?: string;
  props?: Array<{
    type?: number;
    name?: string;
    value?: { content?: string };
    exp?: { content?: string };
    arg?: { content?: string };
    loc?: { start?: { line?: number } };
  }>;
  children?: VueAstNodeLike[];
  loc?: { start?: { line?: number } };
}

function walkTemplateAst(
  node: VueAstNodeLike,
  sourceRef: string,
  capturedAt: string,
  facts: SourceFact[],
): void {
  const props = node.props ?? [];

  // 1. Extract v-permission / v-perm directives on any element
  for (const prop of props) {
    // DirectiveNode has type === 7 in @vue/compiler-core
    if (prop.type === 7 && (prop.name === "permission" || prop.name === "perm")) {
      const rawExp = prop.exp?.content?.trim() ?? "";
      const perms = extractStringLiterals(rawExp);
      const effectivePerms = perms.length > 0 ? perms : rawExp ? [rawExp] : [];
      const lineNo = prop.loc?.start?.line ?? node.loc?.start?.line ?? 1;

      for (const perm of effectivePerms) {
        facts.push({
          fact_id: stableId("fact", `${sourceRef}|L${lineNo}|permission:${perm}`),
          kind: "permission",
          subject_key: `permission:${perm}`,
          claim_type: "permission",
          claim_value: {
            permission: perm,
            directive: `v-${prop.name}`,
            element: node.tag ?? "unknown",
          },
          evidence_level: "P2_SOURCE_AST",
          source_ref: `${sourceRef}#L${lineNo}`,
          summary: `Vue template <${node.tag ?? "element"}> requires permission '${perm}' via v-${prop.name}`,
          captured_at: capturedAt,
          metadata: { directive: `v-${prop.name}`, element: node.tag },
        });
      }
    }
  }

  // 2. Extract conditional visibility (v-if / v-show) on <el-form-item prop="...">
  if (node.tag === "el-form-item" || node.tag === "ElFormItem") {
    const propAttr = props.find((p) => p.type === 6 && p.name === "prop");
    const targetField = propAttr?.value?.content?.trim();

    if (targetField) {
      const condDir = props.find(
        (p) => p.type === 7 && (p.name === "if" || p.name === "show"),
      );
      const rawCond = condDir?.exp?.content?.trim();
      if (rawCond) {
        const parsedCond = parseVisibilityCondition(rawCond);
        if (parsedCond) {
          const lineNo = condDir?.loc?.start?.line ?? node.loc?.start?.line ?? 1;
          facts.push({
            fact_id: stableId("fact", `${sourceRef}|L${lineNo}|field:${targetField}|visible_when`),
            kind: "conditional_rule",
            subject_key: `field:${targetField}`,
            claim_type: "visible_when",
            claim_value: parsedCond,
            evidence_level: "P2_SOURCE_AST",
            source_ref: `${sourceRef}#L${lineNo}`,
            summary: `Vue <el-form-item prop="${targetField}"> is visible when ${parsedCond.field} === ${JSON.stringify(parsedCond.equals)}`,
            captured_at: capturedAt,
            metadata: {
              field_name: targetField,
              directive: `v-${condDir?.name ?? "if"}`,
              raw_expression: rawCond,
            },
          });
        }
      }
    }
  }

  if (Array.isArray(node.children)) {
    for (const child of node.children) {
      walkTemplateAst(child, sourceRef, capturedAt, facts);
    }
  }
}

function findMatchingBracket(source: string, openIdx: number, openCh: string, closeCh: string): number {
  let depth = 0;
  let inSingle = false;
  let inDouble = false;
  let inTemplate = false;

  for (let i = openIdx; i < source.length; i++) {
    const ch = source[i];
    if (inSingle) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === "'") inSingle = false;
      continue;
    }
    if (inDouble) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === '"') inDouble = false;
      continue;
    }
    if (inTemplate) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === "`") inTemplate = false;
      continue;
    }

    if (ch === "'") inSingle = true;
    else if (ch === '"') inDouble = true;
    else if (ch === "`") inTemplate = true;
    else if (ch === openCh) depth++;
    else if (ch === closeCh) {
      depth--;
      if (depth === 0) return i;
    }
  }

  return source.length - 1;
}

function extractScriptFacts(
  scriptContent: string,
  scriptStartLine: number,
  sourceRef: string,
  capturedAt: string,
  facts: SourceFact[],
): void {
  // 1. Extract el-form validation rules: `fieldName: [ { required: true, min: ..., max: ... } ]`
  const ruleArrayRegex = /['"]?([A-Za-z_][A-Za-z0-9_]*)['"]?\s*:\s*\[/g;
  let match: RegExpExecArray | null;
  while ((match = ruleArrayRegex.exec(scriptContent)) !== null) {
    const fieldName = match[1];
    // Skip non-field router/config keys
    if (["children", "routes", "permissions", "roles", "components", "items"].includes(fieldName)) {
      continue;
    }
    const openBracket = match.index + match[0].length - 1;
    const closeBracket = findMatchingBracket(scriptContent, openBracket, "[", "]");
    const arrayBody = scriptContent.slice(openBracket + 1, closeBracket);

    // Must look like an el-form validation rule object array
    if (!/\b(required|min|max|trigger|validator|message)\s*:/.test(arrayBody)) {
      continue;
    }

    const absLine = scriptStartLine + lineNumberAt(scriptContent, match.index) - 1;

    const reqMatch = /\brequired\s*:\s*(true|false)\b/.exec(arrayBody);
    if (reqMatch) {
      const isRequired = reqMatch[1] === "true";
      facts.push({
        fact_id: stableId("fact", `${sourceRef}|L${absLine}|field:${fieldName}|required`),
        kind: "form_rule",
        subject_key: `field:${fieldName}`,
        claim_type: "required",
        claim_value: isRequired,
        evidence_level: "P2_SOURCE_AST",
        source_ref: `${sourceRef}#L${absLine}`,
        summary: `Vue el-form rules mark '${fieldName}' as ${isRequired ? "required" : "optional"}`,
        captured_at: capturedAt,
        metadata: { field_name: fieldName },
      });
    }

    const minMatch = /\bmin\s*:\s*(-?\d+(?:\.\d+)?)\b/.exec(arrayBody);
    if (minMatch) {
      const minVal = Number(minMatch[1]);
      facts.push({
        fact_id: stableId("fact", `${sourceRef}|L${absLine}|field:${fieldName}|min_rule`),
        kind: "form_rule",
        subject_key: `field:${fieldName}`,
        claim_type: "min_rule",
        claim_value: minVal,
        evidence_level: "P2_SOURCE_AST",
        source_ref: `${sourceRef}#L${absLine}`,
        summary: `Vue el-form rules enforce minimum ${minVal} on '${fieldName}'`,
        captured_at: capturedAt,
        metadata: { field_name: fieldName },
      });
    }

    const maxMatch = /\bmax\s*:\s*(-?\d+(?:\.\d+)?)\b/.exec(arrayBody);
    if (maxMatch) {
      const maxVal = Number(maxMatch[1]);
      facts.push({
        fact_id: stableId("fact", `${sourceRef}|L${absLine}|field:${fieldName}|max_rule`),
        kind: "form_rule",
        subject_key: `field:${fieldName}`,
        claim_type: "max_rule",
        claim_value: maxVal,
        evidence_level: "P2_SOURCE_AST",
        source_ref: `${sourceRef}#L${absLine}`,
        summary: `Vue el-form rules enforce maximum ${maxVal} on '${fieldName}'`,
        captured_at: capturedAt,
        metadata: { field_name: fieldName },
      });
    }
  }

  // 2. Extract API calls: request.post('/micro/...'), axios.get('/api/...'), etc.
  const seenEndpoints = new Set<string>();
  const shorthandApiRegex =
    /\b(?:request|axios|http|api|client)\.(get|post|put|delete|patch)\s*(?:<[^>]*>)?\s*\(\s*['"`]([^'"`]+)['"`]/gi;
  while ((match = shorthandApiRegex.exec(scriptContent)) !== null) {
    const method = match[1].toUpperCase();
    const urlPath = match[2].trim();
    const endpointRef = `${method}:${urlPath}`;
    if (seenEndpoints.has(endpointRef)) continue;
    seenEndpoints.add(endpointRef);

    const absLine = scriptStartLine + lineNumberAt(scriptContent, match.index) - 1;
    facts.push({
      fact_id: stableId("fact", `${sourceRef}|endpoint:${endpointRef}`),
      kind: "api_endpoint",
      subject_key: `endpoint:${endpointRef}`,
      claim_type: "endpoint",
      claim_value: { method, path: urlPath },
      evidence_level: "P2_SOURCE_AST",
      source_ref: `${sourceRef}#L${absLine}`,
      summary: `Vue script invokes ${method} ${urlPath}`,
      captured_at: capturedAt,
      metadata: { method, path: urlPath },
    });
  }

  // 3. Extract config-object API calls: request({ url: '/micro/...', method: 'post' })
  const configApiRegex = /\b(?:request|axios|http)\s*\(\s*\{/g;
  while ((match = configApiRegex.exec(scriptContent)) !== null) {
    const openBrace = match.index + match[0].length - 1;
    const closeBrace = findMatchingBracket(scriptContent, openBrace, "{", "}");
    const objBody = scriptContent.slice(openBrace + 1, closeBrace);

    const urlMatch = /\burl\s*:\s*['"`]([^'"`]+)['"`]/.exec(objBody);
    if (!urlMatch) continue;
    const methodMatch = /\bmethod\s*:\s*['"`](get|post|put|delete|patch)['"`]/i.exec(objBody);
    const method = (methodMatch ? methodMatch[1] : "GET").toUpperCase();
    const urlPath = urlMatch[1].trim();
    const endpointRef = `${method}:${urlPath}`;
    if (seenEndpoints.has(endpointRef)) continue;
    seenEndpoints.add(endpointRef);

    const absLine = scriptStartLine + lineNumberAt(scriptContent, match.index) - 1;
    facts.push({
      fact_id: stableId("fact", `${sourceRef}|endpoint:${endpointRef}`),
      kind: "api_endpoint",
      subject_key: `endpoint:${endpointRef}`,
      claim_type: "endpoint",
      claim_value: { method, path: urlPath },
      evidence_level: "P2_SOURCE_AST",
      source_ref: `${sourceRef}#L${absLine}`,
      summary: `Vue script invokes ${method} ${urlPath}`,
      captured_at: capturedAt,
      metadata: { method, path: urlPath },
    });
  }
}

/**
 * Parses a Vue Single File Component (`.vue`) using `@vue/compiler-sfc` and extracts
 * P2_SOURCE_AST facts:
 * - Template `v-permission` / `v-perm` directives -> `permission`
 * - Template `<el-form-item prop="...">` with `v-if` / `v-show` -> `conditional_rule`
 * - Script `<script>` / `<script setup>` `el-form` validation rules -> `form_rule`
 * - Script HTTP calls (`request.post(...)`, `axios.post(...)`, etc.) -> `api_endpoint`
 */
export function parseVueSfcSource(sfcCode: string, sourceRef: string): SourceFact[] {
  const trimmed = sfcCode.trim();
  if (!trimmed) {
    throw new Error("Vue SFC source code must not be empty");
  }

  const capturedAt = nowIso();
  const { descriptor } = parseSfc(sfcCode, { filename: sourceRef });
  const facts: SourceFact[] = [];

  if (descriptor.template?.ast) {
    walkTemplateAst(
      descriptor.template.ast as unknown as VueAstNodeLike,
      sourceRef,
      capturedAt,
      facts,
    );
  }

  if (descriptor.script?.content) {
    extractScriptFacts(
      descriptor.script.content,
      descriptor.script.loc.start.line,
      sourceRef,
      capturedAt,
      facts,
    );
  }

  if (descriptor.scriptSetup?.content) {
    extractScriptFacts(
      descriptor.scriptSetup.content,
      descriptor.scriptSetup.loc.start.line,
      sourceRef,
      capturedAt,
      facts,
    );
  }

  return facts;
}

/**
 * Parses Vue Router JS/TS configuration source and extracts `route` and `permission` facts
 * (`evidence_level: "P2_SOURCE_AST"`).
 */
export function parseVueRouterSource(tsOrJsCode: string, sourceRef: string): SourceFact[] {
  const trimmed = tsOrJsCode.trim();
  if (!trimmed) {
    throw new Error("Vue router source code must not be empty");
  }

  const capturedAt = nowIso();
  const facts: SourceFact[] = [];
  const seenRoutes = new Set<string>();

  // Scan every `{ ... }` object literal that directly defines a `path: '...'` property
  for (let i = 0; i < tsOrJsCode.length; i++) {
    if (tsOrJsCode[i] !== "{") continue;
    const closeBrace = findMatchingBracket(tsOrJsCode, i, "{", "}");
    const body = tsOrJsCode.slice(i + 1, closeBrace);

    // Strip nested `children: [...]` and `meta: {...}` when matching direct `path`/`name`
    const pathMatch = /(?:^|[,;\n\r\s])path\s*:\s*['"`]([^'"`]+)['"`]/.exec(body);
    if (!pathMatch) continue;

    // Ensure `path:` is at brace depth 0 within this object literal
    let depth = 0;
    let inSingle = false;
    let inDouble = false;
    for (let k = 0; k < pathMatch.index; k++) {
      const ch = body[k];
      if (inSingle) {
        if (ch === "\\") {
          k++;
          continue;
        }
        if (ch === "'") inSingle = false;
        continue;
      }
      if (inDouble) {
        if (ch === "\\") {
          k++;
          continue;
        }
        if (ch === '"') inDouble = false;
        continue;
      }
      if (ch === "'") inSingle = true;
      else if (ch === '"') inDouble = true;
      else if (ch === "{" || ch === "[") depth++;
      else if (ch === "}" || ch === "]") depth--;
    }
    if (depth !== 0) continue;

    const routePath = pathMatch[1].trim();
    const lineNo = lineNumberAt(tsOrJsCode, i);
    const routeKey = `${routePath}@L${lineNo}`;
    if (seenRoutes.has(routeKey)) continue;
    seenRoutes.add(routeKey);

    // Remove nested children array before extracting top-level `name` and `meta`
    let shallowBody = body;
    const childrenMatch = /\bchildren\s*:\s*\[/.exec(shallowBody);
    if (childrenMatch) {
      const openIdx = childrenMatch.index + childrenMatch[0].length - 1;
      const closeIdx = findMatchingBracket(shallowBody, openIdx, "[", "]");
      shallowBody = shallowBody.slice(0, childrenMatch.index) + shallowBody.slice(closeIdx + 1);
    }

    const nameMatch = /\bname\s*:\s*['"`]([^'"`]+)['"`]/.exec(shallowBody);
    const routeName = nameMatch?.[1];

    let title: string | undefined;
    let permissions: string[] = [];
    let roles: string[] = [];

    const metaMatch = /\bmeta\s*:\s*\{/.exec(shallowBody);
    if (metaMatch) {
      const metaOpen = metaMatch.index + metaMatch[0].length - 1;
      const metaClose = findMatchingBracket(shallowBody, metaOpen, "{", "}");
      const metaBody = shallowBody.slice(metaOpen + 1, metaClose);

      const titleMatch = /\btitle\s*:\s*['"`]([^'"`]+)['"`]/.exec(metaBody);
      if (titleMatch) title = titleMatch[1];

      const permsArrMatch = /\bpermissions\s*:\s*\[([^\]]*)\]/.exec(metaBody);
      if (permsArrMatch) {
        permissions = extractStringLiterals(permsArrMatch[1]);
      } else {
        const singlePermMatch = /\bpermission\s*:\s*['"`]([^'"`]+)['"`]/.exec(metaBody);
        if (singlePermMatch) permissions = [singlePermMatch[1]];
      }

      const rolesArrMatch = /\broles\s*:\s*\[([^\]]*)\]/.exec(metaBody);
      if (rolesArrMatch) {
        roles = extractStringLiterals(rolesArrMatch[1]);
      }
    }

    facts.push({
      fact_id: stableId("fact", `${sourceRef}|route:${routePath}|L${lineNo}`),
      kind: "route",
      subject_key: `route:${routePath}`,
      claim_type: "route",
      claim_value: {
        path: routePath,
        ...(routeName ? { name: routeName } : {}),
        ...(title ? { title } : {}),
        ...(permissions.length > 0 ? { permissions } : {}),
        ...(roles.length > 0 ? { roles } : {}),
      },
      evidence_level: "P2_SOURCE_AST",
      source_ref: `${sourceRef}#L${lineNo}`,
      summary: `Vue route '${routePath}'${routeName ? ` (${routeName})` : ""}${permissions.length > 0 ? ` requires permissions [${permissions.join(", ")}]` : ""}`,
      captured_at: capturedAt,
      metadata: {
        route_path: routePath,
        ...(routeName ? { route_name: routeName } : {}),
      },
    });

    for (const perm of permissions) {
      facts.push({
        fact_id: stableId("fact", `${sourceRef}|route:${routePath}|permission:${perm}`),
        kind: "permission",
        subject_key: `permission:${perm}`,
        claim_type: "permission",
        claim_value: {
          permission: perm,
          source_type: "route_meta_permissions",
          route_path: routePath,
          ...(routeName ? { route_name: routeName } : {}),
        },
        evidence_level: "P2_SOURCE_AST",
        source_ref: `${sourceRef}#L${lineNo}`,
        summary: `Vue route '${routePath}' requires permission '${perm}'`,
        captured_at: capturedAt,
        metadata: { route_path: routePath, ...(routeName ? { route_name: routeName } : {}) },
      });
    }

    for (const role of roles) {
      facts.push({
        fact_id: stableId("fact", `${sourceRef}|route:${routePath}|role:${role}`),
        kind: "permission",
        subject_key: `permission:role:${role}`,
        claim_type: "permission",
        claim_value: {
          role,
          source_type: "route_meta_roles",
          route_path: routePath,
          ...(routeName ? { route_name: routeName } : {}),
        },
        evidence_level: "P2_SOURCE_AST",
        source_ref: `${sourceRef}#L${lineNo}`,
        summary: `Vue route '${routePath}' requires role '${role}'`,
        captured_at: capturedAt,
        metadata: { route_path: routePath, ...(routeName ? { route_name: routeName } : {}) },
      });
    }
  }

  return facts;
}
