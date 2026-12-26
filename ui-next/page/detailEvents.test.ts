import { describe, expect, it, vi } from 'vitest';
import { EVENT_LIMITS, eventsOf, readEvents } from './detailEvents';

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const start = new Date(2026, 11, 14, 9, 0).getTime();
const release = { id: 'release', label: 'Release 42', startMs: start + 35 * MINUTE };
const range = { startMs: start, endMs: start + 3 * HOUR };
const chart = { series: [], range };
const labels = (given: unknown, section: Parameters<typeof eventsOf>[1] = chart) => eventsOf(readEvents(given), section).items.map(({ label }) => label);

describe('the events a view gives', () => {
  it.each([
    ['no id', { ...release, id: ' ' }],
    ['an id that is not text', { ...release, id: 7 }],
    ['no label', { ...release, label: '  ' }],
    ['a label that is not text', { ...release, label: { secret: true } }],
    ['no time', { ...release, startMs: undefined }],
    ['a time that no calendar holds', { ...release, startMs: 9e15 }],
    ['an end before its start', { ...release, endMs: release.startMs - 1 }],
    ['an end that is not a time', { ...release, endMs: Infinity }],
    ['nothing at all', null],
  ])('leaves out one with %s, and keeps the good ones', (_name, bad) => {
    expect(labels([bad, { ...release, id: 'good' }])).toEqual(['09:35 Release 42']);
  });

  it('keeps the first of two with one id, and never runs a getter', () => {
    const getter = vi.fn(() => 'late');
    expect(labels([release, { ...release, label: 'Again' }, Object.defineProperty({ ...release, id: 'got' }, 'label', { get: getter, enumerable: true })])).toEqual(['09:35 Release 42']);
    expect(getter).not.toHaveBeenCalled();
  });

  it.each([undefined, null, 'events', { length: 1 }])('is none for %j, which is no list', (given) => {
    expect(labels(given)).toEqual([]);
  });

  it('is info unless it says a tone the page knows, and puts a long label on one line of a bounded length', () => {
    const [plain, warned, odd] = eventsOf(readEvents([release, { ...release, id: 'b', tone: 'warning' }, { ...release, id: 'c', tone: 'pink', label: `a\n b${'x'.repeat(500)}` }]), chart).items;
    expect([plain?.tone, warned?.tone, odd?.tone]).toEqual(['info', 'warning', 'info']);
    expect(odd?.label).toMatch(/^09:35 a bx+…$/);
    expect(odd?.label.length).toBeLessThan(140);
  });
});

describe('the events on a chart', () => {
  it('says the time alone within a day, and the date when the window has more than one', () => {
    expect(labels([{ ...release, endMs: release.startMs + 10 * MINUTE }])).toEqual(['09:35–09:45 Release 42']);
    const days = { series: [], range: { startMs: start - 24 * HOUR, endMs: range.endMs } };
    expect(labels([release], days)).toEqual(['Dec 14, 09:35 Release 42']);
    expect(labels([{ ...release, startMs: start - 24 * HOUR, endMs: start }], days)).toEqual(['Dec 13, 09:00 – Dec 14, 09:00 Release 42']);
    // A span that began before the window is told apart by its date.
    expect(labels([{ ...release, startMs: start - 24 * HOUR, endMs: start + MINUTE }])).toEqual(['Dec 13, 09:00 – Dec 14, 09:01 Release 42']);
  });

  it('is a moment when it ends as it starts', () => {
    expect(eventsOf(readEvents([{ ...release, endMs: release.startMs }]), chart).items).toEqual([{ id: 'release', label: '09:35 Release 42', startMs: release.startMs, endMs: undefined, tone: 'info' }]);
  });

  it('keeps those in the window: the one asked for, else the one of the readings', () => {
    const at = (minutes: number) => ({ id: String(minutes), label: 'At', startMs: start + minutes * MINUTE });
    const given = [at(-1), at(0), at(60), at(61), at(180), at(181)];
    expect(labels(given)).toEqual(['09:00 At', '10:00 At', '10:01 At', '12:00 At']);
    const series = [{ points: [{ timeMs: start }, { timeMs: start + 30 * MINUTE }] }, { points: [{ timeMs: start + HOUR }] }];
    expect(labels(given, { series })).toEqual(['09:00 At', '10:00 At']);
    // The last bucket is as long as the others.
    expect(labels(given, { series, bucketMs: HOUR })).toEqual(['09:00 At', '10:00 At', '10:01 At']);
    expect(labels(given, { series: [] })).toEqual([]);
  });

  it('keeps the latest, in the order of time, and says that some are left out', () => {
    const many = Array.from({ length: EVENT_LIMITS.shown + 1 }, (_, index) => ({ id: String(index), label: `No ${String(index)}`, startMs: start + index * MINUTE }));
    const { items, cut } = eventsOf(readEvents([...many].reverse()), chart);
    expect(items.map(({ id }) => id)).toEqual(many.slice(1).map(({ id }) => id));
    expect(cut).toBe('Earlier events not shown');
    expect(eventsOf(readEvents(many.slice(1)), chart).cut).toBeUndefined();
    // One that is outside the window is not said to be left out.
    expect(eventsOf(readEvents([...many.slice(1), { ...release, startMs: start - 1 }]), chart).cut).toBeUndefined();
  });

  it('reads so many and says when there are more', () => {
    const far = Array.from({ length: EVENT_LIMITS.read + 1 }, (_, index) => ({ id: String(index), label: 'Early', startMs: start - HOUR }));
    // Which ones it did not read is not known, so not that they are earlier.
    expect(eventsOf(readEvents(far), chart)).toEqual({ items: [], cut: 'Some events not shown' });
  });
});
