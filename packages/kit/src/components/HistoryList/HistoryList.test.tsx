import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import axe from 'axe-core';
import { useState, type ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { instantFromDate } from '../TimeAxis/instant';
import type { HistoryCompare, HistoryRow } from '../TimelineList/types';
import { HistoryList, type HistoryListProps } from './HistoryList';
import * as examples from './HistoryList.examples';

/** The instant of an ISO time, in the decimal microseconds the list takes. */
const at = (iso: string) => instantFromDate(new Date(iso));

type Version = Extract<HistoryRow, { kind: 'change' }>;
const version = (
  id: string,
  iso: string,
  extra: Partial<Pick<Version, 'change' | 'chips'>> = {},
): Version => ({
  kind: 'change',
  id,
  at: at(iso),
  change: 'updated',
  title: `Title ${id}`,
  ...extra,
});

const FOUND: Version = {
  kind: 'change',
  id: 'u1',
  change: 'updated',
  title: 'Restarted',
  between: { from: at('2026-12-04T22:40:00Z'), to: at('2026-12-05T08:50:00Z') },
};
const GAP: Extract<HistoryRow, { kind: 'gap' }> = {
  kind: 'gap',
  id: 'g1',
  span: { from: at('2026-12-04T22:40:00Z'), to: at('2026-12-05T08:50:00Z') },
  reason: 'The app was closed.',
};
const START: Extract<HistoryRow, { kind: 'start' }> = {
  kind: 'start',
  id: 's1',
  at: at('2026-12-04T11:40:05Z'),
  text: 'Older history was removed to keep 14 days.',
};

const ROWS: readonly HistoryRow[] = [
  version('c1', '2026-12-05T09:00:00Z', {
    chips: [{ text: 'Restarts 1 \u2192 2', tone: 'changed' }],
  }),
  FOUND,
  GAP,
  version('c2', '2026-12-04T14:18:02Z'),
  version('c3', '2026-12-04T14:15:40Z', { change: 'created' }),
  START,
];

type ReadyProps = Extract<HistoryListProps, { state: 'ready' }>;
const ready = (props: Partial<ReadyProps> = {}): ReactElement => (
  <HistoryList
    state="ready"
    aria-label="Versions of checkout-api"
    zone={props.zone}
    timeZone={props.timeZone ?? 'UTC'}
    rows={props.rows ?? ROWS}
    selectedId={props.selectedId}
    onSelect={props.onSelect}
    onGapActivate={props.onGapActivate}
    truncated={props.truncated}
    note={props.note}
    compare={props.compare}
    onCompareChange={props.onCompareChange}
  />
);
/** The option at `index`: a test that asks for one that is not there fails with its number. */
const option = (index: number): HTMLElement => {
  const found = screen.getAllByRole('option')[index];
  if (found === undefined) {
    throw new Error(`There is no option ${String(index)}.`);
  }

  return found;
};

const options = () => screen.getAllByRole('option');
const names = () => options().map((option) => option.getAttribute('aria-label'));
const activeName = (list: HTMLElement) =>
  document
    .getElementById(list.getAttribute('aria-activedescendant') ?? '')
    ?.getAttribute('aria-label');

describe('HistoryList rows', () => {
  it('is a listbox named by its label, with day headers that are not options and one option for every row, gaps and the start of history included', () => {
    const { container } = render(ready());
    expect(screen.getByRole('listbox', { name: 'Versions of checkout-api' })).toBeDefined();
    expect(options()).toHaveLength(ROWS.length);
    expect(
      [...container.querySelectorAll('[data-ov-part="day"]')].map((day) => day.textContent),
    ).toEqual(['Saturday, Dec 52 versions · 1 gap', 'Friday, Dec 42 versions']);
    // The headers are decorative: every row names its own date.
    expect(container.querySelector('[data-ov-part="day"]')?.getAttribute('aria-hidden')).toBe(
      'true',
    );
    expect(options().map((option) => option.getAttribute('aria-posinset'))).toEqual([
      '1',
      '2',
      '3',
      '4',
      '5',
      '6',
    ]);
    expect(options().every((option) => option.getAttribute('aria-setsize') === '6')).toBe(true);
  });

  it('says each number once: a list of one day carries its counts in the footer, the gaps as a mark with a number, and its header carries none; a list of two days carries them in the headers', () => {
    const oneDay: readonly HistoryRow[] = [
      version('c1', '2026-12-05T09:00:00Z'),
      version('c2', '2026-12-05T08:00:00Z'),
      {
        ...GAP,
        id: 'g2',
        span: { from: at('2026-12-05T05:00:00Z'), to: at('2026-12-05T06:00:00Z') },
      },
      {
        ...GAP,
        id: 'g3',
        span: { from: at('2026-12-05T03:00:00Z'), to: at('2026-12-05T04:00:00Z') },
      },
    ];
    const { container, unmount } = render(ready({ rows: oneDay }));
    expect(
      [...container.querySelectorAll('[data-ov-part="day"]')].map((day) => day.textContent),
    ).toEqual(['Saturday, Dec 5']);
    expect(container.querySelector('[data-ov-part="count"]')?.textContent).toBe('2 versions');
    const mark = container.querySelector('[data-ov-part="footer"] [data-ov-part="badge"]');
    expect(mark?.getAttribute('aria-label')).toBe('Gaps: 2');
    expect(mark?.querySelector('svg[data-ov-glyph="eye-off"]')).not.toBeNull();
    expect(mark?.previousElementSibling).toBe(container.querySelector('[data-ov-part="count"]'));
    unmount();

    const quiet = render(ready({ rows: [version('c1', '2026-12-05T09:00:00Z')] }));
    expect(
      quiet.container.querySelector('[data-ov-part="footer"] [data-ov-part="badge"]'),
    ).toBeNull();
    quiet.unmount();

    const two = render(ready());
    expect(
      two.container.querySelector('[data-ov-part="footer"] [data-ov-part="badge"]'),
    ).toBeNull();
    expect(two.container.querySelector('[data-ov-part="count"]')?.textContent).toBe('4 versions');
  });

  it('names a row in full: the words it draws, in the order it draws them, and the ones it keeps for its tip; and says first that the time of a row found after a gap is unknown', () => {
    render(ready());
    expect(names()).toEqual([
      'Dec 5, 09:00:00. Updated. Title c1. Restarts 1 to 2.',
      'Time unknown. Updated. Restarted. Found after a gap, between Dec 4, 22:40 and Dec 5, 08:50.',
      'Not observed from Dec 4, 22:40 to Dec 5, 08:50, 10 h 10 min. The app was closed. Changes in this time are unknown, not absent.',
      'Dec 4, 14:18:02. Updated. Title c2.',
      'Dec 4, 14:15:40. Created. Title c3.',
      'History starts Dec 4, 11:40:05. Older history was removed to keep 14 days. Nothing was recorded before this.',
    ]);
  });

  it('draws a gap as a hatched divider with how long it lasted and nothing else, and keeps what it means for its tip and its name: never folded, never a quiet time', () => {
    const { container } = render(ready());
    const gap = container.querySelector('[data-ov-part="gap"]');
    expect(gap?.querySelector('[data-ov-part="body"]')?.textContent).toBe('10 h 10 min');
    expect(gap?.querySelector('svg[data-ov-glyph="eye-off"]')).not.toBeNull();
    expect(gap?.textContent).not.toContain('unknown');
    expect(gap?.getAttribute('data-ov-tip')).toBe(
      'Not observed \u00b7 10 h 10 min \u00b7 Dec 4, 22:40 \u2013 Dec 5, 08:50',
    );
    expect(gap?.getAttribute('aria-label')).toContain(
      'Changes in this time are unknown, not absent.',
    );
    expect(gap?.hasAttribute('aria-selected')).toBe(false);
  });

  it('draws the start of the history as a tick with its time, and keeps why it begins there for its tip and its name', () => {
    const { container } = render(ready());
    const start = container.querySelector('[data-ov-part="start"]');
    expect(start?.querySelector('[data-ov-part="body"]')?.textContent).toBe('History starts');
    expect(start?.querySelector('[data-ov-part="time"]')?.textContent).toBe('11:40:05');
    expect(start?.querySelector('svg[data-ov-glyph="history"]')).not.toBeNull();
    expect(start?.getAttribute('data-ov-tip')).toBe('History starts Dec 4, 11:40:05');
    expect(start?.textContent).not.toContain('recorded');
  });

  it('draws a row found after a gap with a tilde and a dashed sign, keeps the span for the tip of its time and for its name, and draws a first-seen row with its own word', () => {
    const { container } = render(
      ready({ rows: [FOUND, version('f', '2026-12-04T10:00:00Z', { change: 'first-seen' })] }),
    );
    const found = container.querySelector('[data-ov-dated="false"]');
    const time = found?.querySelector('[data-ov-part="time"]');
    expect(time?.textContent).toBe('~');
    expect(time?.getAttribute('data-ov-tip')).toBe('Between Dec 4, 22:40 and Dec 5, 08:50');
    expect(found?.querySelector('[data-ov-part="statement"]')).toBeNull();
    expect(found?.getAttribute('aria-label')).toContain(
      'Found after a gap, between Dec 4, 22:40 and Dec 5, 08:50.',
    );
    expect(names()[1]).toContain('First seen.');
  });

  it('draws at most three chips, then a count, and never offers to open anything', () => {
    const many = version('m', '2026-12-05T09:00:00Z', {
      change: 'removed',
      chips: ['A', 'B', 'C', 'D', 'E'].map((text) => ({ text })),
    });
    const { container } = render(ready({ rows: [many] }));
    expect(
      [...container.querySelectorAll('[data-ov-part="chips"] > *')].map((chip) => chip.textContent),
    ).toEqual(['A', 'B', 'C', '+2']);
    expect(screen.queryByRole('button')).toBeNull();
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('draws the chips as the content of a version whose title the sign and the chips already say, and keeps the title as its name and its copy', () => {
    const chips = [{ text: 'Restarts 1 \u2192 2', tone: 'changed' as const }];
    const { container } = render(
      ready({ rows: [{ ...version('q', '2026-12-05T09:00:00Z', { chips }), showTitle: false }] }),
    );
    const row = container.querySelector('[data-ov-part="item"]');
    expect(row?.querySelector('[data-ov-part="headline"]')).toBeNull();
    expect(
      [...(row?.querySelectorAll('[data-ov-part="chips"] > *') ?? [])].map(
        (chip) => chip.textContent,
      ),
    ).toEqual(['Restarts 1 \u2192 2']);
    expect(row?.getAttribute('aria-label')).toContain('Title q.');
    expect(row?.querySelector('[data-ov-part="mark"]')?.getAttribute('data-ov-tip')).toBe(
      'Updated',
    );
  });

  it('keeps the title of a version that has no chips, whatever showTitle says: an event is its words', () => {
    const { container } = render(
      ready({
        rows: [
          { ...version('e', '2026-12-05T09:00:00Z', { change: 'removed' }), showTitle: false },
        ],
      }),
    );
    expect(container.querySelector('[data-ov-part="headline"]')?.textContent).toBe('Title e');
  });

  it('reads the day in the zone it is given', () => {
    const late = [version('late', '2026-12-05T02:30:00Z')];
    const { container, rerender } = render(ready({ rows: late }));
    expect(container.querySelector('[data-ov-part="day"] span')?.textContent).toBe(
      'Saturday, Dec 5',
    );
    rerender(ready({ rows: late, timeZone: 'America/Chicago' }));
    expect(container.querySelector('[data-ov-part="day"] span')?.textContent).toBe('Friday, Dec 4');
    expect(options()[0]?.getAttribute('aria-label')).toBe('Dec 4, 20:30:00. Updated. Title late.');
  });

  it('reads every time in UTC when the zone is utc, whatever zone local means', () => {
    const { container } = render(
      ready({
        rows: [version('late', '2026-12-05T02:30:00Z')],
        zone: 'utc',
        timeZone: 'America/Chicago',
      }),
    );
    expect(container.querySelector('[data-ov-part="day"] span')?.textContent).toBe(
      'Saturday, Dec 5',
    );
    expect(option(0).getAttribute('aria-label')).toBe('Dec 5, 02:30:00. Updated. Title late.');
  });

  it('counts what it shows, and how many exist at least with the plus of a lower bound, in the footer, and asks for more', async () => {
    const user = userEvent.setup();
    const onLoadMore = vi.fn();
    const onAdvice = vi.fn();
    const { container, rerender } = render(ready());
    expect(container.querySelector('[data-ov-part="count"]')?.textContent).toBe('4 versions');
    rerender(
      ready({
        truncated: {
          atLeast: 1204,
          onLoadMore,
          advice: { label: 'Narrow the window', onSelect: onAdvice },
        },
        note: 'Window: Dec 4',
      }),
    );
    const count = container.querySelector('[data-ov-part="count"]');
    expect(count?.textContent).toBe('4 of 1,204+ versions');
    expect(count?.getAttribute('role')).toBe('status');
    expect(container.querySelector('[data-ov-part="footer"]')?.textContent).toContain(
      'Window: Dec 4',
    );
    // The list does not know how many there are: its options say so.
    expect(options()[0]?.getAttribute('aria-setsize')).toBe('-1');
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await user.click(screen.getByRole('button', { name: 'Narrow the window' }));
    expect(onLoadMore).toHaveBeenCalledTimes(1);
    expect(onAdvice).toHaveBeenCalledTimes(1);
  });

  it('does not ask for more while more is on its way', async () => {
    const user = userEvent.setup();
    const onLoadMore = vi.fn();
    render(ready({ truncated: { atLeast: 40, onLoadMore, loadingMore: true } }));
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(onLoadMore).not.toHaveBeenCalled();
  });

  it('has a row for nothing at all and says so, and never claims the window was seen', () => {
    const { container } = render(ready({ rows: [] }));
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(container.querySelector('[data-ov-part="nothing"]')?.textContent).toBe(
      'Nothing to show',
    );
  });
});

describe('HistoryList states', () => {
  it('is a busy status while loading, with no list, and a footer that says it is reading', () => {
    const { container } = render(<HistoryList state="loading" aria-label="Versions" />);
    const status = screen.getByRole('status', { name: 'Loading versions' });
    expect(status.getAttribute('aria-busy')).toBe('true');
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(container.querySelector('[data-ov-part="count"]')?.textContent).toBe('Reading\u2026');
  });

  it('keeps the three empty lists apart: each has its own words, its own glyph and its own reason', () => {
    const reasons = {
      observed: 'circle-check',
      'not-observed': 'eye-off',
      'before-start': 'history',
    } as const;
    for (const [why, glyph] of Object.entries(reasons) as Array<[keyof typeof reasons, string]>) {
      const { container, unmount } = render(
        <HistoryList
          state="empty"
          why={why}
          aria-label="Versions"
          title={`Title ${why}`}
          text={`Text ${why}`}
          action={{ label: `Act ${why}`, onSelect: vi.fn() }}
        />,
      );
      expect(container.querySelector('[data-ov-part="empty"]')?.getAttribute('data-ov-why')).toBe(
        why,
      );
      expect(container.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe(glyph);
      expect(screen.getByText(`Title ${why}`)).toBeDefined();
      expect(screen.getByRole('button', { name: `Act ${why}` })).toBeDefined();
      unmount();
    }
  });

  it('draws an empty list as a glyph, a title and an action when the caller gives no sentence, with no caption', () => {
    const { container } = render(
      <HistoryList
        state="empty"
        why="not-observed"
        aria-label="Versions"
        title="Not observed"
        action={{ label: 'Go to start', onSelect: vi.fn() }}
      />,
    );
    const empty = container.querySelector('[data-ov-part="empty"]');
    expect(empty?.querySelector('[data-ov-part="hint"]')).toBeNull();
    expect(empty?.textContent).toBe('Not observedGo to start');
  });

  it('says a read failed in an alert, with its title and a way to try again, holds what went wrong behind Details, and draws no list', async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    render(
      <HistoryList
        state="failed"
        aria-label="Versions"
        message="The read took longer than 5 s."
        onRetry={onRetry}
      />,
    );
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toContain('Versions couldn\u2019t be read.');
    expect(alert.textContent).not.toContain('The read took longer than 5 s.');
    await user.click(within(alert).getByRole('button', { name: 'Details' }));
    expect(alert.textContent).toContain('The read took longer than 5 s.');
    expect(screen.queryByRole('listbox')).toBeNull();
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it('draws a failed list as its title and the way to try again when the caller gives no message', () => {
    render(<HistoryList state="failed" aria-label="Versions" onRetry={vi.fn()} />);
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toBe('Versions couldn\u2019t be read.Try again');
  });
});

describe('HistoryList selection and focus', () => {
  it('is one Tab stop that lands on the selected row, or on the first', async () => {
    const user = userEvent.setup();
    const { rerender } = render(ready());
    await user.tab();
    const list = screen.getByRole('listbox');
    expect(document.activeElement).toBe(list);
    expect(list.tabIndex).toBe(0);
    expect(activeName(list)).toBe(names()[0]);
    await user.tab();
    expect(document.activeElement).not.toBe(list);
    rerender(ready({ selectedId: 'c2', onSelect: vi.fn() }));
    await user.tab({ shift: true });
    expect(activeName(list)).toBe(names()[3]);
  });

  it('marks the selected row, and only a row that can be chosen has the state at all', () => {
    const { rerender } = render(ready({ selectedId: 'c2', onSelect: vi.fn() }));
    expect(options().map((option) => option.getAttribute('aria-selected'))).toEqual([
      'false',
      'false',
      null,
      'true',
      'false',
      null,
    ]);
    rerender(ready());
    expect(options().every((option) => !option.hasAttribute('aria-selected'))).toBe(true);
  });

  it('asks to choose a row with a click or with Enter, and a gap with Enter or a click asks to move the time to its start', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    const onGapActivate = vi.fn();
    render(ready({ onSelect, onGapActivate }));
    await user.click(option(3));
    expect(onSelect).toHaveBeenLastCalledWith('c2');
    await user.keyboard('{ArrowDown}{Enter}');
    expect(onSelect).toHaveBeenLastCalledWith('c3');
    await user.click(option(2));
    expect(onGapActivate).toHaveBeenLastCalledWith(GAP.span);
    expect(onSelect).toHaveBeenCalledTimes(2);
    // The start of the history is read and can be reached, but there is nothing to choose.
    await user.click(option(5));
    expect(onSelect).toHaveBeenCalledTimes(2);
  });

  it('moves over the day headers and into gap rows with the arrows, and never lands on a header', async () => {
    const user = userEvent.setup();
    render(ready({ onSelect: vi.fn() }));
    await user.tab();
    const list = screen.getByRole('listbox');
    const seen: Array<string | null | undefined> = [activeName(list)];
    for (let step = 0; step < 5; step += 1) {
      await user.keyboard('{ArrowDown}');
      seen.push(activeName(list));
    }

    // c1, u1, the gap, then past the header of Friday to c2, c3 and the start of history.
    expect(seen).toEqual(names());
    await user.keyboard('{ArrowDown}');
    expect(activeName(list)).toBe(names()[5]);
    await user.keyboard('{ArrowUp}{ArrowUp}{ArrowUp}');
    expect(activeName(list)).toBe(names()[2]);
    expect(list.querySelector('[data-ov-active]')?.getAttribute('role')).toBe('option');
  });

  it('goes to the first and the last row with Home and End, and End asks the caller for more rows when the list is paged', async () => {
    const user = userEvent.setup();
    const onLoadMore = vi.fn();
    render(ready({ onSelect: vi.fn(), truncated: { atLeast: 40, onLoadMore } }));
    await user.tab();
    const list = screen.getByRole('listbox');
    await user.keyboard('{End}');
    expect(activeName(list)).toBe(names()[5]);
    expect(onLoadMore).toHaveBeenCalledTimes(1);
    await user.keyboard('{Home}');
    expect(activeName(list)).toBe(names()[0]);
    expect(onLoadMore).toHaveBeenCalledTimes(1);
  });

  it('copies the row under the focus as one line of text', async () => {
    const user = userEvent.setup();
    render(ready({ onSelect: vi.fn() }));
    await user.tab();
    await user.keyboard('{ArrowDown}{ArrowDown}');
    const list = screen.getByRole('listbox');
    const setData = vi.fn();
    fireEvent.copy(list, { clipboardData: { setData } });
    expect(setData).toHaveBeenCalledWith(
      'text/plain',
      expect.stringMatching(
        /^Not observed \u00b7 10 h 10 min \u00b7 Dec 4, 22:40 to Dec 5, 08:50\. The app was closed\./,
      ),
    );
    fireEvent.copy(list, { clipboardData: { setData } });
    setData.mockClear();
    await user.keyboard('{ArrowUp}{ArrowUp}');
    fireEvent.copy(list, { clipboardData: { setData } });
    expect(setData).toHaveBeenCalledWith(
      'text/plain',
      'Dec 5, 09:00:00 UTC \u00b7 Updated \u00b7 Title c1 \u00b7 Restarts 1 \u2192 2',
    );
  });
});

describe('HistoryList comparison marks', () => {
  /** A list whose marks the caller keeps, as a screen does. */
  function Marked({
    onChange,
    initial = [undefined, undefined],
  }: {
    readonly onChange: (ends: HistoryCompare) => void;
    readonly initial?: HistoryCompare;
  }) {
    const [ends, setEnds] = useState<HistoryCompare>(initial);
    return (
      <HistoryList
        state="ready"
        aria-label="Versions"
        timeZone="UTC"
        rows={ROWS}
        compare={ends}
        onCompareChange={(next) => {
          onChange(next);
          setEnds(next);
        }}
      />
    );
  }

  const badges = () =>
    [...document.querySelectorAll('[data-ov-ab]')].map((badge) => [
      badge.textContent,
      badge.closest('[role="option"]')?.getAttribute('data-ov-option'),
    ]);

  it('marks A, then B, and a third mark moves A: Space on the row under the focus', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Marked onChange={onChange} />);
    await user.tab();
    expect(screen.getByRole('listbox').getAttribute('aria-multiselectable')).toBe('true');
    await user.keyboard('{ArrowDown} ');
    expect(onChange).toHaveBeenLastCalledWith(['u1', undefined]);
    await user.keyboard('{ArrowDown}{ArrowDown} ');
    expect(onChange).toHaveBeenLastCalledWith(['u1', 'c2']);
    expect(badges()).toEqual([
      ['A', '1'],
      ['B', '3'],
    ]);
    await user.keyboard('{ArrowDown} ');
    expect(onChange).toHaveBeenLastCalledWith(['c3', 'c2']);
    expect(badges()).toEqual([
      ['B', '3'],
      ['A', '4'],
    ]);
  });

  it('names the mark in the row\u2019s name and marks both ends as selected', async () => {
    const user = userEvent.setup();
    render(<Marked onChange={vi.fn()} initial={['c1', 'c2']} />);
    expect(options()[0]?.getAttribute('aria-label')).toContain('Compared as A.');
    expect(options()[3]?.getAttribute('aria-label')).toContain('Compared as B.');
    expect(options().map((option) => option.getAttribute('aria-selected'))).toEqual([
      'true',
      'false',
      null,
      'true',
      'false',
      null,
    ]);
    await user.tab();
  });

  it('takes a mark off a row that is marked again, and Escape clears both ends', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Marked onChange={onChange} initial={['c1', 'c2']} />);
    await user.tab();
    await user.keyboard(' ');
    expect(onChange).toHaveBeenLastCalledWith([undefined, 'c2']);
    await user.keyboard('{Escape}');
    expect(onChange).toHaveBeenLastCalledWith([undefined, undefined]);
    expect(badges()).toEqual([]);
  });

  it('leaves Escape to the region around the list when there is nothing to clear', async () => {
    const user = userEvent.setup();
    const seen = vi.fn();
    render(
      <div
        onKeyDown={(event) => {
          seen(event.key, event.defaultPrevented);
        }}
      >
        <Marked onChange={vi.fn()} />
      </div>,
    );
    await user.tab();
    await user.keyboard('{Escape}');
    expect(seen).toHaveBeenLastCalledWith('Escape', false);
  });

  it('marks with Command-click or Control-click, and a plain click only chooses', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<Marked onChange={onChange} />);
    await user.keyboard('{Meta>}');
    await user.click(option(0));
    await user.keyboard('{/Meta}');
    expect(onChange).toHaveBeenLastCalledWith(['c1', undefined]);
    await user.keyboard('{Control>}');
    await user.click(option(3));
    await user.keyboard('{/Control}');
    expect(onChange).toHaveBeenLastCalledWith(['c1', 'c2']);
  });

  it('keeps no marks of its own: a caller that ignores the request changes nothing', async () => {
    const user = userEvent.setup();
    const onCompareChange = vi.fn();
    render(ready({ compare: [undefined, undefined], onCompareChange }));
    await user.tab();
    await user.keyboard(' ');
    await user.keyboard('{ArrowDown} ');
    expect(onCompareChange).toHaveBeenCalledTimes(2);
    expect(document.querySelectorAll('[data-ov-ab]')).toHaveLength(0);
  });

  it('only draws the marks it is given when it cannot compare, and Space does not mark', async () => {
    const user = userEvent.setup();
    const onSelect = vi.fn();
    render(ready({ compare: ['c1', 'c2'], onSelect }));
    expect(document.querySelectorAll('[data-ov-ab]')).toHaveLength(2);
    expect(screen.getByRole('listbox').hasAttribute('aria-multiselectable')).toBe(false);
    await user.tab();
    await user.keyboard(' ');
    expect(onSelect).toHaveBeenCalledWith('c1');
  });
});

describe('HistoryList as a part', () => {
  it('has closed props: a label, a state, no className, no style', () => {
    // Types only: these are never rendered.
    // @ts-expect-error className is not a prop of a kit part
    const withClass: HistoryListProps = { state: 'loading', 'aria-label': 'x', className: 'x' };
    // @ts-expect-error a failed list has a retry
    const noRetry: HistoryListProps = { state: 'failed', 'aria-label': 'x', message: 'x' };
    const noWhy: HistoryListProps = {
      state: 'empty',
      'aria-label': 'x',
      title: 'x',
      text: 'x',
      // @ts-expect-error an empty list says why, from the three
      why: 'unknown',
    };
    expect([withClass, noRetry, noWhy]).toHaveLength(3);
  });

  it('passes data attributes through to its root', () => {
    const { container } = render(
      <HistoryList state="ready" aria-label="Versions" rows={ROWS} data-testid="history" />,
    );
    expect(container.firstElementChild?.getAttribute('data-testid')).toBe('history');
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
