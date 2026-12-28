import { describe, expect, it } from 'vitest';
import {
  BADGE_HEIGHT,
  badgeWidth,
  placeBadges,
  type Box,
  type Place,
  type Spot,
} from './slotBadges';

// Where the numbered badges of the slot overlay go (EX5b): at the corner of each place's outline, never over another badge, the legend or the edge of the pane, and none when the pane is full.

const window: Box = { x: 0, y: 0, width: 1280, height: 800 };
const at = (home: Box, pane: Box = window): Place => ({ home, pane });
const crowd = (n: number, home: Box, pane: Box = window): Place[] =>
  Array.from({ length: n }, () => at(home, pane));

const overlap = (a: Spot, b: Spot, width: number): boolean =>
  a.x < b.x + width && b.x < a.x + width && a.y < b.y + BADGE_HEIGHT && b.y < a.y + BADGE_HEIGHT;
const inside = (spot: Spot, box: Box, width: number): boolean =>
  spot.x >= box.x &&
  spot.y >= box.y &&
  spot.x + width <= box.x + box.width &&
  spot.y + BADGE_HEIGHT <= box.y + box.height;

describe('the badges', () => {
  it('are as wide as the largest number needs', () => {
    expect([badgeWidth(9), badgeWidth(99), badgeWidth(100), badgeWidth(1000)]).toEqual([
      16, 24, 32, 40,
    ]);
  });

  it('go a little inside the top left corner of a small place, and of a panel the top right, where its text does not start', () => {
    const [small] = placeBadges([at({ x: 300, y: 120, width: 100, height: 30 })], [], 24);
    expect(small!.x).toBeGreaterThanOrEqual(300);
    expect(small!.x).toBeLessThan(300 + 26 + 24);
    expect(small!.y).toBeGreaterThanOrEqual(120);
    expect(small!.y).toBeLessThan(120 + 2 * (BADGE_HEIGHT + 2));
    const [panel] = placeBadges([at({ x: 300, y: 120, width: 400, height: 200 })], [], 24);
    expect(panel!.x + 24).toBeLessThanOrEqual(700);
    expect(panel!.x + 24).toBeGreaterThan(700 - 2 * 26);
    expect(panel!.y).toBeGreaterThanOrEqual(120);
    expect(panel!.y).toBeLessThan(120 + 2 * (BADGE_HEIGHT + 2));
  });

  it('take the free cell next to one that is taken, toward the inside of the place, and then the one below', () => {
    const [first, second, third] = placeBadges(
      crowd(3, { x: 300, y: 120, width: 100, height: 30 }),
      [],
      24,
    ) as Spot[];
    expect(second).toEqual({ x: first.x + 26, y: first.y });
    expect(third).toEqual({ x: first.x, y: first.y + 18 });
    const [a, b, c] = placeBadges(
      crowd(3, { x: 300, y: 120, width: 400, height: 200 }),
      [],
      24,
    ) as Spot[];
    expect(b).toEqual({ x: a.x - 26, y: a.y });
    expect(c).toEqual({ x: a.x, y: a.y + 18 });
  });

  it('never overlap, however many places crowd one corner, and never leave the pane', () => {
    const pane: Box = { x: 300, y: 40, width: 700, height: 600 };
    const spots = placeBadges(crowd(500, { x: 320, y: 60, width: 30, height: 12 }, pane), [], 32);
    expect(spots.every((spot) => spot !== undefined)).toBe(true);
    const placed = spots as Spot[];
    expect(placed.every((spot) => inside(spot, pane, 32))).toBe(true);
    for (const [i, spot] of placed.entries()) {
      for (const other of placed.slice(i + 1)) {
        expect(overlap(spot, other, 32)).toBe(false);
      }
    }
  });

  it('stay inside the pane of a place that is at its edge: a place at the right edge gets its badge to the left of the edge', () => {
    const pane: Box = { x: 900, y: 40, width: 380, height: 700 };
    const [spot] = placeBadges([at({ x: 1270, y: 100, width: 10, height: 30 }, pane)], [], 24);
    expect(inside(spot!, pane, 24)).toBe(true);
  });

  it('keep out of what they are told to avoid', () => {
    const legend: Box = { x: 0, y: 0, width: 400, height: 100 };
    const spots = placeBadges(
      crowd(40, { x: 10, y: 10, width: 300, height: 80 }),
      [legend],
      24,
    ) as Spot[];
    expect(spots.every((spot) => spot !== undefined && !(spot.x < 400 && spot.y < 100))).toBe(true);
  });

  it('are none for the places a full pane has no cell left for, and the rest are as they were', () => {
    const pane: Box = { x: 0, y: 0, width: 80, height: 16 };
    const spots = placeBadges(crowd(5, { x: 0, y: 0, width: 80, height: 16 }, pane), [], 24);
    expect(spots.filter((spot) => spot !== undefined)).toHaveLength(3);
    expect(spots.slice(3)).toEqual([undefined, undefined]);
  });

  it('are none in a pane too small for one', () => {
    expect(
      placeBadges(
        [at({ x: 0, y: 0, width: 10, height: 10 }, { x: 0, y: 0, width: 10, height: 10 })],
        [],
        24,
      ),
    ).toEqual([undefined]);
  });
});
