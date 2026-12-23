import { expect, it } from 'vitest';
import { formatDuration } from './time';

it.each([
  ['10:00:00.000Z', '10:00:00.350Z', '350 ms'],
  ['10:00:00.000Z', '10:00:02.449Z', '2.4 s'],
  ['10:00:00.000Z', '10:00:59.970Z', '1 min 0 s'],
  ['10:00:00.000Z', '10:01:59.700Z', '2 min 0 s'],
])('formats the time from %s to %s as %s', (from, to, expected) => {
  expect(formatDuration(`2026-12-23T${from}`, `2026-12-23T${to}`)).toBe(expected);
});
