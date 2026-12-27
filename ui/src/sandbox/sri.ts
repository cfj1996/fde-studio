/**
 * SRI SHA-256 verification, 300KB bundle budget enforcement, and CSP policy constants
 * for CustomWidgetSlot (Spec §6.4).
 */

export const MAX_WIDGET_BUNDLE_BYTES = 300 * 1024; // 300 KB gzip/bundle budget

/**
 * Network-isolated strict CSP enforced on CustomWidgetSlot iframes (Spec §5.2):
 * blocks fetch/XHR/WebSocket egress (`connect-src 'none'`) and restricts scripts to `'self'`.
 */
export const WIDGET_CSP_POLICY = "default-src 'none'; script-src 'self'; connect-src 'none'";

export interface ForbiddenApiScanResult {
  ok: boolean;
  violations: string[];
  reason?: string;
}

export interface SriVerificationResult {
  valid: boolean;
  expectedIntegrity: string;
  actualIntegrity: string;
  reason?: string;
}

export interface SizeBudgetResult {
  ok: boolean;
  sizeBytes: number;
  maxBytes: number;
  reason?: string;
}

function toBytes(input: string | Uint8Array): Uint8Array {
  if (typeof input === 'string') {
    return new TextEncoder().encode(input);
  }
  return input;
}

/**
 * Pure TypeScript FIPS 180-4 SHA-256 implementation so SRI verification works
 * deterministically across browsers, jsdom, and non-HTTPS dev contexts.
 */
const K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);

function sha256DigestSync(message: Uint8Array): Uint8Array {
  const bitLen = message.length * 8;
  const paddedLen = Math.ceil((message.length + 9) / 64) * 64;
  const padded = new Uint8Array(paddedLen);
  padded.set(message);
  padded[message.length] = 0x80;

  const view = new DataView(padded.buffer);
  view.setUint32(paddedLen - 8, Math.floor(bitLen / 0x100000000), false);
  view.setUint32(paddedLen - 4, bitLen >>> 0, false);

  let h0 = 0x6a09e667;
  let h1 = 0xbb67ae85;
  let h2 = 0x3c6ef372;
  let h3 = 0xa54ff53a;
  let h4 = 0x510e527f;
  let h5 = 0x9b05688c;
  let h6 = 0x1f83d9ab;
  let h7 = 0x5be0cd19;

  const w = new Uint32Array(64);
  for (let offset = 0; offset < paddedLen; offset += 64) {
    for (let i = 0; i < 16; i += 1) {
      w[i] = view.getUint32(offset + i * 4, false);
    }
    for (let i = 16; i < 64; i += 1) {
      const s0 = ((w[i - 15] >>> 7) | (w[i - 15] << 25)) ^ ((w[i - 15] >>> 18) | (w[i - 15] << 14)) ^ (w[i - 15] >>> 3);
      const s1 = ((w[i - 2] >>> 17) | (w[i - 2] << 15)) ^ ((w[i - 2] >>> 19) | (w[i - 2] << 13)) ^ (w[i - 2] >>> 10);
      w[i] = (w[i - 16] + s0 + w[i - 7] + s1) >>> 0;
    }

    let a = h0;
    let b = h1;
    let c = h2;
    let d = h3;
    let e = h4;
    let f = h5;
    let g = h6;
    let h = h7;

    for (let i = 0; i < 64; i += 1) {
      const S1 = ((e >>> 6) | (e << 26)) ^ ((e >>> 11) | (e << 21)) ^ ((e >>> 25) | (e << 7));
      const ch = (e & f) ^ (~e & g);
      const temp1 = (h + S1 + ch + K[i] + w[i]) >>> 0;
      const S0 = ((a >>> 2) | (a << 30)) ^ ((a >>> 13) | (a << 19)) ^ ((a >>> 22) | (a << 10));
      const maj = (a & b) ^ (a & c) ^ (b & c);
      const temp2 = (S0 + maj) >>> 0;

      h = g;
      g = f;
      f = e;
      e = (d + temp1) >>> 0;
      d = c;
      c = b;
      b = a;
      a = (temp1 + temp2) >>> 0;
    }

    h0 = (h0 + a) >>> 0;
    h1 = (h1 + b) >>> 0;
    h2 = (h2 + c) >>> 0;
    h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0;
    h5 = (h5 + f) >>> 0;
    h6 = (h6 + g) >>> 0;
    h7 = (h7 + h) >>> 0;
  }

  const out = new Uint8Array(32);
  const outView = new DataView(out.buffer);
  outView.setUint32(0, h0, false);
  outView.setUint32(4, h1, false);
  outView.setUint32(8, h2, false);
  outView.setUint32(12, h3, false);
  outView.setUint32(16, h4, false);
  outView.setUint32(20, h5, false);
  outView.setUint32(24, h6, false);
  outView.setUint32(28, h7, false);
  return out;
}

function bytesToHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

const BASE64_ALPHABET = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';

function bytesToBase64(bytes: Uint8Array): string {
  if (typeof btoa === 'function') {
    let binary = '';
    for (let i = 0; i < bytes.length; i += 1) {
      binary += String.fromCharCode(bytes[i]);
    }
    return btoa(binary);
  }
  let out = '';
  for (let i = 0; i < bytes.length; i += 3) {
    const b0 = bytes[i];
    const b1 = i + 1 < bytes.length ? bytes[i + 1] : 0;
    const b2 = i + 2 < bytes.length ? bytes[i + 2] : 0;
    const triplet = (b0 << 16) | (b1 << 8) | b2;
    out += BASE64_ALPHABET[(triplet >> 18) & 0x3f];
    out += BASE64_ALPHABET[(triplet >> 12) & 0x3f];
    out += i + 1 < bytes.length ? BASE64_ALPHABET[(triplet >> 6) & 0x3f] : '=';
    out += i + 2 < bytes.length ? BASE64_ALPHABET[triplet & 0x3f] : '=';
  }
  return out;
}

export async function computeSha256Bytes(input: string | Uint8Array): Promise<Uint8Array> {
  const bytes = toBytes(input);
  if (typeof crypto !== 'undefined' && crypto.subtle && typeof crypto.subtle.digest === 'function') {
    try {
      const buf = new Uint8Array(bytes).buffer;
      const digest = await crypto.subtle.digest('SHA-256', buf);
      return new Uint8Array(digest);
    } catch {
      // Fallback to pure JS SHA-256
    }
  }
  return sha256DigestSync(bytes);
}

export async function computeSha256Hex(input: string | Uint8Array): Promise<string> {
  return bytesToHex(await computeSha256Bytes(input));
}

export async function computeSha256Sri(input: string | Uint8Array): Promise<string> {
  return `sha256-${bytesToBase64(await computeSha256Bytes(input))}`;
}

export async function verifySriIntegrity(
  content: string | Uint8Array,
  expectedIntegrity: string,
): Promise<SriVerificationResult> {
  const actualIntegrity = await computeSha256Sri(content);
  if (!expectedIntegrity || !expectedIntegrity.startsWith('sha256-')) {
    return {
      valid: false,
      expectedIntegrity,
      actualIntegrity,
      reason: 'Expected SRI integrity must use sha256-<base64> format',
    };
  }
  const valid = expectedIntegrity.trim() === actualIntegrity;
  return {
    valid,
    expectedIntegrity,
    actualIntegrity,
    reason: valid ? undefined : 'SRI SHA-256 integrity mismatch — untrusted widget bundle rejected',
  };
}

export function checkWidgetSizeBudget(
  sizeBytes: number,
  maxBytes: number = MAX_WIDGET_BUNDLE_BYTES,
): SizeBudgetResult {
  const ok = sizeBytes >= 0 && sizeBytes <= maxBytes;
  return {
    ok,
    sizeBytes,
    maxBytes,
    reason: ok
      ? undefined
      : `Widget bundle (${(sizeBytes / 1024).toFixed(1)} KB) exceeds ${(maxBytes / 1024).toFixed(0)} KB budget`,
  };
}

const FORBIDDEN_API_PATTERNS: ReadonlyArray<{ label: string; pattern: RegExp }> = [
  { label: 'fetch()', pattern: /\bfetch\s*\(/ },
  { label: 'XMLHttpRequest', pattern: /\bXMLHttpRequest\b/ },
  { label: 'WebSocket', pattern: /\bWebSocket\b/ },
  { label: 'eval()', pattern: /\beval\s*\(/ },
  { label: 'new Function()', pattern: /\bnew\s+Function\s*\(/ },
  { label: 'importScripts()', pattern: /\bimportScripts\s*\(/ },
];

/**
 * Defense-in-depth static check rejecting widget bundles that reference forbidden
 * network or dynamic code-execution escape APIs (Spec §5.2, Review Focus #5).
 */
export function scanWidgetBundleForbiddenApis(
  content: string | Uint8Array,
): ForbiddenApiScanResult {
  const text = typeof content === 'string' ? content : new TextDecoder().decode(content);
  const violations: string[] = [];
  for (const { label, pattern } of FORBIDDEN_API_PATTERNS) {
    if (pattern.test(text)) {
      violations.push(label);
    }
  }
  return {
    ok: violations.length === 0,
    violations,
    reason:
      violations.length === 0
        ? undefined
        : `Widget bundle references forbidden API(s): ${violations.join(', ')}`,
  };
}
