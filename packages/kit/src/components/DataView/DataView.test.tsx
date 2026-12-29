import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { useState, type ComponentType, type ReactNode } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { focusEntry } from '../../shared/entry';
import { SearchField } from '../SearchField';
import type { CardGridContent } from '../CardGrid';
import type { CollectionFooterProps } from '../CollectionFooter';
import type { DataTableColumn } from '../DataTable';
import type { FormAction } from '../FormActions';
import { ResourceCard } from '../ResourceCard';
import { DataView, type DataViewProps, type DataViewState } from './DataView';
import * as examples from './DataView.examples';
import { EmptyBody } from './states';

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

type Item = { readonly key: string; readonly name: string; readonly status: string };
const ITEMS: readonly Item[] = [
  { key: 'a', name: 'orders-api', status: 'Running' },
  { key: 'b', name: 'orders-db', status: 'Failed' },
  { key: 'c', name: 'orders-queue', status: 'Running' },
];

const columns: ReadonlyArray<DataTableColumn<Item>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    cell: (row) => row.name,
    text: (row) => row.name,
    sortKey: (row) => row.name,
  },
  {
    id: 'status',
    header: 'Status',
    fit: 'fixed',
    width: 120,
    cell: (row) => row.status,
    sortKey: (row) => row.status,
  },
];

const FILTERS = {
  label: 'Item state',
  total: 3,
  filters: [
    { id: 'running', label: 'Running', count: 2, tone: 'success' as const },
    { id: 'failed', label: 'Failed', count: 1, tone: 'error' as const },
  ],
  selected: null,
  onSelect: () => undefined,
};
const FOOTER = {
  shown: 3,
  total: { kind: 'exact' as const, value: 3 },
  noun: 'item',
  plural: 'items',
};

const view = (props: Partial<Extract<DataViewProps<Item>, { readonly table: unknown }>> = {}) => (
  <DataView<Item>
    label="Items"
    header={<h1>Items</h1>}
    quickFilters={FILTERS}
    toolbar={
      <div role="group" aria-label="Tools">
        <input aria-label="Search items" />
      </div>
    }
    table={{ rows: ITEMS, getRowKey: (row) => row.key, columns }}
    footer={FOOTER}
    {...props}
  />
);

const root = (container: HTMLElement) => container.firstElementChild as HTMLElement;

describe('DataView, the composition (design 12 section 5)', () => {
  it('waits through a placeholder, prefers toolbar search and otherwise enters the collection', () => {
    const { container, rerender } = render(view({ state: { kind: 'loading' }, toolbar: null }));
    expect(focusEntry(container)).toBe(false);
    rerender(
      view({
        toolbar: <SearchField label="Find items" value="" onValueChange={() => undefined} />,
      }),
    );
    focusEntry(container);
    expect(document.activeElement).toBe(screen.getByRole('searchbox'));
    rerender(view({ toolbar: <input aria-label="Rename" /> }));
    focusEntry(container);
    expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Items' }));
    expect(
      screen.getByRole('region', { name: 'Items' }).hasAttribute('data-ov-scroll-region'),
    ).toBe(true);
  });

  it('keeps the header, quick filters, toolbar, table and footer in reading and keyboard order', () => {
    const { container } = render(view());
    const order = [
      screen.getByRole('heading', { name: 'Items' }),
      screen.getByRole('group', { name: 'Item state' }),
      screen.getByRole('group', { name: 'Tools' }),
      screen.getByRole('region', { name: 'Items' }),
      screen.getByRole('status'),
    ];
    let previous: HTMLElement | undefined;
    for (const element of order) {
      if (previous !== undefined) {
        expect(
          previous.compareDocumentPosition(element) & Node.DOCUMENT_POSITION_FOLLOWING,
        ).toBeTruthy();
      }

      previous = element;
    }

    expect(root(container).getAttribute('data-ov-state')).toBe('ready');
  });

  it("passes the data attributes of its table on to the table's region", () => {
    render(
      view({
        table: { rows: ITEMS, getRowKey: (row) => row.key, columns, lines: 1, 'data-mark': 'rows' },
      }),
    );
    expect(screen.getByRole('region', { name: 'Items' }).getAttribute('data-mark')).toBe('rows');
  });

  it('is three rows: what is fixed above, the one body that takes what is left, and the footer', () => {
    const { container } = render(view());
    const parts = [...root(container).children].map((child) => child.getAttribute('data-ov-part'));
    expect(parts).toEqual(['header', 'body', 'footer']);
  });

  it('draws only what it is given: no header, no strip and no toolbar leave no empty band', () => {
    const { container } = render(
      view({ header: undefined, quickFilters: undefined, toolbar: undefined }),
    );
    expect(container.querySelector('[data-ov-part="header"]')).toBeNull();
    expect(
      [...root(container).children].map((child) => child.getAttribute('data-ov-part')),
    ).toEqual(['body', 'footer']);
  });

  it('leaves no controls band when both slots render null', () => {
    const { container } = render(view({ header: null, quickFilters: undefined, toolbar: null }));
    expect(container.querySelector('[data-ov-part="header"]')).toBeNull();
  });

  it('keeps search focus when a filter leaves no matching rows', () => {
    const { rerender } = render(view());
    const search = screen.getByRole('textbox', { name: 'Search items' });
    search.focus();
    rerender(
      view({ quickFilters: { ...FILTERS, selected: 'failed' }, state: { kind: 'no-match' } }),
    );
    expect(screen.getByRole('button', { name: 'Failed 1' }).getAttribute('aria-pressed')).toBe(
      'true',
    );
    expect(document.activeElement).toBe(search);
  });

  it('keeps the quick filters and toolbar adjacent after the title, including when their shared line wraps', () => {
    const { container } = render(view());
    const blocks = [...container.querySelectorAll('[data-ov-part="header"] > [data-ov-block]')].map(
      (block) => block.getAttribute('data-ov-block'),
    );
    expect(blocks).toEqual(['top', 'filters', 'toolbar']);
  });

  it('shows the strip as the quick filters of the collection, and reports what is chosen', () => {
    const onSelect = vi.fn();
    render(view({ quickFilters: { ...FILTERS, onSelect } }));
    fireEvent.click(screen.getByRole('button', { name: 'Failed 1' }));
    expect(onSelect).toHaveBeenCalledWith('failed');
    expect(screen.getByRole('button', { name: 'All 3' }).getAttribute('aria-pressed')).toBe('true');
  });

  it("draws the footer as the collection's count, in its own wording", () => {
    const { rerender } = render(view());
    expect(screen.getByRole('status').textContent).toBe('3 items');
    rerender(view({ footer: { ...FOOTER, shown: 1 } }));
    expect(screen.getByRole('status').textContent).toBe('1 of 3 items');
    rerender(
      view({ footer: { shown: 3, total: { kind: 'unknown' }, noun: 'item', plural: 'items' } }),
    );
    expect(screen.getByRole('status').textContent).toBe('3 items loaded');
  });

  it('does not claim an unreceived count and can explain a loaded no-match or a blocked collection', () => {
    const recover = vi.fn();
    const { rerender } = render(view({ state: { kind: 'loading' }, hideFooter: true }));
    expect(screen.getByRole('status', { name: 'Loading Items' })).toBeTruthy();
    expect(screen.queryByText('3 items')).toBeNull();

    rerender(
      view({
        state: { kind: 'no-match', title: 'No matches among loaded items' },
        footer: { ...FOOTER, shown: 0, total: { kind: 'unknown', loaded: 3 } },
      }),
    );
    expect(screen.getByText('No matches among loaded items')).toBeTruthy();
    expect(screen.getByText('0 shown · 3 loaded')).toBeTruthy();

    rerender(
      view({
        state: {
          kind: 'error',
          title: 'Saved filters cannot be applied',
          action: { label: 'Clear saved filters', onSelect: recover },
        },
      }),
    );
    const alert = screen.getByRole('alert');
    expect(within(alert).getByText('Saved filters cannot be applied')).toBeTruthy();
    fireEvent.click(within(alert).getByRole('button', { name: 'Clear saved filters' }));
    expect(recover).toHaveBeenCalledTimes(1);
    expect(screen.queryByText('3 items')).toBeNull();
  });

  it('passes data attributes to its root and nothing else', () => {
    const { container } = render(view({ 'data-testid': 'collection' }));
    expect(screen.getByTestId('collection')).toBe(root(container));
  });

  it('passes the data attributes of its quick filters to the strip, and nothing else of what a caller adds to them', () => {
    // A caller in plain JavaScript (or a cast) can hand the strip more than its type says: only `data-*` reaches the element.
    const loose: Record<string, unknown> = {
      ...FILTERS,
      'data-testid': 'strip',
      id: 'not-an-attribute-of-a-part',
    };
    render(view({ quickFilters: loose as unknown as typeof FILTERS }));

    expect(screen.getByTestId('strip')).toBe(screen.getByRole('group', { name: 'Item state' }));
    expect(screen.getByTestId('strip').hasAttribute('id')).toBe(false);
  });
});

describe('DataView, the rows', () => {
  it('names its one scroll region by the collection: the table is that region', () => {
    render(view());
    const region = screen.getByRole('region', { name: 'Items' });
    expect(within(region).getByRole('table')).toBeTruthy();
    expect(screen.getAllByRole('region')).toHaveLength(1);
  });

  it('draws the rows it is given, with the columns it is given', () => {
    render(view());
    expect(
      within(screen.getByRole('table'))
        .getAllByRole('columnheader')
        .map((header) => header.textContent),
    ).toEqual(['Name', 'Status']);
    expect(
      within(screen.getByRole('table'))
        .getAllByRole('row')
        .slice(1)
        .map((row) => within(row).getAllByRole('cell')[0]?.textContent),
    ).toEqual(['orders-api', 'orders-db', 'orders-queue']);
  });

  it('hands the table its own props: sorting, activation, line count, selection, immutability and a bounded height', () => {
    const onSortChange = vi.fn();
    const onRowActivate = vi.fn();
    const onToggle = vi.fn();
    const { container } = render(
      view({
        table: {
          rows: ITEMS,
          getRowKey: (row) => row.key,
          columns,
          lines: 2,
          sort: { column: 'name', direction: 'ascending' },
          onSortChange,
          onRowActivate,
          rowsAreImmutable: true,
          maxHeight: 320,
          selection: { selected: new Set(['b']), onToggle, label: (row) => `Select ${row.name}` },
        },
      }),
    );
    expect(screen.getByRole('region', { name: 'Items' }).getAttribute('data-ov-lines')).toBe('2');
    expect(screen.getByRole('columnheader', { name: 'Name' }).getAttribute('aria-sort')).toBe(
      'ascending',
    );
    fireEvent.click(
      within(screen.getByRole('columnheader', { name: 'Status' })).getByRole('button'),
    );
    expect(onSortChange).toHaveBeenCalledWith({ column: 'status', direction: 'ascending' });
    expect(
      screen.getByRole('checkbox', { name: 'Select orders-db' }).getAttribute('aria-checked') ??
        (screen.getByRole<HTMLInputElement>('checkbox', { name: 'Select orders-db' }).checked
          ? 'true'
          : 'false'),
    ).toBe('true');
    fireEvent.click(screen.getByText('orders-api'));
    expect(onRowActivate).toHaveBeenCalledTimes(1);
    expect(container.querySelector('[role="region"]')?.getAttribute('style')).toContain(
      '--_max-height: 320px',
    );
  });
});

describe('DataView, loading (design 13 ES2, plan 1.4)', () => {
  const loading = () =>
    render(
      view({
        state: { kind: 'loading' },
        footer: { shown: 0, total: { kind: 'unknown' }, noun: 'item', plural: 'items' },
      }),
    );

  it('keeps the header, the strip, the toolbar, the footer and the table header, and puts the placeholder rows where the rows will be', () => {
    loading();
    expect(screen.getByRole('heading', { name: 'Items' })).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Item state' })).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Tools' })).toBeTruthy();
    expect(screen.getByText('0 items loaded')).toBeTruthy();
    expect(screen.getAllByRole('columnheader').map((head) => head.textContent)).toEqual([
      'Name',
      'Status',
    ]);
  });

  it('is a busy status named for what loads, in the one named region of the view', () => {
    loading();
    const status = screen.getByRole('status', { name: 'Loading Items' });
    const region = screen.getByRole('region', { name: 'Items' });
    expect(status.getAttribute('aria-busy')).toBe('true');
    expect(region.getAttribute('tabindex')).toBe('0');
    expect(region.contains(status)).toBe(true);
    expect(screen.getAllByRole('region')).toHaveLength(1);
  });

  it('draws eight placeholder rows, one bar for each column, inside the table', () => {
    const { container } = loading();
    const rows = container.querySelectorAll('table [data-ov-placeholder]');
    expect(rows).toHaveLength(8);
    for (const row of rows) {
      expect(row.querySelectorAll('td > span')).toHaveLength(2);
    }
  });

  it('counts the selection column when the table has one', () => {
    const { container } = render(
      view({
        state: { kind: 'loading' },
        table: {
          rows: [],
          getRowKey: (row) => row.key,
          columns,
          selection: { selected: new Set(), onToggle: () => undefined, label: (row) => row.name },
        },
      }),
    );
    expect(container.querySelector('[data-ov-placeholder]')?.children).toHaveLength(3);
  });

  it('draws the same bars every time: a placeholder is static, never a shimmer', () => {
    const first = loading();
    const widths = [
      ...first.container.querySelectorAll<HTMLElement>('[data-ov-placeholder] > td > span'),
    ].map((bar) => bar.getAttribute('style'));
    first.unmount();
    const second = loading();
    expect(
      [...second.container.querySelectorAll<HTMLElement>('[data-ov-placeholder] > td > span')].map(
        (bar) => bar.getAttribute('style'),
      ),
    ).toEqual(widths);
    // The mock's widths: 40 + ((row x 37 + column x 53) mod 51) percent.
    expect(widths[0]).toBe('--_w: 40%;');
  });
});

describe('DataView, the footer while it loads', () => {
  it('is a lane without a count when the footer is withheld, so the pane keeps its height when the count arrives', () => {
    const { container, rerender } = render(view({ state: { kind: 'loading' }, hideFooter: true }));
    const lane = container.querySelector('[data-ov-part="footer"]');
    expect(lane).not.toBeNull();
    expect(lane?.textContent).toBe('');
    expect(container.querySelector('[data-ov-footless]')).toBeNull();
    rerender(view({ hideFooter: true }));
    expect(container.querySelector('[data-ov-part="footer"]')).toBeNull();
    expect(container.querySelector('[data-ov-footless]')).not.toBeNull();
  });
});

describe('DataView, one table through loading and ready', () => {
  it('keeps the table region and its sort button when the rows arrive, so a focus on them survives', () => {
    const { rerender } = render(view({ state: { kind: 'loading' } }));
    const region = screen.getByRole('region', { name: 'Items' });
    rerender(view());
    expect(screen.getByRole('region', { name: 'Items' })).toBe(region);
  });

  it("forwards the table's own pending to a table that is ready", () => {
    const { container } = render(
      view({ table: { rows: [], getRowKey: (row) => row.key, columns, pending: true } }),
    );
    expect(container.querySelector('[data-ov-collection-body]')).toBeNull();
    expect(container.querySelectorAll('[data-ov-placeholder]').length).toBeGreaterThan(0);
  });
});

describe('DataView, empty and filtered-empty (design 13 ES1, ES2, E9)', () => {
  it('keeps the table header and says one line: No items', () => {
    render(
      view({
        state: { kind: 'empty' },
        footer: { shown: 0, total: { kind: 'exact', value: 0 }, noun: 'item', plural: 'items' },
      }),
    );
    expect(
      within(screen.getByRole('table'))
        .getAllByRole('columnheader')
        .map((header) => header.textContent),
    ).toEqual(['Name', 'Status']);
    expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(1);
    expect(screen.getByText('No Items')).toBeTruthy();
    expect(screen.getByText('0 items')).toBeTruthy();
  });

  it('says "No Items match" when a search or a filter hid every item, and the count says how many there were', () => {
    render(
      view({
        state: { kind: 'no-match' },
        footer: { shown: 0, total: { kind: 'exact', value: 24 }, noun: 'item', plural: 'items' },
      }),
    );
    expect(screen.getByText('No Items match')).toBeTruthy();
    expect(screen.getByText('0 of 24 items')).toBeTruthy();
    expect(within(screen.getByRole('table')).getAllByRole('columnheader')).toHaveLength(2);
  });

  it('draws no Clear filters of its own: the toolbar supplies the one (E9)', () => {
    render(view({ state: { kind: 'no-match' } }));
    expect(screen.queryByRole('button', { name: /clear/i })).toBeNull();
  });

  it('says a hint under the empty line when it is given one', () => {
    render(view({ state: { kind: 'empty', hint: 'Items appear here when they are created.' } }));
    expect(screen.getByText('Items appear here when they are created.')).toBeTruthy();
  });

  it('offers the one action that leads out of an empty collection, in the line under the hint, and calls it', () => {
    const onSelect = vi.fn();
    render(
      view({
        state: {
          kind: 'empty',
          hint: 'Items appear here when they are created.',
          action: { label: 'Open settings', icon: 'settings', onSelect },
        },
      }),
    );
    const line = screen.getByText('No Items').closest<HTMLElement>('[role="status"]')!;
    const action = within(line).getByRole('button', { name: 'Open settings' });
    expect(line.textContent).toBe('No ItemsItems appear here when they are created.Open settings');
    expect(action.querySelector('svg')).not.toBeNull();
    fireEvent.click(action);
    expect(onSelect).toHaveBeenCalledTimes(1);
  });

  it('draws the action alone in the body for cards, where there is no table header', () => {
    render(
      cardsView({
        state: { kind: 'empty', action: { label: 'Open settings', onSelect: () => undefined } },
      }),
    );
    expect(
      within(screen.getByRole('region', { name: 'Items' })).getByRole('button', {
        name: 'Open settings',
      }),
    ).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('says what a form action says: a command that cannot run stays in the Tab order with its reason and is not called, and a busy one says so', () => {
    const onSelect = vi.fn();
    const action = (more: Partial<FormAction>): DataViewState => ({
      kind: 'empty',
      action: { label: 'Open settings', onSelect, ...more },
    });
    const { rerender } = render(
      view({ state: action({ disabledReason: 'This window has no settings.' }) }),
    );
    const blocked = screen.getByRole('button', {
      name: 'Open settings',
      description: 'This window has no settings.',
    });
    expect(blocked.getAttribute('aria-disabled')).toBe('true');
    expect(blocked).toHaveProperty('disabled', false);
    fireEvent.click(blocked);
    expect(onSelect).not.toHaveBeenCalled();
    rerender(view({ state: action({ busy: true }) }));
    expect(screen.getByRole('button', { name: 'Open settings' }).getAttribute('aria-busy')).toBe(
      'true',
    );
  });

  it('draws no action without one, and none for a search that matched nothing', () => {
    const { rerender } = render(view({ state: { kind: 'empty', hint: 'Nothing here.' } }));
    const line = (title: string) =>
      screen.getByText(title).closest<HTMLElement>('[role="status"]')!;
    expect(within(line('No Items')).queryByRole('button')).toBeNull();
    rerender(view({ state: { kind: 'no-match' } }));
    expect(within(line('No Items match')).queryByRole('button')).toBeNull();
  });

  it('draws the glyph of what runs, and not that of a search, where what will fill it is under way', () => {
    const { container, rerender } = render(<EmptyBody title="Logging in" busy />);
    expect(container.querySelector('[data-ov-status-glyph]')).not.toBeNull();
    expect(container.querySelector('[data-ov-glyph="search-x"]')).toBeNull();
    rerender(<EmptyBody title="No Items" />);
    expect(container.querySelector('[data-ov-status-glyph]')).toBeNull();
    expect(container.querySelector('[data-ov-glyph="search-x"]')).not.toBeNull();
  });

  it('announces the line, politely: it appears in answer to a search', () => {
    render(view({ state: { kind: 'no-match' } }));
    const line = screen.getByText('No Items match').closest('[role="status"]');
    expect(line).not.toBeNull();
    expect(screen.getAllByRole('status')).toHaveLength(2);
  });

  it('shows rows for no row it is given: a state wins over the rows', () => {
    render(view({ state: { kind: 'empty' } }));
    expect(screen.queryByText('orders-api')).toBeNull();
  });

  it('keeps the table as the one named region of the view', () => {
    render(view({ state: { kind: 'no-match' } }));
    expect(screen.getAllByRole('region')).toHaveLength(1);
    expect(screen.getByRole('region', { name: 'Items' }).contains(screen.getByRole('table'))).toBe(
      true,
    );
  });
});

describe('DataView, a strip narrowed elsewhere', () => {
  const pressed = () =>
    within(screen.getByRole('group', { name: 'Item state' }))
      .getAllByRole('button')
      .filter((button) => button.getAttribute('aria-pressed') === 'true')
      .map((button) => button.textContent);

  it('hands the strip its narrowing: no chip is pressed, a chosen filter still is, and All is again without it', () => {
    const { rerender } = render(view({ quickFilters: { ...FILTERS, narrowed: true } }));
    expect(pressed()).toEqual([]);
    rerender(view({ quickFilters: { ...FILTERS, narrowed: true, selected: 'failed' } }));
    expect(pressed()).toEqual(['Failed 1']);
    rerender(view({ quickFilters: FILTERS }));
    expect(pressed()).toEqual(['All 3']);
  });
});

const APPLIED_LABELS = [
  ['folder', 'Folder: Payments'],
  ['search', 'Search: api'],
  ['platform', 'Platform: Cloud A'],
] as const;
const appliedItems = (onRemove: (id: string) => void = () => undefined) =>
  APPLIED_LABELS.map(([id, label]) => ({
    id,
    label,
    onRemove: () => {
      onRemove(id);
    },
  }));

/** A caller that keeps the filters in force and takes one off when its chip says so. `selected` is the strip's choice: a prop that changes, so that the view is rendered again without a filter changing. */
function Narrowing({
  toolbar,
  selected = null,
  state,
}: {
  readonly toolbar?: ReactNode;
  readonly selected?: string | null;
  readonly state?: DataViewState;
}) {
  const [ids, setIds] = useState<readonly string[]>(APPLIED_LABELS.map(([id]) => id));
  const items = appliedItems((id) => {
    setIds((current) => current.filter((candidate) => candidate !== id));
  }).filter((item) => ids.includes(item.id));
  return view({
    ...(toolbar === undefined ? {} : { toolbar }),
    ...(state === undefined ? {} : { state }),
    quickFilters: { ...FILTERS, selected },
    applied: {
      items,
      onClear: () => {
        setIds([]);
      },
    },
  });
}

describe('DataView, the filters in force', () => {
  const group = () => screen.getByRole('group', { name: 'Applied filters' });

  it('draws a removable chip for each, in a named group on a line of its own after the toolbar', () => {
    const { container } = render(view({ applied: { items: appliedItems() } }));
    expect(
      within(group())
        .getAllByRole('button')
        .map((button) => button.getAttribute('aria-label')),
    ).toEqual(['Remove Folder: Payments', 'Remove Search: api', 'Remove Platform: Cloud A']);
    expect(group().textContent).toBe('Folder: PaymentsSearch: apiPlatform: Cloud A');
    expect(
      [...container.querySelectorAll('[data-ov-part="header"] > [data-ov-block]')].map((block) =>
        block.getAttribute('data-ov-block'),
      ),
    ).toEqual(['top', 'filters', 'toolbar', 'applied']);
    expect(
      screen.getByRole('group', { name: 'Tools' }).compareDocumentPosition(group()) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it('draws no row for no filter, and no empty band when the row is all the header holds', () => {
    const { container, rerender } = render(
      view({ applied: { items: [], onClear: () => undefined } }),
    );
    expect(container.querySelector('[data-ov-block="applied"]')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
    rerender(
      view({
        header: undefined,
        quickFilters: undefined,
        toolbar: undefined,
        applied: { items: [] },
      }),
    );
    expect(container.querySelector('[data-ov-part="header"]')).toBeNull();
    rerender(
      view({
        header: undefined,
        quickFilters: undefined,
        toolbar: undefined,
        applied: { items: appliedItems() },
      }),
    );
    expect(
      container.querySelector('[data-ov-part="header"] > [data-ov-block="applied"]'),
    ).not.toBeNull();
  });

  it('takes one filter off for a press on its Remove, and only that one', () => {
    const onRemove = vi.fn();
    render(view({ applied: { items: appliedItems(onRemove) } }));
    fireEvent.click(screen.getByRole('button', { name: 'Remove Search: api' }));
    expect(onRemove.mock.calls).toEqual([['search']]);
  });

  it('offers the clear command only when there is one to call, under its own name when it has one', () => {
    const onClear = vi.fn();
    const { rerender } = render(view({ applied: { items: appliedItems() } }));
    expect(screen.queryByRole('button', { name: /clear/i })).toBeNull();
    rerender(view({ applied: { items: appliedItems(), onClear } }));
    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(onClear).toHaveBeenCalledTimes(1);
    rerender(view({ applied: { items: appliedItems(), onClear, clearLabel: 'Reset' } }));
    expect(screen.getByRole('button', { name: 'Reset' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull();
  });

  it('is one Tab stop for the chips, and the clear command is another', () => {
    render(view({ applied: { items: appliedItems(), onClear: () => undefined } }));
    const chips = group();
    const clear = screen.getByRole('button', { name: 'Clear filters' });
    expect(
      within(chips)
        .getAllByRole('button')
        .map((button) => button.getAttribute('tabindex')),
    ).toEqual(['0', '-1', '-1']);
    expect(clear.getAttribute('tabindex')).toBe('0');
    expect(chips.compareDocumentPosition(clear) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  describe('the focus goes with the control that held it, and never to the document', () => {
    const SEARCH_LANE = (
      <div role="group" aria-label="Tools">
        <button type="button">Sort</button>
        <input type="search" aria-label="Search items" />
      </div>
    );
    const search = () => screen.getByRole('searchbox', { name: 'Search items' });
    const remove = (label: string) => screen.getByRole('button', { name: `Remove ${label}` });
    // What a keyboard does: the control has the focus when it is pressed.
    const press = (control: HTMLElement) => {
      act(() => {
        control.focus();
      });
      fireEvent.click(control);
    };

    // A caller that takes the first chip off later than the press: `finish` is the end of that wait.
    let finish = () => undefined;
    function Slow({ selected = null }: { readonly selected?: string | null }) {
      const [gone, setGone] = useState(false);
      const items = appliedItems((id) => {
        if (id === 'folder') {
          finish = () => {
            setGone(true);
          };
        }
      }).filter((item) => !(gone && item.id === 'folder'));
      return view({
        toolbar: SEARCH_LANE,
        quickFilters: { ...FILTERS, selected },
        applied: { items },
      });
    }

    it('moves to the Remove of the chip that took the place of the one taken off', () => {
      render(<Narrowing toolbar={SEARCH_LANE} />);
      press(remove('Folder: Payments'));
      expect(document.activeElement).toBe(remove('Search: api'));
    });

    it('moves to the chip before it when the last one is taken off', () => {
      render(<Narrowing toolbar={SEARCH_LANE} />);
      press(remove('Platform: Cloud A'));
      expect(document.activeElement).toBe(remove('Search: api'));
    });

    it('moves to the chip that took the place of one taken off from the middle', () => {
      render(<Narrowing toolbar={SEARCH_LANE} />);
      press(remove('Search: api'));
      expect(document.activeElement).toBe(remove('Platform: Cloud A'));
    });

    it('moves to the search of the toolbar when no chip is left: the search, and not the first control of the lane', () => {
      render(<Narrowing toolbar={SEARCH_LANE} />);
      press(remove('Folder: Payments'));
      press(remove('Search: api'));
      press(remove('Platform: Cloud A'));
      expect(screen.queryByRole('group', { name: 'Applied filters' })).toBeNull();
      expect(document.activeElement).toBe(search());
    });

    it('moves to the first control of a toolbar that has no search', () => {
      render(
        <Narrowing
          toolbar={
            <div role="group" aria-label="Tools">
              <button type="button">Sort</button>
            </div>
          }
        />,
      );
      press(remove('Folder: Payments'));
      press(remove('Search: api'));
      press(remove('Platform: Cloud A'));
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Sort' }));
    });

    it('moves from the clear command to the search it clears', () => {
      render(<Narrowing toolbar={SEARCH_LANE} />);
      press(screen.getByRole('button', { name: 'Clear filters' }));
      expect(screen.queryByRole('group', { name: 'Applied filters' })).toBeNull();
      expect(document.activeElement).toBe(search());
    });

    describe('with no toolbar, to the region of the rows', () => {
      const takeAll = () => {
        press(remove('Folder: Payments'));
        press(remove('Search: api'));
        press(remove('Platform: Cloud A'));
      };

      it('moves to the table region when the last chip is taken off', () => {
        render(<Narrowing toolbar={null} />);
        takeAll();
        expect(screen.queryByRole('group', { name: 'Applied filters' })).toBeNull();
        expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Items' }));
        expect(document.activeElement?.contains(screen.getByRole('table'))).toBe(true);
      });

      it('moves to the table region from the clear command', () => {
        render(<Narrowing toolbar={null} />);
        press(screen.getByRole('button', { name: 'Clear filters' }));
        expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Items' }));
      });

      it('moves to the body when it is the region, as with no table to be one', () => {
        render(<Narrowing toolbar={null} state={{ kind: 'loading' }} />);
        press(screen.getByRole('button', { name: 'Clear filters' }));
        expect(document.activeElement).toBe(screen.getByRole('region', { name: 'Items' }));
      });
    });

    it('moves nothing for a press that did not focus the control, as a pointer does in WebKit', () => {
      render(<Narrowing toolbar={SEARCH_LANE} />);
      act(() => {
        search().focus();
      });
      fireEvent.click(remove('Search: api'));
      expect(document.activeElement).toBe(search());
    });

    it('leaves the focus where it is while the chip does not go', () => {
      render(view({ toolbar: SEARCH_LANE, applied: { items: appliedItems() } }));
      press(remove('Folder: Payments'));
      expect(document.activeElement).toBe(remove('Folder: Payments'));
    });

    it('hands it on once: with the focus gone from the page, a later render does not pull it to a chip', () => {
      const { rerender } = render(<Narrowing toolbar={SEARCH_LANE} />);
      press(remove('Folder: Payments'));
      act(() => {
        remove('Search: api').blur();
      });
      rerender(<Narrowing toolbar={SEARCH_LANE} selected="running" />);
      expect(document.activeElement).toBe(document.body);
    });

    it('hands it on when the chip goes later, after other renders: the press waits for it', () => {
      const { rerender } = render(<Slow />);
      press(remove('Folder: Payments'));
      rerender(<Slow selected="running" />);
      expect(document.activeElement).toBe(remove('Folder: Payments'));
      act(() => {
        finish();
      });
      expect(document.activeElement).toBe(remove('Search: api'));
    });

    it('does not take the focus from where the person went while the chip was still there', () => {
      render(<Slow />);
      press(remove('Folder: Payments'));
      act(() => {
        search().focus();
      });
      act(() => {
        finish();
      });
      expect(document.activeElement).toBe(search());
    });
  });
});

describe('DataView, a failure with no rows (design 15 5.8, 17 K18)', () => {
  const failed = (onRetry?: () => void, message?: string) =>
    render(view({ state: { kind: 'error', onRetry, message } }));

  it('is one notice in place of the rows, an alert, that says what could not be loaded and why', () => {
    failed(undefined, 'The server did not answer.');
    const alert = screen.getByRole('alert');
    expect(within(alert).getByText("Couldn't load Items")).toBeTruthy();
    expect(within(alert).getByText('The server did not answer.')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('offers one Retry when there is a way to try again, and calls it', () => {
    const onRetry = vi.fn();
    failed(onRetry);
    const retry = screen.getByRole('button', { name: 'Retry' });
    expect(within(screen.getByRole('alert')).getByRole('button', { name: 'Retry' })).toBe(retry);
    fireEvent.click(retry);
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it('offers no Retry when there is nothing to retry with: a button that does nothing is a stub', () => {
    failed();
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  });

  it('keeps its footer for a selection the caller still holds, so that it can be counted and cleared, and loses it with the selection', () => {
    const onClear = vi.fn();
    const failed = { kind: 'error', message: 'The server did not answer.' } as const;
    const { container, rerender } = render(
      view({ state: failed, footer: { ...FOOTER, selection: { count: 2, onClear } } }),
    );
    const footer = container.querySelector<HTMLElement>('[data-ov-part="footer"]');
    expect(footer).not.toBeNull();
    expect(within(footer!).getByText('2 selected')).toBeTruthy();
    expect(root(container).hasAttribute('data-ov-footless')).toBe(false);
    fireEvent.click(within(footer!).getByRole('button', { name: 'Clear selection' }));
    expect(onClear).toHaveBeenCalledOnce();
    rerender(view({ state: failed, footer: { ...FOOTER, selection: { count: 0, onClear } } }));
    expect(container.querySelector('[data-ov-part="footer"]')).toBeNull();
    expect(root(container).hasAttribute('data-ov-footless')).toBe(true);
    rerender(
      view({
        hideFooter: true,
        footer: { ...FOOTER, withoutCount: true, selection: { count: 1, onClear } },
      }),
    );
    expect(container.querySelector('[data-ov-part="footer"]')?.textContent).toContain('1 selected');
  });

  it('hands the focus on when the footer leaves with the selection it held, from the pane that drew it', () => {
    const onFocusLost = vi.fn();
    const failed = { kind: 'error', message: 'The server did not answer.' } as const;
    const held = (count: number) =>
      view({
        state: failed,
        footer: { ...FOOTER, selection: { count, onClear: vi.fn(), onFocusLost } },
      });
    const { container, rerender } = render(held(2));
    screen.getByRole('button', { name: 'Clear selection' }).focus();
    rerender(held(0));
    expect(container.querySelector('[data-ov-part="footer"]')).toBeNull();
    expect(onFocusLost).toHaveBeenCalledExactlyOnceWith(root(container));

    // The caller may end the selection by dropping `selection` altogether: the callback of the selection that was held still answers.
    rerender(held(2));
    screen.getByRole('button', { name: 'Clear selection' }).focus();
    rerender(view({ state: failed }));
    expect(onFocusLost).toHaveBeenCalledTimes(2);
    expect(onFocusLost).toHaveBeenLastCalledWith(root(container));

    // Focus that was elsewhere is left there, and a footer that stays hands it on itself, once.
    rerender(held(2));
    rerender(held(0));
    expect(onFocusLost).toHaveBeenCalledTimes(2);
    const ready = (count: number) =>
      view({ footer: { ...FOOTER, selection: { count, onClear: vi.fn(), onFocusLost } } });
    rerender(ready(2));
    screen.getByRole('button', { name: 'Clear selection' }).focus();
    rerender(ready(0));
    expect(onFocusLost).toHaveBeenCalledTimes(3);
    expect(onFocusLost).toHaveBeenLastCalledWith(
      container.querySelector('[data-ov-part="footer"]'),
    );
  });

  it('says it once and draws no footer: a failure that leaves no rows has no count to carry (the mock draws none)', () => {
    const { container } = render(
      view({ state: { kind: 'error', message: 'The server did not answer.', onRetry: vi.fn() } }),
    );
    expect(screen.getAllByRole('button', { name: 'Retry' })).toHaveLength(1);
    expect(container.querySelector('[data-ov-part="footer"]')).toBeNull();
    expect(screen.queryByRole('status')).toBeNull();
    expect(
      [...root(container).children].map((child) => child.getAttribute('data-ov-part')),
    ).toEqual(['header', 'body']);
  });

  it('marks the pane footless, so its bottom inset (12 px) is its own: the shell gives a pane none', () => {
    const { container, rerender } = render(view({ state: { kind: 'error' } }));
    expect(root(container).hasAttribute('data-ov-footless')).toBe(true);
    rerender(view());
    expect(root(container).hasAttribute('data-ov-footless')).toBe(false);
  });

  it('keeps the header, the strip and the toolbar, so the way back is where it was', () => {
    failed(vi.fn());
    expect(screen.getByRole('group', { name: 'Item state' })).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Tools' })).toBeTruthy();
  });

  it('is in the one named region of the view', () => {
    failed(vi.fn());
    expect(screen.getAllByRole('region')).toHaveLength(1);
    expect(screen.getByRole('region', { name: 'Items' }).contains(screen.getByRole('alert'))).toBe(
      true,
    );
  });
});

const CARDS: CardGridContent<Item> = {
  items: ITEMS,
  getKey: (row) => row.key,
  renderCard: (row) => (
    <ResourceCard
      title={row.name}
      status={<span>{row.status}</span>}
      actions={<button type="button">Open</button>}
    />
  ),
};

const cardsView = (
  props: { readonly state?: DataViewState; readonly footer?: CollectionFooterProps } = {},
) => (
  <DataView<Item>
    label="Items"
    header={<h1>Items</h1>}
    quickFilters={FILTERS}
    toolbar={
      <div role="group" aria-label="Tools">
        <input aria-label="Search items" />
      </div>
    }
    cards={CARDS}
    footer={props.footer ?? FOOTER}
    state={props.state}
  />
);

describe("DataView, cards (the mock's card view of the one collection)", () => {
  it('shows the cards under the same header, strip, toolbar and footer: the body is the one named region, and switching from the table draws the body again and nothing else', () => {
    const { container, rerender } = render(view());
    const [header, , footer] = [...root(container).children];
    expect(screen.getByRole('table')).toBeTruthy();

    rerender(cardsView());
    expect(root(container).getAttribute('data-ov-view')).toBe('cards');
    expect(
      [...root(container).children].map((child) => child.getAttribute('data-ov-part')),
    ).toEqual(['header', 'body', 'footer']);
    expect([...root(container).children][0]).toBe(header);
    expect([...root(container).children][2]).toBe(footer);
    expect(screen.queryByRole('table')).toBeNull();

    const region = screen.getByRole('region', { name: 'Items' });
    expect(screen.getAllByRole('region')).toHaveLength(1);
    expect(region.getAttribute('data-ov-part')).toBe('body');
    expect(region.getAttribute('tabindex')).toBe('0');
    expect(
      within(within(region).getByRole('list', { name: 'Items' }))
        .getAllByRole('listitem')
        .map((cell) => cell.textContent),
    ).toEqual(['orders-apiRunningOpen', 'orders-dbFailedOpen', 'orders-queueRunningOpen']);
    expect(screen.getByRole('status').textContent).toBe('3 items');

    rerender(view());
    expect(root(container).getAttribute('data-ov-view')).toBe('table');
    expect([...root(container).children][0]).toBe(header);
    expect([...root(container).children][2]).toBe(footer);
    expect(screen.getByRole('table')).toBeTruthy();
  });

  it('has the states of the table as cards: a busy skeleton of blocks, one line for nothing to list, and the notice with its Retry and no footer', () => {
    const onRetry = vi.fn();
    const { container, rerender } = render(cardsView({ state: { kind: 'loading' } }));
    const skeleton = screen.getByRole('status', { name: 'Loading Items' });
    expect(skeleton.getAttribute('aria-busy')).toBe('true');
    expect(container.querySelectorAll('[data-ov-skeleton-card]')).toHaveLength(8);
    expect(screen.getByRole('region', { name: 'Items' }).contains(skeleton)).toBe(true);

    rerender(
      cardsView({ state: { kind: 'empty', hint: 'Items appear here when they are created.' } }),
    );
    expect(screen.getByText('No Items')).toBeTruthy();
    expect(screen.getByText('Items appear here when they are created.')).toBeTruthy();
    expect(screen.queryByRole('list')).toBeNull();

    rerender(cardsView({ state: { kind: 'no-match' } }));
    expect(screen.getByText('No Items match')).toBeTruthy();
    expect(screen.queryByRole('list')).toBeNull();

    rerender(
      cardsView({ state: { kind: 'error', message: 'The server did not answer.', onRetry } }),
    );
    fireEvent.click(within(screen.getByRole('alert')).getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(container.querySelector('[data-ov-part="footer"]')).toBeNull();
    expect(screen.getAllByRole('region')).toHaveLength(1);
  });

  it('hands the footer its status and the table its row menu', () => {
    render(
      view({
        footer: { ...FOOTER, status: { text: 'Refreshing…', busy: true } },
        table: { rows: ITEMS, getRowKey: (row) => row.key, columns, rowMenu: 'row-menu' },
      }),
    );
    expect(screen.getByText('Refreshing…').closest('[data-ov-part="footer"]')).not.toBeNull();
    const row = screen.getByText('orders-db').closest('tr');
    expect(row?.getAttribute('data-ov-menu')).toBe('row-menu');
    expect(row?.getAttribute('data-ov-menu-key')).toBe('b');
  });
});

describe('the selection of the rows', () => {
  it('lives in the footer: choosing a row adds no row to the pane, and Clear selection takes it away', () => {
    const { container } = render(<examples.Ready />);
    const blocks = () =>
      [...container.querySelectorAll('[data-ov-part="header"] > [data-ov-block]')].map((block) =>
        block.getAttribute('data-ov-block'),
      );
    const before = blocks();
    cleanup();
    const selected = render(<examples.SelectedRows />);
    const footer = selected.container.querySelector<HTMLElement>('[data-ov-part="footer"]');
    expect(footer).not.toBeNull();
    expect(within(footer!).getByText('3 selected')).toBeTruthy();
    expect(within(footer!).getByRole('button', { name: 'Delete selected' })).toBeTruthy();
    expect(
      [...selected.container.querySelectorAll('[data-ov-part="header"] > [data-ov-block]')].map(
        (block) => block.getAttribute('data-ov-block'),
      ),
    ).toEqual(before);
    expect(selected.container.querySelector('[data-ov-block="toolbar"]')?.textContent).not.toMatch(
      /selected|Clear selection/,
    );
    expect(
      selected.container.querySelectorAll(
        '[data-ov-part]:is([data-ov-part="header"], [data-ov-part="body"], [data-ov-part="footer"])',
      ),
    ).toHaveLength(3);
    fireEvent.click(within(footer!).getByRole('button', { name: 'Clear selection' }));
    expect(within(footer!).queryByText(/selected/)).toBeNull();
    expect(within(footer!).queryByRole('button')).toBeNull();
  });
});

describe('the examples of DataView', () => {
  const entries = Object.entries(examples) as Array<[string, ComponentType]>;

  it('has an example for the rows and for every state', () => {
    expect(entries.map(([name]) => name).sort()).toEqual(
      [
        'AppliedFilters',
        'AppliedFiltersNoToolbar',
        'Cards',
        'CardsEmpty',
        'CardsFailure',
        'CardsFilteredEmpty',
        'CardsLoading',
        'CardsRefreshing',
        'Empty',
        'EmptyWithAction',
        'Failure',
        'FailureWithoutRetry',
        'FilteredEmpty',
        'Headerless',
        'Loaded',
        'Loading',
        'Ready',
        'SelectedRows',
        'SwitchingViews',
        'ToolbarLane',
      ].sort(),
    );
  });

  for (const [name, Example] of entries) {
    it(`renders ${name} with the view's one named region and its count`, () => {
      const { container } = render(<Example />);
      // The groups of cards are regions of their own: the view's one scroll region is the one named for the collection.
      expect(screen.getAllByRole('region', { name: 'Items' }).length).toBe(1);
      expect(container.querySelector('[title]')).toBeNull();
      expect(container.querySelector('[data-ov-part="footer"]') === null).toBe(
        name === 'Failure' || name === 'FailureWithoutRetry' || name === 'CardsFailure',
      );
    });
  }
});

const css = await readFile(path.join(import.meta.dirname, 'DataView.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the DataView stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it('is the pane: three rows, the header and the footer as tall as they are and the body the rest, filling its parent and shrinking inside it', () => {
    expect(rule('.root')).toMatchObject({
      display: 'grid',
      'grid-template-rows': 'auto minmax(0, 1fr) auto',
      height: '100%',
      'min-width': '0',
      'min-height': '0',
      'box-sizing': 'border-box',
    });
  });

  // A lane the view does not draw leaves its row empty: placed by their order, a pane without a header put the body in the header's row (as tall as the
  // table's rows) and the footer in the row that takes what is left, so the footer stood in the middle of the pane, as tall as the rest of it.
  it('pins each lane to its row, so that without a header the body still takes what is left and the footer is still the last lane', () => {
    expect(rule('.header')['grid-row']).toBe('1');
    expect(rule('.body')['grid-row']).toBe('2');
    expect(rule(".root > [data-ov-part='footer']")['grid-row']).toBe('3');
  });

  it("is 12 px shorter without a footer: the inset a footer-less pane keeps at the bottom (the mock's `padding-block-end` of its content)", () => {
    expect(rule('.root[data-ov-footless]')).toMatchObject({
      'padding-block-end': 'var(--ov-spacing-12)',
    });
  });

  it('fits the controls in one wrapping line below the full-width title, leaving 8 px before the table', () => {
    expect(rule('.header')).toMatchObject({
      display: 'flex',
      'flex-wrap': 'wrap',
      'align-items': 'center',
      gap: 'var(--ov-spacing-8) var(--ov-spacing-12)',
      'padding-block-end': 'var(--ov-spacing-8)',
    });
    expect(rule('.top')['flex-basis']).toBe('100%');
    expect(rule('.filters')).toMatchObject({ 'margin-inline-end': 'auto', 'max-width': '100%' });
    expect(rule('.toolbar')).toMatchObject({
      width: 'max-content',
      'min-width': 'min(280px, 100%)',
      'max-width': '100%',
    });
  });

  it("keeps a lane that holds a search alone as wide as the search: it shares the strip's line down to 12 em, and is 280 px at most", () => {
    expect(rule(".toolbar:has(input[type='search']):not(:has([data-ov-end]))")).toMatchObject({
      flex: '1 1 12em',
      'min-width': 'min(12em, 100%)',
      'max-width': 'min(280px, 100%)',
    });
  });

  it('lets a lane with an end group take what the strip leaves of the line, its search 280 px at most', () => {
    expect(rule('.toolbar:has([data-ov-end])')).toMatchObject({ flex: '1 1 auto' });
    expect(rule(".toolbar :has(> input[type='search'])")).toMatchObject({ 'max-width': '280px' });
  });

  it('lays the filters in force on a line of their own, 8 px apart', () => {
    expect(rule('.applied')).toMatchObject({
      display: 'flex',
      'flex-basis': '100%',
      'flex-wrap': 'wrap',
      'align-items': 'center',
      gap: 'var(--ov-spacing-8)',
      'min-width': '0',
    });
  });

  it("is a body that holds its table: it never scrolls itself, the table's region does", () => {
    expect(rule('.body')).toMatchObject({
      'min-width': '0',
      'min-height': '0',
      overflow: 'hidden',
    });
    expect(rule(".body[role='region']")).toMatchObject({
      overflow: 'auto',
      'overscroll-behavior': 'contain',
    });
  });

  it("keeps the table's header over the empty line: a grid of the header as tall as it is and the line under it", () => {
    expect(rule('.tableState')).toMatchObject({
      display: 'grid',
      'grid-template-rows': 'auto minmax(0, 1fr)',
      height: '100%',
      'min-height': '0',
    });
  });

  describe("the skeleton (the mock's static placeholder)", () => {
    it("is a grid of rows: a head row of the header's height with a subtle line under it, and rows of the row height, 12 px apart", () => {
      expect(rule('.skeletonRow')).toMatchObject({
        display: 'grid',
        'grid-template-columns': 'repeat(var(--_cols, 1), minmax(0, 1fr))',
        'align-items': 'center',
        gap: 'var(--ov-spacing-12)',
        'padding-inline': 'var(--ov-spacing-12)',
        'min-height': 'var(--ov-row-height)',
      });
      expect(rule('.skeletonRow[data-ov-head]')).toMatchObject({
        'min-height': 'var(--ov-table-header-height)',
        'border-bottom': '1px solid var(--ov-border-subtle)',
      });
    });

    it('draws each bar 8 px high, rounded, on the progress track colour, to a width that is a data parameter', () => {
      expect(rule('.skeletonRow > span')).toMatchObject({
        display: 'block',
        width: 'var(--_w, 60%)',
        height: '8px',
        'border-radius': 'var(--ov-radius-mark)',
        'background-color': 'var(--ov-progress-track)',
      });
    });
  });

  describe("the empty line (the mock's empty block)", () => {
    it('is a centred column of 8 px, at least 96 px high, 24 px and 12 px of padding, muted, wrapping', () => {
      expect(rule('.empty')).toMatchObject({
        display: 'flex',
        'flex-direction': 'column',
        'align-items': 'center',
        'justify-content': 'center',
        gap: 'var(--ov-spacing-8)',
        'min-height': '96px',
        padding: 'var(--ov-spacing-24) var(--ov-spacing-12)',
        color: 'var(--ov-fg-muted)',
        'text-align': 'center',
        'white-space': 'normal',
        'align-self': 'start',
      });
    });

    it('sets its title in the plain colour, 13 px semibold, and its hint no wider than 64 characters', () => {
      expect(rule('.empty > b')).toMatchObject({
        color: 'var(--ov-fg)',
        'font-size': 'var(--ov-fs-13)',
        'font-weight': '600',
      });
      expect(rule('.empty > span')['max-width']).toBe('64ch');
    });
  });

  describe("the notice of a failure (the mock's error notice, flush)", () => {
    it('stands in a column at least 160 px high, with the notice at the centre of it', () => {
      expect(rule('.failure')).toMatchObject({
        display: 'flex',
        'flex-direction': 'column',
        'justify-content': 'center',
        'min-height': '160px',
      });
    });

    it('is an error notice: an 8 px and 12 px padding, a 1 px error border, 4 px radius, the error fill, wrapping, 8 px apart, with no margin', () => {
      expect(rule('.notice')).toMatchObject({
        display: 'flex',
        'flex-wrap': 'wrap',
        'align-items': 'center',
        gap: 'var(--ov-spacing-8)',
        padding: 'var(--ov-spacing-8) var(--ov-spacing-12)',
        border: '1px solid var(--ov-error-border)',
        'border-radius': 'var(--ov-radius-control)',
        'background-color': 'var(--ov-error-bg)',
        color: 'var(--ov-fg)',
        margin: '0',
      });
    });

    it('lays out its glyph, its message and its command: the message takes the room, the command goes to the end', () => {
      expect(rule('.noticeBody')).toMatchObject({ flex: '1 1 200px', 'min-width': '0' });
      expect(rule('.noticeAction')).toMatchObject({ 'margin-inline-start': 'auto' });
    });
  });

  it('uses only tokens for colour and type, and no hex colour', () => {
    expect(css).not.toMatch(/#[0-9a-fA-F]{3,8}\b/);
    expect(css).not.toMatch(/!important/);
  });
});
