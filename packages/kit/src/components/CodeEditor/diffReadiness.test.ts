import { expect, it } from 'vitest';

import { diffReadiness } from './diffReadiness';

const comparison = (upToDate: boolean, quitEarly: boolean) => ({ _diffModel: { get: () => ({
  isDiffUpToDate: { get: () => upToDate },
  diff: { get: () => ({ quitEarly }) },
}) } });

it('accepts a complete diff with or without changes', () => {
  expect(diffReadiness(comparison(true, false), [])).toBe('ready');
  expect(diffReadiness(comparison(true, false), [{ old: 2, new: 3 }])).toBe('ready');
});

it('does not treat approximate, invalidated or incompatible results as ready', () => {
  expect(diffReadiness(comparison(true, true), [{ old: 2, new: 3 }])).toBe('unavailable');
  expect(diffReadiness(comparison(false, false), [{ old: 2, new: 3 }])).toBe('pending');
  expect(diffReadiness(comparison(true, false), null)).toBe('pending');
  expect(diffReadiness({}, [])).toBe('unavailable');
});
