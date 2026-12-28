import { describe, expect, it } from 'vitest';
import { SEVERITIES } from '../signals/vocabulary';
import { LEVEL_RANK, LEVEL_SEVERITY } from './level';
import type { LogLevel } from './types';

const LEVELS = [
  'trace',
  'debug',
  'info',
  'warn',
  'error',
  'fatal',
] as const satisfies readonly LogLevel[];

describe('the levels of a log', () => {
  it("are the steps of the severity scale in the same order, with logs' own word for the fourth: warn is the scale's warning", () => {
    expect(LEVELS.map((level) => LEVEL_SEVERITY[level])).toEqual([...SEVERITIES]);
    expect(LEVELS.filter((level) => LEVEL_SEVERITY[level] !== level)).toEqual(['warn']);
    expect(LEVEL_SEVERITY.warn).toBe('warning');
  });

  it('rank as the scale does, trace 1 up to fatal 6, so that a threshold keeps its level and every level above it', () => {
    expect(LEVELS.map((level) => LEVEL_RANK[level])).toEqual([1, 2, 3, 4, 5, 6]);
  });
});
