import { vi } from 'vitest';

type Handler = (request: Request) => Response | Promise<Response>;
export type Handlers = Record<string, Handler>;

/** Replaces fetch. Keys are `METHOD /path`; a call without a handler fails the request. */
export function stubApi(handlers: Handlers) {
  const fetchStub = vi.fn(async (request: Request) => {
    const key = `${request.method} ${new URL(request.url).pathname}`;
    const handler = handlers[key];
    if (!handler) throw new Error(`Unexpected API call: ${key}`);
    return handler(request);
  });
  vi.stubGlobal('fetch', fetchStub);
  return fetchStub;
}

interface ErrorOptions {
  headers?: HeadersInit;
  details?: { code: string; path?: string; message: string }[];
}

export function errorResponse(
  status: number,
  code: string,
  { headers, details }: ErrorOptions = {},
): Response {
  const error = { code, message: `message of ${code}`, request_id: 'req-1', details };
  return Response.json({ error }, { status, headers });
}
