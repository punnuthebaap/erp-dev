/**
 * Wire types. These mirror internal/httpx/response.go exactly.
 *
 * R5 note: once the OpenAPI 3.1 spec is the source of truth, this file becomes
 * generated output. Hand-maintaining it past ~5 modules will drift. The envelope
 * and error shapes below stay hand-written either way — they are the contract.
 */

export interface Envelope<T> {
  data?: T;
  meta?: PageMeta;
  error?: ApiErrorBody;
}

export interface PageMeta {
  page: number;
  per_page: number;
  total: number;
  total_pages: number;
}

export interface ApiErrorBody {
  code: ApiErrorCode;
  message: string;
  /** Field-level validation failures, keyed by request field name. */
  fields?: Record<string, string>;
  trace_id?: string;
}

/**
 * Every code the Go API can return. Kept as a union so a `switch` on error.code
 * is exhaustively checked — the client must never silently ignore a new failure
 * mode (token_reuse_detected in particular has to force a re-login).
 */
export type ApiErrorCode =
  | 'unauthorized'
  | 'forbidden'
  | 'not_found'
  | 'conflict'
  | 'internal_error'
  | 'validation_failed'
  | 'invalid_credentials'
  /** The identifier exists at more than one school; resend with `school_code`. */
  | 'school_code_required'
  | 'account_locked'
  | 'account_suspended'
  | 'token_revoked'
  | 'token_reuse_detected'
  | 'tenant_inactive'
  | 'tenant_required'
  | 'rate_limited'
  | 'slug_taken'
  | 'email_taken'
  | 'code_taken'
  | 'network_error';

export type UUID = string;
/** RFC3339, always UTC from the API. */
export type Timestamp = string;
