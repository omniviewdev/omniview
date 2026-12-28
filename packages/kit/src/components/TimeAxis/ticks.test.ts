import { describe, expect, it } from 'vitest';
import { planTicks } from './ticks';

const utc = (year: number, month: number, day: number, hour = 0, minute = 0) =>
  Date.UTC(year, month - 1, day, hour, minute);
const HOUR = 3_600_000;
const DAY = 24 * HOUR;

const plan = (
  fromMillis: number,
  toMillis: number,
  width: number,
  timeZone: string,
  compact = false,
) => planTicks({ fromMillis, toMillis, width, timeZone, compact });

describe('planTicks: days', () => {
  // Nov 20 21:13 to Dec 7 17:42 UTC: a fortnight and a half, on a strip 1,316 px wide.
  const from = utc(2026, 11, 20, 21, 13);
  const to = utc(2026, 12, 7, 17, 42);

  it('labels each day with its weekday when a day has the room, and marks the first of the month', () => {
    const result = plan(from, to, 1316, 'UTC');
    expect(result.unit).toBe('day');
    expect(result.every).toBe(1);
    const texts = result.labels.map((label) => label.text);
    expect(texts).toContain('Sat 21');
    expect(texts).toContain('Tue Dec 1');
    expect(texts).toContain('Wed 2');
    expect(texts.indexOf('Sat 21')).toBeLessThan(texts.indexOf('Tue Dec 1'));
    expect(result.labels.find((label) => label.text === 'Sat 21')?.dim).toBe(true);
    expect(result.labels.find((label) => label.text === 'Sun 22')?.dim).toBe(true);
    expect(result.labels.find((label) => label.text === 'Mon 23')?.dim).toBe(false);
    expect(result.marks.filter((mark) => mark.major)).toHaveLength(1);
  });

  it('stands a tick at each midnight and a label in the middle of its day', () => {
    const result = plan(from, to, 1316, 'UTC');
    const pixelsPerDay = (1316 * DAY) / (to - from);
    const firstMidnight = (utc(2026, 11, 21) - from) * (1316 / (to - from));
    expect(result.marks[0]?.x).toBeCloseTo(firstMidnight, 1);
    expect(result.marks[1]?.x).toBeCloseTo(firstMidnight + pixelsPerDay, 1);
    const sat = result.labels.find((label) => label.text === 'Sat 21');
    expect(sat?.x).toBeCloseTo(firstMidnight + pixelsPerDay / 2, 1);
  });

  it('shortens the labels when the strip is compact and keeps every day while a day is wide enough', () => {
    const result = plan(from, to, 660, 'UTC', true);
    expect(result.unit).toBe('day');
    expect(result.every).toBe(1);
    const texts = result.labels.map((label) => label.text);
    expect(texts).toContain('21');
    expect(texts).toContain('Dec 1');
    expect(texts).toContain('2');
  });

  it('goes to every second day, and keeps the first of the month, when a day is too narrow for a label', () => {
    const result = plan(from, to, 336, 'UTC', true);
    expect(result.unit).toBe('day');
    expect(result.every).toBe(2);
    for (let at = 1; at < result.labels.length; at += 1) {
      const previous = result.labels[at - 1];
      const current = result.labels[at];
      expect((current?.x ?? 0) - (previous?.x ?? 0)).toBeGreaterThan(20);
    }
  });

  it('leaves out the label of a cell that is mostly out of view', () => {
    const result = plan(from, to, 1316, 'UTC');
    expect(result.labels.map((label) => label.text)).not.toContain('Fri 20');
    expect(result.labels.map((label) => label.text)).toContain('Mon 7');
  });

  it('stands on the zone’s midnight, so a day of 23 hours is a shorter cell', () => {
    // Chicago: summer time begins on Mar 8 2026 at 02:00, so that day is 23 hours long.
    const start = Date.UTC(2026, 2, 7, 6);
    const end = Date.UTC(2026, 2, 10, 5);
    const result = plan(start, end, 213, 'America/Chicago');
    expect(result.unit).toBe('day');
    const xs = result.marks.map((mark) => mark.x);
    expect(xs).toHaveLength(4);
    expect(xs[0]).toBeCloseTo(0, 1);
    expect(xs[1]).toBeCloseTo(72, 1);
    expect(xs[2]).toBeCloseTo(141, 1);
    expect(xs[3]).toBeCloseTo(213, 1);
  });
});

describe('planTicks: finer and coarser', () => {
  it('uses hours for a day, with the date at midnight', () => {
    const result = plan(utc(2026, 12, 6, 12), utc(2026, 12, 7, 12), 660, 'UTC');
    expect(result.unit).toBe('hour');
    const texts = result.labels.map((label) => label.text);
    expect(texts).toContain('Mon 7');
    expect(texts).toContain('18:00');
    expect(result.marks.filter((mark) => mark.major)).toHaveLength(1);
  });

  it('uses minutes for an hour and seconds for a minute', () => {
    expect(plan(utc(2026, 12, 7, 11), utc(2026, 12, 7, 12), 660, 'UTC').unit).toBe('minute');
    const seconds = plan(utc(2026, 12, 7, 11, 59), utc(2026, 12, 7, 12), 660, 'UTC');
    expect(seconds.unit).toBe('second');
    expect(seconds.labels[0]?.text).toMatch(/^\d\d:\d\d:\d\d$/);
  });

  it('uses weeks for a quarter and months for a year, a year for decades', () => {
    expect(plan(utc(2026, 9, 1), utc(2026, 12, 1), 660, 'UTC').unit).toBe('week');
    const months = plan(utc(2026, 1, 1), utc(2026, 12, 31), 660, 'UTC');
    expect(months.unit).toBe('month');
    expect(months.labels.map((label) => label.text)).toContain('Jun');
    expect(plan(utc(2000, 1, 1), utc(2026, 1, 1), 660, 'UTC').unit).toBe('year');
  });

  it('puts the year where a year begins among months', () => {
    const result = plan(utc(2026, 7, 1), utc(2027, 7, 1), 800, 'UTC');
    expect(result.labels.map((label) => label.text)).toContain('2027');
  });

  it('plans nothing for no time or no width', () => {
    expect(plan(5, 5, 600, 'UTC').marks).toEqual([]);
    expect(plan(0, 100, 0, 'UTC').labels).toEqual([]);
  });
});
