import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ListFilterDefinition, ListFilterSource } from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage } from './ListPage';
import type { ListSelectionOptions } from './selection';
import { SEARCH_DELAY_MS } from './useSearchDraft';

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: () => 1117,
});

/** `seen` stands for the reading a row came in: the host's row key holds it, so the same object has another key in each. */
type Item = { readonly name: string; readonly uid: string; readonly seen?: string };
const ALPHA: Item = { name: 'alpha', uid: '1' };
const BETA: Item = { name: 'beta', uid: '2' };
const GAMMA: Item = { name: 'gamma', uid: '3' };
const ITEMS = [ALPHA, BETA, GAMMA];
const DEFINITION: ListFilterDefinition<Item> = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  lines: 1,
  columns: [
    {
      id: 'name',
      header: 'Name',
      fit: 'id',
      text: (row) => row.name,
      cell: (row) => row.name,
      sortKey: (row) => row.name,
    },
  ],
  getRowKey: (row) => `${row.seen ?? ''}:${row.name}`,
  searchText: (row) => row.name,
  filters: {
    fields: [
      { id: 'name', label: 'Name', kind: 'string', suggest: 'observed', read: (row) => row.name },
    ],
  },
};

const chosen = vi.fn();
const selection = (owner = 'north'): ListSelectionOptions<Item> => ({
  owner,
  scope: owner,
  getSelectionKey: (row) => row.name,
  getRowIdentity: (row) => row.uid,
  actions: [
    {
      id: 'delete',
      label: 'Delete selected',
      onSelect: (batch) => {
        chosen(batch.rows);
      },
    },
  ],
});

type Read = {
  readonly rows?: readonly Item[];
  readonly contextKey?: string;
  readonly reading?: boolean;
  readonly owner?: string;
};
function page({ rows = ITEMS, contextKey = 'north', reading = false, owner }: Read = {}) {
  const source: ListFilterSource<Item> = {
    rows: reading ? [] : rows,
    refresh: async () => undefined,
    state: { kind: reading ? 'loading' : 'ready' },
    complete: !reading,
    refreshing: false,
    filtering: {
      contextKey: reading ? 'pending' : contextKey,
      access: reading ? 'unavailable' : 'readable',
      received: reading ? 'none' : 'snapshot',
      enumeration: reading ? 'unknown' : 'exhausted',
    },
  };
  return (
    <ListPage
      kind="filter-list"
      definition={DEFINITION}
      source={source}
      selection={selection(owner)}
    />
  );
}

const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const action = () => screen.getByRole('button', { name: 'Delete selected' });
const type = (text: string) => {
  fireEvent.change(screen.getByRole('searchbox', { name: 'Search Items' }), {
    target: { value: text },
  });
  act(() => {
    vi.advanceTimersByTime(SEARCH_DELAY_MS);
  });
};

/** What the footer says of the selection, beside its commands. */
const said = () => document.querySelector('[data-ov-part="status"]')?.textContent;
const later = () => {
  act(() => {
    vi.advanceTimersByTime(2000);
  });
};

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  chosen.mockReset();
  vi.useRealTimers();
});

describe('a selection lasts as long as its rows', () => {
  it('stays through a reading again, its count in the bar and its commands off meanwhile', () => {
    const { rerender } = render(page());
    fireEvent.click(box('alpha'));
    fireEvent.click(box('beta'));
    rerender(page({ reading: true }));
    later();
    expect(screen.getByText('2 selected')).toBeVisible();
    expect(action()).toHaveAttribute('aria-disabled', 'true');
    // The source answers under another key, as one that opened again does.
    rerender(page({ contextKey: 'north:2' }));
    later();
    expect(
      [box('alpha'), box('beta'), box('gamma')].map((one) => (one as HTMLInputElement).checked),
    ).toEqual([true, true, false]);
    fireEvent.click(action());
    expect(chosen).toHaveBeenCalledExactlyOnceWith([ALPHA, BETA]);
  });

  it('keeps a row that a search hides, and acts on nothing while it is out of sight', () => {
    render(page());
    fireEvent.click(box('alpha'));
    fireEvent.click(box('beta'));
    type('alp');
    expect(screen.getByText('2 selected')).toBeVisible();
    expect(action()).toHaveAttribute('aria-disabled', 'true');
    type('');
    expect(box('beta')).toBeChecked();
    fireEvent.click(action());
    expect(chosen).toHaveBeenCalledExactlyOnceWith([ALPHA, BETA]);
  });

  it('loses a row that is gone, and does not take another object of its name for it', () => {
    const { rerender } = render(page());
    fireEvent.click(box('alpha'));
    fireEvent.click(box('beta'));
    fireEvent.click(box('gamma'));
    rerender(page({ rows: [ALPHA, { name: 'gamma', uid: '30' }] }));
    later();
    expect(screen.getByText('1 selected')).toBeVisible();
    expect(box('gamma')).not.toBeChecked();
    fireEvent.click(action());
    expect(chosen).toHaveBeenCalledExactlyOnceWith([ALPHA]);
  });

  it('follows an object whose row key changes with the reading, and counts it once', () => {
    const { rerender } = render(page());
    fireEvent.click(box('alpha'));
    fireEvent.click(box('beta'));
    const again = [ALPHA, BETA, GAMMA].map((item) => ({ ...item, seen: 'blue' }));
    rerender(page({ rows: again }));
    later();
    expect(screen.getByText('2 selected')).toBeVisible();
    expect(
      [box('alpha'), box('beta'), box('gamma')].map((one) => (one as HTMLInputElement).checked),
    ).toEqual([true, true, false]);
    fireEvent.click(action());
    expect(chosen).toHaveBeenCalledExactlyOnceWith([again[0], again[1]]);
    rerender(page({ rows: [{ ...again[0], uid: '10' }, again[1], again[2]] }));
    later();
    expect(screen.getByText('1 selected')).toBeVisible();
    expect(box('alpha')).not.toBeChecked();
  });

  it('says how many are not shown, and shows them with one press', () => {
    render(page());
    fireEvent.click(box('alpha'));
    fireEvent.click(box('beta'));
    fireEvent.click(box('gamma'));
    type('alp');
    expect(said()).toBe('2 of 3 not shown');
    fireEvent.click(screen.getByRole('button', { name: 'Show' }));
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    expect(screen.getByRole('searchbox', { name: 'Search Items' })).toHaveValue('');
    expect(box('beta')).toBeChecked();
    expect(said()).toBeUndefined();
    // The command leaves with the sentence, and the list takes the focus: the next Escape is the list's.
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Items' }));
    fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(screen.queryByText('3 selected')).not.toBeInTheDocument();
  });

  it('ends on Escape, unless something else takes the key', () => {
    render(page());
    fireEvent.click(box('alpha'));
    const search = screen.getByRole('searchbox', { name: 'Search Items' });
    type('alp');
    fireEvent.keyDown(search, { key: 'Escape' });
    expect(screen.getByText('1 selected')).toBeVisible();
    fireEvent.keyDown(box('alpha'), { key: 'Escape' });
    expect(screen.queryByText('1 selected')).not.toBeInTheDocument();
    expect(box('alpha')).not.toBeChecked();
  });

  it('asks for the rows again only while it cannot tell which object was ticked', () => {
    let known = false;
    const bounded = (): ListSelectionOptions<Item> => ({
      ...selection(),
      // A row with no record yet stands for itself.
      getRowIdentity: known ? (row) => row.uid : (row) => row,
      capture: {
        action: 'delete',
        max: 50,
        reason: 'Select again.',
        required: (identity) => typeof identity !== 'string',
        witness: (row) => (known ? row.uid : undefined),
      },
    });
    const listed = () => (
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={{
          rows: ITEMS,
          refresh: async () => undefined,
          state: { kind: 'ready' },
          complete: true,
          refreshing: false,
          filtering: {
            contextKey: 'north',
            access: 'readable',
            received: 'snapshot',
            enumeration: 'exhausted',
          },
        }}
        selection={bounded()}
      />
    );
    const { rerender } = render(listed());
    fireEvent.click(box('alpha'));
    expect(said()).toBe('Select again.');
    known = true;
    rerender(listed());
    expect(said()).toBeUndefined();
    expect(action()).not.toHaveAttribute('aria-disabled');
  });

  it('ends with another connection', () => {
    const { rerender } = render(page());
    fireEvent.click(box('alpha'));
    rerender(page({ reading: true, owner: 'south' }));
    later();
    expect(screen.queryByText('1 selected')).not.toBeInTheDocument();
    rerender(page({ contextKey: 'south', owner: 'south' }));
    later();
    expect(box('alpha')).not.toBeChecked();
  });
});
