import { describe, expect, it } from 'vitest';
import { agoText, durationText, momentText, weekdayText, zoneNameAt } from './format';
import {
  civilOf,
  instantOfCivil,
  offsetAt,
  resolveZone,
  zoneAbbreviation,
  civilMillis,
} from './zone';

const at = (year: number, month: number, day: number, hour = 0, minute = 0, second = 0) =>
  BigInt(Date.UTC(year, month - 1, day, hour, minute, second)) * 1000n;
const HOUR = 3_600_000_000n;
const MINUTE = 60_000_000n;
const SECOND = 1_000_000n;
const DAY = 24n * HOUR;

describe('the wall clock of a zone', () => {
  it('says what a clock in Chicago, UTC and Kolkata read at one instant', () => {
    const instant = at(2026, 12, 2, 20, 20, 7);
    expect(momentText(instant, 'America/Chicago', 2026)).toBe('Dec 2, 14:20:07');
    expect(momentText(instant, 'UTC', 2026)).toBe('Dec 2, 20:20:07');
    expect(momentText(instant, 'Asia/Kolkata', 2026)).toBe('Dec 3, 01:50:07');
    expect(weekdayText(instant, 'America/Chicago')).toBe('Wednesday');
  });

  it('adds the year only when it is not the reference year, and the seconds only when asked', () => {
    const instant = at(2026, 12, 2, 20, 20, 7);
    expect(momentText(instant, 'UTC', 2027)).toBe('Dec 2, 2026, 20:20:07');
    expect(momentText(instant, 'UTC', undefined)).toBe('Dec 2, 20:20:07');
    expect(momentText(instant, 'UTC', 2026, false)).toBe('Dec 2, 20:20');
  });

  it('names the zone by what it is called at that instant, so winter and summer differ', () => {
    expect(zoneNameAt(at(2026, 12, 2, 20), 'America/Chicago')).toBe('CST');
    expect(zoneNameAt(at(2026, 6, 2, 20), 'America/Chicago')).toBe('CDT');
    expect(zoneNameAt(at(2026, 6, 2, 20), 'UTC')).toBe('UTC');
    expect(zoneAbbreviation(Date.UTC(2026, 5, 2), 'Asia/Kolkata')).toBe('GMT+5:30');
  });

  it('keeps the clock a day of 23 or 25 hours long when summer time begins and ends', () => {
    expect(offsetAt(Date.UTC(2026, 2, 8, 5), 'America/Chicago')).toBe(-6 * 3_600_000);
    expect(offsetAt(Date.UTC(2026, 2, 8, 9), 'America/Chicago')).toBe(-5 * 3_600_000);
    const midnightBefore = instantOfCivil(Date.UTC(2026, 2, 8), 'America/Chicago');
    const midnightAfter = instantOfCivil(Date.UTC(2026, 2, 9), 'America/Chicago');
    expect(midnightBefore).toBe(Date.UTC(2026, 2, 8, 6));
    expect(midnightAfter).toBe(Date.UTC(2026, 2, 9, 5));
    expect(midnightAfter - midnightBefore).toBe(23 * 3_600_000);
    const fallBefore = instantOfCivil(Date.UTC(2026, 10, 1), 'America/Chicago');
    const fallAfter = instantOfCivil(Date.UTC(2026, 10, 2), 'America/Chicago');
    expect(fallAfter - fallBefore).toBe(25 * 3_600_000);
  });

  it('reads the wall clock back through the civil count', () => {
    const civil = civilOf(Date.UTC(2026, 11, 2, 20, 20, 7), 'America/Chicago');
    expect(civil).toMatchObject({
      year: 2026,
      month: 12,
      day: 2,
      hour: 14,
      minute: 20,
      second: 7,
      weekday: 3,
    });
    expect(civilMillis(civil)).toBe(Date.UTC(2026, 11, 2, 14, 20, 7));
    expect(civilOf(Date.UTC(2026, 11, 2, 0), 'America/Chicago').hour).toBe(18);
  });

  it('reads local time in the zone the caller named, UTC as UTC, and an unknown name as the machine zone', () => {
    expect(resolveZone('utc', 'America/Chicago')).toBe('UTC');
    expect(resolveZone('local', 'America/Chicago')).toBe('America/Chicago');
    const machine = resolveZone('local', undefined);
    expect(resolveZone('local', 'Not/AZone')).toBe(machine);
    expect(machine.length).toBeGreaterThan(0);
  });
});

describe('durations', () => {
  it('writes the two largest units that are not zero', () => {
    expect(durationText(13n * HOUR + 45n * MINUTE)).toBe('13 h 45 min');
    expect(durationText(2n * DAY + 14n * HOUR + 3n * MINUTE)).toBe('2 d 14 h');
    expect(durationText(27n * MINUTE)).toBe('27 min');
    expect(durationText(10n * HOUR + 10n * MINUTE)).toBe('10 h 10 min');
    expect(durationText(DAY)).toBe('1 d');
    expect(durationText(3n * HOUR)).toBe('3 h');
    expect(durationText(42n * SECOND)).toBe('42 s');
    expect(durationText(0n)).toBe('0 ms');
    expect(durationText(-HOUR)).toBe('1 h');
  });

  it('writes less than a second in milliseconds, so that a short stretch is not called 0 s', () => {
    expect(durationText(321_000n)).toBe('321 ms');
    expect(durationText(SECOND - 1_000n)).toBe('999 ms');
    expect(durationText(-321_000n)).toBe('321 ms');
    expect(durationText(SECOND)).toBe('1 s');
  });

  it('says how long ago, how long ahead, and just now', () => {
    expect(agoText(4n * DAY + 21n * HOUR + 5n * MINUTE)).toBe('4 d 21 h ago');
    expect(agoText(SECOND - 1n)).toBe('just now');
    expect(agoText(-3n * HOUR)).toBe('in 3 h');
  });
});
