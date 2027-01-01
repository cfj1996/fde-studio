import {
  ProtocolApiError,
  type ApiErrorCode,
  type ApiErrorEnvelope,
  type InboxSummary,
  type RawInboxCounts,
} from '../types/protocol';

export interface SdkClientOptions {
  baseUrl?: string;
  authBaseUrl?: string;
  fetchImpl?: typeof fetch;
}

export function resolveFetch(fetchImpl?: typeof fetch): typeof fetch {
  if (fetchImpl) return fetchImpl;
  if (typeof globalThis.fetch === 'function') {
    return globalThis.fetch.bind(globalThis);
  }
  throw new Error('Global fetch is unavailable; provide fetchImpl in SdkClientOptions');
}

export function createIdempotencyKey(prefix = 'idem'): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `${prefix}_${crypto.randomUUID()}`;
  }
  return `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 10)}`;
}

export async function parseProtocolError(res: Response): Promise<ProtocolApiError> {
  try {
    const body = (await res.json()) as ApiErrorEnvelope;
    if (body?.error && typeof body.error === 'object' && body.error.code) {
      return new ProtocolApiError(res.status, body.error.code, body.error.message || res.statusText);
    }
    if (typeof body?.code === 'string' && body.code) {
      return new ProtocolApiError(res.status, body.code, body.message || res.statusText);
    }
    if (typeof body?.error === 'string' && body.error) {
      return new ProtocolApiError(res.status, body.error, body.message || body.error);
    }
  } catch {
    // Fall through to status-based error when response body is not JSON.
  }
  const fallback: ApiErrorCode =
    res.status === 401
      ? 'unauthorized'
      : res.status === 403
        ? 'forbidden'
        : res.status === 404
          ? 'not_found'
          : res.status === 409
            ? 'conflict'
            : 'bad_request';
  return new ProtocolApiError(res.status, fallback, `HTTP ${res.status}: ${res.statusText}`);
}

export async function requestJson<T>(
  fetchImpl: typeof fetch,
  url: string,
  init: RequestInit = {},
): Promise<T> {
  const headers: Record<string, string> = {
    ...(init.headers as Record<string, string> | undefined),
  };
  if (init.body !== undefined && !(init.body instanceof FormData) && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json';
  }
  const res = await fetchImpl(url, {
    ...init,
    credentials: 'include',
    headers,
  });
  if (!res.ok) {
    throw await parseProtocolError(res);
  }
  if (res.status === 204) {
    return undefined as T;
  }
  return (await res.json()) as T;
}

export function normalizeInboxSummary(
  counts?: RawInboxCounts,
  existing?: InboxSummary,
): InboxSummary {
  if (existing) return existing;
  return {
    pending_approval_count: counts?.pending_approval ?? 0,
    active_draft_count: counts?.active_drafts ?? 0,
    manual_review_count: counts?.manual_review ?? 0,
    oauth_pending_count: counts?.oauth_pending ?? 0,
  };
}
