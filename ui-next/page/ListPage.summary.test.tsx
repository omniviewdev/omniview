import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  ListFilterDefinition,
  ListFilterSource,
  ListPageDefinition,
  ListSource,
  ListSummaryV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { ListPage } from './ListPage';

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

// The figures of a list (pages-summary): what the hook says its rows add up to, drawn by the page between its header and its toolbar. The page is plugin-agnostic, so the tests are too: invented items.

type Item = { readonly key: string; readonly name: string; readonly state: string };

const ITEMS: readonly Item[] = [
  { key: 'a', name: 'alpha', state: 'Running' },
  { key: 'b', name: 'beta', state: 'Running' },
  { key: 'c', name: 'gamma', state: 'Failed' },
];

const definition: ListPageDefinition<Item> = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: [
    { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => row.name },
  ],
  lines: 1,
  getRowKey: (row) => row.key,
  searchText: (row) => row.name,
};

const SUMMARY: ListSummaryV1 = {
  stats: [
    { label: 'Items', value: 3 },
    { label: 'Running', value: 2, tone: 'success' },
  ],
  bar: {
    label: 'Items by state',
    parts: [
      { label: 'Running', value: 2, tone: 'success' },
      { label: 'Failed', value: 1, tone: 'error' },
    ],
  },
};

const source = (over: Partial<ListSource<Item>> = {}): ListSource<Item> => ({
  state: { kind: 'ready' },
  rows: ITEMS,
  complete: true,
  refreshing: false,
  refresh: async () => undefined,
  ...over,
});

const summary = () => document.querySelector<HTMLElement>('[data-list-part="summary"]');
const coverage = () => document.querySelector('[data-list-part="summary-coverage"]')?.textContent;
/** Whether `first` comes before `second` in the document: the order a person reads and tabs in. */
const before = (first: Element, second: Element) =>
  (first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the summary of a list', () => {
  it('stands between the page header and the toolbar: the values, then the bar with its key', () => {
    render(<ListPage definition={definition} source={source()} summary={SUMMARY} />);

    const heading = screen.getByRole('heading', { level: 1, name: 'Items' });
    const values = screen.getByRole('group', { name: 'Items summary' });
    const bar = screen.getByRole('img', {
      name: 'Items by state: Running 2 (67%); Failed 1 (33%)',
    });
    const search = screen.getByRole('searchbox', { name: 'Search Items' });
    expect(before(heading, values)).toBe(true);
    expect(before(values, bar)).toBe(true);
    expect(before(bar, search)).toBe(true);
    expect(
      [...values.querySelectorAll('[data-ov-part="stat"]')].map((stat) => stat.textContent),
    ).toEqual(['Items3', 'Running2']);
    expect(
      within(summary() ?? document.body)
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(['Running2', 'Failed1']);
    // The whole set is here: nothing says the figures are of part of it.
    expect(coverage()).toBeUndefined();
  });

  it('says what the figures are of while the set is arriving: the rows loaded so far, in the words of the count', () => {
    const { rerender } = render(
      <ListPage definition={definition} source={source({ complete: false })} summary={SUMMARY} />,
    );
    expect(coverage()).toBe('Of the 3 Items loaded so far');

    rerender(
      <ListPage
        definition={definition}
        source={source({ complete: false, rows: ITEMS.slice(0, 1) })}
        summary={SUMMARY}
      />,
    );
    expect(coverage()).toBe('Of the 1 Item loaded so far');

    rerender(<ListPage definition={definition} source={source()} summary={SUMMARY} />);
    expect(coverage()).toBeUndefined();
  });

  it('is not drawn while nothing is loaded: its figures would be zeros nobody read', () => {
    render(
      <ListPage
        definition={definition}
        source={source({ state: { kind: 'loading' }, rows: [], complete: false })}
        summary={SUMMARY}
      />,
    );

    expect(summary()).toBeNull();
    expect(screen.getByRole('heading', { level: 1, name: 'Items' })).toBeInTheDocument();
  });

  it('leaves the header as it was when the hook answers no summary, or one with nothing in it', () => {
    const { rerender } = render(<ListPage definition={definition} source={source()} />);
    const top = () => document.querySelector('[data-ov-block="top"]');
    const alone = top()?.innerHTML;
    expect(summary()).toBeNull();

    rerender(
      <ListPage
        definition={definition}
        source={source()}
        summary={{ stats: [], bar: { label: 'Items by state', parts: [] } }}
      />,
    );
    expect(summary()).toBeNull();
    expect(top()?.innerHTML).toBe(alone);
  });

  it('says in its own place that it failed when it cannot be drawn, with a Retry, and the header, the toolbar, the rows and the footer stay', () => {
    const { container } = render(
      <ListPage
        definition={definition}
        source={source()}
        summary={{ stats: { length: 2 } } as unknown as ListSummaryV1}
      />,
    );

    expect(within(summary() ?? document.body).getByRole('alert')).toHaveTextContent(
      'The summary failed to display.',
    );
    expect(
      within(summary() ?? document.body).getByRole('button', { name: 'Retry' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 1, name: 'Items' })).toBeInTheDocument();
    expect(screen.getByRole('searchbox', { name: 'Search Items' })).toBeInTheDocument();
    expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(ITEMS.length + 1);
    expect(container.querySelector('[data-ov-part="footer"]')?.textContent).toContain('3');
    expect(
      vi
        .mocked(console.error)
        .mock.calls.some(([first]) =>
          String(first).includes('Items: its summary failed to render'),
        ),
    ).toBe(true);

    // Retry draws it again, and says it again while it still cannot be drawn.
    fireEvent.click(within(summary() ?? document.body).getByRole('button', { name: 'Retry' }));
    expect(within(summary() ?? document.body).getByRole('alert')).toHaveTextContent(
      'The summary failed to display.',
    );
  });

  it('is tried again by itself when the hook answers a summary that can be drawn', () => {
    const { rerender } = render(
      <ListPage
        definition={definition}
        source={source()}
        summary={{ bar: null } as unknown as ListSummaryV1}
      />,
    );
    expect(within(summary() ?? document.body).getByRole('alert')).toBeInTheDocument();

    rerender(<ListPage definition={definition} source={source()} summary={SUMMARY} />);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('group', { name: 'Items summary' })).toBeInTheDocument();
  });
});

describe('the summary of a structured list', () => {
  const filterDefinition: ListFilterDefinition<Item> = {
    title: 'Items',
    nouns: { one: 'Item', other: 'Items' },
    columns: [
      {
        id: 'name',
        header: 'Name',
        fit: 'flex',
        width: 160,
        text: (row) => row.name,
        cell: (row) => row.name,
      },
    ],
    lines: 1,
    getRowKey: (row) => row.key,
    searchText: (row) => row.name,
    filters: {
      primary: 'state',
      fields: [
        {
          id: 'state',
          label: 'State',
          kind: 'choice',
          read: (row) => row.state,
          options: [
            { value: 'Running', label: 'Running' },
            { value: 'Failed', label: 'Failed' },
          ],
        },
      ],
    },
  };
  const publication = (
    filtering: Partial<ListFilterSource<Item>['filtering']> = {},
  ): ListFilterSource<Item> => ({
    ...source(),
    filtering: {
      contextKey: 'items/north',
      access: 'readable',
      received: 'snapshot',
      enumeration: 'exhausted',
      ...filtering,
    },
  });
  const page = (filtering: Partial<ListFilterSource<Item>['filtering']> = {}) => (
    <ListPage
      kind="filter-list"
      definition={filterDefinition}
      source={publication(filtering)}
      summary={SUMMARY}
    />
  );

  it('is drawn from readable rows, of every row once the enumeration is exhausted and of the rows loaded so far until then', () => {
    const { rerender } = render(page());
    expect(screen.getByRole('group', { name: 'Items summary' })).toBeInTheDocument();
    expect(coverage()).toBeUndefined();

    rerender(page({ received: 'page', enumeration: 'partial' }));
    expect(coverage()).toBe('Of the 3 Items loaded so far');
  });

  it('is not drawn from rows that nothing vouches for', () => {
    render(page({ access: 'stale' }));

    expect(summary()).toBeNull();
  });
});
