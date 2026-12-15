import { describe, expect, it } from 'vitest';
import { fitCount, ITEM_GAP, LANE_KEEP, TOP_SHOWN } from './overflow';

// The rule of the bars' overflow: items leave from the end of the displayed order, and More stands after what is left. Widths are in pixels; the bar measures and this decides.

const MORE = 40;
const hundreds = (count: number) => Array.from({ length: count }, () => 100);
/** The width of `count` items of 100 px with the gaps between them. */
const row = (count: number) => count * 100 + Math.max(0, count - 1) * ITEM_GAP;

describe('how many items stand in the bar', () => {
  it('is all of them when they fit, with no room kept for More', () => {
    expect(fitCount(hundreds(4), row(4), MORE)).toBe(4);
    expect(fitCount(hundreds(4), row(4) + 500, MORE)).toBe(4);
  });

  it('takes items away from the end, one at a time, and keeps room for More beside the ones that stay', () => {
    expect(fitCount(hundreds(4), row(4) - 1, MORE)).toBe(3);
    expect(fitCount(hundreds(4), row(3) + ITEM_GAP + MORE, MORE)).toBe(3);
    expect(fitCount(hundreds(4), row(3) + ITEM_GAP + MORE - 1, MORE)).toBe(2);
    expect(fitCount(hundreds(4), row(1) + ITEM_GAP + MORE, MORE)).toBe(1);
  });

  it('leaves the order alone: an item that does not fit keeps every later item with it, however narrow', () => {
    expect(fitCount([300, 20, 20], 200, MORE)).toBe(0);
    expect(fitCount([60, 300, 20], 200, MORE)).toBe(1);
  });

  it('is none when not even one item fits beside More, and still none for a bar with no room', () => {
    expect(fitCount(hundreds(3), row(1) + ITEM_GAP + MORE - 1, MORE)).toBe(0);
    expect(fitCount(hundreds(3), -50, MORE)).toBe(0);
  });

  it('draws an item whose width is not known yet, so that it can be measured', () => {
    expect(fitCount([100, undefined, undefined], 150, MORE)).toBe(3);
  });

  it('has nothing to fit with no item', () => {
    expect(fitCount([], 0, MORE)).toBe(0);
  });
});

describe('how many items stand in the top row', () => {
  const SQUARE = 30;
  const squares = (count: number) => Array.from({ length: count }, () => SQUARE);
  /** What the lane has to give: what it is and what the group holds now, beyond what it keeps. */
  const room = (lane: number, group: number) => lane + group - LANE_KEEP;
  const row = (count: number) => count * SQUARE + Math.max(0, count - 1) * ITEM_GAP;

  it('never draws more than the most it is given, whatever room there is, and the rest are in More', () => {
    expect(fitCount(squares(5), 10_000, SQUARE, TOP_SHOWN)).toBe(TOP_SHOWN);
    expect(fitCount(squares(TOP_SHOWN), 10_000, SQUARE, TOP_SHOWN)).toBe(TOP_SHOWN);
    expect(fitCount(squares(1), 10_000, SQUARE, TOP_SHOWN)).toBe(1);
  });

  it('keeps room for More beside the ones that stand only when something is left for it', () => {
    expect(fitCount(squares(3), row(2) + ITEM_GAP + SQUARE, SQUARE, TOP_SHOWN)).toBe(2);
    expect(fitCount(squares(3), row(2) + ITEM_GAP + SQUARE - 1, SQUARE, TOP_SHOWN)).toBe(1);
    // With no item left over, there is no More to leave room for.
    expect(fitCount(squares(2), row(2), SQUARE, TOP_SHOWN)).toBe(2);
  });

  it('leaves the lane above its 48 px floor: a lane that stands at it is a strip that gave way, so no item stands and all are in More', () => {
    // Two items are drawn (64 px) and the lane is 48 px: the tabs have used the rest of the row.
    expect(fitCount(squares(2), room(48, row(2)), SQUARE, TOP_SHOWN)).toBe(0);
    expect(fitCount(squares(2), room(49, row(2)), SQUARE, TOP_SHOWN)).toBe(2);
    // With three items and the lane just above its floor, the 64 px it gives hold one item and More, and not two.
    expect(fitCount(squares(3), room(49, row(2)), SQUARE, TOP_SHOWN)).toBe(1);
  });
});
