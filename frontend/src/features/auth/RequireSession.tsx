import { Navigate, Outlet, useLocation } from 'react-router';
import { useSessionState } from '../../api/session';
import { useSessionRenewal } from './useSessionRenewal';

/** Guards the routes that need a signed-in user. The API is still what enforces access. */
export function RequireSession() {
  const { session, ended } = useSessionState();
  const { pathname, search } = useLocation();
  useSessionRenewal();

  if (!session) {
    // Tras cerrar sesión a mano no se recuerda la página: puede entrar otra persona.
    const from = ended === 'signed_out' ? undefined : pathname + search;
    return <Navigate to="/login" replace state={{ from }} />;
  }
  return <Outlet />;
}
