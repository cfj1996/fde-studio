export type StudioAccountRole =
  | 'tenant_admin'
  | 'operator'
  | 'auditor'
  | 'fde_developer'
  | 'member';

export interface StudioUserProfile {
  user_id: string;
  tenant_id: string;
  email: string;
  display_name: string;
  role: StudioAccountRole;
}

export type StudioAuthMode = 'password' | 'token';

export interface StudioAuthSession {
  mode: StudioAuthMode;
  hubUrl: string;
  tenantId: string;
  accessToken: string;
  sessionId?: string;
  expiresAt?: string;
  user?: StudioUserProfile;
}

export const DEFAULT_TENANT_ID = 'default';

export function buildCredentialKey(hubUrl: string, tenantId?: string): string {
  const normUrl = normalizeHubUrl(hubUrl);
  const normTenant = (tenantId?.trim() || DEFAULT_TENANT_ID);
  return `${normUrl}::${normTenant}`;
}

/**
 * Abstraction for storing rotating Refresh Tokens securely, isolated by (hubUrl, tenantId).
 * Desktop Tauri builds can inject an OS Keychain adapter; Web previews use in-memory only.
 * SECURITY RED LINE: Refresh Tokens MUST NEVER be persisted to localStorage.
 */
export interface CredentialStore {
  getRefreshToken(hubUrl: string, tenantId?: string): Promise<string | null>;
  setRefreshToken(hubUrl: string, token: string, tenantId?: string): Promise<void>;
  clearRefreshToken(hubUrl: string, tenantId?: string): Promise<void>;
}

export function createMemoryCredentialStore(): CredentialStore {
  const map = new Map<string, string>();
  return {
    async getRefreshToken(hubUrl, tenantId) {
      return map.get(buildCredentialKey(hubUrl, tenantId)) ?? null;
    },
    async setRefreshToken(hubUrl, token, tenantId) {
      map.set(buildCredentialKey(hubUrl, tenantId), token);
    },
    async clearRefreshToken(hubUrl, tenantId) {
      map.delete(buildCredentialKey(hubUrl, tenantId));
    },
  };
}

export class StudioAuthError extends Error {
  readonly code: string;
  readonly status: number;

  constructor(message: string, code = 'auth_error', status = 400) {
    super(message);
    this.name = 'StudioAuthError';
    this.code = code;
    this.status = status;
  }
}

export function normalizeHubUrl(url: string): string {
  const cleaned = url.trim().replace(/\/+$/, '');
  if (!cleaned) return '';
  try {
    const parsed = new URL(cleaned);
    const isLoopback = parsed.hostname === '127.0.0.1' || parsed.hostname === 'localhost';
    const hasCustomPort = Boolean(parsed.port && parsed.port !== '80' && parsed.port !== '443');
    if (isLoopback && !hasCustomPort && (parsed.pathname === '' || parsed.pathname === '/')) {
      return `${parsed.origin}/hub/api`;
    }
  } catch {
    // Keep non-URL strings untouched
  }
  return cleaned;
}

const ALLOWED_STUDIO_ROLES = new Set<StudioAccountRole>([
  'fde_developer',
  'tenant_admin',
  'operator',
]);

export interface PasswordLoginInput {
  hubUrl: string;
  tenantId?: string;
  email: string;
  password: string;
}

export class StudioAuthClient {
  private readonly store: CredentialStore;
  private session: StudioAuthSession | null = null;

  constructor(store: CredentialStore = createMemoryCredentialStore()) {
    this.store = store;
  }

  getSession(): StudioAuthSession | null {
    return this.session;
  }

  async loginWithPassword(input: PasswordLoginInput): Promise<StudioAuthSession> {
    const hubUrl = normalizeHubUrl(input.hubUrl);
    if (!hubUrl) {
      throw new StudioAuthError('请填写 FDE 中台地址', 'invalid_hub_url', 400);
    }
    const email = input.email.trim();
    if (!email || !input.password) {
      throw new StudioAuthError('请输入邮箱与密码', 'invalid_input', 400);
    }

    const body: Record<string, string> = {
      email,
      password: input.password,
      device_name: 'FDE Studio',
    };
    if (input.tenantId?.trim()) {
      body.tenant_id = input.tenantId.trim();
    }

    const resp = await fetch(`${hubUrl}/api/v1/auth/login`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Client-Type': 'desktop',
      },
      credentials: 'include',
      body: JSON.stringify(body),
    });
    const data = (await resp.json().catch(() => ({}))) as {
      access_token?: string;
      refresh_token?: string;
      session_id?: string;
      expires_at?: string;
      user?: StudioUserProfile;
      error?: { code?: string; message?: string };
    };

    if (!resp.ok || !data.access_token || !data.user) {
      throw new StudioAuthError(
        data.error?.message ?? '邮箱或密码错误',
        data.error?.code ?? 'login_failed',
        resp.status,
      );
    }

    if (!ALLOWED_STUDIO_ROLES.has(data.user.role)) {
      // Immediately revoke the server session before rejecting non-developer roles.
      try {
        await fetch(`${hubUrl}/api/v1/auth/logout`, {
          method: 'POST',
          headers: { Authorization: `Bearer ${data.access_token}` },
          credentials: 'include',
        });
      } catch {
        // best-effort logout
      }
      throw new StudioAuthError(
        `当前角色（${data.user.role}）无权登录 FDE Studio，仅限 FDE 开发者或企业主管理员使用`,
        'role_forbidden',
        403,
      );
    }

    const resolvedTenantId = data.user.tenant_id?.trim() || input.tenantId?.trim() || DEFAULT_TENANT_ID;
    if (data.refresh_token) {
      await this.store.setRefreshToken(hubUrl, data.refresh_token, resolvedTenantId);
    }
    this.session = {
      mode: 'password',
      hubUrl,
      tenantId: resolvedTenantId,
      accessToken: data.access_token,
      sessionId: data.session_id,
      expiresAt: data.expires_at,
      user: data.user,
    };
    return this.session;
  }

  connectWithToken(
    hubUrlRaw: string,
    tokenRaw: string,
    tenantIdRaw?: string,
  ): StudioAuthSession {
    const hubUrl = normalizeHubUrl(hubUrlRaw);
    const token = tokenRaw.trim();
    if (!hubUrl) {
      throw new StudioAuthError('请填写 FDE 中台地址', 'invalid_hub_url', 400);
    }
    if (!token) {
      throw new StudioAuthError('请输入开发者令牌', 'invalid_token', 400);
    }
    this.session = {
      mode: 'token',
      hubUrl,
      tenantId: tenantIdRaw?.trim() || DEFAULT_TENANT_ID,
      accessToken: token,
    };
    return this.session;
  }

  async refreshSession(): Promise<StudioAuthSession | null> {
    const current = this.session;
    if (!current || current.mode !== 'password') {
      return null;
    }
    const rt = await this.store.getRefreshToken(current.hubUrl, current.tenantId);
    const resp = await fetch(`${current.hubUrl}/api/v1/auth/refresh`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-Client-Type': 'desktop',
      },
      credentials: 'include',
      body: JSON.stringify(rt ? { refresh_token: rt } : {}),
    });
    if (!resp.ok) {
      await this.clearLocalSession();
      return null;
    }
    const data = (await resp.json().catch(() => ({}))) as {
      access_token?: string;
      refresh_token?: string;
      session_id?: string;
      expires_at?: string;
    };
    if (!data.access_token) {
      await this.clearLocalSession();
      return null;
    }
    if (data.refresh_token) {
      await this.store.setRefreshToken(current.hubUrl, data.refresh_token, current.tenantId);
    }
    this.session = {
      ...current,
      accessToken: data.access_token,
      sessionId: data.session_id ?? current.sessionId,
      expiresAt: data.expires_at ?? current.expiresAt,
    };
    return this.session;
  }

  async authFetch(path: string, init: RequestInit = {}, retried = false): Promise<Response> {
    const current = this.session;
    if (!current) {
      throw new StudioAuthError('请先登录 FDE 中台', 'unauthenticated', 401);
    }
    const url = path.startsWith('http') ? path : `${current.hubUrl}${path}`;
    const headers = new Headers(init.headers);
    headers.set('Authorization', `Bearer ${current.accessToken}`);

    const resp = await fetch(url, {
      ...init,
      headers,
      credentials: 'include',
    });

    if (resp.status === 401 && !retried && current.mode === 'password') {
      const refreshed = await this.refreshSession();
      if (refreshed) {
        return this.authFetch(path, init, true);
      }
    }
    return resp;
  }

  async logout(): Promise<void> {
    const current = this.session;
    if (current?.mode === 'password' && current.accessToken) {
      try {
        await fetch(`${current.hubUrl}/api/v1/auth/logout`, {
          method: 'POST',
          headers: { Authorization: `Bearer ${current.accessToken}` },
          credentials: 'include',
        });
      } catch {
        // best-effort logout
      }
    }
    await this.clearLocalSession();
  }

  private async clearLocalSession(): Promise<void> {
    const hubUrl = this.session?.hubUrl;
    const tenantId = this.session?.tenantId;
    this.session = null;
    if (hubUrl) {
      await this.store.clearRefreshToken(hubUrl, tenantId);
    }
  }
}
