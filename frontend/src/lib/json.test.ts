import { describe, expect, it } from 'vitest';
import { isJsonNumber, isSameJson, parseJson } from './json';

describe('parseJson', () => {
  it.each(['12345678901234567890', '-0.12345678901234567890123', '1e400', '1e-400'])(
    'keeps %s exactly',
    (source) => {
      const value = parseJson(`{"n":${source}}`) as { n: unknown };
      expect(JSON.stringify(value)).toBe(`{"n":${source}}`);
      expect(isJsonNumber(value.n)).toBe(true);
    },
  );

  it.each(['0', '-1', '1.50', '1e3', '0.1', '1E-7', '9007199254740991'])(
    'gives a normal number for %s',
    (source) => {
      expect(parseJson(source)).toBe(Number(source));
    },
  );
});

describe('isSameJson', () => {
  it.each([
    ['key order', '{"a":1,"b":[1,2]}', '{"b":[1,2],"a":1}', true],
    ['how a big number is written', '1e30', `1${'0'.repeat(30)}`, true],
    ['the last digit', '12345678901234567890', '12345678901234567891', false],
    ['sign', '-1e400', '1e400', false],
    ['array order', '[1,2]', '[2,1]', false],
    ['type', '1', '"1"', false],
  ])('compares %s', (_, a, b, same) => {
    expect(isSameJson(parseJson(a), parseJson(b))).toBe(same);
  });
});
