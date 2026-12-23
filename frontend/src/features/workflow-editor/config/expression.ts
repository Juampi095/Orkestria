/** ValueExpression of the workflow definition (spec §3.3). */
export type Expression = Literal | Reference | Operation;

export interface Literal {
  kind: 'literal';
  /** Absent while what the user typed is not a valid value; publishing rejects it. */
  value?: unknown;
}

export interface Reference {
  kind: 'reference';
  node_id: string;
  /** JSON Pointer into the node's output; empty for the whole output. */
  path: string;
}

export interface Operation {
  kind: 'operation';
  name: string;
  args: Expression[];
}

export const MAX_EXPRESSION_DEPTH = 5;

export const EMPTY_REFERENCE: Reference = { kind: 'reference', node_id: '', path: '' };
export const EMPTY_LITERAL: Literal = { kind: 'literal', value: '' };

// Debe coincidir con operationArity del backend (internal/domain/workflow/expression.go).
export const OPERATIONS: Record<string, { label: string; variadic: boolean }> = {
  concat: { label: 'Join texts', variadic: true },
  lowercase: { label: 'To lower case', variadic: false },
  uppercase: { label: 'To upper case', variadic: false },
  trim: { label: 'Trim spaces', variadic: false },
  to_string: { label: 'To text', variadic: false },
  to_number: { label: 'To number', variadic: false },
};

/** Null if it is not an expression the form can show; drafts are stored without checking them. */
export function parseExpression(raw: unknown): Expression | null {
  if (!isObject(raw)) return null;
  switch (raw.kind) {
    case 'literal':
      if (!hasOnlyKeys(raw, ['kind', 'value'])) return null;
      return 'value' in raw ? { kind: 'literal', value: raw.value } : { kind: 'literal' };
    case 'reference': {
      const { node_id: nodeId = '', path = '' } = raw;
      if (!hasOnlyKeys(raw, ['kind', 'node_id', 'path'])) return null;
      if (typeof nodeId !== 'string' || typeof path !== 'string') return null;
      return { kind: 'reference', node_id: nodeId, path };
    }
    case 'operation': {
      if (!hasOnlyKeys(raw, ['kind', 'name', 'args'])) return null;
      if (typeof raw.name !== 'string' || !Object.hasOwn(OPERATIONS, raw.name)) return null;
      if (!Array.isArray(raw.args)) return null;
      const args = raw.args.map(parseExpression);
      if (!args.every((arg) => arg !== null)) return null;
      return { kind: 'operation', name: raw.name, args };
    }
    default:
      return null;
  }
}

export function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export function hasOnlyKeys(value: Record<string, unknown>, keys: string[]): boolean {
  return Object.keys(value).every((key) => keys.includes(key));
}
