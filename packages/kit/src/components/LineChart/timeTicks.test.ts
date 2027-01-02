// The round wall-clock instants of the time axis across a clock change, in named zones.
import { expect, it } from 'vitest';
import { timeTicks } from './timeTicks';

const HOUR = 3_600_000;
const NEW_YORK = 'America/New_York';
/** Each tick as its words and its hours after the start. */
const ticks = (start: number, end: number, zone: string) =>
  timeTicks(start, end, zone).map(({ at, text }) => [
    text,
    Math.round(((at * (end - start)) / HOUR) * 100) / 100,
  ]);

it('keeps each date on its own midnight after the clocks go back', () => {
  // October 30 to November 4, 2026; November 1 has 25 hours.
  expect(ticks(Date.UTC(2026, 9, 30, 4), Date.UTC(2026, 10, 3, 5), NEW_YORK)).toEqual([
    ['Oct 30', 0],
    ['Oct 31', 24],
    ['Nov 1', 48],
    ['Nov 2', 73],
    ['Nov 3', 97],
  ]);
});

it('keeps each date on its own midnight after the clocks go forward', () => {
  // March 6 to March 10, 2026; March 8 has 23 hours.
  expect(ticks(Date.UTC(2026, 2, 6, 5), Date.UTC(2026, 2, 10, 4), NEW_YORK)).toEqual([
    ['Mar 6', 0],
    ['Mar 7', 24],
    ['Mar 8', 48],
    ['Mar 9', 71],
    ['Mar 10', 95],
  ]);
});

it('keeps round hours, and the date at a midnight, over a day that holds a clock change', () => {
  expect(ticks(Date.UTC(2026, 10, 1, 4), Date.UTC(2026, 10, 2, 5), NEW_YORK)).toEqual([
    ['Nov 1', 0],
    ['06:00', 7],
    ['12:00', 13],
    ['18:00', 19],
    ['Nov 2', 25],
  ]);
});

it('names every hour of a night that repeats one', () => {
  expect(ticks(Date.UTC(2026, 10, 1, 4), Date.UTC(2026, 10, 1, 8), NEW_YORK)).toEqual([
    ['Nov 1', 0],
    ['01:00', 1],
    ['01:00', 2],
    ['02:00', 3],
    ['03:00', 4],
  ]);
});

it('goes on by the even hours after a night that skips one of them', () => {
  // New York, March 8, 2026: 02:00 is 03:00.
  expect(ticks(Date.UTC(2026, 2, 8, 5), Date.UTC(2026, 2, 8, 15), NEW_YORK)).toEqual([
    ['Mar 8', 0],
    ['03:00', 2],
    ['04:00', 3],
    ['06:00', 5],
    ['08:00', 7],
    ['10:00', 9],
  ]);
});

it('has no ticks for a range that does not end', () => {
  expect(timeTicks(0, Number.NaN, 'UTC')).toEqual([]);
});

it('names a day whose midnight does not exist where that day begins', () => {
  // Havana, March 8, 2026: 00:00 is 01:00.
  expect(ticks(Date.UTC(2026, 2, 6, 5), Date.UTC(2026, 2, 10, 4), 'America/Havana')).toEqual([
    ['Mar 6', 0],
    ['Mar 7', 24],
    ['Mar 8', 48],
    ['Mar 9', 71],
    ['Mar 10', 95],
  ]);
});

it('has steps of seconds, and says them, where the axis is a fine one', () => {
  const start = Date.UTC(2026, 2, 6, 10, 0, 58);
  const fine = (span: number) =>
    timeTicks(start, start + span, 'UTC', true).map(({ text }) => text);
  expect(fine(5000)).toEqual([
    '10:00:58',
    '10:00:59',
    '10:01:00',
    '10:01:01',
    '10:01:02',
    '10:01:03',
  ]);
  expect(fine(60_000)).toEqual(['10:01:00', '10:01:15', '10:01:30', '10:01:45']);
  // A long axis is the one it was, and one that is not fine never has seconds.
  expect(fine(20 * 60_000)).toEqual(['10:05', '10:10', '10:15', '10:20']);
  expect(timeTicks(start, start + 5000, 'UTC').map(({ text }) => text)).toEqual(['10:01']);
});
