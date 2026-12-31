/**
 * Employee BFF authentication client for /api/v1/me, /api/v1/auth/login, /api/v1/auth/logout.
 * Strictly uses HttpOnly + SameSite=Lax cookies (`credentials: 'include'`).
 * Never stores tokens or secrets in browser storage.
 */

export interface AgentAuthUser {
  user_id: string;
  display_name: string;
  role: string;
  tenant_id?: string;
  authenticated: boolean;
}

export type AuthFetchStatus = 'authenticated' | 'unauthorized' | 'unavailable';

export interface FetchCurrentUserResult {
  user: AgentAuthUser | null;
  status: AuthFetchStatus;
}

export interface LoginEmployeeParams {
  email?: string;
  password?: string;
  user_id?: string;
  display_name?: string;
}

export interface AgentAuthClientOptions {
  baseUrl?: string;
  fetchImpl?: typeof fetch;
}

function resolveFetch(fetchImpl?: typeof fetch): typeof fetch | undefined {
  return fetchImpl ?? (typeof fetch !== 'undefined' ? fetch.bind(globalThis) : undefined);
}

function normalizeUser(raw: unknown): AgentAuthUser | null {
  if (!raw || typeof raw !== 'object') return null;
  const candidate =
    'user' in raw && raw.user && typeof raw.user === 'object'
      ? (raw.user as Record<string, unknown>)
      : (raw as Record<string, unknown>);
  const userId = typeof candidate.user_id === 'string' ? candidate.user_id.trim() : '';
  if (!userId) return null;
  const displayName =
    typeof candidate.display_name === 'string' && candidate.display_name.trim()
      ? candidate.display_name.trim()
      : userId;
  const role = typeof candidate.role === 'string' && candidate.role.trim() ? candidate.role.trim() : 'operator';
  const tenantId =
    typeof candidate.tenant_id === 'string' && candidate.tenant_id.trim()
      ? candidate.tenant_id.trim()
      : undefined;
  return {
    user_id: userId,
    display_name: displayName,
    role,
    tenant_id: tenantId,
    authenticated: candidate.authenticated !== false,
  };
}

async function extractErrorMessage(res: Response, fallback: string): Promise<string> {
  try {
    const body = (await res.json()) as {
      error?: { message?: string } | string;
      message?: string;
    };
    if (typeof body?.error === 'object' && body.error?.message) return body.error.message;
    if (typeof body?.error === 'string' && body.error) return body.error;
    if (typeof body?.message === 'string' && body.message) return body.message;
  } catch {
    // Non-JSON response body; use fallback.
  }
  return fallback;
}

export async function fetchCurrentUser(
  options: AgentAuthClientOptions = {},
): Promise<FetchCurrentUserResult> {
  const fetcher = resolveFetch(options.fetchImpl);
  if (!fetcher) return { user: null, status: 'unavailable' };
  const baseUrl = (options.baseUrl ?? '/api/v1').replace(/\/$/, '');

  try {
    const res = await fetcher(`${baseUrl}/me`, {
      method: 'GET',
      credentials: 'include',
      headers: { Accept: 'application/json' },
    });
    if (res.status === 401) {
      return { user: null, status: 'unauthorized' };
    }
    if (!res.ok) {
      return { user: null, status: 'unavailable' };
    }
    const user = normalizeUser(await res.json());
    if (!user) {
      return { user: null, status: 'unauthorized' };
    }
    return { user, status: 'authenticated' };
  } catch {
    return { user: null, status: 'unavailable' };
  }
}

export async function loginEmployee(
  params: LoginEmployeeParams,
  options: AgentAuthClientOptions = {},
): Promise<AgentAuthUser> {
  const fetcher = resolveFetch(options.fetchImpl);
  if (!fetcher) {
    throw new Error('当前环境不支持网络请求');
  }
  const baseUrl = (options.baseUrl ?? '/api/v1').replace(/\/$/, '');
  const payload: Record<string, string> = {};
  if (params.email?.trim()) payload.email = params.email.trim();
  if (params.password) payload.password = params.password;
  if (params.user_id?.trim()) payload.user_id = params.user_id.trim();
  if (params.display_name?.trim()) payload.display_name = params.display_name.trim();

  const res = await fetcher(`${baseUrl}/auth/login`, {
    method: 'POST',
    credentials: 'include',
    headers: {
      'Content-Type': 'application/json',
      Accept: 'application/json',
    },
    body: JSON.stringify(payload),
  });
  if (!res.ok) {
    const message = await extractErrorMessage(res, `登录失败（HTTP ${res.status}）`);
    throw new Error(message);
  }
  const user = normalizeUser(await res.json());
  if (!user) {
    throw new Error('登录响应缺少员工身份信息');
  }
  return user;
}

export async function logoutEmployee(options: AgentAuthClientOptions = {}): Promise<void> {
  const fetcher = resolveFetch(options.fetchImpl);
  if (!fetcher) return;
  const baseUrl = (options.baseUrl ?? '/api/v1').replace(/\/$/, '');
  const res = await fetcher(`${baseUrl}/auth/logout`, {
    method: 'POST',
    credentials: 'include',
    headers: { Accept: 'application/json' },
  });
  if (!res.ok && res.status !== 401) {
    const message = await extractErrorMessage(res, `退出登录失败（HTTP ${res.status}）`);
    throw new Error(message);
  }
}
