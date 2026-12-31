import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ListPageDefinition, ListSource } from '@omniviewdev/runtime/ui/pages/v1';
import { SearchShortcutProvider } from '@omniviewdev/kit';
import { ListPage, type ListPageProps } from './ListPage';
import type { ListSelectionBatch, ListSelectionOptions } from './selection';
import { SEARCH_DELAY_MS } from './useSearchDraft';

// jsdom supplies no viewport size. Leave most rows outside the table's mounted window.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 144 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

type Item = {
  readonly key: string;
  readonly incarnation: string;
  readonly name: string;
  readonly open: boolean;
};
const ALPHA: Item = { key: 'a', incarnation: '1a', name: 'alpha', open: true };
const BETA: Item = { key: 'b', incarnation: '1b', name: 'beta', open: false };
const GAMMA: Item = { key: 'c', incarnation: '1c', name: 'gamma', open: true };
const ITEMS = [ALPHA, BETA, GAMMA];
const definition: ListPageDefinition<Item> = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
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
  lines: 1,
  getRowKey: (row) => row.key,
  searchText: (row) => `${row.name} ${row.open ? 'open' : 'shut'}`,
};

const getRowIdentity = (row: Item) => row.incarnation;
const source = (over: Partial<ListSource<Item>> = {}): ListSource<Item> => ({
  state: { kind: 'ready' },
  rows: ITEMS,
  complete: true,
  refreshing: false,
  refresh: async () => undefined,
  ...over,
});
const inspectAction = (
  onSelect: (batch: ListSelectionBatch<Item>) => void,
): ListSelectionOptions<Item>['actions'][number] => ({
  id: 'inspect',
  label: 'Inspect selected',
  onSelect,
});
const page = (selection: ListPageProps<Item>['selection'], over?: Partial<ListSource<Item>>) => (
  <ListPage definition={definition} source={source(over)} selection={selection} />
);
const all = () => screen.getByRole('checkbox', { name: 'Select all loaded rows' });
const checkbox = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const inspect = () => screen.getByRole('button', { name: 'Inspect selected' });
const search = () => screen.getByRole('searchbox', { name: 'Search Items' });
/** Applies a search at once, as Enter does. */
const find = (text: string) => {
  fireEvent.change(search(), { target: { value: text } });
  fireEvent.keyDown(search(), { key: 'Enter' });
};

const unavailable =
  'Some selected rows are hidden, changed, or unavailable. Clear selection or select rows again.';

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('ListPage: the way from its search to its rows', () => {
  it('goes to the row that the list was left at, the first one before that, and leaves a key with a modifier to the field', async () => {
    const user = userEvent.setup();
    // As the window has it: the search that its key goes to is the page's.
    render(
      <SearchShortcutProvider keys="/" root={{ current: document.body }}>
        {page(undefined)}
      </SearchShortcutProvider>,
    );
    const search = screen.getByRole('searchbox', { name: 'Search Items' });
    const row = (name: string) => screen.getByRole('row', { name: new RegExp(name) });
    await user.click(search);
    await user.keyboard('{Shift>}{ArrowDown}{/Shift}');
    expect(search).toHaveFocus();
    await user.keyboard('{ArrowDown}');
    expect(row('alpha')).toHaveFocus();
    await user.keyboard('{ArrowDown}');
    expect(row('beta')).toHaveFocus();
    await user.click(search);
    await user.keyboard('{ArrowDown}');
    expect(row('beta')).toHaveFocus();
  });
});

describe('ListPage: selected rows', () => {
  it('keeps what is selected, shown and unavailable, while the rows are read again, and changes nothing on a press', () => {
    const { rerender } = render(page({ actions: [inspectAction(vi.fn())] }));
    fireEvent.click(checkbox('beta'));
    expect(checkbox('beta')).toBeChecked();
    rerender(page({ actions: [inspectAction(vi.fn())] }, { refreshing: true }));
    expect(checkbox('beta')).toBeChecked();
    expect(checkbox('beta')).toHaveAttribute('aria-disabled', 'true');
    expect(all()).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(checkbox('alpha'));
    expect(checkbox('alpha')).not.toBeChecked();
    rerender(page({ actions: [inspectAction(vi.fn())] }));
    expect(checkbox('beta')).toBeChecked();
    expect(checkbox('beta')).not.toHaveAttribute('aria-disabled');
  });

  it('uses native Space activation for none → all → none and mixed → all without losing focus', async () => {
    const user = userEvent.setup();
    render(page({ actions: [inspectAction(vi.fn())] }));
    const header = all();
    header.focus();
    expect(header).not.toBeChecked();
    await user.keyboard(' ');
    expect(header).toBeChecked();
    expect(header).toHaveFocus();
    expect(checkbox('beta')).toBeChecked();
    await user.keyboard(' ');
    expect(header).not.toBeChecked();
    expect(checkbox('beta')).not.toBeChecked();

    await user.tab(); // Name, the first sortable column.
    await user.tab(); // The first row.
    await user.keyboard('{ArrowRight}'); // Its own checkbox.
    expect(checkbox('alpha')).toHaveFocus();
    await user.keyboard(' ');
    expect(checkbox('alpha')).toBeChecked();
    expect(checkbox('beta')).not.toBeChecked();
    expect(header).toBePartiallyChecked();
    header.focus();
    await user.keyboard(' ');
    expect(header).toBeChecked();
    expect(header).not.toBePartiallyChecked();
    expect(checkbox('beta')).toBeChecked();
  });

  it('puts the selection count, Clear selection and the commands in the footer, and draws no selection row above the table', () => {
    render(page({ actions: [inspectAction(vi.fn())] }));
    const footer = () => document.querySelector<HTMLElement>('[data-ov-part="footer"]')!;
    const toolbar = () => document.querySelector<HTMLElement>('[data-ov-block="toolbar"]')!;
    expect(within(footer()).getByText('3 Items')).toBeVisible();
    expect(within(footer()).queryByText(/selected/)).not.toBeInTheDocument();
    expect(within(footer()).queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Inspect selected' })).not.toBeInTheDocument();
    fireEvent.click(checkbox('alpha'));
    fireEvent.click(checkbox('beta'));
    expect(within(footer()).getByText('2 selected')).toBeVisible();
    expect(within(footer()).getByRole('button', { name: 'Clear selection' })).toBeVisible();
    expect(within(footer()).getByRole('button', { name: 'Inspect selected' })).toBeVisible();
    expect(within(toolbar()).queryByText(/selected/)).not.toBeInTheDocument();
    expect(
      within(toolbar()).queryByRole('button', { name: /selection|Inspect/ }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('group', { name: 'Row selection' })).not.toBeInTheDocument();
    fireEvent.click(within(footer()).getByRole('button', { name: 'Clear selection' }));
    expect(search()).toHaveFocus();
    expect(within(footer()).queryByRole('button')).not.toBeInTheDocument();
  });

  it('takes one row with Shift where what is shown has changed since the start was ticked, or the start is another object now', () => {
    const rows = [ALPHA, BETA, GAMMA];
    const selection: ListSelectionOptions<Item> = {
      actions: [inspectAction(() => undefined)],
      getRowIdentity,
    };
    const { rerender } = render(page(selection, { rows }));
    fireEvent.click(checkbox('alpha'));
    find('open');
    find('');
    fireEvent.click(checkbox('gamma'), { shiftKey: true });
    expect(checkbox('beta')).not.toBeChecked();
    expect(screen.getByText('2 selected')).toBeVisible();

    fireEvent.click(all());
    fireEvent.click(all());
    fireEvent.click(checkbox('alpha'));
    rerender(page(selection, { rows: [{ ...ALPHA, incarnation: '2a' }, BETA, GAMMA] }));
    fireEvent.click(checkbox('gamma'), { shiftKey: true });
    expect(checkbox('alpha')).not.toBeChecked();
    expect(checkbox('beta')).not.toBeChecked();
  });

  it('counts a row that a range takes again once against what an action can be told of its rows', () => {
    const reason = 'Select the rows again.';
    const witness = (row: Item) => row.incarnation;
    const inspectRows = vi.fn((batch: ListSelectionBatch<Item>) => batch);
    render(
      page({
        actions: [{ ...inspectAction(inspectRows), id: 'apply' }],
        getRowIdentity: (row) => row,
        capture: { action: 'apply', max: 3, required: () => true, witness, reason },
      }),
    );
    fireEvent.click(checkbox('alpha'));
    fireEvent.click(checkbox('beta'), { shiftKey: true });
    fireEvent.click(checkbox('gamma'), { shiftKey: true });
    fireEvent.click(inspect());
    expect(inspectRows.mock.results[0]?.value.capturedFor(GAMMA.key)).toBe(GAMMA.incarnation);
  });

  it("takes the rows from one box to another with Shift, as they are sorted and shown, and gives them to the command in the list's order", () => {
    const rows = [GAMMA, ALPHA, BETA];
    const inspectRows = vi.fn((batch: ListSelectionBatch<Item>) => batch.rows);
    render(page({ actions: [inspectAction(inspectRows)], getRowIdentity }, { rows }));
    fireEvent.click(screen.getByRole('button', { name: 'Name' }));
    fireEvent.click(checkbox('alpha'));
    fireEvent.click(checkbox('gamma'), { shiftKey: true });
    expect(screen.getByText('3 selected')).toBeVisible();
    fireEvent.click(inspect());
    expect(inspectRows.mock.results[0]?.value).toEqual(rows);

    // The box that ends a range says what it takes: a checked one gives back.
    fireEvent.click(checkbox('beta'), { shiftKey: true });
    expect(screen.getByText('1 selected')).toBeVisible();
    expect(checkbox('alpha')).toBeChecked();
  });

  it('includes offscreen matches, but not later arrivals, for either neutral action', () => {
    const rows = Array.from({ length: 64 }, (_, i): Item => ({
      key: `r${i}`,
      incarnation: `first-r${i}`,
      name: `item-${i}`,
      open: i % 2 === 0,
    }));
    const inspectRows = vi.fn((batch: ListSelectionBatch<Item>) => batch.rows);
    const copyRows = vi.fn((batch: ListSelectionBatch<Item>) => batch.rows);
    const selection: ListSelectionOptions<Item> = {
      actions: [
        inspectAction(inspectRows),
        { id: 'copy', label: 'Copy selected', onSelect: copyRows },
      ],
      getRowIdentity,
    };
    const { rerender } = render(page(selection, { rows, complete: false }));
    find('open');
    expect(screen.queryByRole('checkbox', { name: 'Select item-62' })).not.toBeInTheDocument();
    fireEvent.click(all());
    expect(all()).toBeChecked();
    expect(screen.getByText('32 selected')).toBeVisible();
    rerender(page(selection, { rows: [...rows, GAMMA], complete: false }));
    expect(all()).toBePartiallyChecked();
    const region = screen.getByRole('region', { name: 'Items' });
    Object.defineProperty(region, 'scrollTop', { configurable: true, value: 27 * 24 });
    fireEvent.scroll(region);
    expect(checkbox('item-62')).toBeChecked();
    expect(checkbox('gamma')).not.toBeChecked();
    expect(inspectRows).not.toHaveBeenCalled();
    expect(copyRows).not.toHaveBeenCalled();

    fireEvent.click(inspect());
    expect(inspectRows.mock.results[0]?.value).toEqual(rows.filter((row) => row.open));
    fireEvent.click(screen.getByRole('button', { name: 'Copy selected' }));
    expect(copyRows.mock.results[0]?.value).toEqual(rows.filter((row) => row.open));
    fireEvent.click(all());
    expect(all()).toBeChecked();
    expect(inspectRows.mock.calls[0][0].current()).toBeUndefined();
    fireEvent.click(inspect());
    expect(inspectRows.mock.results[1]?.value).toEqual([...rows.filter((row) => row.open), GAMMA]);
  });

  it('keeps what an applied search hides, counted and with its commands off, and checked again when it shows', () => {
    vi.useFakeTimers();
    const onSelect = vi.fn();
    render(page({ actions: [inspectAction(onSelect)] }));
    fireEvent.click(checkbox('beta'));
    fireEvent.change(search(), { target: { value: 'alpha' } });
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    expect(screen.getByText('1 selected')).toBeVisible();
    expect(checkbox('alpha')).not.toBeChecked();
    expect(inspect()).toHaveAccessibleDescription('1 of 1 not shown');
    fireEvent.change(search(), { target: { value: '' } });
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    expect(checkbox('beta')).toBeChecked();
    expect(inspect()).not.toHaveAccessibleDescription('1 of 1 not shown');
    expect(onSelect).not.toHaveBeenCalled();
  });

  it('lets go of a row that the whole reading lacks, also while a search hides others, and keeps it while the reading is partial', () => {
    vi.useFakeTimers();
    const selection = { actions: [inspectAction(vi.fn())], getRowIdentity };
    const { rerender } = render(page(selection));
    fireEvent.click(checkbox('alpha'));
    fireEvent.click(checkbox('beta'));
    fireEvent.click(checkbox('gamma'));
    fireEvent.change(search(), { target: { value: 'alpha' } });
    act(() => {
      vi.advanceTimersByTime(SEARCH_DELAY_MS);
    });
    // A part of a reading says nothing of what it lacks.
    rerender(page(selection, { rows: [ALPHA, GAMMA], complete: false }));
    expect(inspect()).toHaveAccessibleDescription('2 of 3 not shown');
    rerender(page(selection, { rows: [ALPHA, GAMMA] }));
    expect(screen.getByText('2 selected')).toBeVisible();
    expect(inspect()).toHaveAccessibleDescription('1 of 2 not shown');
    // The one the search hid went from the rows, and the one it still hides did not.
    rerender(page(selection, { rows: [ALPHA] }));
    expect(screen.getByText('1 selected')).toBeVisible();
    expect(inspect()).not.toHaveAccessibleDescription(/not shown/);
  });

  it('keeps the right one of two rows of one object where the other goes while a search hides both', () => {
    vi.useFakeTimers();
    const twin: Item = { key: 'd', incarnation: '1d', name: 'alpha twin', open: true };
    const selection = {
      actions: [inspectAction(vi.fn())],
      getRowIdentity,
      getSelectionKey: (row: Item) => (row.name.startsWith('alpha') ? 'one' : row.key),
    };
    const { rerender } = render(page(selection, { rows: [ALPHA, twin, GAMMA] }));
    fireEvent.click(checkbox('alpha'));
    fireEvent.click(checkbox('alpha twin'));
    find('gamma');
    rerender(page(selection, { rows: [twin, GAMMA] }));
    find('');
    expect(screen.getByText('1 selected')).toBeVisible();
    expect(checkbox('alpha twin')).toBeChecked();
  });

  it('retires selection and retries on a host scope change even when all row identities are reused', () => {
    const onSelect = vi.fn<(batch: ListSelectionBatch<Item>) => void>();
    const selection = { actions: [inspectAction(onSelect)], getRowIdentity };
    const { rerender } = render(page({ ...selection, scope: 'north', owner: 'north' }));
    fireEvent.click(checkbox('alpha'));
    fireEvent.click(inspect());
    const batch = onSelect.mock.calls[0][0];
    rerender(page({ ...selection, scope: 'south', owner: 'south' }));
    expect(checkbox('alpha')).not.toBeChecked();
    expect(screen.queryByRole('button', { name: 'Inspect selected' })).not.toBeInTheDocument();
    expect(batch.current()).toBeUndefined();
  });

  it('refuses activation and retry when a new witness replaces an unchanged display row', () => {
    const onSelect = vi.fn<(batch: ListSelectionBatch<Item>) => void>();
    const selection = (identity: string) => ({
      actions: [inspectAction(onSelect)],
      getRowIdentity: (row: Item) => (row.key === ALPHA.key ? identity : row.incarnation),
    });
    const { rerender } = render(page(selection(ALPHA.incarnation)));
    fireEvent.click(checkbox('alpha'));
    fireEvent.click(checkbox('beta'));
    fireEvent.click(inspect());
    const batch = onSelect.mock.calls[0][0];
    expect(batch.rows).toEqual([ALPHA, BETA]);

    rerender(page(selection('replacement-alpha')));
    expect(batch.current()).toBeUndefined();
    fireEvent.click(inspect());
    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(checkbox('alpha')).not.toBeChecked();
    expect(checkbox('beta')).toBeChecked();
    expect(screen.getByText('1 selected')).toBeVisible();
  });

  it('keeps stable identities through sort and patches, but refuses a replacement and never clears a newly chosen incarnation', () => {
    const onSelect = vi.fn<(batch: ListSelectionBatch<Item>) => void>();
    const selection = { actions: [inspectAction(onSelect)], getRowIdentity };
    const { rerender } = render(page(selection));
    fireEvent.click(checkbox('beta'));
    fireEvent.click(checkbox('alpha'));
    const sort = within(screen.getByRole('columnheader', { name: 'Name' })).getByRole('button', {
      name: 'Name',
    });
    fireEvent.click(sort);
    fireEvent.click(sort);
    expect(checkbox('alpha')).toBeChecked();
    expect(checkbox('beta')).toBeChecked();
    fireEvent.click(inspect());
    const batch = onSelect.mock.calls[0][0];
    expect(batch.rows).toEqual([ALPHA, BETA]);

    const revised = { ...ALPHA, name: 'alpha-revised' };
    rerender(page(selection, { rows: [BETA, GAMMA, revised] }));
    expect(checkbox('alpha-revised')).toBeChecked();
    expect(batch.current()).toEqual([revised, BETA]);
    rerender(page(selection, { rows: [BETA, GAMMA, revised], refreshing: true }));
    expect(batch.current()).toBeUndefined();

    const replacement = { ...ALPHA, incarnation: '2a' };
    rerender(page(selection, { rows: [BETA, GAMMA, replacement] }));
    expect(checkbox('alpha')).not.toBeChecked();
    expect(checkbox('beta')).toBeChecked();
    expect(all()).toBePartiallyChecked();
    expect(screen.getByText('1 selected')).toBeVisible();
    expect(batch.current()).toBeUndefined();

    fireEvent.click(checkbox('alpha'));
    act(() => {
      batch.clear(new Set([ALPHA.key, BETA.key]));
    });
    expect(checkbox('alpha')).toBeChecked();
    expect(checkbox('beta')).not.toBeChecked();
    fireEvent.click(inspect());
    expect(onSelect.mock.calls[1][0].rows).toEqual([replacement]);
  });

  it('keeps selected identities through hot patches without re-reading previously revised rows', () => {
    const witness = vi.fn(getRowIdentity);
    const selection = { actions: [inspectAction(vi.fn())], getRowIdentity: witness };
    const { rerender } = render(page(selection));
    fireEvent.click(all());
    witness.mockClear();

    const revisedAlpha = { ...ALPHA, name: 'revised-alpha' };
    rerender(page(selection, { rows: [revisedAlpha, BETA, GAMMA] }));
    expect(witness).toHaveBeenCalledExactlyOnceWith(revisedAlpha);
    witness.mockClear();

    const revisedBeta = { ...BETA, name: 'revised-beta' };
    rerender(page(selection, { rows: [revisedAlpha, revisedBeta, GAMMA] }));
    expect(witness).toHaveBeenCalledExactlyOnceWith(revisedBeta);
    expect(checkbox('revised-alpha')).toBeChecked();
    expect(checkbox('revised-beta')).toBeChecked();
    expect(all()).toBeChecked();
  });

  it('takes a row that is gone out of the selection, and acts on the rest', () => {
    const onSelect = vi.fn();
    const selection = { actions: [inspectAction(onSelect)], getRowIdentity };
    const { rerender } = render(page(selection));
    fireEvent.click(all());
    rerender(page(selection, { rows: [BETA, GAMMA] }));
    expect(all()).toBeChecked();
    expect(screen.getByText('2 selected')).toBeVisible();
    fireEvent.click(inspect());
    expect(onSelect).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ rows: [BETA, GAMMA] }),
    );
  });

  it('sends the focus to the search when the selection ends under a focused command, and leaves a focus that went elsewhere alone', () => {
    const selection = { actions: [inspectAction(vi.fn())], getRowIdentity };
    const { rerender } = render(page({ ...selection, owner: 'north' }));
    fireEvent.click(checkbox('alpha'));
    inspect().focus();
    expect(inspect()).toHaveFocus();
    rerender(page({ ...selection, owner: 'south' }));
    expect(screen.queryByRole('button', { name: 'Inspect selected' })).not.toBeInTheDocument();
    expect(search()).toHaveFocus();

    fireEvent.click(checkbox('alpha'));
    inspect().focus();
    checkbox('beta').focus();
    rerender(page({ ...selection, scope: 'north' }));
    expect(checkbox('beta')).toHaveFocus();
  });

  it('keeps a bounded action disabled instead of truncating the selected batch for it', () => {
    const onInspect = vi.fn();
    const onApply = vi.fn();
    render(
      page({
        actions: [
          inspectAction(onInspect),
          {
            id: 'apply',
            label: 'Apply to selected',
            limit: { max: 2, reason: 'Select at most 2 rows to apply.' },
            onSelect: onApply,
          },
        ],
      }),
    );
    fireEvent.click(all());
    const apply = screen.getByRole('button', { name: 'Apply to selected' });
    expect(apply).toHaveAccessibleDescription('Select at most 2 rows to apply.');
    fireEvent.click(apply);
    expect(onApply).not.toHaveBeenCalled();
    fireEvent.click(inspect());
    expect(onInspect).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ rows: ITEMS }));
    fireEvent.click(checkbox('beta'));
    fireEvent.click(apply);
    expect(onApply).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ rows: [ALPHA, GAMMA] }),
    );
  });

  it('requires fresh selection when a bounded action has no captured identity for a fallback row', () => {
    const onInspect = vi.fn();
    const onApply = vi.fn<(batch: ListSelectionBatch<Item>) => void>();
    const witness = vi.fn((row: Item) => row.incarnation);
    const reason = 'Choose the rows again so this action can verify their identity.';
    render(
      page({
        actions: [
          inspectAction(onInspect),
          {
            id: 'apply',
            label: 'Apply to selected',
            limit: { max: 2, reason: 'Select at most 2 rows to apply.' },
            onSelect: onApply,
          },
        ],
        getRowIdentity: (row) => (row === BETA ? row.incarnation : row),
        capture: {
          action: 'apply',
          max: 2,
          required: (identity) => typeof identity !== 'string',
          witness,
          reason,
        },
      }),
    );
    const alpha = checkbox('alpha');
    // The selection's commands live in the footer, which draws them only while rows are selected: each selection draws them again.
    const apply = () => screen.getByRole('button', { name: 'Apply to selected' });
    fireEvent.click(all());
    expect(witness).not.toHaveBeenCalled();
    fireEvent.click(checkbox('gamma'));
    expect(witness).not.toHaveBeenCalled();
    expect(apply()).toHaveAccessibleDescription(reason);
    fireEvent.click(apply());
    expect(onApply).not.toHaveBeenCalled();
    fireEvent.click(inspect());
    expect(onInspect).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ rows: [ALPHA, BETA] }),
    );

    fireEvent.click(screen.getByRole('button', { name: 'Clear selection' }));
    fireEvent.click(alpha);
    fireEvent.click(checkbox('beta'));
    expect(witness).toHaveBeenCalledExactlyOnceWith(ALPHA);
    fireEvent.click(apply());
    const batch = onApply.mock.calls[0][0];
    expect(batch.capturedFor(ALPHA.key)).toBe(ALPHA.incarnation);
    expect(batch.witnessFor(BETA.key)).toBe(BETA.incarnation);

    fireEvent.click(alpha);
    witness.mockReturnValueOnce('replacement-alpha');
    fireEvent.click(alpha);
    act(() => {
      batch.clear(new Set([ALPHA.key]));
    });
    expect(alpha).toBeChecked();
    expect(batch.current()).toBeUndefined();
  });

  it('offers no header checkbox for an unloaded, empty, or unmatched list', () => {
    const selection = { actions: [inspectAction(vi.fn())] };
    const { rerender } = render(
      page(selection, { state: { kind: 'loading' }, complete: false, rows: [] }),
    );
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
    rerender(page(selection, { rows: [] }));
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
    rerender(page(selection, { rows: [BETA] }));
    expect(all()).not.toBeChecked();
    find('open');
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
  });
});
