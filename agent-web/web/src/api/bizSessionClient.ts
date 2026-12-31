import { assertNoRawBase64Media } from '@fde/a2ui-kit';
import { BizSessionDemoEngine } from './bizSessionDemo';
import {
  BizApiError,
  type ApiErrorEnvelope,
  type AvailablePack,
  type BizSessionState,
  type CreateBizSessionRequest,
  type OAuthDisconnectResponse,
  type OAuthExchangeRequest,
  type OAuthStartResponse,
  type OAuthStatus,
  type PackCapabilities,
  type PatchDraftRequest,
  type SendBizMessageRequest,
} from './bizSessionTypes';

export { BizApiError } from './bizSessionTypes';
export type * from './bizSessionTypes';

export interface BizSessionClientOptions {
  baseUrl?: string;
  mode?: 'auto' | 'demo' | 'live';
  fetchImpl?: typeof fetch;
}

const FALLBACK_STATUSES = new Set([404, 502, 503, 504]);

async function parseErrorEnvelope(res: Response): Promise<BizApiError> {
  try {
    const body = (await res.json()) as Partial<ApiErrorEnvelope>;
    if (body?.error?.code) {
      return new BizApiError(res.status, body.error.code, body.error.message || res.statusText);
    }
  } catch {
    // Fall through to generic HTTP error when response is non-JSON.
  }
  const fallbackCode = res.status === 401 ? 'unauthorized' : res.status === 403 ? 'forbidden' : 'bad_request';
  return new BizApiError(res.status, fallbackCode, `HTTP ${res.status}: ${res.statusText}`);
}

export class BizSessionClient {
  private readonly baseUrl: string;
  private readonly mode: 'auto' | 'demo' | 'live';
  private readonly fetchImpl?: typeof fetch;
  private readonly demo = new BizSessionDemoEngine();
  private activeMode: 'live' | 'demo';

  constructor(options: BizSessionClientOptions = {}) {
    this.baseUrl = (options.baseUrl ?? '/api/v2/agent').replace(/\/$/, '');
    this.mode = options.mode ?? 'auto';
    this.fetchImpl = options.fetchImpl ?? (typeof fetch !== 'undefined' ? fetch.bind(globalThis) : undefined);
    this.activeMode = this.mode === 'live' ? 'live' : 'demo';
  }

  getActiveMode(): 'live' | 'demo' {
    return this.activeMode;
  }

  getDemoEngine(): BizSessionDemoEngine {
    return this.demo;
  }

  private async request<T>(path: string, init: RequestInit, fallback: () => T): Promise<T> {
    if (this.mode === 'demo' || !this.fetchImpl) {
      this.activeMode = 'demo';
      return fallback();
    }
    try {
      const res = await this.fetchImpl(`${this.baseUrl}${path}`, {
        credentials: 'include',
        ...init,
        headers: {
          'Content-Type': 'application/json',
          ...(init.headers ?? {}),
        },
      });
      if (!res.ok) {
        const apiErr = await parseErrorEnvelope(res);
        if (this.mode === 'auto' && FALLBACK_STATUSES.has(res.status)) {
          this.activeMode = 'demo';
          return fallback();
        }
        throw apiErr;
      }
      this.activeMode = 'live';
      return (await res.json()) as T;
    } catch (err) {
      if (err instanceof BizApiError || this.mode === 'live') {
        throw err;
      }
      this.activeMode = 'demo';
      return fallback();
    }
  }

  // 1. GET /api/v2/agent/oauth/{packId}/status
  getOAuthStatus(packId: string): Promise<OAuthStatus> {
    return this.request(
      `/oauth/${encodeURIComponent(packId)}/status`,
      { method: 'GET' },
      () => this.demo.getOAuthStatus(packId),
    );
  }

  // 2. POST /api/v2/agent/oauth/{packId}/start
  startOAuth(packId: string, redirectUri: string): Promise<OAuthStartResponse> {
    return this.request(
      `/oauth/${encodeURIComponent(packId)}/start`,
      { method: 'POST', body: JSON.stringify({ redirect_uri: redirectUri }) },
      () => this.demo.startOAuth(packId, redirectUri),
    );
  }

  // 3. POST /api/v2/agent/oauth/{packId}/exchange
  exchangeOAuth(packId: string, req: OAuthExchangeRequest): Promise<OAuthStatus> {
    return this.request(
      `/oauth/${encodeURIComponent(packId)}/exchange`,
      { method: 'POST', body: JSON.stringify(req) },
      () => this.demo.exchangeOAuth(packId, req),
    );
  }

  // 4. POST /api/v2/agent/oauth/{packId}/disconnect
  disconnectOAuth(packId: string): Promise<OAuthDisconnectResponse> {
    return this.request(
      `/oauth/${encodeURIComponent(packId)}/disconnect`,
      { method: 'POST' },
      () => this.demo.disconnectOAuth(packId),
    );
  }

  // 4b. GET /api/v2/agent/packs
  async listPacks(): Promise<AvailablePack[]> {
    const raw = await this.request<AvailablePack[] | { packs?: AvailablePack[] }>(
      '/packs',
      { method: 'GET' },
      () => this.demo.listPacks(),
    );
    if (Array.isArray(raw)) return raw;
    return Array.isArray(raw?.packs) ? raw.packs : [];
  }

  // 5. GET /api/v2/agent/packs/{packId}/capabilities
  getCapabilities(packId: string): Promise<PackCapabilities> {
    return this.request(
      `/packs/${encodeURIComponent(packId)}/capabilities`,
      { method: 'GET' },
      () => this.demo.getCapabilities(packId),
    );
  }

  // 6. POST /api/v2/agent/sessions
  createSession(req: CreateBizSessionRequest): Promise<BizSessionState> {
    return this.request(
      '/sessions',
      { method: 'POST', body: JSON.stringify(req) },
      () => this.demo.createSession(req),
    );
  }

  // 7. GET /api/v2/agent/sessions/{sessionId}
  getSession(sessionId: string): Promise<BizSessionState> {
    return this.request(
      `/sessions/${encodeURIComponent(sessionId)}`,
      { method: 'GET' },
      () => this.demo.getSession(sessionId),
    );
  }

  // 8. PATCH /api/v2/agent/sessions/{sessionId}/mode
  setSessionMode(sessionId: string, degraded: boolean): Promise<BizSessionState> {
    return this.request(
      `/sessions/${encodeURIComponent(sessionId)}/mode`,
      { method: 'PATCH', body: JSON.stringify({ degraded }) },
      () => this.demo.setMode(sessionId, degraded),
    );
  }

  // 9. POST /api/v2/agent/sessions/{sessionId}/messages
  sendMessage(sessionId: string, req: SendBizMessageRequest): Promise<BizSessionState> {
    assertNoRawBase64Media(req);
    return this.request(
      `/sessions/${encodeURIComponent(sessionId)}/messages`,
      { method: 'POST', body: JSON.stringify(req) },
      () => this.demo.sendMessage(sessionId, req),
    );
  }

  // 10. PATCH /api/v2/agent/sessions/{sessionId}/draft
  patchDraft(sessionId: string, req: PatchDraftRequest): Promise<BizSessionState> {
    assertNoRawBase64Media(req);
    return this.request(
      `/sessions/${encodeURIComponent(sessionId)}/draft`,
      { method: 'PATCH', body: JSON.stringify(req) },
      () => this.demo.patchDraft(sessionId, req),
    );
  }

  // 11. POST /api/v2/agent/sessions/{sessionId}/draft/finish
  finishDraft(sessionId: string): Promise<BizSessionState> {
    return this.request(
      `/sessions/${encodeURIComponent(sessionId)}/draft/finish`,
      { method: 'POST' },
      () => this.demo.finishDraft(sessionId),
    );
  }

  // 12. POST /api/v2/agent/sessions/{sessionId}/confirm
  confirmDraft(sessionId: string, confirmToken: string): Promise<BizSessionState> {
    return this.request(
      `/sessions/${encodeURIComponent(sessionId)}/confirm`,
      { method: 'POST', body: JSON.stringify({ confirm_token: confirmToken }) },
      () => this.demo.confirmDraft(sessionId, confirmToken),
    );
  }

  // 13. GET /api/v2/agent/sessions/{sessionId}/value-sets/{valueSetId}
  async queryValueSet(
    sessionId: string,
    params: import('@fde/a2ui-kit').ValueSetQueryParams,
  ): Promise<import('@fde/a2ui-kit').ValueSetQueryResult> {
    const sp = new URLSearchParams();
    if (params.q) sp.set('q', params.q);
    if (params.parentId) sp.set('parent_id', params.parentId);
    if (params.ids && params.ids.length > 0) sp.set('ids', params.ids.join(','));
    if (params.page) sp.set('page', String(params.page));
    if (params.pageSize) sp.set('page_size', String(params.pageSize));
    for (const [k, v] of Object.entries(params.deps ?? {})) {
      sp.set(`dep.${k}`, v);
    }
    const qs = sp.toString();
    const path = `/sessions/${encodeURIComponent(sessionId)}/value-sets/${encodeURIComponent(params.valueSetId)}${qs ? `?${qs}` : ''}`;
    if (this.mode === 'demo' || !this.fetchImpl) {
      throw new BizApiError(501, 'not_found', '当前处于离线演示模式，未连接实时远程数据源');
    }
    const res = await this.fetchImpl(`${this.baseUrl}${path}`, {
      method: 'GET',
      credentials: 'include',
    });
    if (!res.ok) {
      throw await parseErrorEnvelope(res);
    }
    return (await res.json()) as import('@fde/a2ui-kit').ValueSetQueryResult;
  }

  // 14. POST /api/v2/agent/sessions/{sessionId}/uploads/{channelId}
  async uploadMedia(
    sessionId: string,
    channelId: string,
    file: File,
  ): Promise<import('@fde/a2ui-kit').UploadMediaResult> {
    if (this.mode === 'demo' || !this.fetchImpl) {
      throw new BizApiError(501, 'not_found', '当前处于离线演示模式，未连接实时上传通道');
    }
    const fd = new FormData();
    fd.append('file', file);
    const res = await this.fetchImpl(
      `${this.baseUrl}/sessions/${encodeURIComponent(sessionId)}/uploads/${encodeURIComponent(channelId)}`,
      {
        method: 'POST',
        credentials: 'include',
        body: fd,
      },
    );
    if (!res.ok) {
      throw await parseErrorEnvelope(res);
    }
    return (await res.json()) as import('@fde/a2ui-kit').UploadMediaResult;
  }
}

export function createBizSessionClient(options?: BizSessionClientOptions): BizSessionClient {
  return new BizSessionClient(options);
}
