import type { components } from './schema.gen';

type ErrorBody = components['schemas']['ErrorEnvelope']['error'];
type Problem = NonNullable<ErrorBody['details']>[number];

/** Codes for failures that never got an error envelope from the API. */
export const NETWORK_ERROR = 'network_error';
export const UNEXPECTED_RESPONSE = 'unexpected_response';

/** Any failed API call. Branch on `code`, never on `message` (ADR-013). */
export class ApiError extends Error {
  /** 0 when there was no response. */
  readonly status: number;
  readonly code: string;
  readonly requestId: string | null;
  readonly retryAfterSeconds: number | null;
  /** One entry per validation problem (422). */
  readonly details: Problem[];

  constructor(
    message: string,
    fields: {
      status: number;
      code: string;
      requestId?: string | null;
      retryAfterSeconds?: number | null;
      details?: Problem[];
      cause?: unknown;
    },
  ) {
    super(message, { cause: fields.cause });
    this.name = 'ApiError';
    this.status = fields.status;
    this.code = fields.code;
    this.requestId = fields.requestId ?? null;
    this.retryAfterSeconds = fields.retryAfterSeconds ?? null;
    this.details = fields.details ?? [];
  }
}

/** A malformed id in the URL answers 400: for whoever opens it, it is the same. */
export function isNotFound(error: Error): boolean {
  return error instanceof ApiError && (error.status === 404 || error.status === 400);
}

export function errorFromResponse(response: Response, body: unknown): ApiError {
  const envelope = readEnvelope(body);
  if (!envelope) {
    // Por ejemplo, el proxy de Vite responde 500 sin cuerpo si el API está caído.
    return new ApiError('The server sent an unexpected response.', {
      status: response.status,
      code: UNEXPECTED_RESPONSE,
      requestId: response.headers.get('X-Request-ID'),
    });
  }
  return new ApiError(envelope.message, {
    status: response.status,
    code: envelope.code,
    requestId: envelope.request_id,
    retryAfterSeconds: readRetryAfter(response),
    details: envelope.details,
  });
}

function readEnvelope(body: unknown): ErrorBody | null {
  if (typeof body !== 'object' || body === null || !('error' in body)) return null;
  const { error } = body;
  if (typeof error !== 'object' || error === null) return null;
  if (!('code' in error) || typeof error.code !== 'string') return null;
  if (!('message' in error) || typeof error.message !== 'string') return null;
  return error as ErrorBody;
}

function readRetryAfter(response: Response): number | null {
  const seconds = Number.parseInt(response.headers.get('Retry-After') ?? '', 10);
  return Number.isNaN(seconds) ? null : seconds;
}
