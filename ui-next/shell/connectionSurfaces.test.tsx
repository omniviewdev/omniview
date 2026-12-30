import { CONNECTIONS } from './settings/view/historyWords';
import { RunView } from './activity/run/RunView';
import { FailureFacts } from '../graph/view/FailureFacts';
import { Users } from './data-sources-page/parts/Users';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  Avatar,
  MenuHost,
  Sheet,
  menuTrigger,
  ThemeProvider,
  useMenu,
  ValuePicker,
} from '@omniviewdev/kit';
import type * as Api from '@omniviewdev/runtime/api';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  act,
  cleanup,
  fireEvent,
  render as draw,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createElement, type ReactElement, type ReactNode } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { ConsentPage } from '../../consent-ui/ConsentPage';
import { ActionConfirm } from '../consent/ActionConfirm';
import { GRAPH_PAGE } from '../graph/route';
import {
  CHOSE_RINGS,
  fakeConnections as graphConnections,
  fakeKinds,
  fakeRecorded,
  fakeTimers,
  info,
  settle,
} from '../graph/testing';
import { createGraphBody } from '../graph/view/GraphPage';
import { ActionPlace } from '../plugins/host/actions/ActionPlace';
import { fakeFindingService } from '../plugins/host/checks/testing';
import { FindingDetail } from '../plugins/host/checks/FindingDetail';
import type { ConnectionsApi } from '../plugins/host/connections/api';
import type { ActionItemV1 } from '../plugins/host/actions/types';
import type { FieldState } from './core/fields';
import { ConnectionNames } from './connections/connectionName';
import { ConnectionQuestion } from '../plugins/host/connections/ConnectionQuestion';
import { createMoves } from '../plugins/host/connections/moves';
import { createQuestions } from '../plugins/host/connections/questions';
import { SignInPrompt } from '../plugins/host/connections/SignInPrompt';
import { createConnectionVerbs } from '../plugins/host/connections/verbs';
import { connectionsHostsOf } from '../plugins/host/connections/connectionsHost';
import { Home } from '../plugins/host/home/Home';
import { CardSheet } from '../plugins/host/organization/CardSheet';
import { cardHost } from '../plugins/host/organization/cardTesting';
import { homeModelOf } from '../plugins/host/home/homeModel';
import {
  connection,
  connectionStore,
  hostConnections,
  unusedVerbs,
} from '../plugins/host/home/homeTesting';
import { HOST_PLUGIN } from './hostPages';
import { askedRecord } from '../plugins/host/detail/inspectRecord';
import { QuickView } from '../plugins/host/detail/QuickView';
import { tabContextOf } from '../plugins/host/pages/tabContext';
import { PluginHost } from '../plugins/host/PluginHost';
import type { PluginEntry } from '../plugins/loader/pluginStore';
import { acme, answering, widgetPage } from '../plugins/testing';
import { createGraphDouble } from '../testing/graphDouble';
import { LeftOpenRow } from './activity/leftopen/LeftOpenRow';
import { ChecksSettings } from './checks-settings/ChecksSettings';
import { fakeChecksSettings } from './checks-settings/testing';
import { createTabsStore } from './core/tabs';
import { createCredentialsPage } from './credentials-page/CredentialsPage';
import * as credentials from './credentials-page/testing';
import { createDataSourcesPage } from './data-sources-page/DataSourcesPage';
import { source, tabStrip, world } from './data-sources-page/testing';
import { Row } from './panel/ports/PortsRow';
import { ScopeLane } from './ScopeLane';
import { AgentAccessSettings } from './settings/view/AgentAccess';
import { ClearChoice } from './settings/view/ClearChoice';
import { GraphHistoryConnections } from './settings/view/GraphHistoryConnections';
import { GraphHistoryOlderDetails } from './settings/view/GraphHistoryOlderDetails';
import { agentRow, category, setting } from './settings/model/testing';
import { flyoutItems } from './sidebarMenus';
import { TargetCell } from './panel/TargetCell';
import { Tree } from './Tree';
import { createHostProblems } from '../plugins/host/problems/store';
import { fakeProblemsService } from '../plugins/host/problems/testing';
import ProblemsTool from '../plugins/host/problems/ProblemsTool';
import { PanelProvider } from './panel/context';
import AllSessions from './panel/AllSessions';
import { SessionCard } from './panel/SessionCard';
import Held from '../plugins/host/pages/Held';
import { Matches } from '../plugins/host/resource-visuals-page/Matches';
import { createPanelStore } from './core/panel';
import { Shell } from './Shell';
import { staticTabs, STATIC_RAIL } from './testing';
import { staticPanel } from './panel/testing';
import { createActivityFeed } from './panel/activity';
import { ProblemsBody } from './panel/problems/ProblemsBody';
import { createProblems } from './panel/problems/testing';
import { createOperations } from './panel/operations/model';
import { OperationsBody } from './panel/operations/OperationsBody';
import { names as knownNames, task } from './panel/operations/testing';
import type { HostConnections } from './connections/contracts';
import type { RecordedStore } from './settings/model/recordedConnections';
import AllTabs from './tabs/AllTabs';
import { TabCard } from './tabs/TabCard';
import { TabsProvider } from './tabs/context';
import type { EnvironmentSource } from './organization/contracts';
import { EnvironmentsContext } from './organization/environment';
import type { Environment } from './organization/types';
import { IdentityEditor } from '../plugins/host/connections/IdentityEditor';
import { StaticShell } from './testing';

const graph = vi.hoisted(() => ({ use: undefined as ((binding: unknown) => unknown) | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => graph.use?.(binding),
}));

// The rule of a connection's identity: whatever names a connection draws its tile beside the name. `SURFACES` is the one list of the places that do: each is drawn here as the window draws it, through its own store or by a person's steps, with a
// connection of a name that nothing else has, and every element that says the name must have a tile in its own row. A place that is new is added here; one that has no tile is in `WITHOUT` with the reason.

/** Says of each connection which one it is, so that a sheet that asks for another is noticed. */
const SAID = new Map<string, Environment>();
const environments: EnvironmentSource = {
  of: (plugin, key) => {
    const id = `${plugin}/${key}`;
    const said = SAID.get(id) ?? { word: `Of ${id}`, production: true };
    SAID.set(id, said);
    return said;
  },
  follow: () => () => undefined,
};
const Environments = ({ children }: { readonly children: ReactNode }) => (
  <EnvironmentsContext value={environments}>{children}</EnvironmentsContext>
);
const render = (surface: ReactElement) => draw(surface, { wrapper: Environments });

const NAME = 'Quorrum';
const NORTH = { plugin: 'acme', key: 'q-1', name: NAME };
const IDENTITY = connectionIdentity(NORTH);
const quiet = (): undefined => undefined;

/** The places that say a connection in words alone. */
const WITHOUT: ReadonlyArray<{ readonly selector: string; readonly why: string }> = [
  {
    selector: 'nav[aria-label="Current resource"]',
    why: 'the path in the status bar is one line of small text, and the scope lane over the page has the tile',
  },
  {
    selector: '[aria-label="Open tabs"]',
    why: 'a tab has its own glyph, and its card has the tile',
  },
  {
    selector: '[role="status"], [role="log"], [aria-live], [hidden]',
    why: 'read by assistive technology alone',
  },
  {
    selector: '[data-palette-part="row"] [class*="context"]',
    why: 'the muted words after the name of a row of the search say where it is, as the path in the status bar does; its glyph is of what the row opens',
  },
  {
    selector: '[data-palette-row*="disconnect:"]',
    why: 'the row is a command, and wears the glyph of what it does; the row of the connection itself has the tile',
  },
];

/** How far above the text of a name its tile may be: the name, the box that cuts it, the row. */
const REACH = 3;
/** The tile beside a name is in its cell: that of another cell is another connection's, or of the same one said twice. */
const CELL = 'td, th, li, dd';
const TILE = '[data-ov-part="avatar"]';

/** What says the name with no tile beside it. */
function untiled(root: HTMLElement): string[] {
  const found: string[] = [];
  let said = 0;
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
    const cut = node.parentElement?.closest('[data-shell-part="cutName"]');
    // A name that is cut in its middle is in two parts: it is said once, by the whole of it.
    if (cut && node.parentElement !== cut.querySelector('[data-shell-part="cutHead"] *')) {
      continue;
    }

    const parentElement = cut?.parentElement ?? node.parentElement;
    if (
      parentElement === null ||
      (cut ?? node).textContent?.includes(NAME) !== true ||
      WITHOUT.some(({ selector }) => parentElement.closest(selector) !== null)
    ) {
      continue;
    }

    said += 1;
    let near = parentElement;
    for (
      let step = 0;
      step < REACH &&
      near.parentElement !== null &&
      !near.matches(CELL) &&
      near.querySelector(TILE) === null;
      step += 1
    ) {
      near = near.parentElement;
    }

    if (near.querySelector(TILE) === null) {
      found.push(parentElement.outerHTML.slice(0, 200));
    }
  }

  // What is a tile alone, in a narrow column, says the name to assistive technology.
  for (const control of root.querySelectorAll(`[aria-label="${NAME}"]:not([role="region"])`)) {
    if (!control.textContent.includes(NAME)) {
      said += 1;
      if (control.querySelector(TILE) === null) {
        found.push(control.outerHTML.slice(0, 200));
      }
    }
  }

  return said === 0 ? ['nothing says the name'] : found;
}

/** Home with the one connection under `part` alone, as the page draws what its model says. */
const homeWith = (part: 'groups' | 'favourites' | 'folders' | 'recent'): ReactElement => {
  const { groups } = homeModelOf([ENTRY], {
    connections: [connection('acme', 'q-1', NAME)],
    read: new Set(['acme']),
    failed: false,
  });
  const rows = groups[0]?.rows ?? [];
  const shelf = { rows, waiting: 0, unlisted: 0 };
  const none = { rows: [], waiting: 0, unlisted: 0 };
  return (
    <Home
      entries={[{ id: 'acme', label: 'Acme', icon: 'box', tone: 'blue', state: undefined }]}
      model={{
        by: part === 'groups' ? 'none' : part === 'folders' ? 'folder' : 'app',
        loose: none,
        sorted: [],
        untold: new Set(),
        offers: [],
        favourites: part === 'favourites' ? shelf : none,
        folders: part === 'folders' ? [{ ...shelf, key: 'f', name: 'Europe', icon: 'folder' }] : [],
        recent: part === 'recent' ? rows : [],
        // The favorites have a heading where another one is closed.
        groups:
          part === 'groups'
            ? groups
            : part === 'favourites'
              ? groups.map((group) => ({ ...group, closed: true }))
              : [],
        notes: [],
      }}
      connections="ready"
      empty={false}
      onOpenPlugin={quiet}
      onOpenConnection={quiet}
      onRetry={quiet}
      onLook={quiet}
    />
  );
};

const DRAWN: Readonly<Record<string, () => ReactElement>> = {
  'a row of Home under Connections': () => homeWith('groups'),
  'a favorite on Home': () => homeWith('favourites'),
  "a folder's row on Home": () => homeWith('folders'),
  'a row of Recent on Home': () => homeWith('recent'),
  'the sheet of the details of a connection': () => (
    <CardSheet
      target={{ serial: 1, plugin: 'acme', key: 'q-1', name: NAME, app: 'Acme' }}
      organization={cardHost()}
      onSaved={quiet}
      onUnsaved={quiet}
      onClose={quiet}
    />
  ),
  'an entry of the sidebar': () => (
    <Tree
      label="Acme"
      nodes={[{ id: 'q', label: NAME, icon: 'server', identity: IDENTITY }]}
      open={undefined}
      current={undefined}
      accent={undefined}
      onChoose={quiet}
    />
  ),
  'the scope lane': () => (
    <ScopeLane
      label="Acme"
      faces={[
        { label: 'Connection', icon: 'server', text: NAME, role: 'connection', identity: IDENTITY },
      ]}
    />
  ),
  'the target of a problem or an operation': () => (
    <TargetCell name={NAME} subject={{ kind: 'connection', plugin: 'acme', connection: 'q-1' }} />
  ),
  'a row of what was left open': () => (
    <LeftOpenRow
      entry={{
        id: 'e1',
        state: 'open',
        since: '2026-11-24T10:00:00Z',
        at: '2026-11-24T10:00:00Z',
        who: { kind: 'person', label: 'You' },
        plugin: 'acme',
        connection: { id: 'q-1', name: NAME },
        action: { id: 'hold', label: 'Pause' },
        reverse: { id: 'release', label: 'Resume' },
        object: { type: 'tasks', scope: [], name: 'nightly-report' },
        runId: 'r',
        target: undefined,
      }}
      onDismiss={quiet}
    />
  ),
  'a row of the ports': () => (
    <table>
      <tbody>
        <Row
          row={{
            id: 'f1',
            session: 0,
            plugin: 'acme',
            connection: NAME,
            connectionKey: 'q-1',
            kind: 'resource',
            resource: 'web-1',
            local: 8081,
            remote: 8080,
            protocol: 'TCP',
            state: 'running',
            stateWord: 'Running',
            pluginStopped: false,
            reason: undefined,
            host: '',
            listens: 'unstated',
            endpoint: '8081',
            mapping: 'port 8081 → :8080/TCP',
          }}
          copied={false}
          actions={{} as Parameters<typeof Row>[0]['actions']}
          menu="ports"
        />
      </tbody>
    </table>
  ),
  'the question about its history': () => (
    <ClearChoice
      kind="clear"
      connection={{ key: 'q', name: NAME, id: 'q-1', gone: false, identity: IDENTITY }}
      plugin="acme"
      histories={1}
      begun={false}
      shared={[]}
      saving={false}
      error={undefined}
      onConfirm={quiet}
      onCancel={quiet}
    />
  ),
  'the others a question about history is for': () => (
    <ClearChoice
      kind="clear"
      connection={{ key: 's', name: 'South', id: 's-1', gone: false }}
      plugin="acme"
      histories={1}
      begun={false}
      shared={[{ key: 'q', name: NAME, id: 'q-1', gone: false, identity: IDENTITY }]}
      saving={false}
      error={undefined}
      onConfirm={quiet}
      onCancel={quiet}
    />
  ),
};

const flush = async (turns = 60) =>
  act(async () => {
    for (let turn = 0; turn < turns; turn += 1) {
      await Promise.resolve();
    }
  });
const click = async (element: HTMLElement) => {
  await act(async () => {
    fireEvent.click(element);
  });
  await flush();
};
const listed = () => connectionStore([connection('acme', 'q-1', NAME)]);

/** The question that a verb on the connection asks. */
async function asked(verb: 'disconnect' | 'remove') {
  const verbs = createConnectionVerbs({
    store: listed(),
    api: unusedVerbs,
    reach: () => ({ tabs: 1, sessions: 0 }),
  });
  void verbs[verb]('acme', 'q-1');
  render(<ConnectionQuestion questions={verbs.questions} />);
  await flush();
}

/** A window at a page of the connection. */
async function theWindow() {
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () =>
      Promise.resolve({
        acme: [{ connection: { id: 'q-1', name: NAME }, readiness: 'CONNECTED' }],
      }),
    start: async () => Promise.resolve({ status: 'CONNECTED' }),
    onStatus: () => quiet,
    onSync: () => quiet,
  };
  const lane = [
    { label: 'Connection', icon: 'server' as const, text: NAME, role: 'connection' as const },
  ];
  const named = widgetPage('Widgets', (context) => {
    const listed = answering([], 'Widgets')(context);
    return { ...listed, frame: { ...listed.frame, scope: lane } };
  });
  const entries: readonly PluginEntry[] = [
    {
      id: 'acme',
      name: 'Acme',
      phase: 'ready',
      contribution: acme({ pages: { ...acme().pages, widgets: named } }),
    },
  ];
  render(
    <PluginHost
      plugins={{ getSnapshot: () => entries, subscribe: () => quiet }}
      inventory="ready"
      link={{ plugin: 'acme', page: 'widgets', connection: 'q-1', params: {} }}
      onRetry={quiet}
      onRetryInventory={quiet}
      connections={api}
    />,
  );
  const user = userEvent.setup();
  await flush();
  return user;
}

/** A tab of the connection, in a store that says what the host says of it. */
function aTab(isView = false) {
  const store = createTabsStore({
    contributions: {
      describe: () => ({
        title: 'Widgets',
        icon: 'box',
        pluginName: 'Acme',
        scope: { id: 'q-1', label: NAME },
        path: ['Acme', 'Widgets'],
        facets: [],
        ...(isView
          ? {}
          : { context: tabContextOf({ entry: ENTRY, connection: 'q-1', connectionName: NAME }) }),
      }),
      home: () => undefined,
    },
  });
  store.open({ route: { plugin: 'acme', contribution: 'widgets', params: {} } }, { how: 'new' });
  return store;
}

/** The Graph page about the connection, before anything is chosen on it. */
async function theGraph() {
  const history = createGraphDouble();
  graph.use = history.bindings.use as (binding: unknown) => unknown;
  const kinds = fakeKinds();
  const connections = graphConnections([connection('acme', 'q-1', NAME)] as never);
  const recorded = fakeRecorded([{ plugin: 'acme', connection: 'q-1' }]);
  const Page = createGraphBody({
    history: history.reads,
    kinds: kinds.port,
    recorded: () => recorded.source as unknown as RecordedStore,
    clock: { now: () => 1_700_000_000_000, tick: () => 0 },
    timers: fakeTimers().timers,
  });
  const tabs = createTabsStore({
    contributions: { describe: () => undefined, home: () => undefined },
  });
  tabs.open(
    {
      route: {
        plugin: HOST_PLUGIN,
        contribution: GRAPH_PAGE,
        params: { plugin: 'acme', connection: 'q-1' },
      },
    },
    { how: 'new' },
  );
  const tabId = tabs.getSnapshot().order[0] ?? '';
  tabs.setPageState(tabId, CHOSE_RINGS);
  render(
    <MenuHost>
      {createElement(Page, {
        tabs,
        tabId,
        plugins: NO_PLUGINS,
        onRetry: quiet,
        openPlugin: quiet,
        connections: { store: connections.source } as unknown as HostConnections,
      } as unknown as Parameters<typeof Page>[0])}
    </MenuHost>,
  );
  await act(async () => {
    history.calls.info[0]?.resolve(info());
    await settle();
  });
  await act(async () => {
    kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
    await settle();
  });
}

/** What the host suggests for a slot: a sign-in that the connection holds. */
const SUGGESTED: NonNullable<credentials.World['suggestions']>[string][number] = {
  slot: 'deploy',
  leftOut: 0,
  ways: [
    {
      action: 'create',
      reason: 'sign-in',
      credential: '',
      issuerPlugin: 'atlas',
      issuer: 'cluster',
      candidate: 'a-role',
      parameters: {},
      holderPlugin: 'atlas',
      holderConnection: 'production',
    },
  ],
};

/** The Credentials page over a filled store, whose first connection has the name. */
async function theCredentials(
  side: 'Credentials' | 'Connections',
  more: Partial<credentials.World> = {},
  others: ReadonlyArray<ReturnType<typeof credentials.connection>> = [],
) {
  laidOut();
  const store = aTab();
  const page = createCredentialsPage({
    client: credentials.createTwin({
      ...credentials.filled(Date.UTC(2026, 9, 1)),
      suggestions: { 'atlas/review': [SUGGESTED] },
      ...more,
    }).client,
    schedule: credentials.manualClock().schedule,
  });
  const connections = [
    ...credentials.FILLED_CONNECTIONS.map((one, at) =>
      at === 0 && others.length === 0 ? { ...one, name: NAME } : one,
    ),
    ...others,
  ];
  render(
    <MenuHost>
      <page.Page
        {...({
          tabs: store,
          tabId: store.getSnapshot().order[0],
          plugins: NO_PLUGINS,
          onRetry: quiet,
          openPlugin: quiet,
          connections: { store: credentials.fakeConnections(connections).source },
        } as unknown as Parameters<typeof page.Page>[0])}
      />
    </MenuHost>,
  );
  await flush(200);
  if (side === 'Connections') {
    await click(screen.getByRole('button', { name: side }));
  }
  await flush(200);
}

/** The recorded connections of Settings, one of which has a history to clear. */
async function theHistory(recorded = '[]', named = NAME) {
  graph.use = createGraphDouble().bindings.use as (binding: unknown) => unknown;
  render(
    <MenuHost>
      <GraphHistoryConnections
        level="h3"
        settings={{
          snapshot: async () => ({
            categories: {
              graphHistory: category('graphHistory', 'Resource history', '', 'LuHistory', [
                setting('connections', 'text', 'Recorded connections', '', recorded),
              ]),
            },
          }),
          commit: async () => Promise.reject(new Error('unused')),
          onChanged: () => quiet,
        }}
        connections={LISTING}
        access={async () => ({ ...info(), recording: undefined })}
        resources={async () => Promise.reject(new Error('unused'))}
        clear={{
          list: async () => [
            {
              pluginID: 'acme',
              connection: 'q-1',
              state: 'idle',
              clearable: true,
              histories: 1,
              also: [],
              removed: 0,
              begun: false,
              finished: '',
              stoppable: false,
              stopping: false,
              compacted: false,
              gone: false,
              name: '',
            },
          ],
          clear: async () => Promise.reject(new Error('unused')),
          retry: async () => Promise.reject(new Error('unused')),
          stop: async () => Promise.reject(new Error('unused')),
          lost: async () => ({ unreadable: '' }),
        }}
      />
    </MenuHost>,
  );
  await screen.findByRole('switch', { name: `Record history of ${named}` });
  await flush();
}

/** The operations of the panel: one run on the connection and one on another. */
async function theOperations() {
  laidOut();
  const control = createActivityFeed({
    cancel: async () => undefined,
    markRead: async () => undefined,
    clear: async () => undefined,
    restore: async () => undefined,
  });
  const known = knownNames();
  known.connections['alpha/c-1'] = NAME;
  const operations = createOperations({
    feed: control.feed,
    resolve: known.resolve,
    fail: quiet,
    unanswerable: quiet,
  });
  operations.attach();
  known.connections['alpha/c-2'] = 'Elsewhere';
  control.push([
    task('t-1', { source: { pluginID: 'alpha', connectionID: 'c-1' } }),
    task('t-2', { source: { pluginID: 'alpha', connectionID: 'c-2' } }),
  ]);
  render(<OperationsBody finding={() => null} operations={operations} open={quiet} />);
  await flush();
}

/** The Data sources page over one source, which the connection may read. */
async function theSources() {
  const made = world({
    saved: [source('ds-1', 'Main')],
    providers: [
      {
        pluginId: 'alpha',
        name: 'Alpha',
        connections: [{ connection: 'default', name: 'Built in' }],
      },
      { pluginId: 'beta', name: 'Beta', connections: [] },
    ],
  });
  const page = createDataSourcesPage({
    client: made.client,
    credentials: credentials.createTwin(credentials.filled(Date.UTC(2026, 9, 1))).client,
  });
  const connections = credentials.fakeConnections([credentials.connection('beta', 'q-1', NAME)]);
  render(
    <MenuHost>
      <page.Page
        {...({
          connections: { store: connections.source },
          tabs: tabStrip().tabs,
        } as unknown as Parameters<typeof page.Page>[0])}
      />
    </MenuHost>,
  );
  await flush();
}

/** An entry of the collapsed sidebar, in the menu it opens. */
function Flyout() {
  const menu = useMenu(() =>
    flyoutItems(
      [{ id: 'q', label: NAME, icon: 'server', identity: IDENTITY, connected: true }],
      undefined,
      quiet,
      quiet,
    ),
  );
  return (
    <button type="button" {...menuTrigger(menu)}>
      Open
    </button>
  );
}

const OLDER = {
  type: 'acme::Widget',
  name: 'Widget',
  state: 'awaiting',
  recorded: 'recorded',
  stopped: '1772366400000000',
  decided: '',
  before: '',
  removed: 0,
  finished: '',
  compacted: false,
  also: [],
  previous: false,
} as const;
const olderOf = async (
  connectionID: string,
  also: ReadonlyArray<{ readonly pluginID: string; readonly connection: string }>,
) => {
  graph.use = createGraphDouble().bindings.use as (binding: unknown) => unknown;
  const entry = {
    pluginID: 'acme',
    connection: connectionID,
    types: [{ ...OLDER, also: [...also] }],
  };
  render(
    <GraphHistoryOlderDetails
      level="h3"
      client={{ list: async () => [entry], remove: async () => entry, keep: async () => entry }}
      connections={LISTING}
      compact={async () => undefined}
      cost={async () => ({ fileBytes: 1, neededBytes: 1, freeBytes: 9, freeKnown: true })}
    />,
  );
  await flush();
};
const LISTING = {
  list: async () => [
    {
      plugin: 'acme',
      connections: [
        { id: 'q-1', name: NAME },
        { id: 's-1', name: 'South' },
      ],
    },
  ],
  onChanged: () => quiet,
};

/** jsdom lays nothing out, and a list draws the rows that are in view. */
function laidOut() {
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(600);
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1100);
}

const DRAWN_BY_HOST = { letters: 'QU', tone: 'teal' };
const TARGET = {
  Provider: 'acme',
  Connection: '',
  ResourceType: '',
  Object: '',
  Action: 'resize',
  Scope: null,
};

/** A question as the host hands it to the approval window. */
async function question(asked: Record<string, unknown>) {
  const request = {
    id: 'r',
    title: 'Resize?',
    message: '',
    effect: 'write',
    sessionID: 's',
    credentialID: '',
    mcpName: '',
    pluginName: 'Acme',
    connectionName: '',
    argumentsJSON: '{}',
    incarnation: '',
    kind: 'window',
    providerDeclared: false,
    ...asked,
  };
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string) =>
      path.endsWith('/request')
        ? Response.json({ request, challenge: 'c' })
        : new Promise(() => undefined),
    ),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);
  await screen.findByRole('alertdialog');
}

/** Every place that names a connection, and how a person comes to see it. */
const SURFACES: Readonly<Record<string, () => Promise<unknown> | void>> = {
  ...Object.fromEntries(
    Object.entries(DRAWN).map(([name, element]) => [
      name,
      () => {
        render(element());
      },
    ]),
  ),
  'the window at a page of the connection': theWindow,
  'the picker of the scope lane': async () => {
    const user = await theWindow();
    await user.click(screen.getByRole('button', { name: /^Connection: / }));
    expect(screen.getAllByText(NAME, { selector: '[role="option"] *' })).not.toHaveLength(0);
  },
  'the search, narrowed to the connection': async () => {
    const user = await theWindow();
    await user.click(screen.getByRole('button', { name: 'Search' }));
    await flush();
    expect(document.querySelector('[data-palette-part="chip"]:last-of-type')).toHaveTextContent(
      NAME,
    );
  },
  'a row of the search': async () => {
    const user = await theWindow();
    await user.click(screen.getByRole('button', { name: 'Search' }));
    await flush();
    for (const remove of screen.queryAllByRole('button', { name: /^Remove /, hidden: true })) {
      if (remove.isConnected) {
        await click(remove);
      }
    }

    await user.type(screen.getByRole('combobox', { hidden: true }), NAME);
    await flush();
    expect(screen.getAllByRole('option', { hidden: true })[0]).toHaveTextContent(NAME);
  },
  'an entry of the collapsed sidebar': async () => {
    render(
      <MenuHost>
        <Flyout />
      </MenuHost>,
    );
    await click(screen.getByRole('button', { name: 'Open' }));
    expect(document.querySelector('[data-ov-connected]'), 'it is connected').not.toBeNull();
  },
  'the card of a tab': () => {
    const store = aTab();
    render(<TabCard store={store} id={store.getSnapshot().order[0] ?? ''} />);
  },
  'the card of a session': () => {
    const store = createPanelStore();
    store.registerTool({ id: 'logs', label: 'Logs', icon: 'scroll-text', order: 20 });
    store.syncPlugins([{ id: 'acme', tools: [] }]);
    store.openSession({
      id: 's1',
      tool: 'logs',
      plugin: 'acme',
      title: 'worker/app',
      state: 'running',
      context: { plugin: { id: 'acme', name: 'Acme' }, connection: { id: 'q-1', ...IDENTITY } },
    });
    render(
      <ThemeProvider>
        <PanelProvider panel={staticPanel({ store, cardOf: () => ({ facts: [] }) })}>
          <SessionCard id="s1" />
        </PanelProvider>
      </ThemeProvider>,
    );
  },
  'a problem of the connection': async () => {
    laidOut();
    const service = fakeProblemsService(fakeFindingService());
    const problems = createHostProblems(
      service.api,
      () => 'Acme',
      () => NAME,
    );
    service.holds([
      {
        id: 'r-1',
        source: 'connections',
        key: 'c:q-1',
        severity: 'error',
        label: 'Not reachable',
        title: 'The server does not answer.',
        sourceName: 'acme',
        targetName: NAME,
        subject: { kind: 'connection', plugin: 'acme', connection: 'q-1' },
        firstSeen: '',
        lastSeen: '',
        count: 1,
        state: 'open',
      },
    ]);
    problems.attach();
    render(
      <MenuHost>
        <ProblemsTool problems={problems} open={quiet} />
      </MenuHost>,
    );
    await flush();
  },
  'the quick view of a connection': () => {
    const asked = askedRecord({ title: NAME, identity: IDENTITY }, quiet);
    if ('problem' in asked) {
      throw new Error(asked.problem);
    }

    render(<QuickView view={{ record: asked.record, close: quiet, live: () => true }} />);
  },
  'the connections of a value picker': async () => {
    render(
      <ValuePicker
        label="Connections"
        value={[]}
        options={[{ value: 'q-1', label: NAME, identity: IDENTITY }]}
        onValueChange={quiet}
      />,
    );
    await click(screen.getByRole('combobox', { name: 'Connections' }));
  },
  'a problem of a check, in its column of connections': async () => {
    laidOut();
    const problems = createProblems();
    problems.say('p', [
      {
        key: 'f',
        severity: 'error',
        label: 'Failed',
        title: 'web-1 failed.',
        source: { id: 'acme', name: 'Acme' },
        target: 'web-1',
        connection: NAME,
        connectionOf: { plugin: 'acme', key: 'q-1' },
        subject: {
          kind: 'resource',
          plugin: 'acme',
          connection: 'q-1',
          address: { provider: 'p', type: 'gadgets', id: 'web-1', scope: [] },
        },
      },
    ]);
    render(<ProblemsBody details={() => null} problems={problems} open={quiet} />);
    await flush();
  },
  'a problem that could not be evaluated': async () => {
    const problems = createProblems();
    problems.answer({
      unsure: [
        {
          key: 'u',
          severity: 'info',
          label: 'Not known',
          title: 'web-1 was not read.',
          source: { id: 'acme', name: 'Acme' },
          target: 'web-1',
          connection: NAME,
          connectionOf: { plugin: 'acme', key: 'q-1' },
          subject: { kind: 'connection', plugin: 'acme', connection: 'q-1' },
        },
      ],
      unsureTotal: 1,
      total: 1,
    });
    render(<ProblemsBody details={() => null} problems={problems} open={quiet} />);
    await flush();
  },
  'an entry of the collapsed sidebar, in its column': async () => {
    const store = createPanelStore();
    render(
      <MenuHost>
        <Shell
          registration={{
            plugin: { name: 'Acme' },
            rail: STATIC_RAIL,
            sidebar: {
              label: 'Items',
              title: 'Items',
              nodes: [{ id: 'q', label: NAME, icon: 'server', identity: IDENTITY }],
              open: [],
              current: undefined,
            },
          }}
          tabs={staticTabs([{ title: 'Widgets', icon: 'box', path: ['Acme', 'Widgets'] }])}
          renderPage={() => null}
          empty={null}
          panel={staticPanel({ store })}
        />
      </MenuHost>,
    );
    await click(screen.getByRole('button', { name: 'Collapse sidebar' }));
    await flush();
  },
  'a question of the approval window': async () =>
    question({
      stage: 'exact',
      connectionName: NAME,
      connectionTile: DRAWN_BY_HOST,
      target: { ...TARGET, Connection: 'q-1', Object: 'a' },
      facts: [{ label: 'Its connection', values: [{ text: NAME, tile: DRAWN_BY_HOST }] }],
    }),
  'a question of the approval window about the connection itself': async () =>
    question({
      stage: 'exact',
      connectionTile: DRAWN_BY_HOST,
      target: { ...TARGET, Connection: 'q-1' },
      subject: { name: NAME, kind: 'Connection', meta: '' },
    }),
  'what the end of a connection cuts off': async () =>
    question({
      stage: 'end-operations',
      target: TARGET,
      operations: [
        { title: 'Upgrade', state: 'Running', plugin: 'Acme', where: NAME, tile: DRAWN_BY_HOST },
      ],
    }),
  'the list of all tabs': async () => {
    vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(900);
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(300);
    render(
      <TabsProvider store={aTab()}>
        <AllTabs scroller={{ current: document.body }} />
      </TabsProvider>,
    );
    await click(screen.getByRole('button', { name: 'All tabs' }));
  },
  'the list of all tabs, at the view of another plugin': async () => {
    laidOut();
    vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(900);
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(300);
    render(
      <TabsProvider store={aTab(true)}>
        <AllTabs scroller={{ current: document.body }} />
      </TabsProvider>,
    );
    await click(screen.getByRole('button', { name: 'All tabs' }));
  },
  'the page of a connection that is connecting': async () => {
    render(
      <Held
        entry={connection('acme', 'q-1', NAME, 'connecting')}
        store={undefined}
        header={undefined}
        signIn={undefined}
      />,
    );
    await flush();
  },
  'the page of a run on the connection': async () => {
    await theOperations();
    cleanup();
    const run = { ...task('t-1', { source: { pluginID: 'alpha', connectionID: 'c-1' } }) };
    const known = knownNames();
    known.connections['alpha/c-1'] = NAME;
    const control = createActivityFeed({
      cancel: async () => undefined,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
    });
    const operations = createOperations({
      feed: control.feed,
      resolve: known.resolve,
      fail: quiet,
      unanswerable: quiet,
    });
    operations.attach();
    control.push([run]);
    const [row] = operations.getSnapshot().rows;
    const none = new Proxy({}, { get: () => quiet }) as never;
    render(<RunView row={{ ...row, object: undefined }} run={undefined} commands={none} />);
    render(
      <RunView
        row={{ ...row, object: undefined }}
        run={undefined}
        commands={none}
        onClose={quiet}
      />,
    );
    await flush();
  },
  'the one connection that reads a data source': () => {
    render(<Users of={[NORTH]} />);
  },
  'what is known of a failed read of the graph': () => {
    const current = { ...connection('acme', 'q-1', NAME, 'connected') };
    render(
      <FailureFacts
        state={{ connections: { kind: 'ready', current, choices: [] } } as never}
        rows={[{ label: 'Connection', value: NAME }]}
      />,
    );
  },
  'the sheet that binds a slot of the connection': async () => {
    await theCredentials('Connections');
    await click(screen.getAllByRole('button', { name: new RegExp(`^Show details of ${NAME}`) })[0]);
    await flush();
    await click(screen.getByRole('button', { name: /^Choose/ }));
    await flush();
    // Under its title, and not only somewhere in it.
    expect(
      screen.getByRole('dialog').querySelector('[data-ov-part="meta"] [data-ov-part="avatar"]'),
    ).not.toBeNull();
  },
  'what a visual rule matches': async () => {
    const drawnAs = (tone: 'red' | 'green') => ({ id: 0, tone, letters: 'QU' });
    const match = {
      key: 'conn:acme/q-1',
      name: NAME,
      kind: 'Connection',
      plugin: 'acme',
      connection: 'q-1',
      now: drawnAs('red'),
      next: drawnAs('green'),
    };
    render(
      <Matches
        answer={{ matches: 1, items: [match], issues: [], read: true }}
        drafted
        nameOf={() => NAME}
      />,
    );
    // Before and after, each with the letters, as everywhere else.
    const tiles = [...document.querySelectorAll('[data-ov-part="avatar"]')].filter(
      (tile) => tile.closest('li') !== null,
    );
    expect(tiles.map((tile) => tile.getAttribute('data-ov-tone'))).toEqual(['red', 'green']);
    expect(
      tiles.map((tile) => tile.querySelector('[data-ov-letters]')?.getAttribute('data-ov-letters')),
    ).toEqual(['QU', 'QU']);
  },
  'the list of all sessions': async () => {
    vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(900);
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(300);
    const panel = staticPanel({
      tools: [{ id: 'terminal', label: 'Terminal', icon: 'terminal' }],
      open: true,
      sessions: [
        {
          id: 's1',
          tool: 'terminal',
          title: 'orders',
          state: 'running',
          context: tabContextOf({ entry: ENTRY, connection: 'q-1', connectionName: NAME }),
        },
      ],
    });
    render(
      <TabsProvider store={staticTabs([])}>
        <PanelProvider panel={panel}>
          <AllSessions scroller={{ current: document.body }} tool="terminal" label="Terminal" />
        </PanelProvider>
      </TabsProvider>,
    );
    await click(screen.getByRole('button', { name: 'All Terminal sessions' }));
  },
  'the page of a connection that is disconnected': () => {
    render(
      <Held
        entry={connection('acme', 'q-1', NAME, 'disconnected')}
        store={undefined}
        header={undefined}
        signIn={undefined}
      />,
    );
  },
  'the question of a disconnect': async () => asked('disconnect'),
  'the question of a removal': async () => asked('remove'),
  'the question of a connection that moved': async () => {
    const entry = { ...connection('acme', 'q-1', NAME, 'disconnected'), moved: 'https://a' };
    const questions = createQuestions();
    const moves = createMoves(
      async () => undefined,
      async () => ({ status: 'connected' }),
      async () => undefined,
      () => [entry],
      quiet,
    );
    void moves.ask(questions, entry);
    render(<ConnectionQuestion questions={questions} />);
    await flush();
  },
  'the sign-in of a connection': () => {
    const prompt = {
      id: 's',
      plugin: 'acme',
      key: 'q-1',
      address: 'https://sign.example',
      code: 'ABCD',
      codeInAddress: true,
      opened: true,
    };
    render(
      <SignInPrompt
        signIns={{
          attach: () => quiet,
          subscribe: () => quiet,
          getSnapshot: () => prompt,
          open: quiet,
          cancel: quiet,
        }}
        connections={listed()}
      />,
    );
  },
  'where an action runs': () => {
    const names = new ConnectionNames();
    names.learn('acme', 'q-1', NAME);
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ActionPlace items={[ACTION]} names={names} />
      </QueryClientProvider>,
    );
  },
  'the detail of a finding': async () => {
    const service = fakeProblemsService(fakeFindingService());
    const problems = createHostProblems(
      service.api,
      () => 'Acme',
      () => NAME,
    );
    problems.attach();
    render(
      <MenuHost>
        <FindingDetail
          host={problems}
          finding={{ plugin: 'acme', connection: 'q-1', id: 'f-1' }}
          open={quiet}
          close={quiet}
        />
      </MenuHost>,
    );
    await waitFor(() => {
      expect(screen.getAllByText(NAME)).not.toHaveLength(0);
    });
  },
  'a running operation': async () => theOperations(),
  'the connections the operations are filtered by': async () => {
    await theOperations();
    await click(screen.getByRole('combobox', { name: 'Connection' }));
    await flush();
  },
  'the connection a suggested credential signs in through': async () => {
    await theCredentials('Connections');
    await click(screen.getByRole('button', { name: /^Show details of Review apps, slot deploy/ }));
    await act(async () => {
      await vi.dynamicImportSettled();
    });
    await flush();
  },
  'the connection whose checks are shown': async () => {
    const { api } = fakeChecksSettings();
    const list = async () => [
      { plugin: 'fixture-plugin', connections: [{ id: 'q-1', name: NAME }] },
    ];
    render(
      <ChecksSettings
        level="h3"
        form={FORM}
        api={{ ...api, connections: { ...api.connections, list } }}
      />,
    );
    await screen.findByRole('region', { name: 'Checks of the connection' });
    await flush();
  },
  'a connection of the Credentials page': async () => theCredentials('Connections'),
  'the connection of a slot of the Credentials page': async () => {
    await theCredentials('Connections');
    await click(screen.getAllByRole('button', { name: new RegExp(`^Show details of ${NAME}`) })[0]);
    await flush();
  },
  'the one connection that uses a credential': async () => theCredentials('Credentials'),
  'the one connection that uses a credential, beside a recipe': async () => {
    const { bindings } = credentials.filled(Date.UTC(2026, 9, 1));
    await theCredentials(
      'Credentials',
      {
        bindings: { ...bindings, 'delta-vault': [credentials.bound('d-1', 'x', 'cr-vault-login')] },
      },
      [credentials.connection('delta-vault', 'd-1', NAME)],
    );
  },
  'who uses a credential': async () => {
    await theCredentials('Credentials');
    await click(screen.getByRole('button', { name: 'Show details of ci-token' }));
    await flush();
  },
  'the connection whose binding is cleared': async () => {
    await theCredentials('Credentials');
    await click(screen.getByRole('button', { name: 'Show details of ci-token' }));
    await click(screen.getByRole('button', { name: new RegExp(`^Clear ${NAME}`) }));
    await flush();
  },
  'the connections a credential can be bound to': async () => {
    await theCredentials('Credentials');
    await click(screen.getByRole('button', { name: 'Show details of ci-token' }));
    await click(screen.getByRole('button', { name: /^Bind/ }));
    await flush();
    await click(screen.getByRole('combobox', { name: /^Connection/ }));
    await flush();
  },
  'the connections of the coverage of data sources': async () => {
    await theSources();
    await click(screen.getByRole('tab', { name: 'Coverage' }));
    await flush();
  },
  'who reads a data source': async () => {
    await theSources();
    await click(screen.getByRole('button', { name: 'Main' }));
  },
  'who is to read a new data source': async () => {
    await theSources();
    await click(screen.getByRole('radio', { name: 'Workbench' }));
    await click(screen.getByRole('button', { name: 'Add source' }));
    await click(
      screen
        .getAllByRole('button', { name: /^Metrics server/ })
        .find((one) => !('row' in one.dataset))!,
    );
    await click(screen.getByRole('button', { name: 'Next' }));
    fireEvent.change(screen.getByRole('textbox', { name: /^Address/ }), {
      target: { value: 'https://metrics.example' },
    });
    await click(screen.getByRole('button', { name: 'Test' }));
    await click(screen.getByRole('button', { name: 'Next' }));
  },
  'the connection of the Graph page, in its card': async () => {
    await theGraph();
  },
  'the connections of the Graph page, to choose from': async () => {
    await theGraph();
    await userEvent.setup().click(screen.getByRole('combobox', { name: 'Connection' }));
    await flush();
  },
  'what agents may do on a connection': async () => {
    const client = {
      list: async () => [agentRow({ connectionID: 'q-1', connectionName: NAME })],
      setReach: async () => undefined,
      remove: async () => undefined,
      setPluginEnabled: async () => undefined,
      onChanged: () => quiet,
    };
    render(<AgentAccessSettings level="h3" client={client} />);
    await flush();
  },
  'a connection whose history is recorded': async () => theHistory(),
  'a connection that is not listed and whose history is recorded': async () => {
    await theHistory(JSON.stringify([{ plugin: 'gone', connection: NAME }]), `${NAME} of gone`);
    const group = screen.getByRole('list', { name: CONNECTIONS.unlistedGroup });
    expect(untiled(group)).toEqual([]);
  },
  'the question of a clearing, from the list of recorded connections': async () => {
    await theHistory();
    await click(await screen.findByRole('button', { name: `More about ${NAME}` }));
    await click(screen.getByRole('menuitem', { name: /Clear/ }));
    await screen.findByRole('dialog');
  },
  'a page of a plugin, by the connections it is told of': () => {
    const host = connectionsHostsOf(
      hostConnections(connectionStore([connection('acme', 'q-1', NAME)])),
      unusedVerbs as unknown as Parameters<typeof connectionsHostsOf>[1],
    )('acme');
    const [told] = host.getSnapshot().connections;
    render(
      <p>
        {told?.identity === undefined ? null : <Avatar identity={told.identity} size={16} />}
        {told?.name}
      </p>,
    );
  },
  'the sheet of a suggested credential': async () => {
    await theCredentials('Connections', {
      bindings: { atlas: [], borealis: [], cirrus: [] },
      suggestions: {
        // Held by no connection: the sheet names the one it is for, alone.
        'atlas/production': [
          {
            ...SUGGESTED,
            ways: SUGGESTED.ways?.map((way) => ({
              ...way,
              holderPlugin: '',
              holderConnection: '',
            })),
          },
        ],
      },
    });
    for (const button of screen.getAllByRole('button', {
      name: new RegExp(`^Show details of ${NAME}`),
    })) {
      await click(button);
      await act(async () => {
        await vi.dynamicImportSettled();
      });
      await flush();
      const review = screen.queryByRole('button', { name: 'Review\u2026' });
      if (review !== null) {
        await click(review);
        break;
      }
    }

    await screen.findByRole('dialog');
  },
  'a connection with older details': async () => olderOf('q-1', []),
  'the choice about older details': async () => {
    await olderOf('q-1', []);
    await click(screen.getByRole('button', { name: 'Remove' }));
    await screen.findByRole('dialog');
  },
  'the others that older details are of': async () =>
    olderOf('s-1', [{ pluginID: 'acme', connection: 'q-1' }]),
  'the choice about older details of others': async () => {
    await olderOf('s-1', [{ pluginID: 'acme', connection: 'q-1' }]);
    await click(screen.getByRole('button', { name: 'Remove' }));
    await screen.findByRole('dialog');
  },
};

const ACTION: ActionItemV1 = {
  descriptor: {
    id: 'resize',
    label: 'Resize',
    description: '',
    icon: '',
    scope: 'instance',
    streaming: false,
    effect: 'write',
  },
  ref: {
    action: 'resize',
    target: {
      pluginID: 'acme',
      route: { connection: 'q-1' },
      reference: {
        address: { provider: 'acme', authority: 'a', type: 'gadgets', scope: [], id: 'a' },
        incarnation: '1',
      },
    },
  },
};
const ENTRY: PluginEntry = { id: 'acme', name: 'Acme', phase: 'ready', contribution: acme() };
const NONE = {};
const NO_ENTRIES: readonly PluginEntry[] = [];
const NO_PLUGINS = { getSnapshot: () => NO_ENTRIES, subscribe: () => quiet };
const FORM = {
  subscribe: () => quiet,
  field: () => ({ value: true, dirty: false, busy: false }) as unknown as FieldState,
};

/** jsdom draws no popover that is open. */
const popovers = document.createElement('style');
popovers.textContent = '[popover] { display: block !important; }';

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
    this.open = true;
  };
});
beforeEach(() => {
  document.head.append(popovers);
});
afterEach(() => {
  cleanup();
  popovers.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const identityEditor = (read: () => Promise<unknown>) => {
  render(
    <ThemeProvider themeId="void">
      <IdentityEditor
        connection={connection('acme', 'q-1', NAME)}
        looks={{ read } as unknown as Parameters<typeof IdentityEditor>[0]['looks']}
        onSaved={async () => undefined}
        onClose={quiet}
      />
    </ThemeProvider>,
  );
};

/** The sheets that change something of one connection: how a person comes to each, and whose environment it says. */
const CHANGES: Readonly<Record<string, readonly [() => unknown, string]>> = {
  'a suggested credential': [SURFACES['the sheet of a suggested credential'], 'atlas/production'],
  'a finding': [SURFACES['the detail of a finding'], 'acme/q-1'],
  'a check': [
    async () => {
      await SURFACES['the connection whose checks are shown']();
      await click(screen.getAllByRole('button', { name: /^Change/ })[0]);
    },
    'fixture-plugin/q-1',
  ],
  'an identity that is being read': [
    () => {
      identityEditor(async () => new Promise(() => undefined));
    },
    'acme/q-1',
  ],
  'an identity': [
    async () => {
      identityEditor(async () => ({
        look: {},
        revision: 'r',
        default: { letters: 'QU', tone: 'teal' },
      }));
      await screen.findByRole('group', { name: 'Preview' });
    },
    'acme/q-1',
  ],
  'a dialog of a plugin over a session of the panel': [
    () => {
      const panel = staticPanel({
        tools: [{ id: 'logs', label: 'Logs', icon: 'scroll-text', order: 1 }],
        open: true,
        sessions: [
          {
            tool: 'logs',
            title: 'web',
            state: 'running',
            context: {
              plugin: { id: 'acme', name: 'Acme' },
              connection: { id: 'q-1', name: NAME },
            },
          },
        ],
        renderBody: () => (
          <Sheet title="Clear the log" onClose={quiet}>
            body
          </Sheet>
        ),
      });
      render(
        <MenuHost>
          <StaticShell registration={{ plugin: { name: 'Acme' } }} panel={panel} />
        </MenuHost>,
      );
    },
    'acme/q-1',
  ],
};

describe('what changes something of a connection', () => {
  it.each(Object.entries(CHANGES))('%s says its environment', async (_name, [open, of]) => {
    await open();
    const dialog = screen.getByRole('dialog');
    expect(
      [...dialog.querySelectorAll('[data-ov-part="mark"] [data-shell-part="plate"]')].map(
        (plate) => plate.textContent,
      ),
    ).toEqual([`Of ${of}`]);
  });
});

describe('what names a connection', () => {
  it.each(Object.entries(SURFACES))('%s draws its tile', async (_name, surface) => {
    await surface();
    expect(untiled(document.body)).toEqual([]);
  });

  it('is noticed when it draws none', () => {
    render(<p>{NAME}</p>);
    expect(untiled(document.body)).toHaveLength(1);
    cleanup();
    render(<p>nothing</p>);
    expect(untiled(document.body)).toEqual(['nothing says the name']);
  });
});
