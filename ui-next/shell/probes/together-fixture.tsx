// The whole window at one list over several connections, for the probe (together-probe.mjs): the real PluginHost in the new frame, over a host that is played here. Invented are the plugin (one list of gears), its
// connections and what the host says of them. `vite build` of the channel never reaches it.
//
//   ?members=10 &rows=5000   how many connections the list has, and how many rows each has
//   ?late=1                  the last connection gives its rows only when the probe says so
//
// `window.__together` has the reads: `made()` how many rows the plugin was asked to make, `arrive()` lets the late connection answer, `add(connection, name)` a new row, `change(connection, at)` one that changed.
import '@omniviewdev/kit/styles.css';
import '../../global.css';
import { MenuHost, ThemeProvider, TooltipHost } from '@omniviewdev/kit';
import type { FilterListPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import { createRoot } from 'react-dom/client';
import type {
  UnionSnapshot,
  UnionViewClient,
} from '../../../packages/omniviewdev-runtime/src/viewdata/unionView';
import type { ConnectionsApi } from '../../plugins/host/connections';
import { PluginHost } from '../../plugins/host/PluginHost';
import { NO_ROUTE } from '../../plugins/host/pages/route';
import type { PluginEntry } from '../../plugins/loader/pluginStore';
import { acme } from '../../plugins/testing';
import { addListener, tellAll } from '../../listen';
import { createPanelStore } from '..';
import { openSession, SESSION_VERSION } from '../session';

const params = new URLSearchParams(window.location.search);
const number = (name: string, fallback: number): number => Number(params.get(name) ?? fallback);
const MEMBERS = number('members', 10);
const ROWS = number('rows', 5000);
const KEYS = Array.from({ length: MEMBERS }, (_, at) => `place-${String(at)}-0123456789`);
const nameOf = (key: string): string => `place-${key.split('-')[1]}`;

type Gear = {
  readonly key: string;
  readonly name: string;
  readonly teeth: number;
  readonly state: string;
};

type Raw = { readonly teeth: number; readonly state: string };

const bodyOf = (raw: Raw) => raw as unknown as HostRecord['record'];
const rawOf = ({ record: body }: HostRecord) => body as unknown as Raw;

let made = 0;
let late = params.get('late') === '1';
const STATES = ['Running', 'Idle', 'Worn'];
const record = (connection: string, at: number, name = `gear-${String(at)}`): HostRecord => ({
  key: `${connection}/${name}`,
  addressKey: name,
  displayName: name,
  targetId: connection,
  route: undefined as unknown as HostRecord['route'],
  record: bodyOf({ teeth: at % 97, state: STATES[at % STATES.length] }),
});
const parts = new Map(
  KEYS.map((connection) => [
    connection,
    new Map(
      Array.from({ length: ROWS }, (_, at) => {
        const one = record(connection, at);
        return [one.key, one] as const;
      }),
    ),
  ]),
);

const gears: FilterListPageV1<Gear> & { readonly records: unknown } = {
  kind: 'filter-list',
  resourceType: 'type:acme/shop:/gears',
  definition: {
    title: 'Gears',
    nouns: { one: 'Gear', other: 'Gears' },
    columns: [
      {
        id: 'name',
        header: 'Name',
        fit: 'id',
        text: (row) => row.name,
        cell: (row) => row.name,
        sortKey: (row) => row.name,
      },
      {
        id: 'state',
        header: 'State',
        fit: 'flex',
        cell: (row) => row.state,
        sortKey: (row) => row.state,
      },
      {
        id: 'teeth',
        header: 'Teeth',
        fit: 'flex',
        cell: (row) => row.teeth,
        sortKey: (row) => row.teeth,
      },
    ],
    defaultSort: { column: 'name', direction: 'ascending' },
    lines: 1,
    getRowKey: (row) => row.key,
    searchText: (row) => row.name,
    rowLabel: (row) => row.name,
    filters: { fields: [] },
  },
  usePage: () => {
    throw new Error('the hook of the page was called for a list over several connections');
  },
  records: {
    reads: ['/teeth', '/state'],
    columns: ['name', 'state', 'teeth'],
    row: (one: HostRecord): Gear => {
      made += 1;
      return {
        key: one.key,
        name: one.displayName ?? '',
        teeth: Number(rawOf(one).teeth),
        state: rawOf(one).state,
      };
    },
  },
};

const contribution = acme();
const PLUGINS: readonly PluginEntry[] = [
  {
    id: 'acme',
    name: 'Acme',
    phase: 'ready',
    contribution: {
      ...contribution,
      pages: { gears },
      sidebar: {
        label: 'Acme',
        title: 'Acme',
        nodes: [{ id: 'gears', label: 'Gears', icon: 'box' }],
      },
    },
  },
];

const listeners = new Set<() => void>();
const snapshotOf = (): UnionSnapshot => {
  const said = KEYS.map((connection, at) => {
    const waits = late && at === MEMBERS - 1;
    const records = waits ? new Map<string, HostRecord>() : parts.get(connection)!;
    return {
      member: {
        connection,
        state: waits ? ('reading' as const) : ('ready' as const),
        rows: records.size,
        complete: true,
      },
      records,
      arrived: !waits,
      arriving: 0,
    };
  });
  return {
    parts: said,
    state: { phase: 'ready' } as unknown as UnionSnapshot['state'],
    answer: { members: said.map(({ member }) => member), maxRows: 50_000 },
  };
};
let snapshot = snapshotOf();
const put = (connection: string, one: HostRecord): void => {
  parts.set(connection, new Map(parts.get(connection)).set(one.key, one));
  tell();
};
const tell = (): void => {
  snapshot = snapshotOf();
  tellAll(listeners);
};
const client: UnionViewClient = {
  subscribe: (listener) => addListener(listeners, listener),
  getSnapshot: () => snapshot,
  change: async () => undefined,
  refresh: async () => undefined,
  visible: async () => undefined,
  close: async () => undefined,
};

const never = async (): Promise<never> => Promise.reject(new Error('this fixture has no such act'));
const api: ConnectionsApi = {
  accept: never,
  check: never,
  stop: never,
  remove: never,
  rename: never,
  load: never,
  start: never,
  states: async () => ({
    acme: KEYS.map((id) => ({ connection: { id, name: nameOf(id) }, readiness: 'CONNECTED' })),
  }),
  onStatus: () => () => undefined,
  onSync: () => () => undefined,
  together: { open: async () => client },
};

const session = openSession(
  { write: async () => undefined } as never,
  JSON.stringify({
    version: SESSION_VERSION,
    sets: [{ id: 'all', plugin: 'acme', connections: KEYS }],
    tabs: {
      version: 3,
      active: 'one',
      recent: ['one'],
      tabs: [
        {
          id: 'one',
          route: { plugin: 'acme', contribution: 'gears', params: { 'omniview.together': 'all' } },
          key: 'acme:all',
          pinned: false,
        },
      ],
    },
    panel: { version: 1 },
  }),
);

Reflect.set(window, '__together', {
  made: () => made,
  arrive: () => {
    late = false;
    tell();
  },
  add: (at: number, name: string) => {
    put(KEYS[at], record(KEYS[at], 1, name));
  },
  /** In one turn: nine new rows, and one that is there has another state, which puts it elsewhere in a list that is sorted by it. */
  batch: (key: string, state: string) => {
    const at = KEYS.findIndex((one) => key.startsWith(`${one}/`));
    const was = parts.get(KEYS[at])!.get(key)!;
    put(KEYS[at], { ...was, record: bodyOf({ ...rawOf(was), state }) });
    for (let n = 0; n < 9; n += 1) {
      const one = record(KEYS[0], 1, `a-nine-${String(n)}`);
      put(KEYS[0], one);
    }
  },
  change: (at: number, name: string, state: string) => {
    const was = parts.get(KEYS[at])!.get(`${KEYS[at]}/${name}`)!;
    put(KEYS[at], { ...was, record: bodyOf({ ...rawOf(was), state }) });
  },
});

const noop = (): void => undefined;
const panel = createPanelStore();
createRoot(document.getElementById('root')!).render(
  <ThemeProvider themeId={params.get('theme') ?? undefined}>
    <MenuHost>
      <PluginHost
        plugins={{ getSnapshot: () => PLUGINS, subscribe: () => noop }}
        inventory="ready"
        link={NO_ROUTE}
        session={session}
        onRetry={noop}
        onRetryInventory={noop}
        panel={panel}
        connections={api}
      />
    </MenuHost>
    <TooltipHost />
  </ThemeProvider>,
);
