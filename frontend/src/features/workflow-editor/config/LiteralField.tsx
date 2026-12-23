import { useId, useState } from 'react';
import { isJsonNumber, parseJson } from '../../../lib/json';
import type { Literal } from './expression';

type LiteralType = 'text' | 'number' | 'boolean' | 'json';

interface LiteralFieldProps {
  value: Literal;
  onChange: (value: Literal) => void;
}

/**
 * Edits a fixed value of any JSON type. What is being typed can be invalid for a
 * moment ("-", an open brace), so the text lives here and only valid values go out.
 */
export function LiteralField({ value, onChange }: LiteralFieldProps) {
  const [draft, setDraft] = useState(() => toDraft(value));
  // Si el valor cambió desde afuera (por ejemplo, se borró otra fila), lo tipeado ya no corresponde.
  if (draft.committed !== value.value) setDraft(toDraft(value));

  const change = (type: LiteralType, text: string) => {
    const next = toLiteral(type, text);
    setDraft({ type, text, committed: next.value });
    onChange(next);
  };

  const errorId = useId();
  const { type, text } = draft;
  const isInvalid = !('value' in value);
  return (
    <>
      <select
        aria-label="Type"
        value={type}
        onChange={(event) => {
          const next = event.target.value as LiteralType;
          change(next, next === 'boolean' ? 'true' : text);
        }}
      >
        <option value="text">Text</option>
        <option value="number">Number</option>
        <option value="boolean">True or false</option>
        <option value="json">JSON</option>
      </select>
      {type === 'boolean' ? (
        <select
          aria-label="Value"
          value={text}
          onChange={(event) => change(type, event.target.value)}
        >
          <option value="true">true</option>
          <option value="false">false</option>
        </select>
      ) : type === 'json' ? (
        <textarea
          aria-label="Value"
          rows={4}
          value={text}
          aria-invalid={isInvalid}
          aria-describedby={errorId}
          spellCheck={false}
          onChange={(event) => change(type, event.target.value)}
        />
      ) : (
        <input
          aria-label="Value"
          value={text}
          inputMode={type === 'number' ? 'decimal' : undefined}
          aria-invalid={isInvalid}
          aria-describedby={errorId}
          onChange={(event) => change(type, event.target.value)}
        />
      )}
      {isInvalid && (
        <p id={errorId} className="error">
          {type === 'number' ? 'Enter a number, such as 10 or 2.5.' : 'Enter a valid JSON value.'}
        </p>
      )}
    </>
  );
}

function toDraft({ value }: Literal): { type: LiteralType; text: string; committed: unknown } {
  if (typeof value === 'string') return { type: 'text', text: value, committed: value };
  const text = value === undefined ? '' : JSON.stringify(value, null, 2);
  if (isJsonNumber(value)) return { type: 'number', text, committed: value };
  if (typeof value === 'boolean') return { type: 'boolean', text, committed: value };
  return { type: 'json', text, committed: value };
}

function toLiteral(type: LiteralType, text: string): Literal {
  if (type === 'text') return { kind: 'literal', value: text };
  try {
    const value = parseJson(text);
    if (type === 'number' && !isJsonNumber(value)) return { kind: 'literal' };
    return { kind: 'literal', value };
  } catch {
    return { kind: 'literal' };
  }
}
