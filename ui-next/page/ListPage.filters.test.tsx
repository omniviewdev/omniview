import { HoverCardHost, MenuHost, STALE_GRACE_MS, type MenuItem } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { LIMITS } from '../shell/core/tabs/types';
import { installPopover, teardown } from '../shell/notices/testing';
import type { ListFilterDefinition, ListFilterSource } from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage } from './ListPage';
import type { PageMemory } from './memory';
import { FELT_MS, REFRESH_LIMIT_MS } from './useRefreshFeedback';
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

type Item = {
  readonly name: string;
  readonly state: string;
  readonly node: string | null;
  readonly labels?: Readonly<Record<string, string>>;
  readonly annotations?: Readonly<Record<string, string>>;
};
const ITEMS: readonly Item[] = [
  { name: 'alpha/core', state: 'running', node: 'Worker-01' },
  { name: 'beta/core', state: 'pending', node: 'Worker-01' },
  { name: 'gamma/core', state: 'failed', node: 'worker-01' },
  { name: 'delta', state: 'failed', node: null },
  { name: 'epsilon/core', state: 'pending', node: 'worker-01' },
];
const readState = vi.fn((row: Item) => row.state);
const readNode = vi.fn((row: Item) => row.node);
const searchText = vi.fn((row: Item) => row.name);
const refresh = vi.fn(async () => undefined);
const DEFINITION: ListFilterDefinition<Item> = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  lines: 1,
  columns: [
    {
      id: 'name',
      header: 'Name',
      fit: 'flex',
      width: 160,
      text: (row) => row.name,
      cell: (row) => row.name,
      sortKey: (row) => row.name,
    },
  ],
  getRowKey: (row) => row.name,
  searchText,
  filters: {
    primary: 'state',
    fields: [
      {
        id: 'state',
        label: 'State',
        kind: 'choice',
        read: readState,
        options: [
          { value: 'running', label: 'Running' },
          { value: 'pending', label: 'Pending' },
          { value: 'failed', label: 'Failed' },
        ],
      },
      {
        id: 'node',
        label: 'Node',
        aliases: ['machine'],
        kind: 'string',
        suggest: 'observed',
        read: readNode,
      },
    ],
  },
};

const HIDDEN_KEY = 'example.com/private';
const LAST_APPLIED = 'example.org/last-applied-configuration';
const labelKeys = vi.fn((row: Item) =>
  row.labels === undefined ? null : { names: Object.keys(row.labels), complete: true },
);
const readLabel = vi.fn((row: Item, key: string) =>
  row.labels === undefined ? null : Object.hasOwn(row.labels, key) ? row.labels[key] : undefined,
);
const annotationKeys = vi.fn((row: Item) =>
  row.annotations === undefined ? null : { names: Object.keys(row.annotations), complete: true },
);
const readAnnotation = vi.fn((row: Item, key: string): true | undefined | null =>
  row.annotations === undefined ? null : Object.hasOwn(row.annotations, key) ? true : undefined,
);
const METADATA: ListFilterDefinition<Item> = {
  ...DEFINITION,
  filters: {
    ...DEFINITION.filters,
    fields: [
      ...DEFINITION.filters.fields,
      {
        id: 'labels',
        label: 'Labels',
        kind: 'keyed',
        keys: labelKeys,
        read: readLabel,
        keyMode: () => 'values',
      },
      {
        id: 'annotations',
        label: 'Annotations',
        kind: 'keyed',
        keys: annotationKeys,
        read: readAnnotation,
        keyMode: (key) => (key === HIDDEN_KEY ? 'hidden' : 'presence'),
      },
    ],
  },
};

function source(
  filtering: Partial<ListFilterSource<Item>['filtering']> = {},
  rows = ITEMS,
): ListFilterSource<Item> {
  return {
    rows,
    refresh,
    state: { kind: 'ready' },
    complete: true,
    refreshing: false,
    filtering: {
      contextKey: 'items/east',
      access: 'readable',
      received: 'snapshot',
      enumeration: 'exhausted',
      ...filtering,
    },
  };
}

const search = () => screen.getByRole('searchbox', { name: 'Search Items' });
const names = () =>
  within(screen.getByRole('table'))
    .getAllByRole('row')
    .slice(1)
    .map((row) => within(row).getAllByRole('cell')[0]?.textContent);
const toolbar = () => screen.getByRole('group', { name: 'Search and filter Items' });

function filterButton(root: HTMLElement, kind: 'field' | 'section', id: string): HTMLButtonElement {
  const button = root.querySelector<HTMLButtonElement>(`button[data-ov-filter-${kind}="${id}"]`);
  if (button === null) {
    throw new Error(`No filter ${kind} for ${id}`);
  }

  return button;
}

const facet = (id: string) => filterButton(toolbar(), 'field', id);
const preview = (field: string) => within(screen.getByRole('dialog', { name: `${field} details` }));
const exactText = (text: string) => text;
const EMPTY_OPERAND = '"" (empty string)';
const panelRoot = () => screen.getByRole('dialog', { name: 'Filter fields' });
const panel = () => within(panelRoot());
const values = (field: string) => within(panel().getByRole('group', { name: `${field} values` }));
const option = (field: string, name: string) => values(field).getByRole('checkbox', { name });
const keyEditor = (field: string, key: string) =>
  within(panel().getByRole('group', { name: `${field}: ${key}` }));
const toggleField = (id: string) => fireEvent.click(filterButton(panelRoot(), 'section', id));
const selectKey = (field: string, key: string) =>
  fireEvent.click(
    within(panel().getByRole('group', { name: `${field} keys` })).getByRole('button', {
      name: key,
    }),
  );
const settleHints = () => {
  act(() => {
    vi.advanceTimersByTime(20);
  });
};

function settlePreview() {
  act(() => {
    vi.advanceTimersByTime(500);
  });
}

const press = (name: string) => fireEvent.click(screen.getByRole('button', { name }));
const dismissPanel = () =>
  fireEvent.click(panel().getByRole('button', { name: 'Close filter fields' }));

function submitSearch(text: string) {
  const input = search();
  fireEvent.change(input, { target: { value: text } });
  fireEvent.keyDown(input, { key: 'Enter' });
}

function openField(id: string) {
  press('Add filter');
  toggleField(id);
  settleHints();
}

beforeAll(installPopover);
afterAll(teardown);

beforeEach(() => {
  vi.clearAllMocks();
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('structured list refresh', () => {
  const page = (publication: ListFilterSource<Item>) => (
    <ListPage kind="filter-list" definition={DEFINITION} source={publication} />
  );

  it('abandons the previous scope’s refresh and ignores its answer during the next scope’s refresh', async () => {
    const east = Promise.withResolvers<void>();
    const west = Promise.withResolvers<void>();
    const { rerender } = render(page({ ...source(), refresh: async () => east.promise }));
    press('Refresh Items');
    expect(screen.getByRole('article', { name: 'Info: Refresh Items' })).toHaveTextContent(
      'Refreshing…',
    );

    rerender(
      page({
        ...source({ contextKey: 'items/west' }, [{ name: 'zeta', state: 'running', node: null }]),
        refresh: async () => west.promise,
      }),
    );
    expect(names()).toEqual(['zeta']);
    expect(screen.queryByRole('article', { name: /Refresh Items/ })).toBeNull();
    press('Refresh Items');
    await act(async () => {
      east.resolve();
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    expect(screen.getByRole('article', { name: 'Info: Refresh Items' })).toHaveTextContent(
      'Refreshing…',
    );
    expect(screen.queryByText('Updated')).toBeNull();

    await act(async () => {
      west.resolve();
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByRole('article', { name: 'Success: Refresh Items' })).toHaveTextContent(
      'Updated',
    );
  });

  it('uses the offered source recovery when target resolution failed before a receipt', () => {
    const refreshItems = vi.fn(async () => undefined);
    const retry = vi.fn();
    render(
      page({
        ...source({
          contextKey: 'pending',
          access: 'unavailable',
          received: 'none',
          enumeration: 'unknown',
        }),
        refresh: refreshItems,
        state: {
          kind: 'failed',
          message: 'Could not resolve target.',
          retry,
          traceId: '0123456789abcdef0123456789abcdef',
        },
      }),
    );

    expect(screen.getByRole('alert')).toHaveTextContent('Could not resolve target.');
    expect(screen.getByRole('button', { name: 'Copy trace ID' })).toBeVisible();
    press('Refresh Items');
    expect(retry).toHaveBeenCalledOnce();
    expect(refreshItems).not.toHaveBeenCalled();
    expect(screen.queryByRole('article', { name: /Refresh Items/ })).toBeNull();
    expect(screen.queryByRole('table')).toBeNull();
  });

  describe('after the requested read does not finish', () => {
    beforeEach(() => {
      vi.spyOn(console, 'error').mockImplementation(() => undefined);
    });

    afterEach(() => {
      vi.restoreAllMocks();
    });

    it.each(['rejection', 'timeout'] as const)(
      'offers recovery after %s without bringing back unavailable rows',
      async (failure) => {
        const read = Promise.withResolvers<void>();
        const refreshItems = vi
          .fn(async (): Promise<void> => undefined)
          .mockImplementationOnce(async () => read.promise);
        const { rerender } = render(page({ ...source(), refresh: refreshItems }));
        press('Refresh Items');
        rerender(
          page({
            ...source({
              contextKey: 'pending',
              access: 'unavailable',
              received: 'none',
              enumeration: 'unknown',
            }),
            refresh: refreshItems,
            state: { kind: 'failed' },
          }),
        );
        expect(screen.queryByRole('table')).toBeNull();
        expect(screen.getByRole('article', { name: 'Info: Refresh Items' })).toHaveTextContent(
          'Refreshing…',
        );

        await act(async () => {
          if (failure === 'rejection') {
            read.reject(new Error('the read failed'));
          }

          await vi.advanceTimersByTimeAsync(failure === 'timeout' ? REFRESH_LIMIT_MS : 0);
        });
        const operation = screen.getByRole('article', { name: 'Error: Refresh Items' });
        expect(operation).toHaveTextContent('Refresh did not finish');
        expect(screen.getAllByRole('status').map((status) => status.textContent)).toContain(
          'Items did not refresh',
        );
        expect(screen.queryByText('alpha/core')).toBeNull();
        expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
          'aria-disabled',
        );
        fireEvent.click(within(operation).getByRole('button', { name: 'Retry' }));
        expect(refreshItems).toHaveBeenCalledTimes(2);
        expect(screen.getByRole('article', { name: 'Info: Refresh Items' })).toHaveTextContent(
          'Refreshing…',
        );
        expect(screen.queryByRole('table')).toBeNull();
      },
    );

    it('disables inline retry while the next scope has no receipt, and drops it on denial, where Refresh asks again', async () => {
      const read = Promise.withResolvers<void>();
      const { rerender } = render(page({ ...source(), refresh: async () => read.promise }));
      press('Refresh Items');
      await act(async () => {
        await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS);
      });
      expect(screen.getByRole('button', { name: 'Retry' })).not.toHaveAttribute('aria-disabled');

      const nextRefresh = vi.fn(async () => undefined);
      const pending = source({ contextKey: 'pending', received: 'none', enumeration: 'unknown' });
      rerender(page({ ...pending, refresh: nextRefresh }));
      const retry = screen.getByRole('button', { name: 'Retry', description: 'Loading' });
      expect(retry).toHaveAttribute('aria-disabled', 'true');
      expect(
        screen.getByRole('button', { name: 'Refresh Items', description: 'Loading' }),
      ).toHaveAttribute('aria-disabled', 'true');
      fireEvent.click(retry);
      expect(nextRefresh).not.toHaveBeenCalled();
      expect(screen.getAllByRole('row')).toHaveLength(1);

      const deniedRetry = vi.fn();
      rerender(
        page({
          ...pending,
          filtering: { ...pending.filtering, access: 'denied' },
          refresh: nextRefresh,
          state: { kind: 'failed', retry: deniedRetry },
        }),
      );
      expect(screen.getByRole('alert')).toHaveTextContent('Access to Items denied');
      expect(screen.queryByRole('article', { name: /Refresh Items/ })).toBeNull();
      expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
      expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
        'aria-disabled',
      );
      press('Refresh Items');
      expect(nextRefresh).toHaveBeenCalledOnce();
      expect(deniedRetry).not.toHaveBeenCalled();
    });
    it('asks a refused list again, as often as the person does, and shows what the answer gives', async () => {
      const refresh = vi.fn(async () => undefined);
      const refused = {
        ...source({ access: 'denied', received: 'none', enumeration: 'unknown' }, []),
        refresh,
      };
      const { rerender } = render(page(refused));
      const press500 = async () => {
        press('Refresh Items');
        expect(screen.getByRole('article', { name: /Refresh Items/ })).toBeInTheDocument();
        expect(screen.getByRole('button', { name: /^Refresh Items/ })).toHaveAttribute(
          'aria-disabled',
          'true',
        );
        await act(async () => {
          await vi.advanceTimersByTimeAsync(FELT_MS);
        });
        expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
          'aria-disabled',
        );
      };

      // Nothing asks by itself.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(10 * 60_000);
      });
      expect(refresh).not.toHaveBeenCalled();
      await press500();
      await press500();
      expect(refresh).toHaveBeenCalledTimes(2);
      expect(screen.getByRole('alert')).toHaveTextContent('Access to Items denied');

      rerender(page({ ...source(), refresh }));
      expect(screen.queryByRole('alert')).toBeNull();
      expect(names()).toContain('alpha/core');
    });
  });
});

describe('the filter list through the real toolbar and table', () => {
  it('keeps simultaneous State and Node open, ORs values, and ANDs with literal search', () => {
    render(<ListPage kind="filter-list" definition={DEFINITION} source={source()} />);
    expect(readState).not.toHaveBeenCalled();
    expect(readNode).not.toHaveBeenCalled();

    // Browsing field names is not a values query.
    press('Add filter');
    settleHints();
    expect(readState).not.toHaveBeenCalled();
    expect(readNode).not.toHaveBeenCalled();
    toggleField('state');
    settleHints();
    fireEvent.click(option('State', 'Running'));
    settleHints();
    fireEvent.click(option('State', 'Pending'));
    expect(names()).toEqual(['alpha/core', 'beta/core', 'epsilon/core']);
    toggleField('node');
    settleHints();
    fireEvent.click(option('Node', 'Worker-01'));
    expect(option('State', 'Running')).toBeChecked();
    expect(option('State', 'Pending')).toBeChecked();
    dismissPanel();
    expect(names()).toEqual(['alpha/core', 'beta/core']);

    // Uncommitted search leaves the matched array alone, and closed editors do not scan.
    readState.mockClear();
    readNode.mockClear();
    fireEvent.change(search(), { target: { value: 'BETA/CORE' } });
    expect(names()).toEqual(['alpha/core', 'beta/core']);
    expect(readState).not.toHaveBeenCalled();
    expect(readNode).not.toHaveBeenCalled();
    expect(searchText).not.toHaveBeenCalled();
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    expect(names()).toEqual(['beta/core']);
    expect(refresh).not.toHaveBeenCalled();
  });

  it('clears text and clauses with one memory write, cancels the pending draft, and keeps sort', () => {
    let kept: unknown;
    const memory: PageMemory = {
      read: () => kept,
      write: vi.fn((next: unknown) => {
        kept = next;
      }),
    };
    render(
      <ListPage kind="filter-list" definition={DEFINITION} source={source()} memory={memory} />,
    );
    fireEvent.click(within(screen.getByRole('columnheader', { name: 'Name' })).getByRole('button'));
    openField('state');
    fireEvent.click(option('State', 'Failed'));
    dismissPanel();
    submitSearch('gamma');
    fireEvent.change(search(), { target: { value: 'gamma/not-applied' } });
    vi.mocked(memory.write).mockClear();

    press('Clear search and filters');
    act(() => {
      vi.advanceTimersByTime(2 * SEARCH_DELAY_MS);
    });
    expect(memory.write).toHaveBeenCalledOnce();
    expect(search()).toHaveValue('');
    expect(search()).toHaveFocus();
    expect(screen.getByRole('columnheader', { name: 'Name' })).toHaveAttribute(
      'aria-sort',
      'ascending',
    );
    expect(names()).toEqual(['alpha/core', 'beta/core', 'delta', 'epsilon/core', 'gamma/core']);
  });

  it('keeps a rejected search warning and accepted view while another filter is opened', () => {
    render(<ListPage kind="filter-list" definition={DEFINITION} source={source()} />);
    fireEvent.change(search(), { target: { value: 'beta' } });
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    expect(names()).toEqual(['beta/core']);

    const oversized = 'β'.repeat(2049);
    fireEvent.change(search(), { target: { value: oversized } });
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    expect(search()).toHaveValue(oversized);
    expect(screen.getByText(/filter limit/i)).toBeVisible();
    expect(names()).toEqual(['beta/core']);

    press('Add filter');
    toggleField('state');
    expect(screen.getByText(/filter limit/i)).toBeVisible();
    fireEvent.keyDown(panel().getByRole('button', { name: 'Close filter fields' }), {
      key: 'Escape',
    });
    expect(screen.queryByRole('dialog', { name: 'Filter fields' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Add filter' })).toHaveFocus();
    fireEvent.change(search(), { target: { value: 'beta' } });
    expect(screen.queryByText(/filter limit/i)).toBeNull();
    expect(names()).toEqual(['beta/core']);
  });

  it('does not invent counts before a reply and distinguishes partial no matches from exhausted', () => {
    const { rerender } = render(
      <ListPage kind="filter-list" definition={DEFINITION} source={source({ received: 'none' })} />,
    );
    expect(screen.getByRole('status', { name: 'Loading Items' })).toBeInTheDocument();
    expect(screen.queryByText('0 Items')).toBeNull();
    expect(
      screen
        .queryAllByRole('row')
        .filter((row) => !row.hasAttribute('data-ov-placeholder') && row.closest('tbody') !== null),
    ).toEqual([]);

    rerender(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ received: 'page', enumeration: 'partial' }, [])}
      />,
    );
    expect(screen.getByText('No Items loaded in the selected scope yet')).toBeVisible();
    rerender(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ received: 'page', enumeration: 'partial' })}
      />,
    );
    submitSearch('never');
    expect(screen.getByText('No matches among loaded Items')).toBeVisible();
    expect(screen.getByText('0 shown · 5 loaded')).toBeVisible();
    rerender(<ListPage kind="filter-list" definition={DEFINITION} source={source()} />);
    expect(screen.getByText('No Items match')).toBeVisible();
    expect(screen.getByText('0 of 5 Items')).toBeVisible();
  });

  it('draws the search lane, the filters and the table header at once while the list loads, and the lane takes text once the rows are here', () => {
    const { rerender } = render(
      <ListPage kind="filter-list" definition={DEFINITION} source={source({ received: 'none' })} />,
    );
    expect(screen.getAllByRole('columnheader').length).toBeGreaterThan(0);
    expect(search().getAttribute('aria-busy')).toBe('true');
    expect(screen.getByRole('button', { name: 'Add filter' }).getAttribute('aria-disabled')).toBe(
      'true',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Add filter' }));
    expect(screen.queryByRole('dialog')).toBeNull();

    rerender(<ListPage kind="filter-list" definition={DEFINITION} source={source()} />);
    expect(search().hasAttribute('aria-busy')).toBe(false);
    expect(screen.getByRole('button', { name: 'Add filter' }).hasAttribute('aria-disabled')).toBe(
      false,
    );
    expect(names()).toHaveLength(5);
  });

  it('says a view that is reopening is loading, not that its data is stale: no error flashes while the source says it is on its way', () => {
    const reopening: ListFilterSource<Item> = {
      ...source({ access: 'stale', received: 'none' }, []),
      state: { kind: 'loading' },
      complete: false,
    };
    const { rerender } = render(
      <ListPage kind="filter-list" definition={DEFINITION} source={reopening} />,
    );
    expect(screen.getByRole('status', { name: 'Loading Items' })).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByText('Items data is stale')).toBeNull();

    rerender(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={{
          ...reopening,
          state: { kind: 'failed', message: 'Current results are not available.' },
        }}
      />,
    );
    expect(screen.getByRole('alert')).toHaveTextContent('Current results are not available.');
    expect(screen.queryByText('Items data is stale')).toBeNull();
  });

  it('keeps one toolbar from the first frame: its focus and what was typed while the list loaded survive, and the text is applied when the rows arrive', () => {
    const { rerender } = render(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ received: 'none', contextKey: 'pending' }, [])}
      />,
    );
    const input = search();
    input.focus();
    fireEvent.change(input, { target: { value: 'beta' } });
    act(() => {
      vi.advanceTimersByTime(600);
    });
    expect(document.activeElement).toBe(input);
    rerender(<ListPage kind="filter-list" definition={DEFINITION} source={source()} />);
    expect(search()).toBe(input);
    expect(document.activeElement).toBe(input);
    expect(input).toHaveValue('beta');
    act(() => {
      vi.advanceTimersByTime(600);
    });
    expect(names()).toEqual(['beta/core']);
  });

  it('clears a saved search that was restored under a loading list when the person cleared the field before the rows arrived', () => {
    const { rerender } = render(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ received: 'none', contextKey: 'pending' }, [])}
      />,
    );
    const input = search();
    fireEvent.change(input, { target: { value: 'beta' } });
    fireEvent.change(input, { target: { value: '' } });
    rerender(<ListPage kind="filter-list" definition={DEFINITION} source={source()} />);
    act(() => {
      vi.advanceTimersByTime(600);
    });
    expect(input).toHaveValue('');
    expect(names()).toHaveLength(5);
  });

  it('applies a draft typed under a list that was ready, then reloaded, when the same scope returns', () => {
    const { rerender } = render(
      <ListPage kind="filter-list" definition={DEFINITION} source={source()} />,
    );
    rerender(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ received: 'none', contextKey: 'pending' }, [])}
      />,
    );
    fireEvent.change(search(), { target: { value: 'beta' } });
    act(() => {
      vi.advanceTimersByTime(600);
    });
    rerender(<ListPage kind="filter-list" definition={DEFINITION} source={source()} />);
    act(() => {
      vi.advanceTimersByTime(600);
    });
    expect(names()).toEqual(['beta/core']);
  });

  it('clears a search that was typed under a loading list and applied when the rows arrived: the field, the list and the draft agree', () => {
    const { rerender } = render(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ received: 'none', contextKey: 'pending' }, [])}
      />,
    );
    fireEvent.change(search(), { target: { value: 'beta' } });
    act(() => {
      vi.advanceTimersByTime(600);
    });
    rerender(<ListPage kind="filter-list" definition={DEFINITION} source={source()} />);
    act(() => {
      vi.advanceTimersByTime(600);
    });
    expect(names()).toEqual(['beta/core']);
    fireEvent.change(search(), { target: { value: '' } });
    act(() => {
      vi.advanceTimersByTime(600);
    });
    expect(search()).toHaveValue('');
    expect(names()).toHaveLength(5);
  });

  it('keeps one toolbar across a source that opens again under another key: focus and a draft typed in the gap survive A, pending, B', () => {
    const { rerender } = render(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ contextKey: 'items/east' })}
      />,
    );
    const input = search();
    rerender(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ received: 'none', contextKey: 'pending' }, [])}
      />,
    );
    input.focus();
    fireEvent.change(search(), { target: { value: 'beta' } });
    rerender(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ contextKey: 'items/east:2' })}
      />,
    );
    expect(search()).toBe(input);
    expect(document.activeElement).toBe(input);
    act(() => {
      vi.advanceTimersByTime(600);
    });
    expect(names()).toEqual(['beta/core']);
  });

  it('keeps the header and the selection column the page offered while its rows load or are read again, so no column moves when they arrive', () => {
    const hint = [
      { id: 'delete', label: 'Delete selected', icon: 'trash' as const, tone: 'danger' as const },
    ];
    const heads = () =>
      screen
        .getAllByRole('columnheader')
        .map((head) => head.getAttribute('data-ov-kind') ?? head.textContent);
    const { rerender } = render(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ received: 'none' })}
        selectionHint={hint}
      />,
    );
    const loadingHeads = heads();
    expect(loadingHeads[0]).toBe('select');
    rerender(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={{ ...source(), refreshing: true }}
        selectionHint={hint}
      />,
    );
    expect(heads()).toEqual(loadingHeads);
    expect(screen.getAllByRole('checkbox').length).toBeGreaterThan(0);
  });

  describe('the footer\'s "Refreshing…"', () => {
    const footerStatus = () => screen.queryByText('Refreshing…');
    const refreshingPage = (refreshing: boolean) => (
      <ListPage kind="filter-list" definition={DEFINITION} source={{ ...source(), refreshing }} />
    );
    const advance = (ms: number) => {
      act(() => {
        vi.advanceTimersByTime(ms);
      });
    };

    it('says it is refreshing in the footer, beside the rows it keeps, once a list has been read again for 250 ms', () => {
      render(refreshingPage(true));
      expect(names()).toHaveLength(5);
      expect(footerStatus()).toBeNull();
      advance(249);
      expect(footerStatus()).toBeNull();
      advance(1);
      expect(footerStatus()).toBeVisible();
    });

    it('says nothing for a read of the rows kept that ends before 250 ms', () => {
      const { rerender } = render(refreshingPage(true));
      advance(200);
      rerender(refreshingPage(false));
      advance(1000);
      expect(footerStatus()).toBeNull();
    });

    it('stays 300 ms once shown, and is gone after that', () => {
      const { rerender } = render(refreshingPage(true));
      advance(260);
      expect(footerStatus()).toBeVisible();
      rerender(refreshingPage(false));
      expect(footerStatus()).toBeVisible();
      advance(289);
      expect(footerStatus()).toBeVisible();
      advance(1);
      expect(footerStatus()).toBeNull();
    });
  });

  describe("the pickers' loading words", () => {
    it('are held by the pending part, so that a suggestion that comes at once never flashes them', () => {
      render(<ListPage kind="filter-list" definition={METADATA} source={source()} />);
      press('Add filter');
      toggleField('node');
      expect(
        screen.getByText('Loading values…').closest('[data-ov-part="pending"]'),
      ).not.toBeNull();
      settleHints();
      expect(screen.queryByText('Loading values…')).toBeNull();
    });

    it("hold the keys' word the same way", () => {
      render(<ListPage kind="filter-list" definition={METADATA} source={source()} />);
      press('Add filter');
      toggleField('labels');
      expect(screen.getByText('Loading keys…').closest('[data-ov-part="pending"]')).not.toBeNull();
    });
  });

  it('keeps descriptions and counts separate from option names before and after counts arrive', () => {
    const definition: ListFilterDefinition<Item> = {
      ...DEFINITION,
      filters: {
        ...DEFINITION.filters,
        fields: DEFINITION.filters.fields.map((field) =>
          field.kind !== 'choice'
            ? field
            : {
                ...field,
                description: 'Current item state.',
                options: field.options.map((entry) =>
                  entry.value === 'failed'
                    ? {
                        ...entry,
                        visual: { role: 'error' },
                        description: 'Stopped due to a problem.',
                      }
                    : entry.value === 'pending'
                      ? { ...entry, description: 'Waiting to start.' }
                      : entry,
                ),
              },
        ),
      },
    };
    render(
      <ListPage
        kind="filter-list"
        definition={definition}
        source={source({ received: 'page', enumeration: 'partial' })}
      />,
    );
    press('Add filter');
    const trigger = filterButton(panelRoot(), 'section', 'state');
    expect(trigger).toHaveAccessibleName('State');
    expect(trigger).toHaveAccessibleDescription('Current item state.');
    fireEvent.click(trigger);
    const any = values('State').getByRole('button', { name: 'Any state' });
    const failed = option('State', 'Failed');
    const pending = option('State', 'Pending');
    expect(any).not.toHaveAccessibleDescription();
    expect(failed).toHaveAccessibleDescription('Stopped due to a problem.');
    expect(pending).toHaveAccessibleDescription('Waiting to start.');
    expect(values('State').getByText('Waiting to start.')).toBeVisible();
    expect(failed.closest('label')?.querySelector('[data-ov-glyph="status-error"]')).toBeVisible();
    settleHints();
    expect(any).toHaveAccessibleName('Any state');
    expect(failed).toHaveAccessibleName('Failed');
    expect(pending).toHaveAccessibleName('Pending');
    expect(any).toHaveAccessibleDescription('5 loaded');
    expect(failed).toHaveAccessibleDescription('Stopped due to a problem. 2 loaded');
    expect(pending).toHaveAccessibleDescription('Waiting to start. 2 loaded');
    const countOf = (control: HTMLElement) =>
      control
        .closest('[data-ov-part="filter-option"]')
        ?.querySelector('[data-ov-part="option-count"] [data-ov-part="count-box"]');
    expect(countOf(any)).toHaveTextContent('5');
    expect(countOf(failed)).toHaveTextContent('2');
    expect(countOf(pending)).toHaveTextContent('2');
    expect(failed.closest('label')?.querySelector('[data-ov-glyph="status-error"]')).toBeVisible();
  });

  it('retires open hints on publication and denial before reading any retained rows', () => {
    const { rerender } = render(
      <ListPage kind="filter-list" definition={DEFINITION} source={source()} />,
    );
    openField('node');
    const input = values('Node').getByRole('searchbox', { name: 'Search Node' });
    fireEvent.change(input, { target: { value: 'Worker-01' } });
    settleHints();
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    expect(option('Node', 'Worker-01')).toHaveFocus();

    const patched = [{ name: 'new', state: 'running', node: 'Worker-02' }];
    rerender(<ListPage kind="filter-list" definition={DEFINITION} source={source({}, patched)} />);
    expect(values('Node').queryByRole('checkbox', { name: 'Worker-01' })).toBeNull();
    expect(input).toHaveFocus();
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(names()).toEqual(['new']);
    settleHints();
    expect(input).toHaveFocus();
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(names()).toEqual(['new']);
    fireEvent.change(input, { target: { value: 'Work' } });
    settleHints();
    fireEvent.keyDown(input, { key: 'ArrowUp' });
    expect(option('Node', 'Worker-02')).toHaveFocus();
    fireEvent.keyDown(option('Node', 'Worker-02'), { key: 'Enter' });
    const applied = facet('node');
    expect(within(applied).getByText('Worker-02')).toBeVisible();
    expect(applied).toHaveAccessibleName('Node Worker-02');
    expect(applied).toHaveAccessibleDescription(/Worker-02/);
    dismissPanel();
    openField('node');

    rerender(<ListPage kind="filter-list" definition={DEFINITION} source={source({}, ITEMS)} />);
    readNode.mockClear();
    rerender(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ access: 'denied' }, ITEMS)}
      />,
    );
    settleHints();
    expect(readNode).not.toHaveBeenCalled();
    expect(screen.getByRole('alert')).toHaveTextContent('Access to Items denied');
    expect(screen.queryByRole('dialog', { name: 'Filter fields' })).toBeNull();
    expect(screen.queryByRole('table')).toBeNull();
    expect(screen.queryByText(/Worker-0[12]/)).toBeNull();
  });

  it.each([
    ['denied', 'Access to Items denied'],
    ['unavailable', "Couldn't load Items"],
  ] as const)(
    'hides saved criteria across %s, provisional resolution and a replaced binding',
    (access, title) => {
      const getRowKey = vi.fn(DEFINITION.getRowKey);
      const definition = { ...DEFINITION, getRowKey };
      const { rerender } = render(
        <ListPage kind="filter-list" definition={definition} source={source()} />,
      );
      openField('node');
      fireEvent.click(option('Node', 'Worker-01'));
      dismissPanel();
      expect(names()).toEqual(['alpha/core', 'beta/core']);
      submitSearch('alpha');
      expect(names()).toEqual(['alpha/core']);

      getRowKey.mockClear();
      readNode.mockClear();
      searchText.mockClear();
      rerender(<ListPage kind="filter-list" definition={definition} source={source({ access })} />);
      expect(screen.getByRole('alert')).toHaveTextContent(title);
      expect(screen.queryByRole('searchbox')).toBeNull();
      expect(screen.queryByRole('table')).toBeNull();
      expect(screen.queryByRole('dialog', { name: 'Filter fields' })).toBeNull();
      expect(screen.queryByText('Worker-01')).toBeNull();

      const pending = source({ received: 'none', enumeration: 'unknown', contextKey: 'pending' });
      rerender(<ListPage kind="filter-list" definition={definition} source={pending} />);
      expect(screen.getByRole('status', { name: 'Loading Items' })).toBeInTheDocument();
      expect(screen.getByRole('searchbox')).toHaveAttribute('aria-busy', 'true');
      expect(screen.getByRole('searchbox')).toHaveValue('');
      expect(screen.getAllByRole('row')).toHaveLength(1);

      const replacement = source({ contextKey: 'items/west' }, [
        { name: 'zeta', state: 'running', node: 'Worker-02' },
      ]);
      rerender(
        <ListPage
          kind="filter-list"
          definition={definition}
          ownerKey="another connection"
          source={replacement}
        />,
      );
      expect(screen.getByRole('alert')).toHaveTextContent(
        'Saved filters belong to a different data scope',
      );
      expect(screen.queryByRole('table')).toBeNull();
      expect(screen.queryByRole('searchbox')).toBeNull();
      expect(getRowKey).not.toHaveBeenCalled();
      expect(readNode).not.toHaveBeenCalled();
      expect(searchText).not.toHaveBeenCalled();
      press('Clear saved filters');
      expect(names()).toEqual(['zeta']);
    },
  );

  it('reports incomplete field evidence and fails closed on a broken active reader', () => {
    const definition: ListFilterDefinition<Item> = {
      ...DEFINITION,
      filters: {
        ...DEFINITION.filters,
        fields: DEFINITION.filters.fields.map((field) =>
          field.kind !== 'choice'
            ? field
            : {
                ...field,
                options: field.options.map((entry) =>
                  entry.value === 'failed'
                    ? {
                        ...entry,
                        visual: { role: 'error' },
                        description: 'Stopped due to a problem.',
                      }
                    : entry,
                ),
              },
        ),
      },
    };
    const { rerender } = render(
      <ListPage kind="filter-list" definition={definition} source={source()} />,
    );
    openField('node');
    fireEvent.click(option('Node', 'Worker-01'));
    dismissPanel();
    openField('state');
    fireEvent.click(option('State', 'Failed'));
    dismissPanel();
    const retained = source({}, [ITEMS[3], ITEMS[0]]);
    rerender(<ListPage kind="filter-list" definition={definition} source={retained} />);
    expect(screen.getByText('No matches could be confirmed among loaded Items')).toBeVisible();
    expect(
      screen.getByText('Some loaded rows could not be checked against the applied filters.'),
    ).toBeVisible();

    const broken: ListFilterDefinition<Item> = {
      ...definition,
      filters: {
        ...definition.filters,
        fields: definition.filters.fields.map((field) =>
          field.id !== 'node'
            ? field
            : {
                ...field,
                read: () => {
                  throw new Error('Broken Node projection');
                },
              },
        ),
      },
    };
    rerender(<ListPage kind="filter-list" definition={broken} source={retained} />);
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('This list cannot apply the Node filter');
    expect(screen.queryByRole('table')).toBeNull();
    fireEvent.click(facet('state'));
    const checked = option('State', 'Failed');
    expect(checked).toBeChecked();
    expect(checked).toHaveAccessibleDescription('Stopped due to a problem.');
    expect(checked.closest('label')?.querySelector('[data-ov-glyph="status-error"]')).toBeVisible();
    fireEvent.click(within(alert).getByRole('button', { name: 'Remove Node filter' }));
    expect(facet('state')).toHaveAccessibleDescription(/Failed/);
    expect(names()).toEqual(['delta']);
  });

  it('blocks the table if opening State uncovers a fault in active Node, and retires the fault on publication', () => {
    const { rerender } = render(
      <ListPage kind="filter-list" definition={DEFINITION} source={source()} />,
    );
    openField('state');
    fireEvent.click(option('State', 'Running'));
    dismissPanel();
    openField('node');
    fireEvent.click(option('Node', 'Worker-01'));
    dismissPanel();

    const broken: ListFilterDefinition<Item> = {
      ...DEFINITION,
      filters: {
        ...DEFINITION.filters,
        fields: DEFINITION.filters.fields.map((field) =>
          field.id !== 'node'
            ? field
            : {
                ...field,
                read: (row: Item) => {
                  if (row.state === 'failed') {
                    throw new Error('Broken Node projection for failed row');
                  }

                  return row.node;
                },
              },
        ),
      },
    };
    rerender(<ListPage kind="filter-list" definition={broken} source={source()} />);
    expect(names()).toEqual(['alpha/core']);

    const applied = facet('state');
    expect(applied).toHaveAccessibleName('State Running');
    fireEvent.click(applied);
    settleHints();
    expect(screen.getByRole('alert')).toHaveTextContent('This list cannot apply the Node filter');
    expect(screen.queryByRole('table')).toBeNull();
    expect(
      within(screen.getByRole('alert')).getByRole('button', { name: 'Remove Node filter' }),
    ).toBeVisible();

    rerender(
      <ListPage kind="filter-list" definition={broken} source={source({}, [ITEMS[0], ITEMS[1]])} />,
    );
    settleHints();
    expect(names()).toEqual(['alpha/core']);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it.each(['matching', 'counts'] as const)(
    'removes only a broken label key when %s discovers it',
    (faultFrom) => {
      const emptyKey = '';
      const publication = source({}, [
        { ...ITEMS[0], labels: { [emptyKey]: 'empty key', track: 'stable' } },
        { ...ITEMS[1], labels: { [emptyKey]: 'empty key', track: 'stable' } },
        { ...ITEMS[3], state: 'running', labels: { [emptyKey]: 'empty key' } },
      ]);
      const { rerender } = render(
        <ListPage kind="filter-list" definition={METADATA} source={publication} />,
      );
      press('Add filter');
      toggleField('state');
      fireEvent.click(option('State', 'Running'));
      dismissPanel();
      openField('labels');
      fireEvent.change(panel().getByRole('searchbox', { name: 'Search Labels keys' }), {
        target: { value: EMPTY_OPERAND },
      });
      settleHints();
      selectKey('Labels', EMPTY_OPERAND);
      settleHints();
      selectKey('Labels', 'track');
      dismissPanel();
      expect(names()).toEqual(['alpha/core']);

      const broken: ListFilterDefinition<Item> = {
        ...METADATA,
        filters: {
          ...METADATA.filters,
          fields: METADATA.filters.fields.map((field) =>
            field.kind === 'keyed' && field.id === 'labels'
              ? {
                  ...field,
                  read: (row: Item, key: string) => {
                    if (
                      key === emptyKey &&
                      row.state === (faultFrom === 'matching' ? 'running' : 'pending')
                    ) {
                      throw new Error('Broken projection for the empty key');
                    }

                    return readLabel(row, key);
                  },
                }
              : field,
          ),
        },
      };
      rerender(<ListPage kind="filter-list" definition={broken} source={publication} />);
      if (faultFrom === 'counts') {
        expect(names()).toEqual(['alpha/core']);
        fireEvent.click(facet('state'));
        settleHints();
      }

      const alert = screen.getByRole('alert');
      expect(alert).toHaveTextContent(
        `This list cannot apply the Labels filter for “${EMPTY_OPERAND}”`,
      );
      expect(screen.queryByRole('table')).toBeNull();
      const withheld = facet('labels');
      expect(withheld).toHaveAccessibleName('Labels 2 hidden');
      expect(withheld).toHaveAccessibleDescription('2 selections withheld');
      fireEvent.click(
        within(alert).getByRole('button', { name: `Remove key “${EMPTY_OPERAND}” from Labels` }),
      );
      expect(names()).toEqual(['alpha/core']);
    },
  );

  it.each([
    ['publication', 'hidden', false],
    ['publication', 'hidden', true],
    ['pin', 'presence', false],
    ['open hints', 'throws', false],
    ['open key editor', 'hidden', false],
  ] as const)(
    'withdraws rows and old operands when %s observes a %s policy change (two keys: %s)',
    (trigger, revoked, several) => {
      const key = 'private-key';
      const second = 'second-private-key';
      const value = 'previously-visible';
      let policy: 'values' | typeof revoked = 'values';
      const rows: readonly Item[] = [
        {
          ...ITEMS[0],
          labels: { [key]: value, [second]: 'other-withdrawn-value', surviving: 'yes' },
        },
        { ...ITEMS[1], labels: { [key]: 'another' } },
      ];
      const definition: ListFilterDefinition<Item> = {
        ...METADATA,
        commands: { menu: [{ id: 'inspect', label: 'Inspect items', onSelect: vi.fn() }] },
        filters: {
          ...METADATA.filters,
          fields: METADATA.filters.fields.map((field) =>
            field.id === 'labels' && field.kind === 'keyed'
              ? {
                  ...field,
                  keyMode: (candidate: string) => {
                    if (candidate !== key && (candidate !== second || !several)) {
                      return 'values';
                    }

                    if (policy === 'throws') {
                      throw new Error('Policy unavailable');
                    }

                    return policy;
                  },
                }
              : field,
          ),
        },
      };
      let kept: unknown;
      const memory: PageMemory = {
        read: () => kept,
        write: vi.fn((next) => {
          kept = next;
        }),
      };
      const page = (publication: ListFilterSource<Item>) => (
        <MenuHost>
          <ListPage
            kind="filter-list"
            definition={definition}
            source={publication}
            memory={memory}
          />
        </MenuHost>
      );
      const { rerender } = render(page(source({}, rows)));
      openField('labels');
      selectKey('Labels', key);
      settleHints();
      selectKey('Labels', 'surviving');
      if (several) {
        settleHints();
        selectKey('Labels', second);
      }

      const slot = keyEditor('Labels', key);
      fireEvent.click(slot.getByRole('button', { name: 'Any of' }));
      settleHints();
      fireEvent.click(slot.getByRole('checkbox', { name: value }));
      expect(names()).toEqual(['alpha/core']);
      expect(screen.getByRole('button', { name: 'More actions for Items' })).toBeVisible();

      if (trigger === 'open hints') {
        dismissPanel();
        press('Add filter');
        toggleField('labels');
      } else if (trigger === 'open key editor') {
        settleHints();
      }

      vi.mocked(memory.write).mockClear();
      readLabel.mockClear();
      policy = revoked;
      if (trigger === 'publication') {
        rerender(page(source({}, [...rows])));
      } else if (trigger === 'pin') {
        fireEvent.click(panel().getByRole('button', { name: 'Pin Node to quick filters' }));
      } else if (trigger === 'open key editor') {
        fireEvent.click(slot.getByRole('button', { name: 'Any of' }));
        expect(screen.queryByRole('table')).toBeNull();
      }

      settleHints();
      expect(memory.write).not.toHaveBeenCalled();
      expect(readLabel).not.toHaveBeenCalled();
      expect(screen.queryByRole('table')).toBeNull();
      expect(screen.queryByRole('button', { name: 'More actions for Items' })).toBeNull();
      expect(screen.queryByRole('dialog', { name: 'Filter fields' })).toBeNull();
      expect(screen.queryByText(/private-key|previously-visible|other-withdrawn-value/)).toBeNull();
      const alert = screen.getByRole('alert');
      expect(alert).toHaveTextContent(
        several
          ? 'Some applied filters are no longer available.'
          : 'An applied filter is no longer available.',
      );
      const recovery = several
        ? 'Remove unavailable filter keys'
        : 'Remove unavailable key from Labels';
      fireEvent.click(within(alert).getByRole('button', { name: recovery }));
      expect(names()).toEqual(['alpha/core']);
    },
  );

  it.each(['open', 'waiting'] as const)(
    'withdraws the preview and results when policy changes while the preview is %s',
    async (state) => {
      const key = 'restricted-key';
      const value = 'previously-visible';
      const rows: readonly Item[] = [
        { ...ITEMS[0], labels: { [key]: value, surviving: 'yes' } },
        { ...ITEMS[1], labels: { [key]: 'other', surviving: 'yes' } },
        { ...ITEMS[2], labels: {} },
      ];
      let valuesAllowed = true;
      const definition: ListFilterDefinition<Item> = {
        ...METADATA,
        commands: { menu: [{ id: 'inspect', label: 'Inspect items', onSelect: vi.fn() }] },
        filters: {
          ...METADATA.filters,
          fields: METADATA.filters.fields.map((field) =>
            field.kind === 'keyed' && field.id === 'labels'
              ? {
                  ...field,
                  keyMode: (candidate) =>
                    candidate !== key || valuesAllowed ? 'values' : 'presence',
                }
              : field,
          ),
        },
      };
      render(
        <HoverCardHost>
          <MenuHost>
            <ListPage kind="filter-list" definition={definition} source={source({}, rows)} />
          </MenuHost>
        </HoverCardHost>,
      );
      openField('labels');
      selectKey('Labels', key);
      settleHints();
      selectKey('Labels', 'surviving');
      const applied = keyEditor('Labels', key);
      fireEvent.click(applied.getByRole('button', { name: 'Any of' }));
      settleHints();
      fireEvent.click(applied.getByRole('checkbox', { name: value }));
      dismissPanel();
      expect(names()).toEqual(['alpha/core']);
      expect(screen.getByRole('button', { name: 'More actions for Items' })).toBeVisible();

      readLabel.mockClear();
      labelKeys.mockClear();
      fireEvent.pointerOver(facet('labels'), { pointerType: 'mouse' });
      if (state === 'open') {
        settlePreview();
        expect(preview('Labels').getByText(key)).toBeVisible();
        expect(preview('Labels').getByText(value)).toBeVisible();
      }

      valuesAllowed = false;
      await act(async () => {
        if (state === 'waiting') {
          vi.advanceTimersByTime(500);
        } else {
          // Update the toolbar without changing the publication, accepted query, or catalog.
          fireEvent.change(search(), { target: { value: 'unsent draft' } });
        }
      });

      expect(screen.queryByRole('dialog', { name: 'Labels details' })).toBeNull();
      expect(screen.queryByRole('group', { name: 'Search and filter Items' })).toBeNull();
      expect(screen.queryByText(/restricted-key|previously-visible|surviving/)).toBeNull();
      expect(screen.queryByRole('table')).toBeNull();
      expect(screen.queryByRole('button', { name: 'More actions for Items' })).toBeNull();
      expect(readLabel).not.toHaveBeenCalled();
      expect(labelKeys).not.toHaveBeenCalled();
      const alert = screen.getByRole('alert');
      fireEvent.click(
        within(alert).getByRole('button', { name: 'Remove unavailable key from Labels' }),
      );
      expect(names()).toEqual(['alpha/core', 'beta/core']);
    },
  );

  it.each(['Present', 'Missing'] as const)(
    'keeps %s applied when only the value picker loses permission',
    (operator) => {
      const rows: readonly Item[] = [
        { ...ITEMS[0], labels: { app: 'API' } },
        { ...ITEMS[1], labels: {} },
      ];
      let valuesAllowed = true;
      const definition: ListFilterDefinition<Item> = {
        ...METADATA,
        filters: {
          ...METADATA.filters,
          fields: METADATA.filters.fields.map((field) =>
            field.id === 'labels' && field.kind === 'keyed'
              ? {
                  ...field,
                  keyMode: () => (valuesAllowed ? 'values' : 'presence'),
                  read: (row: Item, key: string): string | true | undefined | null =>
                    valuesAllowed
                      ? readLabel(row, key)
                      : row.labels === undefined
                        ? null
                        : Object.hasOwn(row.labels, key)
                          ? true
                          : undefined,
                }
              : field,
          ),
        },
      };
      render(<ListPage kind="filter-list" definition={definition} source={source({}, rows)} />);
      openField('labels');
      selectKey('Labels', 'app');
      const app = keyEditor('Labels', 'app');
      if (operator === 'Missing') {
        fireEvent.click(app.getByRole('button', { name: 'Missing' }));
      }

      settleHints();
      fireEvent.click(app.getByRole('button', { name: 'Any of' }));
      readLabel.mockClear();
      valuesAllowed = false;
      settleHints();
      expect(names()).toEqual([operator === 'Present' ? 'alpha/core' : 'beta/core']);
      expect(screen.queryByRole('alert')).toBeNull();
      expect(app.getByRole('button', { name: operator })).toHaveAttribute('aria-pressed', 'true');
      expect(app.queryByRole('button', { name: 'Any of' })).toBeNull();
      expect(readLabel).not.toHaveBeenCalled();
    },
  );

  it('keeps results available when only an unapplied picker discovers a broken reader', () => {
    const broken: ListFilterDefinition<Item> = {
      ...DEFINITION,
      filters: {
        ...DEFINITION.filters,
        fields: DEFINITION.filters.fields.map((field) =>
          field.id !== 'node'
            ? field
            : {
                ...field,
                read: () => {
                  throw new Error('Broken Node projection');
                },
              },
        ),
      },
    };
    render(<ListPage kind="filter-list" definition={broken} source={source()} />);
    openField('node');
    expect(screen.getByText('Node filter values are unavailable.')).toBeVisible();
    expect(names()).toContain('alpha/core');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('applies an unobserved Node literally and keeps it active until the matching value arrives', () => {
    const { rerender } = render(
      <ListPage kind="filter-list" definition={DEFINITION} source={source({}, [])} />,
    );
    openField('node');
    fireEvent.change(values('Node').getByRole('searchbox', { name: 'Search Node' }), {
      target: { value: 'New-Node' },
    });
    settleHints();
    fireEvent.click(values('Node').getByRole('button', { name: 'Use “New-Node”' }));
    dismissPanel();
    expect(facet('node')).toHaveAccessibleDescription(/New-Node/);

    const published = [
      { name: 'older', state: 'running', node: 'new-node' },
      { name: 'newer', state: 'running', node: 'New-Node' },
    ];
    rerender(
      <ListPage kind="filter-list" definition={DEFINITION} source={source({}, published)} />,
    );
    expect(names()).toEqual(['newer']);
  });

  it('does not offer a Node that cannot fit alongside the saved owner scope', () => {
    const oversized = 'x'.repeat(8000);
    const rows = [ITEMS[0], { ...ITEMS[1], node: oversized }];
    render(
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        ownerKey={`owner/${'界'.repeat(70)}`}
        source={source({}, rows)}
      />,
    );
    openField('node');
    expect(values('Node').queryByRole('checkbox', { name: oversized })).toBeNull();
    fireEvent.click(option('Node', 'Worker-01'));
    expect(names()).toEqual(['alpha/core']);
  });

  it('finds a field alias and displays a reported empty string without matching a missing value', () => {
    const rows: readonly Item[] = [
      { name: 'reported', state: 'pending', node: '' },
      { name: 'written', state: 'pending', node: 'Empty string' },
      { name: 'similar', state: 'pending', node: ` ${EMPTY_OPERAND}` },
      { name: 'space', state: 'pending', node: ' ' },
      { name: 'spaces', state: 'pending', node: '  ' },
      { name: 'spaced text', state: 'pending', node: 'wide  sample' },
      { name: 'missing', state: 'pending', node: null },
    ];
    render(<ListPage kind="filter-list" definition={DEFINITION} source={source({}, rows)} />);
    press('Add filter');
    fireEvent.change(panel().getByRole('searchbox', { name: 'Search filter fields' }), {
      target: { value: 'machine' },
    });
    toggleField('node');
    const input = values('Node').getByRole('searchbox', { name: 'Search Node' });
    fireEvent.change(input, { target: { value: EMPTY_OPERAND } });
    settleHints();
    fireEvent.click(option('Node', EMPTY_OPERAND));
    expect(names()).toEqual(['reported']);
    fireEvent.change(input, { target: { value: '' } });
    settleHints();
    fireEvent.click(option('Node', 'Empty string'));
    expect(names()).toEqual(['reported', 'written']);
    settleHints();
    expect(option('Node', String.raw`"\u0020"`)).not.toBeChecked();
    fireEvent.click(option('Node', String.raw`"\u0020\u0020"`));
    expect(names()).toEqual(['reported', 'written', 'spaces']);
    fireEvent.change(input, { target: { value: 'wide  sam' } });
    settleHints();
    expect(option('Node', String.raw`"wide\u0020\u0020sample"`)).toBeVisible();
    dismissPanel();
    const applied = facet('node');
    expect(within(applied).getByText('+2')).toBeVisible();
    expect(applied).toHaveAccessibleName('Node Empty string +2');
    expect(applied).toHaveAccessibleDescription(/empty string/i);
  });

  it('restores a live suggestion by key, not by its position or typed prefix', () => {
    const app = { ...ITEMS[0], labels: { app: 'API' } };
    const apple = { ...ITEMS[1], labels: { apple: 'green' } };
    const apex = { ...ITEMS[2], labels: { apex: 'blue' } };
    const { rerender } = render(
      <ListPage kind="filter-list" definition={METADATA} source={source({}, [app, apex])} />,
    );
    openField('labels');
    const input = panel().getByRole('searchbox', { name: 'Search Labels keys' });
    fireEvent.change(input, { target: { value: 'ap' } });
    settleHints();
    fireEvent.keyDown(input, { key: 'ArrowUp' });
    expect(panel().getByRole('button', { name: 'app' })).toHaveFocus();

    rerender(
      <ListPage kind="filter-list" definition={METADATA} source={source({}, [app, apple])} />,
    );
    expect(input).toHaveFocus();
    expect(panel().queryByRole('button', { name: 'app' })).toBeNull();
    settleHints();
    const same = panel().getByRole('button', { name: 'app' });
    expect(same).toHaveFocus();
    fireEvent.keyDown(same, { key: 'Enter' });
    expect(keyEditor('Labels', 'app').getByRole('button', { name: 'Present' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(names()).toEqual(['alpha/core']);
  });

  it('removes each unapplied key suggestion after its owner refuses it', () => {
    const hidden = new Set<string>();
    const definition: ListFilterDefinition<Item> = {
      ...METADATA,
      filters: {
        ...METADATA.filters,
        fields: METADATA.filters.fields.map((field) =>
          field.kind === 'keyed' && field.id === 'labels'
            ? { ...field, keyMode: (key: string) => (hidden.has(key) ? 'hidden' : 'values') }
            : field,
        ),
      },
    };
    const rows = [
      { ...ITEMS[0], labels: { 'first-private': 'one', 'second-private': 'two', public: 'shown' } },
      ITEMS[1],
    ];
    render(<ListPage kind="filter-list" definition={definition} source={source({}, rows)} />);
    openField('labels');
    const keys = within(panel().getByRole('group', { name: 'Labels keys' }));
    const input = panel().getByRole('searchbox', { name: 'Search Labels keys' });
    for (const key of ['first-private', 'second-private']) {
      const suggestion = keys.getByRole('button', { name: key });
      act(() => {
        suggestion.focus();
      });
      hidden.add(key);
      fireEvent.keyDown(suggestion, { key: 'Enter' });
      expect(panel().getByText('This filter key is unavailable.')).toBeVisible();
      expect(keys.queryByRole('button', { name: key })).toBeNull();
      expect(input).toHaveFocus();
    }

    expect(keys.getByRole('button', { name: 'public' })).toBeVisible();
    expect(names()).toEqual(['alpha/core', 'beta/core']);
  });

  it('keeps focus on the same operand when exact-entry choices become observed suggestions', () => {
    const rows: readonly Item[] = [
      { ...ITEMS[0], labels: { app: 'API' } },
      { ...ITEMS[1], labels: { app: 'web' } },
    ];
    render(<ListPage kind="filter-list" definition={METADATA} source={source({}, rows)} />);
    openField('labels');
    fireEvent.change(panel().getByRole('searchbox', { name: 'Search Labels keys' }), {
      target: { value: 'app' },
    });
    act(() => {
      panel().getByRole('button', { name: 'Use key “app”' }).focus();
    });
    settleHints();
    const key = panel().getByRole('button', { name: 'app' });
    expect(key).toHaveFocus();
    fireEvent.keyDown(key, { key: 'Enter' });
    expect(names()).toEqual(['alpha/core', 'beta/core']);

    const app = keyEditor('Labels', 'app');
    fireEvent.click(app.getByRole('button', { name: 'Any of' }));
    fireEvent.change(app.getByRole('searchbox', { name: 'Search values for app' }), {
      target: { value: 'API' },
    });
    act(() => {
      app.getByRole('button', { name: 'Use “API”' }).focus();
    });
    settleHints();
    const value = app.getByRole('checkbox', { name: 'API' });
    expect(value).toHaveFocus();
    fireEvent.keyDown(value, { key: 'Enter' });
    expect(names()).toEqual(['alpha/core']);
  });

  it.each([
    ['empty', ''],
    ['whitespace-only', '  '],
  ] as const)(
    'applies an unobserved %s exact value and removes the key when unchecked',
    (_kind, value) => {
      const rows: readonly Item[] = [
        { ...ITEMS[0], labels: { app: 'API' } },
        { ...ITEMS[1], labels: {} },
      ];
      const { rerender } = render(
        <ListPage kind="filter-list" definition={METADATA} source={source({}, rows)} />,
      );
      openField('labels');
      selectKey('Labels', 'app');
      const app = keyEditor('Labels', 'app');
      fireEvent.click(app.getByRole('button', { name: 'Any of' }));
      settleHints();
      if (value === '') {
        fireEvent.click(app.getByRole('button', { name: 'Use empty string' }));
      } else {
        const input = app.getByRole('searchbox', { name: 'Search values for app' });
        fireEvent.change(input, { target: { value } });
        fireEvent.keyDown(input, { key: 'Enter' });
      }

      expect(screen.getByText('No Items match')).toBeVisible();
      rerender(
        <ListPage
          kind="filter-list"
          definition={METADATA}
          source={source({}, [...rows, { ...ITEMS[2], labels: { app: value } }])}
        />,
      );
      expect(names()).toEqual(['gamma/core']);
      const applied = app.getByRole('checkbox', {
        name: value === '' ? EMPTY_OPERAND : String.raw`"\u0020\u0020"`,
      });
      expect(applied).toBeChecked();
      fireEvent.click(applied);
      expect(panel().queryByRole('group', { name: 'Labels: app' })).toBeNull();
      expect(names()).toEqual(['alpha/core', 'beta/core', 'gamma/core']);
    },
  );

  it('edits multiple label keys alongside State without losing another key’s draft or selected values', () => {
    const rows: readonly Item[] = [
      { ...ITEMS[0], labels: { app: 'API', track: '' } },
      { ...ITEMS[1], labels: { app: 'api', track: 'blue' } },
      { ...ITEMS[2], labels: { app: 'API' } },
      { ...ITEMS[3], labels: {} },
    ];
    render(<ListPage kind="filter-list" definition={METADATA} source={source({}, rows)} />);
    expect(labelKeys).not.toHaveBeenCalled();
    expect(annotationKeys).not.toHaveBeenCalled();
    openField('labels');
    expect(readLabel).not.toHaveBeenCalled();
    expect(annotationKeys).not.toHaveBeenCalled();

    selectKey('Labels', 'app');
    settleHints();
    selectKey('Labels', 'track');
    expect(names()).toEqual(['alpha/core', 'beta/core']);
    const app = keyEditor('Labels', 'app');
    const track = keyEditor('Labels', 'track');
    fireEvent.click(app.getByRole('button', { name: 'Any of' }));
    expect(app.getByRole('button', { name: 'Present' })).toHaveAttribute('aria-pressed', 'true');
    settleHints();
    fireEvent.click(app.getByRole('checkbox', { name: 'API' }));
    expect(app.getByRole('button', { name: 'Present' })).toHaveAttribute('aria-pressed', 'false');
    expect(names()).toEqual(['alpha/core']);
    settleHints();
    fireEvent.click(app.getByRole('checkbox', { name: 'api' }));
    expect(names()).toEqual(['alpha/core', 'beta/core']);

    const appSearch = app.getByRole('searchbox', { name: 'Search values for app' });
    fireEvent.change(appSearch, { target: { value: 'not observed' } });
    toggleField('state');
    fireEvent.click(option('State', 'Running'));
    expect(names()).toEqual(['alpha/core']);
    fireEvent.click(values('State').getByRole('button', { name: 'Any state' }));
    expect(names()).toEqual(['alpha/core', 'beta/core']);

    fireEvent.click(track.getByRole('button', { name: 'Any of' }));
    settleHints();
    fireEvent.click(track.getByRole('checkbox', { name: EMPTY_OPERAND }));
    expect(names()).toEqual(['alpha/core']);
    fireEvent.click(track.getByRole('button', { name: 'Missing' }));
    expect(names()).toEqual(['gamma/core']);
    expect(app.getByRole('searchbox', { name: 'Search values for app' })).toBe(appSearch);
    expect(appSearch).toHaveValue('not observed');
    expect(app.getByRole('checkbox', { name: 'API' })).toBeChecked();
    expect(app.getByRole('checkbox', { name: 'api' })).toBeChecked();
    fireEvent.click(app.getByRole('button', { name: 'Any of' }));
    const appliedValues = within(app.getByRole('list', { name: 'Applied values for app' }));
    expect(appliedValues.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'API',
      'api',
    ]);

    fireEvent.click(app.getByRole('button', { name: 'Remove key app' }));
    expect(names()).toEqual(['gamma/core', 'delta']);
    expect(track.getByRole('button', { name: 'Missing' })).toHaveAttribute('aria-pressed', 'true');
    dismissPanel();
    readLabel.mockClear();
    labelKeys.mockClear();
    settleHints();
    expect(readLabel).not.toHaveBeenCalled();
    expect(labelKeys).not.toHaveBeenCalled();
  });

  it('previews each applied key and condition while keeping typed punctuation and whitespace exact', () => {
    const key = 'group:a=b,  exact';
    const keyLabel = String.raw`"group:a=b,\u0020\u0020exact"`;
    const exact = '  A=B, C: D  ';
    const whitespace = '  ';
    const rows: readonly Item[] = [
      { ...ITEMS[0], labels: { ready: 'not a preview operand' } },
      { ...ITEMS[1], labels: { ready: 'not a preview operand', absent: 'yes' } },
    ];
    const page = (publication: ListFilterSource<Item>) => (
      <HoverCardHost>
        <ListPage kind="filter-list" definition={METADATA} source={publication} />
      </HoverCardHost>
    );
    const { rerender } = render(page(source({}, rows)));
    openField('labels');
    selectKey('Labels', 'ready');
    settleHints();
    selectKey('Labels', 'absent');
    fireEvent.click(keyEditor('Labels', 'absent').getByRole('button', { name: 'Missing' }));
    const keyInput = panel().getByRole('searchbox', { name: 'Search Labels keys' });
    fireEvent.change(keyInput, { target: { value: key } });
    fireEvent.keyDown(keyInput, { key: 'Enter' });
    const slot = keyEditor('Labels', keyLabel);
    expect(slot.getByRole('button', { name: `Remove key ${keyLabel}` })).toBeVisible();
    expect(slot.getByText(key, { normalizer: exactText })).toBeVisible();
    fireEvent.click(slot.getByRole('button', { name: 'Any of' }));
    const input = slot.getByRole('searchbox', { name: `Search values for ${keyLabel}` });
    for (const value of [exact, whitespace]) {
      fireEvent.change(input, { target: { value } });
      fireEvent.keyDown(input, { key: 'Enter' });
    }

    fireEvent.click(slot.getByRole('button', { name: 'Any of' }));
    const appliedValues = within(
      slot.getByRole('list', { name: `Applied values for ${keyLabel}` }),
    );
    expect(appliedValues.getAllByRole('listitem').map((value) => value.textContent)).toEqual([
      exact,
      whitespace,
    ]);

    dismissPanel();
    readLabel.mockClear();
    labelKeys.mockClear();
    fireEvent.pointerOver(facet('labels'), { pointerType: 'mouse' });
    settlePreview();
    const card = preview('Labels');
    const conditions = within(card.getByRole('list', { name: 'Applied conditions' }));
    const present = within(conditions.getByText('ready').closest('li')!);
    const missing = within(conditions.getByText('absent').closest('li')!);
    const matching = within(conditions.getByText(key, { normalizer: exactText }).closest('li')!);
    expect(present.getByText('ready')).toBeVisible();
    expect(present.getByText('Present')).toBeVisible();
    expect(missing.getByText('absent')).toBeVisible();
    expect(missing.getByText('Missing')).toBeVisible();
    expect(matching.getByText('Is any of')).toBeVisible();
    expect(matching.getByText(key, { normalizer: exactText })).toBeInTheDocument();
    expect(matching.getByText(exact, { normalizer: exactText })).toBeInTheDocument();
    expect(matching.getByText(whitespace, { normalizer: exactText })).toBeInTheDocument();
    expect(card.queryByText('not a preview operand')).toBeNull();
    expect(readLabel).not.toHaveBeenCalled();
    expect(labelKeys).not.toHaveBeenCalled();
    rerender(page(source({ access: 'denied' }, rows)));
    expect(screen.queryByRole('dialog', { name: 'Labels details' })).toBeNull();
    expect(screen.queryByText(key, { normalizer: exactText })).toBeNull();
    expect(readLabel).not.toHaveBeenCalled();
  });

  it('uses only allowed annotation keys, never inspecting or offering their payload', () => {
    const payload = vi.fn(() => 'Private annotation body');
    const rows: readonly Item[] = [
      {
        ...ITEMS[0],
        annotations: {
          get [LAST_APPLIED]() {
            return payload();
          },
          get [HIDDEN_KEY]() {
            return payload();
          },
        },
      },
      { ...ITEMS[1], annotations: {} },
      ITEMS[2],
    ];
    let kept: unknown;
    const memory: PageMemory = {
      read: () => kept,
      write: (next) => {
        kept = next;
      },
    };
    render(
      <HoverCardHost>
        <ListPage
          kind="filter-list"
          definition={METADATA}
          source={source({}, rows)}
          memory={memory}
        />
      </HoverCardHost>,
    );
    openField('annotations');
    const keySearch = panel().getByRole('searchbox', { name: 'Search Annotations keys' });
    expect(readAnnotation).not.toHaveBeenCalled();
    expect(panel().queryByRole('button', { name: HIDDEN_KEY })).toBeNull();
    fireEvent.change(keySearch, { target: { value: HIDDEN_KEY } });
    settleHints();
    expect(panel().queryByRole('button', { name: `Use key “${HIDDEN_KEY}”` })).toBeNull();

    fireEvent.change(keySearch, { target: { value: '' } });
    settleHints();
    selectKey('Annotations', LAST_APPLIED);
    expect(names()).toEqual(['alpha/core']);
    const applied = keyEditor('Annotations', LAST_APPLIED);
    expect(applied.getByRole('button', { name: 'Present' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(applied.queryByRole('button', { name: 'Any of' })).toBeNull();
    expect(applied.queryByRole('searchbox')).toBeNull();
    expect(applied.queryByRole('checkbox')).toBeNull();
    fireEvent.click(applied.getByRole('button', { name: 'Missing' }));
    expect(names()).toEqual(['beta/core']);

    const future = 'example.com/Future';
    fireEvent.change(keySearch, { target: { value: future } });
    settleHints();
    selectKey('Annotations', `Use key “${future}”`);
    fireEvent.click(keyEditor('Annotations', future).getByRole('button', { name: 'Missing' }));
    expect(names()).toEqual(['beta/core']);
    expect(kept).toMatchObject({
      listFilters: {
        clauses: [
          { field: 'annotations', key: LAST_APPLIED, op: 'absent', values: [] },
          { field: 'annotations', key: future, op: 'absent', values: [] },
        ],
      },
    });
    fireEvent.click(applied.getByRole('button', { name: `Remove key ${LAST_APPLIED}` }));
    expect(names()).toEqual(['alpha/core', 'beta/core']);
    dismissPanel();
    readAnnotation.mockClear();
    annotationKeys.mockClear();
    fireEvent.pointerOver(facet('annotations'), { pointerType: 'mouse' });
    settlePreview();
    const card = preview('Annotations');
    expect(card.getByText(future)).toBeVisible();
    expect(card.getByText('Missing')).toBeVisible();
    expect(card.queryByText(HIDDEN_KEY)).toBeNull();
    expect(card.queryByText('Private annotation body')).toBeNull();
    expect(readAnnotation).not.toHaveBeenCalled();
    expect(annotationKeys).not.toHaveBeenCalled();
    expect(payload).not.toHaveBeenCalled();
    expect(refresh).not.toHaveBeenCalled();
  });

  it('preserves literal search and page state when clearing conditions and resizing across a remount', () => {
    let saved: unknown = { scroll: { top: 15, left: 0 } };
    const memory: PageMemory = {
      read: () => saved,
      write: (value) => {
        saved = value;
      },
    };
    const page = (
      <ListPage kind="filter-list" definition={DEFINITION} source={source()} memory={memory} />
    );
    const first = render(page);
    submitSearch('core');
    openField('state');
    fireEvent.click(option('State', 'Running'));
    expect(names()).toEqual(['alpha/core']);
    const sash = screen.getByRole('separator', { name: 'Resize filters' });
    fireEvent.keyDown(sash, { key: 'Home' });
    fireEvent.keyDown(sash, { key: 'ArrowRight' });
    expect(sash).toHaveAttribute('aria-valuenow', '240');
    fireEvent.keyDown(sash, { key: 'End' });
    fireEvent.keyDown(sash, { key: 'ArrowLeft' });
    expect(sash).toHaveAttribute('aria-valuenow', '420');
    fireEvent.keyDown(sash, { key: 'ArrowRight', shiftKey: true });
    dismissPanel();
    expect(names()).toEqual(['alpha/core']);
    expect(facet('state')).toHaveAccessibleName('State Running');
    first.unmount();
    render(page);
    expect(names()).toEqual(['alpha/core']);
    press('Add filter');
    expect(screen.getByRole('separator', { name: 'Resize filters' })).toHaveAttribute(
      'aria-valuenow',
      '356',
    );
    fireEvent.click(panel().getByRole('button', { name: 'Clear all' }));
    expect(search()).toHaveValue('core');
    expect(names()).toEqual(['alpha/core', 'beta/core', 'gamma/core', 'epsilon/core']);
    expect(saved).toMatchObject({ listFilterWidth: 356, scroll: { top: 15, left: 0 } });
  });

  it('restores customized pin order without changing criteria, sort, or scroll', () => {
    const sort = { column: 'name', direction: 'descending' };
    const scroll = { top: 13, left: 2 };
    let kept: unknown = { sort, scroll };
    const memory: PageMemory = {
      read: () => kept,
      write: vi.fn((next) => {
        kept = next;
      }),
    };
    const definition = {
      ...DEFINITION,
      filters: { ...DEFINITION.filters, pinned: ['node', 'state'] },
    };
    const page = (
      <ListPage kind="filter-list" definition={definition} source={source()} memory={memory} />
    );
    const order = () => {
      press('Add filter');
      const ids = Array.from(
        panelRoot().querySelectorAll('button[data-ov-filter-section]'),
        (button) => button.getAttribute('data-ov-filter-section'),
      );
      dismissPanel();
      return ids;
    };

    const { unmount } = render(page);
    expect(order()).toEqual(['node', 'state']);
    expect(memory.write).not.toHaveBeenCalled();

    openField('state');
    fireEvent.click(option('State', 'Pending'));
    dismissPanel();
    submitSearch('core');
    const { listFilters } = kept as Record<string, unknown>;
    readState.mockClear();
    readNode.mockClear();
    searchText.mockClear();

    press('Add filter');
    fireEvent.click(panel().getByRole('button', { name: 'Unpin Node from quick filters' }));
    fireEvent.click(panel().getByRole('button', { name: 'Pin Node to quick filters' }));
    dismissPanel();
    settleHints();
    expect(order()).toEqual(['state', 'node']);
    expect(kept).toEqual({ sort, scroll, listFilters, listFilterPins: ['state', 'node'] });
    expect(readState).not.toHaveBeenCalled();
    expect(readNode).not.toHaveBeenCalled();
    expect(searchText).not.toHaveBeenCalled();

    unmount();
    vi.mocked(memory.write).mockClear();
    render(page);
    expect(memory.write).not.toHaveBeenCalled();
    expect(order()).toEqual(['state', 'node']);
    expect(search()).toHaveValue('core');
    expect(screen.getByRole('columnheader', { name: 'Name' })).toHaveAttribute(
      'aria-sort',
      'descending',
    );
    expect(names()).toEqual(['epsilon/core', 'beta/core']);
  });

  it('does not adopt or persist a pin change that exceeds the page memory limit', () => {
    const padding = 'x'.repeat(LIMITS.pageStateBytes - JSON.stringify({ padding: '' }).length);
    const memory: PageMemory = { read: () => ({ padding }), write: vi.fn() };
    render(
      <ListPage kind="filter-list" definition={DEFINITION} source={source()} memory={memory} />,
    );
    press('Add filter');
    fireEvent.click(panel().getByRole('button', { name: 'Pin Node to quick filters' }));
    expect(panel().getByRole('alert')).toHaveTextContent(
      'Pin changes do not fit in this page’s saved state.',
    );
    expect(panel().getByRole('button', { name: 'Pin Node to quick filters' })).toBeVisible();
    expect(memory.write).not.toHaveBeenCalled();
    dismissPanel();
    expect(screen.queryByText('Pin changes do not fit in this page’s saved state.')).toBeNull();
    expect(toolbar().querySelector('button[data-ov-filter-field="node"]')).toBeNull();
  });

  it('dismisses a previously opened row menu and removes header actions on denial', () => {
    const rowMenu = vi.fn((): readonly MenuItem[] => [
      { kind: 'action', id: 'edit', label: 'Edit item', onSelect: vi.fn() },
    ]);
    const definition: ListFilterDefinition<Item> = {
      ...DEFINITION,
      rowMenu,
      commands: { menu: [{ id: 'export', label: 'Export items', onSelect: vi.fn() }] },
    };
    const { rerender } = render(
      <MenuHost>
        <ListPage kind="filter-list" definition={definition} source={source()} />
      </MenuHost>,
    );
    expect(screen.getByRole('button', { name: 'More actions for Items' })).toBeVisible();
    fireEvent.contextMenu(screen.getByRole('cell', { name: 'alpha/core' }).closest('tr')!, {
      button: 2,
      clientX: 40,
      clientY: 60,
    });
    expect(screen.getByRole('menuitem', { name: 'Edit item' })).toBeVisible();
    expect(rowMenu).toHaveBeenCalledExactlyOnceWith(ITEMS[0]);

    rerender(
      <MenuHost>
        <ListPage
          kind="filter-list"
          definition={definition}
          source={source({ access: 'denied' })}
        />
      </MenuHost>,
    );
    expect(screen.getByRole('alert')).toHaveTextContent('Access to Items denied');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(screen.queryByRole('button', { name: 'More actions for Items' })).toBeNull();
    expect(rowMenu).toHaveBeenCalledTimes(1);
  });

  it('closes a row menu when a pending search commits and excludes its unchanged row', () => {
    const definition: ListFilterDefinition<Item> = {
      ...DEFINITION,
      rowMenu: () => [{ kind: 'action', id: 'edit', label: 'Edit item', onSelect: vi.fn() }],
    };
    render(
      <MenuHost>
        <ListPage kind="filter-list" definition={definition} source={source()} />
      </MenuHost>,
    );
    fireEvent.change(search(), { target: { value: 'beta' } });
    fireEvent.contextMenu(screen.getByRole('cell', { name: 'alpha/core' }).closest('tr')!, {
      button: 2,
      clientX: 40,
      clientY: 60,
    });
    expect(screen.getByRole('menuitem', { name: 'Edit item' })).toBeVisible();
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    expect(names()).toEqual(['beta/core']);
    expect(screen.queryByRole('menu')).toBeNull();
  });
});

describe('a stale reply: the last rows stay on screen', () => {
  const MAY_BE_OUT_OF_DATE =
    'Items may be out of date. Showing the last results received. Refresh to update.';
  const stale = (rows = ITEMS, filtering: Partial<ListFilterSource<Item>['filtering']> = {}) =>
    source({ access: 'stale', enumeration: 'unknown', ...filtering }, rows);
  const page = (publication: ListFilterSource<Item>, memory?: PageMemory) => (
    <MenuHost>
      <ListPage kind="filter-list" definition={DEFINITION} source={publication} memory={memory} />
    </MenuHost>
  );
  const mark = () => screen.queryByRole('img', { name: MAY_BE_OUT_OF_DATE });
  const advance = (ms: number) => {
    act(() => {
      vi.advanceTimersByTime(ms);
    });
  };

  it('lists them with the saved criteria applied and no failure over them, and never says they are all there is', () => {
    const { rerender } = render(page(source()));
    openField('node');
    fireEvent.click(option('Node', 'Worker-01'));
    dismissPanel();
    submitSearch('alpha');
    expect(names()).toEqual(['alpha/core']);
    expect(screen.getByText('1 of 5 Items')).toBeVisible();

    rerender(page(stale()));
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('table')).toBeVisible();
    expect(names()).toEqual(['alpha/core']);
    expect(search()).toHaveValue('alpha');
    expect(facet('node')).toBeVisible();
    // What is out of date has no complete count.
    expect(screen.getByText('1 shown · 5 loaded')).toBeVisible();
    expect(screen.queryByText('1 of 5 Items')).toBeNull();

    rerender(page(source()));
    expect(names()).toEqual(['alpha/core']);
    expect(screen.getByText('1 of 5 Items')).toBeVisible();
  });

  it('says nothing for the grace, then draws the indicator beside Refresh, and the rows never leave', () => {
    const { rerender } = render(page(source()));
    rerender(page(stale()));
    advance(STALE_GRACE_MS - 1);
    expect(mark()).toBeNull();
    expect(names()).toHaveLength(5);
    advance(1);
    const lane = screen.getByRole('group', { name: 'Items commands' });
    expect(within(lane).getByRole('img', { name: MAY_BE_OUT_OF_DATE })).toBeVisible();
    expect(within(lane).getByRole('button', { name: 'Refresh Items' })).toBeVisible();
    expect(mark()).toHaveAttribute('data-ov-tip', MAY_BE_OUT_OF_DATE);
    expect(names()).toHaveLength(5);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByText(/data is stale/)).toBeNull();
  });

  it('is cleared as soon as a readable reply returns, and the next stale one starts its own grace', () => {
    const { rerender } = render(page(stale()));
    advance(STALE_GRACE_MS);
    expect(mark()).toBeVisible();

    rerender(page(source()));
    expect(mark()).toBeNull();
    advance(STALE_GRACE_MS * 2);
    expect(mark()).toBeNull();

    rerender(page(stale()));
    advance(STALE_GRACE_MS - 1);
    expect(mark()).toBeNull();
    advance(1);
    expect(mark()).toBeVisible();
  });

  it('never draws the indicator for a change that is current again within the grace', () => {
    const { rerender } = render(page(source()));
    for (let change = 0; change < 3; change++) {
      rerender(page(stale()));
      advance(STALE_GRACE_MS - 1);
      expect(mark()).toBeNull();
      rerender(page(source()));
    }

    advance(STALE_GRACE_MS * 2);
    expect(mark()).toBeNull();
    expect(names()).toHaveLength(5);
  });

  it("keeps the rows beside a failure, with `Load failed` in the footer in the words of the spec, not the source's", () => {
    render(
      page({
        ...stale(),
        state: { kind: 'failed', message: 'The cluster did not answer.', retry: vi.fn() },
      }),
    );
    expect(screen.queryByRole('alert')).toBeNull();
    expect(names()).toHaveLength(5);
    expect(screen.getByText('Load failed')).toBeVisible();
    expect(screen.queryByText('The cluster did not answer.')).toBeNull();
    advance(STALE_GRACE_MS);
    expect(mark()).toBeVisible();
    // Refresh is the retry: the footer has no control of its own.
    expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
      'aria-disabled',
    );
  });

  it('lets the person ask again: Refresh is available and reads the source', async () => {
    const refreshItems = vi.fn(async () => undefined);
    render(page({ ...stale(), refresh: refreshItems }));
    press('Refresh Items');
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    expect(refreshItems).toHaveBeenCalledOnce();
    expect(names()).toHaveLength(5);
  });

  describe('Refresh, the one command that ends the wait', () => {
    beforeEach(() => {
      vi.spyOn(console, 'error').mockImplementation(() => undefined);
    });

    afterEach(() => {
      vi.restoreAllMocks();
    });

    it("is not held by what the source says of a feed that opens again: its refreshing is not the person's", () => {
      const refreshItems = vi.fn(async () => undefined);
      render(page({ ...stale(), refreshing: true, refresh: refreshItems }));
      expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
        'aria-disabled',
      );
      press('Refresh Items');
      expect(refreshItems).toHaveBeenCalledOnce();
    });

    it("is held only by the person's own refresh under way, and given back after it, without calling a list that is still stale updated", async () => {
      const refreshItems = vi.fn(async () => undefined);
      render(page({ ...stale(), refreshing: true, refresh: refreshItems }));
      press('Refresh Items');
      expect(
        screen.getByRole('button', { name: 'Refresh Items', description: 'Refreshing' }),
      ).toHaveAttribute('aria-disabled', 'true');
      press('Refresh Items');
      expect(refreshItems).toHaveBeenCalledOnce();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(FELT_MS);
      });
      expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
        'aria-disabled',
      );
      // The rows are still on their way, and the slot says so for as long as a refresh may take.
      expect(screen.getAllByText('Refreshing…')[0]).toBeVisible();
      await act(async () => vi.advanceTimersByTimeAsync(5000));
      expect(screen.getAllByText('Refreshing…')[0]).toBeVisible();
      expect(screen.queryByText('Updated')).toBeNull();
      expect(names()).toHaveLength(5);
      await act(async () => vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS));
      expect(screen.getByRole('article', { name: 'Error: Refresh Items' })).toBeVisible();
    });

    it('says that it did not finish where the rows are as old as before, and nothing reads them', async () => {
      render(
        page({
          ...stale(),
          state: { kind: 'failed', message: 'no answer' },
          refresh: async () => undefined,
        }),
      );
      press('Refresh Items');
      await act(async () => vi.advanceTimersByTimeAsync(FELT_MS));
      await act(async () => vi.advanceTimersByTimeAsync(1000));
      expect(screen.getByRole('article', { name: 'Error: Refresh Items' })).toBeVisible();
      expect(names()).toHaveLength(5);
    });

    it('is there for the Retry of a refresh that did not finish, where the source still says refreshing', async () => {
      const read = Promise.withResolvers<void>();
      const refreshItems = vi
        .fn(async (): Promise<void> => undefined)
        .mockImplementationOnce(async () => read.promise);
      render(page({ ...stale(), refreshing: true, refresh: refreshItems }));
      press('Refresh Items');
      await act(async () => {
        await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS);
      });
      const operation = screen.getByRole('article', { name: 'Error: Refresh Items' });
      expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
        'aria-disabled',
      );
      const retry = within(operation).getByRole('button', { name: 'Retry' });
      expect(retry).not.toHaveAttribute('aria-disabled');
      fireEvent.click(retry);
      expect(refreshItems).toHaveBeenCalledTimes(2);
    });

    it("is still held by a readable list that is refreshing: that wait is the person's, or a resynchronisation the list shows", () => {
      render(page({ ...source(), refreshing: true }));
      expect(
        screen.getByRole('button', { name: 'Refresh Items', description: 'Refreshing' }),
      ).toHaveAttribute('aria-disabled', 'true');
    });
  });

  describe('what the page drew for the rows stays where it was, unavailable, and says what to do', () => {
    const inspect = vi.fn();
    const selection = {
      actions: [{ id: 'inspect', label: 'Inspect selected', onSelect: inspect }],
    };
    const listed = (
      publication: ListFilterSource<Item>,
      over: Partial<ListFilterDefinition<Item>> = {},
    ) => (
      <MenuHost>
        <ListPage
          kind="filter-list"
          definition={{ ...DEFINITION, rowLabel: (row) => row.name, ...over }}
          source={publication}
          selection={selection}
        />
      </MenuHost>
    );
    const checkbox = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
    const columns = () => screen.getAllByRole('columnheader').length;

    it('keeps the selection column and what was selected, unavailable from the first moment until the rows are current again', () => {
      const { rerender } = render(listed(source()));
      const columnCount = columns();
      fireEvent.click(checkbox('alpha/core'));
      expect(screen.getByText('1 selected')).toBeVisible();

      rerender(listed(stale()));
      // The grace has not elapsed, so the mark is not drawn; nothing was withheld from the page's layout.
      expect(mark()).toBeNull();
      expect(columns()).toBe(columnCount);
      for (const name of ['alpha/core', 'beta/core', 'all loaded rows']) {
        expect(checkbox(name)).toHaveAttribute('aria-disabled', 'true');
        expect(checkbox(name)).toHaveAttribute('data-ov-tip', MAY_BE_OUT_OF_DATE);
        expect(checkbox(name)).toHaveAccessibleDescription(MAY_BE_OUT_OF_DATE);
      }

      // The count stays in the bar, and nothing is done on rows that nothing vouches for.
      expect(screen.getByText('1 selected')).toBeVisible();
      expect(screen.getByRole('button', { name: 'Inspect selected' })).toHaveAttribute(
        'aria-disabled',
        'true',
      );
      fireEvent.click(screen.getByRole('button', { name: 'Inspect selected' }));
      fireEvent.click(checkbox('alpha/core'));
      fireEvent.click(checkbox('all loaded rows'));
      expect(checkbox('alpha/core')).toBeChecked();
      expect(checkbox('beta/core')).not.toBeChecked();
      expect(inspect).not.toHaveBeenCalled();

      rerender(listed(source()));
      expect(columns()).toBe(columnCount);
      expect(checkbox('alpha/core')).not.toHaveAttribute('aria-disabled');
      expect(checkbox('alpha/core')).toBeChecked();
      expect(screen.getByRole('button', { name: 'Inspect selected' })).not.toHaveAttribute(
        'aria-disabled',
      );
    });

    it('keeps the selection column while a readable list is refreshing, unavailable until it is done', () => {
      const { rerender } = render(listed(source()));
      const columnCount = columns();
      rerender(listed({ ...source(), refreshing: true }));
      expect(columns()).toBe(columnCount);
      expect(checkbox('alpha/core')).toHaveAttribute('aria-disabled', 'true');
      expect(checkbox('alpha/core')).toHaveAccessibleDescription(
        'Wait for the list to finish loading.',
      );
      rerender(listed(source()));
      expect(checkbox('alpha/core')).not.toHaveAttribute('aria-disabled');
    });

    it('has no column of checkboxes where the table is only placeholder rows, and so leaves them as they are', () => {
      render(listed(stale([], { received: 'none', contextKey: 'pending' })));
      expect(screen.getByRole('status', { name: 'Loading Items' })).toBeInTheDocument();
      expect(screen.queryByRole('checkbox')).toBeNull();
      // The placeholder rows are the table's own, with the columns it will have: the selection's is not among them until there are rows.
      expect(document.querySelectorAll('[data-ov-placeholder]')).toHaveLength(8);
      expect(document.querySelector('[data-ov-placeholder]')?.querySelectorAll('td')).toHaveLength(
        1,
      );
    });

    it("keeps the header's labelled commands, unavailable, and writes no line for them that would move the page", () => {
      const create = vi.fn();
      const commands = { primary: { id: 'create', label: 'Create item', onSelect: create } };
      const { container, rerender } = render(listed(source(), { commands }));
      const lane = () =>
        within(screen.getByRole('group', { name: 'Items commands' })).getAllByRole('button').length;
      const before = lane();
      rerender(listed(stale(), { commands }));
      expect(lane()).toBe(before);
      const button = screen.getByRole('button', { name: 'Create item' });
      expect(button).toHaveAttribute('aria-disabled', 'true');
      expect(button).toHaveAccessibleDescription(MAY_BE_OUT_OF_DATE);
      fireEvent.click(button);
      expect(create).not.toHaveBeenCalled();
      expect(container.querySelector('[data-ov-reason], [data-ov-meta]')).toBeNull();
      // Refresh is the person's.
      expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
        'aria-disabled',
      );

      rerender(listed(source(), { commands }));
      expect(screen.getByRole('button', { name: 'Create item' })).not.toHaveAttribute(
        'aria-disabled',
      );
    });

    it("opens the page's own row items and its extensions' unavailable, and runs none of them", () => {
      const edit = vi.fn();
      const rowMenu = vi.fn((row: Item): readonly MenuItem[] => [
        { kind: 'action', id: 'edit', label: `Edit ${row.name}`, onSelect: edit },
        {
          kind: 'submenu',
          id: 'more',
          label: 'More',
          items: [{ kind: 'action', id: 'copy', label: 'Copy', onSelect: edit }],
        },
      ]);
      const extendRowMenu = vi.fn((_row: Item, items: readonly MenuItem[]): readonly MenuItem[] => [
        ...items,
        { kind: 'action', id: 'restart', label: 'Restart', onSelect: edit },
      ]);
      const { rerender } = render(
        <MenuHost>
          <ListPage
            kind="filter-list"
            definition={{ ...DEFINITION, rowMenu }}
            source={source()}
            extendRowMenu={extendRowMenu}
          />
        </MenuHost>,
      );
      rerender(
        <MenuHost>
          <ListPage
            kind="filter-list"
            definition={{ ...DEFINITION, rowMenu }}
            source={stale()}
            extendRowMenu={extendRowMenu}
          />
        </MenuHost>,
      );
      fireEvent.contextMenu(screen.getByRole('cell', { name: 'alpha/core' }).closest('tr')!, {
        button: 2,
        clientX: 40,
        clientY: 60,
      });
      const items = within(screen.getByRole('menu')).getAllByRole('menuitem');
      expect(items.map((entry) => entry.getAttribute('aria-label'))).toEqual([
        'Edit alpha/core',
        'More',
        'Restart',
      ]);
      for (const entry of items) {
        expect(entry).toHaveAttribute('aria-disabled', 'true');
        fireEvent.click(entry);
      }

      expect(edit).not.toHaveBeenCalled();
    });

    it('closes an open menu that has nothing left once the rows are current again', () => {
      const rowMenu = (row: Item): readonly MenuItem[] =>
        row.node === 'Worker-09'
          ? []
          : [{ kind: 'action', id: 'edit', label: `Edit ${row.name}`, onSelect: vi.fn() }];
      const listed = (publication: ListFilterSource<Item>) => (
        <MenuHost>
          <ListPage
            kind="filter-list"
            definition={{ ...DEFINITION, rowMenu }}
            source={publication}
          />
        </MenuHost>
      );
      const { rerender } = render(listed(source()));
      rerender(listed(stale()));
      fireEvent.contextMenu(screen.getByRole('cell', { name: 'alpha/core' }).closest('tr')!, {
        button: 2,
        clientX: 40,
        clientY: 60,
      });
      expect(screen.getByRole('menu')).toBeVisible();

      rerender(
        listed(
          source(
            {},
            ITEMS.map((row) => ({ ...row, node: 'Worker-09' })),
          ),
        ),
      );
      expect(screen.queryByRole('menu')).toBeNull();
    });

    it('leaves the contextual menu alone on a page that has no row items of its own', () => {
      render(page(stale()));
      expect(document.querySelector('[data-ov-menu]')).toBeNull();
      expect(
        fireEvent.contextMenu(screen.getByRole('cell', { name: 'alpha/core' }).closest('tr')!, {
          button: 2,
        }),
      ).toBe(true);
      expect(screen.queryByRole('menu')).toBeNull();
    });

    it('reads nothing for a suggestion', () => {
      render(page(stale()));
      readNode.mockClear();
      openField('node');
      expect(readNode).not.toHaveBeenCalled();
      expect(names()).toHaveLength(5);
    });
  });

  describe('the mark, for a screen reader', () => {
    const said = () => screen.queryAllByText(MAY_BE_OUT_OF_DATE, { selector: '[role="status"]' });

    it("is said once, in the page's status, as the grace ends and the mark appears, and not before", () => {
      render(page(stale()));
      advance(STALE_GRACE_MS - 1);
      expect(said()).toHaveLength(0);
      advance(1);
      expect(mark()).toBeVisible();
      expect(said()).toHaveLength(1);
      advance(STALE_GRACE_MS * 3);
      expect(said()).toHaveLength(1);
    });

    it('is not said for a change that is current again within the grace, and is said again by the next stale period', () => {
      const { rerender } = render(page(source()));
      rerender(page(stale()));
      advance(STALE_GRACE_MS - 1);
      rerender(page(source()));
      advance(STALE_GRACE_MS * 2);
      expect(said()).toHaveLength(0);

      rerender(page(stale()));
      advance(STALE_GRACE_MS);
      expect(said()).toHaveLength(1);
      rerender(page(source()));
      expect(said()).toHaveLength(0);
      rerender(page(stale()));
      advance(STALE_GRACE_MS);
      expect(said()).toHaveLength(1);
    });

    it('leaves the refresh announcements first: the status says what the person asked, and the mark again after it', async () => {
      render(page({ ...stale(), refresh: async () => undefined }));
      advance(STALE_GRACE_MS);
      expect(said()).toHaveLength(1);
      press('Refresh Items');
      expect(said()).toHaveLength(0);
      expect(
        screen.getByText('Refreshing Items', { selector: '[role="status"]' }),
      ).toBeInTheDocument();
      await act(async () => {
        await vi.advanceTimersByTimeAsync(FELT_MS);
      });
      expect(said()).toHaveLength(1);
    });
  });

  it('is only loading when it has no rows to keep and no failure to show, and draws no mark: there is nothing out of date to point at', () => {
    render(page(stale([], { received: 'none', contextKey: 'pending' })));
    expect(screen.getByRole('status', { name: 'Loading Items' })).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
    // The table's own placeholder rows are the loading, not a stale page's rows.
    expect(document.querySelector('table[data-ov-loading]')).not.toBeNull();
    advance(STALE_GRACE_MS * 2);
    expect(screen.queryByRole('img', { name: /Items/ })).toBeNull();
    expect(screen.queryAllByText(/out of date/, { selector: '[role="status"]' })).toHaveLength(0);
  });

  it('keeps an empty reply as the empty state, with the mark after the grace: a skeleton would leave nothing to ask again of', () => {
    render(page(stale([])));
    expect(screen.queryByRole('status', { name: 'Loading Items' })).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    // Not "No Items": what is out of date proves no more than what was loaded.
    expect(screen.getByText('No Items loaded in the selected scope yet')).toBeVisible();
    expect(mark()).toBeNull();
    advance(STALE_GRACE_MS);
    expect(mark()).toBeVisible();
    expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
      'aria-disabled',
    );
  });

  it('does not put a skeleton over an empty list that goes stale and comes back, and keeps Refresh for the person while the source opens again', () => {
    const refreshItems = vi.fn(async () => undefined);
    const { rerender } = render(page({ ...source({}, []), refresh: refreshItems }));
    expect(screen.getByText('No Items')).toBeVisible();
    rerender(page({ ...stale([]), refreshing: true, refresh: refreshItems }));
    expect(screen.queryByRole('status', { name: 'Loading Items' })).toBeNull();
    expect(screen.getByText('No Items loaded in the selected scope yet')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
      'aria-disabled',
    );
    press('Refresh Items');
    expect(refreshItems).toHaveBeenCalledOnce();
    rerender(page({ ...source({}, []), refresh: refreshItems }));
    expect(screen.getByText('No Items')).toBeVisible();
  });

  it("lets the person ask again of a skeleton the source keeps stale: Refresh is held by neither Loading nor the source's refreshing", () => {
    const refreshItems = vi.fn(async () => undefined);
    render(
      page({
        ...stale([], { received: 'none', contextKey: 'pending' }),
        state: { kind: 'loading' },
        refreshing: true,
        refresh: refreshItems,
      }),
    );
    expect(screen.getByRole('status', { name: 'Loading Items' })).toBeInTheDocument();
    const refresh = screen.getByRole('button', { name: 'Refresh Items' });
    expect(refresh).not.toHaveAttribute('aria-disabled');
    fireEvent.click(refresh);
    expect(refreshItems).toHaveBeenCalledOnce();
  });

  it('leaves a failure as the page body when there are no rows to keep, with its Retry and no indicator added', () => {
    const retry = vi.fn();
    render(
      page({
        ...stale([]),
        state: { kind: 'failed', message: 'The cluster did not answer.', retry },
      }),
    );
    expect(screen.getByRole('alert')).toHaveTextContent('The cluster did not answer.');
    expect(screen.queryByText(/data is stale/)).toBeNull();
    press('Retry');
    expect(retry).toHaveBeenCalledOnce();
    advance(STALE_GRACE_MS);
    expect(screen.queryByRole('img', { name: /Items/ })).toBeNull();
    // The failure's Retry and Refresh are both the person's way to ask again.
    expect(screen.getByRole('button', { name: 'Refresh Items' })).not.toHaveAttribute(
      'aria-disabled',
    );
  });

  it('keeps no rows of another scope: the criteria saved in one are not applied in the other, stale or not', () => {
    const { rerender } = render(page(source()));
    openField('node');
    fireEvent.click(option('Node', 'Worker-01'));
    dismissPanel();
    expect(names()).toEqual(['alpha/core', 'beta/core']);

    rerender(
      <MenuHost>
        <ListPage
          kind="filter-list"
          definition={DEFINITION}
          ownerKey="another connection"
          source={stale([{ name: 'zeta', state: 'running', node: 'Worker-02' }], {
            contextKey: 'items/west',
          })}
        />
      </MenuHost>,
    );
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Saved filters belong to a different data scope',
    );
    expect(screen.queryByRole('table')).toBeNull();
    expect(screen.queryByText('zeta')).toBeNull();
  });
});

describe('a list opened for some of its rows', () => {
  const memoryOf = (): PageMemory => {
    let held: ReturnType<PageMemory['read']>;

    return {
      read: () => held,
      write: (next) => {
        held = next;
      },
    };
  };

  const page = (memory: PageMemory, asked: string | undefined) => (
    <ListPage
      kind="filter-list"
      definition={DEFINITION}
      source={source()}
      memory={memory}
      asked={asked}
    />
  );
  const asked = JSON.stringify({ state: ['failed', 'pending'] });

  it('opens narrowed to what was asked for, with the filter there to see and to clear, and stays cleared', () => {
    const memory = memoryOf();
    const view = render(page(memory, asked));
    expect(names()).toEqual(['beta/core', 'gamma/core', 'delta', 'epsilon/core']);
    expect(toolbar().textContent).toContain('Failed');
    fireEvent.click(screen.getByRole('button', { name: 'Clear search and filters' }));
    expect(names()).toHaveLength(5);
    view.unmount();
    // The page drawn again for the same place keeps what the person did.
    render(page(memory, asked));
    expect(names()).toHaveLength(5);
  });

  it('follows the list to another scope while the filter is the one the route asked for', () => {
    const memory = memoryOf();
    const scoped = (contextKey: string) => (
      <ListPage
        kind="filter-list"
        definition={DEFINITION}
        source={source({ contextKey })}
        memory={memory}
        asked={asked}
      />
    );
    const view = render(scoped('items/east'));
    view.rerender(scoped('items/west'));
    expect(screen.queryByText(/different data scope/)).toBeNull();
    expect(names()).toEqual(['beta/core', 'gamma/core', 'delta', 'epsilon/core']);
    // The page drawn again in that scope has it from its memory.
    view.unmount();
    const again = render(scoped('items/west'));
    expect(names()).toEqual(['beta/core', 'gamma/core', 'delta', 'epsilon/core']);
    // Cleared, it follows nowhere.
    fireEvent.click(screen.getByRole('button', { name: 'Clear search and filters' }));
    again.rerender(scoped('items/south'));
    expect(names()).toHaveLength(5);
  });

  it('takes values of a text field too, which are whatever the rows say', () => {
    render(page(memoryOf(), JSON.stringify({ node: ['Worker-01'] })));
    expect(names()).toEqual(['alpha/core', 'beta/core']);
  });

  it('asks nothing of a list for a field or a value it does not have, or for words that are no filter', () => {
    for (const wrong of [
      '{"nope":["x"]}',
      '{"state":["nope"]}',
      '{"labels":["a"]}',
      '{"state":[]}',
      'failed',
      '[1]',
    ]) {
      const view = render(page(memoryOf(), wrong));
      expect(names(), wrong).toHaveLength(5);
      view.unmount();
    }
  });
});

describe("a person's filter across the choices of one list", () => {
  const memoryOf = (): PageMemory => {
    let held: ReturnType<PageMemory['read']>;

    return {
      read: () => held,
      write: (next) => {
        held = next;
      },
    };
  };

  const page = (memory: PageMemory, contextKey: string, ownerKey: string, rows = ITEMS) => (
    <ListPage
      kind="filter-list"
      definition={DEFINITION}
      source={source({ contextKey }, rows)}
      ownerKey={ownerKey}
      memory={memory}
    />
  );
  const elsewhere = [
    { name: 'eta', state: 'running', node: 'Worker-07' },
    { name: 'theta', state: 'failed', node: 'Worker-07' },
  ];

  it('stays, with its search, when the choice of what is read changes, and matches nothing where nothing has its value', () => {
    const memory = memoryOf();
    const view = render(page(memory, 'east', 'items@one'));
    fireEvent.change(search(), { target: { value: 'core' } });
    fireEvent.keyDown(search(), { key: 'Enter' });
    expect(names()).toEqual(['alpha/core', 'beta/core', 'gamma/core', 'epsilon/core']);
    view.rerender(page(memory, 'west', 'items@one', elsewhere));
    expect(screen.queryByRole('alert')).toBeNull();
    expect(search()).toHaveProperty('value', 'core');
    expect(screen.queryByRole('row', { name: /theta/ })).toBeNull();
    // The page drawn again, as after a tab switch, holds it too.
    view.unmount();
    render(page(memory, 'south', 'items@one'));
    expect(search()).toHaveProperty('value', 'core');
    expect(names()).toEqual(['alpha/core', 'beta/core', 'gamma/core', 'epsilon/core']);
  });

  it("is not another connection's: the list of one is said to be of another data scope", () => {
    const memory = memoryOf();
    const view = render(page(memory, 'east', 'items@one'));
    fireEvent.change(search(), { target: { value: 'core' } });
    fireEvent.keyDown(search(), { key: 'Enter' });
    view.rerender(page(memory, 'east', 'items@two'));
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Saved filters belong to a different data scope',
    );
  });
});
