import { useId, useRef, useState } from 'react';
import type { NamedExpressions } from './configs';
import styles from './config.module.css';
import { EMPTY_LITERAL } from './expression';
import { ExpressionField } from './ExpressionField';

interface NamedExpressionsFieldProps {
  /** Singular, in lower case: "field", "header". */
  itemLabel: string;
  /** Prefix of the names given to new items. */
  namePrefix: string;
  value: NamedExpressions;
  onChange: (value: NamedExpressions) => void;
}

export function NamedExpressionsField({
  itemLabel,
  namePrefix,
  value,
  onChange,
}: NamedExpressionsFieldProps) {
  const entries = Object.entries(value);
  const names = Object.keys(value);
  const addButton = useRef<HTMLButtonElement>(null);
  // Identidad de cada fila: con la posición, al quitar una las demás heredarían lo que
  // se estaba escribiendo en ella; con el nombre, renombrar perdería el foco.
  const [rows, setRows] = useState(() => ({
    next: names.length,
    ids: Object.fromEntries(names.map((name, index) => [name, index])),
  }));

  const add = () => {
    let number = names.length + 1;
    while (names.includes(`${namePrefix}${number}`)) number++;
    const name = `${namePrefix}${number}`;
    setRows(({ next, ids }) => ({ next: next + 1, ids: { ...ids, [name]: next } }));
    onChange({ ...value, [name]: EMPTY_LITERAL });
  };

  return (
    <>
      {entries.map(([name, expression], index) => (
        <div key={rows.ids[name]} className={styles.item}>
          <NameInput
            // Otro nombre es otro input: descarta el texto que no se llegó a confirmar.
            key={name}
            label={`Name of ${itemLabel} ${index + 1}`}
            name={name}
            taken={names}
            onRename={(next) => {
              setRows(({ ids, ...rest }) => ({ ...rest, ids: { ...ids, [next]: ids[name] ?? 0 } }));
              onChange(Object.fromEntries(entries.with(index, [next, expression])));
            }}
          />
          <ExpressionField
            label={`Value of ${name}`}
            value={expression}
            onChange={(next) => onChange({ ...value, [name]: next })}
          />
          <button
            type="button"
            aria-label={`Remove ${itemLabel} ${name}`}
            onClick={() => {
              onChange(Object.fromEntries(entries.toSpliced(index, 1)));
              // La fila se va con el foco adentro.
              addButton.current?.focus();
            }}
          >
            Remove
          </button>
        </div>
      ))}
      <button ref={addButton} type="button" onClick={add}>
        Add a {itemLabel}
      </button>
    </>
  );
}

interface NameInputProps {
  label: string;
  name: string;
  taken: string[];
  onRename: (name: string) => void;
}

/**
 * The name is a key of an object, so it is applied when leaving the input: a
 * half-typed name could match another item and overwrite it.
 */
function NameInput({ label, name, taken, onRename }: NameInputProps) {
  const [text, setText] = useState(name);
  const errorId = useId();
  const trimmed = text.trim();
  const error =
    trimmed === ''
      ? `Enter a name. It is still ${name}.`
      : trimmed !== name && taken.includes(trimmed)
        ? `${trimmed} is already in use. This one is still ${name}.`
        : null;

  return (
    <>
      <input
        aria-label={label}
        value={text}
        aria-invalid={error !== null}
        aria-describedby={errorId}
        spellCheck={false}
        onChange={(event) => setText(event.target.value)}
        onBlur={() => {
          if (error === null && trimmed !== name) onRename(trimmed);
        }}
      />
      <p id={errorId} className="error" hidden={error === null}>
        {error}
      </p>
    </>
  );
}
