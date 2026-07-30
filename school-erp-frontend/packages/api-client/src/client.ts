import type { Envelope, PageMeta } from '@erp/types';
import { ApiError } from './errors';

/**
 * Where tokens live is platform-specific: memory + httpOnly cookie on web,
 * expo-secure-store on mobile. The client only needs this interface, which is
 * what lets one API layer serve both apps.
 */
export interface TokenStore {
  getAccessToken(): string | null | Promise<string | null>;
  getRefreshToken(): string | null | Promise<string | null>;
  setTokens(access: string, refresh: string): void | Promise<void>;
  clear(): void | Promise<void>;
}

export interface ClientOptions {
  baseUrl: string;
  tokens?: TokenStore;
  /** Called when the session is unrecoverable — redirect to login here. */
  onAuthFailure?: () => void;
  /**
   * Override how a refresh is performed. The web app needs this: its refresh
   * token lives in an httpOnly cookie that JavaScript cannot read, so refresh
   * has to go through the Next.js BFF route instead of straight to Go. Mobile
   * leaves it unset and refreshes directly from secure storage.
   */
  refreshHandler?: () => Promise<{
    access_token: string;
    refresh_token: string;
  } | null>;
  fetchImpl?: typeof fetch;
  defaultTimeoutMs?: number;
}

export interface RequestOptions {
  query?: Record<string, string | number | boolean | undefined | null>;
  signal?: AbortSignal;
  timeoutMs?: number;
  /** Skip the access token and the refresh dance (login, refresh itself). */
  anonymous?: boolean;
}

export interface Paginated<T> {
  data: T;
  meta: PageMeta;
}

export class ApiClient {
  private readonly baseUrl: string;
  private readonly tokens?: TokenStore;
  private readonly onAuthFailure?: () => void;
  private readonly refreshHandler?: ClientOptions['refreshHandler'];
  private readonly fetchImpl: typeof fetch;
  private readonly defaultTimeoutMs: number;

  /**
   * Single-flight refresh. Without this, a dashboard firing six queries on mount
   * with an expired token sends six refresh calls; five of them present a token
   * that the first one already rotated, the server reads that as a replay, and
   * reuse detection logs the user out. This promise is the whole reason rotating
   * refresh tokens are usable on a data-dense admin screen.
   */
  private refreshInFlight: Promise<boolean> | null = null;

  constructor(opts: ClientOptions) {
    this.baseUrl = opts.baseUrl.replace(/\/+$/, '');
    this.tokens = opts.tokens;
    this.onAuthFailure = opts.onAuthFailure;
    this.refreshHandler = opts.refreshHandler;
    this.fetchImpl = opts.fetchImpl ?? globalThis.fetch.bind(globalThis);
    this.defaultTimeoutMs = opts.defaultTimeoutMs ?? 20_000;
  }

  get<T>(path: string, opts?: RequestOptions) {
    return this.request<T>('GET', path, undefined, opts);
  }
  post<T>(path: string, body?: unknown, opts?: RequestOptions) {
    return this.request<T>('POST', path, body, opts);
  }
  patch<T>(path: string, body?: unknown, opts?: RequestOptions) {
    return this.request<T>('PATCH', path, body, opts);
  }
  put<T>(path: string, body?: unknown, opts?: RequestOptions) {
    return this.request<T>('PUT', path, body, opts);
  }
  delete<T>(path: string, opts?: RequestOptions) {
    return this.request<T>('DELETE', path, undefined, opts);
  }

  async paginated<T>(path: string, opts?: RequestOptions): Promise<Paginated<T>> {
    const env = await this.raw<T>('GET', path, undefined, opts);
    return {
      data: env.data as T,
      meta: env.meta ?? { page: 1, per_page: 0, total: 0, total_pages: 1 },
    };
  }

  private async request<T>(
    method: string,
    path: string,
    body?: unknown,
    opts?: RequestOptions,
  ): Promise<T> {
    const env = await this.raw<T>(method, path, body, opts);
    return env.data as T;
  }

  private async raw<T>(
    method: string,
    path: string,
    body: unknown,
    opts: RequestOptions = {},
  ): Promise<Envelope<T>> {
    let res = await this.send(method, path, body, opts);

    // One retry only, and never for anonymous calls — otherwise a failing
    // /auth/refresh would recurse into itself.
    if (res.status === 401 && !opts.anonymous && this.tokens) {
      const refreshed = await this.refreshOnce();
      if (refreshed) {
        res = await this.send(method, path, body, opts);
      } else {
        await this.tokens.clear();
        this.onAuthFailure?.();
      }
    }

    return this.parse<T>(res);
  }

  private async send(
    method: string,
    path: string,
    body: unknown,
    opts: RequestOptions,
  ): Promise<Response> {
    const url = new URL(this.baseUrl + path);
    for (const [k, v] of Object.entries(opts.query ?? {})) {
      if (v !== undefined && v !== null) url.searchParams.set(k, String(v));
    }

    const headers: Record<string, string> = { Accept: 'application/json' };
    if (body !== undefined) headers['Content-Type'] = 'application/json';

    if (!opts.anonymous && this.tokens) {
      const token = await this.tokens.getAccessToken();
      if (token) headers['Authorization'] = `Bearer ${token}`;
    }

    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), opts.timeoutMs ?? this.defaultTimeoutMs);
    opts.signal?.addEventListener('abort', () => controller.abort());

    try {
      return await this.fetchImpl(url.toString(), {
        method,
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
        signal: controller.signal,
        credentials: 'include',
      });
    } catch (err) {
      if ((err as Error).name === 'AbortError') {
        throw ApiError.network('Request timed out');
      }
      throw ApiError.network();
    } finally {
      clearTimeout(timeout);
    }
  }

  private refreshOnce(): Promise<boolean> {
    if (this.refreshInFlight) return this.refreshInFlight;

    this.refreshInFlight = (async () => {
      try {
        if (this.refreshHandler) {
          const pair = await this.refreshHandler();
          if (!pair) return false;
          await this.tokens!.setTokens(pair.access_token, pair.refresh_token);
          return true;
        }

        const refresh = await this.tokens!.getRefreshToken();
        if (!refresh) return false;

        const res = await this.send(
          'POST',
          '/api/v1/auth/refresh',
          { refresh_token: refresh },
          { anonymous: true },
        );
        if (!res.ok) return false;

        const env = (await res.json()) as Envelope<{
          access_token: string;
          refresh_token: string;
        }>;
        if (!env.data) return false;

        await this.tokens!.setTokens(env.data.access_token, env.data.refresh_token);
        return true;
      } catch {
        return false;
      } finally {
        // Cleared in a microtask so concurrent callers that already awaited this
        // promise all observe the same result before the next refresh can start.
        // Promise.resolve().then rather than queueMicrotask: the latter is not in
        // the ES2022 lib, and this package has to typecheck under React Native.
        void Promise.resolve().then(() => {
          this.refreshInFlight = null;
        });
      }
    })();

    return this.refreshInFlight;
  }

  private async parse<T>(res: Response): Promise<Envelope<T>> {
    if (res.status === 204) return {};

    let env: Envelope<T>;
    try {
      env = (await res.json()) as Envelope<T>;
    } catch {
      if (res.ok) return {};
      throw new ApiError(res.status, {
        code: 'internal_error',
        message: `Unexpected response (${res.status})`,
      });
    }

    if (!res.ok || env.error) {
      throw new ApiError(
        res.status,
        env.error ?? { code: 'internal_error', message: 'Request failed' },
        env.data,
      );
    }
    return env;
  }
}
