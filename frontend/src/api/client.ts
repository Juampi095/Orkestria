import createClient, { type Middleware } from 'openapi-fetch';
import { ApiError, errorFromResponse, NETWORK_ERROR } from './errors';
import type { paths } from './schema.gen';
import { endSession, getSession } from './session';

const bearer = (token: string) => `Bearer ${token}`;

const authentication: Middleware = {
  onRequest({ request }) {
    const session = getSession();
    if (session) request.headers.set('Authorization', bearer(session.accessToken));
    return request;
  },
  onResponse({ request, response }) {
    if (response.status !== 401) return;
    // Solo cuenta si rechazó el token vigente: la respuesta tardía de un token
    // ya reemplazado no puede cerrar la sesión nueva.
    const session = getSession();
    if (session && request.headers.get('Authorization') === bearer(session.accessToken)) {
      endSession('expired');
    }
  },
};

export const api = createClient<paths>({
  baseUrl: window.location.origin,
  // Se resuelve en cada llamada para que los tests puedan reemplazar fetch.
  fetch: (request) => globalThis.fetch(request),
});
api.use(authentication);

/** Returns the data of an API call, or throws an ApiError. */
export async function unwrap<T>(
  call: Promise<{ data?: T; error?: unknown; response: Response }>,
): Promise<T> {
  let result;
  try {
    result = await call;
  } catch (cause) {
    // Una cancelación (la pantalla se cerró) no es una falla de red.
    if (cause instanceof DOMException && cause.name === 'AbortError') throw cause;
    throw new ApiError('Could not reach the server.', { status: 0, code: NETWORK_ERROR, cause });
  }
  if (!result.response.ok) throw errorFromResponse(result.response, result.error);
  // Con una respuesta 2xx, openapi-fetch siempre completa data.
  return result.data as T;
}
