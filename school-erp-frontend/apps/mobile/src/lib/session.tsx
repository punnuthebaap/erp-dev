import { useRouter } from 'expo-router';
import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import type { MeResponse, PermissionCode, PermissionSet, SchoolChoice, User } from '@erp/types';
import { can } from '@erp/types';
import { ApiError } from '@erp/api-client';
import { api, setAuthFailureHandler, tokens } from './api';

/**
 * Thrown when the identifier exists at more than one school. This matters more
 * on mobile than on web: the ambiguous user is a parent with children at two
 * schools, and the parent app is where they live.
 */
export class SchoolChoiceRequiredError extends Error {
  readonly schools: SchoolChoice[];

  constructor(message: string, schools: SchoolChoice[]) {
    super(message);
    this.name = 'SchoolChoiceRequiredError';
    this.schools = schools;
  }
}

interface SessionValue {
  user: User | null;
  tenant: MeResponse['tenant'];
  permissions: PermissionSet;
  status: 'loading' | 'authenticated' | 'anonymous';
  can: (code: PermissionCode) => boolean;
  login: (identifier: string, password: string, schoolCode?: string) => Promise<void>;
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

  const login = useCallback(async (identifier: string, password: string, schoolCode?: string) => {
    const res = await api.auth
      .login(
        schoolCode ? { identifier, password, school_code: schoolCode } : { identifier, password },
      )
      .catch((err: unknown) => {
        if (err instanceof ApiError && err.code === 'school_code_required') {
          const schools = (err.data as { schools?: SchoolChoice[] } | undefined)?.schools ?? [];
          throw new SchoolChoiceRequiredError(err.message, schools);
        }
        throw err;
      });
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
