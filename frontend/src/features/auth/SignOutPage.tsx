import { useEffect } from 'react';
import { Navigate } from 'react-router';
import { endSession, useSessionState } from '../../api/session';

/**
 * Signing out is a route, so that leaving a page with unsaved changes asks first,
 * like any other navigation.
 */
export function SignOutPage() {
  const { session } = useSessionState();
  useEffect(() => endSession('signed_out'), []);
  return session ? null : <Navigate to="/login" replace />;
}
