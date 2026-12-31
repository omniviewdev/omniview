import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { PENDING_DELAY_MS, PENDING_FADE_MS, STALE_GRACE_MS } from '@omniviewdev/kit';
import userEvent from '@testing-library/user-event';
import { Activity } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ListPageDefinition, ListSource } from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage } from './ListPage';
import { ConnectedContext, SignInContext } from './signIn';
import { StandingContext } from './standing';
import { FELT_MS, REFRESH_LIMIT_MS } from './useRefreshFeedback';
import { SEARCH_DELAY_MS } from './useSearchDraft';

// The real `setTimeout`, taken at import, before any test installs a fake clock: a test that has to let REAL time go by (a slow machine) sleeps with it.
const realSetTimeout = globalThis.setTimeout;

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

// The page is plugin-agnostic, so the tests are too: invented items.
type Item = { readonly key: string; readonly name: string; readonly state: string };

const item = (key: string, name: string, state: string): Item => ({ key, name, state });

const ITEMS: readonly Item[] = [
  item('a', 'alpha-one', 'Running'),
  item('b', 'alpha-two', 'Failed'),
  item('c', 'beta-one', 'Running'),
  item('d', 'beta-two', 'Done'),
  item('e', 'gamma', 'Running'),
];

const definition: ListPageDefinition<Item> = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: [
    { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => row.name },
    { id: 'state', header: 'State', fit: 'fixed', width: 120, cell: (row) => row.state },
  ],
  lines: 1,
  getRowKey: (row) => row.key,
  searchText: (row) => `${row.name}\n${row.state}`.toLowerCase(),
};

const source = (over: Partial<ListSource<Item>> = {}): ListSource<Item> => ({
  state: { kind: 'ready' },
  rows: ITEMS,
  complete: true,
  refreshing: false,
  refresh: async () => undefined,
  ...over,
});

const page = (over: Partial<ListSource<Item>> = {}, def: ListPageDefinition<Item> = definition) => (
  <ListPage definition={def} source={source(over)} />
);

const rowNames = () =>
  within(screen.getByRole('grid'))
    .getAllByRole('row')
    .slice(1)
    .map((row) => within(row).getAllByRole('cell')[0]?.textContent);
const footer = (container: HTMLElement) =>
  container.querySelector('[data-ov-part="footer"]')?.textContent;

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('ListPage: the composition', () => {
  it('copies only a valid failure trace, keeps Retry and removes diagnostics on recovery', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const traceId = '0123456789abcdef0123456789abcdef';
    const retry = vi.fn();
    const failed = (id: string) =>
      page({ rows: [], state: { kind: 'failed', traceId: id, retry } });
    const { rerender } = render(failed(traceId));
    await user.click(screen.getByRole('button', { name: 'Copy trace ID' }));
    expect(await navigator.clipboard.readText()).toBe(traceId);
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(retry).toHaveBeenCalledOnce();
    for (const invalid of [traceId + 'private', '0'.repeat(32), traceId.toUpperCase()]) {
      rerender(failed(invalid));
      expect(screen.queryByRole('button', { name: 'Copy trace ID' })).toBeNull();
      expect(screen.queryByText(invalid)).toBeNull();
    }

    rerender(page({ state: { kind: 'failed', traceId, message: 'Reconnect to refresh.' } }));
    expect(screen.getByText('Reconnect to refresh.')).toBeVisible();
    rerender(page());
    expect(screen.queryByText(traceId)).toBeNull();
  });

  it('draws the heading, the Refresh command, the search, the table and the count, in one pane', () => {
    const { container } = render(page());
    expect(screen.getByRole('heading', { level: 1, name: 'Items' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Refresh Items' })).toBeInTheDocument();
    expect(screen.getByRole('group', { name: 'Search and filter Items' })).toBeInTheDocument();
    expect(screen.getByRole('searchbox', { name: 'Search Items' })).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Items' })).toBeInTheDocument();
    expect(rowNames()).toEqual(['alpha-one', 'alpha-two', 'beta-one', 'beta-two', 'gamma']);
    expect(footer(container)).toBe('5 Items');
  });

  it('says what of the list was refused, over the rows of the rest', () => {
    render(
      <StandingContext.Provider
        value={{ refused: [{ dimension: 'zone', values: ['north', 'east'], more: 2 }] }}
      >
        {page()}
      </StandingContext.Provider>,
    );
    expect(screen.getByText('You may not list Items in east, north and 2 more.')).toBeTruthy();
    expect(rowNames()).toHaveLength(ITEMS.length);
  });

  it('says "Updated" only when the source confirmed the rows for the refresh', async () => {
    vi.useFakeTimers();
    try {
      const drawn = (confirmedAt: number) => (
        <StandingContext.Provider value={{ refused: [], confirmedAt }}>
          {page()}
        </StandingContext.Provider>
      );
      const old = Date.now() - 60_000;
      const { rerender } = render(drawn(old));
      fireEvent.click(screen.getByRole('button', { name: 'Refresh Items' }));
      await act(async () => vi.advanceTimersByTimeAsync(FELT_MS));
      expect(screen.queryByText('Updated')).toBeNull();
      expect(screen.queryByText('Items refreshed')).toBeNull();
      expect(screen.queryByText('Refresh did not finish')).toBeNull();
      // The answer may come a moment after the call.
      rerender(drawn(Date.now()));
      expect(screen.getByText('Updated')).toBeTruthy();

      // Long after a press that brought nothing, somebody else's refresh is not its answer.
      cleanup();
      const later = render(drawn(old));
      fireEvent.click(screen.getByRole('button', { name: 'Refresh Items' }));
      await act(async () => vi.advanceTimersByTimeAsync(FELT_MS));
      await act(async () => vi.advanceTimersByTimeAsync(5000));
      later.rerender(drawn(Date.now()));
      expect(screen.queryByText('Updated')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it.each([
    ['ends well', {}, 'Updated'],
    ['fails', { state: { kind: 'failed', message: 'no' } }, null],
  ] as const)(
    'says "Updated" after the rows were read again, when that %s',
    async (_, end, said) => {
      vi.useFakeTimers();
      try {
        const { rerender } = render(page());
        fireEvent.click(screen.getByRole('button', { name: 'Refresh Items' }));
        rerender(page({ refreshing: true }));
        await act(async () => vi.advanceTimersByTimeAsync(FELT_MS));
        await act(async () => vi.advanceTimersByTimeAsync(3000));
        expect(screen.queryByText('Updated')).toBeNull();
        rerender(page(end));
        expect(screen.queryByText('Updated')?.textContent ?? null).toBe(said);
      } finally {
        vi.useRealTimers();
      }
    },
  );

  it('gives a refresh thirty seconds in all, also where the rows are read after the call, and goes on with it when its tab is shown again', async () => {
    vi.useFakeTimers();
    try {
      const call = Promise.withResolvers<void>();
      const shown = (mode: 'visible' | 'hidden') => (
        <Activity mode={mode}>
          {page({ refreshing: true, refresh: async () => call.promise })}
        </Activity>
      );
      const { rerender } = render(shown('visible'));
      // The button waits for a list that is read, so the press comes before.
      rerender(<Activity mode="visible">{page({ refresh: async () => call.promise })}</Activity>);
      fireEvent.click(screen.getByRole('button', { name: 'Refresh Items' }));
      rerender(shown('visible'));
      await act(async () => vi.advanceTimersByTimeAsync(20_000));
      await act(async () => {
        call.resolve();
        await vi.advanceTimersByTimeAsync(10);
      });
      expect(screen.getAllByText('Refreshing…').length).toBeGreaterThan(0);
      rerender(shown('hidden'));
      rerender(shown('visible'));
      expect(screen.getAllByText('Refreshing…').length).toBeGreaterThan(0);
      await act(async () => vi.advanceTimersByTimeAsync(10_000));
      expect(screen.getByText('Refresh did not finish')).toBeVisible();
    } finally {
      vi.useRealTimers();
    }
  });

  it('tells a page which row was opened, for a page that shows it beside the list, and draws nothing of its own for it', () => {
    const activated = vi.fn();
    render(<ListPage definition={definition} source={source()} onRowActivate={activated} />);
    fireEvent.doubleClick(within(screen.getByRole('grid')).getByText('beta-one'));
    expect(activated).toHaveBeenCalledTimes(1);
    expect(activated.mock.calls[0]).toEqual([ITEMS[2]]);
    expect(rowNames()).toEqual(['alpha-one', 'alpha-two', 'beta-one', 'beta-two', 'gamma']);
  });

  it('is a pure function of its definition and its source: another list is another page, with nothing of the first left', () => {
    const { rerender } = render(page());
    rerender(page({ rows: [item('z', 'zeta', 'Done')] }));
    expect(rowNames()).toEqual(['zeta']);
  });

  it('draws the commands the definition gives, before the Refresh command', () => {
    const onSelect = vi.fn();
    render(
      page(
        {},
        { ...definition, commands: { primary: { id: 'create', label: 'Create Item', onSelect } } },
      ),
    );
    const lane = screen.getByRole('group', { name: 'Items commands' });
    expect(
      within(lane)
        .getAllByRole('button')
        .map((button) => button.textContent),
    ).toEqual(['Create Item', '']);
    fireEvent.click(screen.getByRole('button', { name: 'Create Item' }));
    expect(onSelect).toHaveBeenCalledTimes(1);
  });
});

describe('ListPage: the search (applied 500 ms after the last key)', () => {
  it('resumes an unapplied search when a tab returns before the debounce fired', () => {
    const view = render(<Activity mode="visible">{page()}</Activity>);
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'beta' } });
    view.rerender(<Activity mode="hidden">{page()}</Activity>);
    view.rerender(<Activity mode="visible">{page()}</Activity>);
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    expect(rowNames()).toEqual(['beta-one', 'beta-two']);
  });

  it('shows what is typed at once and narrows the list and the footer when the delay is over', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const { container } = render(page());
    await user.type(screen.getByRole('searchbox', { name: 'Search Items' }), 'beta');
    expect(screen.getByRole('searchbox', { name: 'Search Items' })).toHaveValue('beta');
    expect(rowNames()).toHaveLength(5);
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    expect(rowNames()).toEqual(['beta-one', 'beta-two']);
    expect(footer(container)).toBe('2 of 5 Items');
  });

  // MNR-T13 (T-19): a search that re-filters the whole collection on every key costs that each time; a burst of keys inside the delay is one change.
  it('does no filtering work per keystroke: a burst of keys inside 500 ms is one change of the list', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime, delay: 20 });
    const searchText = vi.fn((row: Item) => `${row.name}\n${row.state}`.toLowerCase());
    render(page({}, { ...definition, searchText }));
    expect(searchText).not.toHaveBeenCalled();
    await user.type(screen.getByRole('searchbox', { name: 'Search Items' }), 'beta-one');
    expect(screen.getByRole('searchbox', { name: 'Search Items' })).toHaveValue('beta-one');
    expect(searchText).not.toHaveBeenCalled();
    expect(rowNames()).toHaveLength(5);
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    expect(searchText).toHaveBeenCalled();
    expect(rowNames()).toEqual(['beta-one']);
  });

  it('applies on Enter without waiting', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(page());
    await user.type(screen.getByRole('searchbox', { name: 'Search Items' }), 'gamma{Enter}');
    expect(rowNames()).toEqual(['gamma']);
  });

  it('applies a cleared field at once', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(page());
    await user.type(screen.getByRole('searchbox', { name: 'Search Items' }), 'gamma{Enter}');
    await user.clear(screen.getByRole('searchbox', { name: 'Search Items' }));
    expect(rowNames()).toHaveLength(5);
  });

  it('says "No Items match" and "0 of 5 Items" when nothing matches, and keeps the table\'s header', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const { container } = render(page());
    await user.type(screen.getByRole('searchbox', { name: 'Search Items' }), 'zzz{Enter}');
    expect(screen.getByText('No Items match')).toBeInTheDocument();
    expect(screen.getByRole('grid')).toBeInTheDocument();
    expect(footer(container)).toBe('0 of 5 Items');
  });
});

describe('ListPage: Clear filters (one, in the toolbar)', () => {
  it('is absent while nothing narrows the list', () => {
    render(page());
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
  });

  it('appears with a search, drops it, and hands the focus to the search', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(page());
    const field = screen.getByRole('searchbox', { name: 'Search Items' });
    await user.type(field, 'beta{Enter}');
    expect(rowNames()).toEqual(['beta-one', 'beta-two']);
    const clear = screen.getByRole('button', { name: 'Clear filters' });
    clear.focus();
    fireEvent.click(clear);
    expect(rowNames()).toHaveLength(5);
    expect(field).toHaveValue('');
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
    expect(field).toHaveFocus();
  });

  it('appears while the search is applied, not while it is only typed', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(page());
    await user.type(screen.getByRole('searchbox', { name: 'Search Items' }), 'be');
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument();
  });
});

describe('ListPage: the states of the body', () => {
  it('says it is loading, in a busy status, while the first rows are on their way, with a count of what is loaded', () => {
    const { container } = render(page({ rows: [], state: { kind: 'loading' }, complete: false }));
    expect(screen.getByRole('status', { name: 'Loading Items' })).toHaveAttribute(
      'aria-busy',
      'true',
    );
    expect(footer(container)).toBe('0 Items loaded');
  });

  it('draws the rows of a load that ends with the pending delay, or before it, at once', () => {
    vi.useFakeTimers();
    const { rerender } = render(page({ rows: [], state: { kind: 'loading' }, complete: false }));
    act(() => {
      vi.advanceTimersByTime(PENDING_DELAY_MS);
    });
    rerender(page());
    expect(screen.queryByRole('status', { name: 'Loading Items' })).toBeNull();
    expect(screen.getByText('alpha-one')).toBeInTheDocument();
  });

  it('keeps a skeleton that has begun to show for its fade, and then draws the rows; one that is there already goes as the rows come', () => {
    vi.useFakeTimers();
    const pass = (ms: number) => {
      act(() => {
        vi.advanceTimersByTime(ms);
      });
    };

    const { rerender } = render(page({ rows: [], state: { kind: 'loading' }, complete: false }));
    pass(PENDING_DELAY_MS + 20);
    rerender(page());
    expect(screen.getByRole('status', { name: 'Loading Items' })).toBeInTheDocument();
    expect(screen.queryByText('alpha-one')).toBeNull();
    pass(PENDING_FADE_MS - 21);
    expect(screen.queryByText('alpha-one')).toBeNull();
    pass(1);
    expect(screen.queryByRole('status', { name: 'Loading Items' })).toBeNull();
    expect(screen.getByText('alpha-one')).toBeInTheDocument();

    rerender(page({ rows: [], state: { kind: 'loading' }, complete: false }));
    pass(PENDING_DELAY_MS + PENDING_FADE_MS);
    rerender(page());
    expect(screen.getByText('alpha-one')).toBeInTheDocument();
  });

  it('says "No Items" for a whole set that is empty', () => {
    const { container } = render(page({ rows: [] }));
    expect(screen.getByText('No Items')).toBeInTheDocument();
    expect(footer(container)).toBe('0 Items');
  });

  it('is one alert, with the reason and the one Retry, and no footer, when a failure left no rows', () => {
    const retry = vi.fn();
    const { container } = render(
      page({
        rows: [],
        complete: false,
        state: { kind: 'failed', message: 'Nobody answered.', retry },
      }),
    );
    const alert = screen.getByRole('alert');
    expect(within(alert).getByText("Couldn't load Items")).toBeInTheDocument();
    expect(within(alert).getByText('Nobody answered.')).toBeInTheDocument();
    fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }));
    expect(retry).toHaveBeenCalledTimes(1);
    expect(footer(container)).toBeUndefined();
    // the way back stays where it was
    expect(screen.getByRole('searchbox', { name: 'Search Items' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Refresh Items' })).toBeInTheDocument();
  });

  it('offers the sign-in in the place of Retry where the login of its connection is refused', () => {
    const retry = vi.fn();
    const signIn = vi.fn();
    render(
      <SignInContext value={{ label: 'Sign in', onSelect: signIn }}>
        {page({
          rows: [],
          complete: false,
          state: { kind: 'failed', message: 'The connection needs you to sign in.', retry },
        })}
      </SignInContext>,
    );
    const alert = within(screen.getByRole('alert'));
    expect(alert.queryByRole('button', { name: 'Retry' })).toBeNull();
    fireEvent.click(alert.getByRole('button', { name: 'Sign in' }));
    expect(signIn).toHaveBeenCalledOnce();
    expect(retry).not.toHaveBeenCalled();
  });

  it('says of rows that are kept during a login only that it is not done', () => {
    const failed = {
      kind: 'failed' as const,
      message: 'The source is unavailable.',
      traceId: '1234567890abcdef1234567890abcdef',
    };
    const { rerender } = render(
      <SignInContext value={undefined}>{page({ state: failed })}</SignInContext>,
    );
    expect(screen.getByText('The source is unavailable.')).toBeInTheDocument();
    rerender(
      <SignInContext value={{ label: 'Start over', onSelect: vi.fn(), title: 'Logging in' }}>
        {page({ state: failed })}
      </SignInContext>,
    );
    expect(rowNames()).toHaveLength(5);
    expect(screen.getByText('Logging in')).toBeInTheDocument();
    expect(screen.queryByText('The source is unavailable.')).toBeNull();
  });

  // A source of an older plugin has no reading of its own.
  it.each(['reread', 'retry', 'refresh'] as const)(
    'reads once more what failed during a login, when the login is done and the connection is up: by %s',
    (by) => {
      const calls = { reread: vi.fn(), retry: vi.fn(), refresh: vi.fn(async () => undefined) };
      const { reread, retry, refresh } = calls;
      const shown = (title: string | undefined, over: Parameters<typeof page>[0], up = false) => (
        <ConnectedContext value={up}>
          <SignInContext
            value={
              title === undefined ? undefined : { label: 'Start over', onSelect: vi.fn(), title }
            }
          >
            {page({ rows: [], complete: false, refresh, ...over })}
          </SignInContext>
        </ConnectedContext>
      );
      const failed = {
        state: {
          kind: 'failed' as const,
          message: 'The operation could not be completed.',
          ...(by === 'refresh' ? {} : { retry }),
          ...(by === 'reread' ? { reread } : {}),
        },
      };
      const { rerender } = render(shown('Logging in', { state: { kind: 'loading' } }));
      rerender(shown('Logging in', failed));
      rerender(shown(undefined, failed));
      expect(calls[by]).not.toHaveBeenCalled();
      rerender(shown(undefined, failed, true));
      expect(calls[by]).toHaveBeenCalledOnce();
      rerender(shown(undefined, { state: { kind: 'loading' } }, true));
      rerender(shown(undefined, failed, true));
      expect(calls[by]).toHaveBeenCalledOnce();
      expect(reread.mock.calls.length + retry.mock.calls.length + refresh.mock.calls.length).toBe(
        1,
      );
    },
  );

  it('says that its connection logs in, in the place of rows that do not come', () => {
    const startOver = vi.fn();
    const shown = (over: Parameters<typeof page>[0]) => (
      <SignInContext value={{ label: 'Start over', onSelect: startOver, title: 'Logging in' }}>
        {page(over)}
      </SignInContext>
    );
    const { container, rerender } = render(
      shown({ rows: [], complete: false, state: { kind: 'loading' } }),
    );
    expect(screen.getByText('Logging in', { selector: 'b' })).toBeInTheDocument();
    expect(container.querySelectorAll('[data-ov-status-glyph]')).toHaveLength(1);
    expect(container.querySelector('[data-ov-glyph="search-x"]')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Start over' }));
    expect(startOver).toHaveBeenCalledOnce();
    rerender(shown({}));
    expect(rowNames()).toHaveLength(5);
    expect(screen.getByText('Logging in')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Start over' })).toBeNull();
  });

  it('offers the sign-in beside rows that are kept, where the login of their connection is refused since', () => {
    const signIn = vi.fn();
    const { container, rerender } = render(
      <SignInContext value={undefined}>{page()}</SignInContext>,
    );
    const names = rowNames();
    rerender(
      <SignInContext value={{ label: 'Sign in', onSelect: signIn }}>
        {page({
          state: {
            kind: 'failed',
            message: 'The connection needs you to sign in.',
            retry: vi.fn(),
          },
        })}
      </SignInContext>,
    );
    expect(rowNames()).toEqual(names);
    act(() => {
      vi.advanceTimersByTime(STALE_GRACE_MS);
    });
    expect(screen.getByRole('img', { name: /out of date/ })).toBeVisible();
    expect(footer(container)).toContain('Load failed');
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));
    expect(signIn).toHaveBeenCalledOnce();
  });

  it('keeps the rows when a failure came after them, says so beside them and marks them as old', () => {
    const { container, rerender } = render(page());
    const names = rowNames();
    rerender(page({ state: { kind: 'failed', message: 'Late.' } }));
    expect(rowNames()).toEqual(names);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(footer(container)).toContain('Load failed');
    act(() => {
      vi.advanceTimersByTime(STALE_GRACE_MS);
    });
    expect(
      screen.getByRole('img', {
        name: 'Items may be out of date. Showing the last results received. Refresh to update.',
      }),
    ).toBeVisible();

    rerender(page());
    expect(rowNames()).toEqual(names);
    expect(footer(container)).toBe('5 Items');
    expect(screen.queryByRole('img', { name: /out of date/ })).toBeNull();
  });

  it('counts what is loaded, not what there is, while the set is still arriving', () => {
    const { container } = render(page({ complete: false }));
    expect(footer(container)).toBe('5 Items loaded');
  });
});

describe("ListPage: the user's own Refresh is felt (in the header's slot, not in the footer)", () => {
  it('says "Refreshing…" in the slot at once, with the command unavailable and the reason as its description, then "Updated"', async () => {
    const { promise, resolve } = Promise.withResolvers<void>();
    const refresh = vi.fn(async () => promise);
    const { container } = render(page({ refresh }));
    const header = container.querySelector('header')!;
    expect(within(header).queryByRole('article')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Refresh Items' }));
    expect(refresh).toHaveBeenCalledTimes(1);
    const operation = within(header).getByRole('article', { name: 'Info: Refresh Items' });
    expect(within(operation).getByText('Refreshing…')).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Refresh Items', description: 'Refreshing' }),
    ).toHaveAttribute('aria-disabled', 'true');
    expect(footer(container)).toBe('5 Items');
    await act(async () => {
      resolve();
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    expect(
      within(header).getByRole('article', { name: 'Success: Refresh Items' }),
    ).toHaveTextContent('Updated');
    expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
      'aria-disabled',
    );
  });

  it('announces both ends of it, politely, through a live region that was in the page before the text', async () => {
    render(page());
    const live = screen.getAllByRole('status').find((status) => status.textContent === '')!;
    expect(live).toBeDefined();
    fireEvent.click(screen.getByRole('button', { name: 'Refresh Items' }));
    expect(live).toHaveTextContent('Refreshing Items');
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    expect(live).toHaveTextContent('Items refreshed');
  });

  it('keeps the command unavailable, with its reason, while a refresh nobody asked for runs, and says nothing in the slot', () => {
    const { container } = render(page({ refreshing: true }));
    expect(
      screen.getByRole('button', { name: 'Refresh Items', description: 'Refreshing' }),
    ).toHaveAttribute('aria-disabled', 'true');
    expect(within(container.querySelector('header')!).queryByRole('article')).toBeNull();
  });

  it('keeps the command unavailable while the first load runs, saying so', () => {
    render(page({ rows: [], state: { kind: 'loading' }, complete: false }));
    expect(
      screen.getByRole('button', { name: 'Refresh Items', description: 'Loading' }),
    ).toHaveAttribute('aria-disabled', 'true');
  });

  it('puts nothing about it in the footer', () => {
    const { container } = render(page({ refreshing: true }));
    expect(footer(container)).toBe('5 Items');
  });
});

describe('ListPage: a Refresh that does not finish (S3)', () => {
  // The source's `refresh` resolves when the read is over, and a plugin's may reject or never answer. The page is not left at "Refreshing…" with the command unavailable for as long as it is open: it says so in the slot, with a Retry.
  beforeEach(() => {
    // The thirty seconds are counted by the fake clock alone: with `shouldAdvanceTime` the real time a render takes is added to it, and the limit fires before 29.999 s have been advanced.
    vi.useFakeTimers();
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('says "Refresh did not finish" in the slot, with a Retry, when the read rejects, and the command is available again', async () => {
    const read = Promise.withResolvers<void>();
    const refresh = vi.fn(async () => read.promise);
    const { container } = render(page({ refresh }));
    const header = container.querySelector('header')!;
    fireEvent.click(screen.getByRole('button', { name: 'Refresh Items' }));
    expect(
      screen.getByRole('button', { name: 'Refresh Items', description: 'Refreshing' }),
    ).toHaveAttribute('aria-disabled', 'true');

    await act(async () => {
      read.reject(new Error('the read failed'));
      await vi.advanceTimersByTimeAsync(0);
    });

    const operation = within(header).getByRole('article', { name: 'Error: Refresh Items' });
    expect(operation).toHaveTextContent('Refresh did not finish');
    expect(within(operation).getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
      'aria-disabled',
    );
    expect(screen.getAllByRole('status').map((status) => status.textContent)).toContain(
      'Items did not refresh',
    );
    expect(console.error).toHaveBeenCalledWith(
      '[page] the refresh of Items was rejected',
      expect.any(Error),
    );
  });

  it('says it after thirty seconds when the read never settles, and Retry asks the read again', async () => {
    const refresh = vi.fn(async () => new Promise<void>(() => undefined));
    const { container } = render(page({ refresh }));
    const header = container.querySelector('header')!;
    fireEvent.click(screen.getByRole('button', { name: 'Refresh Items' }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS - 1);
    });
    expect(within(header).getByRole('article', { name: 'Info: Refresh Items' })).toHaveTextContent(
      'Refreshing…',
    );
    expect(
      screen.getByRole('button', { name: 'Refresh Items', description: 'Refreshing' }),
    ).toHaveAttribute('aria-disabled', 'true');

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });

    expect(within(header).getByRole('article', { name: 'Error: Refresh Items' })).toHaveTextContent(
      'Refresh did not finish',
    );
    expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
      'aria-disabled',
    );
    fireEvent.click(within(header).getByRole('button', { name: 'Retry' }));
    expect(refresh).toHaveBeenCalledTimes(2);
    expect(within(header).getByRole('article', { name: 'Info: Refresh Items' })).toHaveTextContent(
      'Refreshing…',
    );
  });

  it("is not moved by real time passing: the thirty seconds are the fake clock's, so a starved machine says it at the same tick", async () => {
    // The file's clock follows the real one (`shouldAdvanceTime`, which the user-event tests below rely on), and this test stands one millisecond from the limit: a CI machine that is starved for a few tens of
    // milliseconds between two awaits of the test moved the clock past it, and the page had already said "did not finish" when the test looked for "Refreshing…". Real time that goes by must not matter here.
    const refresh = vi.fn(async () => new Promise<void>(() => undefined));
    const { container } = render(page({ refresh }));
    const header = container.querySelector('header')!;
    fireEvent.click(screen.getByRole('button', { name: 'Refresh Items' }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS - 1);
    });
    await new Promise<void>((resolve) => {
      realSetTimeout(resolve, 100);
    });

    expect(within(header).getByRole('article', { name: 'Info: Refresh Items' })).toHaveTextContent(
      'Refreshing…',
    );
    expect(refresh).toHaveBeenCalledTimes(1);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });

    expect(within(header).getByRole('article', { name: 'Error: Refresh Items' })).toHaveTextContent(
      'Refresh did not finish',
    );
  });

  it('does not say it for a read that answers in time', async () => {
    const refresh = vi.fn(async () => undefined);
    const { container } = render(page({ refresh }));
    fireEvent.click(screen.getByRole('button', { name: 'Refresh Items' }));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });

    expect(
      within(container.querySelector('header')!).getByRole('article', {
        name: 'Success: Refresh Items',
      }),
    ).toHaveTextContent('Updated');
    expect(screen.queryByText('Refresh did not finish')).toBeNull();
  });
});

describe('ListPage: what it draws, counted', () => {
  it('is the same few elements however many rows it lists, and the slot is there at rest (nothing moves when it fills)', () => {
    const { container } = render(page());
    const header = container.querySelector<HTMLElement>('[data-ov-part="header"]')!;
    // under the page header: the row, the h1, the commands group, the Refresh button with its glyph (svg and path) and the slot
    expect(header.querySelector('header')?.querySelectorAll('*').length).toBe(7);
    // under the footer: the start group, the count's cluster and the count
    expect(container.querySelector('[data-ov-part="footer"]')?.querySelectorAll('*').length).toBe(
      3,
    );
    expect(container.querySelector('[data-ov-slot]')).not.toBeNull();
  });
});
