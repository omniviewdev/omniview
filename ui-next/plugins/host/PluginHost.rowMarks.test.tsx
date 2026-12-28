import { type Cancellable } from '@omniviewdev/runtime/api';
import type { ListPageV1, ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { ColumnLayoutsContext, createColumnLayouts } from '../../page/columnLayout';
import { fakeBackend } from '../../page/columnLayout/testing';
import { recordedState } from '../../shell/settings/model/testing';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { acme } from '../testing';
import type { GraphSource } from './relationships/graphHost';
import { unusedVerbs } from './home/homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// The lane of marks through the host: off until ticked, then one narrow column straight after the name that says the worst open finding of each row; empty only where the checks judged the row and found nothing.

type Mark = {
  worst: string;
  open: number;
  titles: string[];
  why: string;
  unjudged: number;
  unconfirmed: number;
  snoozed: number;
  snoozedUntil: string;
  suppressed: number;
  causes: Array<{ name: string; probable: boolean }> | null;
};
const wire = vi.hoisted(() => ({
  calls: [] as Array<{
    readonly connection: string;
    readonly type: string;
    readonly rows: ReadonlyArray<{ readonly key: string }>;
  }>,
  /** Why the type is not checked. */
  why: '',
  failing: false,
  marks: new Map<string, unknown>(),
  heard: new Set<() => void>(),
  listed: new Set<() => void>(),
}));

vi.mock(
  '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/service',
  async (original) => ({
    ...(await original<Record<string, unknown>>()),
    Marks: async (request: string) => {
      const asked = JSON.parse(request) as (typeof wire.calls)[number];
      wire.calls.push(asked);
      if (wire.failing) {
        throw new Error('refused');
      }

      return {
        why: wire.why,
        rows: asked.rows.map(
          ({ key }) =>
            wire.marks.get(key) ?? {
              worst: '',
              open: 0,
              titles: [],
              why: '',
              unjudged: 0,
              unconfirmed: 0,
              snoozed: 0,
              snoozedUntil: '',
              suppressed: 0,
              causes: null,
            },
        ),
      };
    },
  }),
);

vi.mock('@omniviewdev/runtime/runtime', async (original) => {
  const actual = await original<{ Events: Record<string, unknown> }>();
  return {
    ...actual,
    Events: {
      ...actual.Events,
      On: (name: string, handler: () => void) => {
        if (name !== 'checks:findings' && name !== 'problems:changes') {
          return () => undefined;
        }

        const heard = name === 'checks:findings' ? wire.heard : wire.listed;
        heard.add(handler);
        return () => heard.delete(handler);
      },
    },
    onEventsReconnect: () => () => undefined,
  };
});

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

type Row = { readonly name: string };
const ROWS: readonly Row[] = [
  { name: 'alpha' },
  { name: 'beta' },
  { name: 'gamma' },
  { name: 'delta' },
];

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
      { id: 'zone', header: 'Zone', fit: 'fixed', width: 80, cell: () => 'east' },
    ],
  },
  usePage: (): ListPageViewV1<Row> => ({
    frame: { tab: { title: 'Widgets', icon: 'box' }, path: ['Acme', 'Widgets'], scope: [] },
    source: {
      state: { kind: 'ready' },
      rows: ROWS,
      complete: true,
      refreshing: false,
      refresh: async () => undefined,
    },
    record: (row) => {
      const vouched = {
        addressKey: row.name,
        route: { connection: 'north', authority: 'a1' },
        record: {
          reference: {
            address: {
              provider: 'acme',
              authority: 'a1',
              type: 'widgets',
              scope: [],
              id: row.name,
            },
          },
        },
      };
      // The parts of a record that nothing here reads are left out.
      const binding: unknown = vouched;
      return binding as ReturnType<NonNullable<ListPageViewV1<Row>['record']>>;
    },
  }),
};

const entries: readonly PluginEntry[] = [
  {
    id: 'acme',
    name: 'Acme plugin',
    phase: 'ready',
    contribution: acme({ pages: { widgets: page } }),
  },
];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };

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
  catalog: (): Cancellable<unknown> =>
    answered({ provider: 'acme', types: [{ type: 'gadgets', displayName: 'Gadget' }] }),
  refreshLinks: never,
  recorded: {
    getSnapshot: () => RECORDED,
    subscribe: () => () => undefined,
    markNoticed: async () => undefined,
  },
  offered: () => true,
} as unknown as GraphSource;

const mark = (patch: Partial<Mark>): Mark => ({
  worst: '',
  open: 0,
  titles: [],
  why: '',
  unjudged: 0,
  unconfirmed: 0,
  snoozed: 0,
  snoozedUntil: '',
  suppressed: 0,
  causes: null,
  ...patch,
});

beforeEach(() => {
  wire.calls.length = 0;
  wire.why = '';
  wire.failing = false;
  wire.marks.clear();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function mount(ticked: boolean, seen: readonly string[] = ['name', 'zone', 'mark:problems']) {
  const backend = fakeBackend({
    version: 1,
    lists: ticked ? { 'acme/type:acme/res:/widgets': { columns: seen.map((id) => ({ id })) } } : {},
  });
  const layouts = createColumnLayouts({
    backend,
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  layouts.activate();
  backend.answer();
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active: 't1',
      tabs: [
        {
          id: 't1',
          route: { plugin: 'acme', contribution: 'widgets', params: { connection: 'north' } },
          key: 'acme:widgets:',
          pinned: false,
          preview: false,
        },
      ],
    },
    rail: null,
    panel: { version: 1 },
  });
  const session = openSession(
    { read: async () => text, write: async () => undefined, keep: async () => undefined },
    text,
  );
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
      <PluginHost {...props} />
    </ColumnLayoutsContext.Provider>,
  );
  return userEvent.setup();
}

const found = async () =>
  screen.findByRole('columnheader', { name: 'Problems' }, { timeout: 8000 });
const cellsOf = (name: string) =>
  within(screen.getByRole('cell', { name }).closest('tr')!).getAllByRole('cell');
const laneOf = (name: string) => cellsOf(name)[1];
const settle = async () =>
  act(async () => {
    await new Promise((done) => {
      setTimeout(done, 150);
    });
  });

// First: a window where nothing has brought the module yet.
it(
  'asks nothing until the columns are opened, and then offers the lane under Marks',
  { timeout: 20_000 },
  async () => {
    const user = mount(false);
    await screen.findByRole('cell', { name: 'alpha' }, { timeout: 8000 });
    await settle();
    expect(wire.calls).toEqual([]);

    await user.click(screen.getByRole('button', { name: 'Columns' }));

    // jsdom opens no popover: the panel is in the page and counts as hidden.
    const box = await screen.findByRole(
      'checkbox',
      { name: 'Problems', hidden: true },
      { timeout: 8000 },
    );
    expect(box).not.toBeChecked();
    expect(screen.getByText('Marks')).toBeInTheDocument();
    await user.click(box);
    expect(await found()).toBeInTheDocument();
    const headers = screen
      .getAllByRole('columnheader')
      .map((header) => header.getAttribute('aria-label') ?? header.textContent);
    expect(headers.indexOf('Problems')).toBe(headers.indexOf('Name') + 1);
  },
);

it('does not offer the lane for a type that no check reads', async () => {
  wire.why = 'no-check';
  const user = mount(false);
  await screen.findByRole('cell', { name: 'alpha' }, { timeout: 8000 });
  await user.click(screen.getByRole('button', { name: 'Columns' }));
  await settle();

  expect(screen.queryByRole('checkbox', { name: 'Problems', hidden: true })).toBeNull();
  expect(screen.getByRole('checkbox', { name: 'Zone', hidden: true })).toBeChecked();
});

it('draws the worst finding with every name, keeps not known apart from none, and reads again when findings change', async () => {
  wire.marks.set('alpha', mark({ worst: 'error', open: 3, titles: ['Down', 'Slow', 'Old'] }));
  wire.marks.set('gamma', mark({ why: 'could-not-judge' }));
  wire.marks.set('delta', mark({ why: 'not-yet' }));
  mount(true);
  await found();

  await waitFor(() => {
    expect(within(laneOf('alpha')).getByRole('img')).toHaveAccessibleName(
      'Error, 3 problems: Down, Slow, Old',
    );
    expect(within(laneOf('alpha')).getByRole('img')).toHaveAttribute(
      'data-ov-tip',
      'Error, 3 problems\nDown\nSlow\nOld',
    );
  });
  expect(laneOf('alpha').querySelector('[data-ov-role]')).toHaveAttribute('data-ov-role', 'error');
  expect(laneOf('beta')).toBeEmptyDOMElement();
  expect(within(laneOf('gamma')).getByRole('img')).toHaveAccessibleName(
    'Problems: No check could judge it.',
  );
  expect(within(laneOf('delta')).queryByRole('img', { name: /problem/i })).toBeNull();
  expect(laneOf('delta')).not.toBeEmptyDOMElement();
  expect(wire.calls.at(-1)).toMatchObject({ connection: 'north', type: 'res:/widgets' });

  wire.calls.length = 0;
  wire.marks.delete('alpha');
  act(() => {
    for (const heard of wire.heard) {
      heard();
    }
  });

  await waitFor(() => {
    expect(laneOf('alpha')).toBeEmptyDOMElement();
  });
  expect(wire.calls.map((call) => call.rows.length)).toEqual([4]);
});

it('says how many more there are, and that a mark is old once a later read fails', async () => {
  wire.marks.set('alpha', mark({ worst: 'warning', open: 14, titles: ['Down', 'Slow'] }));
  mount(true);
  await found();
  await waitFor(() => {
    expect(within(laneOf('alpha')).getByRole('img')).toHaveAccessibleName(
      'Warning, 14 problems: Down, Slow, and 12 more',
    );
  });

  wire.failing = true;
  act(() => {
    for (const heard of wire.heard) {
      heard();
    }
  });

  await waitFor(() => {
    expect(within(laneOf('alpha')).getByRole('img')).toHaveAccessibleName(
      /^Warning, 14 problems: Down, Slow, and 12 more, Not read since /,
    );
  });
  expect(within(laneOf('beta')).getByRole('img')).toHaveAccessibleName(
    'Problems: Could not be read again.',
  );
});

it('shows a snoozed row quietly, names the cause, and follows the list of problems', async () => {
  wire.marks.set('alpha', mark({ snoozed: 1, snoozedUntil: '2030-01-02T03:04:00Z' }));
  wire.marks.set(
    'beta',
    mark({
      worst: 'error',
      open: 1,
      titles: ['Down'],
      causes: [{ name: 'node-1', probable: false }],
    }),
  );
  mount(true);
  await found();

  await waitFor(() => {
    expect(within(laneOf('alpha')).getByRole('img')).toHaveAccessibleName(/^Snoozed until /);
  });
  expect(within(laneOf('beta')).getByRole('img')).toHaveAccessibleName(
    'Error, 1 problem: Down, Because of node-1',
  );

  wire.marks.delete('alpha');
  act(() => {
    for (const heard of wire.listed) {
      heard();
    }
  });

  await waitFor(() => {
    expect(laneOf('alpha')).toBeEmptyDOMElement();
  });
});

it('does not leave empty a row whose findings are suppressed', async () => {
  wire.marks.set('alpha', mark({ suppressed: 1 }));
  mount(true);
  await found();

  await waitFor(() => {
    expect(within(laneOf('alpha')).getByRole('img')).toHaveAccessibleName('Suppressed');
  });
});

it('keeps the lane straight after the name when the list has a column the saved layout does not know', async () => {
  mount(true, ['name', 'mark:problems']);
  await found();

  const headers = screen
    .getAllByRole('columnheader')
    .map((header) => header.getAttribute('aria-label') ?? header.textContent);
  expect(headers.indexOf('Problems')).toBe(headers.indexOf('Name') + 1);
  expect(headers).toContain('Zone');
});
