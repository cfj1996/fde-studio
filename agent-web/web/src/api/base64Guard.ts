/**
 * Client-side Base64 media blob guard.
 * Spec §6.7: Messages, tool arguments, and Workspace DataModel MUST NEVER carry
 * inline `data:*;base64,...` media blobs — only structured `AssetRef` objects
 * uploaded through R1 Direct-to-OSS or R2 Hub Staging are allowed.
 */

const DATA_URI_BASE64_REGEX =
  /data:[a-zA-Z0-9!#$&^_.+-]+\/[a-zA-Z0-9!#$&^_.+-]+(?:;[a-zA-Z0-9=._-]+)*;base64,[A-Za-z0-9+/=\s]*/i;

export class RawMediaBlobForbiddenError extends Error {
  readonly code = 'ERR_RAW_MEDIA_BLOB_FORBIDDEN' as const;
  readonly paths: string[];

  constructor(paths: string[]) {
    super(
      `禁止在消息或工作区状态中携带 Base64 媒体数据（请使用 R1/R2 上传通道生成 AssetRef）。违规字段: ${paths.join(', ')}`,
    );
    this.name = 'RawMediaBlobForbiddenError';
    this.paths = paths;
  }
}

export function isBase64DataUri(value: unknown): boolean {
  return typeof value === 'string' && DATA_URI_BASE64_REGEX.test(value);
}

export function findBase64Paths(
  value: unknown,
  currentPath = '$',
  seen = new WeakSet<object>(),
): string[] {
  if (typeof value === 'string') {
    return DATA_URI_BASE64_REGEX.test(value) ? [currentPath] : [];
  }
  if (value === null || typeof value !== 'object') {
    return [];
  }
  if (seen.has(value)) {
    return [];
  }
  seen.add(value);

  const hits: string[] = [];
  if (Array.isArray(value)) {
    for (let i = 0; i < value.length; i += 1) {
      hits.push(...findBase64Paths(value[i], `${currentPath}[${i}]`, seen));
    }
  } else {
    for (const [key, entry] of Object.entries(value as Record<string, unknown>)) {
      hits.push(...findBase64Paths(entry, `${currentPath}.${key}`, seen));
    }
  }
  return hits;
}

export function containsRawBase64Media(value: unknown): boolean {
  return findBase64Paths(value).length > 0;
}

export function assertNoRawBase64Media(value: unknown): void {
  const paths = findBase64Paths(value);
  if (paths.length > 0) {
    throw new RawMediaBlobForbiddenError(paths);
  }
}
