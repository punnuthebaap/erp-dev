import type { NextResponse } from 'next/server';

/**
 * The refresh token lives in an httpOnly cookie that JavaScript cannot read, so
 * an XSS bug cannot exfiltrate a long-lived session. The access token is held in
 * React memory only — never localStorage, which is readable by any injected
 * script and survives tab close.
 *
 * Mobile does not use this path at all: Expo stores both tokens in the OS keychain
 * via expo-secure-store, where httpOnly has no meaning.
 */
export const REFRESH_COOKIE = 'erp_rt';

const THIRTY_DAYS = 60 * 60 * 24 * 30;

export function setRefreshCookie(res: NextResponse, token: string): void {
  res.cookies.set({
    name: REFRESH_COOKIE,
    value: token,
    httpOnly: true,
    secure: process.env.COOKIE_SECURE === '1',
    sameSite: 'lax',
    path: '/',
    maxAge: THIRTY_DAYS,
  });
}

export function clearRefreshCookie(res: NextResponse): void {
  res.cookies.set({
    name: REFRESH_COOKIE,
    value: '',
    httpOnly: true,
    secure: process.env.COOKIE_SECURE === '1',
    sameSite: 'lax',
    path: '/',
    maxAge: 0,
  });
}

export function apiBase(): string {
  return (process.env.API_INTERNAL_URL ?? 'http://localhost:8080').replace(/\/+$/, '');
}
