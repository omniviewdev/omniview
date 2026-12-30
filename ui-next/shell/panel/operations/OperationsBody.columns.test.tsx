import type * as Kit from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler, type ReactNode } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { FIRST_READ_MS, SAVE_DELAY_MS } from '../../../page/columnLayout';
import { hostWindow } from '../../../page/columnLayout/testing';
import { ColumnLayoutsContext } from '../../../page/columnLayout/useColumnLayout';
import { createActivityFeed, type ActivityRecordLike } from '../activity';
import type { OpenSubject } from '../subject';
import { createOperations } from './model';
import { OperationsBody } from './OperationsBody';
import { names, T0, task, units } from './testing';

// The columns a person chose for the Operations tool, which no plugin owns: the host keeps them under `host:operations`. The Columns command is in the column of tools at the left of the tool's body, as the mock puts a tool's
// commands (`.panel__tools`); the table draws the layout the host holds from its first frame, and a choice costs the table what the kit's table says it costs (docs/ui-next/optimisations.md G-C1 to G-C13). jsdom lays nothing out:
// the geometry of the column of tools is the probe's.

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
HTMLCanvasElement.prototype.getContext = () => null;

// What the table is handed, and the cells it calls: the kit's DataView is wrapped to keep hold of the table's props and to count the calls of each column's cell (the table renders a row by calling them), and delegates to the real one.
type Table = Parameters<typeof Kit.DataView<never>>[0]['table'];
const held = vi.hoisted(() => ({ tables: [] as unknown[], cells: new Map<string, number>() }));
vi.mock('@omniviewdev/kit', async (importOriginal) => {
  const kit = await importOriginal<typeof Kit>();
  return {
    ...kit,
    DataView: (props: Parameters<typeof kit.DataView>[0]) => {
      if (props.table !== undefined) {
        held.tables.push(props.table);
        for (const column of props.table.columns as ReadonlyArray<Kit.DataTableColumn<never>>) {
          if (!vi.isMockFunction(column.cell)) {
            const cell = column.cell;
            vi.spyOn(column, 'cell').mockImplementation((row): ReactNode => {
              held.cells.set(column.id, (held.cells.get(column.id) ?? 0) + 1);
              return cell(row);
            });
          }
        }
      }

      return kit.DataView(props);
    },
  };
});
const lastTable = () => held.tables.at(-1) as NonNullable<Table>;

const NOW = T0 + 30_000;
// The names the document files the host's tables under: the owner of the host's own tables, a slash and the table's scope.
const SCOPE = 'host:tables/host:operations';
const OTHER = 'host:tables/host:problems';

const records = (count: number): ActivityRecordLike[] =>
  Array.from({ length: count }, (_, index) =>
    task(`t${String(index)}`, { title: `Task ${String(index)}`, at: index }),
  );
const stored = (columns: unknown) => ({
  version: 1,
  lists: {
    [SCOPE]: { columns },
    [OTHER]: { columns: [{ id: 'condition' }, { id: 'target', hidden: true }] },
  },
});
/** The person's choice: Source and Started are off. */
const HIDING = [
  { id: 'operation' },
  { id: 'source', hidden: true },
  { id: 'target' },
  { id: 'state' },
  { id: 'progress' },
  { id: 'started', hidden: true },
];

type Options = {
  readonly document?: unknown;
  readonly answered?: boolean;
  readonly provided?: boolean;
  readonly error?: string;
};

/** The window as the screen builds it: the host's store over a stand-in for the host's saved state, started when the window is, and the body in a Profiler. */
function mount(
  feed: readonly ActivityRecordLike[],
  { document, answered = true, provided = true, error }: Options = {},
) {
  const { backend, layouts } = hostWindow(document, { answered });
  const control = createActivityFeed({
    cancel: async () => undefined,
    markRead: async () => undefined,
    clear: async () => undefined,
    restore: async () => undefined,
  });
  const operations = createOperations({ feed: control.feed, resolve: names().resolve });
  operations.attach();
  control.push(feed, error);
  const commits: string[] = [];
  const open = vi.fn<OpenSubject>();
  const body = (
    <Profiler
      id="operations"
      onRender={(_id, phase) => {
        commits.push(phase);
      }}
    >
      <OperationsBody finding={() => null} operations={operations} open={open} />
    </Profiler>
  );
  const view = render(
    provided ? (
      <ColumnLayoutsContext.Provider value={layouts}>{body}</ColumnLayoutsContext.Provider>
    ) : (
      body
    ),
  );
  return { view, backend, layouts, commits, control };
}

const headers = () => screen.getAllByRole('columnheader').map((header) => header.textContent);
const tools = () => screen.getByRole('toolbar', { name: 'Activity tools' });
const trigger = () => within(tools()).getByRole('button', { name: 'Columns' });
const dialog = () => screen.getByRole('dialog', { name: 'Columns' });
const box = (name: string) => within(dialog()).getByRole<HTMLInputElement>('checkbox', { name });
const handleOf = (id: string) => {
  const handle = document.querySelector<HTMLElement>(`[data-ov-resize="${id}"]`);
  if (handle === null) {
    throw new Error(`no handle for ${id}`);
  }

  return handle;
};

// jsdom hides a `[popover]` that no rule shows (the setup's Popover API only marks the element): the rule that shows the chooser's panel.
const shown = document.createElement('style');
shown.textContent = '[popover] { display: block !important; }';
beforeAll(() => {
  document.head.append(shown);
});

afterAll(() => {
  shown.remove();
});

beforeEach(() => {
  held.tables.length = 0;
  held.cells.clear();
  vi.useFakeTimers({ now: NOW });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('the Columns command of the Operations tool', () => {
  it('is in the column of tools at the left of the body, one icon command that is a Tab stop and is closed, named Columns with its tooltip', () => {
    mount(records(3), { document: stored(HIDING) });

    expect(tools().getAttribute('aria-orientation')).toBe('vertical');
    expect(trigger().tabIndex).toBe(0);
    expect(trigger().getAttribute('aria-expanded')).toBe('false');
    expect(trigger().textContent).toBe('');
    expect(trigger().getAttribute('data-ov-tip')).toBe('Columns');
  });

  it('stays in every state of the body: when no operation is listed, and when the activity service could not be read', () => {
    const { view } = mount([], { document: stored(HIDING) });
    expect(trigger()).toBeInTheDocument();
    expect(screen.getByText('No activity')).toBeInTheDocument();
    view.unmount();

    mount([], { document: stored(HIDING), error: 'The activity service did not answer.' });
    expect(trigger()).toBeInTheDocument();
    expect(screen.getByText("Couldn't read activity")).toBeInTheDocument();
  });

  it('is not drawn in a window that keeps no choices of columns, and the body is as it was: the declared columns, no handle', () => {
    mount(records(2), { provided: false });
    expect(screen.queryByRole('toolbar', { name: 'Activity tools' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Columns' })).toBeNull();
    expect(headers()).toEqual([
      'Activity',
      'State',
      'Progress',
      'Connection',
      'Plugin',
      'Time',
      'Actions',
    ]);
    expect(document.querySelector('[data-ov-resize]')).toBeNull();
  });

  it("lists the columns the table declares, the Operation as required and the row's commands not at all, and the ones the host holds as hidden unchecked", () => {
    mount(records(1), { document: stored(HIDING) });
    fireEvent.click(trigger());

    expect(
      within(dialog())
        .getAllByRole('checkbox')
        .map((one) => [one.closest('label')?.textContent, (one as HTMLInputElement).checked]),
    ).toEqual([
      ['Plugin', false],
      ['Connection', true],
      ['State', true],
      ['Progress', true],
      ['Time', false],
    ]);
    expect(within(dialog()).getByText('Required')).toBeInTheDocument();
    expect(within(dialog()).queryByText('Actions')).toBeNull();
  });
});

describe('the columns the host holds for the Operations tool', () => {
  it('draws them from the first frame, and calls the cell of a column that is hidden for no row: not at the mount, and not for the rows that arrive after', () => {
    mount(records(3), { document: stored(HIDING) });

    expect(headers()).toEqual(['Activity', 'Connection', 'State', 'Progress', 'Actions']);
    expect(held.tables).toHaveLength(1);
    expect(lastTable()?.layout).toEqual({
      order: ['operation', 'source', 'target', 'state', 'progress', 'started'],
      hidden: ['source', 'started'],
    });
    // Three runs and the heading over them.
    expect(held.cells.get('operation')).toBe(4);
    expect(held.cells.get('source')).toBeUndefined();
    expect(held.cells.get('started')).toBeUndefined();
  });

  it('draws the one row that changed and no other, in the columns that are drawn: the table is handed the columns and the layout it had', () => {
    const { control, commits } = mount(records(3), { document: stored(HIDING) });
    const before = lastTable();
    held.cells.clear();
    commits.length = 0;

    act(() => {
      control.push(
        control.feed
          .getSnapshot()
          .map((record) =>
            record.id === 't1'
              ? {
                  ...record,
                  presentation: { ...record.presentation, progress: units('9', '14', 'files') },
                }
              : record,
          ),
      );
    });

    expect(commits).toEqual(['update']);
    expect(lastTable().columns).toBe(before.columns);
    expect(lastTable().layout).toBe(before.layout);
    expect(Object.fromEntries(held.cells)).toEqual({
      operation: 1,
      target: 1,
      state: 1,
      progress: 1,
      actions: 1,
    });
  });

  it('holds the drawing while the first read of the host is out, then draws the layout it answers with and never the declared columns first', () => {
    mount(records(3), { document: stored(HIDING), answered: false });
    expect(screen.queryByRole('region', { name: 'Activity' })).toBeNull();
    expect(held.tables).toHaveLength(0);
  });

  it('draws the declared columns, with no way to change them, when the host does not answer in FIRST_READ_MS, and the answer, when it comes, is applied once', async () => {
    const { backend } = mount(records(3), { document: stored(HIDING), answered: false });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FIRST_READ_MS);
    });
    expect(headers()).toEqual([
      'Activity',
      'State',
      'Progress',
      'Connection',
      'Plugin',
      'Time',
      'Actions',
    ]);
    expect(lastTable()?.onLayoutChange).toBeUndefined();
    expect(document.querySelector('[data-ov-resize]')).toBeNull();

    act(() => {
      backend.answer();
    });
    expect(headers()).toEqual(['Activity', 'Connection', 'State', 'Progress', 'Actions']);
    expect(lastTable()?.onLayoutChange).toBeTypeOf('function');
  });
});

describe('what a choice costs the Operations tool', () => {
  it('is one commit to show or hide a column, and each row in view is drawn once, for the columns that are drawn', () => {
    const { commits } = mount(records(3), { document: stored(HIDING) });
    fireEvent.click(trigger());
    held.cells.clear();
    commits.length = 0;

    fireEvent.click(box('Progress'));

    expect(commits).toEqual(['update']);
    expect(headers()).toEqual(['Activity', 'Connection', 'State', 'Actions']);
    // Three runs and the heading over them.
    expect(held.cells.get('operation')).toBe(4);
    expect(held.cells.get('progress')).toBeUndefined();
    expect(box('Progress').checked).toBe(false);
  });

  it("is no row at all to give a column a width by the keys of its handle: the table commits, the rows are not drawn, and the width is the layout's", () => {
    const { commits } = mount(records(3), { document: stored(HIDING) });
    expect(lastTable()?.layout?.widths).toBeUndefined();
    held.cells.clear();
    commits.length = 0;

    const handle = handleOf('target');
    handle.focus();
    act(() => {
      handle.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true }),
      );
    });

    expect(lastTable()?.layout?.widths?.target).toBeGreaterThan(160);
    expect(commits).toEqual(['update']);
    expect([...held.cells.keys()]).toEqual([]);
  });

  it("writes the choice once, for the scope of the tool, 300 ms after the last of a burst, and leaves the other tables' lists as they were read", async () => {
    const { backend } = mount(records(2), { document: stored(HIDING) });
    fireEvent.click(trigger());
    fireEvent.click(box('Progress'));
    fireEvent.click(box('Plugin'));
    expect(backend.swaps).toHaveLength(0);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });

    expect(backend.swaps).toHaveLength(1);
    expect(backend.host().value).toEqual({
      version: 1,
      lists: {
        [SCOPE]: {
          columns: [
            { id: 'operation' },
            { id: 'source' },
            { id: 'target' },
            { id: 'state' },
            { id: 'progress', hidden: true },
            { id: 'started', hidden: true },
          ],
        },
        [OTHER]: { columns: [{ id: 'condition' }, { id: 'target', hidden: true }] },
      },
    });
  });
});

describe('the choices persist', () => {
  it("for the tool's scope, across a start of the window: what was written is drawn at the first frame of the next one, and the tool's own width is kept with it", async () => {
    const first = mount(records(2), { document: stored(HIDING) });
    const handle = handleOf('target');
    handle.focus();
    act(() => {
      handle.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true }),
      );
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    const kept = first.backend.host().value;
    first.view.unmount();
    held.tables.length = 0;

    // The next start: a new window, a new store, over what the host holds.
    mount(records(2), { document: kept });

    expect(headers()).toEqual(['Activity', 'Connection', 'State', 'Progress', 'Actions']);
    expect(held.tables).toHaveLength(1);
    expect(lastTable()?.layout?.widths?.target).toBeGreaterThan(160);
  });

  it("under its own scope: a change of another table's choices in the same document commits nothing in the tool and draws none of its rows", () => {
    const { backend, commits } = mount(records(2), { document: stored(HIDING) });
    const before = headers();
    held.cells.clear();
    commits.length = 0;

    act(() => {
      backend.remote({
        version: 1,
        lists: {
          ...stored(HIDING).lists,
          [OTHER]: { columns: [{ id: 'condition' }, { id: 'source', hidden: true }] },
        },
      });
    });

    expect(headers()).toEqual(before);
    expect(commits).toEqual([]);
    expect([...held.cells.keys()]).toEqual([]);
  });
});

it('fits the Operation column to the whole of what its cell says, the object too', () => {
  mount([
    task('alone', {
      title: 'Scale',
      source: {
        pluginID: 'alpha',
        connectionID: 'c-1',
        resource: {
          route: { connection: 'c-1' },
          reference: {
            address: {
              provider: 'alpha',
              authority: 'authority',
              type: 'inventory',
              id: 'web',
              scope: [{ dimension: 'zone', value: 'shop' }],
            },
          },
        },
      },
    }),
  ]);
  const table = lastTable();
  expect(table.columns[0]?.text?.(table.rows[1])).toBe('Scale web');
});
