import type { EndpointKind, EndpointSpec } from '../types/packContract';
import { parseYaml } from './packSerializer';

export interface ImportedEndpointInfo {
  id: string;
  spec: EndpointSpec;
  inputSchema: Record<string, unknown>;
  outputSchema: Record<string, unknown>;
  summary?: string;
  operationId?: string;
  tags?: string[];
}

export interface ImportedConnectorEndpoints {
  title: string;
  version: string;
  specFormat: 'openapi-3' | 'swagger-2';
  suggestedBaseUrl?: string;
  endpoints: Record<string, EndpointSpec>;
  endpointDetails: ImportedEndpointInfo[];
  warnings: string[];
}

const SUPPORTED_HTTP_METHODS = ['get', 'head', 'post', 'put', 'patch', 'delete'] as const;
type HttpMethodLower = (typeof SUPPORTED_HTTP_METHODS)[number];

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function sanitizeIdSegment(raw: string): string {
  return raw
    .trim()
    .replace(/([a-z0-9])([A-Z])/g, '$1_$2')
    .replace(/[^a-zA-Z0-9_]+/g, '_')
    .replace(/^_+|_+$/g, '')
    .toLowerCase();
}

function normalizeRelativePath(rawPath: string, warnings: string[]): string {
  const trimmed = rawPath.trim();
  if (/^https?:\/\//i.test(trimmed)) {
    try {
      const parsed = new URL(trimmed);
      const decodedPath = parsed.pathname.replace(/%7B/gi, '{').replace(/%7D/gi, '}');
      warnings.push(
        `Stripped absolute host from path "${trimmed}" -> "${decodedPath}" to enforce zero raw URLs (SSRF guard).`,
      );
      return decodedPath.startsWith('/') ? decodedPath : `/${decodedPath}`;
    } catch {
      warnings.push(`Normalized non-relative path "${trimmed}" to relative endpoint path.`);
    }
  }
  return trimmed.startsWith('/') ? trimmed : `/${trimmed}`;
}

function buildEndpointId(
  method: HttpMethodLower,
  path: string,
  operationId: string | undefined,
  usedIds: Set<string>,
): string {
  const base = operationId
    ? sanitizeIdSegment(operationId)
    : sanitizeIdSegment(`${method}_${path.replace(/\{([^}]+)\}/g, 'by_$1')}`);
  const root = base || `${method}_endpoint`;
  if (!usedIds.has(root)) {
    usedIds.add(root);
    return root;
  }
  let counter = 2;
  while (usedIds.has(`${root}_${counter}`)) {
    counter += 1;
  }
  const unique = `${root}_${counter}`;
  usedIds.add(unique);
  return unique;
}

function resolveRef(
  node: unknown,
  rootDoc: Record<string, unknown>,
  visited: Set<string> = new Set(),
): unknown {
  if (!isRecord(node)) return node;

  if (typeof node.$ref === 'string') {
    const ref = node.$ref;
    if (!ref.startsWith('#/') || visited.has(ref)) {
      return { type: 'object', description: `ref:${ref}` };
    }
    const parts = ref
      .slice(2)
      .split('/')
      .map((seg) => seg.replace(/~1/g, '/').replace(/~0/g, '~'));
    let cur: unknown = rootDoc;
    for (const part of parts) {
      if (isRecord(cur) && part in cur) {
        cur = cur[part];
      } else {
        cur = undefined;
        break;
      }
    }
    if (cur === undefined) {
      return { type: 'object', description: `unresolved:${ref}` };
    }
    const nextVisited = new Set(visited);
    nextVisited.add(ref);
    return resolveRef(cur, rootDoc, nextVisited);
  }

  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(node)) {
    if (Array.isArray(v)) {
      out[k] = v.map((item) => resolveRef(item, rootDoc, visited));
    } else if (isRecord(v)) {
      out[k] = resolveRef(v, rootDoc, visited);
    } else {
      out[k] = v;
    }
  }
  return out;
}

function inferEndpointKind(method: HttpMethodLower): EndpointKind {
  return method === 'get' || method === 'head' ? 'query' : 'mutation';
}

function inferIdempotent(method: HttpMethodLower, op: Record<string, unknown>): boolean {
  if (typeof op['x-idempotent'] === 'boolean') {
    return op['x-idempotent'];
  }
  return method === 'get' || method === 'head' || method === 'put' || method === 'delete';
}

function extractInputSchema(
  pathItem: Record<string, unknown>,
  op: Record<string, unknown>,
  rootDoc: Record<string, unknown>,
): Record<string, unknown> {
  const properties: Record<string, unknown> = {};
  const required: string[] = [];

  const pathParams = Array.isArray(pathItem.parameters) ? pathItem.parameters : [];
  const opParams = Array.isArray(op.parameters) ? op.parameters : [];
  const combinedParams = [...pathParams, ...opParams];

  for (const rawParam of combinedParams) {
    const param = resolveRef(rawParam, rootDoc);
    if (!isRecord(param)) continue;
    const name = typeof param.name === 'string' ? param.name.trim() : '';
    const location = typeof param.in === 'string' ? param.in : 'query';

    if (location === 'body' && isRecord(param.schema)) {
      const bodySchema = resolveRef(param.schema, rootDoc);
      if (isRecord(bodySchema)) {
        if (isRecord(bodySchema.properties)) {
          Object.assign(properties, bodySchema.properties);
        } else {
          properties[name || 'body'] = bodySchema;
        }
        if (Array.isArray(bodySchema.required)) {
          for (const reqField of bodySchema.required) {
            if (typeof reqField === 'string' && !required.includes(reqField)) {
              required.push(reqField);
            }
          }
        }
      }
      continue;
    }

    if (!name) continue;
    const paramSchema = isRecord(param.schema)
      ? (resolveRef(param.schema, rootDoc) as Record<string, unknown>)
      : {
          type: typeof param.type === 'string' ? param.type : 'string',
          ...(typeof param.format === 'string' ? { format: param.format } : {}),
        };
    properties[name] = {
      ...paramSchema,
      ...(typeof param.description === 'string' ? { description: param.description } : {}),
      'x-in': location,
    };
    if (param.required === true && !required.includes(name)) {
      required.push(name);
    }
  }

  // OpenAPI 3 requestBody
  if (isRecord(op.requestBody)) {
    const reqBody = resolveRef(op.requestBody, rootDoc);
    if (isRecord(reqBody) && isRecord(reqBody.content)) {
      const media =
        (isRecord(reqBody.content['application/json'])
          ? reqBody.content['application/json']
          : Object.values(reqBody.content).find(isRecord)) ?? null;
      if (media && isRecord(media.schema)) {
        const bodySchema = resolveRef(media.schema, rootDoc);
        if (isRecord(bodySchema)) {
          if (isRecord(bodySchema.properties)) {
            Object.assign(properties, bodySchema.properties);
            if (Array.isArray(bodySchema.required)) {
              for (const reqField of bodySchema.required) {
                if (typeof reqField === 'string' && !required.includes(reqField)) {
                  required.push(reqField);
                }
              }
            }
          } else {
            properties.body = bodySchema;
          }
        }
      }
    }
  }

  return {
    type: 'object',
    properties,
    ...(required.length > 0 ? { required } : {}),
  };
}

function extractOutputSchema(
  op: Record<string, unknown>,
  rootDoc: Record<string, unknown>,
): Record<string, unknown> {
  if (!isRecord(op.responses)) {
    return { type: 'object', properties: {} };
  }
  const preferredKeys = ['200', '201', '202', 'default'];
  let chosen: unknown;
  for (const code of preferredKeys) {
    if (code in op.responses) {
      chosen = resolveRef(op.responses[code], rootDoc);
      break;
    }
  }
  if (!chosen) {
    const firstKey = Object.keys(op.responses).find((k) => k.startsWith('2'));
    if (firstKey) {
      chosen = resolveRef(op.responses[firstKey], rootDoc);
    }
  }
  if (!isRecord(chosen)) {
    return { type: 'object', properties: {} };
  }

  // OpenAPI 3: responses[code].content['application/json'].schema
  if (isRecord(chosen.content)) {
    const media =
      (isRecord(chosen.content['application/json'])
        ? chosen.content['application/json']
        : Object.values(chosen.content).find(isRecord)) ?? null;
    if (media && isRecord(media.schema)) {
      const resolved = resolveRef(media.schema, rootDoc);
      if (isRecord(resolved)) return resolved;
    }
  }

  // Swagger 2: responses[code].schema
  if (isRecord(chosen.schema)) {
    const resolved = resolveRef(chosen.schema, rootDoc);
    if (isRecord(resolved)) return resolved;
  }

  return { type: 'object', properties: {} };
}

function extractSuggestedBaseUrl(doc: Record<string, unknown>, format: 'openapi-3' | 'swagger-2'): string | undefined {
  if (format === 'openapi-3' && Array.isArray(doc.servers) && doc.servers.length > 0) {
    const first = doc.servers[0];
    if (isRecord(first) && typeof first.url === 'string' && first.url.trim()) {
      return first.url.trim();
    }
  }
  if (format === 'swagger-2' && typeof doc.host === 'string' && doc.host.trim()) {
    const scheme =
      Array.isArray(doc.schemes) && typeof doc.schemes[0] === 'string' ? doc.schemes[0] : 'https';
    const basePath = typeof doc.basePath === 'string' ? doc.basePath : '';
    return `${scheme}://${doc.host.trim()}${basePath}`;
  }
  return undefined;
}

/**
 * Deterministic OpenAPI 3 / Swagger 2 (JSON & YAML) importer.
 * Extracts declared connector endpoints (`query` vs `mutation`, `idempotent`, input/output schemas)
 * while strictly guaranteeing zero raw URL override fields on every generated `EndpointSpec`.
 */
export function importOpenApiSpec(rawText: string): ImportedConnectorEndpoints {
  const trimmed = rawText.trim();
  if (!trimmed) {
    throw new Error('OpenAPI/Swagger specification text is empty.');
  }

  let parsed: unknown;
  try {
    parsed = parseYaml(trimmed);
  } catch (err) {
    throw new Error(
      `Failed to parse OpenAPI/Swagger document: ${err instanceof Error ? err.message : String(err)}`,
    );
  }

  if (!isRecord(parsed)) {
    throw new Error('OpenAPI/Swagger specification must be a JSON or YAML object.');
  }

  const warnings: string[] = [];
  const specFormat: 'openapi-3' | 'swagger-2' =
    typeof parsed.swagger === 'string' && parsed.swagger.startsWith('2')
      ? 'swagger-2'
      : 'openapi-3';

  if (!parsed.openapi && !parsed.swagger) {
    warnings.push('Missing "openapi" or "swagger" version header; parsed assuming OpenAPI 3.');
  }

  if (!isRecord(parsed.paths) || Object.keys(parsed.paths).length === 0) {
    throw new Error('OpenAPI/Swagger specification contains no "paths" definitions.');
  }

  const info = isRecord(parsed.info) ? parsed.info : {};
  const title = typeof info.title === 'string' && info.title.trim() ? info.title.trim() : 'Imported API';
  const version = typeof info.version === 'string' && info.version.trim() ? info.version.trim() : '1.0.0';
  const suggestedBaseUrl = extractSuggestedBaseUrl(parsed, specFormat);

  const endpoints: Record<string, EndpointSpec> = {};
  const endpointDetails: ImportedEndpointInfo[] = [];
  const usedIds = new Set<string>();

  for (const [rawPath, rawPathItem] of Object.entries(parsed.paths)) {
    if (!isRecord(rawPathItem)) continue;
    const relativePath = normalizeRelativePath(rawPath, warnings);

    for (const method of SUPPORTED_HTTP_METHODS) {
      const rawOp = rawPathItem[method];
      if (!isRecord(rawOp)) continue;

      const operationId =
        typeof rawOp.operationId === 'string' && rawOp.operationId.trim()
          ? rawOp.operationId.trim()
          : undefined;
      const id = buildEndpointId(method, relativePath, operationId, usedIds);
      const kind = inferEndpointKind(method);
      const idempotent = inferIdempotent(method, rawOp);
      const summary =
        typeof rawOp.summary === 'string' && rawOp.summary.trim()
          ? rawOp.summary.trim()
          : undefined;
      const description =
        typeof rawOp.description === 'string' && rawOp.description.trim()
          ? rawOp.description.trim()
          : summary;

      const spec: EndpointSpec = {
        id,
        method: method.toUpperCase(),
        path: relativePath,
        kind,
        idempotent,
        ...(description ? { description } : {}),
      };

      const inputSchema = extractInputSchema(rawPathItem, rawOp, parsed);
      const outputSchema = extractOutputSchema(rawOp, parsed);
      const tags = Array.isArray(rawOp.tags)
        ? rawOp.tags.filter((t): t is string => typeof t === 'string')
        : undefined;

      endpoints[id] = spec;
      endpointDetails.push({
        id,
        spec,
        inputSchema,
        outputSchema,
        ...(summary ? { summary } : {}),
        ...(operationId ? { operationId } : {}),
        ...(tags && tags.length > 0 ? { tags } : {}),
      });
    }
  }

  if (endpointDetails.length === 0) {
    throw new Error(
      'No supported HTTP operations (GET, HEAD, POST, PUT, PATCH, DELETE) found under "paths".',
    );
  }

  return {
    title,
    version,
    specFormat,
    ...(suggestedBaseUrl ? { suggestedBaseUrl } : {}),
    endpoints,
    endpointDetails,
    warnings,
  };
}
