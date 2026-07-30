import type { ApiErrorBody, ApiErrorCode } from '@erp/types';

export class ApiError extends Error {
  readonly status: number;
  readonly code: ApiErrorCode;
  readonly fields: Record<string, string>;
  readonly traceId?: string;
  /**
   * The envelope's `data` for errors that carry a machine-readable payload
   * rather than just a message — `school_code_required` returns the list of
   * schools to choose between. Undefined for the ordinary case.
   */
  readonly data?: unknown;

  constructor(status: number, body: ApiErrorBody, data?: unknown) {
    super(body.message);
    this.name = 'ApiError';
    this.status = status;
    this.code = body.code;
    this.fields = body.fields ?? {};
    this.traceId = body.trace_id;
    this.data = data;
  }

  /**
   * True when the session is unrecoverable and the user must sign in again.
   * token_reuse_detected is included deliberately: the server killed the whole
   * token family because it saw a replay, so retrying the refresh is pointless
   * and looping on it would lock the user in a redirect cycle.
   */
  get requiresReauth(): boolean {
    return (
      this.status === 401 || this.code === 'token_revoked' || this.code === 'token_reuse_detected'
    );
  }

  get isValidation(): boolean {
    return this.code === 'validation_failed' || Object.keys(this.fields).length > 0;
  }

  /** Message for a specific form field, if the server flagged one. */
  fieldError(name: string): string | undefined {
    return this.fields[name];
  }

  static network(message = 'Unable to reach the server'): ApiError {
    return new ApiError(0, { code: 'network_error', message });
  }
}
