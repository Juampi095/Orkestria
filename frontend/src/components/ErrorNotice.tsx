import { ApiError } from '../api/errors';
import { focusMain } from '../lib/focus';

interface ErrorNoticeProps {
  title: string;
  error: Error;
  onRetry?: () => void;
}

/** A failed load, with the request id that finds it in the server logs. */
export function ErrorNotice({ title, error, onRetry }: ErrorNoticeProps) {
  const requestId = error instanceof ApiError ? error.requestId : null;
  return (
    <div role="alert" className="notice">
      <h2>{title}</h2>
      <p>{error instanceof ApiError ? error.message : 'Something went wrong.'}</p>
      {requestId && (
        <p className="muted">
          Request id: <code>{requestId}</code>
        </p>
      )}
      {onRetry && (
        <button
          type="button"
          onClick={() => {
            onRetry();
            // Mientras reintenta, este aviso se reemplaza por "Loading…".
            focusMain();
          }}
        >
          Try again
        </button>
      )}
    </div>
  );
}
