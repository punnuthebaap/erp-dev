import { cookies } from 'next/headers';
import { NextResponse } from 'next/server';
import type { Envelope, TokenPair } from '@erp/types';
import { REFRESH_COOKIE, apiBase, clearRefreshCookie, setRefreshCookie } from '@/lib/cookies';

/**
 * Rotates the session. Called on app boot (to recover a session after a reload)
 * and by the API client when a request 401s.
 *
 * The rotated refresh token replaces the cookie in the same response. If Go
 * reports reuse detection, the cookie is cleared immediately — that token family
 * is dead server-side and keeping it would trap the user in a refresh loop.
 */
export async function POST() {
  const jar = await cookies();
  const refresh = jar.get(REFRESH_COOKIE)?.value;

  if (!refresh) {
    return NextResponse.json(
      { error: { code: 'unauthorized', message: 'No session' } },
      { status: 401 },
    );
  }

  let upstream: Response;
  try {
    upstream = await fetch(`${apiBase()}/api/v1/auth/refresh`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ refresh_token: refresh }),
      cache: 'no-store',
    });
  } catch {
    return NextResponse.json(
      {
        error: { code: 'network_error', message: 'Unable to reach the server' },
      },
      { status: 502 },
    );
  }

  const env = (await upstream.json().catch(() => ({}))) as Envelope<TokenPair>;

  if (!upstream.ok || !env.data) {
    const res = NextResponse.json(env, { status: upstream.status });
    clearRefreshCookie(res);
    return res;
  }

  const { refresh_token, ...rest } = env.data;
  const res = NextResponse.json({ data: rest });
  setRefreshCookie(res, refresh_token);
  return res;
}
