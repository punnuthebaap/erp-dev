import { useRouter } from 'expo-router';
import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import type { MeResponse, PermissionCode, PermissionSet, User } from '@erp/types';
import { can } from '@erp/types';
import { api, setAuthFailureHandler, tokens } from './api';

interface SessionValue {
  user: User | null;
  tenant: MeResponse['tenant'];
  permissions: PermissionSet;
  status: 'loading' | 'authenticated' | 'anonymous';
  can: (code: PermissionCode) => boolean;
  login: (identifier: string, password: string) => Promise<void>;
  logout: () => Promise<void>;
}

const SessionContext = createContext<SessionValue | null>(null);

export function SessionProvider({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  const [user, setUser] = useState<User | null>(null);
  const [tenant, setTenant] = useState<MeResponse['tenant']>(undefined);
  const [permissions, setPermissions] = useState<PermissionSet>({});
  const [status, setStatus] = useState<SessionValue['status']>('loading');

  const clear = useCallback(async () => {
    await tokens.clear();
    setUser(null);
    setTenant(undefined);
    setPermissions({});
    setStatus('anonymous');
  }, []);

  useEffect(() => {
    setAuthFailureHandler(() => {
      void clear();
      router.replace('/login');
    });
  }, [clear, router]);

  /**
   * Cold start: tokens survive in the keychain, so the app restores the session
   * without a login screen. If /auth/me 401s, the client's own refresh runs first
   * and only a hard failure lands us in the catch.
   */
  useEffect(() => {
    let cancelled = false;

    (async () => {
      try {
        if (!(await tokens.getAccessToken())) throw new Error('no session');
        const me = await api.auth.me();
        if (cancelled) return;
        setUser(me.user);
        setTenant(me.tenant);
        setPermissions(me.permissions);
        setStatus('authenticated');
      } catch {
        if (!cancelled) void clear();
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [clear]);

  const login = useCallback(async (identifier: string, password: string) => {
    const res = await api.auth.login({ identifier, password });
    await tokens.setTokens(res.access_token, res.refresh_token);
    setUser(res.user);

    const me = await api.auth.me();
    setTenant(me.tenant);
    setPermissions(me.permissions);
    setStatus('authenticated');
  }, []);

  const logout = useCallback(async () => {
    const refresh = await tokens.getRefreshToken();
    await api.auth.logout(refresh ?? undefined).catch(() => undefined);
    await clear();
    router.replace('/login');
  }, [clear, router]);

  const value = useMemo<SessionValue>(
    () => ({
      user,
      tenant,
      permissions,
      status,
      can: (code) => can(permissions, code),
      login,
      logout,
    }),
    [user, tenant, permissions, status, login, logout],
  );

  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>;
}

export function useSession(): SessionValue {
  const ctx = useContext(SessionContext);
  if (!ctx) throw new Error('useSession must be used inside <SessionProvider>');
  return ctx;
}
