import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { dayOf, daysUntil } from './days';
import { DayStrip } from './DayStrip';

const HOUR = 3_600_000;
const at = (day: string) => Date.parse(`${day}T12:00:00Z`);

describe('days', () => {
  it('has a day of 23 hours and one of 25 at the clock changes', () => {
    const spring = daysUntil(at('2026-03-30'), 2, 'Europe/Berlin').starts;
    expect((spring[1]! - spring[0]!) / HOUR).toBe(23);
    const autumn = daysUntil(at('2026-10-26'), 2, 'Europe/Berlin').starts;
    expect((autumn[1]! - autumn[0]!) / HOUR).toBe(25);
  });

  it('places an instant by the calendar of the zone, not by 24 hour steps', () => {
    const days = daysUntil(at('2026-10-26'), 3, 'Europe/Berlin');
    // 23:30 in Berlin on the 25th, the day of 25 hours.
    expect(dayOf(days, Date.parse('2026-10-25T22:30:00Z'))).toBe(1);
    expect(dayOf(days, Date.parse('2026-10-25T23:00:00Z'))).toBe(2);
    expect(dayOf(days, at('2026-10-20'))).toBe(-1);
    expect(dayOf(days, Number.NaN)).toBe(-1);
  });
});

describe('DayStrip', () => {
  const draw = () =>
    render(
      <DayStrip
        label="Changes"
        end={at('2026-03-05')}
        days={5}
        timeZone="UTC"
        items={[
          { at: at('2026-03-02'), count: 0 },
          { at: at('2026-03-03'), count: 10, failed: 5 },
          { at: at('2026-03-04'), count: 2, mark: 'Release', waiting: true },
          { at: at('2026-03-05'), mark: 'Freeze' },
        ]}
      />,
    );

  it('keeps no data apart from zero', () => {
    const { container } = draw();
    expect(container.querySelector('[data-ov-part="zero"]')?.getAttribute('d')).toMatch(
      /^M9 4h8v12/,
    );
    // Mar 1 has no item, Mar 5 an item with no count.
    expect(
      container.querySelector('[data-ov-part="none"]')?.getAttribute('d')?.match(/h8/g),
    ).toHaveLength(2);
  });

  it('shades by the busiest day of the row and fills the failed share from the bottom', () => {
    const { container } = draw();
    expect(
      [...container.querySelectorAll('[data-ov-part="shade"]')].map((path) =>
        path.getAttribute('data-ov-step'),
      ),
    ).toEqual(['1', '5']);
    expect(container.querySelector('[data-ov-part="fail"]')?.getAttribute('d')).toBe(
      'M18 10h8v6h-8z',
    );
  });

  const week = (items: Parameters<typeof DayStrip>[0]['items']) =>
    render(
      <DayStrip label="Changes" end={at('2026-03-07')} days={7} timeZone="UTC" items={items} />,
    );

  it('says no data apart from zero in its name', () => {
    week([]);
    expect(screen.getByRole('img', { name: 'Changes, 7 days: no data' })).toBeTruthy();
    week([{ at: at('2026-03-07'), count: 0 }]);
    expect(
      screen.getByRole('img', { name: 'Changes, 7 days: 0 in all, 6 days with no data' }),
    ).toBeTruthy();
  });

  it('never loses a failure it knows of', () => {
    const { container } = week([{ at: at('2026-03-07'), failed: 3 }]);
    expect(screen.getByRole('img', { name: 'Changes, 7 days: no data, 3 failed' })).toBeTruthy();
    expect(container.querySelector('[data-ov-part="fail"]')).not.toBeNull();
  });

  it('adds up the items of one day', () => {
    week([
      { at: at('2026-03-07'), count: 2, failed: 1 },
      { at: at('2026-03-07'), count: 3 },
    ]);
    expect(
      screen.getByRole('img', { name: 'Changes, 7 days: 5 in all, 1 failed, 6 days with no data' }),
    ).toBeTruthy();
  });

  it('starts a day at its first instant where midnight is skipped', () => {
    const havana = daysUntil(at('2026-03-09'), 3, 'America/Havana');
    expect(new Date(havana.starts[1]!).toISOString()).toBe('2026-03-08T05:00:00.000Z');
    expect(dayOf(havana, Date.parse('2026-03-08T04:30:00Z'))).toBe(0);
  });

  it('starts a day at the first of two midnights', () => {
    const amman = daysUntil(at('2011-10-29'), 3, 'Asia/Amman');
    expect(new Date(amman.starts[1]!).toISOString()).toBe('2011-10-27T21:00:00.000Z');
  });

  it('has no day to say or take when it has none', () => {
    const { container } = render(
      <DayStrip
        label="Changes"
        end={at('2026-03-07')}
        days={0}
        timeZone="UTC"
        items={[]}
        onSelect={() => undefined}
      />,
    );
    expect(screen.queryByRole('slider')).toBeNull();
    expect(container.innerHTML).not.toContain('NaN');
  });

  it('says a partial sum as partial in its name too', () => {
    week([
      { at: at('2026-03-07'), count: 2 },
      { at: at('2026-03-07'), failed: 1 },
    ]);
    expect(
      screen.getByRole('img', {
        name: 'Changes, 7 days: at least 2 in all, 1 failed, 6 days with no data',
      }),
    ).toBeTruthy();
  });

  it('with onSelect tells the day taken by keys', () => {
    const picked = vi.fn();
    render(
      <DayStrip
        label="Changes"
        end={at('2026-03-07')}
        days={7}
        timeZone="UTC"
        items={[]}
        onSelect={picked}
      />,
    );
    const strip = screen.getByRole('slider');
    fireEvent.keyDown(strip, { key: 'ArrowLeft' });
    fireEvent.keyDown(strip, { key: 'Enter' });
    expect(picked).toHaveBeenCalledWith(Date.parse('2026-03-06T00:00:00Z'));
  });

  it('says a day in words', () => {
    draw();
    const strip = screen.getByRole('img', {
      name: 'Changes, 5 days: 12 in all, 5 failed, 2 days with no data, 1 day waiting',
    });
    const tipAt = (clientX: number) => {
      fireEvent.pointerMove(strip, { clientX });
      return strip.querySelector('[data-ov-slot]:not([hidden])')?.getAttribute('data-ov-tip');
    };

    expect(tipAt(1)).toBe('Mar 1: no data');
    expect(tipAt(10)).toBe('Mar 2: 0');
    expect(tipAt(19)).toBe('Mar 3: 10, 5 failed');
    expect(tipAt(28)).toBe('Mar 4: 2, Release, waiting');
  });
});
