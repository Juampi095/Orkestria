import { describe, expect, it } from 'vitest';
import {
  parseConditionConfig,
  parseHttpConfig,
  parseTransformConfig,
  withOperator,
} from './configs';

const literal = { kind: 'literal', value: null };
const reference = { kind: 'reference', node_id: 'n', path: '/a' };

describe('parsing stored configurations', () => {
  it.each([
    [
      'http',
      parseHttpConfig,
      {
        method: 'POST',
        url: 'https://example.com',
        headers: { 'X-A': reference },
        body: { kind: 'operation', name: 'concat', args: [literal, reference] },
        timeout_ms: 5,
        retry_policy: { max_attempts: 1 },
      },
    ],
    ['transform', parseTransformConfig, { fields: { a: literal, b: reference } }],
    ['condition', parseConditionConfig, { left: reference, operator: 'exists' }],
  ])('keeps a whole %s config', (_, parse, config) => {
    expect(parse(config)).toEqual(config);
  });

  // Los borradores se guardan sin validar la config: cualquier forma puede llegar.
  it.each([
    ['an unknown key', parseHttpConfig({ method: 'GET', url: 'u', connection_id: 'c' })],
    ['an unknown method', parseHttpConfig({ method: 'TRACE' })],
    ['headers that are not an object', parseHttpConfig({ headers: [literal] })],
    ['a retry policy with more options', parseHttpConfig({ retry_policy: { delay: 1 } })],
    [
      'an extra key in an expression',
      parseTransformConfig({ fields: { a: { ...literal, x: 1 } } }),
    ],
    ['an unknown kind', parseTransformConfig({ fields: { a: { kind: 'script' } } })],
    ['a value that is not an expression', parseTransformConfig({ fields: { a: 'text' } })],
    [
      'an inherited name as operation',
      parseTransformConfig({ fields: { a: { kind: 'operation', name: 'toString', args: [] } } }),
    ],
    ['an inherited name as operator', parseConditionConfig({ operator: 'toString' })],
    [
      'a bad argument inside an operation',
      parseConditionConfig({ left: { kind: 'operation', name: 'trim', args: [null] } }),
    ],
  ])('gives up on %s', (_, parsed) => {
    expect(parsed).toBeNull();
  });
});

it('drops the right operand for operators that do not take it, and restores one', () => {
  const config = { operator: 'equals', right: { kind: 'literal' as const, value: 1 } };
  const exists = withOperator(config, 'exists');
  expect(exists).toEqual({ operator: 'exists' });
  expect(withOperator(exists, 'contains').right).toBeDefined();
});
