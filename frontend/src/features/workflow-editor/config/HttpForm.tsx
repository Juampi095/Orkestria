import {
  DEFAULT_TIMEOUT_MS,
  HTTP_METHODS,
  MAX_ATTEMPTS,
  MAX_TIMEOUT_MS,
  type HttpConfig,
} from './configs';
import { EMPTY_LITERAL } from './expression';
import { ExpressionField } from './ExpressionField';
import { NamedExpressionsField } from './NamedExpressionsField';

interface HttpFormProps {
  config: HttpConfig;
  onChange: (config: HttpConfig) => void;
}

export function HttpForm({ config, onChange }: HttpFormProps) {
  const { method, url, headers = {}, body, timeout_ms: timeout, retry_policy: retry } = config;
  // Con undefined, la clave no viaja en el JSON y el API aplica su valor por defecto.
  const update = (change: Partial<HttpConfig>) => onChange({ ...config, ...change });
  const isRetried = method !== 'POST' && method !== 'PATCH';

  return (
    <>
      <label className="field">
        Method
        <select value={method} onChange={(event) => update({ method: event.target.value })}>
          {HTTP_METHODS.map((name) => (
            <option key={name}>{name}</option>
          ))}
        </select>
      </label>
      <label className="field">
        URL
        <input
          type="url"
          value={url}
          placeholder="https://api.example.com/leads"
          onChange={(event) => update({ url: event.target.value })}
        />
      </label>
      <p className="muted">
        Do not put passwords, tokens or keys in the URL or the headers: they would be stored in
        plain text.
      </p>
      <h4>Headers</h4>
      <NamedExpressionsField
        itemLabel="header"
        namePrefix="X-Header-"
        value={headers}
        onChange={(next) => update({ headers: next })}
      />
      <label>
        <input
          type="checkbox"
          checked={body !== undefined}
          disabled={method === 'GET' && body === undefined}
          onChange={(event) => update({ body: event.target.checked ? EMPTY_LITERAL : undefined })}
        />{' '}
        Send a JSON body
      </label>
      {body && (
        <>
          {method === 'GET' && (
            <p className="error">A GET request cannot have a body. Remove it or use POST.</p>
          )}
          <ExpressionField label="Body" value={body} onChange={(next) => update({ body: next })} />
        </>
      )}
      <label className="field">
        Timeout in ms (up to {MAX_TIMEOUT_MS})
        <input
          type="number"
          min={1}
          max={MAX_TIMEOUT_MS}
          value={timeout ?? ''}
          placeholder={String(DEFAULT_TIMEOUT_MS)}
          onChange={(event) =>
            update({ timeout_ms: event.target.value ? Number(event.target.value) : undefined })
          }
        />
      </label>
      <label className="field">
        Attempts
        <select
          value={retry?.max_attempts ?? ''}
          onChange={(event) =>
            update({
              retry_policy: event.target.value
                ? { max_attempts: Number(event.target.value) }
                : undefined,
            })
          }
        >
          <option value="">Default ({MAX_ATTEMPTS})</option>
          {Array.from({ length: MAX_ATTEMPTS }, (_, index) => (
            <option key={index + 1}>{index + 1}</option>
          ))}
        </select>
      </label>
      {!isRetried && (
        <p className="muted">
          A failed {method} is not retried: the service may have already applied it.
        </p>
      )}
    </>
  );
}
