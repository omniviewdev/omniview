import type * as Kit from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler, type ReactNode } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { FIRST_READ_MS, SAVE_DELAY_MS } from '../../../page/columnLayout';
import { hostWindow } from '../../../page/columnLayout/testing';
import { ColumnLayoutsContext } from '../../../page/columnLayout/useColumnLayout';
import type { OpenSubject } from '../subject';
import { createProblems } from './testing';
import { ProblemsBody } from './ProblemsBody';
import type { Condition } from './types';

// The columns a person chose for the Problems tool, which no plugin owns: the host keeps them under `host:problems`. The Columns command is in the column of tools at the left of the tool's body (the mock's `.panel__tools`); the table
// draws the layout the host holds from its first frame, and a choice costs what the kit's table says it costs. jsdom lays nothing out: the geometry of the column of tools is the probe's.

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

// The names the document files the host's tables under: the owner of the host's own tables, a slash and the table's scope.
const SCOPE = 'host:tables/host:problems';
const OTHER = 'host:tables/host:operations';

const condition = (key: string, over: Partial<Condition> = {}): Condition => ({
  key,
  severity: 'error',
  label: `Label ${key}`,
  title: `Alpha Cloud: the sentence of ${key}.`,
  source: { id: 'alpha', name: 'Alpha Cloud' },
  target: `item ${key}`,
  subject: { kind: 'plugin', plugin: 'alpha' },
  ...over,
});
const conditions = (count: number): Condition[] =>
  Array.from({ length: count }, (_, index) => condition(`c${String(index)}`));
const stored = (columns: unknown) => ({
  version: 1,
  lists: {
    [SCOPE]: { columns },
    [OTHER]: { columns: [{ id: 'operation' }, { id: 'progress', hidden: true }] },
  },
});
/** The person's choice: Source is off. */
const HIDING = [{ id: 'condition' }, { id: 'source', hidden: true }, { id: 'target' }];

type Options = {
  readonly document?: unknown;
  readonly answered?: boolean;
  readonly provided?: boolean;
};

/** The window as the screen builds it: the host's store over a stand-in for the host's saved state, started when the window is, and the body in a Profiler. */
function mount(
  rows: readonly Condition[],
  { document, answered = true, provided = true }: Options = {},
) {
  const { backend, layouts } = hostWindow(document, { answered });
  const problems = createProblems();
  if (rows.length > 0) {
    problems.say('p', rows);
  }

  const commits: string[] = [];
  const body = (
    <Profiler
      id="problems"
      onRender={(_id, phase) => {
        commits.push(phase);
      }}
    >
      <ProblemsBody details={() => null} problems={problems} open={vi.fn<OpenSubject>()} />
    </Profiler>
  );
  const view = render(
    provided ? (
      <ColumnLayoutsContext.Provider value={layouts}>{body}</ColumnLayoutsContext.Provider>
    ) : (
      body
    ),
  );
  return { view, backend, layouts, problems, commits };
}

const headers = () => screen.getAllByRole('columnheader').map((header) => header.textContent);
const tools = () => screen.getByRole('toolbar', { name: 'Problems tools' });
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
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('the Columns command of the Problems tool', () => {
  it('is in the column of tools at the left of the body, one icon command that is a Tab stop and is closed, named Columns with its tooltip', () => {
    mount(conditions(3), { document: stored(HIDING) });

    expect(tools().getAttribute('aria-orientation')).toBe('vertical');
    expect(trigger().tabIndex).toBe(0);
    expect(trigger().getAttribute('aria-expanded')).toBe('false');
    expect(trigger().textContent).toBe('');
    expect(trigger().getAttribute('data-ov-tip')).toBe('Columns');
  });

  it('stays where the tool has no problem to list: the empty state is beside it, and the table is not drawn', () => {
    mount([], { document: stored(HIDING) });
    expect(trigger()).toBeInTheDocument();
    expect(screen.getByText('No problems found')).toBeInTheDocument();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('is not drawn in a window that keeps no choices of columns, and the body is as it was: the declared columns, no handle', () => {
    mount(conditions(2), { provided: false });
    expect(screen.queryByRole('toolbar', { name: 'Problems tools' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Columns' })).toBeNull();
    expect(headers()).toEqual(['Condition', 'Source', 'Target', 'Actions']);
    expect(document.querySelector('[data-ov-resize]')).toBeNull();
  });

  it('lists the column of connections by its name while no row names one', () => {
    mount(conditions(1), { document: stored([...HIDING, { id: 'connection' }]) });
    fireEvent.click(trigger());
    expect(box('Connection').checked).toBe(true);
    expect(headers()).not.toContain('Connection');
    expect(within(dialog()).queryByText('connection')).toBeNull();
  });

  it("lists the columns the table draws, the Condition as required and the row's commands not at all, and one a person hid unchecked", () => {
    mount(conditions(1), { document: stored(HIDING) });
    fireEvent.click(trigger());

    expect(
      within(dialog())
        .getAllByRole('checkbox')
        .map((one) => [one.closest('label')?.textContent, (one as HTMLInputElement).checked]),
    ).toEqual([
      ['Source', false],
      ['Connection', true],
      ['Target', true],
    ]);
    expect(within(dialog()).getByText('Required')).toBeInTheDocument();
    expect(within(dialog()).queryByText('Actions')).toBeNull();
  });
});

describe('the columns the host holds for the Problems tool', () => {
  it('draws them from the first frame, and calls the cell of a column that is hidden for no row', () => {
    mount(conditions(3), { document: stored(HIDING) });

    expect(headers()).toEqual(['Condition', 'Target', 'Actions']);
    expect(held.tables).toHaveLength(1);
    expect(lastTable()?.layout).toEqual({
      order: ['condition', 'source', 'target'],
      hidden: ['source'],
    });
    expect(held.cells.get('condition')).toBe(3);
    expect(held.cells.get('source')).toBeUndefined();
  });

  it('draws the one row that changed and no other, in the columns that are drawn: the table is handed the columns and the layout it had', () => {
    const rows = conditions(3);
    const { problems, commits } = mount(rows, { document: stored(HIDING) });
    const before = lastTable();
    held.cells.clear();
    commits.length = 0;

    act(() => {
      problems.say(
        'p',
        rows.map((row, index) => (index === 1 ? { ...row, label: 'Another label' } : row)),
      );
    });

    expect(commits).toEqual(['update']);
    expect(lastTable().columns).toBe(before.columns);
    expect(lastTable().layout).toBe(before.layout);
    expect(Object.fromEntries(held.cells)).toEqual({ condition: 1, target: 1, open: 1 });
  });

  it('applies them to the table that has the fix commands as well: it is the same list under the same ids', () => {
    mount(
      [
        condition('f', { fixes: [{ label: 'Restart the plugin', run: vi.fn() }] }),
        ...conditions(2),
      ],
      { document: stored(HIDING) },
    );
    expect(headers()).toEqual(['Condition', 'Target', 'Actions']);
    expect(held.cells.get('source')).toBeUndefined();
  });

  it('holds the drawing while the first read of the host is out, and draws the declared columns, with no way to change them, when it does not answer in FIRST_READ_MS', async () => {
    const { backend } = mount(conditions(3), { document: stored(HIDING), answered: false });
    expect(screen.queryByRole('region', { name: 'Problems' })).toBeNull();
    expect(held.tables).toHaveLength(0);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(FIRST_READ_MS);
    });
    expect(headers()).toEqual(['Condition', 'Source', 'Target', 'Actions']);
    expect(lastTable()?.onLayoutChange).toBeUndefined();

    act(() => {
      backend.answer();
    });
    expect(headers()).toEqual(['Condition', 'Target', 'Actions']);
  });
});

describe('what a choice costs the Problems tool', () => {
  it('is one commit to show or hide a column, and each row in view is drawn once', () => {
    const { commits } = mount(conditions(3), { document: stored(HIDING) });
    fireEvent.click(trigger());
    held.cells.clear();
    commits.length = 0;

    fireEvent.click(box('Source'));

    expect(commits).toEqual(['update']);
    expect(headers()).toEqual(['Condition', 'Source', 'Target', 'Actions']);
    expect(held.cells.get('condition')).toBe(3);
    expect(held.cells.get('source')).toBe(3);
  });

  it('is no row at all to give a column a width by the keys of its handle', () => {
    const { commits } = mount(conditions(3), { document: stored(HIDING) });
    held.cells.clear();
    commits.length = 0;

    const handle = handleOf('target');
    handle.focus();
    act(() => {
      handle.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true }),
      );
    });

    expect(lastTable()?.layout?.widths?.target).toBeGreaterThan(200);
    expect(commits).toEqual(['update']);
    expect([...held.cells.keys()]).toEqual([]);
  });

  it("writes the choice once, for the scope of the tool, and leaves the other tables' lists as they were read", async () => {
    const { backend } = mount(conditions(2), { document: stored(HIDING) });
    fireEvent.click(trigger());
    fireEvent.click(box('Source'));
    fireEvent.click(box('Target'));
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
            { id: 'condition' },
            { id: 'source' },
            { id: 'connection' },
            { id: 'target', hidden: true },
          ],
        },
        [OTHER]: { columns: [{ id: 'operation' }, { id: 'progress', hidden: true }] },
      },
    });
  });
});

describe('the choices persist', () => {
  it("for the tool's scope, across a start of the window, and a change of another table's choices commits nothing here", async () => {
    const first = mount(conditions(2), { document: stored(HIDING) });
    fireEvent.click(trigger());
    fireEvent.click(box('Source'));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    const kept = first.backend.host().value;
    first.view.unmount();
    held.tables.length = 0;

    // The next start: a new window, a new store, over what the host holds.
    const next = mount(conditions(2), { document: kept });
    expect(headers()).toEqual(['Condition', 'Source', 'Target', 'Actions']);
    expect(held.tables).toHaveLength(1);

    next.commits.length = 0;
    held.cells.clear();
    const current = next.backend.host().value as {
      readonly lists: Readonly<Record<string, unknown>>;
    };
    act(() => {
      next.backend.remote({
        version: 1,
        lists: {
          ...current.lists,
          [OTHER]: { columns: [{ id: 'operation' }, { id: 'started', hidden: true }] },
        },
      });
    });
    expect(next.commits).toEqual([]);
    expect([...held.cells.keys()]).toEqual([]);
  });
});
