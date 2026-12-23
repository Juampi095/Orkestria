import { useId, useRef } from 'react';
import { NODE_CATALOG } from '../nodeCatalog';
import styles from './config.module.css';
import {
  EMPTY_LITERAL,
  EMPTY_REFERENCE,
  MAX_EXPRESSION_DEPTH,
  OPERATIONS,
  type Expression,
  type Operation,
  type Reference,
} from './expression';
import { LiteralField } from './LiteralField';
import { useReferenceSources } from './ReferenceContext';

interface ExpressionFieldProps {
  label: string;
  value: Expression;
  onChange: (value: Expression) => void;
  depth?: number;
}

/** Edits a ValueExpression: a fixed value, the output of a previous node or an operation. */
export function ExpressionField({ label, value, onChange, depth = 1 }: ExpressionFieldProps) {
  const sources = useReferenceSources();

  const changeKind = (kind: string) => {
    if (kind === 'literal') onChange(EMPTY_LITERAL);
    if (kind === 'reference') {
      onChange({ ...EMPTY_REFERENCE, node_id: sources[0]?.nodeId ?? '' });
    }
    // Lo que ya estaba pasa a ser el valor que se transforma.
    if (kind === 'operation') onChange({ kind: 'operation', name: 'lowercase', args: [value] });
  };

  return (
    <fieldset className={styles.expression}>
      <legend>{label}</legend>
      <select
        aria-label="Source"
        value={value.kind}
        onChange={(event) => changeKind(event.target.value)}
      >
        <option value="literal">Fixed value</option>
        <option value="reference">Output of a previous node</option>
        {(depth < MAX_EXPRESSION_DEPTH || value.kind === 'operation') && (
          <option value="operation">Operation</option>
        )}
      </select>
      {value.kind === 'literal' && <LiteralField value={value} onChange={onChange} />}
      {value.kind === 'reference' && <ReferenceFields value={value} onChange={onChange} />}
      {value.kind === 'operation' && (
        <OperationFields value={value} onChange={onChange} depth={depth} />
      )}
    </fieldset>
  );
}

function ReferenceFields({
  value,
  onChange,
}: {
  value: Reference;
  onChange: (value: Reference) => void;
}) {
  const sources = useReferenceSources();
  const suggestionsId = useId();
  const source = sources.find(({ nodeId }) => nodeId === value.node_id);
  return (
    <>
      <select
        aria-label="Node"
        value={value.node_id}
        aria-invalid={!source}
        onChange={(event) => onChange({ ...value, node_id: event.target.value })}
      >
        {!source && (
          <option value={value.node_id}>
            {value.node_id ? `${value.node_id} (does not run before this node)` : 'Choose a node'}
          </option>
        )}
        {sources.map(({ nodeId, nodeType }) => (
          <option key={nodeId} value={nodeId}>
            {NODE_CATALOG[nodeType].label} ({nodeId})
          </option>
        ))}
      </select>
      {sources.length === 0 && (
        <p className="muted">No node runs before this one yet. Connect it first.</p>
      )}
      <input
        aria-label="Path in its output"
        value={value.path}
        placeholder="/path (empty: the whole output)"
        list={suggestionsId}
        spellCheck={false}
        onChange={(event) => onChange({ ...value, path: event.target.value })}
      />
      <datalist id={suggestionsId}>
        {source?.paths.map((path) => (
          <option key={path} value={path} />
        ))}
      </datalist>
    </>
  );
}

function OperationFields({
  value,
  onChange,
  depth,
}: {
  value: Operation;
  onChange: (value: Operation) => void;
  depth: number;
}) {
  const { name, args } = value;
  const variadic = OPERATIONS[name]?.variadic ?? false;
  const addButton = useRef<HTMLButtonElement>(null);

  const changeName = (next: string) => {
    const size = OPERATIONS[next]?.variadic ? 2 : 1;
    const kept = OPERATIONS[next]?.variadic ? args : args.slice(0, 1);
    const missing = Math.max(0, size - kept.length);
    onChange({
      ...value,
      name: next,
      args: [...kept, ...Array<Expression>(missing).fill(EMPTY_LITERAL)],
    });
  };

  return (
    <>
      <select
        aria-label="Operation"
        value={name}
        onChange={(event) => changeName(event.target.value)}
      >
        {Object.entries(OPERATIONS).map(([id, { label }]) => (
          <option key={id} value={id}>
            {label}
          </option>
        ))}
      </select>
      {args.map((arg, index) => (
        <ExpressionField
          key={index}
          label={variadic ? `Text ${index + 1}` : 'Of'}
          value={arg}
          depth={depth + 1}
          onChange={(next) => onChange({ ...value, args: args.with(index, next) })}
        />
      ))}
      {variadic && (
        <div className="actions">
          {args.length > 2 && (
            <button
              type="button"
              onClick={() => {
                onChange({ ...value, args: args.slice(0, args.length - 1) });
                // Con dos textos este botón desaparece, y el foco con él.
                addButton.current?.focus();
              }}
            >
              Remove the last text
            </button>
          )}
          <button
            ref={addButton}
            type="button"
            onClick={() => onChange({ ...value, args: [...args, EMPTY_LITERAL] })}
          >
            Add a text
          </button>
        </div>
      )}
    </>
  );
}
