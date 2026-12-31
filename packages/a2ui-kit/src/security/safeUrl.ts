const DANGEROUS_SCHEME_RE = /^(javascript|data|vbscript|file):/i;

/**
 * Legacy page paths MUST be static relative paths starting with a single '/'
 * (never protocol-relative '//', absolute external URLs, or path traversal '..').
 */
export function isSafeLegacyPageUrl(raw?: string): boolean {
  if (!raw) return false;
  const trimmed = raw.trim();
  if (!trimmed.startsWith('/') || trimmed.startsWith('//')) return false;
  if (DANGEROUS_SCHEME_RE.test(trimmed)) return false;
  if (trimmed.includes('\\') || trimmed.includes('..')) return false;
  return true;
}

export function isBase64DataUri(raw?: string): boolean {
  if (!raw) return false;
  return /^data:/i.test(raw.trim());
}

export function sanitizeMediaUrl(raw?: string): string | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  if (!trimmed || isBase64DataUri(trimmed) || DANGEROUS_SCHEME_RE.test(trimmed)) {
    return null;
  }
  if (trimmed.startsWith('https://') || trimmed.startsWith('http://') || trimmed.startsWith('/')) {
    if (trimmed.startsWith('//')) return null;
    return trimmed;
  }
  return null;
}

export function sanitizeHref(raw?: string): string | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  if (!trimmed || DANGEROUS_SCHEME_RE.test(trimmed)) return null;
  if (trimmed.startsWith('https://') || trimmed.startsWith('http://') || isSafeLegacyPageUrl(trimmed)) {
    return trimmed;
  }
  return null;
}
