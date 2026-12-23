import { useSyncExternalStore } from 'react';

export interface Session {
  accessToken: string;
  /** RFC 3339, as sent by the API. */
  expiresAt: string;
}

interface SessionState {
  session: Session | null;
  /** Why the last session ended; null if there was none since the page loaded. */
  ended: 'expired' | 'signed_out' | null;
}

// sessionStorage: sobrevive a un refresh y se borra al cerrar la pestaña.
const STORAGE_KEY = 'orkestria.session';

const listeners = new Set<() => void>();
let state: SessionState = { session: readStored(), ended: null };

function readStored(): Session | null {
  const raw = sessionStorage.getItem(STORAGE_KEY);
  if (!raw) return null;
  try {
    const value: unknown = JSON.parse(raw);
    return isSession(value) ? value : null;
  } catch {
    // Un valor corrupto equivale a no tener sesión: se vuelve a iniciar.
    return null;
  }
}

function isSession(value: unknown): value is Session {
  return (
    typeof value === 'object' &&
    value !== null &&
    'accessToken' in value &&
    typeof value.accessToken === 'string' &&
    'expiresAt' in value &&
    typeof value.expiresAt === 'string'
  );
}

function setState(next: SessionState) {
  state = next;
  if (next.session) {
    sessionStorage.setItem(STORAGE_KEY, JSON.stringify(next.session));
  } else {
    sessionStorage.removeItem(STORAGE_KEY);
  }
  listeners.forEach((listener) => listener());
}

export function getSession(): Session | null {
  return state.session;
}

export function startSession(session: Session) {
  setState({ session, ended: null });
}

export function endSession(reason: 'expired' | 'signed_out') {
  // Los borradores del editor también viven ahí: si la sesión venció, se conservan.
  if (reason === 'signed_out') sessionStorage.clear();
  setState({ session: null, ended: reason });
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function useSessionState(): SessionState {
  return useSyncExternalStore(subscribe, () => state);
}
