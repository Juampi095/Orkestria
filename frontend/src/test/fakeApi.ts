import { vi } from 'vitest';

type Handler = (request: Request) => Response | Promise<Response>;

/** Replaces fetch. Keys are `METHOD /path`; a call without a handler fails the request. */
export function stubApi(handlers: Record<string, Handler>) {
  const fetchStub = vi.fn(async (request: Request) => {
    const key = `${request.method} ${new URL(request.url).pathname}`;
    const handler = handlers[key];
    if (!handler) throw new Error(`Unexpected API call: ${key}`);
    return handler(request);
  });
  vi.stubGlobal('fetch', fetchStub);
  return fetchStub;
}

export function errorResponse(status: number, code: string, headers?: HeadersInit): Response {
  const error = { code, message: `message of ${code}`, request_id: 'req-1' };
  return Response.json({ error }, { status, headers });
}
