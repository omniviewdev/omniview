import { GraphQueryClient } from '@omniviewdev/runtime/api';
import type { GraphLinked, GraphLinkedRequest } from '@omniviewdev/runtime/ui/v2';
import { LinkProvider, type ResourceLinkHandler } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useEffect, useLayoutEffect, useState, useSyncExternalStore } from 'react';
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest';
import { createDrawnRows, ROWS_REST_MS } from '../../../page/drawnRows';
import { useLinkedColumns } from './linkedColumns';
import type { WindowGraph } from '../relationships/graphHost';

/** The host's side of the graph views: what is open, and what each is told. */
const host = vi.hoisted(() => {
  type Snapshot = {
    readonly data: unknown;
    readonly state: {
      readonly phase: string;
      readonly error?: { readonly reason: string; readonly message: string };
    };
  };
  const LOADING: Snapshot = { data: undefined, state: { phase: 'loading' } };
  const listeners = new Set<() => void>();
  const open = new Map<string, GraphLinkedRequest>();
  const snapshots = new Map<string, Snapshot>();
  const made = {
    LOADING,
    snapshots,
    open,
    /** Every read that was opened, in order. */
    asked: [] as GraphLinkedRequest[],
    /** While held, a read that is opened is not answered. */
    held: false,
    refreshed: 0,
    answer: (_request: GraphLinkedRequest): Snapshot => LOADING,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    tell() {
      for (const [key, request] of open) {
        snapshots.set(key, made.answer(request));
      }

      listeners.forEach((listener) => {
        listener();
      });
    },
    start(key: string, request: GraphLinkedRequest) {
      made.asked.push(request);
      open.set(key, request);
      if (!made.held) {
        queueMicrotask(made.tell);
      }

      return () => {
        open.delete(key);
        snapshots.delete(key);
      };
    },
  };
  return made;
});

vi.mock('@omniviewdev/runtime/api', async (original) => {
  return {
    ...(await original<Record<string, unknown>>()),
    GraphQueryClient: { Catalog: vi.fn() },
    useGraphBinding: (binding: { readonly read: string; readonly request: GraphLinkedRequest }) => {
      const key = JSON.stringify(binding);
      const snapshot = useSyncExternalStore(
        host.subscribe,
        () => host.snapshots.get(key) ?? host.LOADING,
      );
      // The request is the key's.
      useEffect(() => host.start(key, binding.request), [key]);
      return {
        data: snapshot.data,
        state: snapshot.state,
        refresh: async () => {
          host.refreshed += 1;
        },
      };
    },
  };
});

const catalog = vi.mocked(GraphQueryClient.Catalog);

type Row = {
  readonly name: string;
  readonly connection?: string;
  readonly incarnation?: string;
  readonly broken?: true;
};
const ROUTE = { connection: 'east', authority: 'a1' };
// A record names no incarnation where its source has none, as an AWS resource's does not.
const recordOf = (row: Row) => {
  if (row.broken === true) {
    throw new Error('The page cannot vouch for this row.');
  }

  return {
    route: row.connection === undefined ? ROUTE : { connection: row.connection, authority: 'a1' },
    record: {
      reference: {
        address: { provider: 'acme', authority: 'a1', type: 'widgets', scope: [], id: row.name },
        ...(row.incarnation === undefined ? {} : { incarnation: row.incarnation }),
      },
    },
  };
};

const rowsOf = (from: number, to: number): readonly Row[] =>
  Array.from({ length: to - from }, (_, i) => ({ name: `w${String(from + i)}` }));

let weak = false;
const kinds = vi.fn(async (plugin: string) =>
  Promise.resolve({
    provider: plugin,
    types: [
      { type: 'gears', displayName: 'Gear' },
      { type: 'cogs', displayName: '' },
    ],
  }),
);
const graph = {
  getSnapshot: () => ({ weakLinks: weak }),
  relationships: {
    catalog: kinds,
    weakLinks: { subscribe: () => () => undefined, getSnapshot: () => weak },
  },
} as unknown as WindowGraph;

type Root = { readonly found: boolean; readonly n: number; readonly atLeast?: boolean };

/** An answer of the same to every root, a gear the first that is linked; `cold` says the gears are not indexed yet. */
function answered(root: Root = { found: true, n: 3 }, cold = false) {
  return (request: GraphLinkedRequest) => ({
    state: { phase: 'ready' },
    data: {
      roots: (request.roots ?? []).map(() => ({
        found: root.found,
        edges: [],
        count: { n: root.n, atLeast: root.atLeast === true },
        nodes:
          root.n === 0
            ? []
            : [
                {
                  resource: {
                    pluginID: 'acme',
                    route: { connection: 'east' },
                    reference: {
                      address: {
                        provider: 'acme',
                        type: request.types[0],
                        scope: [],
                        id: `${String(request.types[0]).slice(0, -1)}-1`,
                      },
                    },
                  },
                },
              ],
      })),
      coverage: {
        partial: cold,
        unobserved: [],
        ...(cold
          ? { indexing: [{ plugin: 'acme', connection: 'east', type: 'gears', state: 'cold' }] }
          : {}),
      },
      truncation: {},
    } as unknown as GraphLinked,
  });
}

type Columns = NonNullable<ReturnType<typeof useLinkedColumns<Row>>>;
let columns: Columns | undefined;

type HarnessProps = {
  readonly rows: readonly Row[];
  readonly order?: readonly string[];
  readonly hidden?: readonly string[];
  readonly readIn?: string;
};

// The host's side of a link: a page for no resource, until a test says which.
let pages: ResourceLinkHandler | undefined;
const linking = () => ({ hrefOf: () => '', onOpen: () => undefined, resources: pages });

function Harness(props: HarnessProps) {
  return (
    <LinkProvider handler={linking()}>
      <Listed {...props} />
    </LinkProvider>
  );
}

function Listed({ rows, order = ['linked:gears'], hidden, readIn = 'east' }: HarnessProps) {
  // The table's part: every row of the harness is mounted.
  const [register] = useState(() => createDrawnRows((row: Row) => row.name));
  useLayoutEffect(() => {
    register.list(rows, recordOf);
    register.report(rows.map((row) => row.name));
  }, [register, rows]);
  columns = useLinkedColumns(graph, 'acme', readIn, recordOf as never, rows, register);
  const drawn =
    columns
      ?.columns({ order, ...(hidden === undefined ? {} : { hidden }) })
      .filter(({ id }) => hidden?.includes(id) !== true) ?? [];
  return (
    <>
      {columns?.follower}
      <ul>
        {rows.map((row) => (
          <li key={row.name} data-testid={row.name}>
            {drawn.map((column) => (
              <span key={column.id} data-testid={`${row.name} ${column.id}`}>
                {column.cell(row)}
              </span>
            ))}
          </li>
        ))}
      </ul>
    </>
  );
}

const settle = async () =>
  act(async () => {
    await vi.dynamicImportSettled();
    // The table has rested.
    await new Promise<void>((done) => {
      setTimeout(done, ROWS_REST_MS + 10);
    });
    for (let turn = 0; turn < 8; turn += 1) {
      await new Promise<void>((done) => {
        queueMicrotask(done);
      });
    }
  });

const offer = async () => {
  columns?.offered();
  await settle();
  return columns?.offered().map(({ id, header }) => `${id} ${header}`) ?? [];
};

const roots = (request: GraphLinkedRequest | undefined) =>
  request?.roots?.map((root) => root.address.id) ?? [];
const names = (rows: readonly Row[]) => rows.map((row) => row.name);
const text = (row: string, type = 'gears') =>
  screen.getByTestId(`${row} linked:${type}`).textContent;
const reason = (row: string) =>
  screen
    .getByTestId(`${row} linked:gears`)
    .querySelector('[role="img"]')
    ?.getAttribute('data-ov-tip');

const offeredTypes = (types: ReadonlyArray<readonly [string, boolean]>, state = 'listed') => {
  // The history's part of a catalog is left out: nothing here reads it.
  const answer: unknown = {
    linkedTypes: {
      state,
      types: types.map(([type, probable]) => ({
        pluginID: 'acme',
        type,
        weak: probable,
        connection: 'east',
      })),
      truncated: false,
    },
  };
  return answer as never;
};

// The columns load their reader when one is first shown. A cold run transforms it then, which on a loaded machine took
// most of the first test's time limit: load it before the tests.
beforeAll(async () => {
  await import('./rowReads');
});

beforeEach(() => {
  pages = undefined;
  weak = false;
  columns = undefined;
  Object.assign(host, { asked: [], held: false, refreshed: 0, answer: answered() });
  host.open.clear();
  host.snapshots.clear();
  catalog.mockResolvedValue(
    offeredTypes([
      ['gears', false],
      ['cogs', true],
    ]),
  );
});
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

it('reads the rows that are drawn together, rows with no incarnation among them, and then only the ones that take their place', async () => {
  const view = render(<Harness rows={rowsOf(0, 50)} />);
  await settle();

  expect(host.asked).toHaveLength(1);
  expect(host.asked[0]).toMatchObject({
    target: { pluginID: 'acme', route: ROUTE },
    types: ['gears'],
    links: 'strong',
  });
  expect(roots(host.asked[0])).toEqual(names(rowsOf(0, 50)));
  expect(text('w0')).toBe('3 · gear-1');

  view.rerender(<Harness rows={rowsOf(50, 100)} />);
  await settle();

  expect(host.asked).toHaveLength(2);
  expect(roots(host.asked[1])).toEqual(names(rowsOf(50, 100)));
});

it('asks at most 50 rows in one read', async () => {
  render(<Harness rows={rowsOf(0, 120)} />);
  await settle();

  expect(host.asked.map((request) => roots(request).length)).toEqual([50, 50, 20]);
});

it('has one read of a column in flight, and asks next for the rows that are drawn by then', async () => {
  host.held = true;
  const view = render(<Harness rows={rowsOf(0, 10)} />);
  await settle();
  for (const from of [10, 20, 30]) {
    view.rerender(<Harness rows={rowsOf(from, from + 10)} />);
    await settle();
  }

  expect(host.asked).toHaveLength(1);

  host.held = false;
  act(() => {
    host.tell();
  });
  await settle();

  expect(host.asked).toHaveLength(2);
  expect(roots(host.asked[1])).toEqual(names(rowsOf(30, 40)));
});

it('shows what the host tells next, so that no mark of indexing and no failure is the last word', async () => {
  host.answer = answered({ found: true, n: 0, atLeast: true }, true);
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();
  expect(reason('w0')).toBe('Still listing.');

  host.answer = () => ({ data: undefined, state: { phase: 'failed' } });
  act(() => {
    host.tell();
  });
  await settle();
  // What was read stands while a later read fails.
  expect(reason('w0')).toBe('Still listing.');

  host.answer = answered();
  act(() => {
    host.tell();
  });
  await settle();
  expect(text('w0')).toBe('3 · gear-1');
});

it('says why a count is missing: a read that failed, a row the history has not, a count not known', async () => {
  host.answer = () => ({ data: undefined, state: { phase: 'failed' } });
  const view = render(<Harness rows={rowsOf(0, 1)} />);
  await settle();
  expect(reason('w0')).toBe('The read failed.');

  host.answer = answered({ found: false, n: 0 });
  view.rerender(<Harness rows={rowsOf(1, 2)} />);
  await settle();
  expect(reason('w1')).toBe('Not in the history.');

  host.answer = answered({ found: true, n: 0, atLeast: true });
  view.rerender(<Harness rows={rowsOf(2, 3)} />);
  await settle();
  expect(reason('w2')).toBe('Not known.');
});

it('reads again when the list is refreshed', async () => {
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  const rows = vi.fn(async () => Promise.resolve());
  await act(async () => {
    await columns?.refreshing(rows)();
  });
  await settle();

  expect(host.refreshed).toBe(1);
  expect(rows).toHaveBeenCalledTimes(1);
});

it('marks a lower bound, and clips a long name with the whole of it in the tip', async () => {
  host.answer = answered({ found: true, n: 3, atLeast: true });
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  expect(text('w0')).toBe('3+ · gear-1');
  // The name is cut where it is long, and the count stays.
  expect(screen.getByTestId('w0 linked:gears').querySelector('[data-ov-clip]')?.textContent).toBe(
    'gear-1',
  );
});

// The host finds the page of a resource; the cell hands it the plugin, the connection and the address it read.
it('opens the first linked resource, and names it without a link where no page shows it', async () => {
  host.answer = answered({ found: true, n: 2 });
  const opened: unknown[] = [];
  pages = {
    hrefOf: ({ plugin, connection, reference }) =>
      `#${plugin}/${connection}/${reference.address.type}/${reference.address.id}`,
    onOpen: (resource) => opened.push(resource),
  };
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  const link = screen.getByRole('link', { name: 'gear-1' });
  expect(link).toHaveAttribute('href', '#acme/east/gears/gear-1');
  fireEvent.click(link);
  expect(opened).toEqual([expect.objectContaining({ plugin: 'acme', connection: 'east' })]);
  cleanup();

  pages = { hrefOf: () => undefined, onOpen: () => undefined };
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();
  expect(screen.queryByRole('link')).toBeNull();
  expect(text('w0')).toBe('2 · gear-1');
});

it('counts a linked resource that may not be read, and names nothing of it', async () => {
  host.answer = (request) => {
    const whole = answered({ found: true, n: 2 })(request);
    return {
      ...whole,
      data: {
        ...whole.data,
        roots: whole.data.roots.map((root) => ({
          ...root,
          nodes: [{ resource: { pluginID: 'acme' }, stub: { plugin: 'acme', type: 'gears' } }],
        })),
      },
    };
  };

  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  expect(text('w0')).toBe('2');
  expect(screen.queryByRole('link')).toBeNull();
});

it('asks for the probable links when they are on', async () => {
  weak = true;
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  expect(host.asked[0]?.links).toBe('all');
});

it('reads each column apart and none that is hidden, and keeps what one shows while another is read', async () => {
  const both = ['linked:gears', 'linked:cogs'];
  const view = render(<Harness rows={rowsOf(0, 1)} order={both} hidden={['linked:cogs']} />);
  await settle();
  expect(host.asked.map((request) => request.types)).toEqual([['gears']]);

  host.held = true;
  view.rerender(<Harness rows={rowsOf(0, 1)} order={both} />);
  await settle();

  expect(text('w0')).toBe('3 · gear-1');
  expect(text('w0', 'cogs')).toBe('');
  expect(host.asked.map((request) => request.types)).toEqual([['gears'], ['cogs']]);
});

it('ends its reads with the list', async () => {
  const view = render(<Harness rows={rowsOf(0, 1)} />);
  await settle();
  expect(host.open.size).toBe(1);

  view.unmount();

  expect(host.open.size).toBe(0);
});

it.each([
  { setting: false, offered: ['linked:gears Linked: Gear'] },
  { setting: true, offered: ['linked:gears Linked: Gear', 'linked:cogs Linked: cogs'] },
])(
  'offers a type by the name its plugin gives it, one that only probable links join with those on alone ($setting)',
  async ({ setting, offered }) => {
    weak = setting;
    render(<Harness rows={rowsOf(0, 1)} />);
    await settle();

    expect(await offer()).toEqual(offered);
    expect(catalog.mock.calls[0]?.[0]).toEqual({
      target: { pluginID: 'acme', route: ROUTE },
      type: 'widgets',
    });
    // A chosen column stays under the chooser's group, so that the box that chose it keeps the focus.
    expect(columns?.columns({ order: ['linked:gears'] })[0]).toMatchObject({
      header: 'Linked: Gear',
      group: 'Linked',
    });
    // Not one of the list's own columns, so that Reset columns takes it away, as it does the column of a key.
    expect(columns?.columns({ order: ['linked:gears'] })[0]?.defaultHidden).toBe(true);
    expect(kinds).toHaveBeenCalledTimes(1);
  },
);

it.each([
  { first: 'none are listed', answer: async () => Promise.resolve(offeredTypes([])) },
  {
    first: 'not all are known',
    answer: async () => Promise.resolve(offeredTypes([], 'notKnownYet')),
  },
  { first: 'the read failed', answer: async () => Promise.reject(new Error('down')) },
])('asks again when the columns are next offered, where $first', async ({ answer }) => {
  catalog.mockImplementationOnce(answer as never);
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  expect(await offer()).toEqual(['linked:gears Linked: Gear']);
});

it('names no more of the roots in one read than a view takes, counted for each route apart', async () => {
  // Rows of some 700 characters each, on two routes in turn: twelve of a route are within one read, and twenty-four of one are not.
  const long = (from: number, to: number) =>
    rowsOf(from, to).map(({ name }, i): Row => ({
      name: name.padEnd(600, 'x'),
      connection: i % 2 === 0 ? 'east' : 'west',
    }));
  const view = render(<Harness rows={long(0, 24)} />);
  await settle();
  expect(
    host.asked.map((request) => [request.target.route.connection, roots(request).length]),
  ).toEqual([
    ['east', 12],
    ['west', 12],
  ]);
  view.unmount();
  host.asked.length = 0;

  render(<Harness rows={long(0, 40)} />);
  await settle();
  for (const request of host.asked) {
    expect(JSON.stringify(request.roots).length).toBeLessThanOrEqual(12_100);
  }

  expect(host.asked.flatMap(roots)).toHaveLength(40);
  expect(host.asked.length).toBeGreaterThan(2);
});

it.each([
  { state: { phase: 'denied' }, says: 'Not permitted.' },
  {
    state: {
      phase: 'unavailable',
      error: { reason: 'not_connected', message: 'The source is unavailable.' },
    },
    says: 'Not connected.',
  },
  {
    state: {
      phase: 'unavailable',
      error: { reason: 'not_recorded', message: 'The source is unavailable.' },
    },
    says: 'Not recorded.',
  },
])(
  'takes a count away when nothing of the row may be read any more ($says)',
  async ({ state, says }) => {
    render(<Harness rows={rowsOf(0, 1)} />);
    await settle();
    expect(text('w0')).toBe('3 · gear-1');

    host.answer = () => ({ data: undefined, state });
    act(() => {
      host.tell();
    });
    await settle();

    expect(reason('w0')).toBe(says);
  },
);

it('says of another failure what the host says of it, and keeps a count that was read', async () => {
  const state = {
    phase: 'unavailable',
    error: { reason: 'observation_timeout', message: 'The request timed out.' },
  };
  const view = render(<Harness rows={rowsOf(0, 1)} />);
  await settle();
  host.answer = () => ({ data: undefined, state });
  act(() => {
    host.tell();
  });
  await settle();
  expect(text('w0')).toBe('3 · gear-1');

  view.rerender(<Harness rows={rowsOf(1, 2)} />);
  await settle();
  expect(reason('w1')).toBe('The request timed out.');
});

it('marks a column as indexing for its own type alone', async () => {
  host.answer = (request) => {
    const made = answered({ found: true, n: 0 }, true)(request);
    return {
      ...made,
      data: {
        ...made.data,
        coverage: {
          ...made.data.coverage,
          indexing: [{ plugin: 'acme', connection: 'east', type: 'cogs', state: 'cold' }],
        },
      },
    };
  };

  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  expect(text('w0')).toBe('0');
});

it('reads the resource that took the place of a row, under the same address', async () => {
  const view = render(<Harness rows={[{ name: 'w0', incarnation: 'one' }]} />);
  await settle();
  view.rerender(<Harness rows={[{ name: 'w0', incarnation: 'two' }]} />);
  await settle();

  expect(host.asked.map((request) => request.roots?.[0]?.incarnation)).toEqual(['one', 'two']);
});

it('leaves a row empty that its page cannot vouch for, and reads the others', async () => {
  render(<Harness rows={[{ name: 'w0' }, { name: 'w1', broken: true }]} />);
  await settle();

  expect(text('w0')).toBe('3 · gear-1');
  expect(text('w1')).toBe('');
  expect(host.asked.map(roots)).toEqual([['w0']]);
});

it('reads through the connection the list is read in now, and no other', async () => {
  const view = render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  view.rerender(<Harness rows={[{ name: 'w9', connection: 'west' }]} readIn="west" />);
  await settle();

  expect(
    [...host.open.values()].map((request) => [request.target.route.connection, roots(request)]),
  ).toEqual([['west', ['w9']]]);
});

const picture = (row: string) => {
  const cell = screen.getByTestId(`${row} linked:gears`);
  const mark = cell.querySelector('[role="img"]');
  return mark === null
    ? cell.textContent
    : `${mark.getAttribute('data-ov-words') ?? 'none'}: ${String(mark.getAttribute('data-ov-tip'))}`;
};

/** No link found, while the index names the type in these states, one for each of some connections. */
const listedAs =
  (...states: readonly string[]): typeof host.answer =>
  (request) => {
    const made = answered({ found: true, n: 0, atLeast: true }, true)(request);
    const indexing = states.map((state) => ({
      plugin: 'acme',
      connection: 'east',
      type: 'gears',
      state,
    }));
    return { ...made, data: { ...made.data, coverage: { ...made.data.coverage, indexing } } };
  };

it.each([
  [
    'history off',
    () => ({
      data: undefined,
      state: { phase: 'unavailable', error: { reason: 'not_recorded', message: 'Not recorded.' } },
    }),
    'Not known: Not recorded.',
  ],
  [
    'still listing',
    answered({ found: true, n: 0, atLeast: true }, true),
    'Not known: Still listing.',
  ],
  ['read in part', listedAs('failed'), 'Not known: Not all could be read.'],
  [
    'read in part here and listed there',
    listedAs('failed', 'listing'),
    'Not known: Still listing.',
  ],
  ['found none', answered({ found: true, n: 0 }), '0'],
  [
    'not permitted',
    () => ({ data: undefined, state: { phase: 'denied' } }),
    'Not shared: Not permitted.',
  ],
])('draws %s as its own picture', async (_name, answer, drawn) => {
  host.answer = answer;
  render(<Harness rows={rowsOf(0, 1)} />);
  await settle();

  expect(picture('w0')).toBe(drawn);
});

it('shows what was read of a row at once when the row is drawn again', async () => {
  const view = render(<Harness rows={rowsOf(0, 10)} />);
  await settle();
  view.rerender(<Harness rows={rowsOf(10, 20)} />);
  await settle();

  host.held = true;
  view.rerender(<Harness rows={rowsOf(0, 10)} />);

  expect(text('w0')).toBe('3 · gear-1');
});
