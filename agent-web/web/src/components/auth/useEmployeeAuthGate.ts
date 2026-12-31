import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  fetchCurrentUser,
  logoutEmployee,
  type AgentAuthClientOptions,
  type AgentAuthUser,
} from '../../api/agentAuthClient';
import type { AgentApiClient } from '../../api/agentClient';

export type EmployeeAuthGateState = 'checking' | 'authenticated' | 'unauthorized' | 'ready';

export interface UseEmployeeAuthGateOptions {
  providedClient?: AgentApiClient;
  authMode?: 'auto' | 'live' | 'demo';
  authFetchImpl?: typeof fetch;
  authBaseUrl?: string;
}

function shouldProbeAuth(providedClient?: AgentApiClient, authMode?: 'auto' | 'live' | 'demo'): boolean {
  if (authMode === 'demo') return false;
  if (authMode === 'live') return true;
  if (providedClient && providedClient.getActiveMode() === 'demo') return false;
  return true;
}

export function useEmployeeAuthGate({
  providedClient,
  authMode,
  authFetchImpl,
  authBaseUrl,
}: UseEmployeeAuthGateOptions) {
  const probeEnabled = shouldProbeAuth(providedClient, authMode);
  const strictLive = authMode === 'live' || providedClient?.getActiveMode() === 'live';

  const authOptions = useMemo<AgentAuthClientOptions>(
    () => ({ baseUrl: authBaseUrl, fetchImpl: authFetchImpl }),
    [authBaseUrl, authFetchImpl],
  );

  const [gateState, setGateState] = useState<EmployeeAuthGateState>(() =>
    !probeEnabled ? 'ready' : strictLive ? 'checking' : 'ready',
  );
  const [authUser, setAuthUser] = useState<AgentAuthUser | null>(null);
  const [loggingOut, setLoggingOut] = useState(false);
  const [authRevision, setAuthRevision] = useState(0);

  useEffect(() => {
    if (!probeEnabled) {
      setGateState('ready');
      setAuthUser(null);
      return;
    }
    let active = true;
    void fetchCurrentUser(authOptions).then((res) => {
      if (!active) return;
      if (res.status === 'authenticated' && res.user) {
        setAuthUser(res.user);
        setGateState('authenticated');
        return;
      }
      if (res.status === 'unauthorized') {
        setAuthUser(null);
        setGateState('unauthorized');
        return;
      }
      setAuthUser(null);
      setGateState('ready');
    });
    return () => { active = false; };
  }, [probeEnabled, authOptions]);

  const handleLoginSuccess = useCallback((user: AgentAuthUser) => {
    setAuthUser(user);
    setGateState('authenticated');
    setAuthRevision((rev) => rev + 1);
  }, []);

  const handleUnauthorized = useCallback(() => {
    if (!probeEnabled) return;
    setAuthUser(null);
    setGateState('unauthorized');
  }, [probeEnabled]);

  const handleLogout = useCallback(async () => {
    setLoggingOut(true);
    try {
      await logoutEmployee(authOptions);
    } catch {
      // Even if server logout fails, transition to login gate so user can re-authenticate.
    } finally {
      setLoggingOut(false);
      setAuthUser(null);
      setGateState('unauthorized');
    }
  }, [authOptions]);

  return {
    gateState,
    authUser,
    loggingOut,
    authRevision,
    authOptions,
    handleLoginSuccess,
    handleLogout,
    handleUnauthorized,
  };
}
