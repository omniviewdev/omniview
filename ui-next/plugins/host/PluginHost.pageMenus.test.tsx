import { panelSwitch } from '../../shell/panel/testing';
import {
  MenuHost,
  menuTrigger,
  PageHeader,
  useMenu,
  type MenuItem,
  type MenuSource,
} from '@omniviewdev/kit';
import { PluginManager } from '@omniviewdev/runtime/api';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type { ActionDescriptor, HostRecord, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';
import type {
  ExtensionEdge,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import * as WailsRuntime from '@wailsio/runtime';
import { Profiler, useMemo, useState, useSyncExternalStore } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest';
import { memoryBindings } from '../../shell/chords/testing';
import { provideKeymapBindings } from '../../shell/chords/windowBindings';
import { GetActions } from '../../../packages/omniviewdev-runtime/src/action/host';
import '../../shell/panel/operations/OperationsBody';
import * as resourceService from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper';
import { ConnectionStatusCode } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';
import {
  READINESS_LINGER_MS,
  getConnectionReadinessGeneration,
  requireConnectionReady,
  resetConnectionReadinessForTests,
} from '../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';
import type {
  ContextV1,
  CustomPageContextV1,
  CustomPageV1,
  DetailPageV1,
  DetailPageViewV1,
  DetailSource,
  FilterListPageV1,
  ListPageV1,
  ListPageViewV1,
  MenuOutlet,
  RowDetail,
  SidebarNodeV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { useNotices, type NoticesStore, type TabsStore } from '../../shell';
import { STATE_VERSION } from '../../shell/core/tabs';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import { createActivityFeed, type ActivityFeed } from '../../shell/panel/activity';
import { task, units } from '../../shell/panel/operations/testing';
import { openSession, SESSION_VERSION, type LoadedSession } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import { recordedState } from '../../shell/settings/model/testing';
import { neighbourhood, node } from '../../graph/testing';
import {
  ColumnLayoutsContext,
  createColumnLayouts,
  type ColumnLayouts,
} from '../../page/columnLayout';
import { fakeBackend } from '../../page/columnLayout/testing';
import { acme } from '../testing';
import { createSourceDouble } from './relationships/testing';
import { projectHeader } from './actions/project/header';
import { joinRowMenu, projectRowMenu } from './actions/project/rowMenu';
import { createActionStore } from './actions/store';
import type { ActionTargetV1 } from './actions/types';
import { ExtensionAuthority, type ExtensionSource } from './extensions/extensionAuthority';
import { ExtensionAuthorityContext } from './extensions/extensionAuthorityContext';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { PluginHost } from './PluginHost';
import { servedNeeds, setServed } from './extensions/servedNeeds';
import { NO_ROUTE } from './pages/route';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
const VIEWPORT = { width: 1117, height: 600 };
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? VIEWPORT.height : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? VIEWPORT.width : 0;
  },
});

// The menus an owner's list and custom pages register themselves, through the real host and the kit's real menu: a list's rows (one menu for the table, made for the row of an opening and the facts it publishes for it), a list's header and a custom page's
// `context.extensions.menu`. The owner has one menu point, `actions`, with the field `tag`; the contributor's `Always item` has no condition and its `Gated item` is for `tag` `on`; `Show inspection` opens a tab of the owner's detail strip, which no list and no custom
// page has. With `tool`, the owner also has a sidebar (point `tools`) and the contributor an `Open tool` item that opens its view there: offered where the page has the sidebar to open it in, and not on a page read in no connection.

/** What the page's Relationships section is told by the graph, where a test mounts one (`graph`): the host's own hook is the double then. */
const hub = vi.hoisted((): { use: undefined | ((binding: unknown) => unknown) } => ({
  use: undefined,
}));
vi.mock('@omniviewdev/runtime/api', async (original) => {
  const api = await original<typeof RuntimeApi>();
  return {
    ...api,
    useGraphBinding: (binding: unknown) =>
      hub.use !== undefined
        ? hub.use(binding)
        : api.useGraphBinding(binding as Parameters<typeof api.useGraphBinding>[0]),
  };
});
const readAsset = vi.fn();
/** The window's polite live region, as the list of the last mount saw it. */
let politeRegion:
  | { getSnapshot: () => { readonly text: string; readonly serial: number } }
  | undefined;
const nativeActions = vi.hoisted(() => ({
  callHostAction: vi.fn(),
  confirmExtensionCommand: vi.fn(),
  GetHostActions: async () => ({ revision: 0, actions: [] }),
  startResourceAction: vi.fn(),
  withHostActionConnectionReady: vi.fn(),
  watchHostActionReadiness: () => () => undefined,
}));
const contribution = vi.hoisted(() => vi.fn());
vi.mock(
  '../../../packages/omniviewdev-runtime/src/resource/v2/plugin-graph-client',
  async (original) => ({
    ...(await original<Record<string, unknown>>()),
    Contribution: contribution,
  }),
);
vi.mock('../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  ...nativeActions,
}));

const nativeCatalog = vi.hoisted(() => ({
  listPinned: 'github.com/omniviewdev/omniview/backend/pkg/actions.Service.ListPinned',
  type: 'owner/item',
  encoded: '[]',
}));
const nativeAccess = vi.hoisted(() => ({
  method: 'github.com/omniviewdev/omniview/backend/pkg/actions.Service.Access',
  answer: '[]',
}));
const statusHeard = vi.hoisted(() => new Set<(event: { data: unknown }) => void>());
/** What the host tells every window of the connection of these tests. */
const tellStatus = (status: string): void => {
  for (const listener of [...statusHeard]) {
    listener({ data: { pluginID: 'owner', connectionID: 'west', status } });
  }
};

// Keep native catalog decoding in the path. Stand in only for the host reply.
vi.mock('@wailsio/runtime', async (original) => {
  const runtime = await original<typeof WailsRuntime>();
  return {
    ...runtime,
    Events: {
      ...runtime.Events,
      On: (name: string, listen: (event: { data: unknown }) => void) => {
        if (name !== 'connection/status') {
          return runtime.Events.On(name, listen);
        }

        statusHeard.add(listen);
        return () => statusHeard.delete(listen);
      },
    },
    Call: {
      ...runtime.Call,
      // oxlint-disable-next-line typescript/promise-function-async -- The binding must return a cancellable promise.
      ByName: vi.fn((name: string, ...args: unknown[]) => {
        if (name === nativeAccess.method) {
          return runtime.CancellablePromise.resolve(nativeAccess.answer);
        }

        return name === nativeCatalog.listPinned
          ? runtime.CancellablePromise.resolve(
              args[2] === nativeCatalog.type ? nativeCatalog.encoded : '[]',
            )
          : runtime.Call.ByName(name, ...args);
      }),
      // oxlint-disable-next-line conventions/naming-convention -- Wails names the binding entry point ByID.
      ByID: vi.fn(runtime.Call.ByID),
      Call: vi.fn(runtime.Call.Call),
    },
  };
});
const { Call } = WailsRuntime;
const network = vi
  .fn<typeof fetch>()
  .mockRejectedValue(new Error('Unexpected transport outside the page menu fixture'));
const features = `System.register([],function(ex){return {execute:function(){
  ex('always',function(){return {text:'Always told'};});
  ex('gated',function(p){return {text:'About '+p.tag};});
}};});`;
const views = `System.register(['react/jsx-runtime'],function(ex){var jsx;return {setters:[function(m){jsx=m.jsx;}],execute:function(){
  ex('inspect',function Inspect(){return jsx('p',{children:'Inspected'});});
  ex('tool',function Tool(){return jsx('p',{children:'Tool body'});});
}};});`;
/** What a contributor whose one view is `inspect` ships: a views module exports the views its manifest offers, no more. */
const inspectViews = `System.register(['react/jsx-runtime'],function(ex){var jsx;return {setters:[function(m){jsx=m.jsx;}],execute:function(){
  ex('inspect',function Inspect(){return jsx('p',{children:'Inspected'});});
}};});`;
const locator = (name: string) => ({ package: '@unit/points', version: '1.0.0', export: name });
const mp = {
  kind: 'menu',
  protocol: 'owner/actions@1',
  fields: { tag: 'string' },
  optional: ['tag'],
} as const;
const vp = { kind: 'view', protocol: 'owner/panels@1', fields: {} } as const;
const tp = { kind: 'view', protocol: 'owner/tools@1', fields: {} } as const;
const points: readonly ExtensionPoint[] = [
  {
    ...mp,
    id: 'actions',
    label: 'Item actions',
    placement: 'context-menu',
    contract: locator('actions'),
  },
  { ...vp, id: 'panels', label: 'Panels', placement: 'detail-tab', contract: locator('panels') },
];
const toolPoint: ExtensionPoint = {
  ...tp,
  id: 'tools',
  label: 'Tools',
  placement: 'sidebar',
  contract: locator('tools'),
};
const offers = [
  { ...mp, id: 'always', label: 'Always item', requests: [], action: { kind: 'info' } },
  { ...mp, id: 'gated', label: 'Gated item', requests: ['tag'], action: { kind: 'info' } },
  {
    ...mp,
    id: 'show',
    label: 'Show inspection',
    requests: [],
    action: { kind: 'openView', point: 'owner/panels', offer: 'inspect' },
  },
  { ...vp, id: 'inspect', label: 'Inspection', requests: [] },
] as const satisfies readonly ExtensionOffer[];
const toolOffers = [
  { ...tp, id: 'tool', label: 'Peer tool', requests: [] },
  {
    ...mp,
    id: 'open-tool',
    label: 'Open tool',
    requests: [],
    action: { kind: 'openView', point: 'owner/tools', offer: 'tool' },
  },
] as const satisfies readonly ExtensionOffer[];
const edges: readonly ExtensionEdge[] = [
  { target: 'owner/actions', offer: 'always' },
  { target: 'owner/actions', offer: 'gated', when: [{ field: 'tag', equals: 'on' }] },
  { target: 'owner/actions', offer: 'show' },
  { target: 'owner/panels', offer: 'inspect' },
];
const toolEdges: readonly ExtensionEdge[] = [
  { target: 'owner/tools', offer: 'tool' },
  { target: 'owner/actions', offer: 'open-tool' },
];
const manifest = (
  id: string,
  parts: {
    readonly points?: readonly ExtensionPoint[];
    readonly offers?: readonly ExtensionOffer[];
    readonly bindings?: readonly ExtensionEdge[];
  },
) =>
  JSON.stringify({
    schemaVersion: 2,
    id,
    points: parts.points ?? [],
    offers: parts.offers ?? [],
    bindings: parts.bindings ?? [],
  });
const owner: ExtensionSource = {
  id: 'owner',
  generation: 'owner-life',
  ordinaryReady: true,
  manifest: manifest('owner', { points }),
};
const peer: ExtensionSource = {
  id: 'peer',
  generation: 'peer-life',
  ordinaryReady: false,
  manifest: manifest('peer', { offers, bindings: edges }),
};
const ownerTools: ExtensionSource = {
  ...owner,
  manifest: manifest('owner', { points: [...points, toolPoint] }),
};
const peerTools: ExtensionSource = {
  ...peer,
  manifest: manifest('peer', {
    offers: [...offers, ...toolOffers],
    bindings: [...edges, ...toolEdges],
  }),
};

type Row = {
  readonly key: string;
  readonly name: string;
  readonly tag: string;
  readonly record?: HostRecord;
};
const ROWS: readonly Row[] = [
  { key: 'a', name: 'alpha', tag: 'on' },
  { key: 'b', name: 'beta', tag: 'off' },
  { key: 'c', name: 'gamma', tag: 'on' },
];
const itemType: TypeActionTarget = {
  provider: 'owner',
  authority: 'realm',
  type: nativeCatalog.type,
  scope: [],
};
const actionBase = {
  description: '',
  icon: '',
  scope: 'instance',
  streaming: false,
  effect: 'read',
} as const;
const rowActions = [
  {
    ...actionBase,
    id: 'remove',
    label: 'Remove item',
    group: 'cleanup',
    effect: 'destructive',
    confirmation: { title: 'Remove item?', label: 'Remove' },
  },
  { ...actionBase, id: 'share', label: 'Share item', group: 'share', order: -1 },
  { ...actionBase, id: 'inspect', label: 'Inspect item', group: 'inspect', order: 5 },
  {
    ...actionBase,
    id: 'check',
    label: 'Check item',
    group: 'inspect',
    order: 1,
    availability: {
      representation: 'item',
      when: [{ field: ['tag'], op: 'equals', value: { kind: 'string', value: 'on' } }],
      reason: 'This item is not ready to check.',
    },
  },
  { ...actionBase, id: 'not-a-row-action', label: 'Inspect all items', scope: 'type' },
] satisfies ActionDescriptor[];

const ROW_MENU_LABELS = {
  on: [
    'Copy name',
    'Always item',
    'Gated item',
    'Check item',
    'Inspect item',
    'Share item',
    'Remove item',
  ],
  off: ['Copy name', 'Always item', 'Check item', 'Inspect item', 'Share item', 'Remove item'],
};
const HEADER_MENU_LABELS = ['Export items', 'Inspect all items'];

function serveRowActions(descriptors: readonly ActionDescriptor[]) {
  nativeCatalog.encoded = JSON.stringify(
    descriptors.map((descriptor, index) => ({
      descriptor,
      digest: index.toString(16).padStart(64, '0'),
    })),
  );
}

const wailsCallCounts = () => ({
  byName: vi.mocked(Call.ByName).mock.calls.length,
  byID: vi.mocked(Call.ByID).mock.calls.length,
  byOptions: vi.mocked(Call.Call).mock.calls.length,
});

function expectWarmRowCatalog() {
  expect(
    vi
      .mocked(Call.ByName)
      .mock.calls.filter(
        ([method, , , type]) => method === nativeCatalog.listPinned && type === itemType.type,
      ),
  ).toEqual([[nativeCatalog.listPinned, 'owner', { connection: 'west' }, itemType.type]]);
}

/** The authority the host gives the types of a connection: a new one at every connect, so what is read after a reconnect names its objects anew. */
let named = itemType;
const connectAnew = () => {
  named = { ...itemType, authority: `local:${crypto.randomUUID()}` };
};

afterEach(() => {
  named = itemType;
});

function observedRow(
  row: Row,
  incarnation = `observed-${row.key}`,
  connection = 'west',
  sourceRevision = '1',
  scope: HostRecord['record']['reference']['address']['scope'] = [],
): Row {
  const { provider, authority, type } = named;
  return {
    ...row,
    record: {
      key: row.key,
      addressKey: row.key,
      targetId: 'items-receipt',
      route: { connection },
      record: {
        reference: { address: { provider, authority, type, scope, id: row.name }, incarnation },
        body: { tag: row.tag },
        representation: { id: 'item', revision: '1' },
        coverage: { kind: 'complete', paths: [] },
        sourceRevision,
      },
    },
  };
}

const recorded = recordedState([]);
const OWN: readonly MenuItem[] = [
  { kind: 'action', id: 'own', label: 'Pin to board', onSelect: () => undefined },
];
const HEADER_OUTLET: MenuOutlet = { point: 'actions', context: { tag: 'on' } };
const SIDEBAR_NODES: readonly SidebarNodeV1[] = [
  {
    id: 'browse',
    label: 'Browse',
    icon: 'layers',
    expanded: true,
    children: [{ id: 'items', label: 'Items', icon: 'box' }],
  },
];

const noShells: readonly never[] = [];
const listRoute = { plugin: 'owner', contribution: 'items', params: { connection: 'west' } };
const itemRoute = (name: string) => ({
  plugin: 'owner',
  contribution: 'item',
  params: { name, connection: 'west' },
});
const boardRoute = { plugin: 'owner', contribution: 'board', params: { connection: 'west' } };
const landingRoute = { plugin: 'owner', contribution: 'landing', params: {} };

/** What the board's card says its menu is about unless a test gives another thing: the name of its row. `undefined` is a call that gives no `about` at all. */
const ROW_NAME = Symbol('the name of the row');
/** What the board last asked of the host: the helper it was given and what it answered, to tell the page's own items given back as they were from a new list. */
const probe: {
  extensions: CustomPageContextV1['extensions'];
  last: readonly MenuItem[] | MenuSource | undefined;
  notices: NoticesStore | undefined;
  about: unknown;
} = { extensions: undefined, last: undefined, notices: undefined, about: ROW_NAME };
/** How many times the list's data hook was called. */
const counts = { usePage: 0 };

/** What the detail page of a `live` item shows: each change is another version of its object, or another object under its name. */
type LiveItem = {
  readonly version: number;
  readonly incarnation: string;
  readonly tag: string;
  readonly gone: boolean;
  readonly exports: boolean;
  /** The page is reading its object again: it keeps what it shows and names no record. */
  readonly reading: boolean;
  /** The page has no command of its own and places no outlet: the overflow menu is the host's actions alone. */
  readonly bare: boolean;
};
const FIRST: LiveItem = {
  version: 1,
  incarnation: 'observed-a',
  tag: 'on',
  gone: false,
  exports: true,
  reading: false,
  bare: false,
};
/** What a chosen item of the page's own ran, with the version of the object it was made for. */
const ran = vi.fn<(what: string) => void>();

/** The owner's detail page of a row (`item`), as the test that mounts the list sets it up: whether its data is here and whether it is being refreshed (`ready` brings the data and ends the refresh), the key it gives each object, and whether its view places the tab at all. */
const arrival = {
  state: { loaded: true, refreshing: false },
  live: undefined as LiveItem | undefined,
  places: true,
  key: (row: Row): string => row.key,
  listeners: new Set<() => void>(),
};
const subscribeArrival = (fn: () => void) => {
  arrival.listeners.add(fn);
  return () => {
    arrival.listeners.delete(fn);
  };
};

/** The page of a live item: a record of its object, commands of its own (two of them with targets) and the header's outlet. Everything it answers is new for every version, as a plugin's page answers it. */
function liveItem(row: Row, shown: LiveItem): DetailPageViewV1 {
  const { version, incarnation, tag, gone, exports, reading, bare } = shown;
  const at = (what: string) => () => {
    ran(`${what} ${String(version)}`);
  };

  const targets = (what: string): readonly MenuItem[] =>
    ['app', 'sidecar'].map((name) => ({
      kind: 'action',
      id: name,
      label: `${what} ${name}`,
      onSelect: at(`${what} ${name}`),
    }));
  const record = observedRow({ ...row, tag }, incarnation, 'west', String(version)).record!;

  const command = (id: string, label: string) => ({ id, label, onSelect: at(id) });
  return {
    source: gone
      ? {
          state: { kind: 'not-found' },
          view: undefined,
          refreshing: false,
          refresh: async () => undefined,
        }
      : {
          state: { kind: 'ready' },
          refreshing: reading,
          refresh: async () => undefined,
          view: {
            extensionScopeKey: incarnation,
            ...(bare ? {} : { headerMenuOutlet: { ...HEADER_OUTLET } }),
            tabs: { overview: { kind: 'overview', sections: [] } },
            commands: bare
              ? { primary: command('attach', 'Attach') }
              : {
                  primary: { ...command('attach', 'Attach'), menu: targets('Attach') },
                  secondary: [
                    command('edit', 'Edit'),
                    command('restart', 'Restart'),
                    { ...command('send', 'Send to'), menu: targets('Send') },
                  ],
                  menu: exports ? [command('export', 'Export item')] : [],
                },
          },
        },
    resourceReference: gone ? undefined : record.record.reference,
    record: gone || reading ? undefined : () => record,
  };
}

function useItem({ route }: ContextV1): DetailPageViewV1 {
  const live = useSyncExternalStore(subscribeArrival, () => arrival.live);
  probe.notices = useNotices().store;
  const { loaded, refreshing } = useSyncExternalStore(subscribeArrival, () => arrival.state);
  const row = ROWS.find((candidate) => candidate.name === route.params.name);
  const source = useMemo<DetailSource>(
    () =>
      loaded && row !== undefined
        ? {
            state: { kind: 'ready' },
            refreshing,
            refresh: async () => undefined,
            view: {
              extensionScopeKey: arrival.key(row),
              ...(arrival.places ? { tabOutlet: { point: 'panels', context: {} } } : {}),
              tabs: { overview: { kind: 'overview', sections: [] } },
            },
          }
        : {
            state: { kind: 'loading' },
            view: undefined,
            refreshing: false,
            refresh: async () => undefined,
          },
    [loaded, refreshing, row],
  );
  const answered = useMemo(
    () => (live === undefined || row === undefined ? undefined : liveItem(row, live)),
    [live, row],
  );
  return answered ?? { source };
}

const itemPage = (tabPoints?: readonly string[]): DetailPageV1 => ({
  kind: 'detail',
  resourceType: 'type:acme/items',
  definition: {
    kind: 'Item',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    list: { page: 'items', label: 'Items' },
    tabs: [{ id: 'overview', label: 'Overview' }],
    ...(tabPoints ? { tabPoints } : {}),
  },
  usePage: useItem,
});

/** The board: a card menu, a trigger for a menu of the page and the header the kit draws, each asking the host for the contributors' items for facts of its own INSIDE its menu's opening, from the one `useMenu` of its own. */
function Board({ context }: { readonly context: CustomPageContextV1 }) {
  const { extensions } = context;
  probe.notices = useNotices().store;
  const card = useMenu((key) => {
    probe.extensions = extensions;
    const about =
      probe.about === ROW_NAME ? ROWS.find((row) => row.key === key)?.name : probe.about;
    probe.last =
      extensions?.menu(
        { point: 'actions', context: { tag: key === 'a' ? 'on' : 'off' } },
        key ?? '',
        OWN,
        about as string | undefined,
      ) ?? OWN;
    return probe.last;
  });
  const page = useMenu(
    () => extensions?.menu({ point: 'actions', context: { tag: 'on' } }, 'board', OWN) ?? OWN,
  );
  return (
    <div>
      <button type="button" {...menuTrigger(page)}>
        Page actions
      </button>
      <button
        type="button"
        onClick={() => {
          context.inspector?.show({ title: 'Board', menu: { id: card, key: 'a' } });
        }}
      >
        Show quick view
      </button>
      <button type="button" {...menuTrigger(card, 'a', 'context')}>
        Card a
      </button>
      <button type="button" {...menuTrigger(card, 'b', 'context')}>
        Card b
      </button>
      <PageHeader
        title="Board"
        commands={{ menu: [{ id: 'sort', label: 'Sort board', onSelect: () => undefined }] }}
        extendMenu={{
          present: true,
          items: () =>
            extensions?.menu({ point: 'actions', context: { tag: 'on' } }, 'board', []) ?? [],
        }}
      />
    </div>
  );
}

/** A page that asks the host at RENDER, which the contract does not allow: what the host promises is that it harms no menu that is open. */
function EagerBoard({ context }: { readonly context: CustomPageContextV1 }) {
  const { extensions } = context;
  probe.notices = useNotices().store;
  const [bumps, setBumps] = useState(0);
  extensions?.menu({ point: 'actions', context: { tag: 'on' } }, 'render', []);
  const card = useMenu(
    (key) =>
      extensions?.menu(
        { point: 'actions', context: { tag: key === 'a' ? 'on' : 'off' } },
        key ?? '',
        OWN,
      ) ?? OWN,
  );
  return (
    <div>
      <button
        type="button"
        onClick={() => {
          setBumps(bumps + 1);
        }}
      >{`bump ${String(bumps)}`}</button>
      <button type="button" {...menuTrigger(card, 'a', 'context')}>
        Card a
      </button>
    </div>
  );
}

const boardPage: CustomPageV1 = {
  kind: 'custom',
  scope: 'connection',
  title: 'Board',
  icon: 'layers',
  Body: Board,
};
const landingPage: CustomPageV1 = {
  kind: 'custom',
  scope: 'plugin',
  title: 'Landing',
  icon: 'layers',
  Body: Board,
};

const rowOutlet = vi.fn<(row: Row) => MenuOutlet | undefined>((row) => ({
  point: 'actions',
  context: { tag: row.tag },
}));
const rowDetail = vi.fn<(row: Row) => RowDetail | undefined>((row) => ({
  page: 'item',
  params: { name: row.name },
}));
/** What the list says a row is called: its name, unless a test says otherwise. A host with a plugin that is wrong here must say no row, never the row's key. */
const rowLabel = vi.fn<(row: Row) => unknown>((row) => row.name);

type BaselineCounts = { windowCommits: number; listCellRenders: number; rowMenuCalls: number };
const baselineCounts = (): BaselineCounts => ({
  windowCommits: 0,
  listCellRenders: 0,
  rowMenuCalls: 0,
});
const listRenders = (baseline: BaselineCounts) => ({
  listCellRenders: baseline.listCellRenders,
  listDataRenders: counts.usePage,
});

type Options = {
  /** The window's store of chosen columns and row buttons; a list without one offers neither. */
  readonly layouts?: ColumnLayouts;
  /** The route of the tab names no connection. */
  readonly unnamed?: boolean;
  readonly contributing?: ExtensionSource;
  readonly rows?: readonly Row[];
  readonly record?: (row: Row) => HostRecord | undefined;
  readonly typeTarget?: TypeActionTarget;
  readonly activity?: ActivityFeed;
  readonly baseline?: BaselineCounts;
  readonly header?: boolean;
  readonly commands?: boolean;
  readonly outlet?: boolean;
  readonly menu?: boolean;
  readonly connected?: boolean;
  readonly filterList?: boolean;
  /** The owner has a sidebar and the contributor a tool to open in it. */
  readonly tool?: boolean;
  /** The board asks at render. */
  readonly eager?: boolean;
  /** A second tab, the board's, to switch to. */
  readonly two?: boolean;
  /** The window reads the graph, so the page of an object knows what it is linked to. */
  readonly graph?: boolean;
  /** The list says where each row's page is (`item`, the owner's detail page, which has the contributor's tab). `uid`: the page names its objects by a key of its own and the list states it. `replaced`: the page names another key than the list's. `loading`: its data is on its way until `ready`. `refreshing`: its data is here and being refreshed until `ready`. `nothing`: its view places no tab. */
  readonly detail?: 'page' | 'uid' | 'replaced' | 'loading' | 'refreshing' | 'nothing';
  /** The tab points the owner's detail page states that it places (`DetailPageDefinition.tabPoints`). */
  readonly tabPoints?: readonly string[];
  /** The contributor of commands is a plugin with pages of its own (Acme's), where it is otherwise route-less. */
  readonly contributor?: boolean;
};

/** The next thing the live page shows: by default another version of the same object. */
function change(next: Partial<LiveItem> = {}) {
  act(() => {
    arrival.live = { ...arrival.live!, version: arrival.live!.version + 1, ...next };
    for (const fn of arrival.listeners) {
      fn();
    }
  });
}

async function mount(
  kind: 'list' | 'board' | 'landing' | 'item',
  {
    rows: initialRows = ROWS,
    record,
    typeTarget = itemType,
    activity,
    baseline,
    header = false,
    commands = true,
    outlet = true,
    menu = true,
    connected = true,
    filterList = false,
    tool = false,
    eager = false,
    two = false,
    detail,
    tabPoints,
    contributor = false,
    contributing,
    unnamed = false,
    graph = false,
    layouts,
  }: Options = {},
) {
  const sources = graph
    ? createSourceDouble(neighbourhood([node('item', 'alpha', 0)], []))
    : undefined;
  hub.use = sources?.double.use as typeof hub.use;
  const authority = new ExtensionAuthority();
  await authority.replaceSources(tool ? [peerTools, ownerTools] : [contributing ?? peer, owner]);
  let rows = initialRows;
  let notices: NoticesStore | undefined;
  politeRegion = undefined;
  const listeners = new Set<() => void>();
  const set = (next: readonly Row[]) => {
    act(() => {
      rows = next;
      for (const fn of listeners) {
        fn();
      }
    });
  };

  const usePage = (): ListPageViewV1<Row> => {
    counts.usePage += 1;
    const bindings = useNotices();
    notices = bindings.store;
    politeRegion = bindings.announcer.polite;
    const current = useSyncExternalStore(
      (fn) => {
        listeners.add(fn);
        return () => {
          listeners.delete(fn);
        };
      },
      () => rows,
    );
    const source = useMemo(
      () => ({
        state: { kind: 'ready' as const },
        rows: current,
        complete: true,
        refreshing: false,
        refresh: async () => undefined,
      }),
      [current],
    );
    return {
      frame: { tab: { title: 'Items', icon: 'box' }, path: ['Owner', 'Items'] },
      source,
      ...(header ? { headerMenuOutlet: HEADER_OUTLET } : {}),
      ...(record === undefined
        ? {}
        : { record, typeTarget: typeTarget === itemType ? named : typeTarget }),
    };
  };

  arrival.state = { loaded: detail !== 'loading', refreshing: detail === 'refreshing' };
  arrival.places = detail !== 'nothing';
  arrival.live = kind === 'item' ? FIRST : undefined;
  arrival.key =
    detail === 'replaced'
      ? (row) => `${row.key}-again`
      : detail === 'uid'
        ? (row) => `uid-${row.name}`
        : (row) => row.key;
  rowDetail.mockImplementation((row) => ({
    page: 'item',
    params: { name: row.name },
    ...(detail === 'uid' ? { key: `uid-${row.name}` } : {}),
  }));
  readAsset.mockImplementation((_id, _generation, role) =>
    assetRead(role === 'features' ? features : tool ? views : inspectViews),
  );
  const ready = () => {
    act(() => {
      arrival.state = { loaded: true, refreshing: false };
      for (const fn of arrival.listeners) {
        fn();
      }
    });
  };

  const list = {
    kind: 'list',
    definition: {
      title: 'Items',
      nouns: { one: 'Item', other: 'Items' },
      columns: [
        {
          id: 'name',
          header: 'Name',
          fit: 'id',
          text: (row) => row.name,
          cell: (row) => {
            if (baseline !== undefined) {
              baseline.listCellRenders += 1;
            }

            return <button type="button">{row.name}</button>;
          },
        },
      ],
      lines: 1,
      getRowKey: (row) => row.key,
      searchText: (row) => row.name,
      ...(commands
        ? {
            commands: {
              menu: [{ id: 'export', label: 'Export items', onSelect: () => undefined }],
            },
          }
        : {}),
      ...(menu
        ? {
            rowMenu: () => {
              if (baseline !== undefined) {
                baseline.rowMenuCalls += 1;
              }

              return [
                {
                  kind: 'action' as const,
                  id: 'copy',
                  label: 'Copy name',
                  onSelect: () => undefined,
                },
              ];
            },
          }
        : {}),
      ...(outlet ? { rowOutlet } : {}),
      ...(detail ? { rowDetail: (row: Row) => rowDetail(row) } : {}),
      rowLabel: (row: Row) => rowLabel(row) as string | undefined,
    },
    usePage,
  } satisfies ListPageV1<Row>;
  // Whether the filtering source may be acted on: a list that may be out of date names no type to act on, as a plugin's does.
  let access: 'readable' | 'stale' = 'readable';
  let context = 'west';
  // A list that comes back may have the same row objects, or what was read anew, and may name its context anew.
  const reach = (next: typeof access, read: readonly Row[] = [...rows], key = context) => {
    access = next;
    context = key;
    set(read);
  };

  const filtered: FilterListPageV1<Row> = {
    kind: 'filter-list',
    definition: {
      ...list.definition,
      filters: {
        fields: [
          { id: 'tag', label: 'Tag', kind: 'string', suggest: 'observed', read: (row) => row.tag },
        ],
      },
    },
    usePage: () => {
      const view = usePage();
      return {
        ...view,
        ...(access === 'stale' ? { typeTarget: undefined } : {}),
        source: {
          ...view.source,
          filtering: {
            contextKey: context,
            access,
            received: 'snapshot',
            enumeration: 'exhausted',
          },
        },
      };
    },
  };
  const board: CustomPageV1 = eager ? { ...boardPage, Body: EagerBoard } : boardPage;
  const contribution = acme({
    pages: {
      ...acme().pages,
      items: filterList ? filtered : list,
      board,
      landing: landingPage,
      item: itemPage(tabPoints),
    },
    home: 'items',
    landing: kind === 'landing' ? 'landing' : undefined,
    ...(tool
      ? {
          sidebar: {
            label: 'Owner navigation',
            title: 'Owner',
            outlet: 'tools',
            nodes: SIDEBAR_NODES,
            useNodes: () => SIDEBAR_NODES,
          },
        }
      : {}),
  });
  const plugins = pluginSource([
    { id: 'owner', phase: 'ready', name: 'Owner', contribution, generation: owner.generation },
    ...(contributor
      ? [{ id: 'cmd', phase: 'ready' as const, name: 'Cmd', contribution: acme() }]
      : []),
  ]);
  const routed =
    kind === 'list'
      ? listRoute
      : kind === 'board'
        ? boardRoute
        : kind === 'item'
          ? itemRoute('alpha')
          : landingRoute;
  const here = unnamed ? { ...routed, params: {} } : routed;
  const tabs = [
    { id: 'T', pinned: false, route: here, history: { entries: [here], index: 0 } },
    ...(two
      ? [
          {
            id: 'U',
            pinned: false,
            route: boardRoute,
            history: { entries: [boardRoute], index: 0 },
          },
        ]
      : []),
  ];
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: { version: STATE_VERSION, active: 'T', tabs },
  });
  const session = openSession(memoryStorage(text).storage, text);
  let store: TabsStore | undefined;
  const captured: LoadedSession = {
    ...session,
    attach: (parts) => {
      store = parts.tabs as TabsStore;
      return session.attach(parts);
    },
  };
  let listed = 'west';
  let reads = 0;
  const statuses = new Set<() => void>();
  const relist = (key: string) => {
    act(() => {
      listed = key;
      for (const fn of statuses) {
        fn();
      }
    });
  };

  // The window's store asks for the connections 100 ms after an event: `relisted` is `relist` that waits for the list it brings to be read and published.
  const relisted = async (key: string) => {
    const before = reads;
    relist(key);
    await waitFor(() => {
      expect(reads).toBeGreaterThan(before);
    });
    await act(async () => undefined);
  };

  let also: readonly string[] = [];
  const join = (key: string) => {
    also = [key];
    relist(listed);
  };

  const states = async () => {
    reads += 1;
    return {
      owner: [listed, ...also].map((id) => ({
        connection: { id, name: id },
        readiness: connected && !held && !lost ? 'CONNECTED' : 'DISCONNECTED',
        held,
        ...move,
      })),
    };
  };

  // A long outage has the connection declared lost, and then found again.
  let lost = false;
  const lose = async (next: boolean) => {
    lost = next;
    await relisted(listed);
  };

  // The host's word that a connection came to reach another system: waiting for a person, or answered by one in another window.
  let move: { readonly moveID?: string; readonly moved?: boolean } = {};
  const moveConnection = async (waiting: boolean) => {
    move = { moveID: 'move-1', moved: waiting };
    await relisted(listed);
  };

  // A person disconnected the connection, in another window, or connected it again.
  let held = false;
  const holding = new Set<(plugin: string, key: string, held: boolean) => void>();
  /** The host's word of a hold, or of its end: the word of a hold comes before its list says anything else, and before this window hears of the connection. */
  const hold = async (next: boolean) => {
    held = next;
    act(() => {
      for (const listener of holding) {
        listener('owner', 'west', next);
      }
    });
    if (!next) {
      await relisted(listed);
    }
  };

  /** The plugin's process ends and is started again: a new load of it, under a new generation. */
  const restart = async () => {
    const [first, ...rest] = plugins.getSnapshot();
    act(() => {
      plugins.set([{ id: first.id, name: first.name, phase: 'loading' }, ...rest]);
    });
    await act(async () =>
      authority.replaceSources([peer, { ...owner, generation: 'owner-again' }]),
    );
    act(() => {
      plugins.set([{ ...first, generation: 'owner-again' }, ...rest]);
    });
    await act(async () => undefined);
  };

  const tree = (
    <MenuHost>
      <ExtensionAuthorityContext.Provider value={authority}>
        <PluginHost
          plugins={plugins}
          inventory="ready"
          link={NO_ROUTE}
          onRetry={vi.fn()}
          onRetryInventory={vi.fn()}
          terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }}
          session={captured}
          activity={activity}
          graph={
            sources
              ? {
                  ...sources.source,
                  recorded: {
                    getSnapshot: () => recorded,
                    subscribe: () => () => undefined,
                    markNoticed: async () => undefined,
                  },
                  offered: () => false,
                }
              : undefined
          }
          connections={{
            ...unusedVerbs,
            states,
            start: async () => ({ status: 'CONNECTED' }),
            onSync: () => () => undefined,
            onHeld: (listener) => {
              holding.add(listener);
              return () => {
                holding.delete(listener);
              };
            },
            onStatus: (notify) => {
              statuses.add(notify);
              return () => {
                statuses.delete(notify);
              };
            },
          }}
        />
      </ExtensionAuthorityContext.Provider>
    </MenuHost>
  );
  const root = (
    <ColumnLayoutsContext.Provider value={layouts}>
      <QueryClientProvider client={new QueryClient()}>{tree}</QueryClientProvider>
    </ColumnLayoutsContext.Provider>
  );
  render(
    baseline === undefined ? (
      root
    ) : (
      <Profiler
        id="page-menus"
        onRender={() => {
          baseline.windowCommits += 1;
        }}
      >
        {root}
      </Profiler>
    ),
  );
  await (kind === 'list'
    ? screen.findByRole('button', { name: 'alpha' })
    : screen.findByRole('button', { name: kind === 'item' ? 'Attach' : 'Card a' }));
  return {
    authority,
    set,
    reach,
    lose,
    relist,
    relisted,
    hold,
    moveConnection,
    restart,
    ready,
    join,
    connectionReads: () => reads,
    tabs: () => store!,
    notices: () => notices ?? probe.notices!,
  };
}

// A menu loads this file when a submenu opens. Its first load, on a busy machine, takes longer than a waitFor waits.
beforeAll(async () => {
  await import('./extensions/openLinked');
});
beforeAll(() => {
  installDialog();
  installPopover();
  vi.stubGlobal('fetch', network);
});
afterAll(() => {
  teardown();
  vi.unstubAllGlobals();
});
const assetRead = (
  text: string | Promise<string>,
): PromiseLike<string> & { cancel(): Promise<void> } =>
  Object.assign(Promise.resolve(text), { cancel: async () => undefined });
// The window's keyboard bindings are the host's settings, read over the network; these tests count the calls the window makes, so the store is one in memory.
beforeEach(async () => {
  provideKeymapBindings(window, (await memoryBindings()).bindings);
});

afterEach(() => {
  provideKeymapBindings(window, undefined);
});

beforeEach(() => {
  network.mockClear();
  nativeCatalog.encoded = '[]';
  vi.mocked(Call.ByName).mockClear();
  vi.mocked(Call.ByID).mockClear();
  vi.mocked(Call.Call).mockClear();
  nativeActions.callHostAction.mockReset().mockResolvedValue({ kind: 'null' });
  nativeActions.confirmExtensionCommand.mockReset();
  nativeActions.startResourceAction.mockReset();
  nativeActions.withHostActionConnectionReady
    .mockReset()
    .mockImplementation(async (_plugin, _route, run) => run());
  rowOutlet.mockClear();
  rowDetail.mockClear();
  rowLabel.mockReset().mockImplementation((row) => row.name);
  counts.usePage = 0;
  ran.mockClear();
  probe.extensions = undefined;
  probe.last = undefined;
  probe.about = ROW_NAME;
  vi.spyOn(PluginManager, 'ReadExtensionAsset').mockImplementation(readAsset);
  readAsset
    .mockReset()
    .mockImplementation((_id, _generation, role) =>
      assetRead(role === 'features' ? features : views),
    );
});
afterEach(() => {
  cleanup();
  resetConnectionReadinessForTests();
  vi.useRealTimers();
  vi.restoreAllMocks();
  expect(network).not.toHaveBeenCalled();
});

const rowOf = (name: string) => screen.getByRole('button', { name }).closest('tr')!;
/** What the open menu draws, in order, by the labels of its items. */
// Without the host's own Copy, which every row's menu has (`page/ListPage.rowActions.test.tsx`).
const drawn = () =>
  within(screen.getByRole('menu'))
    .getAllByRole('menuitem')
    .map((item) => item.getAttribute('aria-label'))
    .filter((label) => label !== 'Copy');
const told = (store: NoticesStore) =>
  store.selectors
    .recent()
    .map((record) => [record.source, record.title, record.text, record.severity]);
const openRow = (name: string) =>
  fireEvent.contextMenu(rowOf(name), { button: 2, clientX: 40, clientY: 60 });
const dismissMenu = () =>
  fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
const openCard = (name: string) =>
  fireEvent.contextMenu(screen.getByRole('button', { name }), { button: 2 });
const more = (title: string) => screen.getByRole('button', { name: `More actions for ${title}` });

it.each([false, true])(
  'extends a row menu with the row’s facts only at opening (filter-list: %s)',
  async (filterList) => {
    const { authority } = await mount('list', { filterList });
    const place = vi.spyOn(authority, 'setPlacement');
    expect(rowOutlet).not.toHaveBeenCalled();
    expect(rowLabel).not.toHaveBeenCalled();
    expect(place).not.toHaveBeenCalled();
    openRow('alpha');
    expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
    const rule = within(screen.getByRole('menu')).getByRole('separator');
    // The host's Copy closes the page's own group.
    expect([
      rule.previousElementSibling?.getAttribute('aria-label'),
      rule.nextElementSibling?.getAttribute('aria-label'),
    ]).toEqual(['Copy', 'Always item']);
    expect(screen.getByRole('menuitem', { name: 'Gated item' })).toHaveAttribute(
      'aria-description',
      'peer',
    );
    expect(rowOutlet.mock.calls.map(([row]) => row.key)).toEqual(['a']);
    expect(rowLabel.mock.calls.map(([row]) => row.key)).toEqual(['a']);
    expect(place).toHaveBeenCalledOnce();
    await userEvent.setup().keyboard('{Escape}');
    openRow('beta');
    expect(drawn()).toEqual(['Copy name', 'Always item']);
    expect(readAsset).not.toHaveBeenCalled();
  },
);

it('offers on the row of a list what opens the links of the object its record names, and reads nothing before the menu is shown', async () => {
  serveRowActions(rowActions);
  const linking: ExtensionSource = {
    ...peer,
    manifest: manifest('peer', {
      offers: [
        ...offers,
        { ...mp, id: 'open', label: 'Open', requests: [], action: { kind: 'openLinked' } },
      ],
      bindings: [
        ...edges,
        { target: 'owner/actions', offer: 'open', when: [{ linked: 'widgets' }] },
      ],
    }),
  };
  const widget = {
    pluginID: 'peer',
    route: { connection: 'north' },
    reference: {
      address: { provider: 'peer', authority: 'a', type: 'widgets', scope: [], id: 'w1' },
    },
  };
  contribution
    .mockReset()
    .mockImplementation(async () => ({
      asks: [{ id: '0', linked: 'yes', nodes: [{ resource: widget }], truncated: false }],
    }));
  const rows = ROWS.map((row) => observedRow(row));
  await mount('list', { rows, record: (row) => row.record, contributing: linking });
  await act(async () => undefined);
  expect(contribution).not.toHaveBeenCalled();

  openRow('beta');
  expect(contribution).not.toHaveBeenCalled();
  act(() => {
    screen.getByRole('menuitem', { name: 'Open linked' }).focus();
  });
  await userEvent.setup().keyboard('{ArrowRight}');

  expect(await screen.findByRole('menuitem', { name: 'Open w1' })).toBeVisible();
  expect(contribution.mock.calls).toEqual([
    [
      'peer',
      {
        pluginID: 'owner',
        route: { connection: 'west' },
        reference: rows[1].record?.record.reference,
      },
      { asks: [{ id: '0', kinds: ['widgets'] }] },
    ],
  ]);
});

it.each([
  ['has no record', () => undefined],
  ['is recorded in another connection', (row: Row) => observedRow(row, 'elsewhere', 'east').record],
  [
    'has an adapter that throws',
    () => {
      throw new Error('adapter');
    },
  ],
])('offers nothing that opens links on a row that %s', async (_name, record) => {
  serveRowActions([]);
  const linking: ExtensionSource = {
    ...peer,
    manifest: manifest('peer', {
      offers: [
        ...offers,
        { ...mp, id: 'open', label: 'Open', requests: [], action: { kind: 'openLinked' } },
      ],
      bindings: [
        ...edges,
        { target: 'owner/actions', offer: 'open', when: [{ linked: 'widgets' }] },
      ],
    }),
  };
  await mount('list', { record, contributing: linking });
  await act(async () => undefined);

  openRow('beta');

  expect(screen.getByRole('menuitem', { name: 'Always item' })).toBeVisible();
  expect(screen.queryByRole('menuitem', { name: 'Open linked' })).toBeNull();
});

it('reads the links of the object a row is when the submenu opens, not of the one it was when the menu did', async () => {
  // A list with no backend action on its rows: nothing else ends the open menu when a row's record is replaced.
  serveRowActions([]);
  const linking: ExtensionSource = {
    ...peer,
    manifest: manifest('peer', {
      offers: [
        ...offers,
        { ...mp, id: 'open', label: 'Open', requests: [], action: { kind: 'openLinked' } },
      ],
      bindings: [
        ...edges,
        { target: 'owner/actions', offer: 'open', when: [{ linked: 'widgets' }] },
      ],
    }),
  };
  contribution
    .mockReset()
    .mockImplementation(async () => ({
      asks: [{ id: '0', linked: 'no', nodes: [], truncated: false }],
    }));
  const rows = ROWS.map((row) => observedRow(row));
  const { set } = await mount('list', { rows, record: (row) => row.record, contributing: linking });
  await act(async () => undefined);
  openRow('beta');

  // Another object has the name now, with the same facts.
  const replaced = observedRow(ROWS[1], 'observed-b-again', 'west', '2');
  set([rows[0], replaced, rows[2]]);
  await act(async () => undefined);
  act(() => {
    screen.getByRole('menuitem', { name: 'Open linked' }).focus();
  });
  await userEvent.setup().keyboard('{ArrowRight}');

  expect(await screen.findByRole('menuitem', { name: 'Nothing linked' })).toBeVisible();
  expect(contribution.mock.calls.map(([, subject]) => subject.reference)).toEqual([
    replaced.record?.record.reference,
  ]);
});

it('offers on a row menu what its connection serves, from the first opening after the catalog has loaded', async () => {
  const serves: ExtensionSource = {
    ...peer,
    manifest: manifest('peer', {
      offers,
      bindings: edges.map((edge) =>
        edge.offer === 'always'
          ? { ...edge, when: [{ serves: [{ provider: 'owner', type: '*' }] }] }
          : edge,
      ),
    }),
  };
  const { authority } = await mount('list', { contributing: serves });
  const key = JSON.stringify(['owner', 'west']);
  await waitFor(() => {
    expect(servedNeeds(authority)).toBe(key);
  });
  act(() => {
    setServed(authority, key, { provider: 'owner', types: [itemType.type], unread: [] });
  });
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
  dismissMenu();
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
});

it('asks of the only connection of a plugin for a page whose route named none, and still once there is another', async () => {
  const serves: ExtensionSource = {
    ...peer,
    manifest: manifest('peer', {
      offers,
      bindings: edges.map((edge) =>
        edge.offer === 'always'
          ? { ...edge, when: [{ serves: [{ provider: 'owner', type: '*' }] }] }
          : edge,
      ),
    }),
  };
  const { authority, join } = await mount('list', { contributing: serves, unnamed: true });
  await waitFor(() => {
    expect(servedNeeds(authority)).toBe(JSON.stringify(['owner', 'west']));
  });
  join('east');
  await act(async () => undefined);
  expect(servedNeeds(authority)).toBe(JSON.stringify(['owner', 'west']));
});

it('asks for the page of the tab as the tab goes elsewhere', async () => {
  const serves: ExtensionSource = {
    ...peer,
    manifest: manifest('peer', {
      offers,
      bindings: edges.map((edge) =>
        edge.offer === 'always'
          ? { ...edge, when: [{ serves: [{ provider: 'owner', type: '*' }] }] }
          : edge,
      ),
    }),
  };
  const { authority, tabs } = await mount('list', { contributing: serves, contributor: true });
  await waitFor(() => {
    expect(servedNeeds(authority)).toBe(JSON.stringify(['owner', 'west']));
  });
  act(() => {
    tabs().open({
      route: { plugin: 'cmd', contribution: 'widgets', params: { connection: 'west' } },
    });
  });
  expect(servedNeeds(authority)).toBe('');
});

it('combines local and contributed items with ordered row actions, and keeps destructive actions last', async () => {
  serveRowActions(rowActions);
  const { notices } = await mount('list', {
    rows: ROWS.map((row) => observedRow(row)),
    record: (row) => row.record,
    filterList: true,
  });
  await act(async () => undefined);

  openRow('beta');
  expect(drawn()).toEqual([
    'Copy name',
    'Always item',
    'Check item',
    'Inspect item',
    'Share item',
    'Remove item',
  ]);
  expect(screen.getByRole('menuitem', { name: 'Check item' })).toHaveAttribute(
    'aria-disabled',
    'true',
  );
  const beforeRemove = screen.getByRole('menuitem', { name: 'Remove item' }).previousElementSibling;
  expect(beforeRemove).toHaveAttribute('role', 'separator');
  const user = userEvent.setup();
  await user.click(screen.getByRole('menuitem', { name: 'Always item' }));
  await waitFor(() => {
    expect(told(notices())).toEqual([['peer', 'Always item · beta', 'Always told', 'info']]);
  });

  openRow('alpha');
  expect(screen.getByRole('menuitem', { name: 'Check item' })).not.toHaveAttribute(
    'aria-disabled',
    'true',
  );
  await user.click(screen.getByRole('menuitem', { name: 'Check item' }));
  expect(
    await screen.findByRole('dialog', { name: /^(Report|Inspect|Check|Share)[^:]*$/ }),
  ).toBeVisible();
  expect(nativeActions.callHostAction).toHaveBeenCalledWith(
    expect.objectContaining({
      pluginID: 'owner',
      request: expect.objectContaining({
        action: 'check',
        route: { connection: 'west' },
        reference: expect.objectContaining({
          incarnation: 'observed-a',
          address: expect.objectContaining({ id: 'alpha' }),
        }),
      }),
    }),
  );
});

// The rows of a list that may be out of date are what was last read: their menu keeps every item, and nothing that acts may be chosen.
const dimmed = (name: string) =>
  screen.getByRole('menuitem', { name }).getAttribute('aria-disabled') === 'true';
const ACTING = ['Copy name', 'Check item', 'Inspect item', 'Share item', 'Remove item'];
const SHOWING = ['Always item'];

async function mountStaleable(contributing?: ExtensionSource) {
  serveRowActions(rowActions);
  const mounted = await mount('list', {
    rows: ROWS.map((row) => observedRow(row)),
    record: (row) => row.record,
    filterList: true,
    ...(contributing ? { contributing } : {}),
  });
  await act(async () => undefined);
  return mounted;
}

it("builds the same row menu on a list that may be out of date, with what acts dimmed for the list's mark and what only shows usable", async () => {
  const { reach } = await mountStaleable();
  openRow('alpha');
  const live = drawn();
  dismissMenu();

  reach('stale');
  openRow('alpha');
  expect(drawn()).toEqual(live);
  for (const name of ACTING) {
    expect(dimmed(name)).toBe(true);
    expect(screen.getByRole('menuitem', { name })).toHaveAttribute(
      'aria-description',
      expect.stringMatching(/out of date/i),
    );
  }

  for (const name of [...SHOWING, 'Copy']) {
    expect(dimmed(name)).toBe(false);
  }
});

it('dims an open row menu when the list goes out of date, runs nothing then, and gives it back when the list is current', async () => {
  const { reach } = await mountStaleable();
  nativeActions.startResourceAction.mockReturnValue(
    Object.assign(new Promise<never>(() => undefined), { cancel: vi.fn() }),
  );
  openRow('alpha');
  const live = drawn();

  reach('stale');
  expect(drawn()).toEqual(live);
  for (const name of ACTING) {
    expect(dimmed(name)).toBe(true);
  }

  fireEvent.click(screen.getByRole('menuitem', { name: 'Remove item' }));
  fireEvent.click(screen.getByRole('menuitem', { name: 'Inspect item' }));
  expect(nativeActions.callHostAction).not.toHaveBeenCalled();
  expect(nativeActions.startResourceAction).not.toHaveBeenCalled();
  expect(screen.queryByRole('dialog')).toBeNull();

  reach('readable');
  expect(drawn()).toEqual(live);
  expect(dimmed('Inspect item')).toBe(false);
  await userEvent.setup().click(screen.getByRole('menuitem', { name: 'Check item' }));
  expect(await screen.findByRole('dialog', { name: /Check/ })).toBeVisible();
});

it('gives back a row menu that was opened on an out-of-date list, with what the current rows allow', async () => {
  const { reach } = await mountStaleable();
  reach('stale');
  openRow('alpha');
  expect(dimmed('Check item')).toBe(true);

  reach('readable');
  await act(async () => undefined);
  expect(dimmed('Check item')).toBe(false);
  await userEvent.setup().click(screen.getByRole('menuitem', { name: 'Check item' }));
  expect(await screen.findByRole('dialog', { name: /Check/ })).toBeVisible();
});

it.each(['open', 'opened'] as const)(
  "gives back the server's actions of a row menu after a connection that was lost (%s)",
  async (when) => {
    const { reach, lose } = await mountStaleable();
    openRow('alpha');
    const live = drawn();
    dismissMenu();
    if (when === 'open') {
      openRow('alpha');
    }

    reach('stale');
    await lose(true);
    if (when === 'opened') {
      openRow('alpha');
    }

    expect(drawn()).toEqual(live);
    expect(dimmed('Inspect item')).toBe(true);
    reach('readable');
    await act(async () => undefined);
    expect(drawn()).toEqual(live);
    expect(dimmed('Inspect item')).toBe(true);
    // The list is current: what holds the items is the connection, and they say so.
    expect(screen.getByRole('menuitem', { name: 'Inspect item' })).toHaveAttribute(
      'aria-description',
      'Waiting for the connection.',
    );
    await lose(false);
    await act(async () => undefined);
    expect(drawn()).toEqual(live);
    expect(dimmed('Inspect item')).toBe(false);
  },
);

it.each([false, true])(
  'keeps an open row menu when the list comes back under a new context (opened while out of date: %s)',
  async (late) => {
    const { reach } = await mountStaleable();
    openRow('alpha');
    const live = drawn();
    if (late) {
      dismissMenu();
    }

    reach('stale');
    if (late) {
      openRow('alpha');
    }

    reach(
      'readable',
      ROWS.map((row) => readAgain(row)),
      'west-again',
    );
    await act(async () => undefined);
    expect(drawn()).toEqual(live);
    expect(dimmed('Inspect item')).toBe(false);
  },
);

it("dims a contributor's command on a list that may be out of date", async () => {
  const { reach } = await mountStaleable(commander);
  reach('stale');
  openRow('alpha');
  expect(dimmed('Run it')).toBe(true);
});

/** What the list reads of a row once it is current again: a new object for the row, of the same resource unless it was made again. */
const readAgain = (row: Row, incarnation = `observed-${row.key}`) =>
  observedRow(row, incarnation, 'west', '2');
const titled = (store: NoticesStore) => store.selectors.recent().map((record) => record.title);

it('keeps the actions of an open row menu when the list comes back with its rows read anew', async () => {
  const { reach } = await mountStaleable();
  openRow('alpha');
  const live = drawn();

  reach('stale');
  reach(
    'readable',
    ROWS.map((row) => readAgain(row)),
  );
  await act(async () => undefined);
  expect(drawn()).toEqual(live);
  await userEvent.setup().click(screen.getByRole('menuitem', { name: 'Check item' }));
  expect(await screen.findByRole('dialog', { name: /Check/ })).toBeVisible();
});

it.each(['before', 'while'] as const)(
  'closes a row menu opened %s the list was out of date when its object was made again meanwhile, and says so',
  async (when) => {
    const { reach, notices } = await mountStaleable();
    if (when === 'before') {
      openRow('alpha');
      reach('stale');
    } else {
      reach('stale');
      openRow('alpha');
    }

    reach('readable', [
      readAgain(ROWS[0], 'observed-again'),
      ...ROWS.slice(1).map((row) => readAgain(row)),
    ]);
    await act(async () => undefined);
    expect(screen.queryByRole('menu')).toBeNull();
    expect(titled(notices())).toEqual([expect.stringMatching(/no longer in the list/)]);
  },
);

it('closes a row menu whose row is gone when the list is current again, and says so', async () => {
  const { reach, notices } = await mountStaleable();
  reach('stale');
  openRow('alpha');

  reach(
    'readable',
    ROWS.slice(1).map((row) => readAgain(row)),
  );
  await act(async () => undefined);
  expect(screen.queryByRole('menu')).toBeNull();
  expect(titled(notices())).toEqual([expect.stringMatching(/no longer in the list/)]);
});

const armedActions = [
  {
    ...actionBase,
    id: 'rotate',
    label: 'Rotate item',
    availability: { reason: 'Declared reason.', provider: { operations: ['items:rotate'] } },
  },
  {
    ...actionBase,
    id: 'seal',
    label: 'Seal item',
    availability: { reason: 'Declared reason.', provider: { operations: ['items:seal'] } },
  },
] satisfies ActionDescriptor[];
const accessCalls = () =>
  vi.mocked(Call.ByName).mock.calls.filter(([method]) => method === nativeAccess.method);

it('asks the provider once when a row menu opens, and draws its answer in the open menu', async () => {
  serveRowActions([...rowActions, ...armedActions]);
  nativeAccess.answer =
    '[{"action":"rotate","state":"allowed"},{"action":"seal","state":"denied","reason":"Your role cannot seal items."}]';
  await mount('list', {
    rows: ROWS.map((row) => observedRow(row)),
    record: (row) => row.record,
    filterList: true,
  });
  await act(async () => undefined);
  expect(accessCalls()).toHaveLength(0);

  openRow('alpha');
  // The items wait for the answer, disabled; the call is made when the menu opens and not before.
  expect(accessCalls()).toHaveLength(1);
  const [, pluginID, connection, encoded] = accessCalls()[0] as [string, string, string, string];
  expect([pluginID, connection]).toEqual(['owner', 'west']);
  expect(JSON.parse(encoded)).toEqual({
    reference: expect.objectContaining({
      incarnation: 'observed-a',
      address: expect.objectContaining({ id: 'alpha' }),
    }),
    actions: ['rotate', 'seal'],
  });
  // While the call is in flight the menu says so, and not that nothing was asked.
  expect(screen.getByRole('menuitem', { name: 'Rotate item' })).toHaveAttribute(
    'aria-description',
    expect.stringMatching(/checking your access/i),
  );
  expect(screen.getByRole('menuitem', { name: 'Seal item' })).toHaveAttribute(
    'aria-disabled',
    'true',
  );
  const before = politeRegion?.getSnapshot().serial ?? 0;
  await waitFor(() => {
    expect(screen.getByRole('menuitem', { name: 'Rotate item' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });
  expect(screen.getByRole('menuitem', { name: 'Seal item' })).toHaveAttribute(
    'aria-disabled',
    'true',
  );
  // The denial is the plugin's own sentence, quoted and attributed to it.
  expect(screen.getByRole('menuitem', { name: 'Seal item' })).toHaveAttribute(
    'aria-description',
    'owner says: “Your role cannot seal items.”',
  );
  // The answers are told politely, once.
  expect(politeRegion!.getSnapshot().serial).toBe(before + 1);
  expect(politeRegion!.getSnapshot().text).toMatch(/access checked/i);
  expect(accessCalls()).toHaveLength(1);

  await userEvent.setup().keyboard('{Escape}');
  openRow('beta');
  expect(accessCalls()).toHaveLength(2);
});

it('keeps an action that the provider allowed on through twenty versions of the object, and runs it while the provider is asked about the last one', async () => {
  serveRowActions([{ ...armedActions[0], effect: 'write' } satisfies ActionDescriptor]);
  nativeAccess.answer = '[{"action":"rotate","state":"allowed"}]';
  nativeActions.startResourceAction.mockReturnValue(
    Object.assign(new Promise<never>(() => undefined), { cancel: vi.fn() }),
  );
  const { set } = await mount('list', {
    rows: [observedRow(ROWS[0])],
    record: (row) => row.record,
    menu: false,
    outlet: false,
  });
  await act(async () => undefined);
  openRow('alpha');
  const rotate = () => screen.getByRole('menuitem', { name: 'Rotate item' });
  await waitFor(() => {
    expect(rotate()).not.toHaveAttribute('aria-disabled', 'true');
  });

  // No answer comes between two of them.
  for (let version = 2; version <= 21; version += 1) {
    set([observedRow(ROWS[0], 'observed-a', 'west', String(version))]);
    expect(rotate()).not.toHaveAttribute('aria-disabled', 'true');
  }

  expect(accessCalls()).toHaveLength(21);
  fireEvent.click(rotate());
  await waitFor(() => {
    expect(nativeActions.startResourceAction).toHaveBeenCalledOnce();
  });
  expect(screen.queryByRole('dialog', { name: / failed$/ })).toBeNull();
});

it('makes no provider call when a row menu opens and none of its actions declares the arm', async () => {
  serveRowActions(rowActions);
  await mount('list', {
    rows: ROWS.map((row) => observedRow(row)),
    record: (row) => row.record,
    filterList: true,
  });
  await act(async () => undefined);
  openRow('alpha');
  expect(drawn()).toContain('Inspect item');
  expect(accessCalls()).toHaveLength(0);
});

it('does not offer actions for address-only or foreign-connection row evidence', async () => {
  serveRowActions(rowActions);
  const rows = [observedRow(ROWS[0], ''), observedRow(ROWS[1], 'birth-b', 'east')];
  await mount('list', { rows, record: (row) => row.record });
  await act(async () => undefined);

  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
  openRow('beta');
  expect(drawn()).toEqual(['Copy name', 'Always item']);
});

it('does not show actions outside the page type target’s selected dimensions', async () => {
  serveRowActions(rowActions);
  const rows = [
    observedRow(ROWS[0], undefined, undefined, undefined, [{ dimension: 'bay', value: 'other' }]),
    observedRow(ROWS[1], undefined, undefined, undefined, [{ dimension: 'bay', value: '2' }]),
  ];
  await mount('list', {
    rows,
    record: (row) => row.record,
    typeTarget: {
      ...itemType,
      scope: [
        { dimension: 'bay', match: 'oneOf', values: ['2'] },
        { dimension: 'acquisition-only', match: 'oneOf', values: ['north'] },
      ],
    },
  });
  await act(async () => undefined);

  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
  openRow('beta');
  expect(screen.getByRole('menuitem', { name: 'Inspect item' })).toBeVisible();
});

it('keeps an open row-only menu through a new version of its object, and ends it when the object is replaced', async () => {
  serveRowActions(rowActions);
  const initial = observedRow(ROWS[0]);
  const { set } = await mount('list', {
    rows: [initial],
    record: (row) => row.record,
    menu: false,
    outlet: false,
  });
  await act(async () => undefined);
  openRow('alpha');
  expect(screen.getByRole('menuitem', { name: 'Check item' })).not.toHaveAttribute(
    'aria-disabled',
    'true',
  );

  // The same object in a newer version: the menu stays, and the item says what that version allows.
  set([observedRow({ ...initial, tag: 'off' }, 'observed-a', 'west', '2')]);
  await act(async () => undefined);
  expect(screen.getByRole('menuitem', { name: 'Check item' })).toHaveAttribute(
    'aria-disabled',
    'true',
  );
  set([observedRow({ ...initial, tag: 'on' }, 'observed-a', 'west', '3')]);
  await act(async () => undefined);
  expect(screen.getByRole('menuitem', { name: 'Check item' })).not.toHaveAttribute(
    'aria-disabled',
    'true',
  );
  // Another object under the same key is not the row the menu was opened of.
  set([observedRow(initial, 'observed-b', 'west', '4')]);
  expect(screen.queryByRole('menu')).toBeNull();
});

it('runs a chosen row action on the version of the object that the list has at that moment', async () => {
  serveRowActions([
    {
      ...actionBase,
      id: 'restart',
      label: 'Restart item',
      effect: 'write',
    } satisfies ActionDescriptor,
  ]);
  nativeActions.startResourceAction.mockReturnValue(
    Object.assign(new Promise<never>(() => undefined), { cancel: vi.fn() }),
  );
  const { set } = await mount('list', {
    rows: [observedRow(ROWS[0])],
    record: (row) => row.record,
    menu: false,
    outlet: false,
  });
  await act(async () => undefined);
  openRow('alpha');
  set([observedRow(ROWS[0], 'observed-a', 'west', '2')]);
  await userEvent.setup().click(screen.getByRole('menuitem', { name: /^Restart item…?$/ }));
  // The runner refuses a call whose version the list no longer has, so this call is bound to the newer one.
  await waitFor(() => {
    expect(nativeActions.startResourceAction).toHaveBeenCalledOnce();
  });
  expect(screen.queryByRole('dialog', { name: / failed$/ })).toBeNull();
});

it.each([false, true])(
  'admits the first tracked row action on cold readiness and cancels pending consent for a replaced object (%s)',
  async (replaced) => {
    const restart = {
      ...actionBase,
      id: 'restart',
      label: 'Restart item',
      effect: 'write',
      confirmation: { title: 'Restart item?', label: 'Restart' },
    } satisfies ActionDescriptor;
    serveRowActions([restart]);
    vi.spyOn(resourceService, 'CheckConnection').mockResolvedValue({
      status: ConnectionStatusCode.ConnectionStatusConnected,
      connection: null,
      error: '',
      details: '',
    });
    nativeActions.withHostActionConnectionReady.mockImplementation(async (plugin, route, run) => {
      await requireConnectionReady(plugin, route.connection);
      return run();
    });
    const admission = Promise.withResolvers<{ task: { state: string } }>();
    const cancel = vi.fn(async () => {
      admission.reject(new DOMException('Consent cancelled', 'AbortError'));
    });
    nativeActions.startResourceAction.mockReturnValue(Object.assign(admission.promise, { cancel }));
    const first = observedRow(ROWS[0]);
    const { set } = await mount('list', {
      rows: [first],
      record: (row) => row.record,
      menu: false,
      outlet: false,
    });
    await act(async () => undefined);

    openRow('alpha');
    await userEvent.setup().click(screen.getByRole('menuitem', { name: /^Restart item…?$/ }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(nativeActions.startResourceAction).toHaveBeenCalledOnce();
    expect(nativeActions.startResourceAction.mock.calls[0]?.[0]).toMatchObject({
      request: { action: 'restart', reference: { incarnation: 'observed-a' } },
    });
    // A new version of the same object between the question and the call withdraws nothing.
    set([observedRow(ROWS[0], 'observed-a', 'west', '2')]);
    expect(cancel).not.toHaveBeenCalled();
    if (replaced) {
      set([observedRow(ROWS[0], 'new-incarnation', 'west', '3')]);
      expect(await screen.findByRole('dialog', { name: / failed$/ })).toHaveTextContent(
        'This resource was replaced by another one with the same name, so the action was cancelled. Nothing was sent, unless you had just approved it: then check Activity.',
      );
      expect(cancel).toHaveBeenCalledOnce();
    } else {
      await act(async () => {
        admission.resolve({ task: { state: 'running' } });
      });
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(cancel).not.toHaveBeenCalled();
    }
  },
);

it.each([
  ['the action is on its way', 'running'],
  ['its form is open', 'form'],
] as const)('takes a window out of sight for no change of place, while %s', async (_case, at) => {
  const form = at === 'form' ? { paramsSchema: { type: 'object' as const } } : {};
  serveRowActions([
    {
      ...actionBase,
      id: 'restart',
      label: 'Restart item',
      effect: 'write',
      ...form,
    } satisfies ActionDescriptor,
  ]);
  const admission = Promise.withResolvers<{ task: { state: string } }>();
  const cancel = vi.fn(async () => undefined);
  nativeActions.startResourceAction.mockReturnValue(Object.assign(admission.promise, { cancel }));
  await mount('list', {
    rows: [observedRow(ROWS[0])],
    record: (row) => row.record,
    menu: false,
    outlet: false,
  });
  await act(async () => undefined);
  openRow('alpha');
  const user = userEvent.setup();
  await user.click(screen.getByRole('menuitem', { name: /^Restart item…?$/ }));
  if (at === 'running') {
    await waitFor(() => {
      expect(nativeActions.startResourceAction).toHaveBeenCalledOnce();
    });
  } else {
    await screen.findByRole('dialog', { name: /^Restart item/ });
  }

  // Minimised, asleep or wholly covered: the engine hides the document, and shows it again.
  const cover = async (hidden: boolean) => {
    await act(async () => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
      document.dispatchEvent(new Event('visibilitychange'));
    });
  };

  try {
    await cover(true);
    await cover(false);
  } finally {
    Reflect.deleteProperty(document, 'hidden');
  }

  expect(cancel).not.toHaveBeenCalled();
  if (at === 'form') {
    const open = screen.getByRole('dialog', { name: /^Restart item/ });
    await user.click(within(open).getByRole('button', { name: /^(Restart item|Run)$/ }));
    await waitFor(() => {
      expect(nativeActions.startResourceAction).toHaveBeenCalledOnce();
    });
  }

  await act(async () => {
    admission.resolve({ task: { state: 'running' } });
  });
  expect(screen.queryByRole('dialog')).toBeNull();
});

it.each([false, true])(
  'sends nothing that is not sent yet from a window out of sight, and judges it when the window shows (row replaced: %s)',
  async (replaced) => {
    serveRowActions([
      {
        ...actionBase,
        id: 'restart',
        label: 'Restart item',
        effect: 'write',
      } satisfies ActionDescriptor,
    ]);
    const connected = Promise.withResolvers<{
      status: ConnectionStatusCode;
      connection: null;
      error: string;
      details: string;
    }>();
    vi.spyOn(resourceService, 'CheckConnection').mockReturnValue(
      Object.assign(connected.promise, { cancel: vi.fn() }) as never,
    );
    nativeActions.withHostActionConnectionReady.mockImplementation(async (plugin, route, run) => {
      await requireConnectionReady(plugin, route.connection);
      return run();
    });
    nativeActions.startResourceAction.mockReturnValue(
      Object.assign(Promise.resolve({ task: { state: 'running' } }), { cancel: vi.fn() }),
    );
    const { set } = await mount('list', {
      rows: [observedRow(ROWS[0])],
      record: (row) => row.record,
      menu: false,
      outlet: false,
    });
    await act(async () => undefined);
    openRow('alpha');
    await userEvent.setup().click(screen.getByRole('menuitem', { name: /^Restart item…?$/ }));

    const cover = async (hidden: boolean) => {
      await act(async () => {
        Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
        document.dispatchEvent(new Event('visibilitychange'));
      });
    };

    try {
      // The connection answers only after the window is out of sight, and by then the list may hold another object under the name.
      await cover(true);
      if (replaced) {
        set([observedRow(ROWS[0], 'new-incarnation', 'west', '3')]);
      }

      await act(async () => {
        connected.resolve({
          status: ConnectionStatusCode.ConnectionStatusConnected,
          connection: null,
          error: '',
          details: '',
        });
      });
      expect(nativeActions.startResourceAction).not.toHaveBeenCalled();
      await cover(false);
    } finally {
      Reflect.deleteProperty(document, 'hidden');
    }

    if (replaced) {
      expect(nativeActions.startResourceAction).not.toHaveBeenCalled();
      expect(await screen.findByRole('dialog', { name: / failed$/ })).toBeVisible();
    } else {
      await waitFor(() => {
        expect(nativeActions.startResourceAction).toHaveBeenCalledOnce();
      });
      expect(screen.queryByRole('dialog')).toBeNull();
    }
  },
);

it('judges what changed while the window was out of sight when it shows again', async () => {
  serveRowActions([
    {
      ...actionBase,
      id: 'restart',
      label: 'Restart item',
      effect: 'write',
    } satisfies ActionDescriptor,
  ]);
  const cancel = vi.fn(async () => undefined);
  nativeActions.startResourceAction.mockReturnValue(
    Object.assign(new Promise<never>(() => undefined), { cancel }),
  );
  const { set } = await mount('list', {
    rows: [observedRow(ROWS[0])],
    record: (row) => row.record,
    menu: false,
    outlet: false,
  });
  await act(async () => undefined);
  openRow('alpha');
  await userEvent.setup().click(screen.getByRole('menuitem', { name: /^Restart item…?$/ }));
  await waitFor(() => {
    expect(nativeActions.startResourceAction).toHaveBeenCalledOnce();
  });

  const cover = async (hidden: boolean) => {
    await act(async () => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
      document.dispatchEvent(new Event('visibilitychange'));
    });
  };

  try {
    await cover(true);
    set([observedRow(ROWS[0], 'new-incarnation', 'west', '3')]);
    expect(cancel).not.toHaveBeenCalled();
    await cover(false);
  } finally {
    Reflect.deleteProperty(document, 'hidden');
  }

  expect(cancel).toHaveBeenCalledOnce();
});

it.each([false, true])(
  'keeps idle readiness through the row popup and draft, but still rejects revocation (%s)',
  async (revoke) => {
    const report = {
      ...actionBase,
      id: 'report',
      label: 'Report item',
      paramsSchema: { type: 'object' },
    } satisfies ActionDescriptor;
    serveRowActions([report]);
    await mount('list', {
      rows: [observedRow(ROWS[0])],
      record: (row) => row.record,
      menu: false,
      outlet: false,
    });
    await act(async () => undefined);

    const check = vi
      .spyOn(resourceService, 'CheckConnection')
      .mockResolvedValue({
        status: ConnectionStatusCode.ConnectionStatusConnected,
        connection: null,
        error: '',
        details: '',
      });
    const start = vi.spyOn(resourceService, 'StartConnection');
    vi.useFakeTimers();
    await requireConnectionReady('owner', 'west');

    openRow('alpha');
    act(() => {
      vi.advanceTimersByTime(READINESS_LINGER_MS);
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('menuitem', { name: /^Report item…?$/ }));
    });
    // The form loads on its first opening; the fake clock drives no query retry.
    await act(async () => {
      await vi.dynamicImportSettled();
    });
    expect(screen.getByRole('dialog', { name: /^Report item/ })).toBeVisible();

    act(() => {
      vi.advanceTimersByTime(READINESS_LINGER_MS);
    });
    const draft = screen.getByRole('dialog', { name: /^Report item/ });
    if (revoke) {
      await act(async () => {
        tellStatus('NOT_FOUND');
      });
      expect(draft).not.toBeInTheDocument();
      expect(screen.getByRole('dialog', { name: / failed$/ })).toHaveTextContent(
        'This action is no longer available for the current target.',
      );
      expect(nativeActions.callHostAction).not.toHaveBeenCalled();
    } else {
      await act(async () => {
        fireEvent.click(within(draft).getByRole('button', { name: 'Report item' }));
      });
      const result = screen.getByRole('dialog', { name: /^(Report|Inspect|Check|Share)[^:]*$/ });
      fireEvent.click(within(result).getByRole('button', { name: 'Done' }));
      expect(nativeActions.callHostAction).toHaveBeenCalledOnce();
    }

    act(() => {
      vi.advanceTimersByTime(READINESS_LINGER_MS);
    });
    expect(getConnectionReadinessGeneration('owner', 'west')).toBeUndefined();
    expect(check).toHaveBeenCalledOnce();
    expect(start).not.toHaveBeenCalled();
  },
);

it.each(['revised in place', 'redrawn with a new row'] as const)(
  'keeps an open row action form and its typed text through many versions of the object, %s',
  async (change) => {
    const descriptor = {
      ...actionBase,
      id: 'report',
      label: 'Report item',
      paramsSchema: { type: 'object', properties: { note: { type: 'string' } } },
    } satisfies ActionDescriptor;
    serveRowActions([descriptor]);
    const original = observedRow(ROWS[0]);
    let current = original.record;
    const { set } = await mount('list', {
      rows: [original],
      record: (row) => (row === original ? current : row.record),
      menu: false,
      outlet: false,
    });
    await act(async () => undefined);
    openRow('alpha');
    const user = userEvent.setup();
    await user.click(screen.getByRole('menuitem', { name: /^Report item…?$/ }));
    const form = screen.getByRole('dialog', { name: /^Report item/ });
    await user.type(within(form).getByRole('textbox', { name: 'Note' }), 'kept');
    for (let version = 2; version < 6; version++) {
      const next = observedRow(ROWS[0], 'observed-a', 'west', String(version));
      if (change === 'revised in place') {
        current = next.record;
        set([original]);
      } else {
        set([next]);
      }
    }

    expect(within(form).getByRole('textbox', { name: 'Note' })).toHaveValue('kept');
    await user.click(within(form).getByRole('button', { name: 'Report item' }));
    await screen.findByRole('dialog', { name: /^(Report|Inspect|Check|Share)[^:]*$/ });
    expect(nativeActions.callHostAction).toHaveBeenCalledOnce();
    expect(nativeActions.callHostAction.mock.calls[0]?.[0]).toMatchObject({
      request: {
        action: 'report',
        reference: { incarnation: 'observed-a' },
        input: { value: { note: { value: 'kept' } } },
      },
    });
  },
);

it.each([
  [
    'replaced',
    'This resource was replaced by another one with the same name. Close this form and open the action on the new one.',
  ],
  ['removed', 'This resource is no longer here. It was deleted, or it left this view.'],
  [
    'recreated under another row key',
    'This resource was replaced by another one with the same name. Close this form and open the action on the new one.',
  ],
] as const)(
  'keeps the typed text readable and the command off when the object of a row action form is %s',
  async (change, message) => {
    const descriptor = {
      ...actionBase,
      id: 'report',
      label: 'Report item',
      paramsSchema: { type: 'object', properties: { note: { type: 'string' } } },
    } satisfies ActionDescriptor;
    serveRowActions([descriptor]);
    const { set } = await mount('list', {
      rows: [observedRow(ROWS[0]), observedRow(ROWS[1])],
      record: (row) => row.record,
      menu: false,
      outlet: false,
    });
    await act(async () => undefined);
    openRow('alpha');
    const user = userEvent.setup();
    await user.click(screen.getByRole('menuitem', { name: /^Report item…?$/ }));
    const form = screen.getByRole('dialog', { name: /^Report item/ });
    await user.type(within(form).getByRole('textbox', { name: 'Note' }), 'kept');
    const again = observedRow(ROWS[0], 'new-incarnation');
    const rekeyed = {
      ...again,
      key: 'alpha-again',
      record: { ...again.record!, key: 'alpha-again' },
    };
    set(
      change === 'replaced'
        ? [again, observedRow(ROWS[1])]
        : change === 'removed'
          ? [observedRow(ROWS[1])]
          : [rekeyed, observedRow(ROWS[1])],
    );
    expect(await within(form).findByRole('alert')).toHaveTextContent(message);
    expect(within(form).getByRole('textbox', { name: 'Note' })).toHaveValue('kept');
    await user.click(within(form).getByRole('button', { name: 'Report item' }));
    expect(nativeActions.callHostAction).not.toHaveBeenCalled();
  },
);

it('opens a row action form again with what was typed once its connection is there again', async () => {
  const descriptor = {
    ...actionBase,
    id: 'report',
    label: 'Report item',
    paramsSchema: { type: 'object', properties: { note: { type: 'string' } } },
  } satisfies ActionDescriptor;
  serveRowActions([descriptor]);
  const original = observedRow(ROWS[0]);
  const { set, hold } = await mount('list', {
    rows: [original],
    record: (row) => row.record,
    menu: false,
    outlet: false,
  });
  await act(async () => undefined);
  vi.spyOn(resourceService, 'CheckConnection').mockResolvedValue({
    status: ConnectionStatusCode.ConnectionStatusConnected,
    connection: null,
    error: '',
    details: '',
  });
  await act(async () => {
    await requireConnectionReady('owner', 'west');
  });
  openRow('alpha');
  const user = userEvent.setup();
  await user.click(screen.getByRole('menuitem', { name: /^Report item…?$/ }));
  const form = await screen.findByRole('dialog', { name: /^Report item/ });
  await user.type(within(form).getByRole('textbox', { name: 'Note' }), 'kept');

  // Another window disconnects the connection and connects it again: what the form was opened in is over.
  await hold(true);
  await act(async () => {
    tellStatus('DISCONNECTED');
    tellStatus('CONNECTED');
  });
  await hold(false);
  // The list reads the object again after it: the same object with the same incarnation, under the authority of the new connection and another row key.
  connectAnew();
  const reread = observedRow(ROWS[0]);
  set([]);
  set([{ ...reread, key: 'alpha-reread', record: { ...reread.record!, key: 'alpha-reread' } }]);

  expect(within(form).getByRole('alert')).toHaveTextContent(
    'The connection changed. Open the action again.',
  );
  await user.click(within(form).getByRole('button', { name: 'Open again' }));
  await waitFor(() => {
    expect(screen.queryByRole('button', { name: 'Open again' })).toBeNull();
    expect(screen.getByRole('dialog', { name: /^Report item/ })).toBeVisible();
  });
  const again = screen.getByRole('dialog', { name: /^Report item/ });
  expect(within(again).getByRole('textbox', { name: 'Note' })).toHaveValue('kept');
  await user.click(within(again).getByRole('button', { name: 'Report item' }));
  expect(nativeActions.callHostAction).toHaveBeenCalledOnce();
});

/** A form of an object, opened from its row or from its own page, whose connection another window then disconnected and connected again. */
async function lapsedForm(kind: 'list' | 'item', options: Options = {}) {
  const descriptor = {
    ...actionBase,
    id: 'report',
    label: 'Report item',
    paramsSchema: { type: 'object', properties: { note: { type: 'string' } } },
  } satisfies ActionDescriptor;
  serveRowActions([descriptor]);
  const mounted = await mount(kind, {
    ...options,
    ...(kind === 'list'
      ? {
          rows: [observedRow(ROWS[0])],
          record: (row: Row) => row.record,
          menu: false,
          outlet: false,
        }
      : {}),
  });
  await act(async () => undefined);
  vi.spyOn(resourceService, 'CheckConnection').mockResolvedValue({
    status: ConnectionStatusCode.ConnectionStatusConnected,
    connection: null,
    error: '',
    details: '',
  });
  await act(async () => {
    await requireConnectionReady('owner', 'west');
  });
  const user = userEvent.setup();
  if (kind === 'list') {
    openRow('alpha');
  } else {
    await user.click(await screen.findByRole('button', { name: 'More actions for alpha' }));
  }

  await user.click(await screen.findByRole('menuitem', { name: /^Report item…?$/ }));
  const form = await screen.findByRole('dialog', { name: /^Report item/ });
  await user.type(within(form).getByRole('textbox', { name: 'Note' }), 'kept');
  await mounted.hold(true);
  await act(async () => {
    tellStatus('DISCONNECTED');
    tellStatus('CONNECTED');
  });
  await mounted.hold(false);
  connectAnew();
  if (kind === 'list') {
    mounted.set([observedRow(ROWS[0])]);
  } else {
    change();
  }

  await waitFor(() => {
    expect(within(form).getByRole('button', { name: 'Open again' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });
  return { ...mounted, form };
}

it.each(['list', 'item'] as const)(
  'still offers to open a lapsed form of a %s page once the person has been on another tab and come back',
  async (kind) => {
    const { tabs, form } = await lapsedForm(kind, { two: true });

    act(() => {
      tabs().activate('U');
    });
    act(() => {
      tabs().activate('T');
    });

    await waitFor(() => {
      expect(within(form).getByRole('button', { name: 'Open again' })).not.toHaveAttribute(
        'aria-disabled',
        'true',
      );
    });
  },
);

it.each(['list', 'item'] as const)(
  'says that the object of a lapsed form of a %s page is gone, where the page can tell',
  async (kind) => {
    const { set, form } = await lapsedForm(kind);

    // Somebody deletes the object meanwhile.
    if (kind === 'list') {
      set([]);
    } else {
      change({ gone: true });
    }

    await waitFor(() => {
      expect(within(form).getByRole('alert')).toHaveTextContent(
        'This resource is no longer here. It was deleted, or it left this view.',
      );
    });
    expect(within(form).queryByRole('button', { name: 'Open again' })).toBeNull();
    expect(within(form).getByRole('textbox', { name: 'Note' })).toHaveValue('kept');
  },
);

// Another cluster may hold objects under the same names and identities, as a copy of one does: what was typed was for the system the form was opened on.
it.each([
  ['list', false],
  ['item', false],
  ['list', true],
  ['item', true],
] as const)(
  'ends a lapsed form of a %s page whose connection came to reach another system (waiting for a person: %s)',
  async (kind, waiting) => {
    const { moveConnection } = await lapsedForm(kind);

    await moveConnection(waiting);

    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: /^Report item/ })).toBeNull();
    });
    expect(screen.queryByRole('button', { name: 'Open again' })).toBeNull();
    expect(screen.queryByRole('dialog', { name: / failed$/ })).toBeNull();
    expect(nativeActions.callHostAction).not.toHaveBeenCalled();
  },
);

// A plugin whose process ends is loaded anew: its pages are new ones, and the form has to find the object on the one that is on screen then.
it.each(['list', 'item'] as const)(
  'opens a form of a %s page again with what was typed after its plugin was started again',
  async (kind) => {
    const descriptor = {
      ...actionBase,
      id: 'report',
      label: 'Report item',
      paramsSchema: { type: 'object', properties: { note: { type: 'string' } } },
    } satisfies ActionDescriptor;
    serveRowActions([descriptor]);
    const { restart, set } = await mount(
      kind,
      kind === 'list'
        ? { rows: [observedRow(ROWS[0])], record: (row) => row.record, menu: false, outlet: false }
        : {},
    );
    await act(async () => undefined);
    vi.spyOn(resourceService, 'CheckConnection').mockResolvedValue({
      status: ConnectionStatusCode.ConnectionStatusConnected,
      connection: null,
      error: '',
      details: '',
    });
    await act(async () => {
      await requireConnectionReady('owner', 'west');
    });
    const user = userEvent.setup();
    if (kind === 'list') {
      openRow('alpha');
    } else {
      await user.click(await screen.findByRole('button', { name: 'More actions for alpha' }));
    }

    await user.click(await screen.findByRole('menuitem', { name: /^Report item…?$/ }));
    const form = await screen.findByRole('dialog', { name: /^Report item/ });
    await user.type(within(form).getByRole('textbox', { name: 'Note' }), 'kept');

    // The process connects anew, and what its pages read names the object under the new connection's authority.
    connectAnew();
    if (kind === 'list') {
      set([observedRow(ROWS[0])]);
    } else {
      change();
    }

    await restart();
    expect(screen.queryByRole('dialog', { name: / failed$/ })).toBeNull();
    expect(within(form).getByRole('textbox', { name: 'Note' })).toHaveValue('kept');

    await waitFor(() => {
      expect(within(form).getByRole('button', { name: 'Open again' })).not.toHaveAttribute(
        'aria-disabled',
        'true',
      );
    });
    await user.click(within(form).getByRole('button', { name: 'Open again' }));
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Open again' })).toBeNull();
      expect(screen.getByRole('dialog', { name: /^Report item/ })).toBeVisible();
    });
    const again = screen.getByRole('dialog', { name: /^Report item/ });
    expect(within(again).getByRole('textbox', { name: 'Note' })).toHaveValue('kept');
    await user.click(within(again).getByRole('button', { name: 'Report item' }));
    expect(nativeActions.callHostAction).toHaveBeenCalledOnce();
  },
);

// The object's own page is not run while its connection is held, and its form has to outlast that.
it('keeps a detail page’s form through a disconnect, and opens it again with what was typed once the connection is back', async () => {
  const descriptor = {
    ...actionBase,
    id: 'report',
    label: 'Report item',
    paramsSchema: { type: 'object', properties: { note: { type: 'string' } } },
  } satisfies ActionDescriptor;
  serveRowActions([descriptor]);
  const { hold } = await mount('item');
  await act(async () => undefined);
  vi.spyOn(resourceService, 'CheckConnection').mockResolvedValue({
    status: ConnectionStatusCode.ConnectionStatusConnected,
    connection: null,
    error: '',
    details: '',
  });
  await act(async () => {
    await requireConnectionReady('owner', 'west');
  });
  const user = userEvent.setup();
  await user.click(await screen.findByRole('button', { name: 'More actions for alpha' }));
  await user.click(await screen.findByRole('menuitem', { name: /^Report item…?$/ }));
  const form = await screen.findByRole('dialog', { name: /^Report item/ });
  await user.type(within(form).getByRole('textbox', { name: 'Note' }), 'kept');

  await hold(true);
  // The page is not run while the connection is held.
  expect(screen.queryByRole('button', { name: 'More actions for alpha' })).toBeNull();
  await act(async () => {
    tellStatus('DISCONNECTED');
    tellStatus('CONNECTED');
  });
  expect(screen.queryByRole('dialog', { name: / failed$/ })).toBeNull();
  expect(within(form).getByRole('textbox', { name: 'Note' })).toHaveValue('kept');

  await hold(false);
  // The page reads the object again, under the authority of the new connection.
  connectAnew();
  change();
  await waitFor(() => {
    expect(within(form).getByRole('button', { name: 'Open again' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });
  await user.click(within(form).getByRole('button', { name: 'Open again' }));
  await waitFor(() => {
    expect(screen.queryByRole('button', { name: 'Open again' })).toBeNull();
    expect(screen.getByRole('dialog', { name: /^Report item/ })).toBeVisible();
  });
  const again = screen.getByRole('dialog', { name: /^Report item/ });
  expect(within(again).getByRole('textbox', { name: 'Note' })).toHaveValue('kept');
  await user.click(within(again).getByRole('button', { name: 'Report item' }));
  expect(nativeActions.callHostAction).toHaveBeenCalledOnce();
});

it('closes an opened action form on a retired visit', async () => {
  const descriptor = {
    ...actionBase,
    id: 'report',
    label: 'Report item',
    paramsSchema: { type: 'object' },
  } satisfies ActionDescriptor;
  serveRowActions([descriptor]);
  const { tabs } = await mount('list', {
    rows: [observedRow(ROWS[0])],
    record: (row) => row.record,
    menu: false,
    outlet: false,
    two: true,
  });
  await act(async () => undefined);
  openRow('alpha');
  await userEvent.setup().click(screen.getByRole('menuitem', { name: /^Report item…?$/ }));
  act(() => {
    tabs().activate('U');
    tabs().activate('T');
  });
  expect(await screen.findByRole('dialog', { name: / failed$/ })).toHaveTextContent(
    'This action is no longer available for the current target.',
  );
  expect(nativeActions.callHostAction).not.toHaveBeenCalled();
});

it('MNR-T6: opens one row popup and resolves no action targets on list render or scroll', async () => {
  serveRowActions(rowActions);
  const rows = Array.from({ length: 5_000 }, (_, index) =>
    observedRow(ROWS[index] ?? { key: `row-${index}`, name: `Item ${index}`, tag: 'on' }),
  );
  const readRow = vi.fn((row: Row) => row.record);
  await mount('list', { rows, record: readRow, menu: false, outlet: false });
  await act(async () => undefined);
  const renders = counts.usePage;
  const calls = wailsCallCounts();
  const list = screen.getByRole('region', { name: 'Items' });
  const ids = new Set<string | null>();
  for (const top of [0, 12_000, 60_000, 5_000 * 24 - VIEWPORT.height]) {
    list.scrollTop = top;
    fireEvent.scroll(list);
    const mounted = list.querySelectorAll('tbody tr[data-ov-menu]');
    expect(mounted.length).toBeGreaterThan(0);
    for (const row of mounted) {
      ids.add(row.getAttribute('data-ov-menu'));
    }

    expect(screen.queryByRole('menu')).toBeNull();
    expect(document.querySelectorAll('[role="tooltip"]').length).toBeLessThanOrEqual(10);
  }

  expect([...ids]).toEqual([expect.any(String)]);
  expect(readRow).not.toHaveBeenCalled();
  expect(counts.usePage).toBe(renders);

  openRow(rows[rows.length - 1].name);
  expect(screen.getAllByRole('menu')).toHaveLength(1);
  expect(screen.getByRole('menuitem', { name: 'Inspect item' })).toBeVisible();
  expect(readRow.mock.calls.map(([row]) => row.key)).toEqual([rows[rows.length - 1].key]);
  expect(wailsCallCounts()).toEqual(calls);
  expect(counts.usePage).toBe(renders);
});

it.each(['row', 'header'] as const)(
  'opens warm %s menus again and again without Wails calls or list renders',
  async (surface) => {
    serveRowActions(rowActions);
    const baseline = baselineCounts();
    const readRow = vi.fn((row: Row) => row.record);
    const { connectionReads } = await mount('list', {
      rows: ROWS.map((row) => observedRow(row)),
      record: readRow,
      baseline,
    });
    await act(async () => undefined);

    const header = more('Items');
    fireEvent.click(header);
    expect(drawn()).toEqual(HEADER_MENU_LABELS);
    dismissMenu();
    expectWarmRowCatalog();

    const rows = [rowOf('alpha'), rowOf('beta')];
    const labels = [ROW_MENU_LABELS.on, ROW_MENU_LABELS.off];
    const beforeCalls = wailsCallCounts();
    const beforeRenders = listRenders(baseline);
    const beforeConnections = connectionReads();
    // Each row twice: what an opening that is not the first of its row costs.
    const openings = 2 * rows.length;
    for (let index = 0; index < openings; index += 1) {
      const row = index % rows.length;
      if (surface === 'row') {
        fireEvent.contextMenu(rows[row], { button: 2, clientX: 40, clientY: 60 });
      } else {
        fireEvent.click(header);
      }

      expect(drawn()).toEqual(surface === 'row' ? labels[row] : HEADER_MENU_LABELS);
      dismissMenu();
      expect(screen.queryByRole('menu')).toBeNull();
    }

    await act(async () => undefined);
    expect(wailsCallCounts(), 'Warm menus must not make Wails calls').toEqual(beforeCalls);
    expect(readAsset).not.toHaveBeenCalled();
    expect(nativeActions.callHostAction).not.toHaveBeenCalled();
    expect(nativeActions.startResourceAction).not.toHaveBeenCalled();
    expect(nativeActions.confirmExtensionCommand).not.toHaveBeenCalled();
    expect(nativeActions.withHostActionConnectionReady).not.toHaveBeenCalled();
    expect(connectionReads()).toBe(beforeConnections);
    // A row whose menu opens is the chosen one: it is drawn, and the one that was.
    const drawnRows = surface === 'row' ? 2 * openings - 1 : 0;
    expect(listRenders(baseline)).toEqual({
      ...beforeRenders,
      listCellRenders: beforeRenders.listCellRenders + drawnRows,
    });
    expect(rowOf('alpha')).toBe(rows[0]);
    expect(rowOf('beta')).toBe(rows[1]);
    const rowOpenings = surface === 'row' ? openings : 0;
    expect(baseline.rowMenuCalls).toBe(rowOpenings);
    expect(rowOutlet).toHaveBeenCalledTimes(rowOpenings);
    expect(rowLabel).toHaveBeenCalledTimes(rowOpenings);
    // Once for the menu, and once for the row that is then the chosen one.
    expect(readRow).toHaveBeenCalledTimes(2 * rowOpenings);
  },
);

const PROGRESS_UPDATES = 100;

function performanceRows(observe?: (row: Row) => Row): Row[] {
  return Array.from({ length: 1_000 }, (_, index) => {
    const row = ROWS[index] ?? {
      key: `row-${index}`,
      name: `Item ${index}`,
      tag: index % 2 === 0 ? 'on' : 'off',
    };
    return observe?.(row) ?? row;
  });
}

function progressFixture() {
  const activity = createActivityFeed({
    cancel: async () => undefined,
    markRead: async () => undefined,
    clear: async () => undefined,
    restore: async () => undefined,
  });
  return {
    feed: activity.feed,
    report(current: number) {
      const record = task('restart', {
        title: 'Restart',
        source: { pluginID: 'owner', connectionID: 'west' },
        progress: units(String(current), String(PROGRESS_UPDATES), 'items'),
      });
      act(() => {
        activity.push([record]);
      });
    },
  };
}

async function showOperations(report: (current: number) => void) {
  report(0);
  const user = userEvent.setup();
  await user.click(panelSwitch());
  await user.click(screen.getByRole('tab', { name: 'Activity' }));
  const progress = await screen.findByRole('progressbar', { name: 'Restart' });
  expect(progress).toHaveAttribute('aria-valuetext', '0 of 100 items');
  return progress;
}

it('shows all 100 activity progress messages without rendering list cells or data', async () => {
  serveRowActions(rowActions);
  const rows = performanceRows();
  rows[0] = observedRow(rows[0]);
  const readRow = vi.fn((row: Row) => row.record);
  const baseline = baselineCounts();
  const { feed, report } = progressFixture();
  const { connectionReads } = await mount('list', {
    rows,
    record: readRow,
    baseline,
    activity: feed,
  });
  await act(async () => undefined);
  expectWarmRowCatalog();

  openRow('alpha');
  expect(screen.getByRole('menuitem', { name: 'Inspect item' })).toBeVisible();
  dismissMenu();
  const progress = await showOperations(report);
  const row = rowOf('alpha');

  const rendered = listRenders(baseline);
  expect(rendered.listCellRenders).toBeGreaterThan(0);
  expect(rendered.listDataRenders).toBeGreaterThan(0);
  const rowReads = readRow.mock.calls.length;
  expect(rowReads).toBeGreaterThan(0);
  const beforeCalls = wailsCallCounts();
  const beforeConnections = connectionReads();
  const beforeMenus = baseline.rowMenuCalls;
  for (let current = 1; current <= PROGRESS_UPDATES; current += 1) {
    report(current);
    expect(progress).toHaveAttribute('aria-valuetext', `${String(current)} of 100 items`);
  }

  await act(async () => undefined);
  expect(progress).toBeVisible();
  expect(rowOf('alpha')).toBe(row);
  expect(listRenders(baseline), 'Activity progress must not render list cells or data').toEqual(
    rendered,
  );
  expect(wailsCallCounts()).toEqual(beforeCalls);
  expect(connectionReads()).toBe(beforeConnections);
  expect(baseline.rowMenuCalls).toBe(beforeMenus);
  expect(readRow).toHaveBeenCalledTimes(rowReads);
});

function p95(samplesMs: readonly number[]): number {
  const ranked = samplesMs.slice().sort((a, b) => a - b);
  return ranked[Math.ceil(ranked.length * 0.95) - 1];
}

// Gate the host store lookup and projection, not the kit's portal or jsdom rendering.
it.runIf(process.env.OMNIVIEW_ACTION_BASELINE === '1')(
  'action baseline: warm row and header projection from a retained catalog',
  async () => {
    const descriptors = Array.from({ length: 30 }, (_, index): ActionDescriptor => ({
      id: `inspect-${index}`,
      label: `Inspect ${index}`,
      description: '',
      icon: '',
      scope: 'instance',
      streaming: false,
      effect: index >= 28 ? 'destructive' : 'read',
      group: index % 2 === 0 ? 'inspect' : 'maintenance',
      order: 30 - index,
      ...(index >= 28 ? { confirmation: { title: 'Remove item?', label: 'Remove' } } : {}),
    }));
    const headerDescriptors = descriptors.map((descriptor) => ({
      ...descriptor,
      id: `type-${descriptor.id}`,
      scope: 'type' as const,
    }));
    serveRowActions([...descriptors, ...headerDescriptors]);
    const pluginID = 'owner';
    const route = { connection: 'west' };
    const { provider, authority, type } = itemType;
    const headerTarget: ActionTargetV1 = { pluginID, route, typeTarget: itemType };
    const targets = Array.from({ length: 5_000 }, (_, index): ActionTargetV1 => ({
      pluginID,
      route,
      reference: {
        address: { provider, authority, type, scope: [], id: `item-${index}` },
        incarnation: `birth-${index}`,
      },
    }));
    const load = vi.fn(GetActions);
    const store = createActionStore(load);

    const discovery = Promise.withResolvers<number>();
    const unwatch = store.subscribe(() => {
      discovery.resolve(performance.now() - discoveryStart);
    });
    const discoveryStart = performance.now();
    const stop = store.retain(headerTarget);
    try {
      const elapsedMs = await discovery.promise;
      expectWarmRowCatalog();
      console.log(
        `ACTION_BASELINE ${JSON.stringify({
          scenario: 'menu-catalog-first-discovery',
          elapsedMs,
          actions: descriptors.length + headerDescriptors.length,
          transport: 'Wails fixture reply',
          catalogLoads: load.mock.calls.length,
        })}`,
      );

      const select = () => undefined;
      const rowMenu = (target: ActionTargetV1) => {
        const sections = projectRowMenu(store.items(target), select);
        return sections === undefined ? [] : joinRowMenu([], sections);
      };

      const own = { menu: [{ id: 'export', label: 'Export items', onSelect: select }] };
      const headerMenu = () => projectHeader(own, store.items(headerTarget), 'type', select)?.menu;

      const warmup = 20;
      for (let index = 0; index < warmup; index += 1) {
        rowMenu(targets[index]);
        headerMenu();
      }

      const rowSamplesMs = Array.from({ length: 100 }, (_, index) => {
        const start = performance.now();
        const menu = rowMenu(targets[targets.length - 1 - index]);
        const elapsed = performance.now() - start;
        expect(menu.filter((item) => item.kind === 'action')).toHaveLength(descriptors.length);
        return elapsed;
      });
      const headerSamplesMs = Array.from({ length: 100 }, () => {
        const start = performance.now();
        const menu = headerMenu();
        const elapsed = performance.now() - start;
        expect(menu).toHaveLength(headerDescriptors.length + own.menu.length);
        return elapsed;
      });

      const budgetMs = 16;
      for (const projection of [
        {
          scenario: 'warm-row-menu-projection',
          rows: targets.length,
          actions: descriptors.length,
          samplesMs: rowSamplesMs,
        },
        {
          scenario: 'warm-header-menu-projection',
          actions: headerDescriptors.length,
          samplesMs: headerSamplesMs,
        },
      ]) {
        const p95Ms = p95(projection.samplesMs);
        console.log(
          `ACTION_BASELINE ${JSON.stringify({
            ...projection,
            warmup,
            p95Ms,
            budgetMs,
            catalogLoads: load.mock.calls.length,
          })}`,
        );
        expect(p95Ms, projection.scenario).toBeLessThan(budgetMs);
      }

      expect(load).toHaveBeenCalledOnce();
    } finally {
      unwatch();
      stop();
      store.dispose();
    }
  },
  30_000,
);

// DOM-inclusive observations, not a latency gate. jsdom measures JS and React work, not layout, paint, or a native round trip.
it.runIf(process.env.OMNIVIEW_ACTION_BASELINE === '1')(
  'action baseline: lazy row menus, scroll and activity progress',
  async () => {
    serveRowActions(rowActions);
    const rows = performanceRows(observedRow);
    const readRow = vi.fn((row: Row) => row.record);
    const baseline = baselineCounts();
    const { feed, report } = progressFixture();
    const { connectionReads } = await mount('list', {
      rows,
      record: readRow,
      activity: feed,
      baseline,
    });
    await act(async () => undefined);
    expectWarmRowCatalog();
    const list = screen.getByRole('region', { name: 'Items' });
    const rowIndex = (row: HTMLTableRowElement) => Number(row.getAttribute('aria-rowindex')) - 2;
    const popups = () => document.querySelectorAll('[role="menu"]');
    const readCounts = (): Record<string, number> => ({
      ...baseline,
      listDataRenders: counts.usePage,
      rowOutletCalls: rowOutlet.mock.calls.length,
      rowLabelCalls: rowLabel.mock.calls.length,
      recordReads: readRow.mock.calls.length,
      connectionStateReads: connectionReads(),
      ...wailsCallCounts(),
      extensionAssetReads: readAsset.mock.calls.length,
      fetchCalls: network.mock.calls.length,
    });
    const delta = (before: Record<string, number>) =>
      Object.fromEntries(
        Object.entries(readCounts()).map(([key, value]) => [key, value - before[key]]),
      );

    const ownerIds = new Set<string | null>();
    const visited = new Set<number>();
    const takeWindow = () => {
      const mounted = Array.from(
        list.querySelectorAll<HTMLTableRowElement>('tbody tr[aria-rowindex]'),
      );
      for (const row of mounted) {
        ownerIds.add(row.getAttribute('data-ov-menu'));
        visited.add(rowIndex(row));
      }

      return mounted;
    };

    let mounted = takeWindow();
    const initial = { counts: readCounts(), mountedRows: mounted.length };
    expect(initial.mountedRows).toBeLessThan(rows.length);
    expect(popups()).toHaveLength(0);

    // One viewport per event, down to the last one-line row. No menu is opened during this phase.
    const rowHeight = 24;
    const scrollSamples: Array<{ topPx: number; ms: number; mountedRows: number }> = [];
    for (
      let topPx = VIEWPORT.height;
      topPx <= rows.length * rowHeight - VIEWPORT.height;
      topPx += VIEWPORT.height
    ) {
      list.scrollTop = topPx;
      const start = performance.now();
      fireEvent.scroll(list);
      const ms = performance.now() - start;
      mounted = takeWindow();
      scrollSamples.push({ topPx, ms, mountedRows: mounted.length });
    }

    expect(visited.size).toBe(rows.length);
    expect([...ownerIds]).toEqual([expect.any(String)]);
    expect(popups()).toHaveLength(0);
    expect(baseline.rowMenuCalls).toBe(0);
    expect(rowOutlet).not.toHaveBeenCalled();
    expect(readRow).not.toHaveBeenCalled();
    const scrollCounts = delta(initial.counts);

    // Use the bottom viewport, where the row lookup traverses almost the entire list. Time openings only.
    const targets = mounted.filter(
      (row) => rowIndex(row) >= rows.length - VIEWPORT.height / rowHeight,
    );
    expect(screen.getByRole('button', { name: rows[rows.length - 1].name })).toBeVisible();
    const header = more('Items');
    const timeOpenings = (surface: 'row' | 'header') => {
      const before = readCounts();
      const [firstOpen, ...laterOpens] = Array.from({ length: 100 }, (_, index) => {
        const target = surface === 'row' ? targets[index % targets.length] : undefined;
        const position = target === undefined ? undefined : rowIndex(target);
        const start = performance.now();
        if (target === undefined) {
          fireEvent.click(header);
        } else {
          fireEvent.contextMenu(target, { button: 2, clientX: 40, clientY: 60 });
        }

        const ms = performance.now() - start;
        const menus = popups();
        expect(menus).toHaveLength(1);
        expect(menus[0].parentElement).toHaveAttribute('data-ov-menu-portal');
        const labels = Array.from(menus[0].querySelectorAll('[role="menuitem"]'), (item) =>
          item.getAttribute('aria-label'),
        );
        // These rows have a name to copy, so their menu has the host's Copy after the kind's own entry.
        const [own, ...offered] =
          position === undefined
            ? HEADER_MENU_LABELS
            : ROW_MENU_LABELS[rows[position].tag === 'on' ? 'on' : 'off'];
        expect(labels).toEqual(
          position === undefined ? [own, ...offered] : [own, 'Copy', ...offered],
        );
        dismissMenu();
        expect(popups()).toHaveLength(0);
        return { rowIndex: position, ms, popups: menus.length };
      });
      return {
        countsIncludingDismissals: delta(before),
        firstOpen,
        laterOpens,
        warmP95Ms: p95(laterOpens.map((sample) => sample.ms)),
      };
    };

    const menus = timeOpenings('row');
    const headerMenus = timeOpenings('header');
    const progress = await showOperations(report);
    const beforeProgress = readCounts();
    const progressStart = performance.now();
    for (let current = 1; current <= PROGRESS_UPDATES; current += 1) {
      report(current);
    }

    const progressElapsedMs = performance.now() - progressStart;
    expect(progress).toBeVisible();
    expect(progress).toHaveAttribute('aria-valuetext', '100 of 100 items');
    expect(screen.getByRole('button', { name: rows[rows.length - 1].name })).toBeVisible();
    console.log(
      `ACTION_BASELINE ${JSON.stringify({
        scenario: 'jsdom-host-page-menus',
        fixture: {
          rows: rows.length,
          viewportPx: VIEWPORT,
          rowHeightPx: rowHeight,
          columns: 1,
          actions: rowActions.length,
        },
        initial,
        scroll: {
          counts: scrollCounts,
          samples: scrollSamples,
          visitedRows: visited.size,
          triggerOwners: ownerIds.size,
        },
        menus,
        headerMenus,
        progress: {
          source: 'window activity feed',
          tasks: 1,
          updates: PROGRESS_UPDATES,
          elapsedMs: progressElapsedMs,
          counts: delta(beforeProgress),
        },
      })}`,
    );
  },
  30_000,
);

it('leaves out an item that opens a tab where the page has no strip to open it in', async () => {
  await mount('list');
  openRow('alpha');
  expect(screen.queryByRole('menuitem', { name: 'Show inspection' })).toBeNull();
});

// A row whose list says where its page is (`rowDetail`, the value its link to that page is given) is also offered the items that open a TAB of that page: the choice opens the page in the tab the menu was opened in, and selects the tab once the page is ready and settled.
const choose = async (label: string) =>
  userEvent.setup().click(screen.getByRole('menuitem', { name: label }));
const step = (name: 'Back' | 'Forward') =>
  within(screen.getByRole('group', { name: 'Navigation' })).getByRole('button', { name });
/** Where the window's one tab has been and where it stands in that. */
const history = (store: TabsStore) => {
  const { entries, index } = store.getSnapshot().tabs.T.history;
  return { entries, index };
};

/**
 * Opens a menu again until it draws what is expected. RTL's `waitFor` also runs its callback on every change of the document, and opening a menu is one: where the expectation does not hold it never gives the clock a turn and the run hangs instead of failing, so these polls use `vi.waitFor`, which polls on a timer alone.
 */
const reopened = async (show: () => void, expectation: () => void) =>
  vi.waitFor(() => {
    show();
    expectation();
  });
/** The wording of the notice that tells the person a chosen view is not there. */
const UNAVAILABLE = (object: string) => [
  ['peer', 'Show inspection', `That view is not available for ${object}.`, 'info'],
];

it('offers a row whose list says where its page is the items that open a tab of that page, and asks the list for the page only when a menu opens', async () => {
  await mount('list', { detail: 'page' });
  expect(rowDetail).not.toHaveBeenCalled();
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item', 'Show inspection']);
  expect(rowDetail.mock.calls.map(([row]) => row.key)).toEqual(['a']);
  await userEvent.setup().keyboard('{Escape}');
  openRow('beta');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Show inspection']);
});

it("opens the page of the row in the tab the menu was opened in, with the contributor's tab selected, and Back returns to the list", async () => {
  const { tabs, notices } = await mount('list', { detail: 'page' });
  openRow('alpha');
  await choose('Show inspection');
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: true })).toBeVisible();
  expect(await screen.findByText('Inspected')).toBeVisible();
  expect(screen.getByRole('heading', { name: 'alpha' })).toBeVisible();
  expect(tabs().getSnapshot()).toMatchObject({ active: 'T', order: ['T'] });
  expect(history(tabs())).toEqual({ entries: [listRoute, itemRoute('alpha')], index: 1 });
  expect(told(notices())).toEqual([]);
  fireEvent.click(step('Back'));
  expect(await screen.findByRole('button', { name: 'alpha' })).toBeVisible();
  expect(history(tabs()).index).toBe(0);
});

it('selects the tab on a page that names its objects by a key of its own when the list states that key, and tells nobody of it', async () => {
  const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  const { notices } = await mount('list', { detail: 'uid' });
  openRow('alpha');
  await choose('Show inspection');
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: true })).toBeVisible();
  expect(told(notices())).toEqual([]);
  expect(warn).not.toHaveBeenCalled();
});

it('opens the page with no tab selected when its key is not the one the list stated: the person is told that the view is not available, and the console names both keys once for the page', async () => {
  const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  const { notices } = await mount('list', { detail: 'replaced' });
  openRow('alpha');
  await choose('Show inspection');
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: false })).toBeVisible();
  expect(screen.getByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
  expect(readAsset).not.toHaveBeenCalled();
  expect(told(notices())).toEqual(UNAVAILABLE('alpha'));
  expect(warn).toHaveBeenCalledOnce();
  expect(String(warn.mock.calls[0]?.[0])).toEqual(expect.stringContaining('owner/item'));
  expect(String(warn.mock.calls[0]?.[0])).toEqual(expect.stringContaining('"a"'));
  expect(String(warn.mock.calls[0]?.[0])).toEqual(expect.stringContaining('"a-again"'));
  // Another object of the same page: the person is told again, and the console is not.
  fireEvent.click(step('Back'));
  openRow('beta');
  await choose('Show inspection');
  await waitFor(() => {
    expect(told(notices())).toHaveLength(2);
  });
  expect(warn).toHaveBeenCalledOnce();
});

it('waits for a page that is ready and being refreshed to settle before it selects the tab, and says nothing meanwhile', async () => {
  const { ready, notices } = await mount('list', { detail: 'refreshing' });
  openRow('alpha');
  await choose('Show inspection');
  expect(await screen.findByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
  expect(screen.queryByRole('tab', { name: 'Inspection' })).toBeNull();
  expect(told(notices())).toEqual([]);
  ready();
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: true })).toBeVisible();
  expect(told(notices())).toEqual([]);
});

it('opens a page that does not place the tab with no tab selected and tells the person, once, that the view is not available', async () => {
  const { notices } = await mount('list', { detail: 'nothing' });
  openRow('alpha');
  await choose('Show inspection');
  expect(await screen.findByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
  await waitFor(() => {
    expect(told(notices())).toEqual(UNAVAILABLE('alpha'));
  });
  expect(screen.queryByRole('tab', { name: 'Inspection' })).toBeNull();
});

it.each<[string, readonly string[], boolean]>([
  ['the point of the tab', ['panels'], true],
  ['another point', ['other'], false],
  ['no point', [], false],
])(
  'offers a row the item that opens a tab only when the page, which states the tab points it places, lists the point of that tab: %s',
  async (_name, tabPoints, offered) => {
    await mount('list', { detail: 'page', tabPoints });
    openRow('alpha');
    expect(drawn().includes('Show inspection')).toBe(offered);
  },
);

it.each<[string, () => unknown, string]>([
  [
    'a page that is not a detail page',
    () => ({ page: 'items', params: { name: 'alpha' } }),
    '"items"',
  ],
  [
    'a page the plugin does not have',
    () => ({ page: 'missing', params: { name: 'alpha' } }),
    '"missing"',
  ],
  [
    'a page that is an accessor',
    () =>
      Object.defineProperty({ params: { name: 'alpha' } }, 'page', {
        enumerable: true,
        get: () => 'item',
      }),
    'no page',
  ],
  ['no parameters', () => ({ page: 'item' }), '"name"'],
  ['parameters that are not an object', () => ({ page: 'item', params: 'alpha' }), 'not an object'],
  ['a name that is not text', () => ({ page: 'item', params: { name: 3 } }), '"name"'],
  [
    'a connection',
    () => ({ page: 'item', params: { name: 'alpha', connection: 'east' } }),
    '"connection"',
  ],
  [
    'a parameter the page does not address an object by',
    () => ({ page: 'item', params: { name: 'alpha', section: 'ports' } }),
    '"section"',
  ],
  ['a key that is not text', () => ({ page: 'item', params: { name: 'alpha' }, key: 3 }), 'key'],
  ['an empty key', () => ({ page: 'item', params: { name: 'alpha' }, key: '' }), 'key'],
  [
    'a key of 257 characters',
    () => ({ page: 'item', params: { name: 'alpha' }, key: 'k'.repeat(257) }),
    'key',
  ],
  [
    'a failure',
    () => {
      throw new Error('Private failure');
    },
    'Private failure',
  ],
])(
  'offers a row no item that opens a tab and says why in the console, once for the list, when its list answers %s',
  async (_name, answer, said) => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    await mount('list', { detail: 'page' });
    rowDetail.mockImplementation(answer as () => RowDetail | undefined);
    openRow('alpha');
    expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
    await userEvent.setup().keyboard('{Escape}');
    openRow('gamma');
    expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
    const calls = error.mock.calls.filter(([message]) => String(message).includes('rowDetail'));
    expect(calls).toHaveLength(1);
    expect(String(calls[0]?.[1])).toEqual(expect.stringContaining(said));
  },
);

it('offers a row no item that opens a tab, and says nothing of it, when its list states no page for that row', async () => {
  const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
  await mount('list', { detail: 'page' });
  rowDetail.mockImplementation(() => undefined);
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
  expect(error).not.toHaveBeenCalled();
});

it('counts the item that opens a tab among the three a contributor has in the menu of a row, and still opens a sidebar tool from a row that has a page', async () => {
  await mount('list', { tool: true, detail: 'page' });
  await reopened(
    () => {
      openRow('alpha');
    },
    () => {
      expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item', 'Open tool']);
    },
  );
  await userEvent.setup().keyboard('{Escape}');
  openRow('beta');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Open tool', 'Show inspection']);
  await choose('Open tool');
  expect(await screen.findByText('Tool body')).toBeVisible();
});

it("ends an open menu of a row that offers a tab when the contributor is loaded again, and offers the new load's tab to the next", async () => {
  const { authority } = await mount('list', { detail: 'page' });
  openRow('alpha');
  expect(drawn()).toContain('Show inspection');
  await act(async () => {
    await authority.replaceSources([{ ...peer, generation: 'peer-life-2' }, owner]);
  });
  expect(screen.queryByRole('menu')).toBeNull();
  await reopened(
    () => {
      openRow('alpha');
    },
    () => {
      expect(drawn()).toContain('Show inspection');
    },
  );
});

it("ends an open menu of a row when the view its item opens, a tab, is switched off, which is an offer at another point than the menu's, and leaves the item out until it is on again", async () => {
  const { authority } = await mount('list', { detail: 'page' });
  const switchTo = (...disabled: string[]) => {
    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set(disabled) });
    });
  };

  await reopened(
    () => {
      openRow('alpha');
    },
    () => {
      expect(drawn()).toContain('Show inspection');
    },
  );
  switchTo('peer/inspect');
  expect(screen.queryByRole('menu')).toBeNull();
  openRow('alpha');
  expect(drawn()).not.toContain('Show inspection');
  await userEvent.setup().keyboard('{Escape}');
  switchTo();
  await reopened(
    () => {
      openRow('alpha');
    },
    () => {
      expect(drawn()).toContain('Show inspection');
    },
  );
});

// A choice is for the showing of the page it opened, for the tab it was made in and for the offers and the connection it was made with: the tab model calls another showing of an equal route stale by the location it is at (the object it keeps for each entry) and by the tab and the visit. Each of these between the choice and the page being ready leaves the page shown with no tab selected, and nobody is told.
type Shown = Awaited<ReturnType<typeof mount>>;
const switched = (authority: ExtensionAuthority, off: string) => {
  for (const disabled of [new Set([off]), new Set<string>()]) {
    act(() => {
      authority.setSwitches({ enabled: true, disabled });
    });
  }
};

const BEFORE_READY: Array<[string, Options, (shown: Shown) => Promise<void> | void]> = [
  [
    'the tab it opens is switched off and on again',
    {},
    ({ authority }) => {
      switched(authority, 'peer/inspect');
    },
  ],
  [
    'the item itself is switched off and on again',
    {},
    ({ authority }) => {
      switched(authority, 'peer/show');
    },
  ],
  [
    'the connection is lost and back again',
    {},
    async ({ relisted }) => {
      await relisted('east');
      await relisted('west');
    },
  ],
  [
    'Back is pressed and, once the page is ready, Forward',
    {},
    async ({ ready }) => {
      fireEvent.click(step('Back'));
      expect(await screen.findByRole('button', { name: 'alpha' })).toBeVisible();
      ready();
      fireEvent.click(step('Forward'));
    },
  ],
  [
    'Back is pressed and the same page is opened again by a plain open',
    {},
    async ({ tabs }) => {
      fireEvent.click(step('Back'));
      expect(await screen.findByRole('button', { name: 'alpha' })).toBeVisible();
      act(() => {
        tabs().open({ route: itemRoute('alpha') });
      });
    },
  ],
  [
    'the tab is reloaded',
    {},
    ({ tabs }) => {
      act(() => {
        tabs().reload();
      });
    },
  ],
  [
    'another tab is shown and this one again',
    { two: true },
    () => {
      fireEvent.click(screen.getByRole('tab', { name: /Board/ }));
      fireEvent.click(screen.getByRole('tab', { name: 'alpha · Item, west' }));
    },
  ],
];

it.each(BEFORE_READY)(
  'selects no tab, and tells nobody, when %s after the choice and before the page is ready',
  async (_what, options, move) => {
    const shown = await mount('list', { detail: 'loading', ...options });
    openRow('alpha');
    await choose('Show inspection');
    await waitFor(() => {
      expect(history(shown.tabs()).index).toBe(1);
    });
    await move(shown);
    shown.ready();
    expect(await screen.findByRole('tab', { name: 'Inspection', selected: false })).toBeVisible();
    expect(screen.getByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
    expect(readAsset).not.toHaveBeenCalled();
    expect(told(shown.notices())).toEqual([]);
  },
);

it('opens beside a tab that has unsaved changes, and asks nothing', async () => {
  const { tabs } = await mount('list', { detail: 'page' });
  act(() => {
    tabs().setUnsaved('T', true);
  });
  openRow('alpha');
  await choose('Show inspection');
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: true })).toBeVisible();
  expect(history(tabs())).toEqual({ entries: [listRoute], index: 0 });
  expect(tabs().getSnapshot().tabs.T?.flags.unsaved).toBe(true);
});

const SURFACES: Array<[string, () => Promise<{ readonly authority: ExtensionAuthority }>]> = [
  [
    'a row of a list',
    async () => {
      const shown = await mount('list');
      openRow('alpha');
      return shown;
    },
  ],
  [
    'the header of a list',
    async () => {
      const shown = await mount('list', { header: true });
      await userEvent.setup().click(more('Items'));
      return shown;
    },
  ],
  [
    'a card of a custom page',
    async () => {
      const shown = await mount('board');
      openCard('Card a');
      return shown;
    },
  ],
];

it.each(SURFACES)('ends an open menu of %s when its contributor goes away', async (_name, show) => {
  const { authority } = await show();
  expect(drawn()).toContain('Always item');
  act(() => {
    authority.retireSource('peer');
  });
  expect(screen.queryByRole('menu')).toBeNull();
});

it.each(SURFACES)(
  'ends an open menu of %s when the offer it lists is switched off',
  async (_name, show) => {
    const { authority } = await show();
    expect(drawn()).toContain('Always item');
    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set(['peer/always']) });
    });
    expect(screen.queryByRole('menu')).toBeNull();
  },
);

it('leaves an offer that is switched off out of the next menu of a row, leaves every offer out while extensions are off, and has them back when they are on again', async () => {
  const { authority } = await mount('list');
  const user = userEvent.setup();
  const switchTo = (enabled: boolean, ...off: string[]) => {
    act(() => {
      authority.setSwitches({ enabled, disabled: new Set(off) });
    });
  };

  switchTo(true, 'peer/gated');
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item']);
  await user.keyboard('{Escape}');
  switchTo(false);
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name']);
  await user.keyboard('{Escape}');
  switchTo(true);
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
});

it('places the facts of the row again when they change under its open menu, and ends the menu that offered an item they no longer allow', async () => {
  const { set } = await mount('list');
  openRow('alpha');
  expect(drawn()).toContain('Gated item');
  set([{ ...ROWS[0], tag: 'off' }, ROWS[1], ROWS[2]]);
  expect(screen.queryByRole('menu')).toBeNull();
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item']);
});

it.each([false, true])(
  'keeps menus open across changes to other rows, but closes on removal (filter-list: %s)',
  async (filterList) => {
    const { set } = await mount('list', { filterList });
    openRow('alpha');
    set([ROWS[0], { ...ROWS[1], tag: 'on' }, ROWS[2]]);
    expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
    set([ROWS[1], ROWS[2]]);
    expect(screen.queryByRole('menu')).toBeNull();
  },
);

it('keeps a filter-list menu when its own row object is replaced at the same key', async () => {
  const { set } = await mount('list', { filterList: true });
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
  set([{ ...ROWS[0] }, ROWS[1], ROWS[2]]);
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
});

it.each([false, true])(
  'keeps menus tied to their row across reordering (filter-list: %s)',
  async (filterList) => {
    const { set } = await mount('list', { filterList });
    openRow('gamma');
    expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
    // The first row is now beta, whose facts do not allow the gated item: a menu that took the first row's facts for gamma's would end.
    set([ROWS[1], ROWS[2], ROWS[0]]);
    expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
  },
);

it('asks the owner for the facts of a row again only while the menu of a row is open', async () => {
  const { set } = await mount('list');
  openRow('alpha');
  await userEvent.setup().keyboard('{Escape}');
  expect(rowOutlet).toHaveBeenCalledOnce();
  set([ROWS[0], { ...ROWS[1], tag: 'on' }, ROWS[2]]);
  set([ROWS[0], ROWS[1], ROWS[2]]);
  expect(rowOutlet).toHaveBeenCalledOnce();
});

it('costs a row nothing but its contributions when its outlet throws or names no point', async () => {
  await mount('list');
  rowOutlet.mockImplementationOnce(() => {
    throw new Error('Private outlet failure');
  });
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name']);
  await userEvent.setup().keyboard('{Escape}');
  rowOutlet.mockReturnValueOnce(undefined);
  openRow('beta');
  expect(drawn()).toEqual(['Copy name']);
});

it('offers nothing in a connection that is not connected', async () => {
  await mount('board', { connected: false });
  openCard('Card a');
  expect(probe.last).toBe(OWN);
  expect(drawn()).toEqual(['Pin to board']);
});

it("ends an open menu when the connection it was opened in is no longer the page's", async () => {
  const { relist } = await mount('board');
  openCard('Card a');
  expect(drawn()).toContain('Gated item');
  relist('east');
  await waitFor(() => {
    expect(screen.queryByRole('menu')).toBeNull();
  });
});

it("makes the rows of a list triggers for the contributors' items alone when it has an outlet and no menu of its own", async () => {
  await mount('list', { menu: false });
  openRow('alpha');
  expect(drawn()).toEqual(['Always item', 'Gated item']);
});

it.each([false, true])(
  'adds contributors after the owner in the header menu (filter-list: %s)',
  async (filterList) => {
    await mount('list', { header: true, filterList });
    await userEvent.setup().click(more('Items'));
    expect(drawn()).toEqual(['Export items', 'Always item', 'Gated item']);
  },
);

it("draws the ⋯ of a list for the contributors' items alone when the list has none of its own, and takes it away with them", async () => {
  const { authority } = await mount('list', { header: true, commands: false });
  await userEvent
    .setup()
    .click(await screen.findByRole('button', { name: 'More actions for Items' }));
  expect(drawn()).toEqual(['Always item', 'Gated item']);
  await userEvent.setup().keyboard('{Escape}');
  act(() => {
    authority.retireSource('peer');
  });
  expect(screen.queryByRole('button', { name: 'More actions for Items' })).toBeNull();
});

it("gives a custom page its own items as they are when nothing is eligible, and the contributors' behind one separator when something is", async () => {
  const { authority } = await mount('board');
  const user = userEvent.setup();
  openCard('Card b');
  expect(drawn()).toEqual(['Pin to board', 'Always item']);
  await user.keyboard('{Escape}');
  openCard('Card a');
  expect(drawn()).toEqual(['Pin to board', 'Always item', 'Gated item']);
  expect(within(screen.getByRole('menu')).getAllByRole('separator')).toHaveLength(1);
  await user.keyboard('{Escape}');
  act(() => {
    authority.retireSource('peer');
  });
  openCard('Card a');
  expect(probe.last).toBe(OWN);
  expect(drawn()).toEqual(['Pin to board']);
});

it("adds the contributors' items alone to the header the page draws when it asks with no items of its own", async () => {
  await mount('board');
  const user = userEvent.setup();
  await user.click(more('Board'));
  expect(drawn()).toEqual(['Sort board', 'Always item', 'Gated item']);
  await user.keyboard('{Escape}');
  await user.click(screen.getByRole('button', { name: 'Page actions' }));
  expect(drawn()).toEqual(['Pin to board', 'Always item', 'Gated item']);
});

it('marks the table of a list that places a menu point in its rows, and its header menu\u2019s trigger, for the overlay of the places plugins extend', async () => {
  await mount('list', { header: true });
  expect(screen.getByRole('region', { name: 'Items' })).toHaveAttribute(
    'data-extension-slot',
    'owner',
  );
  expect(more('Items')).toHaveAttribute('data-extension-slot', 'owner/actions');
  cleanup();
  await mount('list', { header: true, outlet: false });
  expect(screen.getByRole('region', { name: 'Items' })).not.toHaveAttribute('data-extension-slot');
});

it('marks the page of a custom page with the points it has placed once a menu opens, takes the mark away while the page is hidden, and says it again when the page is shown', async () => {
  await mount('list', { two: true });
  const board = () =>
    [...document.querySelectorAll('[data-page-slot]')].find((page) =>
      page.querySelector('[aria-label="More actions for Board"]'),
    )!;
  const choose = async (name: RegExp) =>
    act(async () => {
      fireEvent.click(screen.getByRole('tab', { name }));
    });
  await choose(/Board/);
  expect(board()).not.toHaveAttribute('data-extension-slot');
  await userEvent.setup().click(more('Board'));
  expect(board()).toHaveAttribute('data-extension-slot', 'owner/actions');
  await userEvent.setup().keyboard('{Escape}');
  await choose(/Items/);
  expect(board()).not.toHaveAttribute('data-extension-slot');
  await choose(/Board/);
  expect(board()).toHaveAttribute('data-extension-slot', 'owner/actions');
});

it('serves a page read in no connection, the landing, with no connection to verify, and offers there information and not the tool it has no sidebar to open', async () => {
  const { notices } = await mount('landing', { tool: true });
  openCard('Card a');
  expect(drawn()).toEqual(['Pin to board', 'Always item', 'Gated item']);
  await userEvent.setup().click(screen.getByRole('menuitem', { name: 'Always item' }));
  await waitFor(() => {
    expect(told(notices())).toEqual([['peer', 'Always item · alpha', 'Always told', 'info']]);
  });
});

// The quick view of a custom page (LH4c) has no menu of its own to fill: its More actions is the page's own `useMenu` (`menu: { id, key }`), so the page asks for what contributors offer inside its menu's opening, as it does for a card, and names the thing (`about`) so that a contributed command says it was chosen for it and not for the page.
it("opens the page's own menu behind More actions of its quick view, with what contributors offer after its own items, and a chosen one runs as it does in the page", async () => {
  // jsdom's own window, 1,024 px, is narrower than the least one that draws the right region.
  vi.spyOn(window, 'innerWidth', 'get').mockReturnValue(1280);
  const { notices } = await mount('landing');
  const user = userEvent.setup();
  await user.click(screen.getByRole('button', { name: 'Show quick view' }));
  await user.click(
    within(await screen.findByRole('complementary', { name: 'Board' })).getByRole('button', {
      name: 'More actions',
    }),
  );

  expect(drawn()).toEqual(['Pin to board', 'Always item', 'Gated item']);
  const rule = within(screen.getByRole('menu')).getByRole('separator');
  expect([
    rule.previousElementSibling?.getAttribute('aria-label'),
    rule.nextElementSibling?.getAttribute('aria-label'),
  ]).toEqual(['Pin to board', 'Always item']);
  await user.click(screen.getByRole('menuitem', { name: 'Always item' }));
  await waitFor(() => {
    expect(told(notices())).toEqual([['peer', 'Always item · alpha', 'Always told', 'info']]);
  });
});

it("offers the contributor's sidebar tool in a row of a list, which has the plugin's sidebar to open it in, and opens it", async () => {
  await mount('list', { tool: true });
  await reopened(
    () => openRow('alpha'),
    () => {
      expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item', 'Open tool']);
    },
  );
  await userEvent.setup().click(screen.getByRole('menuitem', { name: 'Open tool' }));
  expect(await screen.findByText('Tool body')).toBeVisible();
});

it('offers nothing while the page is not on screen, and ends the menu that was open when it stops being', async () => {
  await mount('board');
  openCard('Card a');
  expect(drawn()).toContain('Gated item');
  Object.defineProperty(document, 'hidden', { configurable: true, value: true });
  try {
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(screen.queryByRole('menu')).toBeNull();
    openCard('Card a');
    expect(probe.last).toBe(OWN);
  } finally {
    Reflect.deleteProperty(document, 'hidden');
  }
});

it('keeps one menu of a page on screen: showing another ends the information still being read for the one before', async () => {
  const { notices } = await mount('board');
  const read = Promise.withResolvers<string>();
  readAsset.mockReturnValueOnce(assetRead(read.promise));
  const user = userEvent.setup();
  openCard('Card a');
  await user.click(screen.getByRole('menuitem', { name: 'Gated item' }));
  await waitFor(() => {
    expect(readAsset).toHaveBeenCalledTimes(1);
  });
  openCard('Card b');
  await user.keyboard('{Escape}');
  await act(async () => {
    read.resolve(features);
  });
  expect(told(notices())).toEqual([]);
});

it('lets a call made while the page renders harm no menu: the one that is open stays and the answer being read is told', async () => {
  const { notices } = await mount('board', { eager: true });
  const read = Promise.withResolvers<string>();
  readAsset.mockReturnValueOnce(assetRead(read.promise));
  const user = userEvent.setup();
  openCard('Card a');
  expect(drawn()).toEqual(['Pin to board', 'Always item', 'Gated item']);
  fireEvent.click(screen.getByRole('button', { name: /bump/ }));
  expect(drawn()).toEqual(['Pin to board', 'Always item', 'Gated item']);
  await user.click(screen.getByRole('menuitem', { name: 'Gated item' }));
  await waitFor(() => {
    expect(readAsset).toHaveBeenCalledTimes(1);
  });
  fireEvent.click(screen.getByRole('button', { name: /bump/ }));
  await act(async () => {
    read.resolve(features);
  });
  expect(told(notices())).toEqual([['peer', 'Gated item · Board', 'About on', 'info']]);
});

it('ends the lease of a menu that was made and never shown when the page goes', async () => {
  const { authority } = await mount('board');
  openCard('Card a');
  await userEvent.setup().keyboard('{Escape}');
  const end = vi.spyOn(authority, 'endPlacement');
  expect(probe.extensions!.menu({ point: 'actions', context: { tag: 'on' } }, 'k', OWN)).not.toBe(
    OWN,
  );
  expect(end).not.toHaveBeenCalled();
  cleanup();
  expect(end).toHaveBeenCalledOnce();
});

it("gives back the page's own items for an outlet that is not one of the plugin's menu points, a malformed outlet and a key that is too long", async () => {
  await mount('board');
  openCard('Card a');
  await userEvent.setup().keyboard('{Escape}');
  const { menu } = probe.extensions!;
  const facts = { tag: 'on' };
  expect(menu({ point: 'panels', context: facts }, 'k', OWN)).toBe(OWN);
  expect(menu({ point: 'missing', context: facts }, 'k', OWN)).toBe(OWN);
  expect(menu({ point: 'peer/actions', context: facts }, 'k', OWN)).toBe(OWN);
  expect(menu({ point: 'actions', context: 'on' } as never, 'k', OWN)).toBe(OWN);
  expect(menu({ point: 'actions', context: facts, extra: true } as never, 'k', OWN)).toBe(OWN);
  expect(menu({ point: 'actions', context: facts }, 'k'.repeat(257), OWN)).toBe(OWN);
  expect(menu({ point: 'actions', context: facts }, 'k'.repeat(256), OWN)).not.toBe(OWN);
});

it.each<[string, Options]>([
  ['a list that places no point', { outlet: false, menu: false }],
  ['a list that places a point in its rows', {}],
])(
  'does not call the data hook of %s again when the window switches tabs',
  async (_name, options) => {
    await mount('list', { ...options, two: true });
    counts.usePage = 0;
    await act(async () => {
      fireEvent.click(screen.getByRole('tab', { name: /Board/ }));
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('tab', { name: /Items/ }));
    });
    expect(counts.usePage).toBe(0);
  },
);

// THE COMMAND ACTION (EX8) on every surface the helper serves: a contributor `cmd` whose `Run it` takes the facts of the point and whose code the test holds at a gate, added to the window after it was mounted. The real page, the kit's menu and the host's notices; the contributor's code is the test's.
const commandOffer = {
  ...mp,
  id: 'run',
  label: 'Run it',
  requests: ['tag'],
  action: { kind: 'command' },
} as const;
const commander: ExtensionSource = {
  id: 'cmd',
  generation: 'cmd-life',
  ordinaryReady: false,
  manifest: manifest('cmd', {
    offers: [commandOffer],
    bindings: [{ target: 'owner/actions', offer: 'run' }],
  }),
};
const commandCode =
  "System.register([],function(ex){return {execute:function(){ex('run',function(p,c){return __command(p,c);});}};});";
const command =
  vi.fn<
    (
      input: Readonly<Record<string, unknown>>,
      context: {
        readonly signal: AbortSignal;
        readonly openPage: (
          page: string,
          params?: Readonly<Record<string, string>>,
          connection?: string,
        ) => void;
      },
    ) => unknown
  >();

/** The window mounted, the contributor of commands added to it, and the menu opened by `show`. */
async function commanding(
  show: (shown: Awaited<ReturnType<typeof mount>>) => Promise<void> | void,
  kind: 'list' | 'board' | 'landing' = 'list',
  options: Options = {},
) {
  vi.stubGlobal('__command', command);
  command.mockReset().mockReturnValue({ ok: true });
  const shown = await mount(kind, options);
  readAsset.mockImplementation((id: string, _generation: string, role: string) =>
    assetRead(role === 'features' ? (id === 'cmd' ? commandCode : features) : views),
  );
  await act(async () => {
    await shown.authority.replaceSources([peer, commander, owner]);
  });
  await show(shown);
  return shown;
}

const runIt = () => screen.getByRole('menuitem', { name: 'Run it' });
const COMMAND_SURFACES: Array<
  [
    string,
    'list' | 'board' | 'landing',
    Options,
    string,
    (shown: Awaited<ReturnType<typeof mount>>) => Promise<void> | void,
  ]
> = [
  [
    'a row of a list',
    'list',
    {},
    'Run it · alpha',
    () => {
      openRow('alpha');
    },
  ],
  [
    'the header of a list',
    'list',
    { header: true },
    'Run it · Items',
    async () => userEvent.setup().click(more('Items')),
  ],
  [
    'the header of a landing, a page read in no connection',
    'landing',
    {},
    'Run it · Landing',
    async () => userEvent.setup().click(more('Board')),
  ],
  [
    'a card of a custom page that states its name',
    'board',
    {},
    'Run it · alpha',
    () => {
      openCard('Card a');
    },
  ],
];

it.each(COMMAND_SURFACES)(
  "runs a command chosen in %s with the facts that surface publishes, and tells its message as the contributor's notice, titled with what it was chosen for",
  async (_name, kind, options, title, show) => {
    const { notices } = await commanding(show, kind, options);
    const user = userEvent.setup();
    expect(drawn()).toContain('Run it');
    await user.click(runIt());
    await waitFor(() => {
      expect(told(notices())).toEqual([['cmd', title, 'Run it finished.', 'info']]);
    });
    expect(command.mock.calls.map(([input]) => input)).toEqual([{ tag: 'on' }]);
    expect(
      readAsset.mock.calls.filter(([id, , role]) => id === 'cmd' && role === 'features'),
    ).toHaveLength(1);
  },
);

// The information is told by the helper every surface shares, with what the surface says it was chosen for: the row and the list's header are two of the ways a surface says it, and the command above holds the others.
it.each(COMMAND_SURFACES.slice(0, 2))(
  "tells information chosen in %s as the contributor's notice, titled with what it was chosen for, as a command's is",
  async (_name, kind, options, title, show) => {
    const shown = await mount(kind, options);
    await show(shown);
    await userEvent.setup().click(screen.getByRole('menuitem', { name: 'Always item' }));
    await waitFor(() => {
      expect(told(shown.notices())).toEqual([
        ['peer', `Always item${title.slice('Run it'.length)}`, 'Always told', 'info'],
      ]);
    });
  },
);

const NO_ROW =
  '[plugins] owner page items: its rowLabel failed, so a command chosen in a row names no row';
it.each<[string, () => unknown, string | undefined]>([
  ['says nothing of it', () => undefined, undefined],
  [
    'throws',
    () => {
      throw new Error('it broke');
    },
    'it broke',
  ],
  ['gives what is not text', () => 42, 'its answer is not text of at most 256 characters'],
  [
    'gives text longer than a name may be',
    () => 'x'.repeat(257),
    'its answer is not text of at most 256 characters',
  ],
  ['gives words that are nothing once the host has cleaned them', () => '\u200b\u202e ', undefined],
])(
  "says no row, and never the row's key, when the list %s, and says its error only for an answer that is no text of a name's length",
  async (_what, label, fault) => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    rowLabel.mockImplementation(label);
    const { notices } = await commanding(() => {
      openRow('alpha');
    });
    await userEvent.setup().click(runIt());
    await waitFor(() => {
      expect(told(notices())).toEqual([['cmd', 'Run it', 'Run it finished.', 'info']]);
    });
    expect(
      error.mock.calls.map(([message, cause]) => [
        message,
        cause instanceof Error ? cause.message : cause,
      ]),
    ).toEqual(fault === undefined ? [] : [[NO_ROW, fault]]);
  },
);

it('says once for the list, naming what is wrong, that its rowLabel failed, and not for a row it has no name for', async () => {
  const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
  rowLabel.mockImplementation(() => {
    throw new Error('it broke');
  });
  await commanding(() => {
    openRow('alpha');
  });
  await userEvent.setup().keyboard('{Escape}');
  openRow('beta');
  expect(error.mock.calls.filter(([message]) => String(message).includes('rowLabel'))).toHaveLength(
    1,
  );
  expect(error.mock.calls.find(([message]) => String(message).includes('rowLabel'))?.[0]).toBe(
    '[plugins] owner page items: its rowLabel failed, so a command chosen in a row names no row',
  );
  rowLabel.mockImplementation(() => undefined); // Nothing to say of a row is not a failure.
  error.mockClear();
  await userEvent.setup().keyboard('{Escape}');
  openRow('gamma');
  expect(error).not.toHaveBeenCalled();
});

const NO_ABOUT =
  '[plugins] owner page board: the about it gives its menu is not text of at most 256 characters, so a command chosen in it names the page';
it.each<[string, unknown, string, boolean]>([
  ['gives none, so the menu is about the page', undefined, 'Run it · Board', false],
  [
    'gives words that are nothing once the host has cleaned them, a name that says nothing and not an omission, so the menu is about nothing',
    '\u200b\u202e ',
    'Run it',
    false,
  ],
  [
    'gives what is not text, which is its error, so the menu is about the page',
    42,
    'Run it · Board',
    true,
  ],
  [
    'gives text longer than a name may be, which is its error, so the menu is about the page',
    'x'.repeat(257),
    'Run it · Board',
    true,
  ],
])(
  'a card of a custom page that %s tells a command chosen in it as the notice titled with the item and what it is about, and says its error once',
  async (_what, about, title, fault) => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    probe.about = about;
    const { notices } = await commanding(() => {
      openCard('Card a');
    }, 'board');
    await userEvent.setup().click(runIt());
    await waitFor(() => {
      expect(told(notices())).toEqual([['cmd', title, 'Run it finished.', 'info']]);
    });
    openCard('Card b'); // The same page again: what it said is not said twice.
    expect(error.mock.calls).toEqual(fault ? [[NO_ABOUT]] : []);
  },
);

const askOffer = {
  ...mp,
  id: 'ask',
  label: 'Ask it',
  requests: ['tag'],
  action: {
    kind: 'command',
    confirm: { title: 'Ask the cluster', body: 'It changes nothing.', verb: 'Ask' },
  },
} as const;
const asker: ExtensionSource = {
  id: 'cmd',
  generation: 'cmd-life',
  ordinaryReady: false,
  manifest: manifest('cmd', {
    offers: [askOffer],
    bindings: [{ target: 'owner/actions', offer: 'ask' }],
  }),
};

it('requests native consent with the displayed row name and keeps the opaque row key out of the result', async () => {
  vi.stubGlobal('__command', command);
  command.mockReset().mockReturnValue({ ok: true });
  const { authority, set, notices } = await mount('list');
  readAsset.mockImplementation(() =>
    assetRead(
      "System.register([],function(ex){return {execute:function(){ex('ask',function(p,c){return __command(p,c);});}};});",
    ),
  );
  await act(async () => {
    await authority.replaceSources([peer, asker, owner]);
  });
  set(ROWS.map((row) => ({ ...row, key: `row:${row.name}-9f3c0b` }))); // A key no person reads: a per-read hash.
  const approved = Promise.withResolvers<boolean>();
  nativeActions.confirmExtensionCommand.mockReturnValueOnce(
    Object.assign(approved.promise, { cancel: async () => undefined }),
  );
  openRow('alpha');
  await userEvent.setup().click(screen.getByRole('menuitem', { name: 'Ask it' }));
  expect(nativeActions.confirmExtensionCommand).toHaveBeenCalledExactlyOnceWith(
    'cmd',
    expect.objectContaining({
      point: 'owner/actions',
      offer: 'cmd/ask',
      target: expect.objectContaining({ label: 'alpha' }),
    }),
  );
  expect(screen.queryByRole('dialog', { name: 'Ask the cluster' })).toBeNull();
  expect(command).not.toHaveBeenCalled();
  await act(async () => {
    approved.resolve(true);
  });
  await waitFor(() => {
    expect(told(notices())).toEqual([['cmd', 'Ask it · alpha', 'Ask it finished.', 'info']]);
  });
});

it('keeps the item of a started row command busy, whatever its row becomes: the facts it was chosen for change, its menu opened again says that it runs, and choosing it again starts nothing', async () => {
  const { notices, set } = await commanding(() => {
    openRow('alpha');
  });
  const gate = Promise.withResolvers<unknown>();
  command.mockReturnValueOnce(gate.promise);
  const user = userEvent.setup();
  await user.click(runIt());
  await waitFor(() => {
    expect(command).toHaveBeenCalledOnce();
  });
  set(ROWS.map((row) => (row.key === 'a' ? { ...row, tag: 'off' } : row))); // The row's facts change under the run.
  expect(command.mock.calls[0][1].signal.aborted).toBe(false);
  openRow('alpha');
  expect(runIt()).toHaveAttribute('aria-disabled', 'true');
  await user.click(runIt());
  expect(command).toHaveBeenCalledOnce();
  await user.keyboard('{Escape}');
  await act(async () => {
    gate.resolve({ ok: true, message: 'Row done' });
  });
  expect(told(notices())).toEqual([['cmd', 'Run it · alpha', 'Row done', 'info']]);
  openRow('alpha');
  expect(runIt()).not.toHaveAttribute('aria-disabled');
});

it("runs a command from a row with that row's facts, keeps it running when the menu of another row is opened, and runs the same item of that other row beside it", async () => {
  const { notices } = await commanding(() => {
    openRow('alpha');
  });
  const first = Promise.withResolvers<unknown>();
  const second = Promise.withResolvers<unknown>();
  command.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
  const user = userEvent.setup();
  await user.click(runIt());
  await waitFor(() => {
    expect(command).toHaveBeenCalledOnce();
  });
  openRow('beta'); // Another menu is opened while the first row's command runs: it holds its opening, and this row's item is not the one that runs.
  expect(drawn()).toEqual(['Copy name', 'Run it', 'Always item']);
  expect(runIt()).not.toHaveAttribute('aria-disabled');
  await user.click(runIt());
  await waitFor(() => {
    expect(command).toHaveBeenCalledTimes(2);
  });
  expect(command.mock.calls.map(([input]) => input)).toEqual([{ tag: 'on' }, { tag: 'off' }]);
  openRow('alpha');
  expect(runIt()).toHaveAttribute('aria-disabled', 'true'); // The first row's item says that it runs, in a menu opened again.
  await user.keyboard('{Escape}');
  await act(async () => {
    second.resolve({ ok: true, message: 'Second row' });
    first.resolve({ ok: true, message: 'First row' });
  });
  expect(
    told(notices())
      .map(([, , text]) => text)
      .sort(),
  ).toEqual(['First row', 'Second row']);
  openRow('alpha');
  expect(runIt()).not.toHaveAttribute('aria-disabled');
});

it("opens a page of its own plugin in a new tab that does not take the focus, so that its answer is still told, and refuses a page that plugin does not have, the owner's included, in its own words: it can open nothing else", async () => {
  const { notices } = await commanding(
    () => {
      openRow('alpha');
    },
    'list',
    { contributor: true },
  );
  const user = userEvent.setup();
  command.mockImplementationOnce((_input, context) => {
    context.openPage('gadgets', { seen: 'yes' }, 'west');
    return { ok: true, message: 'Opened its own page' };
  });
  expect(screen.queryByRole('tab', { name: /Gadgets/ })).toBeNull();
  await user.click(runIt());
  expect(await screen.findByRole('tab', { name: /Gadgets/ })).toHaveAttribute(
    'aria-selected',
    'false',
  );
  expect(screen.getByRole('tab', { name: /Items/ })).toHaveAttribute('aria-selected', 'true');
  await waitFor(() => {
    expect(told(notices())).toEqual([['cmd', 'Run it · alpha', 'Opened its own page', 'info']]);
  });
  const tabs = screen.getAllByRole('tab').length;
  openRow('alpha');
  command.mockImplementationOnce((_input, context) => {
    context.openPage('items'); // The owner's page, which the contributor does not have.
    return { ok: true, message: 'Not reached' };
  });
  await user.click(runIt());
  await waitFor(() => {
    expect(told(notices())[0]).toEqual([
      'cmd',
      'Run it · alpha',
      'Acme has no page items.',
      'error',
    ]); // By the name the plugin gives itself; the newest is first.
  });
  expect(screen.getAllByRole('tab')).toHaveLength(tabs);
});

it('says that a contributor with no page of its own has none, whatever it asks to open', async () => {
  const { notices } = await commanding(() => {
    openRow('alpha');
  });
  command.mockImplementationOnce((_input, context) => {
    context.openPage('widgets');
    return { ok: true };
  });
  await userEvent.setup().click(runIt());
  await waitFor(() => {
    expect(told(notices())).toEqual([
      ['cmd', 'Run it · alpha', 'cmd has no page widgets.', 'error'],
    ]);
  });
});

/** The header's overflow of the live item's page, open, once its contributed and catalog items are there. */
async function openMore() {
  await act(async () => undefined);
  fireEvent.click(await screen.findByRole('button', { name: 'More actions for alpha' }));
  await screen.findByRole('menuitem', { name: 'Always item' });
}

const ITEM_ACTIONS = rowActions.filter(({ scope }) => scope === 'instance');
const ITEM_MENU_LABELS = [
  'Export item',
  'Send to',
  'Check item',
  'Inspect item',
  'Share item',
  'Remove item',
  'Always item',
  'Gated item',
];
const focused = () => document.activeElement?.getAttribute('aria-label');

it('keeps a detail page’s overflow menu and its submenu open through many versions of the object, with the focus where it was', async () => {
  serveRowActions(ITEM_ACTIONS);
  await mount('item');
  await openMore();
  expect([...drawn()].sort()).toEqual([...ITEM_MENU_LABELS].sort());
  const opened = drawn();
  const menu = screen.getByRole('menu');
  const user = userEvent.setup();
  act(() => {
    screen.getByRole('menuitem', { name: 'Send to' }).focus();
  });
  await user.keyboard('{ArrowRight}');
  const item = screen.getByRole('menuitem', { name: 'Send app' });
  expect(document.activeElement).toBe(item);

  for (let count = 0; count < 20; count++) {
    change();
    await act(async () => undefined);
  }

  expect(screen.getAllByRole('menu')).toHaveLength(2);
  expect(screen.getAllByRole('menu')[0]).toBe(menu);
  expect(document.activeElement).toBe(item);
  expect(
    within(menu)
      .getAllByRole('menuitem')
      .map((row) => row.getAttribute('aria-label')),
  ).toEqual(opened);
  await user.keyboard('{Enter}');
  expect(ran.mock.calls).toEqual([['Send app 21']]);
});

it('keeps the targets of a header command open through many versions, and runs the newest one', async () => {
  await mount('item');
  await act(async () => undefined);
  fireEvent.click(screen.getByRole('button', { name: 'Attach' }));
  const item = screen.getByRole('menuitem', { name: 'Attach sidecar' });
  act(() => {
    item.focus();
  });
  for (let count = 0; count < 20; count++) {
    change();
  }

  expect(screen.getByRole('menuitem', { name: 'Attach sidecar' })).toBe(item);
  expect(focused()).toBe('Attach sidecar');
  fireEvent.click(item);
  expect(ran.mock.calls).toEqual([['Attach sidecar 21']]);
});

it('redraws in place an item that a newer version does not allow, and allows again', async () => {
  serveRowActions(ITEM_ACTIONS);
  await mount('item');
  await openMore();
  const menu = screen.getByRole('menu');
  const check = () => screen.getByRole('menuitem', { name: 'Check item' });
  act(() => {
    check().focus();
  });
  change({ tag: 'off' });
  await act(async () => undefined);
  expect(screen.getByRole('menu')).toBe(menu);
  expect(check()).toHaveAttribute('aria-disabled', 'true');
  expect(check()).toHaveAttribute('data-ov-tip', 'owner says: “This item is not ready to check.”');
  expect(focused()).toBe('Check item');
  change({ tag: 'on' });
  await act(async () => undefined);
  expect(screen.getByRole('menu')).toBe(menu);
  expect(check()).not.toHaveAttribute('aria-disabled');
  await act(async () => {
    fireEvent.click(check());
  });
  await screen.findByRole('dialog', { name: /^(Report|Inspect|Check|Share)[^:]*$/ });
  expect(nativeActions.callHostAction.mock.calls[0]?.[0]).toMatchObject({
    request: { action: 'check', reference: { incarnation: 'observed-a' } },
  });
});

it('runs a command of the page’s own, chosen in the open menu, on the newest version', async () => {
  await mount('item');
  await openMore();
  change();
  change();
  fireEvent.click(screen.getByRole('menuitem', { name: 'Export item' }));
  expect(ran.mock.calls).toEqual([['export 3']]);
});

it('says that nothing was done for an item of the page’s own that a newer version no longer offers', async () => {
  const { notices } = await mount('item');
  await openMore();
  change({ exports: false });
  fireEvent.click(screen.getByRole('menuitem', { name: 'Export item' }));
  expect(ran).not.toHaveBeenCalled();
  expect(told(notices())).toEqual([['host', 'alpha changed, so nothing was done.', '', 'info']]);
});

it.each([
  ['replaced by another object', { incarnation: 'observed-a-again' }],
  ['deleted', { gone: true }],
])('closes the open menu of a detail page when its object is %s', async (_how, next) => {
  serveRowActions(ITEM_ACTIONS);
  await mount('item');
  await openMore();
  change(next);
  await act(async () => undefined);
  expect(screen.queryByRole('menu')).toBeNull();
});

it('keeps other plugins’ items in the open menu through versions, and reads the links of the object as it is then', async () => {
  serveRowActions([]);
  const linking: ExtensionSource = {
    ...peer,
    manifest: manifest('peer', {
      offers: [
        ...offers,
        { ...mp, id: 'open', label: 'Open', requests: [], action: { kind: 'openLinked' } },
      ],
      bindings: [
        ...edges,
        { target: 'owner/actions', offer: 'open', when: [{ linked: 'widgets' }] },
      ],
    }),
  };
  contribution
    .mockReset()
    .mockImplementation(async () => ({
      asks: [{ id: '0', linked: 'no', nodes: [], truncated: false }],
    }));
  await mount('item', { contributing: linking, graph: true });
  await openMore();
  const menu = screen.getByRole('menu');
  const item = screen.getByRole('menuitem', { name: 'Open linked' });
  act(() => {
    item.focus();
  });
  for (let count = 0; count < 20; count++) {
    change();
    await act(async () => undefined);
  }

  expect(screen.getByRole('menu')).toBe(menu);
  expect(document.activeElement).toBe(item);
  expect(drawn()).toEqual(['Send to', 'Export item', 'Always item', 'Gated item', 'Open linked']);
  contribution.mockClear();
  await userEvent.setup().keyboard('{ArrowRight}');
  expect(await screen.findByRole('menuitem', { name: 'Nothing linked' })).toBeVisible();
  expect(
    contribution.mock.calls.every(([, subject]) => subject.reference.incarnation === 'observed-a'),
  ).toBe(true);
});

it('keeps the overflow button, and the focus on it, while the page reads each new version of its object', async () => {
  serveRowActions(ITEM_ACTIONS);
  await mount('item');
  change({ bare: true });
  const button = await screen.findByRole('button', { name: 'More actions for alpha' });
  act(() => {
    button.focus();
  });
  for (let count = 0; count < 20; count++) {
    change({ reading: true });
    await act(async () => undefined);
    expect(screen.queryByRole('button', { name: 'More actions for alpha' })).toBe(button);
    change({ reading: false });
    await act(async () => undefined);
  }

  expect(screen.getByRole('button', { name: 'More actions for alpha' })).toBe(button);
  expect(document.activeElement).toBe(button);
});

it('says that nothing was done for an action chosen while the page reads its object again', async () => {
  serveRowActions(ITEM_ACTIONS);
  const { notices } = await mount('item');
  change({ bare: true });
  fireEvent.click(await screen.findByRole('button', { name: 'More actions for alpha' }));
  change({ reading: true });
  await act(async () => {
    fireEvent.click(screen.getByRole('menuitem', { name: 'Share item' }));
  });
  expect(nativeActions.callHostAction).not.toHaveBeenCalled();
  expect(told(notices())).toEqual([['host', 'Still reading. Nothing was done.', '', 'info']]);
});

it("lists what other plugins offer at the point of the list's rows when the Columns command opens, and keeps the chosen one on every row", async () => {
  const backend = fakeBackend();
  const layouts = createColumnLayouts({
    backend,
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  layouts.activate();
  backend.answer();
  const { notices } = await mount('list', { layouts });
  expect(rowOutlet).not.toHaveBeenCalled();

  await userEvent.click(await screen.findByRole('button', { name: 'Columns' }));
  await userEvent.click(await screen.findByRole('checkbox', { name: /^Always item · / }));
  await userEvent.keyboard('{Escape}');
  await userEvent.click(
    await screen.findByRole('button', { name: /^Always item · .* for alpha$/ }),
  );

  await waitFor(() => {
    expect(told(notices())).toHaveLength(1);
  });
});
