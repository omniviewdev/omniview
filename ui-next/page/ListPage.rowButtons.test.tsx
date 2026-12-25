import { MenuHost, type MenuItem } from '@omniviewdev/kit';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { ListPageDefinition, ListSource } from '@omniviewdev/runtime/ui/pages/v1';
import { installPopover, teardown } from '../shell/notices/testing';
import type { ColumnLayoutBinding } from './columnLayout';
import { ListPage, type ListPageProps } from './ListPage';
import type { OfferedRowButton } from './rowButtons';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });

beforeAll(installPopover);
afterAll(teardown);
afterEach(cleanup);

type Item = { readonly key: string; readonly name: string };
const ITEMS: readonly Item[] = [{ key: 'a', name: 'alpha' }, { key: 'b', name: 'beta' }];
const source: ListSource<Item> = { state: { kind: 'ready' }, rows: ITEMS, complete: true, refreshing: false, refresh: async () => undefined };
const ran = vi.fn();
const run = (row: Item, disabled?: string): MenuItem => ({ kind: 'action', id: 'run', label: 'Run', disabled, onSelect: () => {
  ran(row.name);
} });
const rowMenu = (row: Item): readonly MenuItem[] => [run(row, row.key === 'a' ? undefined : 'The item is stopped')];
const definition = {
  title: 'Items',
  nouns: { one: 'Item', other: 'Items' },
  columns: [{ id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => <span>{row.name}</span> }],
  lines: 1,
  getRowKey: (row) => row.key,
  searchText: (row) => row.name,
  rowMenu,
} satisfies ListPageDefinition<Item>;

const offered: readonly OfferedRowButton[] = [
  { id: 'x:run', item: 'page:run', label: 'Run' },
  { id: 'x:stop', item: 'page:stop', label: 'Stop' },
  { id: 'x:other', item: 'page:other', label: 'Other' },
];

function draw(chosen: readonly string[]) {
  ran.mockClear();
  const state = { layout: { rowButtons: chosen }, writable: true };
  const store = { subscribe: () => () => undefined, snapshot: () => state, writer: () => () => undefined, unreadable: () => false, waiting: () => false };
  const binding = { scope: 'items', store } as unknown as ColumnLayoutBinding;
  render(
    <MenuHost>
      <ListPage definition={definition} source={source} columnLayout={binding} offeredRowButtons={offered} />
    </MenuHost>,
  );
}

describe('ListPage: the buttons a person added to the rows', () => {
  it('draws the chosen ones that are offered, in the person\'s order', async () => {
    draw(['x:stop', 'gone', 'x:run']);
    await screen.findByRole('button', { name: 'Stop for alpha' });

    const names = screen.getAllByRole('button').map((one) => one.getAttribute('aria-label')).filter((name) => name?.endsWith('alpha'));
    expect(names).toEqual(['Stop for alpha', 'Run for alpha', 'Actions for alpha']);
  });

  it('runs the item of the row\'s menu at once where the row can', async () => {
    draw(['x:run']);

    await userEvent.click(await screen.findByRole('button', { name: 'Run for alpha' }));

    expect([ran.mock.calls, screen.queryByRole('menu')]).toEqual([[['alpha']], null]);
  });

  it('looks off, before a press, on the row that has the focus where it cannot run, and still says why when pressed', async () => {
    draw(['x:run', 'x:stop']);
    const button = async (name: string) => screen.findByRole('button', { name });
    const state = async (name: string) => {
      const one = await button(name);
      return [one.getAttribute('data-ov-row-off'), one.getAttribute('aria-description')];
    };

    (await button('Actions for beta')).focus();

    await waitFor(async () => {
      expect([await state('Run for beta'), await state('Stop for beta'), await state('Run for alpha')])
        .toEqual([['', 'The item is stopped'], ['', 'Not available for this row.'], [null, null]]);
    });
    await userEvent.click(await button('Run for beta'));
    expect(screen.getByRole('menu').textContent).toContain('The item is stopped');
    expect(ran).not.toHaveBeenCalled();
  });

  it('says why at the button where the row cannot, and runs nothing', async () => {
    draw(['x:run']);

    await userEvent.click(await screen.findByRole('button', { name: 'Run for beta' }));

    const why = screen.getByRole('menuitem', { name: 'Run' });
    // The reason is read without pointing at anything.
    expect(screen.getByRole('menu').textContent).toContain('The item is stopped');
    expect([why.getAttribute('aria-disabled'), why.getAttribute('aria-description')]).toEqual(['true', 'The item is stopped']);
    expect(ran).not.toHaveBeenCalled();
  });

  it('says so where the row does not offer it', async () => {
    draw(['x:stop']);

    await userEvent.click(await screen.findByRole('button', { name: 'Stop for alpha' }));

    expect(screen.getByRole('menuitem', { name: 'Stop' }).getAttribute('aria-description')).toBe('Not available for this row.');
  });
});

describe('ListPage: the row actions a page declares', () => {
  const declared = {
    ...definition,
    rowMenu: (row: Item): readonly MenuItem[] => [...rowMenu(row), { kind: 'submenu', id: 'into', label: 'Into', items: [{ kind: 'action', id: 'one', label: 'One', onSelect: () => undefined }] }],
    rowActions: [{ id: 'run', label: 'Run', icon: 'refresh', destructive: true }, { id: 'into', label: 'Into' }, { id: '', label: 'No id' }],
  } satisfies ListPageDefinition<Item>;

  function drawDeclared(chosen: readonly string[], extendRowMenu?: ListPageProps<Item>['extendRowMenu']) {
    ran.mockClear();
    const state = { layout: { rowButtons: chosen }, writable: true };
    const store = { subscribe: () => () => undefined, snapshot: () => state, writer: () => () => undefined, unreadable: () => false, waiting: () => false };
    render(
      <MenuHost>
        <ListPage definition={declared} source={source} extendRowMenu={extendRowMenu} columnLayout={{ scope: 'items', store } as unknown as ColumnLayoutBinding} />
      </MenuHost>,
    );
  }

  it('draws as destroying a button the page declares so', async () => {
    drawDeclared(['page:run', 'page:into']);

    const run = await screen.findByRole('button', { name: 'Run for alpha' });
    expect([run.getAttribute('data-ov-destructive'), screen.getByRole('button', { name: 'Into for alpha' }).getAttribute('data-ov-destructive')]).toEqual(['', null]);
  });

  it('can be added as buttons with no more from the host, and run the page\'s own item of the row', async () => {
    drawDeclared(['page:run']);

    await userEvent.click(await screen.findByRole('button', { name: 'Run for alpha' }));

    expect(ran.mock.calls).toEqual([['alpha']]);
  });

  it('offer the choices of an item that has them, at the button', async () => {
    drawDeclared(['page:into']);

    await userEvent.click(await screen.findByRole('button', { name: 'Into for beta' }));

    expect(screen.getAllByRole('menuitem').map((item) => item.getAttribute('aria-label'))).toEqual(['One']);
  });

  it('close the choices on a second press of the button, where a new opening of the row ends the one before it', async () => {
    // As a menu with other plugins' items does: the last opening of a row is the only one that stands.
    let end: (() => void) | undefined;
    drawDeclared(['page:into'], (_row, items) => ({ items, subscribe: (update) => {
      end?.();
      end = () => {
        update(null);
      };

      return () => undefined;
    } }));
    const button = await screen.findByRole('button', { name: 'Into for beta' });

    await userEvent.click(button);
    await userEvent.click(button);

    expect(screen.queryByRole('menu')).toBeNull();
  });
});

describe('ListPage: the Columns command adds and removes row buttons', () => {
  function drawStored() {
    const listeners = new Set<() => void>();
    type Stored = { readonly rowButtons?: readonly string[] };
    let state: { readonly layout: Stored; readonly writable: true } = { layout: {}, writable: true };
    const write = (layout: Stored) => {
      state = { layout, writable: true };
      listeners.forEach((notify) => {
        notify();
      });
    };

    const store = { subscribe: (notify: () => void) => {
      listeners.add(notify);
      return () => listeners.delete(notify);
    }, snapshot: () => state, writer: () => write, unreadable: () => false, waiting: () => false };
    render(
      <MenuHost>
        <ListPage definition={definition} source={source} columnLayout={{ scope: 'items', store } as unknown as ColumnLayoutBinding} offeredRowButtons={[...offered, ...['a', 'b'].map((id) => ({ id, item: id, label: id }))]} />
      </MenuHost>,
    );
    return () => state.layout.rowButtons;
  }

  const box = (name: string) => screen.getByRole('checkbox', { name });

  it('adds the chosen action to every row and takes it off again, keeping the order chosen', async () => {
    const stored = drawStored();
    await userEvent.click(screen.getByRole('button', { name: 'Columns' }));

    await userEvent.click(box('Stop'));
    await userEvent.click(box('Run'));

    expect(stored()).toEqual(['x:stop', 'x:run']);
    expect(await screen.findByRole('button', { name: 'Run for alpha' })).toBeTruthy();
    await userEvent.click(box('Run'));
    expect(stored()).toEqual(['x:stop']);
    expect(screen.queryByRole('button', { name: 'Run for alpha' })).toBeNull();
  });

  it('keeps the order the added ones are moved to', async () => {
    const stored = drawStored();
    await userEvent.click(screen.getByRole('button', { name: 'Columns' }));
    await userEvent.click(box('Run'));
    await userEvent.click(box('Stop'));

    fireEvent.keyDown(box('Stop'), { key: 'ArrowUp', altKey: true });

    expect(stored()).toEqual(['x:stop', 'x:run']);
  });

  it('lets a fifth be added by no one, and says the limit', async () => {
    const stored = drawStored();
    await userEvent.click(screen.getByRole('button', { name: 'Columns' }));
    for (const name of ['Run', 'Stop', 'Other', 'a']) {
      await userEvent.click(box(name));
    }

    await userEvent.click(box('b'));

    expect(stored()).toHaveLength(4);
    expect(document.getElementById(box('b').getAttribute('aria-describedby') ?? '')?.textContent).toBe('4 at most');
  });
});
