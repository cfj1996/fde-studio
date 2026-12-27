import {
  DRAFT_VERSION_SENTINEL,
  type A2UISurface,
  type AssetPolicy,
  type BusinessPack,
  type Capability,
  type ExportedNode,
  type KnowledgeDocSpec,
  type PermissionRequirement,
  type SystemConnector,
  type TriggerSpec,
} from '../types/packContract';

const SECRET_CONFIG_KEY_RE = /(secret|token|password|api_key|private_key|credential)/i;

function isSafeBareKey(key: string): boolean {
  return (
    /^[a-zA-Z0-9._/@-]+$/.test(key) &&
    key !== 'true' &&
    key !== 'false' &&
    key !== 'null' &&
    key !== '~' &&
    !/^-?\d+(\.\d+)?$/.test(key)
  );
}

function formatYamlKey(key: string): string {
  return isSafeBareKey(key) ? key : JSON.stringify(key);
}

function isSafeBareString(value: string): boolean {
  if (value.length === 0) return false;
  if (
    value === 'true' ||
    value === 'false' ||
    value === 'null' ||
    value === '~' ||
    value === 'yes' ||
    value === 'no' ||
    value === 'on' ||
    value === 'off'
  ) {
    return false;
  }
  if (/^-?\d+(\.\d+)?([eE][+-]?\d+)?$/.test(value)) {
    return false;
  }
  // Keep URLs, CEL expressions, versions, unicode, whitespace, or punctuation safely quoted
  return /^[a-zA-Z0-9._/@-]+$/.test(value);
}

function formatYamlScalar(value: unknown): string {
  if (value === null || value === undefined) return 'null';
  if (typeof value === 'boolean') return value ? 'true' : 'false';
  if (typeof value === 'number') return Number.isFinite(value) ? String(value) : 'null';
  const s = String(value);
  return isSafeBareString(s) ? s : JSON.stringify(s);
}

function cleanValue(value: unknown): unknown {
  if (value === undefined) return undefined;
  if (value === null || typeof value !== 'object') return value;
  if (Array.isArray(value)) {
    return value.map((item) => cleanValue(item)).filter((item) => item !== undefined);
  }
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
    const cleaned = cleanValue(v);
    if (cleaned !== undefined) {
      out[k] = cleaned;
    }
  }
  return out;
}

/**
 * Deterministically serializes any JSON-compatible value into clean YAML compatible with gopkg.in/yaml.v3.
 */
export function serializeYaml(value: unknown, indent = 0): string {
  const pad = ' '.repeat(indent);
  const cleaned = indent === 0 ? cleanValue(value) : value;

  if (Array.isArray(cleaned)) {
    if (cleaned.length === 0) return `${pad}[]`;
    return cleaned
      .map((item) => {
        if (item !== null && typeof item === 'object') {
          if (Array.isArray(item)) {
            if (item.length === 0) return `${pad}- []`;
            return `${pad}-\n${serializeYaml(item, indent + 2)}`;
          }
          const entries = Object.entries(item as Record<string, unknown>);
          if (entries.length === 0) return `${pad}- {}`;
          const nested = serializeYaml(item, indent + 2);
          const firstLineStripped = nested.slice(indent + 2);
          return `${pad}- ${firstLineStripped}`;
        }
        return `${pad}- ${formatYamlScalar(item)}`;
      })
      .join('\n');
  }

  if (cleaned !== null && typeof cleaned === 'object') {
    const entries = Object.entries(cleaned as Record<string, unknown>);
    if (entries.length === 0) return `${pad}{}`;
    return entries
      .map(([k, v]) => {
        const keyStr = formatYamlKey(k);
        if (v !== null && typeof v === 'object') {
          if (Array.isArray(v) && v.length === 0) return `${pad}${keyStr}: []`;
          if (!Array.isArray(v) && Object.keys(v).length === 0) return `${pad}${keyStr}: {}`;
          return `${pad}${keyStr}:\n${serializeYaml(v, indent + 2)}`;
        }
        return `${pad}${keyStr}: ${formatYamlScalar(v)}`;
      })
      .join('\n');
  }

  return `${pad}${formatYamlScalar(cleaned)}`;
}

// --- Zero-dependency YAML Parser aligned with Go gopkg.in/yaml.v3 subset ---

interface YamlLine {
  indent: number;
  text: string;
  raw: string;
}

function stripInlineComment(line: string): string {
  let inSingle = false;
  let inDouble = false;
  for (let i = 0; i < line.length; i += 1) {
    const ch = line[i];
    if (ch === '\\' && inDouble) {
      i += 1;
      continue;
    }
    if (ch === '"' && !inSingle) {
      inDouble = !inDouble;
      continue;
    }
    if (ch === "'" && !inDouble) {
      inSingle = !inSingle;
      continue;
    }
    if (ch === '#' && !inSingle && !inDouble) {
      if (i === 0 || line[i - 1] === ' ' || line[i - 1] === '\t') {
        return line.slice(0, i).trimEnd();
      }
    }
  }
  return line.trimEnd();
}

function splitKeyValue(text: string): { key: string; rest: string } | null {
  let inSingle = false;
  let inDouble = false;
  for (let i = 0; i < text.length; i += 1) {
    const ch = text[i];
    if (ch === '\\' && inDouble) {
      i += 1;
      continue;
    }
    if (ch === '"' && !inSingle) {
      inDouble = !inDouble;
      continue;
    }
    if (ch === "'" && !inDouble) {
      inSingle = !inSingle;
      continue;
    }
    if (ch === ':' && !inSingle && !inDouble) {
      if (i + 1 === text.length || text[i + 1] === ' ' || text[i + 1] === '\t') {
        const rawKey = text.slice(0, i).trim();
        const rest = text.slice(i + 1).trim();
        const key = unquoteKey(rawKey);
        return { key, rest };
      }
    }
  }
  return null;
}

function unquoteKey(raw: string): string {
  if (raw.startsWith('"') && raw.endsWith('"')) {
    try {
      return String(JSON.parse(raw));
    } catch {
      return raw.slice(1, -1);
    }
  }
  if (raw.startsWith("'") && raw.endsWith("'")) {
    return raw.slice(1, -1).replace(/''/g, "'");
  }
  return raw;
}

function splitFlowElements(inner: string): string[] {
  const parts: string[] = [];
  let current = '';
  let depth = 0;
  let inSingle = false;
  let inDouble = false;
  for (let i = 0; i < inner.length; i += 1) {
    const ch = inner[i];
    if (ch === '\\' && inDouble) {
      current += ch + (inner[i + 1] ?? '');
      i += 1;
      continue;
    }
    if (ch === '"' && !inSingle) {
      inDouble = !inDouble;
      current += ch;
      continue;
    }
    if (ch === "'" && !inDouble) {
      inSingle = !inSingle;
      current += ch;
      continue;
    }
    if (!inSingle && !inDouble) {
      if (ch === '[' || ch === '{') depth += 1;
      else if (ch === ']' || ch === '}') depth -= 1;
      else if (ch === ',' && depth === 0) {
        parts.push(current.trim());
        current = '';
        continue;
      }
    }
    current += ch;
  }
  if (current.trim().length > 0) {
    parts.push(current.trim());
  }
  return parts;
}

function parseScalar(raw: string): unknown {
  const text = raw.trim();
  if (text === '' || text === 'null' || text === '~') return null;
  if (text === 'true') return true;
  if (text === 'false') return false;
  if (text === '[]') return [];
  if (text === '{}') return {};

  if (text.startsWith('"') && text.endsWith('"')) {
    try {
      return JSON.parse(text);
    } catch {
      return text.slice(1, -1);
    }
  }
  if (text.startsWith("'") && text.endsWith("'")) {
    return text.slice(1, -1).replace(/''/g, "'");
  }

  if (text.startsWith('[') && text.endsWith(']')) {
    try {
      return JSON.parse(text);
    } catch {
      const inner = text.slice(1, -1).trim();
      if (!inner) return [];
      return splitFlowElements(inner).map((el) => parseScalar(el));
    }
  }

  if (text.startsWith('{') && text.endsWith('}')) {
    try {
      return JSON.parse(text);
    } catch {
      const inner = text.slice(1, -1).trim();
      if (!inner) return {};
      const obj: Record<string, unknown> = {};
      for (const el of splitFlowElements(inner)) {
        const kv = splitKeyValue(el);
        if (kv) {
          obj[kv.key] = parseScalar(kv.rest);
        }
      }
      return obj;
    }
  }

  if (/^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/.test(text)) {
    const n = Number(text);
    if (Number.isFinite(n)) return n;
  }

  return text;
}

function tokenizeYamlLines(input: string): YamlLine[] {
  const normalized = input.replace(/\r\n/g, '\n');
  const rawLines = normalized.split('\n');
  const lines: YamlLine[] = [];
  for (const raw of rawLines) {
    const trimmed = raw.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const indent = raw.length - raw.trimStart().length;
    const stripped = stripInlineComment(raw.slice(indent));
    if (!stripped.trim()) continue;
    lines.push({ indent, text: stripped.trim(), raw });
  }
  return lines;
}

function parseBlock(
  lines: YamlLine[],
  startIdx: number,
  expectedIndent: number,
): [unknown, number] {
  if (startIdx >= lines.length) return [null, startIdx];
  const first = lines[startIdx];
  if (first.indent < expectedIndent) return [null, startIdx];

  if (first.text === '-' || first.text.startsWith('- ')) {
    return parseSequence(lines, startIdx, first.indent);
  }
  if (splitKeyValue(first.text) !== null) {
    return parseMapping(lines, startIdx, first.indent);
  }
  return [parseScalar(first.text), startIdx + 1];
}

function parseSequence(
  lines: YamlLine[],
  startIdx: number,
  seqIndent: number,
): [unknown[], number] {
  const arr: unknown[] = [];
  let idx = startIdx;

  while (idx < lines.length) {
    const line = lines[idx];
    if (line.indent < seqIndent) break;
    if (line.indent > seqIndent) break;
    if (!(line.text === '-' || line.text.startsWith('- '))) break;

    const afterDash = line.text === '-' ? '' : line.text.slice(2).trim();
    if (!afterDash) {
      idx += 1;
      if (idx < lines.length && lines[idx].indent > seqIndent) {
        const [nested, nextIdx] = parseBlock(lines, idx, lines[idx].indent);
        arr.push(nested);
        idx = nextIdx;
      } else {
        arr.push(null);
      }
      continue;
    }

    const kv = splitKeyValue(afterDash);
    if (kv !== null) {
      const itemIndent = seqIndent + 2;
      const obj: Record<string, unknown> = {};
      idx += 1;

      if (kv.rest === '' || kv.rest === '|' || kv.rest === '|-' || kv.rest === '>' || kv.rest === '>-') {
        if (kv.rest.startsWith('|') || kv.rest.startsWith('>')) {
          const [blockText, nextIdx] = consumeMultilineScalar(lines, idx, itemIndent, kv.rest.startsWith('>'));
          obj[kv.key] = blockText;
          idx = nextIdx;
        } else if (idx < lines.length && lines[idx].indent > itemIndent) {
          const [nested, nextIdx] = parseBlock(lines, idx, lines[idx].indent);
          obj[kv.key] = nested;
          idx = nextIdx;
        } else if (
          idx < lines.length &&
          lines[idx].indent === itemIndent &&
          (lines[idx].text === '-' || lines[idx].text.startsWith('- '))
        ) {
          const [nested, nextIdx] = parseSequence(lines, idx, itemIndent);
          obj[kv.key] = nested;
          idx = nextIdx;
        } else {
          obj[kv.key] = null;
        }
      } else {
        obj[kv.key] = parseScalar(kv.rest);
      }

      // Consume remaining properties of this object at itemIndent
      if (idx < lines.length && lines[idx].indent >= itemIndent) {
        const [restObj, nextIdx] = parseMapping(lines, idx, itemIndent);
        Object.assign(obj, restObj);
        idx = nextIdx;
      }
      arr.push(obj);
      continue;
    }

    arr.push(parseScalar(afterDash));
    idx += 1;
  }

  return [arr, idx];
}

function consumeMultilineScalar(
  lines: YamlLine[],
  startIdx: number,
  parentIndent: number,
  fold: boolean,
): [string, number] {
  const chunks: string[] = [];
  let idx = startIdx;
  let blockIndent: number | null = null;
  while (idx < lines.length && lines[idx].indent > parentIndent) {
    if (blockIndent === null) {
      blockIndent = lines[idx].indent;
    }
    const content = lines[idx].raw.slice(Math.min(blockIndent, lines[idx].raw.length));
    chunks.push(content);
    idx += 1;
  }
  return [fold ? chunks.join(' ') : chunks.join('\n'), idx];
}

function parseMapping(
  lines: YamlLine[],
  startIdx: number,
  mapIndent: number,
): [Record<string, unknown>, number] {
  const obj: Record<string, unknown> = {};
  let idx = startIdx;

  while (idx < lines.length) {
    const line = lines[idx];
    if (line.indent < mapIndent) break;
    if (line.indent > mapIndent) break;
    if (line.text === '-' || line.text.startsWith('- ')) break;

    const kv = splitKeyValue(line.text);
    if (!kv) break;

    idx += 1;
    if (kv.rest === '|' || kv.rest === '|-' || kv.rest === '>' || kv.rest === '>-') {
      const [blockText, nextIdx] = consumeMultilineScalar(lines, idx, mapIndent, kv.rest.startsWith('>'));
      obj[kv.key] = blockText;
      idx = nextIdx;
    } else if (kv.rest === '') {
      if (idx < lines.length && lines[idx].indent > mapIndent) {
        const [nested, nextIdx] = parseBlock(lines, idx, lines[idx].indent);
        obj[kv.key] = nested;
        idx = nextIdx;
      } else if (
        idx < lines.length &&
        lines[idx].indent === mapIndent &&
        (lines[idx].text === '-' || lines[idx].text.startsWith('- '))
      ) {
        const [nested, nextIdx] = parseSequence(lines, idx, mapIndent);
        obj[kv.key] = nested;
        idx = nextIdx;
      } else {
        obj[kv.key] = null;
      }
    } else {
      obj[kv.key] = parseScalar(kv.rest);
    }
  }

  return [obj, idx];
}

/**
 * Parses YAML (or JSON) text into a JavaScript value.
 */
export function parseYaml(input: string): unknown {
  const trimmed = input.trim();
  if (!trimmed) return {};
  if (trimmed.startsWith('{') || trimmed.startsWith('[')) {
    try {
      return JSON.parse(trimmed);
    } catch {
      // Fall through to YAML parser
    }
  }
  const lines = tokenizeYamlLines(trimmed);
  if (lines.length === 0) return {};
  const [result] = parseBlock(lines, 0, lines[0].indent);
  return result;
}

// --- Knowledge Markdown Frontmatter Serializer / Parser (matches hub/internal/pack/loader.go) ---

function normalizePermissionRequirement(raw: unknown): PermissionRequirement {
  if (Array.isArray(raw)) {
    return {
      match: 'ALL',
      keys: raw.map((x) => String(x)),
    };
  }
  if (raw && typeof raw === 'object') {
    const rec = raw as Record<string, unknown>;
    return {
      ...(rec.connector_id ? { connector_id: String(rec.connector_id) } : {}),
      ...(rec.match ? { match: String(rec.match) as 'ALL' | 'ANY' } : {}),
      ...(Array.isArray(rec.keys) ? { keys: rec.keys.map((x) => String(x)) } : {}),
    };
  }
  return { keys: [] };
}

export function serializeKnowledgeMarkdown(doc: KnowledgeDocSpec): string {
  const frontmatterObj: Record<string, unknown> = {
    doc_id: doc.doc_id,
    ...(doc.title ? { title: doc.title } : {}),
    ...(doc.base_revision !== undefined ? { base_revision: doc.base_revision } : {}),
    required_permissions: doc.required_permissions,
    ...(doc.data_scopes && doc.data_scopes.length > 0 ? { data_scopes: doc.data_scopes } : {}),
    ...(doc.linked_entities && doc.linked_entities.length > 0
      ? { linked_entities: doc.linked_entities }
      : {}),
    ...(doc.linked_capabilities && doc.linked_capabilities.length > 0
      ? { linked_capabilities: doc.linked_capabilities }
      : {}),
    ...(doc.anchors && doc.anchors.length > 0 ? { anchors: doc.anchors } : {}),
  };

  const body = (doc.content ?? '').trim();
  return `---\n${serializeYaml(frontmatterObj)}\n---\n\n${body}\n`;
}

export function parseKnowledgeMarkdown(
  raw: string,
  fallbackId: string,
  sourcePath: string,
): KnowledgeDocSpec {
  const text = raw.replace(/\r\n/g, '\n');
  let meta: Record<string, unknown> = {};
  let body = text.trim();

  if (text.startsWith('---\n')) {
    const rest = text.slice(4);
    let idx = rest.indexOf('\n---\n');
    let endLen = 5;
    if (idx < 0 && rest.endsWith('\n---')) {
      idx = rest.length - 4;
      endLen = 4;
    }
    if (idx >= 0) {
      const fm = rest.slice(0, idx);
      body = rest.slice(idx + endLen).trim();
      const parsed = parseYaml(fm);
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        meta = parsed as Record<string, unknown>;
      }
    }
  }

  const docId =
    typeof meta.doc_id === 'string' && meta.doc_id.trim() ? meta.doc_id.trim() : fallbackId;

  return {
    doc_id: docId,
    ...(meta.title ? { title: String(meta.title) } : {}),
    ...(typeof meta.base_revision === 'number' ? { base_revision: meta.base_revision } : {}),
    required_permissions: normalizePermissionRequirement(meta.required_permissions),
    ...(Array.isArray(meta.data_scopes) ? { data_scopes: meta.data_scopes.map(String) } : {}),
    ...(Array.isArray(meta.linked_entities)
      ? { linked_entities: meta.linked_entities.map(String) }
      : {}),
    ...(Array.isArray(meta.linked_capabilities)
      ? { linked_capabilities: meta.linked_capabilities.map(String) }
      : {}),
    ...(Array.isArray(meta.anchors) ? { anchors: meta.anchors.map(String) } : {}),
    content: body,
    source_path: sourcePath,
  };
}

// --- Modular Pack Serializer & Parser (1:1 parity with hub/internal/pack/loader.go) ---

function sanitizeConnectorForGit(conn: SystemConnector): SystemConnector {
  if (!conn.auth_config) return conn;
  const safeAuthConfig: Record<string, string> = {};
  for (const [k, v] of Object.entries(conn.auth_config)) {
    if (SECRET_CONFIG_KEY_RE.test(k)) continue;
    if (/Bearer\s+/i.test(v) || /\bsk-[A-Za-z0-9]{16,}/.test(v)) continue;
    safeAuthConfig[k] = v;
  }
  return {
    ...conn,
    auth_config: Object.keys(safeAuthConfig).length > 0 ? safeAuthConfig : undefined,
  };
}

/**
 * Serializes a canonical `BusinessPack` into the modular multi-file Git layout consumed 1:1
 * by Go `hub/internal/pack/loader.go` (`LoadPackFromDir`).
 *
 * Guarantees:
 * - Zero secrets (`auth_config` secret keys stripped)
 * - Strictly excludes `.fde-local.json`
 * - Preserves `0.0.0-draft` version sentinel when `manifest.version` is omitted in Studio draft mode
 */
export function serializeModularPack(pack: BusinessPack): Record<string, string> {
  const files: Record<string, string> = {};

  const rootDoc: Record<string, unknown> = {
    manifest: {
      ...pack.manifest,
      version: pack.manifest.version?.trim() || DRAFT_VERSION_SENTINEL,
    },
    ...(pack.connector_refs && pack.connector_refs.length > 0
      ? { connector_refs: pack.connector_refs }
      : {}),
    ...(pack.pack_refs && pack.pack_refs.length > 0 ? { pack_refs: pack.pack_refs } : {}),
  };

  files['pack.yaml'] = `${serializeYaml(rootDoc)}\n`;

  if (pack.connectors) {
    for (const id of Object.keys(pack.connectors).sort()) {
      const conn = sanitizeConnectorForGit({
        ...pack.connectors[id],
        id: pack.connectors[id].id || id,
      });
      files[`connectors/${id}.yaml`] = `${serializeYaml(conn)}\n`;
    }
  }

  if (pack.asset_policies) {
    for (const id of Object.keys(pack.asset_policies).sort()) {
      const policy: AssetPolicy = {
        ...pack.asset_policies[id],
        id: pack.asset_policies[id].id || id,
      };
      files[`policies/${id}.yaml`] = `${serializeYaml(policy)}\n`;
    }
  }

  if (pack.capabilities) {
    for (const id of Object.keys(pack.capabilities).sort()) {
      const cap: Capability = {
        ...pack.capabilities[id],
        id: pack.capabilities[id].id || id,
      };
      files[`capabilities/${id}.yaml`] = `${serializeYaml(cap)}\n`;
    }
  }

  if (pack.exports) {
    for (const id of Object.keys(pack.exports).sort()) {
      const exp: ExportedNode = {
        ...pack.exports[id],
        id: pack.exports[id].id || id,
      };
      files[`exports/${id}.yaml`] = `${serializeYaml(exp)}\n`;
    }
  }

  if (pack.surfaces) {
    for (const id of Object.keys(pack.surfaces).sort()) {
      const surface: A2UISurface = {
        ...pack.surfaces[id],
        id: pack.surfaces[id].id || id,
      };
      files[`surfaces/${id}.yaml`] = `${serializeYaml(surface)}\n`;
    }
  }

  if (pack.triggers) {
    for (const trig of pack.triggers) {
      files[`triggers/${trig.id}.yaml`] = `${serializeYaml(trig)}\n`;
    }
  }

  if (pack.knowledge_docs) {
    for (const id of Object.keys(pack.knowledge_docs).sort()) {
      const doc: KnowledgeDocSpec = {
        ...pack.knowledge_docs[id],
        doc_id: pack.knowledge_docs[id].doc_id || id,
      };
      files[`knowledge/${doc.doc_id}.md`] = serializeKnowledgeMarkdown(doc);
    }
  }

  return files;
}

function fileStem(path: string): string {
  const base = path.split('/').pop() ?? path;
  const dot = base.lastIndexOf('.');
  return dot > 0 ? base.slice(0, dot) : base;
}

function isConfigExt(path: string): boolean {
  const lower = path.toLowerCase();
  return lower.endsWith('.yaml') || lower.endsWith('.yml') || lower.endsWith('.json');
}

function normalizePack(pack: BusinessPack): BusinessPack {
  if (pack.connectors) {
    for (const [id, conn] of Object.entries(pack.connectors)) {
      if (!conn.id) conn.id = id;
      if (conn.endpoints) {
        for (const [epId, ep] of Object.entries(conn.endpoints)) {
          if (!ep.id) ep.id = epId;
          if (ep.method) ep.method = ep.method.trim().toUpperCase();
        }
      }
    }
  }
  if (pack.asset_policies) {
    for (const [id, ap] of Object.entries(pack.asset_policies)) {
      if (!ap.id) ap.id = id;
    }
  }
  if (pack.capabilities) {
    for (const [id, cap] of Object.entries(pack.capabilities)) {
      if (!cap.id) cap.id = id;
      if (cap.required_permissions) {
        cap.required_permissions = normalizePermissionRequirement(cap.required_permissions);
      }
      if (cap.approval_permissions) {
        cap.approval_permissions = normalizePermissionRequirement(cap.approval_permissions);
      }
    }
  }
  if (pack.exports) {
    for (const [id, exp] of Object.entries(pack.exports)) {
      if (!exp.id) exp.id = id;
      if (exp.required_permissions) {
        exp.required_permissions = normalizePermissionRequirement(exp.required_permissions);
      }
    }
  }
  if (pack.surfaces) {
    for (const [id, surf] of Object.entries(pack.surfaces)) {
      if (!surf.id) surf.id = id;
    }
  }
  if (pack.knowledge_docs) {
    for (const [id, doc] of Object.entries(pack.knowledge_docs)) {
      if (!doc.doc_id) doc.doc_id = id;
      doc.required_permissions = normalizePermissionRequirement(doc.required_permissions);
    }
  }
  return pack;
}

/**
 * Parses a modular multi-file pack directory map (or single-file `pack.yaml`) into a canonical
 * `BusinessPack`, matching `hub/internal/pack/loader.go` (`LoadPackFromDir`) 1:1.
 * Strictly ignores `.fde-local.json` and non-pack workspace files.
 */
export function parseModularPack(files: Record<string, string>): BusinessPack {
  const normalizedFiles: Record<string, string> = {};
  for (const [rawPath, content] of Object.entries(files)) {
    const cleanPath = rawPath.replace(/\\/g, '/').replace(/^\.\//, '');
    if (cleanPath.toLowerCase().endsWith('.fde-local.json')) continue;
    normalizedFiles[cleanPath] = content;
  }

  const rootRaw =
    normalizedFiles['pack.yaml'] ?? normalizedFiles['pack.yml'] ?? normalizedFiles['pack.json'];
  if (!rootRaw) {
    throw new Error('packSerializer: missing pack.yaml (or pack.yml / pack.json)');
  }

  const rootParsed = (parseYaml(rootRaw) ?? {}) as Partial<BusinessPack>;
  const pack: BusinessPack = {
    manifest: rootParsed.manifest ?? { id: '', namespace: '', version: DRAFT_VERSION_SENTINEL },
    ...(rootParsed.connector_refs ? { connector_refs: rootParsed.connector_refs } : {}),
    ...(rootParsed.pack_refs ? { pack_refs: rootParsed.pack_refs } : {}),
    ...(rootParsed.connectors ? { connectors: { ...rootParsed.connectors } } : {}),
    ...(rootParsed.asset_policies ? { asset_policies: { ...rootParsed.asset_policies } } : {}),
    capabilities: { ...(rootParsed.capabilities ?? {}) },
    ...(rootParsed.exports ? { exports: { ...rootParsed.exports } } : {}),
    ...(rootParsed.surfaces ? { surfaces: { ...rootParsed.surfaces } } : {}),
    ...(rootParsed.knowledge_docs ? { knowledge_docs: { ...rootParsed.knowledge_docs } } : {}),
    ...(rootParsed.triggers ? { triggers: [...rootParsed.triggers] } : {}),
  };

  const paths = Object.keys(normalizedFiles).sort();
  for (const path of paths) {
    const content = normalizedFiles[path];
    if (path.startsWith('connectors/') && isConfigExt(path)) {
      const parsed = parseYaml(content) as Record<string, unknown>;
      if (!pack.connectors) pack.connectors = {};
      if (parsed.connectors && typeof parsed.connectors === 'object') {
        Object.assign(pack.connectors, parsed.connectors as Record<string, SystemConnector>);
      } else if ('env' in parsed || 'base_url' in parsed || 'auth_mode' in parsed || 'endpoints' in parsed) {
        const conn = parsed as unknown as SystemConnector;
        const key = conn.id || fileStem(path);
        pack.connectors[key] = { ...conn, id: key };
      } else {
        Object.assign(pack.connectors, parsed as Record<string, SystemConnector>);
      }
    } else if (path.startsWith('policies/') && isConfigExt(path)) {
      const parsed = parseYaml(content) as Record<string, unknown>;
      if (!pack.asset_policies) pack.asset_policies = {};
      if (parsed.asset_policies && typeof parsed.asset_policies === 'object') {
        Object.assign(pack.asset_policies, parsed.asset_policies as Record<string, AssetPolicy>);
      } else if ('mode' in parsed || 'allowed_mimes' in parsed || 'max_size_bytes' in parsed) {
        const ap = parsed as unknown as AssetPolicy;
        const key = ap.id || fileStem(path);
        pack.asset_policies[key] = { ...ap, id: key };
      } else {
        Object.assign(pack.asset_policies, parsed as Record<string, AssetPolicy>);
      }
    } else if (path.startsWith('capabilities/') && isConfigExt(path)) {
      const parsed = parseYaml(content) as Record<string, unknown>;
      if (parsed.capabilities && typeof parsed.capabilities === 'object') {
        Object.assign(pack.capabilities, parsed.capabilities as Record<string, Capability>);
      } else if (
        'query_pipeline' in parsed ||
        'save_endpoint' in parsed ||
        'surface_id' in parsed ||
        'guardrails' in parsed ||
        'required_permissions' in parsed ||
        'entities' in parsed ||
        'handoff_edges' in parsed ||
        'atomic_actions' in parsed ||
        'name' in parsed ||
        'id' in parsed
      ) {
        const cap = parsed as unknown as Capability;
        const key = cap.id || fileStem(path);
        pack.capabilities[key] = { ...cap, id: key };
      } else {
        Object.assign(pack.capabilities, parsed as Record<string, Capability>);
      }
    } else if (path.startsWith('exports/') && isConfigExt(path)) {
      const parsed = parseYaml(content) as Record<string, unknown>;
      if (!pack.exports) pack.exports = {};
      if (parsed.exports && typeof parsed.exports === 'object') {
        Object.assign(pack.exports, parsed.exports as Record<string, ExportedNode>);
      } else if (
        'pipeline' in parsed ||
        'capability_id' in parsed ||
        'required_permissions' in parsed ||
        'sample_response' in parsed ||
        'id' in parsed
      ) {
        const exp = parsed as unknown as ExportedNode;
        const key = exp.id || fileStem(path);
        pack.exports[key] = { ...exp, id: key };
      } else {
        Object.assign(pack.exports, parsed as Record<string, ExportedNode>);
      }
    } else if (path.startsWith('surfaces/') && isConfigExt(path)) {
      const parsed = parseYaml(content) as Record<string, unknown>;
      if (!pack.surfaces) pack.surfaces = {};
      if (parsed.surfaces && typeof parsed.surfaces === 'object') {
        Object.assign(pack.surfaces, parsed.surfaces as Record<string, A2UISurface>);
      } else if (
        'root' in parsed ||
        'components' in parsed ||
        'actions' in parsed ||
        'catalog' in parsed ||
        'title' in parsed ||
        'custom_widget' in parsed ||
        'id' in parsed
      ) {
        const surf = parsed as unknown as A2UISurface;
        const key = surf.id || fileStem(path);
        pack.surfaces[key] = { ...surf, id: key };
      } else {
        Object.assign(pack.surfaces, parsed as Record<string, A2UISurface>);
      }
    } else if (path.startsWith('triggers/') && isConfigExt(path)) {
      const parsed = parseYaml(content);
      if (!pack.triggers) pack.triggers = [];
      if (Array.isArray(parsed)) {
        pack.triggers.push(...(parsed as TriggerSpec[]));
      } else if (parsed && typeof parsed === 'object') {
        const rec = parsed as Record<string, unknown>;
        if (Array.isArray(rec.triggers)) {
          pack.triggers.push(...(rec.triggers as TriggerSpec[]));
        } else {
          const trig = rec as unknown as TriggerSpec;
          pack.triggers.push({ ...trig, id: trig.id || fileStem(path) });
        }
      }
    } else if (path.startsWith('knowledge/') && path.toLowerCase().endsWith('.md')) {
      if (!pack.knowledge_docs) pack.knowledge_docs = {};
      const doc = parseKnowledgeMarkdown(content, fileStem(path), path);
      pack.knowledge_docs[doc.doc_id] = doc;
    }
  }

  return normalizePack(pack);
}
