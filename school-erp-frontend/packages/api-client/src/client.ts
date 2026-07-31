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

/** The bytes of a downloaded file plus the name the server suggested. */
export interface DownloadedFile {
  blob: Blob;
  filename: string;
}

/**
 * Pull the filename out of a Content-Disposition header. Handles the RFC 5987
 * `filename*=UTF-8''…` form first, since that is the one carrying non-ASCII
 * names, and falls back to the plain quoted form.
 */
function filenameFrom(header: string | null): string | undefined {
  if (!header) return undefined;

  const extended = /filename\*=(?:UTF-8|utf-8)''([^;]+)/i.exec(header)?.[1];
  if (extended) {
    try {
      return decodeURIComponent(extended.trim());
    } catch {
      // A malformed encoding should not lose the download; fall through.
    }
  }

  const plain = /filename="?([^";]+)"?/i.exec(header)?.[1];
  return plain ? plain.trim() : undefined;
}

/** Last resort: the final path segment, so the file is never saved unnamed. */
function defaultName(path: string): string {
  const last = path.split('?')[0]?.split('/').filter(Boolean).pop();
  return last && last.length > 0 ? last : 'download';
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

  /**
   * Fetch a file endpoint with credentials attached.
   *
   * A plain `<a href>` to an API URL cannot work here. The access token lives in
   * memory (web) or secure storage (mobile), never in a cookie the browser would
   * attach on its own, so a link navigation arrives unauthenticated and the API
   * correctly answers 401. That is what happened to the import templates and the
   * error-report CSV.
   *
   * Returns the bytes and the filename the server asked for, leaving it to the
   * caller to save them — this package must not touch `document`, because mobile
   * imports it too.
   */
  async download(path: string, opts: RequestOptions = {}): Promise<DownloadedFile> {
    let res = await this.send('GET', path, undefined, opts);

    if (res.status === 401 && !opts.anonymous && this.tokens) {
      const refreshed = await this.refreshOnce();
      if (refreshed) {
        res = await this.send('GET', path, undefined, opts);
      } else {
        await this.tokens.clear();
        this.onAuthFailure?.();
      }
    }

    if (!res.ok) {
      // A failing download still returns the usual JSON envelope, so surface the
      // real reason rather than a generic "download failed".
      const env = (await res.json().catch(() => ({}))) as Envelope<never>;
      throw new ApiError(
        res.status,
        env.error ?? { code: 'internal_error', message: 'Download failed' },
        env.data,
      );
    }

    return {
      blob: await res.blob(),
      filename: filenameFrom(res.headers.get('Content-Disposition')) ?? defaultName(path),
    };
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
