import type * as Kit from '@omniviewdev/kit';
import { HoverCardHost, MenuHost, TooltipHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Profiler, type ReactElement, type ReactNode } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { FIRST_READ_MS, SAVE_DELAY_MS } from '../../page/columnLayout';
import { hostWindow, type HostWindow } from '../../page/columnLayout/testing';
import { ColumnLayoutsContext } from '../../page/columnLayout/useColumnLayout';
import type { HostConnections } from '../../plugins/host/connections';
import type { HostPageProps } from '../../plugins/host/hostPages';
import type { TabsStore } from '../../shell';
import { makeNotices, manualClock as noticesClock } from '../core/notices/testing';
import { NoticesProvider } from '../notices/context';
import { createNoticesAnnouncer } from '../notices/host';
import { installPopover, teardown } from '../notices/testing';
import { createCredentialsPage } from './CredentialsPage';
import { createTwin, fakeConnections, filled, FILLED_CONNECTIONS, manualClock } from './testing';

// The columns a person chose for the Credentials list and for the Connections list beside it, which no plugin owns: the host keeps them under `host:credentials` and `host:connections`. Both are the host's list page, which draws the
// Columns command in the end of its toolbar lane and applies the layout the host holds; what is under test is that the two lists are given the host's store under their own scope, that a list is held for the host's first read,
// and what the choices of one do to the other. What the list page does with a layout (the sort, the field columns, the cost of a choice in rows) is `page/ListPage.columns.test.tsx`'s.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 820 : 0;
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
const firstTable = () => held.tables[0] as NonNullable<Table> | undefined;

const NOW = Date.UTC(2026, 11, 7, 10, 0, 0);
// The names the document files the host's tables under: the owner of the host's own tables, a slash and the table's scope.
const CREDENTIALS = 'host:tables/host:credentials';
const CONNECTIONS = 'host:tables/host:connections';
const OTHER = 'host:tables/host:problems';

const stored = (lists: Readonly<Record<string, unknown>>) => ({
  version: 1,
  lists: { [OTHER]: { columns: [{ id: 'condition' }, { id: 'target', hidden: true }] }, ...lists },
});
/** The person's choice for the credentials: Plugin and Updated are off. */
const CREDENTIAL_CHOICE = {
  columns: [
    { id: 'name' },
    { id: 'plugin', hidden: true },
    { id: 'kind' },
    { id: 'state' },
    { id: 'used' },
    { id: 'updated', hidden: true },
  ],
};
/** The person's choice for the connections: Slot is off. */
const CONNECTION_CHOICE = {
  columns: [{ id: 'name' }, { id: 'slot', hidden: true }, { id: 'credential' }, { id: 'state' }],
};

function stubTabs(): TabsStore {
  let pageState: unknown;
  const listeners = new Set<() => void>();
  return {
    getSnapshot: () => ({}),
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    selectors: { tab: () => ({ pageState }) },
    setPageState: (_tab: string, value: unknown) => {
      pageState = value;
      for (const listener of listeners) {
        listener();
      }

      return true;
    },
  } as unknown as TabsStore;
}

const NO_PLUGINS: readonly never[] = [];
const emptyPlugins = {
  getSnapshot: () => NO_PLUGINS,
  subscribe: () => () => undefined,
} as unknown as HostPageProps['plugins'];

/** Lets every call that can finish finish: microtasks only. */
async function flush(): Promise<void> {
  await act(async () => {
    for (let turn = 0; turn < 200; turn += 1) {
      await Promise.resolve();
    }
  });
}

type Options = {
  readonly document?: unknown;
  readonly answered?: boolean;
  readonly provided?: boolean;
};

/** The window as the screen builds it: the host's store over a stand-in for the host's saved state, and the Credentials page over the credential service in memory, in a Profiler. */
async function mount({ document, answered = true, provided = true }: Options = {}) {
  const window: HostWindow = hostWindow(document, { answered });
  const twin = createTwin(filled(NOW));
  const timers = manualClock();
  const connections = fakeConnections(FILLED_CONNECTIONS);
  const page = createCredentialsPage({ client: twin.client, schedule: timers.schedule });
  const notices = makeNotices({}, noticesClock());
  const commits: string[] = [];
  const props: HostPageProps = {
    tabs: stubTabs(),
    tabId: 't1',
    plugins: emptyPlugins,
    onRetry: vi.fn(),
    openPlugin: vi.fn(),
    connections: {
      store: connections.source,
      recents: undefined,
      actions: undefined,
    } as unknown as HostConnections,
  };
  const tree = (
    <Profiler
      id="credentials"
      onRender={(_id, phase) => {
        commits.push(phase);
      }}
    >
      <page.Page {...props} />
    </Profiler>
  );
  const wrapped: ReactElement = provided ? (
    <ColumnLayoutsContext.Provider value={window.layouts}>{tree}</ColumnLayoutsContext.Provider>
  ) : (
    tree
  );
  const view = render(
    <NoticesProvider notices={{ store: notices.store, announcer: createNoticesAnnouncer() }}>
      <MenuHost>
        <HoverCardHost />
        <TooltipHost />
        {wrapped}
      </MenuHost>
    </NoticesProvider>,
  );
  await flush();
  return { view, backend: window.backend, commits };
}

const headers = () => screen.getAllByRole('columnheader').map((header) => header.textContent);
const trigger = () => screen.getByRole('button', { name: 'Columns' });
const dialog = () => screen.getByRole('dialog', { name: 'Columns' });
const box = (name: string) => within(dialog()).getByRole<HTMLInputElement>('checkbox', { name });
const seats = () => document.querySelectorAll('[data-ov-part="columns-slot"]');
const handleOf = (id: string) => {
  const handle = document.querySelector<HTMLElement>(`[data-ov-resize="${id}"]`);
  if (handle === null) {
    throw new Error(`no handle for ${id}`);
  }

  return handle;
};

const goTo = async (name: string) => {
  fireEvent.click(screen.getByRole('button', { name }));
  await flush();
};

// jsdom hides a `[popover]` that no rule shows (the setup's Popover API only marks the element): the rule that shows the chooser's panel.
const shown = document.createElement('style');
shown.textContent = '[popover] { display: block !important; }';
beforeAll(() => {
  installPopover();
  document.head.append(shown);
});

afterAll(() => {
  shown.remove();
  teardown();
});

beforeEach(() => {
  held.tables.length = 0;
  held.cells.clear();
  vi.useFakeTimers();
  vi.setSystemTime(NOW);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('the Columns command of the Credentials list', () => {
  it("is the list page's own, in the seat at the end of its toolbar lane: one button named Columns, a Tab stop, closed", async () => {
    await mount({ document: stored({ [CREDENTIALS]: CREDENTIAL_CHOICE }) });

    expect(seats()).toHaveLength(1);
    expect(within(seats()[0] as HTMLElement).getByRole('button', { name: 'Columns' })).toBe(
      trigger(),
    );
    expect(trigger().tabIndex).toBe(0);
    expect(trigger().getAttribute('aria-expanded')).toBe('false');
  });

  it('is not drawn in a window that keeps no choices of columns, and the list is as it was: every declared column', async () => {
    await mount({ provided: false });
    expect(seats()).toHaveLength(0);
    expect(screen.queryByRole('button', { name: 'Columns' })).toBeNull();
    expect(headers()).toEqual(['Name', 'Plugin', 'Kind', 'State', 'Used by', 'Updated', 'Details']);
    expect(document.querySelector('[data-ov-resize]')).toBeNull();
  });

  it("lists the columns of the list, the Name as required and the row's details control not at all, and the ones the host holds as hidden unchecked", async () => {
    await mount({ document: stored({ [CREDENTIALS]: CREDENTIAL_CHOICE }) });
    fireEvent.click(trigger());

    expect(
      within(dialog())
        .getAllByRole('checkbox')
        .map((one) => [one.closest('label')?.textContent, (one as HTMLInputElement).checked]),
    ).toEqual([
      ['Plugin', false],
      ['Kind', true],
      ['State', true],
      ['Used by', true],
      ['Updated', false],
    ]);
    expect(within(dialog()).getByText('Required')).toBeInTheDocument();
    expect(within(dialog()).queryByText('Details')).toBeNull();
  });
});

describe('the columns the host holds for the Credentials list', () => {
  it("draws them from the first frame: a column that is off has no header and no cell, a plugin's mark is not drawn for a row, and its cell is not called", async () => {
    await mount({ document: stored({ [CREDENTIALS]: CREDENTIAL_CHOICE }) });

    expect(headers()).toEqual(['Name', 'Kind', 'State', 'Used by', 'Details']);
    // The Plugin filter in the lane draws marks of its own: the rows of the table draw none.
    expect(
      within(screen.getByRole('region', { name: 'Credentials' })).queryAllByText('Atlas Deploy'),
    ).toHaveLength(0);
    expect(
      screen
        .getByRole('region', { name: 'Credentials' })
        .querySelectorAll('[data-cu-part="plugin-mark"]'),
    ).toHaveLength(0);
    expect(held.cells.get('name')).toBeGreaterThan(0);
    expect(held.cells.get('plugin')).toBeUndefined();
    expect(held.cells.get('updated')).toBeUndefined();
    // The first table the list drew already held the person's choice: it was never drawn with the declared columns and then moved.
    expect(firstTable()?.layout).toEqual({
      order: ['name', 'plugin', 'kind', 'state', 'used', 'updated'],
      hidden: ['plugin', 'updated'],
    });
  });

  it('holds the list while the first read of the host is out, and draws the declared columns, with no way to change them, when it does not answer in FIRST_READ_MS: the answer, when it comes, is applied once', async () => {
    const { backend } = await mount({
      document: stored({ [CREDENTIALS]: CREDENTIAL_CHOICE }),
      answered: false,
    });
    expect(screen.queryByRole('region', { name: 'Credentials' })).toBeNull();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(FIRST_READ_MS);
    });
    expect(headers()).toEqual(['Name', 'Plugin', 'Kind', 'State', 'Used by', 'Updated', 'Details']);
    expect(lastTable()?.onLayoutChange).toBeUndefined();

    act(() => {
      backend.answer();
    });
    expect(headers()).toEqual(['Name', 'Kind', 'State', 'Used by', 'Details']);
  });
});

describe('what a choice costs the Credentials list', () => {
  it('is one commit to show or hide a column', async () => {
    const { commits } = await mount({ document: stored({ [CREDENTIALS]: CREDENTIAL_CHOICE }) });
    fireEvent.click(trigger());
    commits.length = 0;

    fireEvent.click(box('Plugin'));

    expect(commits).toEqual(['update']);
    expect(headers()).toEqual(['Name', 'Plugin', 'Kind', 'State', 'Used by', 'Details']);
    expect(
      screen
        .getByRole('region', { name: 'Credentials' })
        .querySelectorAll('[data-cu-part="plugin-mark"]').length,
    ).toBeGreaterThan(0);
  });

  it('is no row at all to give a column a width by the keys of its handle', async () => {
    const { commits } = await mount({ document: stored({ [CREDENTIALS]: CREDENTIAL_CHOICE }) });
    expect(lastTable()?.layout?.widths).toBeUndefined();
    held.cells.clear();
    commits.length = 0;

    const handle = handleOf('kind');
    handle.focus();
    act(() => {
      handle.dispatchEvent(
        new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true }),
      );
    });

    expect(lastTable()?.layout?.widths?.kind).toBeGreaterThan(92);
    expect(commits).toEqual(['update']);
    expect([...held.cells.keys()]).toEqual([]);
  });
});

describe('the choices persist, each for the scope of its own list', () => {
  it("writes the credentials' choice once, under host:credentials, 300 ms after the last of a burst, and leaves every other list of the document as it was read", async () => {
    const { backend } = await mount({
      document: stored({ [CREDENTIALS]: CREDENTIAL_CHOICE, [CONNECTIONS]: CONNECTION_CHOICE }),
    });
    fireEvent.click(trigger());
    fireEvent.click(box('Plugin'));
    fireEvent.click(box('Kind'));
    expect(backend.swaps).toHaveLength(0);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });

    expect(backend.swaps).toHaveLength(1);
    expect(backend.host().value).toEqual({
      version: 1,
      lists: {
        [OTHER]: { columns: [{ id: 'condition' }, { id: 'target', hidden: true }] },
        [CREDENTIALS]: {
          columns: [
            { id: 'name' },
            { id: 'plugin' },
            { id: 'kind', hidden: true },
            { id: 'state' },
            { id: 'used' },
            { id: 'updated', hidden: true },
          ],
        },
        [CONNECTIONS]: CONNECTION_CHOICE,
      },
    });
  });

  it("keeps the connections' list under host:connections: its own columns, its own Columns command, and a choice there leaves the credentials' alone", async () => {
    const { backend } = await mount({
      document: stored({ [CREDENTIALS]: CREDENTIAL_CHOICE, [CONNECTIONS]: CONNECTION_CHOICE }),
    });
    await goTo('Connections');

    expect(screen.getByRole('region', { name: 'Connections' })).toBeInTheDocument();
    expect(headers()).toEqual(['Connection', 'Credential', 'State', 'Details']);
    expect(lastTable()?.layout).toEqual({
      order: ['name', 'slot', 'credential', 'state'],
      hidden: ['slot'],
    });
    fireEvent.click(trigger());
    expect(
      within(dialog())
        .getAllByRole('checkbox')
        .map((one) => [one.closest('label')?.textContent, (one as HTMLInputElement).checked]),
    ).toEqual([
      ['Slot', false],
      ['Credential', true],
      ['State', true],
    ]);
    expect(within(dialog()).getByText('Required')).toBeInTheDocument();

    fireEvent.click(box('Slot'));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    expect(backend.swaps).toHaveLength(1);
    expect(backend.host().value).toEqual({
      version: 1,
      lists: {
        [OTHER]: { columns: [{ id: 'condition' }, { id: 'target', hidden: true }] },
        [CREDENTIALS]: CREDENTIAL_CHOICE,
        [CONNECTIONS]: {
          columns: [{ id: 'name' }, { id: 'slot' }, { id: 'credential' }, { id: 'state' }],
        },
      },
    });

    // Back on the credentials: the columns it holds, and the one list the person changed is not the one that was drawn.
    await goTo('Credentials');
    expect(headers()).toEqual(['Name', 'Kind', 'State', 'Used by', 'Details']);
  });

  it('draws what was written at the first frame of the next start of the window', async () => {
    const first = await mount({ document: stored({}) });
    fireEvent.click(trigger());
    fireEvent.click(box('Updated'));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    const kept = first.backend.host().value;
    first.view.unmount();
    held.tables.length = 0;

    await mount({ document: kept });
    expect(headers()).toEqual(['Name', 'Plugin', 'Kind', 'State', 'Used by', 'Details']);
    expect(firstTable()?.layout?.hidden).toEqual(['updated']);
  });
});
