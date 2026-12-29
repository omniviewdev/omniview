import { describe, expect, it } from 'vitest';
import { normalizeBands } from './coverage';
import { estimateLabelWidth, placeLabels } from './labels';
import { moveOfKey, settle, targetOf, type KeyInfo, type MoveContext } from './motion';
import type { TimeBand } from './types';

const SECOND = 1_000_000n;
const MINUTE = 60n * SECOND;
const HOUR = 60n * MINUTE;
const DAY = 24n * HOUR;
const t = (n: number) => String(BigInt(n) * SECOND);
const at = (n: number) => BigInt(n) * SECOND;

const key = (name: string, modifiers: Partial<KeyInfo> = {}): KeyInfo => ({
  key: name,
  shiftKey: false,
  altKey: false,
  ctrlKey: false,
  metaKey: false,
  ...modifiers,
});

describe('moveOfKey', () => {
  it('maps each key of the keyboard model to one move', () => {
    expect(moveOfKey(key('ArrowLeft'))).toBe('step-back');
    expect(moveOfKey(key('ArrowRight'))).toBe('step-forward');
    expect(moveOfKey(key('ArrowLeft', { shiftKey: true }))).toBe('ten-back');
    expect(moveOfKey(key('ArrowRight', { shiftKey: true }))).toBe('ten-forward');
    expect(moveOfKey(key('ArrowLeft', { altKey: true }))).toBe('change-back');
    expect(moveOfKey(key('ArrowRight', { altKey: true }))).toBe('change-forward');
    expect(moveOfKey(key('PageUp'))).toBe('day-forward');
    expect(moveOfKey(key('PageDown'))).toBe('day-back');
    expect(moveOfKey(key('Home'))).toBe('start');
    expect(moveOfKey(key('End'))).toBe('end');
  });

  it('treats the vertical arrows as a slider does, and leaves Alt with them to the window', () => {
    expect(moveOfKey(key('ArrowUp'))).toBe('step-forward');
    expect(moveOfKey(key('ArrowDown'))).toBe('step-back');
    expect(moveOfKey(key('ArrowUp', { altKey: true }))).toBeUndefined();
    expect(moveOfKey(key('ArrowDown', { altKey: true }))).toBeUndefined();
  });

  it('leaves every other key, and every chord with Control or Command, to the browser', () => {
    expect(moveOfKey(key('a'))).toBeUndefined();
    expect(moveOfKey(key('Enter'))).toBeUndefined();
    expect(moveOfKey(key('ArrowLeft', { ctrlKey: true }))).toBeUndefined();
    expect(moveOfKey(key('Home', { metaKey: true }))).toBeUndefined();
  });
});

const TOP = 1000n * HOUR;
const baseContext: MoveContext = {
  lowest: 0n,
  highest: TOP,
  step: HOUR,
  start: 10n * HOUR,
  bands: undefined,
  allowGaps: true,
  allowBeforeStart: true,
  changeAt: undefined,
};

describe('targetOf', () => {
  const from = 50n * HOUR;

  it('moves a step, ten steps or a day from where the handle stands', () => {
    expect(targetOf('step-forward', from, baseContext)).toBe(from + HOUR);
    expect(targetOf('step-back', from, baseContext)).toBe(from - HOUR);
    expect(targetOf('ten-forward', from, baseContext)).toBe(from + 10n * HOUR);
    expect(targetOf('ten-back', from, baseContext)).toBe(from - 10n * HOUR);
    expect(targetOf('day-forward', from, baseContext)).toBe(from + DAY);
    expect(targetOf('day-back', from, baseContext)).toBe(from - DAY);
  });

  it('goes to the start of the record on Home and to the end of the range on End', () => {
    expect(targetOf('start', from, baseContext)).toBe(10n * HOUR);
    expect(targetOf('end', from, baseContext)).toBe(TOP);
  });

  it('stops at the ends of the range instead of passing them', () => {
    expect(targetOf('step-back', 30n * MINUTE, baseContext)).toBe(0n);
    expect(targetOf('day-back', 3n * HOUR, baseContext)).toBe(0n);
    expect(targetOf('step-forward', TOP, baseContext)).toBe(TOP);
    expect(targetOf('day-forward', TOP - HOUR, baseContext)).toBe(TOP);
  });

  it('jumps to the change the caller names, and nowhere when there is none', () => {
    const changeAt: MoveContext['changeAt'] = (instant, direction) =>
      direction === 'next' ? instant + 7n * HOUR : instant > 20n * HOUR ? 20n * HOUR : undefined;
    const context = { ...baseContext, changeAt };
    expect(targetOf('change-forward', from, context)).toBe(from + 7n * HOUR);
    expect(targetOf('change-back', from, context)).toBe(20n * HOUR);
    expect(targetOf('change-back', 10n * HOUR, context)).toBeUndefined();
    expect(targetOf('change-forward', from, baseContext)).toBeUndefined();
  });

  it('computes with counts past 2^53 exactly', () => {
    const big = 2n ** 60n;
    const context: MoveContext = {
      ...baseContext,
      lowest: big,
      highest: big + DAY * 10n,
      step: 1n,
      start: big,
    };
    expect(targetOf('step-forward', big + 5n, context)).toBe(big + 6n);
    expect(targetOf('ten-back', big + 5n, context)).toBe(big);
    expect(targetOf('end', big, context)).toBe(big + DAY * 10n);
  });
});

describe('where a handle may rest', () => {
  const bands = (list: readonly TimeBand[]) => normalizeBands(list, 0n, 1000n * SECOND);
  const gap = bands([
    { kind: 'not-observed', span: { from: t(400), to: t(600) }, reason: 'closed' },
  ]);
  const before = bands([{ kind: 'before-start', span: { from: t(0), to: t(100) } }]);
  const context = (overrides: Partial<MoveContext>): MoveContext => ({
    ...baseContext,
    highest: 1000n * SECOND,
    step: 50n * SECOND,
    bands: gap,
    ...overrides,
  });

  it('lets a handle stand in a gap by default', () => {
    expect(targetOf('step-forward', at(380), context({ step: 50n * SECOND }))).toBe(at(430));
    expect(settle(at(500), 0, context({}))).toBe(at(500));
  });

  it('carries a handle over a gap that is forbidden, to its far edge, whichever way it moves', () => {
    const forbidden = context({ allowGaps: false });
    expect(targetOf('step-forward', at(380), forbidden)).toBe(at(600));
    expect(targetOf('step-back', at(620), forbidden)).toBe(at(400) - 1n);
  });

  it('puts a pointer at the nearer edge of a forbidden gap', () => {
    const forbidden = context({ allowGaps: false });
    expect(settle(at(430), 0, forbidden)).toBe(at(400) - 1n);
    expect(settle(at(570), 0, forbidden)).toBe(at(600));
  });

  it('stops at the near edge of a gap that runs to the end of the range, as there is no far edge', () => {
    const edge = bands([
      { kind: 'not-observed', span: { from: t(900), to: t(1000) }, reason: 'closed' },
    ]);
    const forbidden = context({ allowGaps: false, bands: edge });
    expect(settle(at(950), 1, forbidden)).toBe(at(900) - 1n);
    expect(targetOf('step-forward', at(880), forbidden)).toBe(at(900) - 1n);
    expect(targetOf('step-forward', at(900) - 1n, forbidden)).toBe(at(900) - 1n);
  });

  it('can forbid the time before the record begins, and Home then lands where it begins', () => {
    const forbidden = context({ allowBeforeStart: false, bands: before, start: at(100) });
    expect(targetOf('step-back', at(110), forbidden)).toBe(at(100));
    expect(settle(at(40), 0, forbidden)).toBe(at(100));
    expect(targetOf('start', at(500), forbidden)).toBe(at(100));
  });
});

describe('placeLabels', () => {
  it('centres a label over its handle and keeps it inside the strip', () => {
    expect(placeLabels([{ center: 300, width: 100 }], 600)).toEqual([300]);
    expect(placeLabels([{ center: 10, width: 100 }], 600)).toEqual([50]);
    expect(placeLabels([{ center: 595, width: 100 }], 600)).toEqual([550]);
  });

  it('moves the later of two labels aside, or back inside the strip, so that none covers another', () => {
    const [a = 0, b = 0] = placeLabels(
      [
        { center: 300, width: 100 },
        { center: 310, width: 100 },
      ],
      600,
    );
    expect(b - a).toBeGreaterThanOrEqual(104);
    const [c = 0, d = 0] = placeLabels(
      [
        { center: 540, width: 100 },
        { center: 590, width: 100 },
      ],
      600,
    );
    expect(d).toBeLessThanOrEqual(550);
    expect(d - c).toBeGreaterThanOrEqual(104);
    expect(c).toBeGreaterThanOrEqual(50);
  });

  it('keeps the order of the labels it is given', () => {
    const [a = 0, b = 0] = placeLabels(
      [
        { center: 400, width: 80 },
        { center: 100, width: 80 },
      ],
      600,
    );
    expect(a).toBeGreaterThan(b);
  });

  it('estimates a label from its text', () => {
    expect(estimateLabelWidth('Dec 2, 14:20:07')).toBeGreaterThan(estimateLabelWidth('Now'));
  });
});
