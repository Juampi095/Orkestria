import { useRef, useState } from 'react';
import styles from './CopyField.module.css';

/** A read-only value with a button that copies it. */
export function CopyField({ label, value }: { label: string; value: string }) {
  const input = useRef<HTMLInputElement>(null);
  const [message, setMessage] = useState('');

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setMessage('Copied.');
    } catch {
      // Sin permiso, o fuera de HTTPS: queda seleccionado para copiarlo a mano.
      input.current?.select();
      setMessage('Could not copy it. It is selected: press Ctrl+C or ⌘C.');
    }
  };

  return (
    <div className={styles.copy}>
      <label className="field">
        {label}
        <input ref={input} readOnly value={value} onFocus={(event) => event.target.select()} />
      </label>
      <button type="button" aria-label={`Copy ${label.toLowerCase()}`} onClick={() => void copy()}>
        Copy
      </button>
      <p role="status" className="muted">
        {message}
      </p>
    </div>
  );
}
