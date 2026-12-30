import { describe, expect, it } from 'vitest';
import { GAP, LEAST, MORE, MORE_FEW, shownOf, SLIVER } from './fit';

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

  it('keeps the room of one digit for the +N chip of a row of fewer than ten', () => {
    expect(shownOf([60, 60], 60 + GAP + MORE_FEW)).toBe(1);
    expect(shownOf([60, 60], 60 + GAP + MORE_FEW - 1)).toBe(0);
    expect(
      shownOf(
        Array.from({ length: 12 }, () => 60),
        60 + GAP + MORE_FEW,
      ),
    ).toBe(0);
  });

  it('shows the first item cut for a box narrower than it that leaves it room to be read, and no sliver of it: the +N chip then has them all', () => {
    expect(shownOf([300, 40], LEAST + GAP + MORE)).toBe(1);
    expect(shownOf([300, 40], LEAST + GAP + MORE - 1)).toBe(0);
    expect(shownOf([300], SLIVER)).toBe(1);
    expect(shownOf([75], SLIVER - 1)).toBe(0);
  });
});
