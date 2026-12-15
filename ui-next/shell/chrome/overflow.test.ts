import { describe, expect, it } from 'vitest';
import { fitCount, ITEM_GAP } from './overflow';

// The rule of the status bar's overflow: items leave from the end of the displayed order, and More stands after what is left. Widths are in pixels; the bar measures and this decides.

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
