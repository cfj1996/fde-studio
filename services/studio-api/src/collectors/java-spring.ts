import { stableId, type SourceFact } from "../facts.js";

function nowIso(): string {
  return new Date().toISOString();
}

/**
 * Strips Java line comments (`// ...`) and block comments (`/* ... *\/`) while
 * preserving exact newline counts and string literals so line numbers remain accurate.
 */
function stripJavaComments(source: string): string {
  let out = "";
  let i = 0;
  const len = source.length;
  let inString = false;
  let inChar = false;

  while (i < len) {
    const ch = source[i];
    const next = i + 1 < len ? source[i + 1] : "";

    if (inString) {
      out += ch;
      if (ch === "\\" && i + 1 < len) {
        out += next;
        i += 2;
        continue;
      }
      if (ch === '"') inString = false;
      i++;
      continue;
    }

    if (inChar) {
      out += ch;
      if (ch === "\\" && i + 1 < len) {
        out += next;
        i += 2;
        continue;
      }
      if (ch === "'") inChar = false;
      i++;
      continue;
    }

    if (ch === '"') {
      inString = true;
      out += ch;
      i++;
      continue;
    }

    if (ch === "'") {
      inChar = true;
      out += ch;
      i++;
      continue;
    }

    if (ch === "/" && next === "/") {
      i += 2;
      while (i < len && source[i] !== "\n") {
        out += " ";
        i++;
      }
      continue;
    }

    if (ch === "/" && next === "*") {
      out += "  ";
      i += 2;
      while (i < len && !(source[i] === "*" && source[i + 1] === "/")) {
        out += source[i] === "\n" ? "\n" : " ";
        i++;
      }
      if (i < len) {
        out += "  ";
        i += 2;
      }
      continue;
    }

    out += ch;
    i++;
  }

  return out;
}

function lineNumberAt(source: string, index: number): number {
  let line = 1;
  for (let i = 0; i < index && i < source.length; i++) {
    if (source[i] === "\n") line++;
  }
  return line;
}

function findMatchingBrace(source: string, openIdx: number): number {
  let depth = 0;
  let inString = false;
  let inChar = false;

  for (let i = openIdx; i < source.length; i++) {
    const ch = source[i];
    if (inString) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === '"') inString = false;
      continue;
    }
    if (inChar) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === "'") inChar = false;
      continue;
    }
    if (ch === '"') {
      inString = true;
    } else if (ch === "'") {
      inChar = true;
    } else if (ch === "{") {
      depth++;
    } else if (ch === "}") {
      depth--;
      if (depth === 0) return i;
    }
  }

  return source.length - 1;
}

function findMatchingParen(source: string, openIdx: number): number {
  let depth = 0;
  let inString = false;
  let inChar = false;

  for (let i = openIdx; i < source.length; i++) {
    const ch = source[i];
    if (inString) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === '"') inString = false;
      continue;
    }
    if (inChar) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === "'") inChar = false;
      continue;
    }
    if (ch === '"') {
      inString = true;
    } else if (ch === "'") {
      inChar = true;
    } else if (ch === "(") {
      depth++;
    } else if (ch === ")") {
      depth--;
      if (depth === 0) return i;
    }
  }

  return source.length - 1;
}

interface JavaAnnotation {
  name: string;
  args: string;
  offset: number;
}

function parseAnnotations(text: string, baseOffset: number): JavaAnnotation[] {
  const annotations: JavaAnnotation[] = [];
  let i = 0;
  const len = text.length;

  while (i < len) {
    if (text[i] === "@") {
      const start = i;
      i++;
      const nameStart = i;
      while (i < len && /[A-Za-z0-9_.]/.test(text[i])) i++;
      const rawName = text.slice(nameStart, i);
      const name = rawName.includes(".") ? rawName.slice(rawName.lastIndexOf(".") + 1) : rawName;
      if (!name) continue;

      let j = i;
      while (j < len && /\s/.test(text[j])) j++;
      let args = "";
      if (j < len && text[j] === "(") {
        const closeParen = findMatchingParen(text, j);
        args = text.slice(j + 1, closeParen).trim();
        i = closeParen + 1;
      }

      annotations.push({ name, args, offset: baseOffset + start });
      continue;
    }
    i++;
  }

  return annotations;
}

function joinPaths(basePath: string, subPath: string): string {
  const b = basePath.trim().replace(/\/+$/, "");
  const s = subPath.trim().replace(/^\/+/, "");
  if (!b && !s) return "/";
  if (!b) return `/${s}`;
  if (!s) return b.startsWith("/") ? b : `/${b}`;
  const joined = `${b}/${s}`;
  return joined.startsWith("/") ? joined : `/${joined}`;
}

function extractFirstStringLiteral(args: string): string | null {
  const match = /"([^"]*)"/.exec(args);
  return match ? match[1] : null;
}

function extractAllStringLiterals(args: string): string[] {
  const results: string[] = [];
  const regex = /"([^"]*)"/g;
  let m: RegExpExecArray | null;
  while ((m = regex.exec(args)) !== null) {
    results.push(m[1]);
  }
  return results;
}

function extractMappingPath(args: string): string {
  if (!args) return "";
  const named = /(?:value|path)\s*=\s*(?:\{\s*)?"([^"]*)"/.exec(args);
  if (named) return named[1];
  const bare = /^\s*(?:\{\s*)?"([^"]*)"/.exec(args);
  if (bare) return bare[1];
  return "";
}

function extractMappingMethod(annotationName: string, args: string): string | null {
  switch (annotationName) {
    case "GetMapping":
      return "GET";
    case "PostMapping":
      return "POST";
    case "PutMapping":
      return "PUT";
    case "DeleteMapping":
      return "DELETE";
    case "PatchMapping":
      return "PATCH";
    case "RequestMapping": {
      const m = /method\s*=\s*(?:\{\s*)?(?:RequestMethod\.)?(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS)/i.exec(
        args,
      );
      return m ? m[1].toUpperCase() : "GET";
    }
    default:
      return null;
  }
}

function extractPermissionsFromAnnotation(ann: JavaAnnotation): string[] {
  const perms: string[] = [];

  if (ann.name === "PreAuthorize") {
    const expr = extractFirstStringLiteral(ann.args) ?? ann.args;
    // Match hasAuthority('...'), hasAnyAuthority('a', 'b'), hasRole('...'), hasPermission(..., '...')
    const singleQuoteRegex = /'([^']+)'/g;
    let m: RegExpExecArray | null;
    while ((m = singleQuoteRegex.exec(expr)) !== null) {
      perms.push(m[1]);
    }
    if (perms.length === 0 && expr.trim()) {
      perms.push(expr.trim());
    }
    return perms;
  }

  if (ann.name === "RequiresPermissions" || ann.name === "Secured" || ann.name === "RolesAllowed") {
    return extractAllStringLiterals(ann.args);
  }

  return perms;
}

function toSnakeCase(name: string): string {
  if (name.includes("_")) return name.toLowerCase();
  return name
    .replace(/([a-z0-9])([A-Z])/g, "$1_$2")
    .replace(/([A-Z]+)([A-Z][a-z])/g, "$1_$2")
    .toLowerCase();
}

function mapJavaTypeToSchemaType(javaType: string): string {
  const clean = javaType.replace(/<.*>/g, "").replace(/\[\]/g, "").trim();
  if (javaType.includes("[]") || /^(List|Set|Collection|ArrayList|LinkedList|HashSet)$/.test(clean)) {
    return "array";
  }
  if (/^(String|CharSequence|UUID|LocalDate|LocalDateTime|Instant|ZonedDateTime|OffsetDateTime|Date)$/.test(clean)) {
    return "string";
  }
  if (/^(Integer|int|Long|long|Short|short|Byte|byte|BigInteger)$/.test(clean)) {
    return "integer";
  }
  if (/^(BigDecimal|Double|double|Float|float|Number)$/.test(clean)) {
    return "number";
  }
  if (/^(Boolean|boolean)$/.test(clean)) {
    return "boolean";
  }
  return "object";
}

function extractNumericArg(args: string): number | null {
  const named = /(?:value\s*=\s*)?["']?(-?\d+(?:\.\d+)?)["']?/.exec(args);
  if (!named) return null;
  const num = Number(named[1]);
  return Number.isFinite(num) ? num : null;
}

function extractSizeBounds(args: string): { min?: number; max?: number } {
  const result: { min?: number; max?: number } = {};
  const minMatch = /\bmin\s*=\s*(\d+)/.exec(args);
  if (minMatch) result.min = Number(minMatch[1]);
  const maxMatch = /\bmax\s*=\s*(\d+)/.exec(args);
  if (maxMatch) result.max = Number(maxMatch[1]);
  return result;
}

interface JavaTypeBlock {
  kind: "class" | "enum" | "record";
  name: string;
  annotations: JavaAnnotation[];
  headerStart: number;
  bodyStart: number;
  bodyEnd: number;
}

function findJavaTypeBlocks(cleanSource: string): JavaTypeBlock[] {
  const blocks: JavaTypeBlock[] = [];
  const typeRegex =
    /(?:^|[;{}])\s*((?:@[A-Za-z0-9_.]+(?:\s*\((?:[^()"']|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|\([^)]*\))*\))?\s*)*)(?:(?:public|protected|private|abstract|final|static|sealed|non-sealed)\s+)*(class|enum|record)\s+([A-Za-z_][A-Za-z0-9_]*)[^{]*\{/g;

  let match: RegExpExecArray | null;
  while ((match = typeRegex.exec(cleanSource)) !== null) {
    const annText = match[1] ?? "";
    const kind = match[2] as "class" | "enum" | "record";
    const name = match[3];
    const fullMatch = match[0];
    const openBraceOffset = match.index + fullMatch.length - 1;
    const closeBraceOffset = findMatchingBrace(cleanSource, openBraceOffset);
    const annStart = match.index + fullMatch.indexOf(annText);
    const annotations = parseAnnotations(annText, annStart);

    blocks.push({
      kind,
      name,
      annotations,
      headerStart: match.index,
      bodyStart: openBraceOffset + 1,
      bodyEnd: closeBraceOffset,
    });
  }

  return blocks;
}

function parseEnumConstants(enumBody: string): string[] {
  // Only scan up to the first top-level semicolon (which separates constants from methods/fields)
  let depthParen = 0;
  let depthBrace = 0;
  let inString = false;
  let inChar = false;
  let sectionEnd = enumBody.length;

  for (let i = 0; i < enumBody.length; i++) {
    const ch = enumBody[i];
    if (inString) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === '"') inString = false;
      continue;
    }
    if (inChar) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === "'") inChar = false;
      continue;
    }
    if (ch === '"') inString = true;
    else if (ch === "'") inChar = true;
    else if (ch === "(") depthParen++;
    else if (ch === ")") depthParen--;
    else if (ch === "{") depthBrace++;
    else if (ch === "}") depthBrace--;
    else if (ch === ";" && depthParen === 0 && depthBrace === 0) {
      sectionEnd = i;
      break;
    }
  }

  const constantsPart = enumBody.slice(0, sectionEnd);
  // Split by top-level commas
  const entries: string[] = [];
  let start = 0;
  depthParen = 0;
  depthBrace = 0;
  inString = false;
  inChar = false;

  for (let i = 0; i < constantsPart.length; i++) {
    const ch = constantsPart[i];
    if (inString) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === '"') inString = false;
      continue;
    }
    if (inChar) {
      if (ch === "\\") {
        i++;
        continue;
      }
      if (ch === "'") inChar = false;
      continue;
    }
    if (ch === '"') inString = true;
    else if (ch === "'") inChar = true;
    else if (ch === "(") depthParen++;
    else if (ch === ")") depthParen--;
    else if (ch === "{") depthBrace++;
    else if (ch === "}") depthBrace--;
    else if (ch === "," && depthParen === 0 && depthBrace === 0) {
      entries.push(constantsPart.slice(start, i));
      start = i + 1;
    }
  }
  entries.push(constantsPart.slice(start));

  const names: string[] = [];
  for (const raw of entries) {
    const trimmed = raw.trim();
    if (!trimmed) continue;
    // Strip leading annotations if any
    const stripped = trimmed.replace(/^(?:@[A-Za-z0-9_.]+(?:\([^)]*\))?\s*)+/, "");
    const m = /^([A-Z_][A-Z0-9_]*|[A-Za-z_][A-Za-z0-9_]*)/.exec(stripped);
    if (m) {
      names.push(m[1]);
    }
  }
  return names;
}

interface TopLevelMember {
  text: string;
  offset: number;
  kind: "method" | "field";
}

/**
 * Splits a class body into top-level members (fields ending with `;` and methods ending with `{...}`),
 * skipping nested class/enum/interface declarations.
 */
function extractTopLevelMembers(body: string, bodyStartOffset: number): TopLevelMember[] {
  const members: TopLevelMember[] = [];
  let i = 0;
  const len = body.length;
  let memberStart = 0;
  let inString = false;
  let inChar = false;
  let parenDepth = 0;

  while (i < len) {
    const ch = body[i];
    if (inString) {
      if (ch === "\\") {
        i += 2;
        continue;
      }
      if (ch === '"') inString = false;
      i++;
      continue;
    }
    if (inChar) {
      if (ch === "\\") {
        i += 2;
        continue;
      }
      if (ch === "'") inChar = false;
      i++;
      continue;
    }

    if (ch === '"') {
      inString = true;
      i++;
      continue;
    }
    if (ch === "'") {
      inChar = true;
      i++;
      continue;
    }
    if (ch === "(") {
      parenDepth++;
      i++;
      continue;
    }
    if (ch === ")") {
      parenDepth = Math.max(0, parenDepth - 1);
      i++;
      continue;
    }

    if (parenDepth === 0 && ch === ";") {
      const slice = body.slice(memberStart, i + 1);
      const trimmed = slice.trim();
      if (trimmed) {
        const leadingWs = slice.length - slice.trimStart().length;
        members.push({
          text: trimmed,
          offset: bodyStartOffset + memberStart + leadingWs,
          kind: "field",
        });
      }
      memberStart = i + 1;
      i++;
      continue;
    }

    if (parenDepth === 0 && ch === "{") {
      const closeIdx = findMatchingBrace(body, i);
      const header = body.slice(memberStart, i);
      const trimmedHeader = header.trim();
      if (
        trimmedHeader &&
        !/\b(class|enum|interface|record)\s+[A-Za-z_]/.test(trimmedHeader)
      ) {
        const leadingWs = header.length - header.trimStart().length;
        members.push({
          text: trimmedHeader,
          offset: bodyStartOffset + memberStart + leadingWs,
          kind: "method",
        });
      }
      memberStart = closeIdx + 1;
      i = closeIdx + 1;
      continue;
    }

    i++;
  }

  return members;
}

function stripLeadingAnnotations(text: string): string {
  let i = 0;
  const len = text.length;
  while (i < len) {
    while (i < len && /\s/.test(text[i])) i++;
    if (i < len && text[i] === "@") {
      i++;
      while (i < len && /[A-Za-z0-9_.]/.test(text[i])) i++;
      while (i < len && /\s/.test(text[i])) i++;
      if (i < len && text[i] === "(") {
        i = findMatchingParen(text, i) + 1;
      }
      continue;
    }
    break;
  }
  return text.slice(i).trim();
}

/**
 * Parses Java/Spring backend source code and extracts P2_SOURCE_AST facts:
 * - Spring MVC endpoints (`@RequestMapping`, `@GetMapping`, `@PostMapping`, `@PutMapping`, `@DeleteMapping`, `@PatchMapping`)
 * - Security/permission annotations (`@PreAuthorize`, `@RequiresPermissions`, `@Secured`)
 * - Request/Response DTO fields and Jakarta/Javax validation annotations (`@NotNull`, `@NotBlank`, `@Min`, `@Max`, `@DecimalMin`, `@DecimalMax`, `@Size`)
 * - Java `enum` state declarations
 */
export function parseJavaSpringSource(sourceCode: string, sourceRef: string): SourceFact[] {
  const trimmed = sourceCode.trim();
  if (!trimmed) {
    throw new Error("Java source code must not be empty");
  }

  const capturedAt = nowIso();
  const cleanSource = stripJavaComments(sourceCode);
  const blocks = findJavaTypeBlocks(cleanSource);
  const facts: SourceFact[] = [];

  for (const block of blocks) {
    // 1. Java enum declarations -> state_enum facts
    if (block.kind === "enum") {
      const body = cleanSource.slice(block.bodyStart, block.bodyEnd);
      const constants = parseEnumConstants(body);
      if (constants.length > 0) {
        const lineNo = lineNumberAt(cleanSource, block.headerStart);
        facts.push({
          fact_id: stableId("fact", `${sourceRef}|enum:${block.name}|enum_values`),
          kind: "state_enum",
          subject_key: `enum:${block.name}`,
          claim_type: "enum_values",
          claim_value: constants,
          evidence_level: "P2_SOURCE_AST",
          source_ref: `${sourceRef}#L${lineNo}`,
          summary: `Java enum '${block.name}' defines states: ${constants.join(", ")}`,
          captured_at: capturedAt,
          metadata: { enum_name: block.name, count: constants.length },
        });
      }
      continue;
    }

    // Class-level annotations
    const classRequestMapping = block.annotations.find((a) => a.name === "RequestMapping");
    const classBasePath = classRequestMapping ? extractMappingPath(classRequestMapping.args) : "";
    const isController =
      block.annotations.some((a) =>
        ["RestController", "Controller", "RequestMapping"].includes(a.name),
      ) || block.name.endsWith("Controller");

    // Class-level permission annotations
    for (const ann of block.annotations) {
      const perms = extractPermissionsFromAnnotation(ann);
      for (const perm of perms) {
        const lineNo = lineNumberAt(cleanSource, ann.offset);
        facts.push({
          fact_id: stableId("fact", `${sourceRef}|${block.name}|permission:${perm}`),
          kind: "permission",
          subject_key: `permission:${perm}`,
          claim_type: "permission",
          claim_value: {
            permission: perm,
            annotation: `@${ann.name}`,
            class_name: block.name,
            ...(classBasePath ? { base_path: classBasePath } : {}),
          },
          evidence_level: "P2_SOURCE_AST",
          source_ref: `${sourceRef}#L${lineNo}`,
          summary: `Class '${block.name}' requires permission '${perm}' via @${ann.name}`,
          captured_at: capturedAt,
          metadata: { class_name: block.name, annotation: ann.name },
        });
      }
    }

    const body = cleanSource.slice(block.bodyStart, block.bodyEnd);
    const members = extractTopLevelMembers(body, block.bodyStart);

    for (const member of members) {
      const annotations = parseAnnotations(member.text, member.offset);
      const signature = stripLeadingAnnotations(member.text);

      // 2. Controller methods -> api_endpoint + permission facts
      if (member.kind === "method") {
        const mappingAnn = annotations.find((a) =>
          [
            "GetMapping",
            "PostMapping",
            "PutMapping",
            "DeleteMapping",
            "PatchMapping",
            "RequestMapping",
          ].includes(a.name),
        );

        let endpointRef: string | undefined;
        let handlerName: string | undefined;

        const methodSigMatch = /([A-Za-z_][A-Za-z0-9_]*)\s*\(([\s\S]*)\)\s*(?:throws\b[\s\S]*)?$/.exec(
          signature,
        );
        if (methodSigMatch) {
          handlerName = methodSigMatch[1];
        }

        if (mappingAnn) {
          const httpMethod = extractMappingMethod(mappingAnn.name, mappingAnn.args) ?? "GET";
          const methodPath = extractMappingPath(mappingAnn.args);
          const fullPath = joinPaths(classBasePath, methodPath);
          endpointRef = `${httpMethod}:${fullPath}`;

          let requestBodyDto: string | undefined;
          if (methodSigMatch) {
            const paramsText = methodSigMatch[2];
            const rbMatch =
              /@RequestBody(?:\s*\([^)]*\))?\s+(?:@[A-Za-z0-9_.]+(?:\s*\([^)]*\))?\s+)*(?:final\s+)?([A-Za-z_][A-Za-z0-9_<>.,\s]*?)\s+[A-Za-z_][A-Za-z0-9_]*/.exec(
                paramsText,
              );
            if (rbMatch) {
              requestBodyDto = rbMatch[1].trim();
            }
          }

          const lineNo = lineNumberAt(cleanSource, mappingAnn.offset);
          facts.push({
            fact_id: stableId("fact", `${sourceRef}|endpoint:${endpointRef}`),
            kind: "api_endpoint",
            subject_key: `endpoint:${endpointRef}`,
            claim_type: "endpoint",
            claim_value: {
              method: httpMethod,
              path: fullPath,
              ...(handlerName ? { handler: handlerName } : {}),
              ...(requestBodyDto ? { requestBodyDto } : {}),
            },
            evidence_level: "P2_SOURCE_AST",
            source_ref: `${sourceRef}#L${lineNo}`,
            summary: `Spring endpoint ${httpMethod} ${fullPath}${handlerName ? ` -> ${block.name}.${handlerName}()` : ""}${requestBodyDto ? ` (@RequestBody ${requestBodyDto})` : ""}`,
            captured_at: capturedAt,
            metadata: {
              class_name: block.name,
              ...(handlerName ? { handler: handlerName } : {}),
              ...(requestBodyDto ? { request_body_dto: requestBodyDto } : {}),
            },
          });
        }

        // Method-level permission annotations
        for (const ann of annotations) {
          const perms = extractPermissionsFromAnnotation(ann);
          for (const perm of perms) {
            const lineNo = lineNumberAt(cleanSource, ann.offset);
            facts.push({
              fact_id: stableId(
                "fact",
                `${sourceRef}|${block.name}.${handlerName ?? "method"}|permission:${perm}`,
              ),
              kind: "permission",
              subject_key: `permission:${perm}`,
              claim_type: "permission",
              claim_value: {
                permission: perm,
                annotation: `@${ann.name}`,
                class_name: block.name,
                ...(handlerName ? { handler: handlerName } : {}),
                ...(endpointRef ? { endpoint: endpointRef } : {}),
              },
              evidence_level: "P2_SOURCE_AST",
              source_ref: `${sourceRef}#L${lineNo}`,
              summary: `Method '${block.name}.${handlerName ?? "unknown"}' requires permission '${perm}' via @${ann.name}`,
              captured_at: capturedAt,
              metadata: {
                class_name: block.name,
                ...(handlerName ? { handler: handlerName } : {}),
                ...(endpointRef ? { endpoint: endpointRef } : {}),
              },
            });
          }
        }
        continue;
      }

      // 3. DTO / Request / Response fields -> request_field & form_rule facts
      if (member.kind === "field") {
        // Skip injected beans / constants / controller fields without validation annotations
        const isInjectedOrStatic =
          /\b(static|final)\b/.test(signature) ||
          annotations.some((a) => ["Autowired", "Resource", "Inject", "Value"].includes(a.name));
        if (isInjectedOrStatic) continue;

        const hasValidationAnn = annotations.some((a) =>
          [
            "NotNull",
            "NotBlank",
            "NotEmpty",
            "Min",
            "Max",
            "DecimalMin",
            "DecimalMax",
            "Size",
            "Pattern",
            "Email",
            "Positive",
            "PositiveOrZero",
          ].includes(a.name),
        );
        if (isController && !hasValidationAnn) continue;

        const fieldDeclMatch =
          /^(?:(?:private|protected|public|transient|volatile)\s+)*([A-Za-z_][A-Za-z0-9_<>,.\s?\[\]]*?)\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:=[\s\S]*)?;$/.exec(
            signature,
          );
        if (!fieldDeclMatch) continue;

        const javaType = fieldDeclMatch[1].trim();
        const javaFieldName = fieldDeclMatch[2].trim();

        // Skip obvious service/logger/repository dependencies
        if (/(?:Service|Repository|Mapper|Client|Logger|Template|Manager)$/.test(javaType)) {
          continue;
        }

        const jsonPropAnn = annotations.find(
          (a) => a.name === "JsonProperty" || a.name === "JSONField",
        );
        const explicitWireName = jsonPropAnn
          ? (/(?:name|value)\s*=\s*"([^"]+)"/.exec(jsonPropAnn.args)?.[1] ??
            extractFirstStringLiteral(jsonPropAnn.args))
          : null;
        const fieldName = explicitWireName ?? toSnakeCase(javaFieldName);
        const schemaType = mapJavaTypeToSchemaType(javaType);
        const lineNo = lineNumberAt(cleanSource, member.offset);

        const isRequired = annotations.some((a) =>
          ["NotNull", "NotBlank", "NotEmpty"].includes(a.name),
        );

        let minVal: number | undefined;
        let maxVal: number | undefined;
        let sizeRule: { min?: number; max?: number } | undefined;

        for (const ann of annotations) {
          if (ann.name === "Min" || ann.name === "DecimalMin") {
            const parsed = extractNumericArg(ann.args);
            if (parsed !== null) minVal = parsed;
          } else if (ann.name === "Max" || ann.name === "DecimalMax") {
            const parsed = extractNumericArg(ann.args);
            if (parsed !== null) maxVal = parsed;
          } else if (ann.name === "Size") {
            const bounds = extractSizeBounds(ann.args);
            if (bounds.min !== undefined || bounds.max !== undefined) {
              sizeRule = bounds;
            }
          }
        }

        // Field schema fact
        facts.push({
          fact_id: stableId("fact", `${sourceRef}|${block.name}|field:${fieldName}|field_schema`),
          kind: "request_field",
          subject_key: `field:${fieldName}`,
          claim_type: "field_schema",
          claim_value: {
            name: fieldName,
            type: schemaType,
            javaType,
            ...(minVal !== undefined ? { minimum: minVal } : {}),
            ...(maxVal !== undefined ? { maximum: maxVal } : {}),
          },
          evidence_level: "P2_SOURCE_AST",
          source_ref: `${sourceRef}#L${lineNo}`,
          summary: `Java DTO '${block.name}' declares field '${fieldName}' (${javaType} -> ${schemaType})`,
          captured_at: capturedAt,
          metadata: {
            class_name: block.name,
            java_field: javaFieldName,
            field_name: fieldName,
          },
        });

        // Requiredness fact (matches OpenAPI / KB subject_key + claim_type for conflict detection)
        facts.push({
          fact_id: stableId("fact", `${sourceRef}|${block.name}|field:${fieldName}|required`),
          kind: "request_field",
          subject_key: `field:${fieldName}`,
          claim_type: "required",
          claim_value: isRequired,
          evidence_level: "P2_SOURCE_AST",
          source_ref: `${sourceRef}#L${lineNo}`,
          summary: `Java DTO '${block.name}' marks '${fieldName}' as ${isRequired ? "required" : "optional"}`,
          captured_at: capturedAt,
          metadata: {
            class_name: block.name,
            java_field: javaFieldName,
            field_name: fieldName,
          },
        });

        // Max rule fact (matches OpenAPI / KB subject_key + claim_type for conflict detection)
        if (maxVal !== undefined) {
          facts.push({
            fact_id: stableId("fact", `${sourceRef}|${block.name}|field:${fieldName}|max_rule`),
            kind: "form_rule",
            subject_key: `field:${fieldName}`,
            claim_type: "max_rule",
            claim_value: maxVal,
            evidence_level: "P2_SOURCE_AST",
            source_ref: `${sourceRef}#L${lineNo}`,
            summary: `Java DTO '${block.name}' enforces maximum ${maxVal} on '${fieldName}'`,
            captured_at: capturedAt,
            metadata: {
              class_name: block.name,
              java_field: javaFieldName,
              field_name: fieldName,
            },
          });
        }

        // Min rule fact
        if (minVal !== undefined) {
          facts.push({
            fact_id: stableId("fact", `${sourceRef}|${block.name}|field:${fieldName}|min_rule`),
            kind: "form_rule",
            subject_key: `field:${fieldName}`,
            claim_type: "min_rule",
            claim_value: minVal,
            evidence_level: "P2_SOURCE_AST",
            source_ref: `${sourceRef}#L${lineNo}`,
            summary: `Java DTO '${block.name}' enforces minimum ${minVal} on '${fieldName}'`,
            captured_at: capturedAt,
            metadata: {
              class_name: block.name,
              java_field: javaFieldName,
              field_name: fieldName,
            },
          });
        }

        // Size rule fact
        if (sizeRule) {
          facts.push({
            fact_id: stableId("fact", `${sourceRef}|${block.name}|field:${fieldName}|size_rule`),
            kind: "form_rule",
            subject_key: `field:${fieldName}`,
            claim_type: "size_rule",
            claim_value: sizeRule,
            evidence_level: "P2_SOURCE_AST",
            source_ref: `${sourceRef}#L${lineNo}`,
            summary: `Java DTO '${block.name}' enforces @Size(${JSON.stringify(sizeRule)}) on '${fieldName}'`,
            captured_at: capturedAt,
            metadata: {
              class_name: block.name,
              java_field: javaFieldName,
              field_name: fieldName,
            },
          });
        }
      }
    }
  }

  return facts;
}
