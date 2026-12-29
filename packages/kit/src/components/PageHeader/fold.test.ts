import { describe, expect, it } from 'vitest';
import { leastOf, shownLinks } from './fold';

describe('shownLinks', () => {
  it('shows every linked fact while the line holds them all, or has no width', () => {
    expect(shownLinks([60], [60, 60], 180)).toBe(2);
    expect(shownLinks([60], [60, 60], 0)).toBe(2);
  });

  it('cuts the facts that only say before it folds a link', () => {
    expect(shownLinks([48], [60, 60], 170)).toBe(2);
  });

  it('shows every link where they fit once the plain facts give way, with no room held for +n', () => {
    expect(shownLinks([48], [40, 40, 40], 170)).toBe(3);
  });

  it('folds from the last, holding the room of the +n button', () => {
    expect(shownLinks([40], [60, 60, 60], 200)).toBe(1);
  });
});

describe('leastOf', () => {
  it('keeps about eight characters of the words, and whole what stands beside them', () => {
    // A separator, a tile and a Copy take 63 px beside 91 px of words.
    expect(leastOf(154, 91, 12, true)).toBe(63 + 58);
  });

  it('keeps words shorter than that whole', () => {
    expect(leastOf(60, 20, 12, false)).toBe(60);
  });
});
