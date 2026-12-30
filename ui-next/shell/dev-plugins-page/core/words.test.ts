import { describe, expect, it } from 'vitest';
import { counted, durationOf, problemsSummary, stageFace, stageName, toolWord } from './words';

describe('durationOf', () => {
  it('says a build in the unit a person reads: milliseconds under a second, seconds under a minute, then minutes', () => {
    expect([0, 640, 999, 1000, 3100, 59_949, 60_000, 72_000, 3_600_000].map(durationOf)).toEqual([
      '0 ms',
      '640 ms',
      '999 ms',
      '1.0 s',
      '3.1 s',
      '59.9 s',
      '1 min 0 s',
      '1 min 12 s',
      '60 min 0 s',
    ]);
  });
});

describe('problemsSummary', () => {
  it('says the errors and the warnings, singular and plural, and nothing for none', () => {
    expect(problemsSummary(0, 0)).toBe('');
    expect(problemsSummary(1, 0)).toBe('1 error');
    expect(problemsSummary(2, 1)).toBe('2 errors, 1 warning');
    expect(problemsSummary(0, 3)).toBe('3 warnings');
    expect(problemsSummary(1204, 0)).toBe('1,204 errors');
  });

  it('counts with its noun', () => {
    expect(counted(1, 'error', 'errors')).toBe('1 error');
    expect(counted(0, 'error', 'errors')).toBe('0 errors');
  });
});

describe("the words of the host's states", () => {
  it("says a stage the host names by the page's word, or by its own name", () => {
    expect([
      stageName('build'),
      stageName('ui'),
      stageName('controllers'),
      stageName('x-ray'),
    ]).toEqual(['Build', 'Interface', 'Controllers', 'x-ray']);
  });

  it('gives each stage state a role and a word, and a neutral face to one the host has none promised for', () => {
    expect(stageFace('ready')).toEqual({ role: 'healthy', word: 'Ready' });
    expect(stageFace('pending')).toMatchObject({ role: 'progress', queued: true });
    expect(stageFace('n/a')).toEqual({ role: 'stopped', word: 'Not needed' });
    expect(stageFace('mystery')).toEqual({ role: 'stopped', word: 'mystery' });
    expect(stageFace('')).toEqual({ role: 'stopped', word: 'Unknown' });
  });

  it("words a tool of the host's, or leaves the one it has no word for as it came", () => {
    expect([toolWord('go-build'), toolWord('vite'), toolWord('rollup'), toolWord('')]).toEqual([
      'Go build',
      'Vite',
      'rollup',
      '',
    ]);
  });
});
