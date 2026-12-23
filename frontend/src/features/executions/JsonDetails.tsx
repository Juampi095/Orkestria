import { useState } from 'react';
import styles from './executions.module.css';

/** Collapsible JSON value. It can be 1 MiB (an HTTP body), so it is only written when open. */
export function JsonDetails({ label, value }: { label: string; value: unknown }) {
  const [open, setOpen] = useState(false);
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>{label}</summary>
      {open && (
        <pre className={styles.json} tabIndex={0}>
          {JSON.stringify(value, null, 2)}
        </pre>
      )}
    </details>
  );
}
