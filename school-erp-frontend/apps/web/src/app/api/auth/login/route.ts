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

  let upstream: Response;
  try {
    upstream = await fetch(`${apiBase()}/api/v1/auth/login`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        // Forward the real client IP so Go's per-IP login throttle sees the user,
        // not this Next server. Without it every login shares one bucket.
        'X-Forwarded-For': req.headers.get('x-forwarded-for') ?? '',
        'User-Agent': req.headers.get('user-agent') ?? '',
      },
      body: JSON.stringify(body),
      cache: 'no-store',
    });
  } catch {
    return NextResponse.json(
      { error: { code: 'network_error', message: 'Unable to reach the server' } },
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
