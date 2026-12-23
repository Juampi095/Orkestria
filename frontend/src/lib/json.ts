// JSON.rawJSON y el tercer argumento del reviver (ES2026) todavía no están en
// los tipos de TypeScript.
declare global {
  interface JSON {
    rawJSON?: (text: string) => { rawJSON: string };
    isRawJSON?: (value: unknown) => value is { rawJSON: string };
  }
}

/**
 * JSON.parse that keeps numbers a double cannot hold (long ids, 1e400) as raw JSON,
 * so that stringifying gives back the same number. Without it, opening a workflow
 * and saving it would silently change them.
 */
export function parseJson(text: string): unknown {
  return JSON.parse(text, (_key, value: unknown, context?: { source?: string }) => {
    const source = context?.source;
    if (typeof value !== 'number' || source === undefined || !JSON.rawJSON) return value;
    return canonicalNumber(source) === canonicalNumber(String(value))
      ? value
      : JSON.rawJSON(source);
  });
}

export function isJsonNumber(value: unknown): boolean {
  return typeof value === 'number' || (JSON.isRawJSON?.(value) ?? false);
}

/** Equality of JSON values. Ignores key order, which PostgreSQL does not keep (jsonb). */
export function isSameJson(a: unknown, b: unknown): boolean {
  return JSON.stringify(a, canonicalize) === JSON.stringify(b, canonicalize);
}

function canonicalize(_key: string, value: unknown): unknown {
  // PostgreSQL también reescribe los números: 1e400 vuelve con todos sus dígitos.
  if (JSON.isRawJSON?.(value)) return { number: canonicalNumber(value.rawJSON) };
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return value;
  return Object.fromEntries(Object.entries(value).sort(([a], [b]) => (a < b ? -1 : 1)));
}

/** The same text for every way to write a number: 1.50, 15e-1 and 1.5 give `15e-1`. */
function canonicalNumber(source: string): string {
  const [mantissa = '', exponent = '0'] = source.toLowerCase().split('e');
  const [integer = '', fraction = ''] = mantissa.replace('-', '').split('.');
  const digits = (integer + fraction).replace(/^0+/, '');
  const significant = digits.replace(/0+$/, '');
  if (significant === '') return '0';
  const power = Number(exponent) - fraction.length + (digits.length - significant.length);
  return `${source.startsWith('-') ? '-' : ''}${significant}e${power}`;
}
