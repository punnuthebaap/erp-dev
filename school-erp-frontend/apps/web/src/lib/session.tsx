'use client';

import { useRouter } from 'next/navigation';
import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import type {
  LoginResponse,
  MeResponse,
  PermissionCode,
  PermissionSet,
  SchoolChoice,
  User,
} from '@erp/types';
import { can, canAtScope } from '@erp/types';
import { api, getAccessToken, setAccessToken, setAuthFailureHandler } from './api';

/**
 * Thrown when the identifier exists at more than one school. It is a distinct
 * error type rather than a message because the sign-in form has to react to it —
 * showing a school picker — and matching on a string would break the moment the
 * server reworded itself.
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
  canAtScope: typeof canAtScope;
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

  const clear = useCallback(() => {
    setAccessToken(null);
    setUser(null);
    setTenant(undefined);
    setPermissions({});
    setStatus('anonymous');
  }, []);

  useEffect(() => {
    setAuthFailureHandler(() => {
      clear();
      router.replace('/login');
    });
  }, [clear, router]);

  /**
   * Boot: a full page reload loses the in-memory access token but the httpOnly
   * refresh cookie survives, so we silently rotate it and rehydrate. This is why
   * a refresh on /branches does not bounce the user to the login screen.
   */
  useEffect(() => {
    let cancelled = false;

    (async () => {
      try {
        const res = await fetch('/api/auth/refresh', {
          method: 'POST',
          cache: 'no-store',
        });
        if (!res.ok) throw new Error('no session');

        const body = (await res.json()) as { data?: { access_token: string } };
        if (!body.data) throw new Error('no session');
        setAccessToken(body.data.access_token);

        const me = await api.auth.me();
        if (cancelled) return;
        setUser(me.user);
        setTenant(me.tenant);
        setPermissions(me.permissions);
        setStatus('authenticated');
      } catch {
        if (!cancelled) clear();
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [clear]);

  const login = useCallback(async (identifier: string, password: string, schoolCode?: string) => {
    const res = await fetch('/api/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      // Omit school_code entirely when absent. Sending an empty string would
      // read as "the school whose slug is ''" rather than "I did not say".
      body: JSON.stringify(
        schoolCode ? { identifier, password, school_code: schoolCode } : { identifier, password },
      ),
    });

    const body = (await res.json()) as {
      // school_code_required carries its payload in the envelope's usual data
      // slot alongside the error, so both can be present at once.
      data?: Omit<LoginResponse, 'refresh_token'> | { schools: SchoolChoice[] };
      error?: {
        code: string;
        message: string;
        fields?: Record<string, string>;
      };
    };

    if (body.error?.code === 'school_code_required') {
      const schools = (body.data as { schools?: SchoolChoice[] } | undefined)?.schools ?? [];
      throw new SchoolChoiceRequiredError(body.error.message, schools);
    }

    if (!res.ok || !body.data || !('access_token' in body.data)) {
      throw new Error(body.error?.message ?? 'Sign in failed');
    }

    setAccessToken(body.data.access_token);
    setUser(body.data.user);

    // Permissions are not in the login response — they depend on the tenant
    // schema, so we fetch them once here rather than bloating every login.
    const me = await api.auth.me();
    setTenant(me.tenant);
    setPermissions(me.permissions);
    setStatus('authenticated');
  }, []);

  const logout = useCallback(async () => {
    // The BFF needs the access token to authenticate the upstream logout call,
    // which is what lets Go denylist this exact jti rather than just dropping
    // the cookie.
    await fetch('/api/auth/logout', {
      method: 'POST',
      headers: { Authorization: `Bearer ${getAccessToken() ?? ''}` },
    }).catch(() => undefined);
    clear();
    router.replace('/login');
  }, [clear, router]);

  const value = useMemo<SessionValue>(
    () => ({
      user,
      tenant,
      permissions,
      status,
      can: (code) => can(permissions, code),
      canAtScope,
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
