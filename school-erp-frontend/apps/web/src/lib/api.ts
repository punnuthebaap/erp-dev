'use client';

import { ApiClient, createApi, type TokenStore } from '@erp/api-client';

/**
 * Access token lives here — in a module-scoped variable, not localStorage.
 * It dies with the tab, and an injected script has no persistent store to read.
 * The refresh token is in an httpOnly cookie the browser attaches automatically
 * to the BFF routes, so this file never sees it.
 */
let accessToken: string | null = null;

export function setAccessToken(token: string | null): void {
  accessToken = token;
}
export function getAccessToken(): string | null {
  return accessToken;
}

const tokens: TokenStore = {
  getAccessToken: () => accessToken,
  // Unreachable by design on web: refresh goes through the BFF, which reads the
  // httpOnly cookie server-side.
  getRefreshToken: () => null,
  setTokens: (access) => {
    accessToken = access;
  },
  clear: () => {
    accessToken = null;
  },
};

let onAuthFailure: () => void = () => {};
export function setAuthFailureHandler(fn: () => void): void {
  onAuthFailure = fn;
}

async function refreshViaBff() {
  const res = await fetch('/api/auth/refresh', {
    method: 'POST',
    cache: 'no-store',
  });
  if (!res.ok) return null;
  const body = (await res.json()) as { data?: { access_token: string } };
  if (!body.data) return null;
  // The rotated refresh token went straight back into the cookie; the client
  // only needs the access token, so we echo it into both slots.
  return { access_token: body.data.access_token, refresh_token: '' };
}

export const client = new ApiClient({
  baseUrl: process.env.NEXT_PUBLIC_API_URL ?? 'http://localhost:8080',
  tokens,
  refreshHandler: refreshViaBff,
  onAuthFailure: () => onAuthFailure(),
});

export const api = createApi(client);
