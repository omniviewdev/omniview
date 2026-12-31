// @vitest-environment node
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ageTip } from '../table/age';
import { timeText } from './timeText';

const AT = Date.UTC(2026, 10, 16, 14, 3, 7);

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('a time as a person reads it', () => {
  it('says as much as its style, in the order of the system', () => {
    const zone = 'UTC';
    expect(timeText(AT, 'clock', { zone })).toBe('2:03 PM');
    expect(timeText(AT, 'time', { zone })).toBe('2:03:07 PM');
    expect(timeText(AT, 'date', { zone })).toBe('Nov 16, 2026');
    expect(timeText(AT, 'moment', { zone })).toBe('Nov 16, 2026, 2:03 PM');
    expect(timeText(AT, 'datetime', { zone })).toBe('Nov 16, 2026, 2:03:07 PM');
  });

  it("is in the viewer's own zone, on both sides of a change of the clock, and in another only where one is named", () => {
    const viewer = new Intl.DateTimeFormat('en-US', { dateStyle: 'medium', timeStyle: 'medium' });
    for (const at of [
      AT,
      Date.UTC(2026, 6, 1),
      Date.UTC(2026, 2, 8, 7),
      Date.UTC(2026, 10, 1, 6),
    ]) {
      expect(timeText(at, 'datetime')).toBe(viewer.format(at));
    }

    expect(timeText(AT, 'clock', { zone: 'Asia/Tokyo' })).toBe('11:03 PM');
    expect(timeText(AT, 'clock', { zone: 'Not/AZone' })).toBe(timeText(AT, 'clock'));
  });

  it('is written as the document says the system writes it, else by the region of the engine', () => {
    const says = (lang: string) => {
      vi.stubGlobal('document', { documentElement: { lang } });
      return timeText(AT, 'moment', { zone: 'UTC' });
    };
    expect(says('en-DE-u-hc-h23')).toMatch(/^16\D+Nov 2026\D+14:03$/);
    expect(says('en-US-u-hc-h23')).toBe('Nov 16, 2026, 14:03');
    vi.stubGlobal('navigator', { language: 'de-DE' });
    expect(says('en')).toMatch(/^16\D+Nov 2026\D+14:03$/);
    vi.stubGlobal('navigator', { language: 'en-US' });
    expect(says('')).toBe('Nov 16, 2026, 2:03 PM');
  });

  it('follows the system when its zone changes while the window is open', () => {
    const before = timeText(AT, 'clock');
    const offset = vi.spyOn(Date.prototype, 'getTimezoneOffset');
    offset.mockReturnValue(new Date(AT).getTimezoneOffset() + 60);
    expect(timeText(AT, 'clock')).not.toBe(before);
    offset.mockReturnValue(0);
    expect(timeText(AT, 'clock')).toBe('2:03 PM');
    offset.mockRestore();
  });

  it('says a near time by its clock today, by its weekday within a week, by its day before that, and by its year where that is another', () => {
    const local = (year: number, month: number, day: number, hour = 9) =>
      new Date(year, month - 1, day, hour, 5).getTime();
    const now = local(2026, 11, 16, 20);
    const near = (at: number) => timeText(at, 'near', { now });
    expect(near(local(2026, 11, 16, 0))).toBe('12:05 AM');
    expect(near(local(2026, 11, 15, 23))).toMatch(/^Sun,? 11:05 PM$/);
    expect(near(local(2026, 11, 10))).toMatch(/^Tue,? 9:05 AM$/);
    expect(near(local(2026, 11, 9))).toBe('Nov 9, 9:05 AM');
    expect(near(local(2025, 12, 31))).toBe('Dec 31, 2025, 9:05 AM');
    expect(near(local(2026, 11, 18))).toMatch(/^Wed,? 9:05 AM$/);
  });

  it('says a time of a list in numbers, to the second, in the order of the region', () => {
    const at = new Date(2026, 11, 28, 13, 52, 9).getTime();
    expect(timeText(at, 'listed')).toBe('12/28/26, 1:52:09 PM');
    vi.stubGlobal('document', { documentElement: { lang: 'en-DE-u-hc-h23' } });
    expect(timeText(at, 'listed')).toMatch(/^28[./]12[./]26, 13:52:09$/);
    vi.unstubAllGlobals();
  });

  it('is empty for what is no time', () => {
    for (const at of [Number.NaN, Infinity, 8.64e15 + 1]) {
      expect(timeText(at)).toBe('');
    }
  });

  it("is what an age's tip says the time with", () => {
    expect(ageTip(new Date(AT), AT + 2 * 86_400_000)).toBe(`${timeText(AT)} · 2 days ago`);
  });
});
