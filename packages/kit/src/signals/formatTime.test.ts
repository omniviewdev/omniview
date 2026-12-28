import { describe, expect, it } from 'vitest';
import { formatTime } from './formatTime';

const at = (
  year: number,
  month: number,
  day: number,
  hour = 0,
  minute = 0,
  second = 0,
  millis = 0,
) => Date.UTC(year, month - 1, day, hour, minute, second, millis);

// 2026-11-16 14:03:07 UTC: winter in the northern zones, summer in Auckland.
const INSTANT = at(2026, 11, 16, 14, 3, 7);

describe('formatTime: the wall clock of a zone at an instant', () => {
  it.each([
    ['UTC', '2026-11-16 14:03:07'],
    ['America/New_York', '2026-11-16 09:03:07'],
    ['Asia/Kolkata', '2026-11-16 19:33:07'],
    ['Pacific/Auckland', '2026-11-17 03:03:07'],
  ])('in %s reads %s', (zone, text) => {
    expect(formatTime(INSTANT, 'datetime', zone)).toBe(text);
  });

  it('draws the clock alone, or the day alone, in the zone it is asked for', () => {
    expect(formatTime(INSTANT, 'time', 'Pacific/Auckland')).toBe('03:03:07');
    expect(formatTime(INSTANT, 'date', 'Pacific/Auckland')).toBe('2026-11-17');
    expect(formatTime(INSTANT, 'date', 'America/New_York')).toBe('2026-11-16');
  });

  it('is a datetime when it is given no style', () => {
    expect(formatTime(INSTANT, undefined, 'UTC')).toBe('2026-11-16 14:03:07');
  });

  it('pads every field to two digits and the year to four, and drops the milliseconds', () => {
    expect(formatTime(at(2026, 1, 2, 3, 4, 5, 999), 'datetime', 'UTC')).toBe('2026-01-02 03:04:05');
    expect(formatTime(at(2026, 12, 31, 0, 0, 0), 'time', 'UTC')).toBe('00:00:00');
  });

  it('reads midnight as 00, never 24', () => {
    expect(formatTime(at(2026, 6, 1, 4, 0, 0), 'datetime', 'America/New_York')).toBe(
      '2026-06-01 00:00:00',
    );
  });

  describe('across a daylight-saving change', () => {
    it('skips the spring hour in New York: 01:59:59 then 03:00:00', () => {
      expect(formatTime(at(2026, 3, 8, 6, 59, 59), 'datetime', 'America/New_York')).toBe(
        '2026-03-08 01:59:59',
      );
      expect(formatTime(at(2026, 3, 8, 7, 0, 0), 'datetime', 'America/New_York')).toBe(
        '2026-03-08 03:00:00',
      );
    });

    it('says the autumn hour twice in New York: 01:59:59 and then 01:00:00 again', () => {
      expect(formatTime(at(2026, 11, 1, 5, 59, 59), 'datetime', 'America/New_York')).toBe(
        '2026-11-01 01:59:59',
      );
      expect(formatTime(at(2026, 11, 1, 6, 0, 0), 'datetime', 'America/New_York')).toBe(
        '2026-11-01 01:00:00',
      );
      expect(formatTime(at(2026, 11, 1, 7, 0, 0), 'datetime', 'America/New_York')).toBe(
        '2026-11-01 02:00:00',
      );
    });

    it('moves a European zone on its own date, not on the date New York moves', () => {
      // Europe changes on the last Sunday of March (the 29th in 2026), the United States on the second (the 8th).
      expect(formatTime(at(2026, 3, 29, 0, 59, 59), 'datetime', 'Europe/London')).toBe(
        '2026-03-29 00:59:59',
      );
      expect(formatTime(at(2026, 3, 29, 1, 0, 0), 'datetime', 'Europe/London')).toBe(
        '2026-03-29 02:00:00',
      );
      expect(formatTime(at(2026, 3, 10, 12, 0, 0), 'datetime', 'Europe/London')).toBe(
        '2026-03-10 12:00:00',
      );
      expect(formatTime(at(2026, 3, 10, 12, 0, 0), 'datetime', 'America/New_York')).toBe(
        '2026-03-10 08:00:00',
      );
    });

    it('moves the day with the zone across midnight', () => {
      expect(formatTime(at(2026, 3, 8, 4, 59, 59), 'date', 'America/New_York')).toBe('2026-03-07');
      expect(formatTime(at(2026, 3, 8, 5, 0, 0), 'date', 'America/New_York')).toBe('2026-03-08');
    });
  });

  describe('with no zone', () => {
    it('reads the wall clock of the viewer', () => {
      // The viewer's zone is read from the `Date` getters; the same zone, named through `Intl`, must say the same.
      const viewer = Intl.DateTimeFormat().resolvedOptions().timeZone;
      for (const instant of [
        INSTANT,
        at(2026, 3, 8, 7, 0, 0),
        at(2026, 11, 1, 6, 0, 0),
        at(2026, 6, 30, 23, 59, 59),
      ]) {
        expect(formatTime(instant, 'datetime')).toBe(formatTime(instant, 'datetime', viewer));
      }
    });

    it('reads the zone of the viewer for a name the engine does not know', () => {
      expect(formatTime(INSTANT, 'datetime', 'Not/AZone')).toBe(formatTime(INSTANT, 'datetime'));
      expect(formatTime(INSTANT, 'datetime', '')).toBe(formatTime(INSTANT, 'datetime'));
    });
  });

  it('gives an empty text for an instant that is not a time', () => {
    expect(formatTime(Number.NaN, 'datetime', 'UTC')).toBe('');
    expect(formatTime(Infinity, 'time', 'UTC')).toBe('');
    expect(formatTime(8.64e15 + 1, 'date', 'UTC')).toBe('');
  });
});
