import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ListFilterDefinition, ListFilterSource } from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage } from './ListPage';
import type { ListSelectionOptions } from './selection';
import { SEARCH_DELAY_MS } from './useSearchDraft';

Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 1117 });

type Item = { readonly name: string; readonly uid: string };
const ALPHA: Item = { name: 'alpha', uid: '1' };
const BETA: Item = { name: 'beta', uid: '2' };
const GAMMA: Item = { name: 'gamma', uid: '3' };
const ITEMS = [ALPHA, BETA, GAMMA];
const DEFINITION: ListFilterDefinition<Item> = {
  title: 'Items', nouns: { one: 'Item', other: 'Items' }, lines: 1,
  columns: [{ id: 'name', header: 'Name', fit: 'id', text: row => row.name, cell: row => row.name, sortKey: row => row.name }],
  getRowKey: row => row.name, searchText: row => row.name,
  filters: { fields: [{ id: 'name', label: 'Name', kind: 'string', suggest: 'observed', read: row => row.name }] },
};

const chosen = vi.fn();
const selection = (owner = 'north'): ListSelectionOptions<Item> => ({
  owner, scope: owner, getRowIdentity: row => row.uid, actions: [{ id: 'delete', label: 'Delete selected', onSelect: batch => {
    chosen(batch.rows);
  } }],
});

type Read = { readonly rows?: readonly Item[]; readonly contextKey?: string; readonly reading?: boolean; readonly owner?: string };
function page({ rows = ITEMS, contextKey = 'north', reading = false, owner }: Read = {}) {
  const source: ListFilterSource<Item> = {
    rows: reading ? [] : rows, refresh: async () => undefined, state: { kind: reading ? 'loading' : 'ready' }, complete: !reading, refreshing: false,
    filtering: { contextKey: reading ? 'pending' : contextKey, access: reading ? 'unavailable' : 'readable', received: reading ? 'none' : 'snapshot', enumeration: reading ? 'unknown' : 'exhausted' },
  };
  return <ListPage kind="filter-list" definition={DEFINITION} source={source} selection={selection(owner)} />;
}

const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const action = () => screen.getByRole('button', { name: 'Delete selected' });
const type = (text: string) => {
  fireEvent.change(screen.getByRole('searchbox', { name: 'Search Items' }), { target: { value: text } });
  act(() => {
    vi.advanceTimersByTime(SEARCH_DELAY_MS);
  });
};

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
    expect([box('alpha'), box('beta'), box('gamma')].map(one => (one as HTMLInputElement).checked)).toEqual([true, true, false]);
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
