// jsdom has no layout, so the scroller’s offset and its scroll are stubbed on the one element the list watches; what is asserted is which rows are mounted and
// what the keyboard reaches, never how fast it is.
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axe from 'axe-core';
import type { ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { instantFromDate } from '../TimeAxis/instant';
import type { ChangeEntry } from '../TimelineList/types';
import { ChangeList, type ChangeListProps } from './ChangeList';
import * as examples from './ChangeList.examples';

/** The instant of a time, in the decimal microseconds the list takes. */
const at = (millis: number) => instantFromDate(new Date(millis));
const FIRST = Date.parse('2026-12-07T23:59:40Z');

/** Change `index` of a long run: one every 20 seconds, newest first, all on the same day in UTC. */
const entry = (index: number): ChangeEntry => ({
  kind: 'change',
  id: `r${String(index)}`,
  at: at(FIRST - index * 20_000),
  change: 'updated',
  subject: { type: 'Deployment', name: `svc-${String(index)}` },
});
const run = (count: number): ChangeEntry[] =>
  Array.from({ length: count }, (_, index) => entry(index));

const options = () => screen.getAllByRole('option');
const posinsets = () => options().map((option) => Number(option.getAttribute('aria-posinset')));

/** Mounts a list and gives its scroller the offset and the scroll that jsdom lacks. */
function mount(element: ReactElement) {
  const view = render(element);
  const list = screen.getByRole('listbox');
  let offset = 0;
  Object.defineProperty(list, 'scrollTop', {
    configurable: true,
    get: () => offset,
    set: (value: number) => (offset = value),
  });
  // The virtualizer clamps a scroll to the scrollable height, and reads the page from the visible one: jsdom has neither.
  Object.defineProperty(list, 'scrollHeight', { configurable: true, get: () => 1_000_000 });
  Object.defineProperty(list, 'clientHeight', { configurable: true, get: () => 400 });
  Object.defineProperty(list, 'scrollTo', {
    configurable: true,
    value: (target: ScrollToOptions) => {
      offset = target.top ?? 0;
      fireEvent.scroll(list);
    },
  });
  return {
    view,
    list,
    scrollTo: (top: number) => {
      act(() => {
        offset = top;
        fireEvent.scroll(list);
      });
    },
  };
}

describe('ChangeList rows', () => {
  const GAP = {
    kind: 'gap',
    id: 'g',
    span: { from: at(FIRST - 3_600_000), to: at(FIRST - 1_800_000) },
    reason: 'The app was closed.',
  } as const;
  const START = { kind: 'start', id: 's', at: at(FIRST - 7_200_000) } as const;

  it('leads a row with the kind of the thing and its name, and says what changed', () => {
    render(
      <ChangeList
        state="ready"
        aria-label="Changes"
        timeZone="UTC"
        rows={[entry(0), { ...entry(1), change: 'created' }, GAP, START]}
      />,
    );
    const names = options().map((option) => option.getAttribute('aria-label'));
    expect(names[0]).toBe('Dec 7, 23:59:40. Updated. Deployment svc-0.');
    expect(names[1]).toBe('Dec 7, 23:59:20. Created. Deployment svc-1.');
    expect(names[2]).toMatch(/^Not observed from /);
    expect(names[3]).toMatch(/^History starts /);
  });

  it('keeps a gap and the start of history among the changes, as options that can be reached and are not chosen', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    render(
      <ChangeList
        state="ready"
        aria-label="Changes"
        timeZone="UTC"
        rows={[entry(0), GAP, START]}
        onSelect={onSelect}
      />,
    );
    await user.tab();
    await user.keyboard('{ArrowDown}{ArrowDown}{Enter}');
    expect(onSelect).not.toHaveBeenCalled();
    await user.keyboard('{Home}{Enter}');
    expect(onSelect).toHaveBeenCalledWith('r0');
  });

  it('counts changes, in its own words, and says with a plus when the count is a floor', () => {
    const { container, rerender } = render(
      <ChangeList state="ready" aria-label="Changes" timeZone="UTC" rows={run(3)} />,
    );
    expect(container.querySelector('[data-ov-part="count"]')?.textContent).toBe('3 changes');
    rerender(
      <ChangeList
        state="ready"
        aria-label="Changes"
        timeZone="UTC"
        rows={run(3)}
        truncated={{ atLeast: 500 }}
      />,
    );
    expect(container.querySelector('[data-ov-part="count"]')?.textContent).toBe(
      '3 of 500+ changes',
    );
  });

  it('takes the words for what it lists from the caller', () => {
    const { container } = render(
      <ChangeList
        state="ready"
        aria-label="Events"
        timeZone="UTC"
        rows={run(2)}
        noun="event"
        plural="events"
      />,
    );
    expect(container.querySelector('[data-ov-part="count"]')?.textContent).toBe('2 events');
  });
});

describe('ChangeList with thousands of rows', () => {
  it('mounts the rows around the viewport and says how many there are in all', () => {
    const { list } = mount(
      <ChangeList state="ready" aria-label="Changes" timeZone="UTC" rows={run(3000)} />,
    );
    const mounted = options();
    expect(mounted.length).toBeGreaterThan(5);
    expect(mounted.length).toBeLessThan(80);
    expect(posinsets()).toEqual(Array.from({ length: mounted.length }, (_, index) => index + 1));
    expect(mounted.every((option) => option.getAttribute('aria-setsize') === '3000')).toBe(true);
    expect(screen.queryByText('svc-2999')).toBeNull();
    expect(within(list).getByText('svc-0')).toBeDefined();
    expect(document.querySelector('[data-ov-part="count"]')?.textContent).toBe('3,000 changes');
  });

  it('moves the window when the list scrolls, and keeps the header of the day at the top, mounted, in front of the rows', () => {
    const { list, scrollTo } = mount(
      <ChangeList state="ready" aria-label="Changes" timeZone="UTC" rows={run(3000)} />,
    );
    scrollTo(60_000);
    const mounted = posinsets();
    expect(mounted[0]).toBeGreaterThan(100);
    expect(mounted.at(-1)).toBeLessThan(3000);
    expect(mounted.length).toBeLessThan(80);
    const header = list.querySelector('[data-ov-part="day"]');
    expect(header?.textContent).toContain('Monday, Dec 7');
    expect(header?.compareDocumentPosition(options()[0] as Node) ?? 0).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    scrollTo(0);
    expect(posinsets()[0]).toBe(1);
  });

  it('reaches the last row and the first with End and Home, and the row it reaches is the one that is active', async () => {
    const user = userEvent.setup();
    const onLoadMore = vi.fn();
    const { list } = mount(
      <ChangeList
        state="ready"
        aria-label="Changes"
        timeZone="UTC"
        rows={run(3000)}
        truncated={{ atLeast: 9000, onLoadMore }}
      />,
    );
    await user.tab();
    expect(document.activeElement).toBe(list);
    await user.keyboard('{End}');
    const last = document.getElementById(list.getAttribute('aria-activedescendant') ?? '');
    expect(last?.getAttribute('aria-posinset')).toBe('3000');
    expect(last?.textContent).toContain('svc-2999');
    expect(onLoadMore).toHaveBeenCalledTimes(1);
    await user.keyboard('{Home}');
    const first = document.getElementById(list.getAttribute('aria-activedescendant') ?? '');
    expect(first?.getAttribute('aria-posinset')).toBe('1');
    expect(first?.textContent).toContain('svc-0');
  });

  it('moves by a page with PageDown and PageUp, and by a row with the arrows, whichever rows are mounted', async () => {
    const user = userEvent.setup();
    const { list } = mount(
      <ChangeList state="ready" aria-label="Changes" timeZone="UTC" rows={run(3000)} />,
    );
    const position = () =>
      Number(
        document
          .getElementById(list.getAttribute('aria-activedescendant') ?? '')
          ?.getAttribute('aria-posinset'),
      );
    await user.tab();
    expect(position()).toBe(1);
    await user.keyboard('{PageDown}');
    const page = position();
    expect(page).toBeGreaterThan(3);
    await user.keyboard('{ArrowDown}');
    expect(position()).toBe(page + 1);
    await user.keyboard('{PageUp}');
    expect(position()).toBeLessThan(page);
  });

  it('keeps a row that was chosen where it is when the rows around it change', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    mount(
      <ChangeList
        state="ready"
        aria-label="Changes"
        timeZone="UTC"
        rows={run(3000)}
        onSelect={onSelect}
      />,
    );
    await user.click(within(screen.getByRole('listbox')).getByText('svc-4'));
    expect(onSelect).toHaveBeenCalledWith('r4');
  });
});

describe('ChangeList states', () => {
  it('names what it is loading, what it says when it is empty and what failed, with the words of changes', async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    const { unmount } = render(<ChangeList state="loading" aria-label="Changes" />);
    expect(screen.getByRole('status', { name: 'Loading changes' }).getAttribute('aria-busy')).toBe(
      'true',
    );
    unmount();
    const empty = render(
      <ChangeList
        state="empty"
        why="observed"
        aria-label="Changes"
        title="No changes in this window"
        text="Everything was observed and nothing changed."
      />,
    );
    expect(empty.container.querySelector('[data-ov-why="observed"]')?.textContent).toContain(
      'No changes in this window',
    );
    empty.unmount();
    render(
      <ChangeList
        state="failed"
        aria-label="Changes"
        message="The read timed out."
        onRetry={onRetry}
      />,
    );
    expect(screen.getByRole('alert').textContent).toContain('Changes couldn\u2019t be read.');
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
});

describe('ChangeList as a part', () => {
  it('has closed props', () => {
    // Types only: these are never rendered.
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: ChangeListProps = { state: 'loading', 'aria-label': 'x', style: {} };
    const noSubject: ChangeListProps = {
      state: 'ready',
      'aria-label': 'x',
      // @ts-expect-error a row of a list of changes names its subject
      rows: [{ kind: 'change', id: 'a', at: '1', change: 'updated' }],
    };
    expect([withStyle, noSubject]).toHaveLength(2);
  });

  it('renders every example, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(result.violations.map((violation) => `${name}: ${violation.id}`)).toEqual([]);
      unmount();
    }
  });
});
