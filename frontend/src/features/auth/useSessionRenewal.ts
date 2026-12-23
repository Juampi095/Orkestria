import { useEffect } from 'react';
import { api, unwrap } from '../../api/client';
import { getSession, startSession, useSessionState } from '../../api/session';

const RENEW_BEFORE_EXPIRY_MS = 5 * 60_000;
// Piso entre renovaciones: con el reloj del equipo adelantado, cada token nuevo
// parecería vencido y se renovaría en un bucle sin pausa.
const MIN_DELAY_MS = 30_000;

/** Keeps the session alive while the app is open, up to the API's absolute limit (ADR-013). */
export function useSessionRenewal() {
  const { session } = useSessionState();

  useEffect(() => {
    if (!session) return;
    let timer: number;

    const renew = async () => {
      try {
        const token = await unwrap(api.POST('/api/v1/auth/token/renew'));
        // Si mientras tanto se cerró o cambió la sesión, este token ya no corresponde.
        if (getSession() !== session) return;
        startSession({ accessToken: token.access_token, expiresAt: token.expires_at });
      } catch {
        // Un 401 ya cerró la sesión en el cliente del API. Cualquier otra falla se reintenta.
        if (getSession() === session) timer = window.setTimeout(renew, MIN_DELAY_MS);
      }
    };

    const untilRenewal = Date.parse(session.expiresAt) - RENEW_BEFORE_EXPIRY_MS - Date.now();
    timer = window.setTimeout(renew, Math.max(untilRenewal, MIN_DELAY_MS));
    return () => window.clearTimeout(timer);
  }, [session]);
}
