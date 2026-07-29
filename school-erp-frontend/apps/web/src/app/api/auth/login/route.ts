import { NextResponse } from 'next/server';
import type { Envelope, LoginResponse } from '@erp/types';
import { apiBase, setRefreshCookie } from '@/lib/cookies';

/**
 * BFF login. The browser never receives the refresh token in a readable form:
 * Go returns both tokens here, we park the refresh token in an httpOnly cookie
 * and hand only the short-lived access token back to React memory.
 */
export async function POST(req: Request) {
  let body: unknown;
  try {
    body = await req.json();
  } catch {
    return NextResponse.json(
      { error: { code: 'validation_failed', message: 'Invalid request body' } },
      { status: 422 },
    );
  }

  // Forward the real client IP so Go's per-IP login throttle buckets by user
  // rather than by "this Next server". Only when we actually have one: sending
  // an empty X-Forwarded-For is worse than sending none, because it looks like a
  // populated header to anything parsing it.
  //
  // Go only honours this if the Next server's address is in TRUSTED_PROXIES;
  // locally that is unset, so this header is ignored — which is correct, since a
  // browser talking to localhost has no upstream IP to forward anyway.
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  };
  const forwardedFor = req.headers.get('x-forwarded-for');
  if (forwardedFor) headers['X-Forwarded-For'] = forwardedFor;
  const userAgent = req.headers.get('user-agent');
  if (userAgent) headers['User-Agent'] = userAgent;

  let upstream: Response;
  try {
    upstream = await fetch(`${apiBase()}/api/v1/auth/login`, {
      method: 'POST',
      headers,
      body: JSON.stringify(body),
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

  const env = (await upstream.json().catch(() => ({}))) as Envelope<LoginResponse>;

  if (!upstream.ok || !env.data) {
    return NextResponse.json(env, { status: upstream.status });
  }

  const { refresh_token, ...rest } = env.data;
  const res = NextResponse.json({ data: rest });
  setRefreshCookie(res, refresh_token);
  return res;
}
