import { describe, expect, it } from 'vitest';
import { parseStatus } from './types';
import { checkedLine, publishedDay } from './words';

// 23:30 UTC is already the next day in Auckland and still the same one in New York.
const status = parseStatus({
  lastCheckedAt: '2026-12-20T23:30:00Z',
  publishedAt: '2026-12-20T23:30:00Z',
});

describe('the dates of an update', () => {
  it.each([
    ['Pacific/Auckland', 'Dec 21, 2026', 'Last checked Dec 21, 2026, 12:30 PM'],
    ['America/New_York', 'Dec 20, 2026', 'Last checked Dec 20, 2026, 6:30 PM'],
  ])('are of one zone, the computer’s (%s)', (timeZone, day, checked) => {
    expect(publishedDay(status, timeZone)).toBe(day);
    expect(checkedLine(status, timeZone).replaceAll('\u202F', ' ')).toBe(checked);
  });
});
