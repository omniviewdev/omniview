import { describe, expect, it } from 'vitest';
import { GAP, LEAST, shownOf } from './fit';

describe('shownOf', () => {
  it('shows every item for a box that has no width: it has not been measured', () => {
    expect(shownOf([90, 90], 0)).toBe(2);
  });

  it('shows nothing for no items', () => {
    expect(shownOf([], 100)).toBe(0);
  });

  it('shows every item that fits whole, with the room between them', () => {
    expect(shownOf([60, 60, 60], 180 + 2 * GAP)).toBe(3);
    expect(shownOf([60, 60, 60], 180 + 2 * GAP - 1)).toBeLessThan(3);
  });

  it('shows every item when the last can give way, down to the least it is cut to and no further', () => {
    const before = 60 + GAP + 60 + GAP;
    expect(shownOf([60, 60, 200], before + LEAST)).toBe(3);
    expect(shownOf([60, 60, 200], before + LEAST - 1)).toBe(2);
  });

  it('shows the most that fit whole beside the +N chip, and says the rest', () => {
    expect(shownOf([90, 90, 90], 230)).toBe(2);
    expect(shownOf([90, 90, 90], 200)).toBe(1);
  });

  it('shows at least one item, cut, for a box narrower than the first', () => {
    expect(shownOf([300, 40], 100)).toBe(1);
  });
});
