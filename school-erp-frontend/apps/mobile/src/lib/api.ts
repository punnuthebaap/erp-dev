import Constants from 'expo-constants';
import * as SecureStore from 'expo-secure-store';
import { ApiClient, createApi, type TokenStore } from '@erp/api-client';

const ACCESS_KEY = 'erp.access';
const REFRESH_KEY = 'erp.refresh';

/**
 * Mobile keeps both tokens in the OS keychain (Keychain on iOS, EncryptedSharedPreferences
 * on Android) rather than AsyncStorage, which is plain text on disk. There is no
 * httpOnly equivalent here, so the keychain is the boundary — and it is why the
 * app refreshes directly against Go instead of going through a BFF like web does.
 *
 * The access token is mirrored in memory so the hot path is not a keychain read
 * on every request.
 */
let accessCache: string | null = null;

export const tokens: TokenStore = {
  async getAccessToken() {
    if (accessCache) return accessCache;
    accessCache = await SecureStore.getItemAsync(ACCESS_KEY);
    return accessCache;
  },
  getRefreshToken() {
    return SecureStore.getItemAsync(REFRESH_KEY);
  },
  async setTokens(access, refresh) {
    accessCache = access;
    await SecureStore.setItemAsync(ACCESS_KEY, access);
    if (refresh) await SecureStore.setItemAsync(REFRESH_KEY, refresh);
  },
  async clear() {
    accessCache = null;
    await SecureStore.deleteItemAsync(ACCESS_KEY);
    await SecureStore.deleteItemAsync(REFRESH_KEY);
  },
};

let onAuthFailure: () => void = () => {};
export function setAuthFailureHandler(fn: () => void): void {
  onAuthFailure = fn;
}

const baseUrl =
  (Constants.expoConfig?.extra?.['apiUrl'] as string | undefined) ?? 'http://10.0.2.2:8080';

export const client = new ApiClient({
  baseUrl,
  tokens,
  onAuthFailure: () => onAuthFailure(),
});

export const api = createApi(client);
