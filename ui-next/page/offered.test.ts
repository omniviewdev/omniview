import { afterEach, describe, expect, it } from 'vitest';
import {
  forgetOffered,
  MAX_OFFERED_LISTS,
  offeredCount,
  recallOffered,
  rememberOffered,
} from './offered';

afterEach(forgetOffered);

describe('what a page offered', () => {
  it('is remembered for a list, apart from any rows, so a list with nothing to show keeps its place for the selection column', () => {
    expect(recallOffered('k')).toBeUndefined();
    rememberOffered('k', [{ id: 'delete', label: 'Delete selected' }]);
    expect(recallOffered('k')).toEqual([{ id: 'delete', label: 'Delete selected' }]);
    rememberOffered('k', []);
    expect(recallOffered('k')).toEqual([]);
    expect(recallOffered(undefined)).toBeUndefined();
  });

  it('is bounded: the oldest lists go first, and a list seen again is the newest', () => {
    for (let index = 0; index < MAX_OFFERED_LISTS; index++) {
      rememberOffered(`k${String(index)}`, []);
    }

    rememberOffered('k0', []);
    rememberOffered('new', []);
    expect(offeredCount()).toBe(MAX_OFFERED_LISTS);
    expect(recallOffered('k0')).toEqual([]);
    expect(recallOffered('k1')).toBeUndefined();
  });
});
