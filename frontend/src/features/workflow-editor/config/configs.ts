import {
  EMPTY_LITERAL,
  hasOnlyKeys,
  isObject,
  parseExpression,
  type Expression,
} from './expression';

// Cada parse devuelve null si el formulario no puede mostrar la config completa:
// editarla igual borraría en silencio lo que no entiende.

export type NamedExpressions = Record<string, Expression>;

// --- action.http ---

export const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'];
export const MAX_TIMEOUT_MS = 15_000;
export const DEFAULT_TIMEOUT_MS = 10_000;
export const MAX_ATTEMPTS = 3;

export interface HttpConfig {
  method: string;
  url: string;
  headers?: NamedExpressions;
  body?: Expression;
  timeout_ms?: number;
  retry_policy?: { max_attempts: number };
}

export function parseHttpConfig(raw: Record<string, unknown>): HttpConfig | null {
  const { method = 'GET', url = '', headers, body, timeout_ms: timeout, retry_policy: retry } = raw;
  if (!hasOnlyKeys(raw, ['method', 'url', 'headers', 'body', 'timeout_ms', 'retry_policy'])) {
    return null;
  }
  if (typeof method !== 'string' || !HTTP_METHODS.includes(method)) return null;
  if (typeof url !== 'string') return null;

  const config: HttpConfig = { method, url };
  if (headers !== undefined) {
    const parsed = parseNamedExpressions(headers);
    if (!parsed) return null;
    config.headers = parsed;
  }
  if (body !== undefined) {
    const parsed = parseExpression(body);
    if (!parsed) return null;
    config.body = parsed;
  }
  if (timeout !== undefined) {
    if (typeof timeout !== 'number') return null;
    config.timeout_ms = timeout;
  }
  if (retry !== undefined) {
    if (!isObject(retry) || !hasOnlyKeys(retry, ['max_attempts'])) return null;
    if (typeof retry.max_attempts !== 'number') return null;
    config.retry_policy = { max_attempts: retry.max_attempts };
  }
  return config;
}

// --- data.transform ---

export interface TransformConfig {
  fields: NamedExpressions;
}

export function parseTransformConfig(raw: Record<string, unknown>): TransformConfig | null {
  if (!hasOnlyKeys(raw, ['fields'])) return null;
  const fields = parseNamedExpressions(raw.fields ?? {});
  return fields && { fields };
}

// --- logic.condition ---

// Debe coincidir con conditionOperators del backend (internal/domain/workflow/nodes.go).
export const OPERATORS: Record<string, { label: string; needsRight: boolean }> = {
  equals: { label: 'is equal to', needsRight: true },
  not_equals: { label: 'is not equal to', needsRight: true },
  contains: { label: 'contains', needsRight: true },
  greater_than: { label: 'is greater than', needsRight: true },
  greater_or_equal: { label: 'is greater than or equal to', needsRight: true },
  less_than: { label: 'is less than', needsRight: true },
  less_or_equal: { label: 'is less than or equal to', needsRight: true },
  exists: { label: 'exists', needsRight: false },
  not_exists: { label: 'does not exist', needsRight: false },
};

export interface ConditionConfig {
  left?: Expression;
  operator: string;
  right?: Expression;
}

export function parseConditionConfig(raw: Record<string, unknown>): ConditionConfig | null {
  const { left, operator = 'equals', right } = raw;
  if (!hasOnlyKeys(raw, ['left', 'operator', 'right'])) return null;
  if (typeof operator !== 'string' || !Object.hasOwn(OPERATORS, operator)) return null;

  const config: ConditionConfig = { operator };
  for (const [side, value] of [['left', left] as const, ['right', right] as const]) {
    if (value === undefined) continue;
    const parsed = parseExpression(value);
    if (!parsed) return null;
    config[side] = parsed;
  }
  return config;
}

export function withOperator(config: ConditionConfig, operator: string): ConditionConfig {
  const { right = EMPTY_LITERAL, ...rest } = config;
  return OPERATORS[operator]?.needsRight ? { ...rest, operator, right } : { ...rest, operator };
}

// --- Mapas de nombre a expresión (headers, fields) ---

function parseNamedExpressions(raw: unknown): NamedExpressions | null {
  if (!isObject(raw)) return null;
  const entries: [string, Expression][] = [];
  for (const [name, value] of Object.entries(raw)) {
    const expression = parseExpression(value);
    if (!expression) return null;
    entries.push([name, expression]);
  }
  return Object.fromEntries(entries);
}
