import type { SubmitEvent } from 'react';
import { Navigate, useLocation } from 'react-router';
import { ApiError } from '../../api/errors';
import { useSessionState } from '../../api/session';
import { ActionButton } from '../../components/ActionButton';
import styles from './LoginPage.module.css';
import { useLogin } from './queries';

export function LoginPage() {
  const { session, ended } = useSessionState();
  const location = useLocation();
  const login = useLogin();

  if (session) return <Navigate to={returnPath(location.state)} replace />;

  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    login.mutate({ email: String(form.get('email')), password: String(form.get('password')) });
  };

  return (
    <main className={styles.page}>
      <title>Sign in · Orkestria</title>
      <form className={styles.card} onSubmit={submit}>
        <h1>Orkestria</h1>
        {ended === 'expired' && !login.error && (
          <p role="status">Your session ended. Sign in again to continue.</p>
        )}
        <label className="field">
          Email
          <input name="email" type="email" autoComplete="username" required autoFocus />
        </label>
        <label className="field">
          Password
          <input name="password" type="password" autoComplete="current-password" required />
        </label>
        {login.error && (
          <p role="alert" className="error">
            {loginErrorMessage(login.error)}
          </p>
        )}
        <ActionButton type="submit" className="primary" unavailable={login.isPending}>
          {login.isPending ? 'Signing in…' : 'Sign in'}
        </ActionButton>
      </form>
    </main>
  );
}

function returnPath(state: unknown): string {
  if (typeof state === 'object' && state !== null && 'from' in state) {
    if (typeof state.from === 'string') return state.from;
  }
  return '/';
}

function loginErrorMessage(error: Error): string {
  if (!(error instanceof ApiError)) return 'Something went wrong. Try again.';
  switch (error.code) {
    case 'invalid_credentials':
      return 'The email or password is incorrect.';
    case 'rate_limited':
    case 'server_busy':
      return error.retryAfterSeconds === null
        ? 'Too many attempts. Try again in a moment.'
        : `Too many attempts. Try again in ${error.retryAfterSeconds} s.`;
    default:
      return error.message;
  }
}
