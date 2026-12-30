import { DayStrip, type DayItem } from '@omniviewdev/kit/cells';

const END = Date.parse('2026-03-31T12:00:00Z');
const DAY = 86_400_000;

const ITEMS: DayItem[] = Array.from({ length: 28 }, (_, index) => ({
  at: END - (27 - index) * DAY,
  count: index % 9 === 4 ? 0 : (index * 7) % 13,
  failed: index % 6 === 5 ? 2 : undefined,
  mark: index === 11 ? 'Release' : undefined,
  waiting: index === 27 ? (true as const) : undefined,
}));

/** Thirty days of one row: shade by count, the failed share from the bottom, a mark above, today waiting, two days with no data. */
export const Month = () => (
  <DayStrip label="Changes" end={END} days={30} timeZone="UTC" items={ITEMS} />
);
