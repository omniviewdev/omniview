// jsdom has no layout, so the box of the scroller and its scroll are stubbed; what is asserted is which rows are mounted, how much is in them and what the keyboard reaches.
import { act, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axe from 'axe-core';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { timeText } from '../../signals/timeText';
import { EventList, type EventListEntry, type EventListProps } from './EventList';

const FIRST = Date.parse('2026-12-07T23:59:40Z');
const event = (index: number, over: Partial<EventListEntry> = {}): EventListEntry => ({
  id: `e${String(index)}`,
  at: FIRST - index * 1000,
  severity: 'warning',
  reason: 'BackOff',
  message: `attempt ${String(index)} failed`,
  count: 3,
  subject: `worker-${String(index)}`,
  ...over,
});
const many = Array.from({ length: 30_000 }, (_, index) => event(index));

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function height(
    this: HTMLElement,
  ) {
    return this.dataset.ovPart === 'scroller' ? 438 : 0;
  });
});
afterEach(() => {
  vi.restoreAllMocks();
});

function mount(
  events: readonly EventListEntry[],
  onSelect?: (id: string) => void,
  over: Partial<EventListProps> = {},
) {
  const view = render(
    <EventList aria-label="Events" timeZone="UTC" events={events} onSelect={onSelect} {...over} />,
  );
  const list = screen.getByRole('listbox');
  let offset = 0;
  Object.defineProperty(list, 'scrollTop', {
    configurable: true,
    get: () => offset,
    set: (value: number) => {
      offset = value;
    },
  });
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
    view.rerender(
      <EventList aria-label="Events" timeZone="UTC" events={next} onSelect={onSelect} {...over} />,
    );
  };

  return { view, list, scrollTo, rerender };
}

const options = () => screen.getAllByRole('option');
const active = (list: HTMLElement) =>
  document
    .getElementById(list.getAttribute('aria-activedescendant') ?? '')
    ?.getAttribute('aria-posinset');

describe('EventList', () => {
  it('mounts at most 14 rows and 198 elements of 30,000 events at 438 px, wherever it is scrolled', () => {
    const { view, scrollTo } = mount(many);
    for (const top of [0, 10_007, 700_000]) {
      scrollTo(top);
      expect(options().length, `at ${String(top)}`).toBeGreaterThanOrEqual(10);
      expect(options().length, `at ${String(top)}`).toBeLessThanOrEqual(14);
      expect(view.container.querySelectorAll('*').length, `at ${String(top)}`).toBeLessThanOrEqual(
        198,
      );
    }
  });

  it('says the time, the severity in a word, the reason, the message, how often and what of', () => {
    mount([event(0)]);

    expect(options()[0]?.textContent).toBe('11:59:40 PMWarningBackOffworker-0×3attempt 0 failed');
    expect(options()[0]?.getAttribute('aria-label')).toBe(
      'Dec 7, 2026, 11:59:40 PM. Warning. BackOff. worker-0. 3 times. attempt 0 failed',
    );
  });

  it('has no second line for an event without a message', () => {
    mount([event(0, { message: '' }), event(1)]);

    expect(options().map((row) => row.querySelectorAll('[data-ov-selectable]').length)).toEqual([
      0, 1,
    ]);
    expect(options()[0]?.getAttribute('aria-label')).toBe(
      'Dec 7, 2026, 11:59:40 PM. Warning. BackOff. worker-0. 3 times',
    );
  });

  it('updates the one row of an id that has a newer version', () => {
    const events = [event(0), event(1), event(2)];
    const { rerender } = mount(events);
    const before = options();

    rerender([
      events[0]!,
      { ...events[1]!, count: 9, message: 'attempt 1 failed again' },
      events[2]!,
    ]);

    expect(options()).toEqual(before);
    expect(options()[1]?.textContent).toContain('×9attempt 1 failed again');
  });

  it('shows markup in a message as the text it is', () => {
    const { view } = mount([
      event(0, {
        message: '<img src=x onerror=alert(1)>',
        reason: '<b>r</b>',
        subject: '<i>s</i>',
      }),
    ]);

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

  const newer = (count: number) => Array.from({ length: count }, (_, index) => event(-1 - index));

  it('keeps the rows where a reader who has scrolled back has them when newer events come', () => {
    const events = many.slice(0, 100);
    const { list, scrollTo, rerender } = mount(events);
    scrollTo(445);

    rerender([...newer(3), ...events]);

    expect(list.scrollTop).toBe(445 + 3 * 44);
  });

  it('holds the place by a row that stayed where it was when the first in view happens again', () => {
    const events = many.slice(0, 100);
    const { list, scrollTo, rerender } = mount(events);
    scrollTo(440);

    rerender([{ ...events[10]!, at: FIRST + 1000 }, ...events.slice(0, 10), ...events.slice(11)]);

    expect(list.scrollTop).toBe(440);
  });

  it('keeps the place in a list that becomes shorter than where it was scrolled to', () => {
    const events = many.slice(0, 100);
    const { list, scrollTo, rerender } = mount(events);
    scrollTo(3000);

    list.scrollTop = 50 * 44 - 438; // the browser clamps before anything of the list runs
    rerender(events.slice(50));

    expect(list.scrollTop).toBe(3000 - 50 * 44);
  });

  it('chooses a row pressed after text of another was selected', () => {
    const onSelect = vi.fn();
    mount(many.slice(0, 5), onSelect);
    window.getSelection()?.selectAllChildren(options()[1]!.querySelector('[data-ov-selectable]')!);

    fireEvent.mouseDown(options()[2]!);
    fireEvent.click(options()[2]!);

    expect(onSelect).toHaveBeenCalledWith('e2');
  });

  it('shows the newer events to a reader at the top', () => {
    const events = many.slice(0, 100);
    const { list, rerender } = mount(events);

    rerender([...newer(3), ...events]);

    expect(list.scrollTop).toBe(0);
    expect(options()[0]?.textContent).toContain('attempt -1 failed');
  });

  it('keeps naming the active event however far newer ones move it', async () => {
    const user = userEvent.setup();
    const events = many.slice(0, 100);
    const { list, rerender } = mount(events);
    await user.tab();
    await user.keyboard('{ArrowDown}');

    rerender([...newer(30), ...events]);

    expect(active(list)).toBe('32');
  });

  it('makes the row where the active event was the active one when its event goes', async () => {
    const user = userEvent.setup();
    const { list, rerender } = mount(many.slice(0, 5));
    await user.tab();
    await user.keyboard('{ArrowDown}{ArrowDown}');

    rerender([event(0), event(1), event(3), event(4)]);

    expect(active(list)).toBe('3');
    expect(options()[2]?.textContent).toContain('attempt 3 failed');
  });

  it('says which event the caller has selected, whichever row is active, and lands there on Tab', async () => {
    const user = userEvent.setup();
    const { list } = mount(many.slice(0, 5), vi.fn(), { selectedId: 'e2' });
    await user.tab();
    expect(active(list)).toBe('3');
    await user.keyboard('{ArrowDown}');

    expect(options().map((row) => row.getAttribute('aria-selected'))).toEqual([
      'false',
      'false',
      'true',
      'false',
      'false',
    ]);
  });

  it('says nothing of selection where no row can be chosen', () => {
    mount([event(0)]);

    expect(options()[0]?.hasAttribute('aria-selected')).toBe(false);
  });

  it('chooses the pressed row, and the active one with Space', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    mount(many.slice(0, 5), onSelect);

    await user.click(options()[2]!);
    expect(onSelect).toHaveBeenLastCalledWith('e2');
    await user.keyboard('{ArrowDown}[Space]');
    expect(onSelect).toHaveBeenLastCalledWith('e3');
  });

  it('chooses nothing for a held key, a chord, or the press that ends a selection of text', () => {
    const onSelect = vi.fn();
    const { list } = mount(many.slice(0, 5), onSelect);

    fireEvent.keyDown(list, { key: 'Enter', repeat: true });
    fireEvent.keyDown(list, { key: ' ', repeat: true });
    fireEvent.keyDown(list, { key: 'Enter', ctrlKey: true });
    fireEvent.keyDown(list, { key: 'Enter', metaKey: true });
    const message = options()[1]!.querySelector('[data-ov-selectable]')!;
    window.getSelection()?.selectAllChildren(message);
    fireEvent.click(message);

    expect(onSelect).not.toHaveBeenCalled();
    window.getSelection()?.removeAllRanges();
  });

  it('cuts long text on a whole character, and marks cut text for its tip', () => {
    mount([event(0, { message: `${'a'.repeat(499)}😀 the rest` })]);

    const message = options()[0]!.querySelector('[data-ov-selectable]')!;
    expect(message.textContent).toBe(`${'a'.repeat(499)}…`);
    expect(message.hasAttribute('data-ov-clip')).toBe(true);
  });

  it('shows an event of a severity it does not know', () => {
    mount([event(0, { severity: 'panic' as EventListEntry['severity'] })]);

    expect(options()[0]?.textContent).toContain('UnknownBackOff');
  });

  it('says the time in the viewer’s own zone for local', () => {
    mount([event(0)], undefined, { timeZone: 'local' });

    expect(options()[0]?.textContent).toContain(timeText(event(0).at, 'time'));
  });

  it('says what the caller says of an empty list', () => {
    mount([], undefined, { emptyText: 'Nothing has happened.' });

    expect(screen.getByText('Nothing has happened.')).toBeDefined();
  });

  it('has no accessibility violation, empty or not', async () => {
    const { view, rerender } = mount([event(0)]);
    expect(
      (await axe.run(view.container, { rules: { region: { enabled: false } } })).violations,
    ).toEqual([]);
    rerender([]);
    expect(screen.getByText('No events.')).toBeDefined();
    expect(
      (await axe.run(view.container, { rules: { region: { enabled: false } } })).violations,
    ).toEqual([]);
  });
});
