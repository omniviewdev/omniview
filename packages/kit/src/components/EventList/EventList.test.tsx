// jsdom has no layout, so the box of the scroller and its scroll are stubbed; what is asserted is which rows are mounted, how much is in them and what the keyboard reaches.
import { act, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axe from 'axe-core';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { EventList, type EventListEntry } from './EventList';

const FIRST = Date.parse('2026-12-07T23:59:40Z');
const event = (index: number, over: Partial<EventListEntry> = {}): EventListEntry => ({
  id: `e${String(index)}`, at: FIRST - index * 1000, severity: 'warning', reason: 'BackOff', message: `attempt ${String(index)} failed`, count: 3, subject: `worker-${String(index)}`, ...over,
});
const many = Array.from({ length: 30_000 }, (_, index) => event(index));

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function height(this: HTMLElement) {
    return this.dataset.ovPart === 'scroller' ? 438 : 0;
  });
});
afterEach(() => {
  vi.restoreAllMocks();
});

function mount(events: readonly EventListEntry[], onSelect?: (id: string) => void) {
  const view = render(<EventList aria-label="Events" timeZone="UTC" events={events} onSelect={onSelect} />);
  const list = screen.getByRole('listbox');
  let offset = 0;
  Object.defineProperty(list, 'scrollTop', { configurable: true, get: () => offset, set: (value: number) => {
    offset = value;
  } });
  Object.defineProperty(list, 'scrollHeight', { configurable: true, get: () => 2_000_000 });
  Object.defineProperty(list, 'clientHeight', { configurable: true, get: () => 438 });
  Object.defineProperty(list, 'scrollTo', {
    configurable: true,
    value: (target: ScrollToOptions) => {
      offset = target.top ?? 0;
      fireEvent.scroll(list);
    },
  });
  const scrollTo = (top: number) => {
    act(() => {
      offset = top;
      fireEvent.scroll(list);
    });
  };

  const rerender = (next: readonly EventListEntry[]) => {
    view.rerender(<EventList aria-label="Events" timeZone="UTC" events={next} onSelect={onSelect} />);
  };

  return { view, list, scrollTo, rerender };
}

const options = () => screen.getAllByRole('option');
const active = (list: HTMLElement) => document.getElementById(list.getAttribute('aria-activedescendant') ?? '')?.getAttribute('aria-posinset');

describe('EventList', () => {
  it('mounts at most 14 rows and 198 elements of 30,000 events at 438 px, wherever it is scrolled', () => {
    const { view, scrollTo } = mount(many);
    for (const top of [0, 10_007, 700_000]) {
      scrollTo(top);
      expect(options().length, `at ${String(top)}`).toBeGreaterThanOrEqual(10);
      expect(options().length, `at ${String(top)}`).toBeLessThanOrEqual(14);
      expect(view.container.querySelectorAll('*').length, `at ${String(top)}`).toBeLessThanOrEqual(198);
    }
  });

  it('says the time, the severity in a word, the reason, the message, how often and what of', () => {
    mount([event(0)]);

    expect(options()[0]?.textContent).toBe('23:59:40WarningBackOffworker-0×3attempt 0 failed');
    expect(options()[0]?.getAttribute('aria-label')).toBe('2026-12-07 23:59:40. Warning. BackOff. worker-0. 3 times. attempt 0 failed');
  });

  it('updates the one row of an id that has a newer version', () => {
    const events = [event(0), event(1), event(2)];
    const { rerender } = mount(events);
    const before = options();

    rerender([events[0]!, { ...events[1]!, count: 9, message: 'attempt 1 failed again' }, events[2]!]);

    expect(options()).toEqual(before);
    expect(options()[1]?.textContent).toContain('×9attempt 1 failed again');
  });

  it('shows markup in a message as the text it is', () => {
    const { view } = mount([event(0, { message: '<img src=x onerror=alert(1)>', reason: '<b>r</b>', subject: '<i>s</i>' })]);

    expect(view.container.querySelector('img, b i, i')).toBeNull();
    expect(options()[0]?.textContent).toContain('<img src=x onerror=alert(1)>');
  });

  it('reaches every row with the keyboard and chooses the one it is on', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    const { list } = mount(many, onSelect);
    await user.tab();
    expect(active(list)).toBe('1');
    await user.keyboard('{ArrowDown}{ArrowDown}');
    expect(active(list)).toBe('3');
    await user.keyboard('{End}');
    expect(active(list)).toBe('30000');
    await user.keyboard('{Enter}');
    expect(onSelect).toHaveBeenLastCalledWith('e29999');
    await user.keyboard('{PageUp}');
    expect(Number(active(list))).toBeLessThan(30_000);
    await user.keyboard('{Home}');
    expect(active(list)).toBe('1');
  });

  it('keeps the active event when newer ones come before it', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    const { rerender } = mount([event(1), event(2)], onSelect);
    await user.tab();
    await user.keyboard('{ArrowDown}');

    rerender([event(0), event(1), event(2)]);
    await user.keyboard('{Enter}');

    expect(onSelect).toHaveBeenCalledWith('e2');
  });

  it('has no accessibility violation, empty or not', async () => {
    const { view, rerender } = mount([event(0)]);
    expect((await axe.run(view.container, { rules: { region: { enabled: false } } })).violations).toEqual([]);
    rerender([]);
    expect(screen.getByText('No events.')).toBeDefined();
    expect((await axe.run(view.container, { rules: { region: { enabled: false } } })).violations).toEqual([]);
  });
});
