/**
 * Pure TS helpers for SourcesDrawer: URL parsing, shell command tokenization,
 * Unicode dash normalization, KEY=VALUE env parsing, and local path inspection fallback.
 */

import type { LocalPathInspection, SourceKind } from '../../../types/workbench';

export const KIND_BADGE_LABEL: Record<SourceKind, string> = {
  code_repo: '代码仓库',
  openapi: 'OpenAPI',
  doc_file: '文档',
  image: '图片',
  mcp_dev: 'MCP 服务',
  pack_kb: '项目知识',
  global_kb_ref: '公司知识引用',
};

export const SLOW_RUNNER_BINS = new Set(['npx', 'uvx', 'pnpx', 'bunx', 'npm', 'pnpm']);

export function isRemoteLocator(locator: string): boolean {
  return /^(https?:\/\/|git@|ssh:\/\/)/i.test(locator.trim());
}

export function deriveNameFromUrl(rawUrl: string): string {
  try {
    const u = new URL(rawUrl);
    const seg = u.pathname.split('/').filter(Boolean).pop();
    return seg ? `${u.hostname}/${seg}` : u.hostname;
  } catch {
    return rawUrl.trim().slice(0, 48) || '远程资料源';
  }
}

export function parseHeaderLines(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split('\n')) {
    const idx = line.indexOf(':');
    if (idx <= 0) continue;
    const key = line.slice(0, idx).trim();
    const val = line.slice(idx + 1).trim();
    if (key) out[key] = val;
  }
  return out;
}

export function tokenizeShellArgs(raw: string): string[] {
  const tokens: string[] = [];
  let current = '';
  let quote: '"' | "'" | null = null;
  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw[i];
    if (quote) {
      if (ch === quote) {
        quote = null;
      } else if (ch === '\\' && quote === '"' && i + 1 < raw.length) {
        i += 1;
        current += raw[i];
      } else {
        current += ch;
      }
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
    } else if (/\s/.test(ch)) {
      if (current.length > 0) {
        tokens.push(current);
        current = '';
      }
    } else {
      current += ch;
    }
  }
  if (current.length > 0) tokens.push(current);
  return tokens;
}

export function normalizeUnicodeDashArg(arg: string): string {
  if (/^[—–]+/.test(arg)) {
    return arg.replace(/^[—–]+/, '--');
  }
  return arg;
}

export function parseEnvLines(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split('\n')) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const eqIdx = trimmed.indexOf('=');
    if (eqIdx <= 0) continue;
    const key = trimmed.slice(0, eqIdx).trim();
    const val = trimmed.slice(eqIdx + 1).trim();
    if (key) out[key] = val;
  }
  return out;
}

export function fallbackInspectLocalPaths(paths: string[]): LocalPathInspection[] {
  return paths
    .map((p) => p.trim())
    .filter(Boolean)
    .map((p) => {
      const clean = p.replace(/[\\/]+$/, '');
      const name = clean.split(/[\\/]/).filter(Boolean).pop() || clean;
      const lower = name.toLowerCase();
      const hasExt = /\.[a-z0-9]+$/i.test(name);
      if (!hasExt || p.endsWith('/') || p.endsWith('\\')) {
        return {
          path: p,
          name,
          isDir: true,
          detectedKind: 'code_repo' as SourceKind,
          summary: '本地文件夹（自动扫描代码 / 接口 / 文档）',
        };
      }
      if (
        (lower.endsWith('.yaml') || lower.endsWith('.yml') || lower.endsWith('.json')) &&
        (lower.includes('openapi') || lower.includes('swagger') || lower.includes('api'))
      ) {
        return {
          path: p,
          name,
          isDir: false,
          detectedKind: 'openapi' as SourceKind,
          summary: 'OpenAPI / Swagger 契约',
        };
      }
      if (/\.(png|jpe?g|webp|svg)$/i.test(lower)) {
        return {
          path: p,
          name,
          isDir: false,
          detectedKind: 'image' as SourceKind,
          summary: '原型 / 架构图片',
        };
      }
      return {
        path: p,
        name,
        isDir: false,
        detectedKind: 'doc_file' as SourceKind,
        summary: '本地业务文档',
      };
    });
}
