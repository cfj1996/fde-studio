import type { AssetPolicy, AssetRef, PresignResponse } from '../types/a2ui';
import { computeSha256Hex } from '../sandbox/sri';
import { isBase64DataUri, RawMediaBlobForbiddenError } from './base64Guard';

export interface PreviewUrlResult {
  assetId: string;
  previewUrl: string;
  expiresAt: string;
  ttlSeconds: number;
}

export interface AssetClientOptions {
  baseUrl?: string;
  authToken?: string;
  fetchImpl?: typeof fetch;
}

export interface AssetUploadContext {
  workspaceId: string;
  namespace: string;
  ownerId: string;
  policy: AssetPolicy;
}

export interface AssetClientLike {
  uploadR1DirectToOss: (file: File, ctx: AssetUploadContext) => Promise<AssetRef>;
  uploadR2HubStaging: (file: File, ctx: AssetUploadContext) => Promise<AssetRef>;
  getPreviewUrl: (assetId: string) => Promise<PreviewUrlResult>;
}

export function validateFileAgainstPolicy(file: File, policy: AssetPolicy, existingCount: number): void {
  if (existingCount >= policy.maxCount) {
    throw new Error(`Maximum file count (${policy.maxCount}) reached for policy "${policy.id}"`);
  }
  if (file.size > policy.maxSizeBytes) {
    const maxMb = (policy.maxSizeBytes / (1024 * 1024)).toFixed(1);
    throw new Error(`File "${file.name}" exceeds maximum size of ${maxMb} MB`);
  }
  const mime = file.type || 'application/octet-stream';
  if (policy.allowedMimes.length > 0 && !policy.allowedMimes.includes(mime)) {
    throw new Error(`MIME type "${mime}" is not permitted (allowed: ${policy.allowedMimes.join(', ')})`);
  }
}

export function assertValidAssetRef(ref: unknown): asserts ref is AssetRef {
  if (typeof ref === 'string' && isBase64DataUri(ref)) {
    throw new RawMediaBlobForbiddenError(['$']);
  }
  if (!ref || typeof ref !== 'object') {
    throw new Error('Asset value must be a structured AssetRef object');
  }
  const candidate = ref as Partial<AssetRef>;
  if (typeof candidate.objectKey === 'string' && isBase64DataUri(candidate.objectKey)) {
    throw new RawMediaBlobForbiddenError(['$.objectKey']);
  }
  if (!candidate.assetId || !candidate.objectKey || !candidate.mode) {
    throw new Error('AssetRef requires assetId, mode, and objectKey');
  }
}

async function readFileBytes(file: File): Promise<Uint8Array> {
  if (typeof file.arrayBuffer === 'function') {
    return new Uint8Array(await file.arrayBuffer());
  }
  return new Promise<Uint8Array>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      if (reader.result instanceof ArrayBuffer) {
        resolve(new Uint8Array(reader.result));
      } else {
        resolve(new Uint8Array());
      }
    };
    reader.onerror = () => reject(reader.error ?? new Error('Failed to read file'));
    reader.readAsArrayBuffer(file);
  });
}

/**
 * Dual-mode Asset Client aligned with Enterprise Hub `/api/v1/assets/*`:
 * - Mode R1 (Direct-to-OSS): presign -> direct PUT to OSS (zero bytes through Hub) -> confirm
 * - Mode R2 (Hub Staging): upload -> staging bucket + <=60s signed preview URL
 */
export class AssetClient implements AssetClientLike {
  private readonly baseUrl: string;
  private readonly authToken?: string;
  private readonly fetchImpl: typeof fetch;

  constructor(options: AssetClientOptions = {}) {
    this.baseUrl = (options.baseUrl ?? '').replace(/\/$/, '');
    this.authToken = options.authToken;
    this.fetchImpl = options.fetchImpl ?? fetch.bind(globalThis);
  }

  async uploadR1DirectToOss(file: File, ctx: AssetUploadContext): Promise<AssetRef> {
    const mime = file.type || 'application/octet-stream';
    const bytes = await readFileBytes(file);
    const sha256 = await computeSha256Hex(bytes);

    // Step 1: Request <=5m presigned PUT URL from Hub
    const presignRes = await this.fetchImpl(`${this.baseUrl}/api/v1/assets/presign`, {
      method: 'POST',
      headers: this.buildJsonHeaders(),
      body: JSON.stringify({
        policyId: ctx.policy.id,
        workspaceId: ctx.workspaceId,
        namespace: ctx.namespace,
        fileName: file.name,
        mime,
        sizeBytes: file.size,
      }),
    });
    if (!presignRes.ok) {
      throw new Error(`R1 presign failed with HTTP ${presignRes.status}`);
    }
    const presign = (await presignRes.json()) as PresignResponse;

    // Step 2: PUT binary directly to business OSS (never traversing Enterprise Hub)
    const putHeaders: Record<string, string> = {
      'Content-Type': mime,
      ...(presign.headers ?? {}),
    };
    const putRes = await this.fetchImpl(presign.uploadUrl, {
      method: presign.method || 'PUT',
      headers: putHeaders,
      body: file,
    });
    if (!putRes.ok) {
      throw new Error(`R1 direct OSS PUT failed with HTTP ${putRes.status}`);
    }

    // Step 3: Confirm upload with Hub to register structured AssetRef
    const confirmRes = await this.fetchImpl(`${this.baseUrl}/api/v1/assets/confirm`, {
      method: 'POST',
      headers: this.buildJsonHeaders(),
      body: JSON.stringify({
        assetId: presign.assetId,
        sha256,
        sizeBytes: file.size,
        fileName: file.name,
      }),
    });
    if (!confirmRes.ok) {
      throw new Error(`R1 confirm failed with HTTP ${confirmRes.status}`);
    }
    const confirmed = (await confirmRes.json()) as AssetRef;
    assertValidAssetRef(confirmed);
    return {
      ...confirmed,
      fileName: confirmed.fileName ?? file.name,
      directFinalBucket: confirmed.directFinalBucket ?? ctx.policy.directFinalBucket,
    };
  }

  async uploadR2HubStaging(file: File, ctx: AssetUploadContext): Promise<AssetRef> {
    const formData = new FormData();
    formData.append('file', file);
    formData.append('policyId', ctx.policy.id);
    formData.append('workspaceId', ctx.workspaceId);
    formData.append('namespace', ctx.namespace);

    const headers: Record<string, string> = {};
    if (this.authToken) {
      headers.Authorization = `Bearer ${this.authToken}`;
    }

    const res = await this.fetchImpl(`${this.baseUrl}/api/v1/assets/upload`, {
      method: 'POST',
      headers,
      body: formData,
    });
    if (!res.ok) {
      throw new Error(`R2 staging upload failed with HTTP ${res.status}`);
    }
    const ref = (await res.json()) as AssetRef;
    assertValidAssetRef(ref);
    return {
      ...ref,
      fileName: ref.fileName ?? file.name,
    };
  }

  async getPreviewUrl(assetId: string): Promise<PreviewUrlResult> {
    const res = await this.fetchImpl(
      `${this.baseUrl}/api/v1/assets/${encodeURIComponent(assetId)}/preview`,
      {
        method: 'GET',
        headers: this.buildJsonHeaders(),
      },
    );
    if (!res.ok) {
      throw new Error(`Preview URL fetch failed with HTTP ${res.status}`);
    }
    const payload = (await res.json()) as Partial<PreviewUrlResult>;
    const ttlSeconds = Math.min(payload.ttlSeconds ?? 60, 60);
    if (!payload.previewUrl || isBase64DataUri(payload.previewUrl)) {
      throw new RawMediaBlobForbiddenError(['$.previewUrl']);
    }
    return {
      assetId,
      previewUrl: payload.previewUrl,
      expiresAt: payload.expiresAt ?? new Date(Date.now() + ttlSeconds * 1000).toISOString(),
      ttlSeconds,
    };
  }

  private buildJsonHeaders(): Record<string, string> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
    };
    if (this.authToken) {
      headers.Authorization = `Bearer ${this.authToken}`;
    }
    return headers;
  }
}
