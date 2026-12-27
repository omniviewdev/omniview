// The port of the stack's placement against the mock's own rule (placementOracle.ts), on a sample that has every outcome in it: the notices probe runs all 10,000 layouts each night.
import { describe, expect, it } from 'vitest';
import { decide, HOME } from './placement';
import { againstTheMock } from './placementOracle';

describe('the port gives the answer the mock gives', () => {
  it('on 1,000 layouts of controls, on windows of every size, from every place the stack can be in', () => {
    const { wrong, tally } = againstTheMock(1000, decide, HOME);
    expect(wrong).toEqual([]);
    // The sample has every outcome in it, or it proves nothing about the ones it lacks.
    expect(tally.default).toBeGreaterThan(50);
    expect(tally.kept).toBeGreaterThan(20);
    expect(tally.moved).toBeGreaterThan(200);
    expect(tally.yield).toBeGreaterThan(20);
  });
});
