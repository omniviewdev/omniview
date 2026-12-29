import { type Cancellable } from '@omniviewdev/runtime/api';
import type { ExtensionEdge, ExtensionOffer } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ListPageV1, ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { GraphLinkedRequest, HostRecord } from '@omniviewdev/runtime/ui/v2';
import { rowCells } from '@omniviewdev/kit';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useMemo, useState, useSyncExternalStore } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { ColumnLayoutsContext, createColumnLayouts } from '../../page/columnLayout';
import { fakeBackend } from '../../page/columnLayout/testing';
import { createDrawnRows } from '../../page/drawnRows';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { recordedState } from '../../shell/settings/model/testing';
import { acme } from '../testing';
import type { ContributedColumns } from './detail/contributedColumns';
import type { GraphSource } from './relationships/graphHost';
import type { ContributedList } from './detail/useContributedColumns';
import { unusedVerbs } from './home/homeTesting';
import { ExtensionAuthority, type ExtensionSource } from './extensions/extensionAuthority';
import { ExtensionAuthorityContext } from './extensions/extensionAuthorityContext';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { servedNeeds, setServed } from './extensions/servedNeeds';
import { NO_ROUTE } from './pages/route';

// The columns other plugins add to a plugin's list, through the host: off until ticked; the host reads the labels of every row and asks again only for a row that changed; a value that may not be told is a lock, never an empty cell; and a column
// does not come or go under the person's eyes.

const wire = vi.hoisted(() => ({
  /** Whether the module of the columns was imported. */
  loaded: false,
  calls: [] as Array<{ readonly labels: readonly string[]; readonly keys: readonly string[] }>,
  /** The labels the host holds, by key; a key that is not here is a row it does not hold. */
  held: new Map<string, Record<string, string | { readonly refused: true }>>(),
  /** While it is set, every read fails. */
  failing: false,
  /** A read that asks for this label fails. */
  failingLabel: '',
  /** The id of what alpha is linked to. */
  linked: 'gadget-1',
  /** What alpha is linked to is of a type that the person may not read. */
  withheld: false,
  /** The next read of links is thrown away as one that changes overtook. */
  overtaken: false,
  again: (): void => undefined,
}));

vi.mock('./detail/contributedColumns', async (original) => {
  wire.loaded = true;
  return original();
});

vi.mock('@omniviewdev/runtime/api', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  GraphQueryClient: { Catalog: vi.fn(async () => ({})) },
  useGraphBinding: (
    binding: { readonly read: string; readonly request: GraphLinkedRequest } | undefined,
  ) => {
    const [, again] = useState(0);
    if (binding?.read === 'linked') {
      wire.again = () => {
        again((n) => n + 1);
      };
    }

    if (binding?.read === 'linked' && wire.overtaken) {
      return {
        data: undefined,
        state: {
          phase: 'unavailable',
          error: {
            reason: 'population_changed',
            message: 'Resources changed while the graph was being read.',
          },
        },
        refresh: async () => {
          wire.overtaken = false;
          again((n) => n + 1);
        },
      };
    }

    return binding?.read !== 'linked'
      ? { data: undefined, state: { phase: 'loading' }, refresh: async () => undefined }
      : {
          state: { phase: 'ready' },
          refresh: async () => undefined,
          data: {
            // alpha is linked to three gadgets, and every other row to none.
            roots: (binding.request.roots ?? []).map(({ address }) =>
              address.id === 'alpha'
                ? {
                    found: true,
                    edges: [],
                    count: { n: 3, atLeast: false },
                    nodes: [
                      wire.withheld
                        ? {
                            resource: { pluginID: 'acme' },
                            stub: { plugin: 'acme', type: 'res:/gadgets' },
                          }
                        : {
                            resource: {
                              pluginID: 'acme',
                              route: { connection: 'north' },
                              reference: {
                                address: {
                                  provider: 'acme',
                                  type: 'res:/gadgets',
                                  scope: [],
                                  id: wire.linked,
                                },
                              },
                            },
                          },
                    ],
                  }
                : { found: true, edges: [], count: { n: 0, atLeast: false }, nodes: [] },
            ),
            coverage: { partial: false, unobserved: [] },
            truncation: {},
          },
        };
  },
}));

vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/column-labels', () => ({
  columnLabels: async (
    _plugin: string,
    _connection: string,
    _type: string,
    labels: readonly string[],
    keys: readonly string[],
  ) => {
    wire.calls.push({ labels: [...labels], keys: [...keys] });
    if (wire.calls.length > 40) {
      // A list that asks for ever: the test sees the calls, and the window is left to run.
      return new Promise<never>(() => undefined);
    }

    if (wire.failing || labels.includes(wire.failingLabel)) {
      throw new Error('the server did not answer');
    }

    return keys.map((key) => {
      const held = wire.held.get(key);
      return held === undefined
        ? null
        : {
            incarnation: `uid-${key}`,
            labels: labels.map((label) => {
              const value = held[label];
              if (value === '?') {
                return { state: 'unknown' };
              }

              if (value === undefined) {
                return { state: 'none' };
              }

              return typeof value === 'string' ? { state: 'value', value } : { state: 'refused' };
            }),
          };
    });
  },
}));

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

// jsdom hides a `[popover]` that no rule shows, and a hidden element is inaccessible to the queries: this is the rule that shows the Columns panel.
const shown = document.createElement('style');
shown.textContent = '[popover] { display: block !important; }';
document.head.append(shown);

type Row = { readonly name: string; readonly revision: string };

const listeners = new Set<() => void>();
let rows: readonly Row[] = [];
const subscribe = (notify: () => void) => {
  listeners.add(notify);
  return () => {
    listeners.delete(notify);
  };
};

function show(next: readonly Row[]) {
  act(() => {
    rows = next;
    for (const notify of listeners) {
      notify();
    }
  });
}

const rowsOf = (...names: readonly string[]): Row[] =>
  names.map((name) => ({ name, revision: '1' }));

const page: ListPageV1<Row> = {
  kind: 'list',
  resourceType: 'type:acme/res:/widgets',
  definition: {
    title: 'Widgets',
    nouns: { one: 'Widget', other: 'Widgets' },
    lines: 1,
    getRowKey: (row) => row.name,
    searchText: (row) => row.name,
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
  },
  usePage: (): ListPageViewV1<Row> => {
    const listed = useSyncExternalStore(subscribe, () => rows);
    const source = useMemo(
      () => ({
        state: { kind: 'ready' as const },
        rows: listed,
        complete: true,
        refreshing: false,
        refresh: async () => undefined,
      }),
      [listed],
    );
    return {
      frame: { tab: { title: 'Widgets', icon: 'box' }, path: ['Acme', 'Widgets'], scope: [] },
      source,
      record: recordOf,
    };
  },
};

function recordOf(row: Row): HostRecord {
  const vouched = {
    addressKey: row.name,
    route: { connection: 'north' },
    record: {
      reference: {
        address: {
          provider: 'acme',
          authority: 'a1',
          type: 'res:/widgets',
          scope: [],
          id: row.name,
        },
        incarnation: `uid-${row.name}`,
      },
      sourceRevision: row.revision,
    },
  };
  // The parts of a record that nothing here reads are left out.
  const binding: unknown = vouched;
  return binding as HostRecord;
}

const ready: PluginEntry = {
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme({ pages: { widgets: page } }),
};
const loading: PluginEntry = { id: 'acme', name: 'Acme plugin', phase: 'loading' };

const WIDGETS = [{ type: [{ provider: 'acme', type: 'res:/widgets' }] }] as const;
const column = (
  id: string,
  label: string,
  value: Readonly<Record<string, unknown>>,
): ExtensionOffer => {
  const offer: unknown = {
    id,
    label,
    kind: 'cell',
    protocol: 'host/column@1',
    requests: [],
    value,
  };
  return offer as ExtensionOffer;
};

function gears(
  offers: readonly ExtensionOffer[] = [column('pool', 'Pool', { label: 'pool' })],
  generation = 'gears-1',
  when: ReadonlyArray<Readonly<Record<string, unknown>>> = WIDGETS,
): ExtensionSource {
  const bindings: unknown = offers.map(({ id }) => ({
    offer: id,
    target: 'host/list-column',
    when,
  }));
  return {
    id: 'gears',
    name: 'Gears',
    generation,
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'gears',
      points: [],
      offers,
      bindings: bindings as readonly ExtensionEdge[],
    }),
  };
}

const never = (): Cancellable<never> =>
  Object.assign(new Promise<never>(() => undefined), { cancel: () => undefined });
const answered = <T,>(value: T): Cancellable<T> =>
  Object.assign(Promise.resolve(value), { cancel: () => undefined });
const RECORDED = recordedState([]);
const graph = {
  reads: {
    info: never,
    neighbourhood: never,
    linked: never,
    history: never,
    changes: never,
    find: never,
    path: never,
    diff: never,
    explain: never,
    dependents: never,
    coverage: never,
    catalog: never,
    actionRuns: never,
    open: never,
  },
  authority: {
    resolve: (): Cancellable<unknown> =>
      answered({ target: { authority: 'a1', provider: 'acme' } }),
  },
  catalog: (): Cancellable<unknown> => answered({ provider: 'acme', types: [] }),
  refreshLinks: never,
  recorded: {
    getSnapshot: () => RECORDED,
    subscribe: () => () => undefined,
    markNoticed: async () => undefined,
  },
  offered: () => true,
} as unknown as GraphSource;

type Mounted = {
  readonly ticked?: readonly string[];
  readonly source?: ExtensionSource;
  readonly others?: readonly ExtensionSource[];
  readonly list?: ListPageV1<Row>;
  readonly serves?: readonly string[];
};

async function mount({
  ticked = [],
  source = gears(),
  others = [],
  list = page,
  serves,
}: Mounted = {}) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([source, ...others]);
  if (serves) {
    // As the followers of catalogs answer, as soon as something asks.
    // One object: the authority takes another for another answer.
    const catalog = { provider: 'acme', types: serves, unread: [] };
    authority.subscribeSlots(() => {
      if (servedNeeds(authority) !== '') {
        setServed(authority, JSON.stringify(['acme', 'north']), catalog);
      }
    });
  }

  const backend = fakeBackend({
    version: 1,
    lists:
      ticked.length === 0
        ? {}
        : {
            'acme/type:acme/res:/widgets': {
              columns: [{ id: 'name' }, ...ticked.map((id) => ({ id }))],
            },
          },
  });
  const layouts = createColumnLayouts({
    backend,
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  layouts.activate();
  backend.answer();
  const here = { plugin: 'acme', contribution: 'widgets', params: { connection: 'north' } };
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active: 't1',
      tabs: [{ id: 't1', route: here, key: 'acme:widgets:', pinned: false, preview: false }],
    },
    rail: null,
    panel: { version: 1 },
  });
  const session = openSession(
    { read: async () => text, write: async () => undefined, keep: async () => undefined },
    text,
  );
  const listing: PluginEntry = {
    id: 'acme',
    name: 'Acme plugin',
    phase: 'ready',
    contribution: acme({ pages: { widgets: list } }),
  };
  let entries: readonly PluginEntry[] = [listing];
  const entryListeners = new Set<() => void>();
  const plugins = {
    getSnapshot: () => entries,
    subscribe: (listener: () => void) => {
      entryListeners.add(listener);
      return () => {
        entryListeners.delete(listener);
      };
    },
  };
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    session,
    graph,
    connections: {
      ...unusedVerbs,
      states: async () => ({
        acme: [{ connection: { id: 'north', name: 'north' }, readiness: 'CONNECTED' }],
      }),
      start: async () => ({ status: 'CONNECTED' }),
      onSync: () => () => undefined,
      onStatus: () => () => undefined,
    },
  };
  render(
    <ColumnLayoutsContext.Provider value={layouts}>
      <ExtensionAuthorityContext.Provider value={authority}>
        <PluginHost {...props} />
      </ExtensionAuthorityContext.Provider>
    </ColumnLayoutsContext.Provider>,
  );
  await screen.findByRole('cell', { name: rows[0].name }, { timeout: 8000 });
  /** Leaves the page and comes to it again, as a person's next visit does. */
  const arrive = (next: PluginEntry) => {
    act(() => {
      entries = [next];
      for (const listener of entryListeners) {
        listener();
      }
    });
  };

  const visitAgain = () => {
    arrive(loading);
    arrive(ready);
  };

  return { authority, visitAgain, user: userEvent.setup() };
}

const POOL = 'offer:gears/pool@label';
const header = () => screen.queryByRole('columnheader', { name: 'Pool, from Gears' });
const found = async () =>
  screen.findByRole('columnheader', { name: 'Pool, from Gears' }, { timeout: 8000 });
const names = () =>
  within(screen.getByRole('table'))
    .getAllByRole('row')
    .slice(1)
    .map((row) => within(row).getAllByRole('cell')[0].textContent);
const cellsOf = (name: string) =>
  within(screen.getByRole('cell', { name }).closest('tr')!).getAllByRole('cell');
const cellOf = (name: string) => cellsOf(name)[1];
const settle = async () =>
  act(async () => {
    await new Promise((resolve) => {
      setTimeout(resolve, 20);
    });
  });

beforeEach(() => {
  wire.calls.length = 0;
  wire.failing = false;
  wire.failingLabel = '';
  wire.linked = 'gadget-1';
  wire.withheld = false;
  wire.overtaken = false;
  wire.held.clear();
  wire.held.set('alpha', { pool: 'general' });
  wire.held.set('beta', {});
  wire.held.set('gamma', { pool: { refused: true } });
  rows = rowsOf('alpha', 'beta', 'gamma', 'delta');
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  listeners.clear();
  vi.restoreAllMocks();
});

// First: it is about a window where nothing has brought the module yet.
it('costs a list where nobody ticked a column no call, no module and no column', async () => {
  await mount();
  await settle();

  expect(header()).toBeNull();
  expect(wire.calls).toEqual([]);
  expect(wire.loaded).toBe(false);
});

describe('with the module of the columns', () => {
  // Not a static import: the test above is about a window in which nothing has imported it.
  beforeAll(async () => {
    await import('./detail/contributedColumns');
  });

  it('offers the column under its plugin when the Columns command opens, off, and draws and reads it once ticked', async () => {
    const { user } = await mount();
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const box = await screen.findByRole('checkbox', { name: 'Pool' }, { timeout: 8000 });
    expect(box).not.toBeChecked();
    expect(screen.getByText('Gears')).toBeInTheDocument();
    expect(wire.calls).toEqual([]);

    await user.click(box);

    expect(await found()).toBeInTheDocument();
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('general');
    });
  });

  it('keeps offering every column after a person unticked the last one, and draws it again when ticked', async () => {
    const { user } = await mount({
      ticked: [POOL],
      source: gears([
        column('pool', 'Pool', { label: 'pool' }),
        column('zone', 'Zone', { label: 'zone' }),
      ]),
    });
    await found();
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const box = () => screen.getByRole('checkbox', { name: 'Pool' });

    await user.click(box());
    await settle();
    expect(header()).toBeNull();
    // Shut and opened again: the panel asks anew what is offered.
    const command = screen.getByRole('button', { name: 'Columns' });
    await user.click(command);
    expect(command).toHaveAttribute('aria-expanded', 'false');
    await user.click(command);
    await settle();
    expect(box()).not.toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'Zone' })).not.toBeChecked();

    await user.click(box());
    expect(await found()).toBeInTheDocument();
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('general');
    });
  });

  it('draws a value, none, refused and not known apart, and says none of a refused value', async () => {
    await mount({ ticked: [POOL] });

    await found();
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('general');
    });
    expect(within(cellOf('beta')).getByRole('img')).toHaveAccessibleName('No Pool');
    expect(within(cellOf('gamma')).getByRole('img')).toHaveAccessibleName('Pool: Not shared.');
    expect(within(cellOf('delta')).getByRole('img')).toHaveAccessibleName(
      'Pool: The host does not hold this row.',
    );
  });

  it('asks for 5,000 rows in 5 calls and for nothing while the person scrolls', async () => {
    rows = rowsOf(...Array.from({ length: 5000 }, (_, index) => `w-${String(index)}`));
    await mount({ ticked: [POOL] });
    await found();
    await waitFor(() => {
      expect(wire.calls).toHaveLength(5);
    });

    expect(wire.calls.map((call) => call.keys.length)).toEqual([1000, 1000, 1000, 1000, 1000]);
    const region = screen.getByRole('region', { name: 'Widgets' });
    for (const top of [2400, 48_000, 0]) {
      Object.defineProperty(region, 'scrollTop', { configurable: true, value: top });
      act(() => {
        region.dispatchEvent(new Event('scroll'));
      });
    }

    await settle();
    expect(wire.calls).toHaveLength(5);
  });

  it('asks for one row when one row changed, and keeps what it knows of it while it is read', async () => {
    // Every row is held: one that is not is asked again with the next change.
    wire.held.set('delta', {});
    await mount({ ticked: [POOL] });
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('general');
    });
    wire.calls.length = 0;
    wire.held.set('alpha', { pool: 'spot' });

    show([{ name: 'alpha', revision: '2' }, ...rows.slice(1)]);

    expect(cellOf('alpha')).toHaveTextContent('general');
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('spot');
    });
    expect(wire.calls).toEqual([{ labels: ['pool'], keys: ['alpha'] }]);

    // Another row object of the same revision says nothing changed.
    wire.calls.length = 0;
    show(rows.map((row) => ({ ...row })));
    await settle();
    expect(wire.calls).toEqual([]);
  });

  it('keeps a value whose next read failed, muted and with when it was read, and says not known of a row it has none of', async () => {
    await mount({ ticked: [POOL] });
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('general');
    });
    wire.failing = true;

    show([{ name: 'alpha', revision: '2' }, ...rows.slice(1), { name: 'epsilon', revision: '1' }]);

    await waitFor(() => {
      expect(within(cellOf('epsilon')).getByRole('img')).toHaveAccessibleName(
        'Pool: Could not be read.',
      );
    });
    expect(cellOf('alpha')).toHaveTextContent('general');
    expect(within(cellOf('alpha')).getByText('general').getAttribute('data-ov-tip')).toMatch(
      /^\S+ · Read \d/,
    );
  });

  it('sorts by the column, none and not known last, and draws the rows once in that order at the next visit', async () => {
    wire.held.set('alpha', { pool: 'spot' });
    wire.held.set('beta', { pool: 'general' });
    const { user, visitAgain } = await mount({ ticked: [POOL] });
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('spot');
    });
    await user.click(within(await found()).getByRole('button', { name: 'Pool' }));
    expect(names()).toEqual(['beta', 'alpha', 'gamma', 'delta']);

    // Every order the rows are drawn in, from the next visit on.
    const drawn = new Set<string>();
    const observer = new MutationObserver(() => {
      const order = [...document.querySelectorAll('tbody tr[data-ov-index] td:first-child')]
        .map((cell) => cell.textContent)
        .join();
      if (order !== '') {
        drawn.add(order);
      }
    });
    observer.observe(document.body, { childList: true, subtree: true, characterData: true });
    visitAgain();

    await waitFor(() => {
      expect(drawn.size).toBeGreaterThan(0);
    });
    await settle();
    observer.disconnect();
    expect([...drawn]).toEqual(['beta,alpha,gamma,delta']);
  });

  it('keeps the column as it is when its plugin is loaded again, changed, while the list is open', async () => {
    const { authority } = await mount({ ticked: [POOL] });
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('general');
    });
    wire.calls.length = 0;

    await act(async () =>
      authority.replaceSources([gears([column('pool', 'Pool', { label: 'other' })], 'gears-2')]),
    );
    await settle();

    expect(header()).toBeInTheDocument();
    expect(cellOf('alpha')).toHaveTextContent('general');
    expect(wire.calls).toEqual([]);
  });

  it('leaves a column of a plugin that was turned off until the next visit, and gives it back when it is on', async () => {
    const { authority, visitAgain } = await mount({ ticked: [POOL] });
    await found();

    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set(['gears/pool']) });
    });
    await settle();
    expect(header()).toBeInTheDocument();

    visitAgain();
    await screen.findByRole('cell', { name: 'alpha' });
    await settle();
    expect(header()).toBeNull();

    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set() });
    });
    await settle();
    expect(header()).toBeNull();
    visitAgain();
    expect(await found()).toBeInTheDocument();
  });

  it('says that what a row is linked to is not shared, where the person may not read it', async () => {
    wire.withheld = true;
    await mount({
      ticked: ['offer:gears/claim@linked'],
      source: gears([column('claim', 'Claim', { linked: { kind: 'gadgets' } })]),
    });

    await screen.findByRole('columnheader', { name: 'Claim, from Gears' }, { timeout: 8000 });
    await waitFor(() => {
      expect(within(cellOf('alpha')).getByRole('img')).toHaveAccessibleName(/Not shared/);
    });
    expect(cellOf('alpha')).not.toHaveTextContent('gadget');
  });

  it('draws the names of what a row is linked to, the first and how many more, and asks the host for no label', async () => {
    await mount({
      ticked: ['offer:gears/claim@linked'],
      source: gears([column('claim', 'Claim', { linked: { kind: 'gadgets' } })]),
    });

    await screen.findByRole('columnheader', { name: 'Claim, from Gears' }, { timeout: 8000 });
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('gadget-1 +2');
    });
    // Copy says it on one line, as the cell reads.
    expect(rowCells(cellOf('alpha'))).toContainEqual({ header: 'Claim', text: 'gadget-1 +2' });
    expect(within(cellOf('beta')).getByRole('img')).toHaveAccessibleName('No Claim');
    expect(wire.calls).toEqual([]);
  });

  it('makes a column another one only when a value of it changed, so that nothing else puts the rows in order again', async () => {
    const { followContributed } = await import('./detail/contributedColumns');
    const authority = new ExtensionAuthority();
    await authority.replaceSources([gears()]);
    let made: ContributedColumns<Row> | undefined;
    const list: { current: ContributedList<Row> } = {
      current: {
        window: undefined,
        entries: [],
        pluginID: 'acme',
        readIn: 'north',
        resourceType: 'type:acme/res:/widgets',
        recordOf,
        rows,
        columnLayout: undefined,
        memory: undefined,
        linked: undefined,
        drawn: createDrawnRows((row: Row) => row.name),
      },
    };
    const follower = followContributed<Row>(authority, list, (next) => {
      made = next;
    });
    const change = (next: readonly Row[]) => {
      list.current = { ...list.current, rows: next };
      follower.update();
    };

    const layout = { order: ['name', POOL] };
    made!.columns(layout);
    await settle();
    const before = made!.columns(layout)[0];

    change([{ name: 'alpha', revision: '2' }, ...rows.slice(1)]);
    await settle();
    expect(made!.columns(layout)[0]).toBe(before);

    wire.held.set('alpha', { pool: 'spot' });
    change([{ name: 'alpha', revision: '3' }, ...rows.slice(1)]);
    await settle();
    expect(made!.columns(layout)[0]).not.toBe(before);
    follower.stop();
  });

  it('counts a label of the condition for each row, and reads the value of the column only where it holds', async () => {
    wire.held.set('alpha', { pool: 'general', managed: 'yes' });
    wire.held.set('beta', { pool: 'general' });
    await mount({
      ticked: [POOL],
      source: gears(undefined, 'gears-1', [...WIDGETS, { label: 'managed' }]),
    });
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('general');
    });

    expect(within(cellOf('beta')).getByRole('img')).toHaveAccessibleName('No Pool');
    expect(wire.calls[0]?.labels).toEqual(['managed', 'pool']);
  });

  it('asks a record that two rows share once, and not for ever', async () => {
    const shared = (row: Row) => recordOf({ ...row, name: 'alpha' });
    const twice: ListPageV1<Row> = {
      ...page,
      usePage: (context) => ({ ...page.usePage(context), record: shared }),
    };
    rows = [
      { name: 'alpha', revision: '1' },
      { name: 'beta', revision: '2' },
    ];
    await mount({ ticked: [POOL], list: twice });
    await found();
    await settle();

    expect(wire.calls.map((call) => call.keys)).toEqual([['alpha']]);
  });

  it('says not known, and never that there is none, where the host does not know the labels of a row', async () => {
    wire.held.set('alpha', { pool: '?' });
    await mount({ ticked: [POOL] });
    await found();

    await waitFor(() => {
      expect(within(cellOf('alpha')).getByRole('img')).toHaveAccessibleName('Pool: Not known');
    });
    expect(within(cellOf('alpha')).getByRole('img')).toHaveAttribute('data-ov-tip', 'Not known');
  });

  it('asks again, when the rows next change, for what could not be read or was not held yet', async () => {
    wire.failing = true;
    await mount({ ticked: [POOL] });
    await waitFor(() => {
      expect(within(cellOf('alpha')).getByRole('img')).toHaveAccessibleName(
        'Pool: Could not be read.',
      );
    });
    wire.failing = false;

    show([...rows, { name: 'epsilon', revision: '1' }]);
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('general');
    });
    wire.held.set('delta', { pool: 'late' });
    show([...rows, { name: 'zeta', revision: '1' }]);
    await waitFor(() => {
      expect(cellOf('delta')).toHaveTextContent('late');
    });
  });

  it('draws the name of what a row is linked to without its control characters', async () => {
    wire.linked = 'gad\u202eget\u0007';
    await mount({
      ticked: ['offer:gears/claim@linked'],
      source: gears([column('claim', 'Claim', { linked: { kind: 'gadgets' } })]),
    });
    await screen.findByRole('columnheader', { name: 'Claim, from Gears' }, { timeout: 8000 });

    await waitFor(() => {
      expect(cellOf('alpha').textContent).toContain('get');
    });
    expect(cellOf('alpha').textContent).not.toMatch(/[\u0007\u202e]/u);
  });

  it('keeps each label with its own age: a read that failed for one greys no other', async () => {
    const labels = Array.from({ length: 9 }, (_, i) => `l${String(i + 1)}`);
    wire.held.set('alpha', Object.fromEntries(labels.map((label) => [label, `v-${label}`])));
    const many = (id: string, of: readonly string[]): ExtensionSource => ({
      ...gears(of.map((label) => column(label, label, { label }))),
      id,
      name: id,
      manifest: gears(of.map((label) => column(label, label, { label }))).manifest.replace(
        '"id":"gears"',
        `"id":"${id}"`,
      ),
    });
    const ids = labels.map((label, i) => `offer:${i < 5 ? 'gears' : 'cogs'}/${label}@label`);
    await mount({
      ticked: ids,
      source: many('gears', labels.slice(0, 5)),
      others: [many('cogs', labels.slice(5))],
    });
    await waitFor(() => {
      expect(cellsOf('alpha')[9]).toHaveTextContent('v-l9');
    });
    wire.failingLabel = 'l9';

    show([{ name: 'alpha', revision: '2' }, ...rows.slice(1)]);
    await waitFor(() => {
      expect(within(cellsOf('alpha')[9]).getByText('v-l9').getAttribute('data-ov-tip')).toMatch(
        /^\S+ · Read \d/,
      );
    });
    expect(within(cellsOf('alpha')[1]).getByText('v-l1')).not.toHaveAttribute('data-ov-tip');
  });

  it('gives a ticked column its place before the offers that nobody ticked, past the limit of one plugin', async () => {
    const labels = Array.from({ length: 9 }, (_, i) => `l${String(i + 1)}`);
    wire.held.set('alpha', { l9: 'ninth' });
    await mount({
      ticked: ['offer:gears/l9@label'],
      source: gears(labels.map((label) => column(label, label, { label }))),
    });

    expect(
      await screen.findByRole('columnheader', { name: 'l9, from Gears' }, { timeout: 8000 }),
    ).toBeInTheDocument();
  });

  it('draws a column only where the connection serves what its condition names', async () => {
    const when = [...WIDGETS, { serves: [{ provider: 'acme', type: 'res:/sprockets' }] }];
    const source = gears(undefined, 'gears-1', when);
    const yes = await mount({ ticked: [POOL], source, serves: ['res:/sprockets'] });
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('general');
    });
    expect(servedNeeds(yes.authority)).not.toEqual('');
    cleanup();
    listeners.clear();
    wire.calls.length = 0;

    // The connection says no while the list still waits: the column is never drawn.
    await mount({ ticked: [POOL], source, serves: ['res:/widgets'] });
    await screen.findByRole('cell', { name: 'alpha' });
    await settle();

    expect(header()).toBeNull();
    expect(wire.calls).toEqual([]);
  });

  it('keeps the values of 20,000 rows at most, reads a row past them while it is on screen, and gives no order then', async () => {
    const { followContributed } = await import('./detail/contributedColumns');
    const authority = new ExtensionAuthority();
    await authority.replaceSources([gears()]);
    const many = rowsOf(...Array.from({ length: 25_000 }, (_, i) => `n${String(i)}`));
    wire.held.set('n24999', { pool: 'far' });
    const drawn = createDrawnRows((row: Row) => row.name);
    drawn.list(many, recordOf);
    let made: ContributedColumns<Row> | undefined;
    const list: { current: ContributedList<Row> } = {
      current: {
        window: undefined,
        entries: [],
        pluginID: 'acme',
        readIn: 'north',
        resourceType: 'type:acme/res:/widgets',
        recordOf,
        rows: many,
        columnLayout: undefined,
        memory: undefined,
        linked: undefined,
        drawn,
      },
    };
    const follower = followContributed<Row>(authority, list, (next) => {
      made = next;
    });
    const layout = { order: ['name', POOL] };
    made!.columns(layout);
    await settle();

    expect(wire.calls.flatMap((call) => call.keys)).toHaveLength(19_000);
    const column = made!.columns(layout)[0];
    expect(column.sortKey).toBeUndefined();
    wire.calls.length = 0;
    const cell = render(<>{column.cell(many[24_999])}</>);
    drawn.report(['n24999']);
    await waitFor(() => {
      expect(cell.container).toHaveTextContent('far');
    });
    expect(wire.calls.map((call) => call.keys)).toEqual([['n24999']]);
    follower.stop();
  }, 20_000);

  it('keeps its order while rows change, on a page that vouches only for the rows it has now', async () => {
    wire.held.set('alpha', { pool: 'spot' });
    wire.held.set('beta', { pool: 'general' });
    wire.held.set('delta', {});
    // As a page whose `record` is made anew with each set of rows.
    const fresh: ListPageV1<Row> = {
      ...page,
      usePage: (context) => {
        const view = page.usePage(context);
        const known = new Set(view.source.rows);
        return { ...view, record: (row: Row) => (known.has(row) ? recordOf(row) : undefined) };
      },
    };
    const { user } = await mount({ ticked: [POOL], list: fresh });
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('spot');
    });
    await user.click(screen.getByRole('button', { name: 'Pool' }));
    expect(names()).toEqual(['beta', 'alpha', 'gamma', 'delta']);

    show([{ name: 'alpha', revision: '2' }, { name: 'beta', revision: '2' }, ...rows.slice(2)]);
    await settle();

    expect(names()).toEqual(['beta', 'alpha', 'gamma', 'delta']);
    expect(cellOf('beta')).toHaveTextContent('general');
  });

  it('reads links again, unasked, after changes overtook the read', async () => {
    wire.overtaken = true;
    await mount({
      ticked: ['offer:gears/claim@linked'],
      source: gears([column('claim', 'Claim', { linked: { kind: 'gadgets' } })]),
    });
    await screen.findByRole('columnheader', { name: 'Claim, from Gears' }, { timeout: 8000 });
    await waitFor(() => {
      expect(within(cellOf('alpha')).getByRole('img')).toHaveAccessibleName(
        'Claim: Resources changed while the graph was being read.',
      );
    });

    await waitFor(
      () => {
        expect(cellOf('alpha')).toHaveTextContent('gadget-1 +2');
      },
      { timeout: 4000 },
    );
  }, 15_000);

  it('still calls a column by its name once its plugin is gone, and one with no name kept by its own word and plugin', async () => {
    const { user, authority, visitAgain } = await mount({ ticked: [POOL, 'offer:gone/old@label'] });
    await waitFor(() => {
      expect(cellOf('alpha')).toHaveTextContent('general');
    });
    await settle();

    await act(async () => authority.replaceSources([]));
    visitAgain();
    await screen.findByRole('cell', { name: 'alpha' });
    await user.click(screen.getByRole('button', { name: 'Columns' }));

    expect(await screen.findByRole('checkbox', { name: 'Pool, from Gears' })).toBeChecked();
    expect(screen.getByRole('checkbox', { name: 'old, from gone' })).toBeChecked();
  }, 15_000);

  it('says an old "none" of links as old, not as none', async () => {
    await mount({
      ticked: ['offer:gears/claim@linked'],
      source: gears([column('claim', 'Claim', { linked: { kind: 'gadgets' } })]),
    });
    await screen.findByRole('columnheader', { name: 'Claim, from Gears' }, { timeout: 8000 });
    await waitFor(() => {
      expect(within(cellOf('beta')).getByRole('img')).toHaveAccessibleName('No Claim');
    });

    wire.overtaken = true;
    await act(async () => {
      wire.again();
    });

    expect(within(cellOf('beta')).queryByRole('img')).toBeNull();
    expect(within(cellOf('beta')).getByText('—').getAttribute('data-ov-tip')).toMatch(
      /^No Claim · Read \d/,
    );
  });
});
