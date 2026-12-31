import { assertNoRawBase64Media } from '@fde/a2ui-kit';
import type {
  EmployeeLoginPayload,
  EmployeeLoginResponse,
  HostedApiErrorCode,
  HostedOAuthExchangeRequest,
  HostedOAuthStartResponse,
  HostedOAuthStatus,
  HostedPatchDraftRequest,
  HostedSendMessageRequest,
  HostedSessionState,
  UploadMediaResult,
  ValueSetQueryParams,
  ValueSetQueryResult,
} from './hostedTypes';

export * from './hostedTypes';

export class HostedApiError extends Error {
  readonly status: number;
  readonly code: HostedApiErrorCode;

  constructor(status: number, code: HostedApiErrorCode, message: string) {
    super(message);
    this.name = 'HostedApiError';
    this.status = status;
    this.code = code;
  }
}

export interface HostedSessionApiOptions {
  baseUrl?: string;
  authBaseUrl?: string;
  fetchImpl?: typeof fetch;
}

async function parseApiError(res: Response): Promise<HostedApiError> {
  try {
    const body = (await res.json()) as {
      error?: { code?: string; message?: string } | string;
      code?: string;
      message?: string;
    };
    if (body?.error && typeof body.error === 'object' && body.error.code) {
      return new HostedApiError(res.status, body.error.code, body.error.message || res.statusText);
    }
    if (typeof body?.code === 'string' && body.code) {
      const msg = typeof body.message === 'string' ? body.message : res.statusText;
      return new HostedApiError(res.status, body.code, msg);
    }
    if (typeof body?.error === 'string' && body.error) {
      return new HostedApiError(res.status, body.error, body.message || body.error);
    }
  } catch {
    // Non-JSON response falls back to HTTP status error.
  }
  const fallbackCode: HostedApiErrorCode =
    res.status === 401 ? 'unauthorized' : res.status === 403 ? 'forbidden' : 'bad_request';
  return new HostedApiError(res.status, fallbackCode, `HTTP ${res.status}: ${res.statusText}`);
}

export class HostedSessionApi {
  private readonly baseUrl: string;
  private readonly authBaseUrl: string;
  private readonly fetchImpl: typeof fetch;

  constructor(options: HostedSessionApiOptions = {}) {
    this.baseUrl = (options.baseUrl ?? '/api/v2/agent').replace(/\/$/, '');
    this.authBaseUrl = (options.authBaseUrl ?? '/api/v1').replace(/\/$/, '');
    this.fetchImpl = options.fetchImpl ?? fetch.bind(globalThis);
  }

  private async requestJson<T>(url: string, init: RequestInit): Promise<T> {
    const res = await this.fetchImpl(url, {
      ...init,
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        ...(init.headers ?? {}),
      },
    });
    if (!res.ok) {
      throw await parseApiError(res);
    }
    return (await res.json()) as T;
  }

  getSession(sessionId: string): Promise<HostedSessionState> {
    return this.requestJson(`${this.baseUrl}/sessions/${encodeURIComponent(sessionId)}`, {
      method: 'GET',
    });
  }

  createSession(packId: string): Promise<HostedSessionState> {
    return this.requestJson(`${this.baseUrl}/sessions`, {
      method: 'POST',
      body: JSON.stringify({ pack_id: packId }),
    });
  }

  async sendMessage(sessionId: string, req: HostedSendMessageRequest): Promise<HostedSessionState> {
    assertNoRawBase64Media(req);
    return this.requestJson(`${this.baseUrl}/sessions/${encodeURIComponent(sessionId)}/messages`, {
      method: 'POST',
      body: JSON.stringify(req),
    });
  }

  async patchDraft(sessionId: string, req: HostedPatchDraftRequest): Promise<HostedSessionState> {
    assertNoRawBase64Media(req);
    return this.requestJson(`${this.baseUrl}/sessions/${encodeURIComponent(sessionId)}/draft`, {
      method: 'PATCH',
      body: JSON.stringify(req),
    });
  }

  finishDraft(sessionId: string): Promise<HostedSessionState> {
    return this.requestJson(`${this.baseUrl}/sessions/${encodeURIComponent(sessionId)}/draft/finish`, {
      method: 'POST',
    });
  }

  confirmDraft(sessionId: string, confirmToken: string): Promise<HostedSessionState> {
    return this.requestJson(`${this.baseUrl}/sessions/${encodeURIComponent(sessionId)}/confirm`, {
      method: 'POST',
      body: JSON.stringify({ confirm_token: confirmToken }),
    });
  }

  startOAuth(packId: string, redirectUri: string): Promise<HostedOAuthStartResponse> {
    return this.requestJson(`${this.baseUrl}/oauth/${encodeURIComponent(packId)}/start`, {
      method: 'POST',
      body: JSON.stringify({ redirect_uri: redirectUri }),
    });
  }

  exchangeOAuth(packId: string, req: HostedOAuthExchangeRequest): Promise<HostedOAuthStatus> {
    return this.requestJson(`${this.baseUrl}/oauth/${encodeURIComponent(packId)}/exchange`, {
      method: 'POST',
      body: JSON.stringify(req),
    });
  }

  async queryValueSet(sessionId: string, params: ValueSetQueryParams): Promise<ValueSetQueryResult> {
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
    const url = `${this.baseUrl}/sessions/${encodeURIComponent(sessionId)}/value-sets/${encodeURIComponent(params.valueSetId)}${qs ? `?${qs}` : ''}`;
    const res = await this.fetchImpl(url, { method: 'GET', credentials: 'include' });
    if (!res.ok) {
      throw await parseApiError(res);
    }
    return (await res.json()) as ValueSetQueryResult;
  }

  async uploadMedia(sessionId: string, channelId: string, file: File): Promise<UploadMediaResult> {
    const fd = new FormData();
    fd.append('file', file);
    const url = `${this.baseUrl}/sessions/${encodeURIComponent(sessionId)}/uploads/${encodeURIComponent(channelId)}`;
    const res = await this.fetchImpl(url, {
      method: 'POST',
      credentials: 'include',
      body: fd,
    });
    if (!res.ok) {
      throw await parseApiError(res);
    }
    return (await res.json()) as UploadMediaResult;
  }

  loginEmployee(payload: EmployeeLoginPayload): Promise<EmployeeLoginResponse> {
    return this.requestJson(`${this.authBaseUrl}/auth/login`, {
      method: 'POST',
      body: JSON.stringify(payload),
    });
  }
}
