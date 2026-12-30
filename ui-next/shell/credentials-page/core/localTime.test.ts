import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { localOf } from './text';

describe('a time by the clock of the person', () => {
  const zone = process.env.TZ;
  beforeAll(() => {
    process.env.TZ = 'America/New_York';
  });
  afterAll(() => {
    process.env.TZ = zone;
  });

  it('says its offset only in the hour that the clock repeats', () => {
    expect(localOf(Date.parse('2026-10-31T05:30:00Z'))).toBe('Oct 31, 2026, 1:30 AM');
    expect(localOf(Date.parse('2026-11-01T05:30:00Z'))).toBe('Nov 1, 2026, 1:30 AM UTC-04:00');
    expect(localOf(Date.parse('2026-11-01T06:30:00Z'))).toBe('Nov 1, 2026, 1:30 AM UTC-05:00');
    expect(localOf(Date.parse('2026-11-01T07:30:00Z'))).toBe('Nov 1, 2026, 2:30 AM');
  });
});
