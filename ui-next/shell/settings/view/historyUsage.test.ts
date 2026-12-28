import { describe, expect, it } from 'vitest';
import {
  FILLS_WITHIN_DAYS,
  NEAR_LIMIT,
  RATE_AFTER_DAYS,
  UNKNOWN,
  dayText,
  daysText,
  historyFigures,
  instantMs,
  shareOf,
  sizeText,
  totalResources,
  type HistoryFigures,
} from './historyUsage';

// How full the history is, and when it would be full, are read from three numbers the host reports (what it uses, when it begins, the limit a person set) and the clock: a fake usage and a fake clock say each case. The thresholds are named, so a test
// reads them and never copies them. The sizes are in mebibytes, as the limit is set.

const MIB = 1_048_576;
const DAY = 86_400_000;
const NOW = Date.UTC(2026, 11, 20, 12);
/** An instant of the host: decimal microseconds, as text. */
const instant = (ms: number): string => String(ms * 1000);
/** The history began this many days before now. */
const began = (days: number): string => instant(NOW - days * DAY);
/** The figures of a connection that holds `usedBytes` of a limit of `limitMiB`, which is not over it. */
const figuresOf = (
  usedBytes: number,
  limitMiB: number,
  start: string,
  now: number,
): HistoryFigures => {
  const held = historyFigures(
    { used: usedBytes, cap: limitMiB * MIB, over: false, at: now },
    start,
  );
  if (held === undefined) {
    throw new Error('a limit was given');
  }

  return held;
};

describe('the thresholds', () => {
  it('are the proposed ones, so that a change of one is a change a reviewer reads', () => {
    expect([NEAR_LIMIT, FILLS_WITHIN_DAYS, RATE_AFTER_DAYS]).toEqual([0.8, 14, 2]);
  });
});

describe('an instant of the host', () => {
  it('is milliseconds when it is decimal microseconds, and nothing when it is empty or is not a number', () => {
    expect(instantMs('1772366400000000')).toBe(1_772_366_400_000);
    expect(instantMs('')).toBeUndefined();
    expect(instantMs('yesterday')).toBeUndefined();
    expect(instantMs('-5')).toBeUndefined();
    expect(instantMs('12.5')).toBeUndefined();
  });

  it('says the day it falls on', () => {
    expect(dayText(instant(Date.UTC(2026, 11, 4, 12)))).toBe('Dec 4, 2026');
    expect(dayText('')).toBe('');
  });
});

describe('how full the history is', () => {
  it('is within its limit, with no days, when it holds nothing', () => {
    expect(figuresOf(0, 2048, '', NOW)).toEqual({
      used: 0,
      limit: 2048 * MIB,
      fill: 0,
      level: 'within',
      keptDays: undefined,
    });
  });

  it('is told by its fill alone while it has not held the days a rate is read from', () => {
    const young = figuresOf(1900 * MIB, 2048, began(RATE_AFTER_DAYS - 0.01), NOW);
    expect(
      young.keptDays,
      'the first days are the listing of every connection and not growth',
    ).toBeUndefined();
    expect(young.level).toBe('near');
    expect(figuresOf(1000 * MIB, 2048, began(0.5), NOW)).toMatchObject({
      level: 'within',
      keptDays: undefined,
    });
  });

  it('reads the rate from the days it holds: the limit keeps as many days as the history holds, scaled by how much of it is free', () => {
    // 400 MiB over 10 days is 40 MiB a day: 2048 MiB is 51.2 days of it, and 41.2 are left.
    const figures = figuresOf(400 * MIB, 2048, began(10), NOW);
    expect(figures.keptDays).toBeCloseTo(51.2, 6);
    expect(figures.fill).toBeCloseTo(400 / 2048, 9);
    expect(figures.level).toBe('within');
  });

  it('reads a rate from the days it holds from the second day on, and not before', () => {
    expect(figuresOf(100 * MIB, 2048, began(RATE_AFTER_DAYS), NOW).keptDays).toBeCloseTo(
      2048 / 50,
      6,
    );
    expect(
      figuresOf(100 * MIB, 2048, began(RATE_AFTER_DAYS - 0.001), NOW).keptDays,
    ).toBeUndefined();
  });

  it('is near its limit at the share the threshold names, whatever its rate', () => {
    expect(figuresOf(NEAR_LIMIT * 2048 * MIB - 1, 2048, began(1), NOW).level).toBe('within');
    expect(figuresOf(NEAR_LIMIT * 2048 * MIB, 2048, began(1), NOW).level).toBe('near');
  });

  it('is near its limit when, at the rate so far, it would be full within the days the threshold names, and not when it would take longer', () => {
    // 240 MiB of limit, 10 days held: 100 MiB held keeps 24 days, so 14 are left.
    const at = figuresOf(100 * MIB, 240, began(10), NOW);
    expect(at.keptDays).toBeCloseTo(24, 9);
    expect(at.level).toBe('near');
    expect(at.fill, 'well short of the share the threshold names').toBeLessThan(NEAR_LIMIT);
    expect(
      figuresOf(100 * MIB - 1, 240, began(10), NOW).level,
      'a hair less held keeps a hair more than 24 days',
    ).toBe('within');
  });

  it('is at its limit from the limit on, where the days it keeps are the days it holds', () => {
    expect(figuresOf(2048 * MIB - 1, 2048, began(30), NOW).level).toBe('near');
    const full = figuresOf(2048 * MIB, 2048, began(30), NOW);
    expect(full.level).toBe('at');
    expect(full.keptDays).toBeCloseTo(30, 6);
    expect(figuresOf(2100 * MIB, 2048, began(30), NOW)).toMatchObject({
      level: 'at',
      fill: 2100 / 2048,
    });
  });

  it('is a history that began in the future by the clock a history with no days: nothing is projected from a clock that is wrong', () => {
    expect(figuresOf(500 * MIB, 2048, instant(NOW + DAY), NOW).keptDays).toBeUndefined();
  });
});

describe('the words of the numbers', () => {
  it('writes a size in the units the limit is set in', () => {
    expect(sizeText(0)).toBe('0 B');
    expect(sizeText(1023)).toBe('1023 B');
    expect(sizeText(1024)).toBe('1.0 KiB');
    expect(sizeText(850 * MIB)).toBe('850 MiB');
    expect(sizeText(1.4 * 1024 * MIB)).toBe('1.4 GiB');
    expect(sizeText(2048 * MIB)).toBe('2.0 GiB');
    expect(sizeText(12 * 1024 * MIB)).toBe('12 GiB');
    expect(sizeText(3 * 1024 * 1024 * MIB)).toBe('3.0 TiB');
  });

  it('writes the days as an estimate, in days and then in years', () => {
    expect(daysText(0.2)).toBe('~1 d');
    expect(daysText(9.4)).toBe('~9 d');
    expect(daysText(51.2)).toBe('~51 d');
    expect(daysText(364)).toBe('~364 d');
    expect(daysText(365)).toBe('~1 y');
    expect(daysText(800)).toBe('~2 y');
  });
});

describe('a connection whose history is over its limit, or has none', () => {
  it('is over its limit when the host says that what is left of it is live state that the limit never deletes, whatever the fill', () => {
    expect(
      historyFigures({ used: 100 * MIB, cap: 2048 * MIB, over: true, at: NOW }, began(1)),
    ).toMatchObject({ level: 'over', fill: 100 / 2048 });
    expect(
      historyFigures({ used: 3000 * MIB, cap: 2048 * MIB, over: false, at: NOW }, began(1)),
    ).toMatchObject({ level: 'at' });
  });

  it('has no figures when the host sets no limit: a limit is never made up', () => {
    expect(
      historyFigures({ used: 500 * MIB, cap: 0, over: false, at: NOW }, began(10)),
    ).toBeUndefined();
  });
});

describe('what a connection holds', () => {
  const sized = (resources: number | undefined) => ({ ...UNKNOWN, resources });

  it('is a share of what is counted, and none for a connection that has no count or when nothing is', () => {
    const total = totalResources([sized(300), sized(100), sized(undefined)]);
    expect(total).toBe(400);
    expect(shareOf(300, total)).toBe(0.75);
    expect(shareOf(undefined, total)).toBeUndefined();
    expect(shareOf(0, 0)).toBeUndefined();
    expect(UNKNOWN).toEqual({
      resources: undefined,
      atLeast: false,
      since: undefined,
      size: undefined,
    });
  });
});
