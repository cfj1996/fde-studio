export interface EmployeeAuthUser {
  user_id: string;
  display_name?: string;
  role?: string;
  tenant_id?: string;
  authenticated?: boolean;
}

export interface EmployeeLoginPayload {
  username?: string;
  password?: string;
  user_id?: string;
  display_name?: string;
}

export async function checkImSsoOrCookie(
  authBaseUrl = '/api/v1',
  fetchImpl?: typeof fetch,
): Promise<{ authenticated: boolean; user: EmployeeAuthUser | null }> {
  const fetcher = fetchImpl ?? fetch.bind(globalThis);
  const res = await fetcher(`${authBaseUrl.replace(/\/$/, '')}/me`, {
    method: 'GET',
    credentials: 'include',
    headers: { Accept: 'application/json' },
  });
  if (res.status === 401) {
    return { authenticated: false, user: null };
  }
  if (!res.ok) {
    return { authenticated: true, user: null };
  }
  const body = (await res.json()) as { user?: EmployeeAuthUser } & EmployeeAuthUser;
  const user = body.user ?? body;
  return { authenticated: Boolean(user?.user_id), user: user?.user_id ? user : null };
}

export async function loginEmployeeCookie(
  payload: EmployeeLoginPayload,
  authBaseUrl = '/api/v1',
  fetchImpl?: typeof fetch,
): Promise<EmployeeAuthUser> {
  const fetcher = fetchImpl ?? fetch.bind(globalThis);
  const res = await fetcher(`${authBaseUrl.replace(/\/$/, '')}/auth/login`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
    body: JSON.stringify(payload),
  });
  if (!res.ok) {
    let msg = `登录失败（HTTP ${res.status}）`;
    try {
      const body = (await res.json()) as { error?: { message?: string } | string; message?: string };
      if (typeof body.error === 'object' && body.error?.message) msg = body.error.message;
      else if (typeof body.error === 'string' && body.error) msg = body.error;
      else if (body.message) msg = body.message;
    } catch {
      // ignore non-json
    }
    throw new Error(msg);
  }
  const body = (await res.json()) as { user?: EmployeeAuthUser } & EmployeeAuthUser;
  return body.user ?? body;
}
