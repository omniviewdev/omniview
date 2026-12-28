import type { DataTableColumn } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { FIRST_READ_MS, SAVE_DELAY_MS } from './index';
import { HOST_OWNER, useHostColumnLayout, useHostColumns, type HostColumns } from './hostColumns';
import { hostWindow } from './testing';
import { ColumnLayoutsContext, type ColumnLayoutBinding } from './useColumnLayout';

// The columns a person chose for the host's own tables (the panel's Problems and Operations, the Extensions page, the Credentials and Connections lists), which no plugin owns: the hooks that bind a table to the store of the host's owner under
// its own scope, and give it what it draws, what it is told, and the Columns command in the form its seat takes. The stores themselves are the page's (`store.test.ts`); what is under test is how a table meets one.

type Item = { readonly key: string };
const COLUMNS: ReadonlyArray<DataTableColumn<Item>> = [
  { id: 'name', header: 'Name', fit: 'id', cell: () => 'name' },
  { id: 'state', header: 'State', fit: 'fixed', width: 100, cell: () => 'state' },
  { id: 'age', header: 'Age', fit: 'fixed', width: 80, cell: () => 'age' },
];

const DOC = {
  version: 1,
  lists: {
    'host:tables/host:things': {
      columns: [{ id: 'name' }, { id: 'age' }, { id: 'state', hidden: true }],
    },
    'host:tables/host:others': { columns: [{ id: 'name' }, { id: 'age', hidden: true }] },
  },
};

/** What a table of the host read of its choices, each time it was drawn, written where a test can see it. */
const drawn: HostColumns[] = [];
const seen = (): HostColumns | undefined => drawn.at(-1);
function Table({ scope, seat }: { readonly scope: string; readonly seat?: 'lane' | 'tools' }) {
  const columns = useHostColumns(scope, COLUMNS, seat);
  drawn.push(columns);
  return (
    <section>
      <output data-testid="layout">{JSON.stringify(columns.layout ?? null)}</output>
      <output data-testid="waiting">{String(columns.waiting)}</output>
      {columns.chooser}
    </section>
  );
}

function Binding({
  scope,
  into,
}: {
  readonly scope: string;
  readonly into: Array<ColumnLayoutBinding | undefined>;
}) {
  into.push(useHostColumnLayout(scope));
  return null;
}

// The chooser's panel is a popover that jsdom hides until a rule shows it.
const shown = document.createElement('style');
shown.textContent = '[popover] { display: block !important; }';
beforeAll(() => {
  document.head.append(shown);
});

afterAll(() => {
  shown.remove();
});

beforeEach(() => {
  drawn.length = 0;
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const layoutShown = () => JSON.parse(screen.getByTestId('layout').textContent) as unknown;
const trigger = () => screen.getByRole('button', { name: 'Columns' });
const dialog = () => screen.getByRole('dialog', { name: 'Columns' });

describe('useHostColumnLayout', () => {
  it("binds a table to the store of the host's owner under the scope the table asks for, one binding for as long as the window and the scope are the same", () => {
    const { layouts } = hostWindow(DOC);
    const bindings: Array<ColumnLayoutBinding | undefined> = [];
    const tree = () => (
      <ColumnLayoutsContext.Provider value={layouts}>
        <Binding scope="host:things" into={bindings} />
      </ColumnLayoutsContext.Provider>
    );
    const { rerender } = render(tree());
    rerender(tree());
    expect(bindings).toHaveLength(2);

    expect(bindings[0]).toEqual({ store: layouts.of(HOST_OWNER), scope: 'host:things' });
    expect(new Set(bindings).size).toBe(1);
  });

  it('is nothing in a window that keeps no choices: a table with no binding draws the columns it declares', () => {
    const bindings: Array<ColumnLayoutBinding | undefined> = [];
    render(<Binding scope="host:things" into={bindings} />);
    expect(bindings).toEqual([undefined]);
  });
});

describe('useHostColumns', () => {
  it('gives a table in a window that keeps no choices nothing: no layout, no way to change it, no Columns command, and no wait', () => {
    render(<Table scope="host:things" />);
    expect(seen()).toEqual({
      layout: undefined,
      onLayoutChange: undefined,
      chooser: undefined,
      waiting: false,
    });
    expect(screen.queryByRole('button', { name: 'Columns' })).toBeNull();
  });

  it("gives the table the layout the host holds for its scope and the way to change it, and the Columns command for the table's own columns", () => {
    const { layouts } = hostWindow(DOC);
    render(
      <ColumnLayoutsContext.Provider value={layouts}>
        <Table scope="host:things" />
      </ColumnLayoutsContext.Provider>,
    );

    expect(layoutShown()).toEqual({ order: ['name', 'age', 'state'], hidden: ['state'] });
    expect(seen()?.onLayoutChange).toBeTypeOf('function');
    expect(trigger().textContent).toBe('Columns');

    fireEvent.click(trigger());
    expect(
      within(dialog())
        .getAllByRole('checkbox')
        .map((box) => [box.closest('label')?.textContent, (box as HTMLInputElement).checked]),
    ).toEqual([
      ['Age', true],
      ['State', false],
    ]);
    expect(within(dialog()).getByText('Required')).toBeInTheDocument();
  });

  it("keeps a choice made in the Columns command under the table's scope, once, and leaves the other tables' scopes as they were read", async () => {
    const { layouts, backend } = hostWindow(DOC);
    render(
      <ColumnLayoutsContext.Provider value={layouts}>
        <Table scope="host:things" />
      </ColumnLayoutsContext.Provider>,
    );

    fireEvent.click(trigger());
    fireEvent.click(within(dialog()).getByRole('checkbox', { name: 'State' }));
    expect(layoutShown()).toEqual({ order: ['name', 'age', 'state'] });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    expect(backend.swaps).toHaveLength(1);
    expect(backend.host().value).toEqual({
      version: 1,
      lists: {
        ...DOC.lists,
        'host:tables/host:things': { columns: [{ id: 'name' }, { id: 'age' }, { id: 'state' }] },
      },
    });
  });

  it('is read-only, with the reason, while the host has not answered, and says the choices could not be read when they cannot', async () => {
    const { layouts, backend } = hostWindow(DOC, { answered: false });
    render(
      <ColumnLayoutsContext.Provider value={layouts}>
        <Table scope="host:things" />
      </ColumnLayoutsContext.Provider>,
    );
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FIRST_READ_MS);
    });

    expect(seen()?.onLayoutChange).toBeUndefined();
    fireEvent.click(trigger());
    const box = within(dialog()).getByRole('checkbox', { name: 'State' });
    expect(box.getAttribute('aria-disabled')).toBe('true');
    expect(document.getElementById(box.getAttribute('aria-describedby') ?? '')?.textContent).toBe(
      'Column choices are loading',
    );

    act(() => {
      backend.fail();
    });
    expect(
      document.getElementById(
        within(dialog())
          .getByRole('checkbox', { name: 'State' })
          .getAttribute('aria-describedby') ?? '',
      )?.textContent,
    ).toBe('Column choices could not be read');
  });

  it('waits for the first read of the host, and no longer than FIRST_READ_MS: the table is not drawn with the declared columns and then moved', async () => {
    const answered = hostWindow(DOC, { answered: false });
    const { unmount } = render(
      <ColumnLayoutsContext.Provider value={answered.layouts}>
        <Table scope="host:things" />
      </ColumnLayoutsContext.Provider>,
    );
    expect(screen.getByTestId('waiting').textContent).toBe('true');

    act(() => {
      answered.backend.answer();
    });
    expect(screen.getByTestId('waiting').textContent).toBe('false');
    expect(layoutShown()).toEqual({ order: ['name', 'age', 'state'], hidden: ['state'] });
    unmount();

    const late = hostWindow(DOC, { answered: false });
    render(
      <ColumnLayoutsContext.Provider value={late.layouts}>
        <Table scope="host:things" />
      </ColumnLayoutsContext.Provider>,
    );
    expect(screen.getByTestId('waiting').textContent).toBe('true');
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FIRST_READ_MS);
    });
    expect(screen.getByTestId('waiting').textContent).toBe('false');
    expect(layoutShown()).toBeNull();
  });

  it('draws the Columns command as the icon command of a column of tools, named by its label and with its tooltip, when its seat is one', () => {
    const { layouts } = hostWindow(DOC);
    render(
      <ColumnLayoutsContext.Provider value={layouts}>
        <Table scope="host:things" seat="tools" />
      </ColumnLayoutsContext.Provider>,
    );

    expect(trigger().textContent).toBe('');
    expect(trigger()).toHaveProperty('dataset.ovShape', 'icon');
    expect(trigger().getAttribute('data-ov-tip')).toBe('Columns');
  });

  it('gives the same Columns command for as long as nothing it draws has changed: a render of the table for another reason makes no new one', () => {
    const { layouts } = hostWindow(DOC);
    // A new element each time, so that the table renders again, as it does for a tick of the rows it draws.
    const tree = () => (
      <ColumnLayoutsContext.Provider value={layouts}>
        <Table scope="host:things" />
      </ColumnLayoutsContext.Provider>
    );
    const { rerender } = render(tree());
    const first = seen()?.chooser;
    drawn.length = 0;
    rerender(tree());
    expect(drawn).toHaveLength(1);
    expect(seen()?.chooser).toBe(first);
  });
});
