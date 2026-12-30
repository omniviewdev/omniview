// The words of events beside a chart, in named zones.
import { describe, expect, it } from 'vitest';
import { eventWords } from './timeWords';

const at = (text: string) => Date.parse(text);
const words = (
  start: string,
  end: string,
  zone: string,
  ...events: ReadonlyArray<readonly [string, string?]>
) => {
  const spans = events.map(([from, to]) => ({
    startMs: at(from),
    endMs: to === undefined ? undefined : at(to),
  }));
  return spans.map(eventWords(spans, at(start), at(end), zone));
};

describe('the time of an event', () => {
  it('is to the minute, and has no date within one day', () => {
    expect(
      words(
        '2026-12-14T09:00Z',
        '2026-12-14T12:00Z',
        'UTC',
        ['2026-12-14T09:35:42.120Z'],
        ['2026-12-14T10:00Z', '2026-12-14T10:20Z'],
        ['2026-12-14T11:00:05Z', '2026-12-14T11:00:44Z'],
      ),
    ).toEqual(['09:35', '10:00–10:20', '11:00']);
  });

  it('has the date when the window or a span crosses midnight, in the zone of the chart, and the day once', () => {
    expect(
      words('2026-12-14T09:00Z', '2026-12-14T12:00Z', 'Asia/Tokyo', ['2026-12-14T09:35Z']),
    ).toEqual(['18:35']);
    expect(
      words(
        '2026-12-14T14:00Z',
        '2026-12-14T17:00Z',
        'Asia/Tokyo',
        ['2026-12-14T14:35Z', '2026-12-14T14:45Z'],
        ['2026-12-14T16:00Z'],
      ),
    ).toEqual(['Dec 14, 23:35–23:45', 'Dec 15, 01:00']);
    expect(
      words('2026-12-14T09:00Z', '2026-12-14T12:00Z', 'UTC', [
        '2026-12-13T09:00Z',
        '2026-12-14T09:01Z',
      ]),
    ).toEqual(['Dec 13, 09:00–Dec 14, 09:01']);
  });

  it('has the year when a span is longer than one, and the zone when a clock change repeats an hour', () => {
    expect(
      words('2026-12-14T09:00Z', '2026-12-14T12:00Z', 'UTC', [
        '2024-12-14T09:00Z',
        '2026-12-14T10:00Z',
      ]),
    ).toEqual(['Dec 14, 2024, 09:00–Dec 14, 2026, 10:00']);
    expect(
      words('2026-11-01T04:00Z', '2026-11-01T08:00Z', 'America/New_York', [
        '2026-11-01T05:45Z',
        '2026-11-01T06:15Z',
      ]),
    ).toEqual(['01:45 EDT–01:15 EST']);
  });

  it('is the date alone where everything is at midnight', () => {
    expect(
      words(
        '2026-12-01T00:00Z',
        '2026-12-14T00:00Z',
        'UTC',
        ['2026-12-03T00:00Z'],
        ['2026-12-05T00:00Z', '2026-12-07T00:00Z'],
      ),
    ).toEqual(['Dec 3', 'Dec 5–Dec 7']);
    expect(
      words('2025-12-01T00:00Z', '2026-12-20T00:00Z', 'UTC', [
        '2025-12-14T00:00Z',
        '2026-12-14T00:00Z',
      ]),
    ).toEqual(['Dec 14, 2025–Dec 14, 2026']);
  });
});
