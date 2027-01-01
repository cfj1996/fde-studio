import { MAX_FLOWLANG_DEPTH, type FlowLangFileEntry, type FlowLangFileKind } from './flowLangTypes';

const ROOT_META: Record<FlowLangFileKind, { root: string; ext: string }> = {
  api: { root: 'apis', ext: '.api' },
  fn: { root: 'fns', ext: '.fn' },
  flow: { root: 'flows', ext: '.flow' },
};

export function validateFlowLangPath(raw: string): string {
  const p = raw.trim();
  if (!p || p.startsWith('/') || p.endsWith('/') || p.includes('\\') || p.includes(':') || p.includes('\0')) {
    throw new Error(`非法 FlowLang 路径 "${raw}"：禁止前导 /、反斜杠或非法字符`);
  }
  const ext = p.startsWith('apis/') && p.endsWith('.api')
    ? '.api'
    : p.startsWith('fns/') && p.endsWith('.fn')
      ? '.fn'
      : p.startsWith('flows/') && p.endsWith('.flow')
        ? '.flow'
        : '';
  if (!ext) {
    throw new Error(`非法 FlowLang 路径 "${raw}"：仅允许 apis/**/*.api、fns/**/*.fn 或 flows/**/*.flow`);
  }
  const segs = p.split('/');
  if (segs.length < 2 || segs.some((s) => !s || s === '.' || s === '..' || s.startsWith('.'))) {
    throw new Error(`非法 FlowLang 路径 "${raw}"：禁止 ..、空段或隐藏目录`);
  }
  if (segs.length - 1 > MAX_FLOWLANG_DEPTH) {
    throw new Error(`非法 FlowLang 路径 "${raw}"：目录深度超限（根目录下最多 ${MAX_FLOWLANG_DEPTH} 级）`);
  }
  const stem = segs[segs.length - 1].slice(0, -ext.length);
  if (!stem || stem === 'index') {
    throw new Error(`非法 FlowLang 路径 "${raw}"：禁止空文件名或隐式 index 模块`);
  }
  return p;
}

export function resolveNewFlowLangPath(kind: FlowLangFileKind, rawInput: string): string {
  const trimmed = rawInput.trim();
  if (!trimmed) throw new Error('请输入文件路径（如 pricing/discount）');
  if (trimmed.startsWith('/') || trimmed.includes('\\') || trimmed.includes('..') || trimmed.includes(':')) {
    throw new Error(`非法路径 "${rawInput}"：禁止前导 /、.. 或反斜杠`);
  }
  const { root, ext } = ROOT_META[kind];
  let rel = trimmed.startsWith(`${root}/`) ? trimmed.slice(root.length + 1) : trimmed;
  for (const otherExt of ['.api', '.fn', '.flow']) {
    if (rel.endsWith(otherExt) && otherExt !== ext) {
      throw new Error(`扩展名不匹配 "${rawInput}"：${root}/ 仅允许 ${ext} 文件`);
    }
  }
  if (!rel.endsWith(ext)) rel += ext;
  const fullPath = validateFlowLangPath(`${root}/${rel}`);
  const segs = fullPath.split('/').slice(1);
  for (let i = 0; i < segs.length; i += 1) {
    const token = i === segs.length - 1 ? segs[i].slice(0, -ext.length) : segs[i];
    if (!/^[a-zA-Z0-9_-]+$/.test(token)) {
      throw new Error(`非法名称段 "${token}"：仅允许字母、数字、下划线与短横线`);
    }
  }
  return fullPath;
}

function extractIdent(path: string, ext: string, fallback: string): string {
  const base = (path.split('/').pop() || fallback).replace(new RegExp(`${ext.replace('.', '\\.')}$`), '');
  const clean = base.replace(/[^a-zA-Z0-9_]/g, '_');
  return /^[a-zA-Z_]/.test(clean) ? clean : `${fallback}_${clean || 'mod'}`;
}

export function buildFlowLangStarterTemplate(kind: FlowLangFileKind, targetPath: string, firstApiPath: string): string {
  if (kind === 'api') {
    const id = extractIdent(targetPath, '.api', 'service');
    return `connector ${id}_svc {\n  protocol: http\n}\n\nendpoint ${id}.list {\n  connector: ${id}_svc\n  effect: read\n  method: GET\n  path: "/api/${id}"\n  output: any\n}\n`;
  }
  if (kind === 'fn') {
    const id = extractIdent(targetPath, '.fn', 'helper');
    return `/// ${targetPath} 共享纯函数库\nfn ${id}_calc(amount_fen: int) -> decimal = amount_fen / 100\n`;
  }
  const id = extractIdent(targetPath, '.flow', 'new_flow');
  const apiLogical = firstApiPath.replace(/^apis\//, '').replace(/\.api$/, '') || 'mall';
  return `import api from "api/${apiLogical}"\n\nflow ${id} {\n  inputs {\n    keyword?: string\n  }\n\n  return { ok: true, keyword: input.keyword }\n}\n`;
}

export function toFlowLangSourceMap(entries: FlowLangFileEntry[]): Record<string, string> {
  const map: Record<string, string> = {};
  for (const f of entries) map[f.path] = f.content;
  return map;
}

export function normalizeSourceMap(sources?: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {};
  if (!sources) return out;
  for (const [k, v] of Object.entries(sources)) {
    const clean = k.replace(/\\/g, '/').replace(/^\.\//, '');
    if (clean) out[clean] = v;
  }
  return out;
}

export function buildFlowLangFilesMap(
  apiFilename: string,
  apiSrc: string,
  maps: Array<Record<string, string> | undefined>,
): Record<string, string> {
  const files: Record<string, string> = {};
  const addEntry = (path: string, content: string) => {
    const clean = path.replace(/\\/g, '/').replace(/^\.\//, '');
    if (!clean) return;
    files[clean] = content;
    const base = clean.split('/').pop() || clean;
    if (!files[base]) files[base] = content;
    if (!files[`./${base}`]) files[`./${base}`] = content;
  };
  for (const map of maps) {
    if (!map) continue;
    for (const [k, v] of Object.entries(map)) addEntry(k, v);
  }
  if (apiFilename) addEntry(apiFilename, apiSrc);
  return files;
}
