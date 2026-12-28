import { readFileSync } from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { compare, covers, matches, overlaps, valid } from './typeselect.js';

// The cases of the SDK's `pkg/typeselect`, byte for byte (`backend/pkg/plugin/extplace/typeselect_test.go` holds the copy to the module that the host is built with):
// the window reads a selector as the SDK's Go readers do.
const cases = JSON.parse(
  readFileSync(path.join(import.meta.dirname, 'typeselect.cases.json'), 'utf8'),
) as {
  readonly valid: ReadonlyArray<{ readonly pattern: string; readonly valid: boolean }>;
  readonly matches: ReadonlyArray<{
    readonly pattern: string;
    readonly type: string;
    readonly matches: boolean;
  }>;
  readonly overlaps: ReadonlyArray<{
    readonly a: string;
    readonly b: string;
    readonly overlaps: boolean;
  }>;
  readonly covers: ReadonlyArray<{
    readonly a: string;
    readonly b: string;
    readonly covers: boolean;
  }>;
  readonly compare: ReadonlyArray<{
    readonly a: string;
    readonly b: string;
    readonly order: number;
  }>;
};

describe('the grammar of a selector of resource types', () => {
  it.each(cases.valid)('valid($pattern) is $valid', ({ pattern, valid: expected }) => {
    expect(valid(pattern)).toBe(expected);
  });

  it.each(cases.matches)(
    'matches($pattern, $type) is $matches',
    ({ pattern, type, matches: expected }) => {
      expect(matches(pattern, type)).toBe(expected);
    },
  );

  it.each(cases.overlaps)('overlaps($a, $b) is $overlaps', ({ a, b, overlaps: expected }) => {
    expect(overlaps(a, b)).toBe(expected);
  });

  it.each(cases.covers)('covers($a, $b) is $covers', ({ a, b, covers: expected }) => {
    expect(covers(a, b)).toBe(expected);
  });

  it.each(cases.compare)('compare($a, $b) is $order', ({ a, b, order }) => {
    expect(Math.sign(compare(a, b))).toBe(order);
  });
});
