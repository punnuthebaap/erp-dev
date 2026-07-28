import { cookies } from 'next/headers';
import { NextResponse } from 'next/server';
import { REFRESH_COOKIE, apiBase, clearRefreshCookie } from '@/lib/cookies';

/**
 * Logout is best-effort upstream but always destroys the local cookie. If Go is
 * unreachable we still clear the session rather than leaving the user apparently
 * signed in — the access token expires in 15 minutes regardless.
 */
export async function POST(req: Request) {
  const jar = await cookies();
  const refresh = jar.get(REFRESH_COOKIE)?.value;
  const auth = req.headers.get('authorization');

  if (refresh && auth) {
    try {
      await fetch(`${apiBase()}/api/v1/auth/logout`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Authorization: auth },
        body: JSON.stringify({ refresh_token: refresh }),
        cache: 'no-store',
      });
    } catch {
      // ignored on purpose — see comment above
    }
  }

  const res = new NextResponse(null, { status: 204 });
  clearRefreshCookie(res);
  return res;
}
