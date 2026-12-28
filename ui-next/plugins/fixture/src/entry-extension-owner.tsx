import {
  Button,
  CardGrid,
  Link,
  Notice,
  PageHeader,
  ResourceCard,
  Stack,
  Text,
  useMenu,
  type DataTableColumn,
  type MenuItem,
} from '@omniviewdev/kit';
import {
  pluginData,
  typeVisualKey,
  useBinding,
  useResolvedResourceTarget,
  type PluginData,
} from '@omniviewdev/runtime/ui/v2';
import { useCallback, useMemo, useState, useSyncExternalStore } from 'react';
import type {
  ContextV1,
  ContributionV1,
  CustomPageContextV1,
  CustomPageV1,
  DetailPageV1,
  DetailPageViewV1,
  DetailSource,
  DetailView,
  ListPageV1,
  ListPageViewV1,
  ListSource,
  OverviewPageV1,
  RowDetail,
  SidebarContextV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { laneOf } from './lane';

// The owner of the extension pair (`fixture-x-owner`, build.mjs `writeExtensionPair`): the plugin that places the points its contributor (`fixture-y-peer`) binds to, written the way an owner writes its pages. Its points are the contract package's, which the packager
// turns into `assets/extensions.v2.json` (packages/omniviewdev-vite-plugin/scripts/fixtures/extension-pair.ts); this bundle places each by its local ID and holds the facts the contract declares for it. A list of three things; the detail page of one, with a tab outlet, an Overview
// that has a section outlet for each of two points, a header menu outlet that follows two items of its own, and a sidebar outlet; and the overview of a connection, whose header menu has no item of its own. The menu point of the detail page's header is placed in the rows of the list (the row's
// facts: `manager` and `tags` of the thing in the row) and in the header of the list, and by a custom page of the owner's, the board, in the header's overflow and in the menu of each of its cards, through `context.extensions.menu` (EX7b). The list says where each row's page is (`rowDetail`, EX7c), so that an item that opens a tab opens the row's own page with that tab selected: the list's rows are keyed by the thing's name and its page names a thing by its uid, as a plugin whose rows are keyed by a read does, so `rowDetail` states the uid in its `key`, and the page states the tab points it places (`tabPoints`). A second list, the tasks, is the place of the
// contributor's commands (EX8): its rows and its header publish the point's facts with `kind` Task, which none of the contributor's other items is for, so what its menus hold is the commands alone; it is reached by its address and is no leaf of the sidebar. The lobby adds the three verbs a custom page has to open things (LH1): "Settings" shows the
// window's Settings on this plugin's own page (the process declares one setting, so the page exists), "Open page" opens the owner's `note` page, another page read in no connection, with a parameter, and "New window" opens a connected connection in a window of its own, which a browser has none of. Its process is the connections fixture's
// (`../connections-process`): a route is a page in a connection, and an outlet is placed only in one that is connected. The lobby also shows a quick view of a widget in the window's right region (LH4c): "Inspect" shows a record, "Inspect another" replaces it in place, and the record's own menu is a `useMenu` of the lobby that `context.extensions.menu` adds the contributors' items to.

type Thing = {
  readonly name: string;
  readonly uid: string;
  readonly manager: string;
  readonly used: number;
  readonly tags: readonly string[];
  readonly zone?: string;
};

// `tags` is a list fact of the tab and the menu: the contributor's `Gated` tab is listed for the thing whose list includes `on`, which is the first and only one. `zone` is the one fact of the Overview's `where` section that the owner may not know: the second thing's zone is not
// known, so its page gives the section no `zone` at all, which the contributor's card for it says, and the others' say their zone.
const THINGS: readonly Thing[] = [
  { name: 'alpha', uid: 'uid-alpha', manager: 'tools', used: 3, tags: ['on'], zone: 'eu' },
  { name: 'beta', uid: 'uid-beta', manager: 'other', used: 5, tags: [] },
  { name: 'gamma', uid: 'uid-gamma', manager: 'tools', used: 7, tags: ['off'], zone: 'us' },
];

const PLUGIN_NAME = 'Seam Extension Owner';
const refreshNothing = async (): Promise<void> => undefined;

/** Where a thing's page is: the target of the row's link and the list's `rowDetail`, one function, so that the two cannot disagree. The page names the thing by its uid, which is not the key of its row. */
const pageOf = ({ name, uid }: Thing): RowDetail => ({ page: 'thing', params: { name }, key: uid });

const COLUMNS: ReadonlyArray<DataTableColumn<Thing>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'flex',
    width: 160,
    text: (row) => row.name,
    cell: (row) => <Link to={pageOf(row)}>{row.name}</Link>,
    sortKey: (row) => row.name,
  },
  {
    id: 'manager',
    header: 'Manager',
    fit: 'fixed',
    width: 120,
    cell: (row) => <Text tone="muted">{row.manager}</Text>,
  },
];

/** The facts a thing gives the owner's menu point (`kind`, `manager` and the list `tags`): what a contributor's item tests and is told, whether the menu is the page header's, a row's or a card's. */
const factsOf = ({ manager, tags }: Thing) => ({ kind: 'Thing', manager, tags });
/** The facts of the header of the list and of the board: the first manager's, so that the contributor's items, which are for that one, are offered. */
const HEADER_FACTS = { kind: 'Thing', manager: 'tools', tags: [] as readonly string[] };
const HEADER_OUTLET = { point: 'actions', context: HEADER_FACTS };

function useThings({ route }: ContextV1): ListPageViewV1<Thing> {
  const source = useMemo<ListSource<Thing>>(
    () => ({
      state: { kind: 'ready' },
      rows: THINGS,
      complete: true,
      refreshing: false,
      refresh: refreshNothing,
    }),
    [],
  );
  return {
    frame: {
      tab: { title: 'Things', icon: 'box' },
      path: [PLUGIN_NAME, 'Things'],
      scope: laneOf(route.connection),
    },
    source,
    headerMenuOutlet: HEADER_OUTLET,
  };
}

const thingsPage = {
  kind: 'list',
  definition: {
    title: 'Things',
    nouns: { one: 'Thing', other: 'Things' },
    columns: COLUMNS,
    lines: 1,
    getRowKey: (row) => row.name,
    searchText: (row) => `${row.name} ${row.manager}`.toLowerCase(),
    commands: { menu: [{ id: 'export', label: 'Export things', onSelect: () => undefined }] },
    rowMenu: () => [{ kind: 'action', id: 'copy', label: 'Copy name', onSelect: () => undefined }],
    rowOutlet: (row) => ({ point: 'actions', context: factsOf(row) }),
    rowDetail: pageOf,
    rowLabel: (row) => row.name,
  },
  usePage: useThings,
} satisfies ListPageV1<Thing>;

/** The thing's facts as its points declare them: `kind` and `manager` for the tab and the menu, `used` and `unit` for the section of the point whose definition moved, `used` over a capacity for the utilization section, and `name` and, where it is known, `zone` for the section that may leave it out. */
function viewOf({ name, uid, manager, used, tags, zone }: Thing): DetailView {
  const facts = { kind: 'Thing', manager, tags };
  return {
    extensionScopeKey: uid,
    tabOutlet: { point: 'tabs', context: facts },
    commands: {
      menu: [
        { id: 'copy', label: 'Copy name', onSelect: () => undefined },
        { id: 'labels', label: 'Edit labels', onSelect: () => undefined },
      ],
    },
    headerMenuOutlet: { point: 'actions', context: facts },
    tabs: {
      overview: {
        kind: 'overview',
        sections: [
          {
            id: 'facts',
            kind: 'kv',
            title: 'Facts',
            rows: [{ label: 'Manager', cell: { kind: 'text', text: manager } }],
          },
        ],
        outlets: [
          { point: 'cpu', context: { used, capacity: 10 } },
          { point: 'legacy', context: { used, unit: 'GiB' } },
          { point: 'where', context: { name, ...(zone === undefined ? {} : { zone }) } },
        ],
      },
      activity: { kind: 'custom', content: <Text tone="muted">Nothing happened lately.</Text> },
    },
  };
}

function useThing({ route }: ContextV1): DetailPageViewV1 {
  const thing = THINGS.find((candidate) => candidate.name === route.params.name);
  const source = useMemo<DetailSource>(
    () =>
      thing === undefined
        ? {
            state: { kind: 'not-found' },
            view: undefined,
            refreshing: false,
            refresh: refreshNothing,
          }
        : {
            state: { kind: 'ready' },
            view: viewOf(thing),
            refreshing: false,
            refresh: refreshNothing,
          },
    [thing],
  );
  return { scope: laneOf(route.connection), source };
}

const thingPage = {
  kind: 'detail',
  resourceType: typeVisualKey('fixture-x-owner', 'fixture::v1::Thing'),
  definition: {
    kind: 'Thing',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    list: { page: 'things', label: 'Things' },
    tabPoints: ['tabs'],
    tabs: [
      { id: 'overview', label: 'Overview' },
      { id: 'activity', label: 'Activity' },
    ],
  },
  usePage: useThing,
} satisfies DetailPageV1;

/** A page that names a REAL object, one its own process serves (`connections-process`): the host reads it, and what others add at the host's own points of a resource appears on this page only. */
function useItem({ route }: ContextV1): DetailPageViewV1 {
  const name = route.params.name ?? '';
  const connection = route.connection ?? '';
  const source = useMemo<DetailSource>(
    () => ({
      state: { kind: 'ready' },
      refreshing: false,
      refresh: refreshNothing,
      view: {
        extensionScopeKey: `item:${name}`,
        tabs: {
          overview: {
            kind: 'overview',
            sections: [
              {
                id: 'facts',
                kind: 'kv',
                title: 'Facts',
                rows: [{ label: 'Name', cell: { kind: 'text', text: name } }],
              },
            ],
          },
        },
      },
    }),
    [name],
  );
  // The object as the host names it, read through the host: by its record the host's own points of a resource stand on this page.
  const target = useResolvedResourceTarget({
    pluginID: 'fixture-x-owner',
    route: { connection },
    type: 'fixture::v1::Item',
  }).data;
  const object = useMemo(
    () =>
      target && {
        source: 'object' as const,
        plugin: 'fixture-x-owner',
        subject: {
          route: target.target.route,
          reference: {
            address: {
              provider: target.target.provider,
              authority: target.target.authority,
              type: target.target.type,
              scope: [],
              id: name,
            },
          },
        },
      },
    [target, name],
  );
  const read = useBinding(object).data;
  const record = useCallback(() => read, [read]);
  const resourceReference = read?.record.reference;
  return { scope: laneOf(route.connection), source, resourceReference, record };
}

const itemPage = {
  kind: 'detail',
  resourceType: typeVisualKey('fixture-x-owner', 'fixture::v1::Item'),
  definition: {
    kind: 'Item',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    list: { page: 'things', label: 'Things' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: useItem,
} satisfies DetailPageV1;

/** The page of a connection: an overview whose header menu has no item of the owner's own, so that what the contributor adds is all of it. Its facts are those of the things it leads with. */
function useOverview({ route }: ContextV1): DetailPageViewV1 {
  const source = useMemo<DetailSource>(
    () => ({
      state: { kind: 'ready' },
      refreshing: false,
      refresh: refreshNothing,
      view: {
        extensionScopeKey: route.connection ?? 'plugin',
        headerMenuOutlet: { point: 'actions', context: { kind: 'Thing', manager: 'tools' } },
        tabs: {
          overview: {
            kind: 'overview',
            sections: [
              {
                id: 'facts',
                kind: 'kv',
                title: 'Facts',
                rows: [{ label: 'Things', cell: { kind: 'text', text: String(THINGS.length) } }],
              },
            ],
          },
        },
      },
    }),
    [route.connection],
  );
  return { scope: laneOf(route.connection), source };
}

const overviewPage = {
  kind: 'overview',
  definition: {
    title: 'Overview',
    tile: { icon: 'server' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: useOverview,
} satisfies OverviewPageV1;

/**
 * The sidebar point's facts: `loaded` once the window has the connection's row, then the connection's labels as the host lists them (`key=value`), read as any hook of a plugin reads its connections. An entry that tests `loaded` is listed in every connection whose facts arrived, so a check can tell a connection
 * with no label from facts that never came; `Gated tools` tests `tier=one`, which the first connection has and the second does not. Until the window has listed the connections the facts are not known yet, which the hook says by answering nothing.
 */
function useCapabilities({
  route,
  connections,
}: SidebarContextV1): Readonly<Record<string, readonly string[]>> | undefined {
  const { loaded, connections: rows } = useSyncExternalStore(
    connections.subscribe,
    connections.getSnapshot,
  );
  return useMemo(() => {
    const row = rows.find((candidate) => candidate.key === route.connection);
    return loaded && row !== undefined
      ? {
          capabilities: [
            'loaded',
            ...Object.entries(row.labels).map(([key, value]) => `${key}=${value}`),
          ],
        }
      : undefined;
  }, [loaded, rows, route.connection]);
}

type Task = { readonly name: string; readonly manager: string };
// Two tasks with another manager each, and the header of the list a third: the contributor's commands are told the facts of the place they were chosen in, so what each says of its manager is how the check tells the three apart.
const TASKS: readonly Task[] = [
  { name: 'compile', manager: 'tools' },
  { name: 'deploy', manager: 'cluster' },
];
/** The row key is opaque (`row:` and 64 hex). The seam checks that the consent request carries the key separately from the display label, and the result names only the row. */
const TASK_ROW_KEYS: Readonly<Record<string, string>> = {
  compile: 'row:3c9a1f0e5b7d4a28c6e19d02f84b5a7731e0c9d4b6a82f15e7d03c4a96b1f8e2',
  deploy: 'row:99af82bc5dc6cb92d21a77fb3acba267c959f829eb2831deb7e2e0735e438774',
};
/** What a task is, in the facts of its menus. A check changes it (`window.__fixtureTaskKind`) to take the commands out of a row's menu while one of them runs: a Task is what the contributor's commands are for. */
const taskKind = { value: 'Task' };
Reflect.set(window, '__fixtureTaskKind', (kind: string) => {
  taskKind.value = kind;
});
/** The facts a task gives the owner's menu point, in a row and in the header of the list: a `Task` has no `tags`. */
const taskFacts = ({ manager }: Task) => ({
  kind: taskKind.value,
  manager,
  tags: [] as readonly string[],
});
const TASK_COLUMNS: ReadonlyArray<DataTableColumn<Task>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'flex',
    width: 160,
    text: (row) => row.name,
    cell: (row) => <Text>{row.name}</Text>,
    sortKey: (row) => row.name,
  },
  {
    id: 'manager',
    header: 'Manager',
    fit: 'fixed',
    width: 120,
    cell: (row) => <Text tone="muted">{row.manager}</Text>,
  },
];

function useTasks({ route }: ContextV1): ListPageViewV1<Task> {
  const source = useMemo<ListSource<Task>>(
    () => ({
      state: { kind: 'ready' },
      rows: TASKS,
      complete: true,
      refreshing: false,
      refresh: refreshNothing,
    }),
    [],
  );
  return {
    frame: {
      tab: { title: 'Tasks', icon: 'box' },
      path: [PLUGIN_NAME, 'Tasks'],
      scope: laneOf(route.connection),
    },
    source,
    headerMenuOutlet: { point: 'actions', context: taskFacts({ name: 'all', manager: 'fleet' }) },
  };
}

const tasksPage = {
  kind: 'list',
  definition: {
    title: 'Tasks',
    nouns: { one: 'Task', other: 'Tasks' },
    columns: TASK_COLUMNS,
    lines: 1,
    getRowKey: (row) => TASK_ROW_KEYS[row.name] ?? row.name,
    searchText: (row) => `${row.name} ${row.manager}`.toLowerCase(),
    commands: { menu: [{ id: 'export', label: 'Export tasks', onSelect: () => undefined }] },
    rowMenu: () => [{ kind: 'action', id: 'copy', label: 'Copy name', onSelect: () => undefined }],
    rowOutlet: (row) => ({ point: 'actions', context: taskFacts(row) }),
    rowLabel: (row) => row.name,
  },
  usePage: useTasks,
} satisfies ListPageV1<Task>;

const BOARD_ITEMS: readonly MenuItem[] = [
  { kind: 'action', id: 'pin', label: 'Pin to board', onSelect: () => undefined },
];

/** The quick view's own menu items (LH4c), apart from the board's so that a check can tell which menu "More actions" opened. */
const QUICK_ITEMS: readonly MenuItem[] = [
  { kind: 'action', id: 'archive', label: 'Archive widget', onSelect: () => undefined },
];

/**
 * The lobby's presses, in a key of the owner's own saved data (LH2): the count outlives the page, and a window that shows the lobby follows a press made in another. A name that an entry gains is optional (a host that predates it leaves it out), so the plugin tests for it
 * before it asks, and a host without `pluginData` shows a lobby with no counter.
 */
const presses =
  typeof pluginData === 'function'
    ? pluginData({ pluginID: 'fixture-x-owner', key: 'lobby-presses' })
    : undefined;

/** A press adds one to what the store holds, and tries again, on what the store has read, when another window pressed first. */
async function press(store: PluginData): Promise<void> {
  for (let attempt = 0; attempt < 4; attempt += 1) {
    const held = store.getSnapshot();
    const next = (typeof held.value === 'number' ? held.value : 0) + 1;
    if ((await store.swap(held.revision, next)).kind !== 'conflict') {
      return;
    }
  }
}

function LobbyPresses({ store }: { readonly store: PluginData }) {
  const { phase, value } = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const count =
    phase === 'ready'
      ? String(typeof value === 'number' ? value : 0)
      : phase === 'loading'
        ? '…'
        : 'unavailable';
  return (
    <Stack gap={8}>
      <Notice live="status">{`Presses: ${count}`}</Notice>
      <Button
        onClick={() => {
          void press(store);
        }}
      >
        Press
      </Button>
    </Stack>
  );
}

/**
 * The board, a custom page of the owner's, with the two menus a page registers itself: a card's menu is one `useMenu` for the page, and the header's overflow is the kit's, which takes what to add. Both are made INSIDE the menu's opening, as the contract asks: the owner's item and, after a separator,
 * what contributors offer for the thing's facts (`context.extensions.menu`, which answers the owner's items as they are where nothing is offered); the header asks for the contributors' alone (an empty `own`), which it puts after its own. The same body is the board, read in a connection (its
 * sidebar can open a view, so the contributor's tool is offered), and the lobby, read in none (it has no sidebar: only information is offered).
 */
function Board({ context }: { readonly context: CustomPageContextV1 }) {
  const { extensions, route } = context;
  const cardMenu = useMenu((key) => {
    const thing = THINGS.find((candidate) => candidate.name === key);
    return thing === undefined
      ? null
      : (extensions?.menu(
          { point: 'actions', context: factsOf(thing) },
          thing.name,
          BOARD_ITEMS,
          thing.name,
        ) ?? BOARD_ITEMS);
  });
  return (
    <Stack gap={12}>
      <PageHeader
        title={route.page === 'lobby' ? 'Lobby' : 'Board'}
        tile={{ icon: 'layers' }}
        commands={{ menu: [{ id: 'sort', label: 'Sort board', onSelect: () => undefined }] }}
        extendMenu={{
          present: true,
          items: () => extensions?.menu(HEADER_OUTLET, route.page, []) ?? [],
        }}
      />
      {route.page === 'lobby' && presses !== undefined ? <LobbyPresses store={presses} /> : null}
      <CardGrid
        label="Things on the board"
        items={THINGS}
        getKey={(thing) => thing.name}
        renderCard={(thing) => (
          <ResourceCard
            title={thing.name}
            meta={thing.manager}
            menu={{ id: cardMenu, key: thing.name }}
          />
        )}
      />
    </Stack>
  );
}

/**
 * The lobby: the board's body, read in no connection, with the three verbs a custom page has to open things (LH1), each a plain control that asks the host through the page's context and holds no state of its own but what it was told. "Settings" shows the window's Settings on this plugin's own page;
 * "Open page" opens the owner's `note` page with a parameter, as a link would (the open model's smart open: this tab goes there); "New window" opens a connected connection in a window of its own, which a browser has none of, so the page says the host's sentence. A host without a member leaves the control with nothing to do.
 * "Inspect" and "Inspect another" show a quick view of a widget in the window's right region (LH4c): a record with a title, three rows (one with a Copy control), a notice for the second, a primary command and the lobby's own menu for More actions, which `context.extensions.menu` adds the contributors' items to as it does for a card, naming the widget (`about`) so that a contributed command says it was chosen for it. The page says what its
 * own callbacks did (the primary, and `onClose`), so that a check sees that they ran.
 */
function Lobby({ context }: { readonly context: CustomPageContextV1 }) {
  const { connections, openPage, settings, inspector, extensions } = context;
  const view = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  const [said, setSaid] = useState('');
  const [inspected, setInspected] = useState('');
  const connected = view.connections.find((connection) => connection.state === 'connected');
  const quick = useMenu((key) =>
    key === undefined
      ? null
      : (extensions?.menu(
          { point: 'actions', context: factsOf(THINGS[0]) },
          key,
          QUICK_ITEMS,
          `Widget ${key}`,
        ) ?? QUICK_ITEMS),
  );
  const inspect = (name: 'alpha' | 'beta') => {
    inspector?.show({
      title: `Widget ${name}`,
      icon: 'box',
      meta: 'Lobby fixture',
      status: { role: 'healthy', label: 'Ready' },
      rows: [
        { label: 'Kind', value: 'Widget' },
        { label: 'ID', value: `widget-${name}`, mono: true, copy: true },
        { label: 'Tags', value: [name, 'lobby'] },
      ],
      ...(name === 'beta'
        ? { notice: { tone: 'warning' as const, title: 'New', message: 'This widget is new.' } }
        : {}),
      primary: {
        label: 'Open widget',
        onSelect: () => {
          setInspected(`Opened ${name}`);
        },
      },
      menu: { id: quick, key: name },
      onClose: () => {
        setInspected('Closed');
      },
    });
  };

  return (
    <Stack gap={12}>
      <Board context={context} />
      <Stack direction="row" gap={8} align="center">
        <Button
          onClick={() => {
            settings?.open();
          }}
        >
          Settings
        </Button>
        <Button
          onClick={() => {
            openPage?.({ page: 'note', params: { topic: 'alpha' } });
          }}
        >
          Open page
        </Button>
        <Button
          disabledReason={connected === undefined ? 'No connection is connected.' : undefined}
          onClick={() => {
            if (connected !== undefined) {
              void connections.open(connected.key, { newWindow: true }).then((result) => {
                setSaid(result.ok ? 'Opened.' : result.reason);
              });
            }
          }}
        >
          New window
        </Button>
        <Button
          onClick={() => {
            inspect('alpha');
          }}
        >
          Inspect
        </Button>
        <Button
          onClick={() => {
            inspect('beta');
          }}
        >
          Inspect another
        </Button>
      </Stack>
      {said === '' ? null : (
        <Notice tone="info" live="status" data-lobby-part="answer">
          {said}
        </Notice>
      )}
      {inspected === '' ? null : (
        <Notice tone="info" live="status" data-lobby-part="inspected">
          {inspected}
        </Notice>
      )}
    </Stack>
  );
}

/** The page the lobby's "Open page" opens: another page of the owner read in no connection, which says the parameter it was opened with. */
function Note({ context }: { readonly context: CustomPageContextV1 }) {
  return (
    <Stack gap={12}>
      <PageHeader title="Note" tile={{ icon: 'layers' }} />
      <Text as="p">{`Topic: ${context.route.params.topic ?? 'none'}`}</Text>
    </Stack>
  );
}

const boardPage = {
  kind: 'custom',
  scope: 'connection',
  title: 'Board',
  icon: 'layers',
  Body: Board,
} satisfies CustomPageV1;
const lobbyPage = {
  kind: 'custom',
  scope: 'plugin',
  title: 'Lobby',
  icon: 'layers',
  Body: Lobby,
} satisfies CustomPageV1;
const notePage = {
  kind: 'custom',
  scope: 'plugin',
  title: 'Note',
  icon: 'layers',
  Body: Note,
} satisfies CustomPageV1;

export const contributionV1 = {
  plugin: { name: PLUGIN_NAME, accent: 'teal' },
  rail: { icon: 'layers', label: PLUGIN_NAME, order: 50 },
  sidebar: {
    label: 'Seam Extension Owner navigation',
    title: 'Owner',
    outlet: 'sidebar',
    nodes: [
      {
        id: 'browse',
        label: 'Browse',
        icon: 'layers',
        expanded: true,
        children: [{ id: 'things', label: 'Things', icon: 'box' }],
      },
    ],
    useOutletContext: useCapabilities,
  },
  pages: {
    things: thingsPage,
    thing: thingPage,
    item: itemPage,
    overview: overviewPage,
    board: boardPage,
    lobby: lobbyPage,
    note: notePage,
    tasks: tasksPage,
  },
  home: 'things',
} satisfies ContributionV1;
