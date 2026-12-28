import { describe, expect, it } from 'vitest';
import { SIGN_PATHS, type SignName } from './signs';
import { KINDS } from './words';
import type { HistoryChangeKind } from './types';

/** The extent of the strokes of a path made of the commands M, H, V, L and l (absolute and relative), with the half stroke round them: the ink of a sign, as the browser's `getBBox` plus half the stroke would say. */
function inkOf(
  path: string,
  stroke: number,
): {
  readonly left: number;
  readonly right: number;
  readonly top: number;
  readonly bottom: number;
} {
  const tokens = path.match(/[MmLlHhVv]|-?\d*\.?\d+/g) ?? [];
  let x = 0;
  let y = 0;
  let command = '';
  const points: Array<readonly [number, number]> = [];
  for (let at = 0; at < tokens.length;) {
    const token = tokens[at] ?? '';
    if (/[A-Za-z]/.test(token)) {
      command = token;
      at += 1;
    }

    const first = Number(tokens[at]);
    switch (command) {
      case 'M':
      case 'L':
        x = first;
        y = Number(tokens[at + 1]);
        at += 2;
        break;
      case 'l':
      case 'm':
        x += first;
        y += Number(tokens[at + 1]);
        at += 2;
        break;
      case 'H':
        x = first;
        at += 1;
        break;
      case 'h':
        x += first;
        at += 1;
        break;
      case 'V':
        y = first;
        at += 1;
        break;
      case 'v':
        y += first;
        at += 1;
        break;
      default:
        throw new Error(`unread command ${command} in ${path}`);
    }

    points.push([x, y]);
  }

  const half = stroke / 2;
  return {
    left: Math.min(...points.map(([px]) => px)) - half,
    right: Math.max(...points.map(([px]) => px)) + half,
    top: Math.min(...points.map(([, py]) => py)) - half,
    bottom: Math.max(...points.map(([, py]) => py)) + half,
  };
}

describe('the signs of the rail', () => {
  const NAMES = Object.keys(SIGN_PATHS) as SignName[];

  it('has a sign for every kind of change the rail can draw, and the same sign for the two kinds that say a thing began', () => {
    const kinds = Object.keys(KINDS) as HistoryChangeKind[];
    expect(kinds.map((kind) => KINDS[kind].sign).sort()).toEqual([
      'both-ways',
      'minus',
      'not-equal',
      'plus',
      'plus',
    ]);
    expect(new Set(kinds.map((kind) => KINDS[kind].sign))).toEqual(new Set(NAMES));
    expect(KINDS.created.sign).toBe(KINDS['first-seen'].sign);
  });

  // The rule: the ink of every sign is centred on the centre of its 12 by 12 artboard in both directions, so that the artboard, centred in a ring by the grid, centres the ink in the ring.
  // A font character is not: where a `+`, a `≠` or a `↔` sits depends on its face (the kit probe measured the text signs 1.4 to 1.9 px under the centre of the ring).
  for (const name of NAMES) {
    it(`draws ${name} centred on the centre of its artboard, with its ink inside it`, () => {
      const ink = inkOf(SIGN_PATHS[name], 1.5);
      expect((ink.left + ink.right) / 2).toBeCloseTo(6, 5);
      expect((ink.top + ink.bottom) / 2).toBeCloseTo(6, 5);
      expect(ink.left).toBeGreaterThanOrEqual(0);
      expect(ink.right).toBeLessThanOrEqual(12);
      expect(ink.top).toBeGreaterThanOrEqual(0);
      expect(ink.bottom).toBeLessThanOrEqual(12);
    });
  }
});
