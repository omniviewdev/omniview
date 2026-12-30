import { MenuHost, Sheet } from '@omniviewdev/kit';
import type { GraphSource } from './relationships/graphHost';
import { PluginManager } from '@omniviewdev/runtime/api';
import type {
  ExtensionEdge,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest';
import { memoryBindings } from '../../shell/chords/testing';
import { provideKeymapBindings } from '../../shell/chords/windowBindings';
import { useSyncExternalStore } from 'react';
import { useNotices, type NoticesStore } from '../../shell';
import { STATE_VERSION, type TabsStore } from '../../shell/core/tabs';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import type {
  DetailPageV1,
  DetailPageViewV1,
  DetailSource,
  DetailView,
  OverviewPageV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../testing';
import { askId } from './extensions/extensionLinked';
import { ExtensionAuthority, type ExtensionSource } from './extensions/extensionAuthority';
import { ExtensionAuthorityContext } from './extensions/extensionAuthorityContext';
import { DetailFocus } from './detail/DetailFocus';
import { detailMenuTarget, subscribeDetailTarget } from './detail/detailMenuTarget';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { PluginHost } from './PluginHost';
import { NO_ROUTE } from './pages/route';

// Everything from manifest decoding through named System.register dispatch and the real page/kit is live.
const readAsset = vi.fn();
const confirmation = vi.hoisted(() => vi.fn());
const contribution = vi.hoisted(() => vi.fn());
// The host's own Relationships section, drawn as the place it takes: what it reads is its own tests' to say.
vi.mock('./relationships/ConnectedSection', () => ({
  default: () => <section data-detail-section="host/relationships">Relationships</section>,
}));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/resource/v2/plugin-graph-client',
  async (original) => ({
    ...(await original<Record<string, unknown>>()),
    Contribution: contribution,
  }),
);
// The reads rest on the catalog of the page's connection besides; how they follow it is `useLinkedContributions.test.ts`'s to say.
vi.mock('../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog', () => ({
  useResourceCatalog: () => ({ data: 'r1', isFetching: false }),
}));
vi.mock('../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  GetActions: async () => [],
  GetHostActions: async () => ({ revision: 0, actions: [] }),
  confirmExtensionCommand: confirmation,
}));
// A leaked desktop call (including a late cancellation) must fail this native-free fixture, never reach localhost.
const network = vi
  .fn<typeof fetch>()
  .mockRejectedValue(new Error('Unexpected transport outside the detail fixture'));
const views = `System.register(['react/jsx-runtime'],function(ex){var jsx;return {setters:[function(m){jsx=m.jsx;}],execute:function(){
  ex('inspect',function Inspect(p){globalThis.__graphs?.push(p.graph);return jsx('button',{children:'Inspect '+JSON.stringify(p)});});
  ex('notes',function Notes(p){return jsx('p',{children:'Peer notes: '+p.linked.state});});
}};});`;
const features = `System.register([],function(ex){return {execute:function(){
  ex('describe',function(p){return {text:'About '+p.tag};});
  ex('usage',function(p){return {label:'Measured',value:String(p.used)+'/'+String(p.capacity)};});
}};});`;
const locator = (name: string) => ({ package: '@unit/points', version: '1.0.0', export: name });
const vp = {
  kind: 'view',
  protocol: 'owner/item@1',
  fields: { note: 'string', tag: 'string' },
  optional: ['note', 'tag'],
} as const;
const mp = {
  kind: 'menu',
  protocol: 'owner/actions@1',
  fields: { tag: 'string' },
  optional: ['tag'],
} as const;
const sp = {
  kind: 'section',
  protocol: 'owner/facts@1',
  fields: { used: 'number', capacity: 'number' },
  schema: { label: 'string', value: 'string' },
} as const;
const points: readonly ExtensionPoint[] = [
  { ...vp, id: 'panels', label: 'Panels', placement: 'detail-tab', contract: locator('panels') },
  {
    ...mp,
    id: 'actions',
    label: 'Item actions',
    placement: 'context-menu',
    contract: locator('actions'),
  },
  {
    ...sp,
    id: 'facts',
    label: 'Measurements',
    placement: 'overview-section',
    contract: locator('facts'),
  },
  {
    ...sp,
    id: 'a-facts',
    label: 'Other measurements',
    placement: 'overview-section',
    contract: locator('moreFacts'),
  },
];
const offers = [
  { ...vp, id: 'notes', label: 'Peer panel', requests: [], linked: { kinds: ['widgets'] } },
  { ...vp, id: 'inspect', label: 'Peer panel', requests: ['note', 'tag'] },
  { ...mp, id: 'describe', label: 'Describe item', requests: ['tag'], action: { kind: 'info' } },
  {
    ...mp,
    id: 'show',
    label: 'Show inspection',
    requests: [],
    action: { kind: 'openView', point: 'owner/panels', offer: 'inspect' },
  },
  { ...sp, id: 'usage', label: 'Usage', requests: ['capacity', 'used'] },
] as const satisfies readonly ExtensionOffer[];
const edges: readonly ExtensionEdge[] = [
  { target: 'owner/panels', offer: 'notes' },
  { target: 'owner/panels', offer: 'inspect', when: [{ field: 'tag', equals: 'enabled' }] },
  { target: 'owner/actions', offer: 'describe' },
  { target: 'owner/actions', offer: 'show' },
  { target: 'owner/facts', offer: 'usage' },
];
const owner: ExtensionSource = {
  id: 'owner',
  generation: 'owner-life',
  ordinaryReady: true,
  manifest: JSON.stringify({ schemaVersion: 2, id: 'owner', points, offers: [], bindings: [] }),
};
const peer: ExtensionSource = {
  id: 'peer',
  generation: 'peer-life',
  ordinaryReady: false,
  manifest: JSON.stringify({ schemaVersion: 2, id: 'peer', points: [], offers, bindings: edges }),
};
// A source minus some of its offers (and their bindings) under a new generation: the way a contribution is withdrawn.
const without = (source: ExtensionSource, ids: readonly string[]): ExtensionSource => {
  const manifest = JSON.parse(source.manifest) as {
    offers: Array<{ id: string }>;
    bindings: Array<{ offer: string }>;
  };
  const keep = (id: string) => !ids.includes(id);
  return {
    ...source,
    generation: `${source.generation}-reduced`,
    manifest: JSON.stringify({
      ...manifest,
      offers: manifest.offers.filter((o) => keep(o.id)),
      bindings: manifest.bindings.filter((b) => keep(b.offer)),
    }),
  };
};

const route = {
  plugin: 'owner',
  contribution: 'item',
  params: { name: 'wheel', connection: 'west' },
};
const origin = {
  owner: 'owner',
  connection: 'west',
  extensionScopeKey: 'first',
  route: { page: 'item', params: { name: 'wheel' } },
};
const tab = (name: string) => screen.getByRole('tab', { name });
// Not the picture of the build before (`Still`), which has the same text and leaves as soon as the new build has drawn.
const newBuild = async (text: RegExp) => screen.findByText(text, { ignore: '[data-still] *' });
const scope = { tag: 'enabled' };
function view(
  key = 'first',
  context: Readonly<Record<string, string>> = scope,
  overview: boolean | 'duplicate' = false,
): DetailView {
  return {
    extensionScopeKey: key,
    tabOutlet: { point: 'panels', context },
    headerMenuOutlet: { point: 'actions', context },
    commands: { menu: [{ id: 'copy', label: 'Copy name', onSelect: () => undefined }] },
    tabs: {
      main: {
        kind: 'overview',
        sections: [
          {
            kind: 'kv',
            id: 'info',
            title: 'Owner facts',
            rows: [{ label: 'Type', cell: { kind: 'text', text: 'Wheel' } }],
          },
        ],
        ...(overview
          ? {
              outlets: [
                { point: 'facts', context: { used: 0, capacity: 3 } },
                ...(overview === 'duplicate'
                  ? [{ point: 'facts', context: { used: 9, capacity: 10 } }]
                  : []),
              ],
            }
          : {}),
      },
      activity: { kind: 'custom', content: 'Owner activity' },
    },
  };
}

const ready = (v: DetailView): DetailSource => ({
  state: { kind: 'ready' },
  refreshing: false,
  refresh: async () => undefined,
  view: v,
});
const noShells: readonly never[] = [];
const OBJECT = {
  address: { provider: 'acme', authority: 'saved', type: 'items', scope: [], id: 'first' },
};

async function mount(
  initial = view(),
  kind: 'detail' | 'overview' = 'detail',
  contributor: ExtensionSource = peer,
  lane: DetailPageViewV1['scope'] = [],
  graph?: GraphSource,
  named = graph !== undefined,
) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([contributor, owner]);
  let source = ready(initial);
  let notices!: NoticesStore;
  const listeners = new Set<() => void>();
  const subscribe = (fn: () => void) => {
    listeners.add(fn);
    return () => {
      listeners.delete(fn);
    };
  };

  const set = (next: DetailSource) => {
    act(() => {
      source = next;
      for (const fn of listeners) {
        fn();
      }
    });
  };

  // The page's hook runs in the window, so it can hand the test the window's own notices.
  const usePage = () => {
    notices = useNotices().store;
    return {
      scope: lane,
      source: useSyncExternalStore(subscribe, () => source),
      ...(named ? { resourceReference: OBJECT } : {}),
    };
  };

  const page: DetailPageV1 = {
    kind: 'detail',
    resourceType: 'type:acme/items',
    definition: {
      kind: 'Item',
      tile: { icon: 'box' },
      identity: { name: 'name', facets: ['region'] },
      list: { page: 'widgets', label: 'Widgets' },
      tabs: [
        { id: 'main', label: 'Overview' },
        { id: 'activity', label: 'Activity' },
        { id: '~view/owner/panels/peer/inspect', label: 'Owner reserved' },
      ],
    },
    usePage,
  };
  const landing: OverviewPageV1 = {
    kind: 'overview',
    definition: {
      title: 'Overview',
      tile: { icon: 'box' },
      tabs: [
        { id: 'main', label: 'Overview' },
        { id: 'activity', label: 'Activity' },
      ],
    },
    usePage,
  };
  // The owner says where one of its resources is shown, which is what opening a resource asks of it.
  const contribution = acme({
    pages: { ...acme().pages, item: page, landing },
    palette: {
      ...acme().palette,
      resourceTarget: ({ id }) => ({ page: 'item', params: { name: id } }),
    },
  });
  const plugins = pluginSource([
    { id: 'owner', phase: 'ready', name: 'Owner', contribution, generation: owner.generation },
  ]);
  const here =
    kind === 'detail'
      ? route
      : { plugin: 'owner', contribution: 'landing', params: { connection: 'west' } };
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: STATE_VERSION,
      active: 'T',
      tabs: [{ id: 'T', pinned: false, route: here, history: { entries: [here], index: 0 } }],
    },
  });
  const session = openSession(memoryStorage(text).storage, text);
  let tabs!: TabsStore;
  let listed = 'west';
  // The host's list names the connection as the page's lane does: the heading the host draws for an overview is the list's name (LH3b), so the two say one name, as they do on a host.
  const nameOf = (key: string) =>
    key === 'west' ? (lane.find((face) => face.role === 'connection')?.text ?? key) : key;
  const connectionEvents = new Set<() => void>();
  const changeConnection = (key: string) => {
    act(() => {
      listed = key;
      connectionEvents.forEach((fn) => {
        fn();
      });
    });
  };

  render(
    <MenuHost>
      <ExtensionAuthorityContext.Provider value={authority}>
        <PluginHost
          plugins={plugins}
          inventory="ready"
          link={NO_ROUTE}
          onRetry={vi.fn()}
          onRetryInventory={vi.fn()}
          graph={graph}
          terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }}
          session={{
            ...session,
            attach: (parts) => {
              tabs = parts.tabs as TabsStore;
              return session.attach(parts);
            },
          }}
          connections={{
            ...unusedVerbs,
            states: async () => ({
              owner: [{ connection: { id: listed, name: nameOf(listed) }, readiness: 'CONNECTED' }],
            }),
            start: async () => ({ status: 'CONNECTED' }),
            onSync: () => () => undefined,
            onStatus: (notify) => {
              connectionEvents.add(notify);
              return () => {
                connectionEvents.delete(notify);
              };
            },
          }}
        />
      </ExtensionAuthorityContext.Provider>
    </MenuHost>,
  );
  await (kind === 'detail'
    ? screen.findByRole('tab', { name: 'Peer panel (peer/inspect)' })
    : screen.findByRole('heading', { name: 'Usage' }));
  // The page says which object it is, or stops saying it, while it stays ready.
  const name = (next: boolean) => {
    named = next;
    set({ ...source });
  };

  return { tabs, set, name, authority, changeConnection, notices: () => notices, plugins };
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
function assetRead(
  text: string | Promise<string>,
  cancel: () => Promise<void> = async () => undefined,
): PromiseLike<string> & { cancel(): Promise<void> } {
  return Object.assign(Promise.resolve(text), { cancel });
}

// The window's keyboard bindings are the host's settings, read over the network; these tests count the calls the window makes, so the store is one in memory.
beforeEach(async () => {
  provideKeymapBindings(window, (await memoryBindings()).bindings);
});

afterEach(() => {
  provideKeymapBindings(window, undefined);
});

beforeEach(() => {
  network.mockClear();
  confirmation.mockReset();
  vi.spyOn(PluginManager, 'ReadExtensionAsset').mockImplementation(readAsset);
  readAsset
    .mockReset()
    .mockImplementation((_id, _generation, role) =>
      assetRead(role === 'features' ? features : views),
    );
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  expect(network).not.toHaveBeenCalled();
});

it("asks a card at the owner's outlet again when the person presses Refresh", async () => {
  let asks = 0;
  vi.stubGlobal('__asked', () => ++asks);
  const counted = features.replace(
    "String(p.used)+'/'+String(p.capacity)",
    'String(globalThis.__asked())',
  );
  readAsset.mockImplementation((_id, _generation, role) =>
    assetRead(role === 'features' ? counted : views),
  );
  await mount(view('first', scope, true));
  await screen.findByText('1');
  fireEvent.click(screen.getByRole('button', { name: /^Refresh / }));
  expect(await screen.findByText('2')).toBeVisible();
});

it('gives a view on the page of a resource that resource as an anchor of its graph', async () => {
  // oxlint-disable-next-line typescript/promise-function-async -- a stand-in for a Wails call answers a promise that has a `cancel` of its own
  const never = () =>
    Object.assign(new Promise<never>(() => undefined), { cancel: () => undefined });
  const recorded = { phase: 'loading', weakLinks: false } satisfies Partial<
    ReturnType<GraphSource['recorded']['getSnapshot']>
  >;
  const graphs: unknown[] = [];
  vi.stubGlobal('__graphs', graphs);
  const mounted = await mount(view(), 'detail', peer, [], {
    reads: new Proxy({}, { get: () => never }) as GraphSource['reads'],
    authority: { resolve: never },
    catalog: never,
    refreshLinks: never,
    recorded: {
      subscribe: () => () => undefined,
      getSnapshot: () => recorded as ReturnType<GraphSource['recorded']['getSnapshot']>,
      markNoticed: never,
    },
    offered: () => true,
  });

  fireEvent.click(tab('Peer panel (peer/inspect)'));

  expect(
    await screen.findByRole('button', {
      name: 'Inspect {"input":{"tag":"enabled"},"graph":{},"anchor":{"anchor":"page"}}',
    }),
  ).toBeVisible();

  // The page reads its object again: the view is drawn again with the graph it had.
  const renders = graphs.length;
  mounted.set(ready(view('first', { ...scope, tag: 'other' })));
  await waitFor(() => {
    expect(graphs.length).toBeGreaterThan(renders);
  });
  expect(new Set(graphs).size).toBe(1);
});

it('offers on the page of a resource what opens its links, read for the contributor from that resource', async () => {
  const linking: ExtensionSource = {
    ...peer,
    generation: 'peer-linking',
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'peer',
      points: [],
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
  const nodes = ['w1', 'w2', 'w3', 'w4', 'w5', 'w6'].map((id) => ({
    resource: { ...widget, reference: { address: { ...widget.reference.address, id } } },
  }));
  contribution.mockImplementation(async () => ({
    asks: [{ id: '0', linked: 'yes', nodes, truncated: false }],
  }));
  // oxlint-disable-next-line typescript/promise-function-async -- a stand-in for a Wails call answers a promise that has a `cancel` of its own
  const never = () =>
    Object.assign(new Promise<never>(() => undefined), { cancel: () => undefined });
  const recorded = { phase: 'loading', weakLinks: false } satisfies Partial<
    ReturnType<GraphSource['recorded']['getSnapshot']>
  >;
  await mount(view(), 'detail', linking, [], {
    reads: new Proxy({}, { get: () => never }) as GraphSource['reads'],
    authority: { resolve: never },
    catalog: never,
    refreshLinks: never,
    recorded: {
      subscribe: () => () => undefined,
      getSnapshot: () => recorded as ReturnType<GraphSource['recorded']['getSnapshot']>,
      markNoticed: never,
    },
    offered: () => true,
  });
  contribution.mockClear();

  // Another tab of the page is on screen.
  fireEvent.click(tab('Activity'));
  const user = userEvent.setup();
  await user.click(screen.getByRole('button', { name: 'More actions for wheel' }));
  expect(contribution).not.toHaveBeenCalled();
  act(() => {
    screen.getByRole('menuitem', { name: 'Open linked' }).focus();
  });
  await user.keyboard('{ArrowRight}');

  // The window has no page for another plugin's resource here, and says so.
  expect(await screen.findByRole('menuitem', { name: 'Open w1' })).toHaveAttribute(
    'data-ov-tip',
    'No page shows it.',
  );
  expect(contribution).toHaveBeenCalledWith(
    'peer',
    { pluginID: 'owner', route: { connection: 'west' }, reference: OBJECT },
    { asks: [{ id: '0', kinds: ['widgets'] }] },
  );
  // The header's own items are there once.
  expect(screen.getAllByRole('menuitem', { name: 'Copy name' })).toHaveLength(1);

  // The rest are on this page: its Overview is selected, and the focus is on the Relationships section.
  await user.click(screen.getByRole('menuitem', { name: '+1 more' }));

  await waitFor(() => {
    expect(tab('Overview')).toHaveAttribute('aria-selected', 'true');
    expect(document.activeElement).toBe(
      document.querySelector('[data-detail-section="host/relationships"]'),
    );
  });
});

it('draws a row of a contributed view as a link once the plugin that shows it is there', async () => {
  const rows = `System.register(['react','react/jsx-runtime','@omniviewdev/kit'],function(ex){var memo,jsx,Link;return {setters:[function(m){memo=m.memo;},function(m){jsx=m.jsx;},function(m){Link=m.Link;}],execute:function(){
    var Row=memo(function Row(p){return jsx('li',{children:jsx(Link,{to:{linked:p.handle},children:p.name})});});
    ex('inspect',function Inspect(){return null;});
    ex('notes',function Notes(p){return jsx('ul',{children:(p.linked.state==='ready'?p.linked.rows:[]).map(function(row){return jsx(Row,{handle:row.handle,name:row.displayName},row.handle);})});});
  }};});`;
  readAsset.mockImplementation((_id, _generation, role) =>
    assetRead(role === 'features' ? features : rows),
  );
  const mounted = await mount();
  const elsewhere = {
    plugin: 'widgetry',
    connection: 'west',
    reference: { address: { provider: 'acme', type: 'items', scope: [], id: 'second' } },
  };
  const row = {
    relationship: 'uses',
    sense: 'outgoing' as const,
    plugin: 'widgetry',
    type: 'widgets',
    connectionLabel: 'West',
    name: 'second',
    displayName: 'second',
    handle: 'h1',
  };
  const answer = {
    state: 'ready' as const,
    asks: new Map([
      [
        askId(['widgets'], undefined, false),
        {
          linked: 'yes' as const,
          rows: [row],
          targets: new Map([['h1', elsewhere]]),
          truncated: false,
          coverage: {
            partial: false,
            unobserved: [],
            unobservedTotal: 0,
            historyStart: '',
            beforeHistoryStart: false,
            skipped: [],
          },
        },
      ],
    ]),
  };
  vi.spyOn(mounted.authority, 'linkedOf').mockReturnValue(answer);

  fireEvent.click(tab('Peer panel (peer/notes)'));
  expect(await screen.findByRole('img', { name: 'Link: No page shows it.' })).toBeInTheDocument();

  const [owned] = mounted.plugins.getSnapshot();
  act(() => {
    mounted.plugins.set([owned, { ...owned, id: 'widgetry', name: 'Widgetry' }]);
  });

  // The row is of a plugin other than the view's own: it is a link with no address, so that the view's document names no connection, and a press opens its page.
  expect(await screen.findByRole('link', { name: 'second' })).toHaveAttribute('href', '#');
});

/** A window that reads links and whose reads never answer: a contributor that is being read for stays loading. */
function silentGraph(): GraphSource {
  // oxlint-disable-next-line typescript/promise-function-async -- a stand-in for a Wails call answers a promise that has a `cancel` of its own
  const never = () =>
    Object.assign(new Promise<never>(() => undefined), { cancel: () => undefined });
  const recorded = { phase: 'loading', weakLinks: false } satisfies Partial<
    ReturnType<GraphSource['recorded']['getSnapshot']>
  >;
  return {
    reads: new Proxy({}, { get: () => never }) as GraphSource['reads'],
    authority: { resolve: never },
    catalog: never,
    refreshLinks: never,
    recorded: {
      subscribe: () => () => undefined,
      getSnapshot: () => recorded as ReturnType<GraphSource['recorded']['getSnapshot']>,
      markNoticed: never,
    },
    offered: () => true,
  };
}

it('tells a contributor that nothing will answer once a page that stays ready names its resource no longer', async () => {
  const mounted = await mount(view(), 'detail', peer, [], silentGraph());
  fireEvent.click(tab('Peer panel (peer/notes)'));
  expect(await screen.findByText('Peer notes: loading')).toBeVisible();

  mounted.name(false);

  expect(await screen.findByText('Peer notes: unavailable')).toBeVisible();
});

it('reads for a contributor once a page that stays ready names a resource it had not', async () => {
  const mounted = await mount(view(), 'detail', peer, [], silentGraph(), false);
  fireEvent.click(tab('Peer panel (peer/notes)'));
  expect(await screen.findByText('Peer notes: unavailable')).toBeVisible();

  mounted.name(true);

  expect(await screen.findByText('Peer notes: loading')).toBeVisible();
});

it('lists ordered rich tabs without code, avoids owner IDs and mounts only on selection inside the existing document', async () => {
  const { tabs, authority } = await mount();
  const strip = screen.getByRole('tablist', { name: 'Item sections' });
  const faces = within(strip).getAllByRole('tab');
  expect(faces.map((f) => f.textContent)).toEqual([
    'Overview',
    'Activity',
    'Owner reserved',
    'Peer panel (peer/inspect)',
    'Peer panel (peer/notes)',
  ]);
  expect(new Set(faces.map((f) => f.id)).size).toBe(faces.length);
  act(() => {
    faces[3].focus();
  });
  expect(readAsset).not.toHaveBeenCalled();
  const activity = tab('Activity');
  fireEvent.click(activity);
  const ownerState = tabs.getSnapshot().tabs.T;
  fireEvent.keyDown(activity, { key: 'End' });
  // Nothing will read links for this page (it names no resource, in a window with no graph): the contributor is told so and does not wait.
  expect(await screen.findByText('Peer notes: unavailable')).toBeVisible();
  fireEvent.keyDown(faces[4], { key: 'ArrowLeft' });
  const button = await screen.findByRole('button', {
    name: 'Inspect {"input":{"tag":"enabled"},"graph":{}}',
  });
  expect(
    within(screen.getByRole('tabpanel', { name: 'Peer panel (peer/inspect)' })).getByRole('button'),
  ).toBe(button);
  act(() => {
    button.focus();
  });
  const late: ExtensionSource = {
    id: 'zeta',
    generation: 'z',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'zeta',
      points: [],
      offers: [{ ...vp, id: 'late', label: 'Late panel', requests: [] }],
      bindings: [{ offer: 'late', target: 'owner/panels' }],
    }),
  };
  await act(async () => {
    await authority.replaceSources([late, peer, owner]);
  });
  expect(tab('Late panel')).toBeVisible();
  act(() => {
    authority.retireSource('zeta');
  });
  expect(screen.queryByRole('tab', { name: /zeta\/late/ })).toBeNull();
  expect(tab('Peer panel (peer/inspect)')).toBe(faces[3]);
  expect(button).toHaveFocus();
  const after = tabs.getSnapshot().tabs.T;
  expect(after.location).toBe(ownerState.location);
  expect(after.history).toBe(ownerState.history);
  expect(after.pageState).toBe(ownerState.pageState);
  act(() => {
    authority.retireSource('peer');
  });
  expect(activity).toHaveAttribute('aria-selected', 'true');
  expect(activity).toHaveFocus();
  await act(async () => {
    await authority.replaceSources([peer, owner]);
  });
  expect(activity).toHaveAttribute('aria-selected', 'true');
  expect(screen.queryByText(/^Inspect /)).toBeNull();
});

it('rejects hidden, retained, malformed and replacement contexts without reselecting a returning offer', async () => {
  const { set, authority } = await mount();
  const select = detailMenuTarget(authority, origin, 'owner/panels', 'peer/inspect');
  expect(select).toBeDefined();
  expect(
    detailMenuTarget(authority, { ...origin, connection: 'east' }, 'owner/panels', 'peer/inspect'),
  ).toBeUndefined();
  expect(
    detailMenuTarget(
      authority,
      { ...origin, route: { page: 'item', params: { name: 'other' } } },
      'owner/panels',
      'peer/inspect',
    ),
  ).toBeUndefined();
  expect(
    detailMenuTarget(
      authority,
      { ...origin, route: { page: 'item', params: { name: 'wheel', region: 'elsewhere' } } },
      'owner/panels',
      'peer/inspect',
    ),
  ).toBeUndefined();
  expect(
    detailMenuTarget(
      authority,
      { ...origin, route: { page: 'item', params: { name: 'wheel', container: 'private' } } },
      'owner/panels',
      'peer/inspect',
    ),
  ).toBeDefined();
  expect(select!(() => false)).toBe(false);
  act(() => {
    select!();
  });
  expect(await screen.findByText(/^Inspect /)).toBeVisible();
  set(ready(view('second')));
  expect(tab('Overview')).toHaveAttribute('aria-selected', 'true');
  expect(select!()).toBe(false);
  set(ready(view('second', {})));
  expect(tab('Peer panel')).toBeVisible();
  expect(screen.queryByRole('tab', { name: /peer\/inspect/ })).toBeNull();
  for (const next of [
    { ...ready(view()), state: { kind: 'failed' } },
    { ...ready(view()), refreshing: true },
    ready(view('x'.repeat(257))),
  ] as const) {
    set(next);
    expect(screen.queryByRole('tab', { name: /Peer panel/ })).toBeNull();
    expect(screen.getByRole('heading', { name: 'Owner facts' })).toBeVisible();
  }

  set(ready(view()));
  Object.defineProperty(document, 'hidden', { configurable: true, value: true });
  try {
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    // Nothing is chosen for a window that is hidden; what stands on it stays.
    expect(screen.getAllByRole('tab', { name: /Peer panel/ })).toHaveLength(2);
    expect(detailMenuTarget(authority, origin, 'owner/panels', 'peer/inspect')).toBeUndefined();
  } finally {
    Reflect.deleteProperty(document, 'hidden');
  }

  act(() => {
    document.dispatchEvent(new Event('visibilitychange'));
  });
  expect(tab('Overview')).toHaveAttribute('aria-selected', 'true');
});

it('keeps a contributor\u2019s chosen tab and what it drew while the window is hidden, with no demand, also over news of the object', async () => {
  const { set, authority } = await mount();
  act(() => {
    detailMenuTarget(authority, origin, 'owner/panels', 'peer/inspect')!();
  });
  const body = await screen.findByText(/^Inspect /);
  const began = vi.spyOn(authority, 'beginDemand');
  const ended = vi.spyOn(authority, 'endDemand');
  const see = (hidden: boolean) => {
    Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
  };

  try {
    see(true);
    expect(ended).toHaveBeenCalled();
    expect(body).not.toBeVisible();
    set(ready(view()));
    expect(began).not.toHaveBeenCalled();
    expect(body.isConnected).toBe(true);
    see(false);
    await vi.waitFor(() => expect(body).toBeVisible());
    expect(screen.getByText(/^Inspect /)).toBe(body);
    expect(
      within(screen.getByRole('tablist', { name: 'Item sections' })).getByRole('tab', {
        selected: true,
      }),
    ).toHaveAccessibleName(/inspect/i);
    // The strip is still what a menu or a link opens a tab of.
    expect(detailMenuTarget(authority, origin, 'owner/panels', 'peer/inspect')).toBeDefined();
  } finally {
    Reflect.deleteProperty(document, 'hidden');
  }
});

it('keeps the chosen tab of a plugin that is updated while the window is hidden', async () => {
  const { authority } = await mount();
  act(() => {
    detailMenuTarget(authority, origin, 'owner/panels', 'peer/inspect')!();
  });
  await screen.findByText(/^Inspect /);
  const see = (hidden: boolean) => {
    Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
  };

  try {
    await act(async () => {
      authority.setUpdating(peer.id, true);
      authority.retireSource(peer.id);
      authority.setListed([owner.id]);
    });
    see(true);
    await act(async () =>
      authority.replaceSources([owner, { ...peer, generation: 'peer-updated' }]),
    );
    act(() => {
      authority.setUpdating(peer.id, false);
    });
    see(false);
    expect(await newBuild(/^Inspect /)).toBeVisible();
    expect(
      within(screen.getByRole('tablist', { name: 'Item sections' })).getByRole('tab', {
        selected: true,
      }),
    ).toHaveAccessibleName(/inspect/i);
  } finally {
    Reflect.deleteProperty(document, 'hidden');
  }
});

it('puts only the first section after owner sections and says that a repeated outlet was ignored', async () => {
  const warning = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  await mount(view('first', scope, 'duplicate'));
  expect(await screen.findByText('0/3')).toBeVisible();
  expect(screen.queryByText('9/10')).toBeNull();
  expect(warning.mock.calls).toEqual([
    ['[extensions] Ignored repeated Overview outlet owner/facts.'],
  ]);
  warning.mockRestore();
  const ownerHeading = screen.getByRole('heading', { name: 'Owner facts' });
  const usage = screen.getByRole('heading', { name: 'Usage' });
  expect(
    ownerHeading.compareDocumentPosition(usage) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
});

it('marks each place a detail page places, for the overlay of the places plugins extend: the strip, the Overview and the header menu\u2019s trigger', async () => {
  await mount(view('first', scope, true));
  expect(
    screen.getByRole('tablist', { name: 'Item sections' }).closest('[data-extension-slot]'),
  ).toHaveAttribute('data-extension-slot', 'owner/panels');
  expect(screen.getByRole('tabpanel', { name: 'Overview' })).toHaveAttribute(
    'data-extension-slot',
    'owner/facts',
  );
  expect(screen.getByRole('button', { name: 'More actions for wheel' })).toHaveAttribute(
    'data-extension-slot',
    'owner/actions',
  );
  await userEvent.setup().click(tab('Peer panel (peer/inspect)'));
  expect(screen.getByRole('tabpanel', { name: 'Peer panel (peer/inspect)' })).not.toHaveAttribute(
    'data-extension-slot',
  );
});

const trigger = () => screen.getByRole('button', { name: 'More actions for wheel' });
/** What the open menu draws, in order, by the labels of its items. */
const drawn = () =>
  within(screen.getByRole('menu'))
    .getAllByRole('menuitem')
    .map((item) => item.getAttribute('aria-label'));
/** What the window was told, as the contributor's notices: who said it, under which title, in which words. */
const told = (store: NoticesStore) =>
  store.selectors
    .recent()
    .map((record) => [record.source, record.title, record.text, record.severity]);

it("adds the contributor's items to the owner's header menu after its own, by mouse and by keyboard, and tells information as its notice", async () => {
  const { notices } = await mount();
  const user = userEvent.setup();
  await user.click(trigger());
  expect(drawn()).toEqual(['Copy name', 'Describe item', 'Show inspection']);
  expect(readAsset).not.toHaveBeenCalled();
  await user.keyboard('{Escape}');
  expect(trigger()).toHaveFocus();
  await user.keyboard('{ArrowDown}{ArrowDown}{Enter}');
  await waitFor(() => {
    expect(told(notices())).toEqual([['peer', 'Describe item · wheel', 'About enabled', 'info']]);
  });
  expect(trigger()).toHaveFocus();
  expect(screen.queryByRole('menu')).toBeNull();
});

it('shows at most three items of one contributor in the owner’s header menu, so that another contributor’s are never hidden behind them', async () => {
  // `aaa` sorts first and offers five information items. The limit is the authority's: the shared menu helper asks `eligible` and adds no cap of its own.
  const ids = ['a', 'b', 'c', 'd', 'e'];
  const crowd: ExtensionSource = {
    id: 'aaa',
    generation: 'aaa-life',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'aaa',
      points: [],
      offers: ids.map((id) => ({
        ...mp,
        id,
        label: `Item ${id}`,
        requests: [],
        action: { kind: 'info' },
      })),
      bindings: ids.map((id) => ({ target: 'owner/actions', offer: id })),
    }),
  };
  const { authority } = await mount();
  await act(async () => {
    await authority.replaceSources([crowd, peer, owner]);
  });
  const user = userEvent.setup();
  await user.click(trigger());
  expect(drawn()).toEqual([
    'Copy name',
    'Item a',
    'Item b',
    'Item c',
    'Describe item',
    'Show inspection',
  ]);
});

it('closes an open header menu with the window, whose page stays', async () => {
  await mount();
  const user = userEvent.setup();
  await user.click(trigger());
  expect(screen.getByRole('menu')).toBeVisible();
  try {
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    act(() => {
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(screen.queryByRole('menuitem', { name: 'Show inspection' })).toBeNull();
    expect(screen.getByRole('heading', { name: 'Owner facts' })).toBeInTheDocument();
  } finally {
    Reflect.deleteProperty(document, 'hidden');
  }
});

it('opens an independent destination from the header menu, and leaves out an item whose destination is not there', async () => {
  const { set } = await mount();
  const user = userEvent.setup();
  // Other facts for the tabs make the destination ineligible and leave the menu its item: withdrawing the offer itself would make the decoder refuse the contributor, whose item names it.
  set(ready({ ...view(), tabOutlet: { point: 'panels', context: { tag: 'other' } } }));
  await user.click(trigger());
  expect(drawn()).toEqual(['Copy name', 'Describe item']);
  await user.keyboard('{Escape}');
  set(ready(view()));
  await user.click(trigger());
  await user.click(screen.getByRole('menuitem', { name: 'Show inspection' }));
  expect(await screen.findByText(/^Inspect /)).toBeVisible();
  expect(screen.getByRole('tabpanel', { name: /peer\/inspect/ })).toHaveFocus();
});

it('lets a closing detail sheet restore its opener before falling back to the section tab', async () => {
  const view = (open: boolean, available: boolean) => (
    <DetailFocus id="record" selected="overview">
      <button type="button" id="record-tab-overview">
        Overview
      </button>
      <div id="record-panel">
        {available && <button type="button">Open shell</button>}
        {open && (
          <Sheet title="Confirm" onClose={() => undefined}>
            <button type="button">Cancel</button>
          </Sheet>
        )}
      </div>
    </DetailFocus>
  );
  const page = render(view(false, true));
  const opener = screen.getByText('Open shell');
  opener.focus();
  for (const available of [true, false]) {
    page.rerender(view(true, true));
    screen.getByText('Cancel').focus();
    page.rerender(view(false, available));
    await Promise.resolve();
    expect(available ? opener : screen.getByText('Overview')).toHaveFocus();
  }
});

it('dismisses an open header menu when a contributor is withdrawn, and gives the focus back to its trigger', async () => {
  const { authority } = await mount();
  const user = userEvent.setup();
  await user.click(trigger());
  await user.keyboard('{ArrowDown}');
  expect(document.activeElement?.closest('[role="menu"]')).not.toBeNull();
  act(() => {
    authority.retireSource('peer');
  });
  expect(screen.queryByRole('menu')).toBeNull();
  await waitFor(() => {
    expect(trigger()).toHaveFocus();
  });
  await user.click(trigger());
  expect(drawn()).toEqual(['Copy name']);
});

it('ends an open header menu with the object it was opened for', async () => {
  const { set } = await mount();
  const user = userEvent.setup();
  await user.click(trigger());
  expect(drawn()).toContain('Describe item');
  set(ready(view('replacement')));
  expect(screen.queryByRole('menu')).toBeNull();
  await user.click(trigger());
  expect(drawn()).toEqual(['Copy name', 'Describe item', 'Show inspection']);
});

it('keeps one opening at a time: opening the menu again ends the information that is still being read', async () => {
  const { notices } = await mount();
  const read = Promise.withResolvers<string>();
  readAsset.mockReturnValueOnce(assetRead(read.promise));
  const user = userEvent.setup();
  await user.click(trigger());
  await user.click(screen.getByRole('menuitem', { name: 'Describe item' }));
  await waitFor(() => {
    expect(readAsset).toHaveBeenCalledTimes(1);
  });
  await user.click(trigger());
  await user.keyboard('{Escape}');
  await act(async () => {
    read.resolve(features);
  });
  expect(told(notices())).toEqual([]);
});

it('ends the information still being read when the owner changes the facts it was chosen for, and tells nothing', async () => {
  const { set, notices } = await mount();
  const read = Promise.withResolvers<string>();
  readAsset.mockReturnValueOnce(assetRead(read.promise));
  const user = userEvent.setup();
  await user.click(trigger());
  await user.click(screen.getByRole('menuitem', { name: 'Describe item' }));
  await waitFor(() => {
    expect(readAsset).toHaveBeenCalledTimes(1);
  });
  set(ready(view('first', { tag: 'changed' })));
  await act(async () => {
    read.resolve(features);
  });
  expect(told(notices())).toEqual([]);
});

it("draws the ⋯ for the contributor's items alone when the owner has none of its own, on the page of a connection, and takes it away and brings it back with them", async () => {
  const { authority } = await mount(
    { ...view('connection', scope, true), commands: undefined },
    'overview',
  );
  const more = () => screen.queryByRole('button', { name: /^More actions for / });
  await waitFor(() => {
    expect(more()).not.toBeNull();
  });
  const user = userEvent.setup();
  await user.click(more()!);
  expect(drawn()).toEqual(['Describe item']);
  await user.keyboard('{Escape}');
  act(() => {
    authority.retireSource('peer');
  });
  expect(more()).toBeNull();
  await act(async () => {
    await authority.replaceSources([peer, owner]);
  });
  await waitFor(() => {
    expect(more()).not.toBeNull();
  });
});

it('draws the ⋯ for an item that opens a tab and nothing else once the strip it opens in is there, and none for an item that has nowhere to go', async () => {
  const alone = without(peer, ['describe']);
  await mount({ ...view(), commands: undefined }, 'detail', alone);
  const user = userEvent.setup();
  await user.click(await screen.findByRole('button', { name: 'More actions for wheel' }));
  expect(drawn()).toEqual(['Show inspection']);
  await user.keyboard('{Escape}');
  cleanup();
  await mount({ ...view('connection', scope, true), commands: undefined }, 'overview', alone);
  await act(async () => Promise.resolve());
  expect(screen.queryByRole('button', { name: /^More actions for / })).toBeNull();
});

it('leaves out what a person turned off and draws it again when they turn it on: a tab, a card and a menu item, with the siblings and the owner\u2019s page as they were, and no reload', async () => {
  const { authority, tabs } = await mount(view('first', scope, true));
  const strip = screen.getByRole('tablist', { name: 'Item sections' });
  const names = () =>
    within(strip)
      .getAllByRole('tab')
      .map((face) => face.textContent);
  const everything = [
    'Overview',
    'Activity',
    'Owner reserved',
    'Peer panel (peer/inspect)',
    'Peer panel (peer/notes)',
  ];
  const user = userEvent.setup();
  const menu = async () => {
    await user.click(trigger());
    const items = drawn();
    await user.keyboard('{Escape}');
    return items;
  };

  expect(names()).toEqual(everything);
  expect(await screen.findByRole('heading', { name: 'Usage' })).toBeVisible();
  expect(await menu()).toEqual(['Copy name', 'Describe item', 'Show inspection']);
  const page = tabs.getSnapshot().tabs.T;

  // One offer of each kind is off: the siblings of each stay. The tab that is left has no other of its name, so it is not told apart by its offer.
  act(() => {
    authority.setSwitches({
      enabled: true,
      disabled: new Set(['peer/notes', 'peer/usage', 'peer/describe']),
    });
  });
  expect(names()).toEqual([...everything.slice(0, 3), 'Peer panel']);
  expect(screen.queryByRole('heading', { name: 'Usage' })).toBeNull();
  expect(await menu()).toEqual(['Copy name', 'Show inspection']);

  // Every extension is off: the owner's page is what it is with no contributor.
  act(() => {
    authority.setSwitches({ enabled: false, disabled: new Set(['peer/notes']) });
  });
  expect(names()).toEqual(everything.slice(0, 3));
  expect(screen.getByRole('heading', { name: 'Owner facts' })).toBeVisible();
  expect(await menu()).toEqual(['Copy name']);

  act(() => {
    authority.setSwitches({ enabled: true, disabled: new Set() });
  });
  await waitFor(() => {
    expect(names()).toEqual(everything);
  });
  expect(await screen.findByRole('heading', { name: 'Usage' })).toBeVisible();
  expect(await menu()).toEqual(['Copy name', 'Describe item', 'Show inspection']);
  const after = tabs.getSnapshot().tabs.T;
  expect([after.location, after.history]).toEqual([page.location, page.history]);
});

it('takes a mounted tab away when its offer is turned off, and does not select it again when it is turned on', async () => {
  const { authority } = await mount();
  fireEvent.click(tab('Peer panel (peer/notes)'));
  expect(await screen.findByText('Peer notes: unavailable')).toBeVisible();
  act(() => {
    authority.setSwitches({ enabled: true, disabled: new Set(['peer/notes']) });
  });
  expect(screen.queryByText(/^Peer notes/)).toBeNull();
  expect(screen.queryByRole('tab', { name: 'Peer panel (peer/notes)' })).toBeNull();
  act(() => {
    authority.setSwitches({ enabled: true, disabled: new Set() });
  });
  expect(await screen.findByRole('tab', { name: 'Peer panel (peer/notes)' })).toHaveAttribute(
    'aria-selected',
    'false',
  );
  expect(screen.queryByText(/^Peer notes/)).toBeNull();
});

it('caps visible cards across points in owner order without displacing surviving cards or owner content', async () => {
  const { authority, set } = await mount();
  const target = 'owner/a-facts';
  const others: ExtensionSource[] = ['z', 'y', 'x', 'w'].map((id) => ({
    id,
    generation: 'extra',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id,
      points: [],
      offers: [{ ...sp, id: 'fact', label: 'Extra', requests: [] }],
      bindings: [{ offer: 'fact', target }],
    }),
  }));
  await act(async () => {
    await authority.replaceSources([...others, peer, owner]);
  });
  readAsset.mockImplementation((id, _generation, role) =>
    assetRead(
      id === 'peer'
        ? role === 'features'
          ? features
          : views
        : `System.register([],function(ex){return {execute:function(){ex('fact',function(){return ${id === 'w' ? "{label:'Bad',value:13}" : `{label:'Observed',value:'Answer ${id}'}`};});}};});`,
    ),
  );
  const normal = view();
  const main = normal.tabs.main;
  if (main.kind !== 'overview') {
    throw new Error('Expected owner Overview');
  }

  const ownerHeading = screen.getByRole('heading', { name: 'Owner facts' });
  set(
    ready({
      ...normal,
      tabs: {
        ...normal.tabs,
        main: {
          ...main,
          outlets: [
            { point: 'facts', context: { used: 0, capacity: 3 } },
            { point: 'a-facts', context: {} },
          ],
        },
      },
    }),
  );
  expect(await screen.findByText('Answer y')).toBeVisible();
  await waitFor(() => {
    expect(screen.getByRole('status', { name: 'Extra (w/fact)' })).toHaveTextContent(
      'Information unavailable.',
    );
  });
  // The reason and what tries again stand apart.
  expect(screen.getByRole('status', { name: 'Extra (w/fact)' }).parentElement).toHaveTextContent(
    'Information unavailable. Retry',
  );
  const headings = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent);
  expect(headings.slice(headings.indexOf('Owner facts'))).toEqual([
    'Owner facts',
    'Usage',
    'Extra (w/fact)',
    'Extra (x/fact)',
    'Extra (y/fact)',
  ]);
  expect(readAsset.mock.calls.some(([id]) => id === 'z')).toBe(false);
  const survivor = await screen.findByText('Answer x');
  await act(async () => {
    await authority.replaceSources([...others.filter((p) => p.id !== 'w'), peer, owner]);
  });
  expect(await screen.findByText('Answer z')).toBeVisible();
  expect(screen.getByText('Answer x')).toBe(survivor);
  expect(screen.getByRole('heading', { name: 'Owner facts' })).toBe(ownerHeading);
});

it.each(['success', 'failure'])(
  'retires an in-flight info choice across A → B → A and fences late %s',
  async (outcome) => {
    const { set, notices } = await mount();
    const read = Promise.withResolvers<string>();
    const cancel = vi.fn(async () => undefined);
    readAsset.mockReturnValueOnce(assetRead(read.promise, cancel));
    const user = userEvent.setup();
    await user.click(trigger());
    await user.click(screen.getByRole('menuitem', { name: 'Describe item' }));
    await waitFor(() => {
      expect(readAsset).toHaveBeenCalledTimes(1);
    });
    set(ready(view('other')));
    set(ready(view()));
    await act(async () => {
      if (outcome === 'success') {
        read.resolve(features);
      } else {
        read.reject(new Error('Private failure'));
      }
    });
    expect(cancel).toHaveBeenCalled();
    expect(told(notices())).toEqual([]);
    expect(screen.queryByText(/About enabled|Private failure|Information unavailable/)).toBeNull();
    expect(readAsset).toHaveBeenCalledTimes(1);
  },
);

it('refreshes an admitted selection on changed effective facts without retaining old Body state', async () => {
  const { set } = await mount();
  const face = tab('Peer panel (peer/inspect)');
  fireEvent.click(face);
  const before = await screen.findByRole('button', {
    name: 'Inspect {"input":{"tag":"enabled"},"graph":{}}',
  });
  set(ready(view('first', { tag: 'enabled', note: 'new' })));
  const updated = await screen.findByRole('button', { name: /^Inspect .*"note":"new"/ });
  expect(updated).not.toBe(before);
  expect(face).toHaveAttribute('aria-selected', 'true');
  set(ready(view('first', { tag: 'enabled', note: 'new' })));
  expect(screen.getByRole('button', { name: updated.textContent })).toBe(updated);
  expect(readAsset).toHaveBeenCalledTimes(1);
});

it('does not run adapter getters or let malformed, foreign or misplaced publications break owner commands', async () => {
  const { set } = await mount();
  const run = vi.fn();
  const base = {
    ...view(),
    commands: { primary: { id: 'owner-run', label: 'Owner command', onSelect: run } },
  };
  const trap = vi.fn(() => {
    throw new Error('Private adapter failure');
  });
  for (const adapter of [
    { point: 'peer/panels', context: scope },
    { point: 'actions', context: scope },
    { point: 'panels', context: scope, extra: true },
    Object.defineProperty({ point: 'panels' }, 'context', { enumerable: true, get: trap }),
  ]) {
    set(ready({ ...base, tabOutlet: adapter as NonNullable<DetailView['tabOutlet']> }));
    expect(screen.queryByRole('tab', { name: /Peer panel/ })).toBeNull();
  }

  set(ready(Object.defineProperty({ ...base }, 'tabOutlet', { enumerable: true, get: trap })));
  fireEvent.click(screen.getByRole('button', { name: 'Owner command' }));
  expect(run).toHaveBeenCalledOnce();
  expect(trap).not.toHaveBeenCalled();
  expect(readAsset).not.toHaveBeenCalled();
});

it('does not let unavailable openView destinations consume the visible menu quota or block a later info choice', async () => {
  const { authority, notices } = await mount();
  const closed = Array.from({ length: 12 }, (_, i) => ({
    ...mp,
    id: `closed${i}`,
    label: `Unreachable ${i}`,
    requests: [],
    action: { kind: 'openView', point: 'owner/panels', offer: 'missing' },
  }));
  const source: ExtensionSource = {
    id: 'aaa',
    generation: 'a',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'aaa',
      points: [],
      offers: [...closed, { ...vp, id: 'missing', label: 'Hidden destination', requests: ['tag'] }],
      bindings: [
        ...closed.map((o) => ({ offer: o.id, target: 'owner/actions' })),
        { offer: 'missing', target: 'owner/panels', when: [{ field: 'tag', equals: 'other' }] },
      ],
    }),
  };
  await act(async () => {
    await authority.replaceSources([source, peer, owner]);
  });
  expect(authority.point('owner/actions')).toHaveLength(14);
  const user = userEvent.setup();
  await user.click(trigger());
  expect(drawn()).toEqual(['Copy name', 'Describe item', 'Show inspection']);
  await user.click(screen.getByRole('menuitem', { name: 'Describe item' }));
  await waitFor(() => {
    expect(told(notices())).toEqual([['peer', 'Describe item · wheel', 'About enabled', 'info']]);
  });
  expect(readAsset.mock.calls.some(([id]) => id === 'aaa')).toBe(false);
});

it('notifies an open menu of actual detail membership changes and retires the old connection', async () => {
  const { set, changeConnection, authority } = await mount();
  const notify = vi.fn();
  const unsubscribe = subscribeDetailTarget(authority, notify);
  const choose = detailMenuTarget(authority, origin, 'owner/panels', 'peer/inspect')!;
  set(ready(view('first', { tag: 'enabled' })));
  await act(async () => Promise.resolve());
  expect(notify).not.toHaveBeenCalled();
  set(ready(view('first', {})));
  await waitFor(() => {
    expect(notify).toHaveBeenCalledTimes(1);
  });
  expect(choose()).toBe(false);
  set(ready(view()));
  fireEvent.click(tab('Peer panel (peer/inspect)'));
  expect(await screen.findByText(/^Inspect /)).toBeVisible();
  changeConnection('east');
  await waitFor(() => {
    expect(screen.getByText(/^Inspect /)).not.toBeVisible();
  });
  expect(detailMenuTarget(authority, origin, 'owner/panels', 'peer/inspect')).toBeUndefined();
  unsubscribe();
});

it('gives the focus to the selected tab when the tab that has it goes, also one that is not selected', async () => {
  const { authority } = await mount();
  act(() => {
    tab('Peer panel (peer/inspect)').focus();
  });
  expect(tab('Overview')).toHaveAttribute('aria-selected', 'true');
  act(() => {
    authority.retireSource('peer');
  });
  expect(screen.queryByRole('tab', { name: 'Peer panel (peer/inspect)' })).toBeNull();
  await waitFor(() => {
    expect(tab('Overview')).toHaveFocus();
  });
});

it("puts nothing of its own around the owner's tab, whose depth the frame's rules for a filling body count", async () => {
  await mount();
  const panel = () =>
    document.getElementById(
      screen
        .getByRole('tablist', { name: 'Item sections' })
        .querySelector('[aria-selected="true"]')!
        .getAttribute('aria-controls')!,
    )!;
  expect(panel().querySelector('[class*="through"]')).toBeNull();
  fireEvent.click(tab('Peer panel (peer/inspect)'));
  await screen.findByText(/^Inspect /);
  expect(panel().querySelector('[class*="through"]')).not.toBeNull();
  fireEvent.click(tab('Overview'));
  expect(panel().querySelector('[class*="through"]')).toBeNull();
});

it('draws a card for each outlet that one offer is bound to, each with what its outlet says', async () => {
  const twice = {
    ...peer,
    manifest: JSON.stringify({
      ...(JSON.parse(peer.manifest) as Record<string, unknown>),
      bindings: [...edges, { target: 'owner/a-facts', offer: 'usage' }],
    }),
  };
  const both = view('first', scope, true);
  const overview = both.tabs.main as unknown as { outlets: unknown[] };
  overview.outlets.push({ point: 'a-facts', context: { used: 9, capacity: 10 } });
  await mount(both, 'detail', twice);
  expect(await screen.findByText('0/3')).toBeVisible();
  expect(await screen.findByText('9/10')).toBeVisible();
});

it("draws the owner's outlet card with its words in every frame of the contributor's update", async () => {
  const { authority } = await mount(view('first', scope, true));
  await screen.findByText('0/3');
  // Where a picture lies on a place, the picture is what is seen of it.
  const read = () => {
    const seen = document.body.cloneNode(true) as Element;
    for (const picture of seen.querySelectorAll('[data-still]')) {
      picture.nextElementSibling?.remove();
    }

    return [...seen.querySelectorAll('[data-ov-part="section-card"]')]
      .map((card) => card.textContent)
      .join(' / ');
  };

  const frames = new Set([read()]);
  const observer = new MutationObserver(() => {
    frames.add(read());
  });
  observer.observe(document.body, {
    subtree: true,
    childList: true,
    characterData: true,
    attributes: true,
  });
  await act(async () => {
    authority.setUpdating('peer', true);
    await authority.replaceSources([owner]);
  });
  await act(async () => {
    await authority.replaceSources([{ ...peer, generation: 'peer-updated' }, owner]);
    authority.setUpdating('peer', false);
  });
  await waitFor(() => {
    expect(document.querySelector('[data-still]')).toBeNull();
  });
  observer.disconnect();
  expect([...frames]).toHaveLength(1);
});

it('keeps a contributed tab chosen over an update of its plugin, and draws the new build in it by itself', async () => {
  const { authority } = await mount();
  fireEvent.click(tab('Peer panel (peer/inspect)'));
  expect(await screen.findByText(/^Inspect /)).toBeVisible();
  act(() => {
    authority.setUpdating('peer', true);
    authority.retireSource('peer');
  });
  expect(tab('Peer panel (peer/inspect)')).toHaveAttribute('aria-selected', 'true');
  // The old build's view is gone, and what it drew stands as a picture that does nothing.
  expect(screen.queryByRole('button', { name: /^Inspect / })).toBeNull();
  expect(screen.getByText(/^Inspect /).closest('[data-still]')).not.toBeNull();
  expect(screen.queryByText('View unavailable')).toBeNull();
  await act(async () => authority.replaceSources([{ ...peer, generation: 'peer-updated' }, owner]));
  act(() => {
    authority.setUpdating('peer', false);
  });
  expect(await newBuild(/^Inspect /)).toBeVisible();
  expect(tab('Peer panel (peer/inspect)')).toHaveAttribute('aria-selected', 'true');
});

it('keeps a chosen tab chosen over a restart of a plugin whose conditions make its manifest take more steps to read', async () => {
  // One more offer of the same plugin, at a point of the host's own, under a condition on the resource's type.
  const conditional: ExtensionSource = {
    ...peer,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'peer',
      points: [],
      offers: [
        ...offers,
        {
          id: 'describe-item',
          label: 'Describe the item',
          kind: 'menu',
          protocol: 'host/resource-item@1',
          requests: [],
          action: { kind: 'info' },
        },
      ],
      bindings: [
        ...edges,
        {
          target: 'host/resource-item',
          offer: 'describe-item',
          when: [{ type: [{ provider: 'acme', type: 'items' }] }],
        },
      ],
    }),
  };
  const { authority } = await mount(view(), 'detail', conditional);
  fireEvent.click(tab('Peer panel (peer/inspect)'));
  expect(await screen.findByText(/^Inspect /)).toBeVisible();
  // The host's word of the restart comes first, and then a list with the new load: nothing said that an update was under way.
  act(() => {
    // The window's list as it stood: the plugin is enabled and ran with something to read.
    authority.setListed(['owner', 'peer']);
    authority.retireSource('peer');
  });
  await act(async () =>
    authority.replaceSources([{ ...conditional, generation: 'peer-restarted' }, owner]),
  );
  expect(await newBuild(/^Inspect /)).toBeVisible();
  expect(tab('Peer panel (peer/inspect)')).toHaveAttribute('aria-selected', 'true');
});

it('isolates one contributor load failure and preserves an independently installed sibling', async () => {
  const { authority } = await mount();
  const rival: ExtensionSource = {
    id: 'rival',
    generation: 'r',
    ordinaryReady: false,
    manifest: JSON.stringify({
      schemaVersion: 2,
      id: 'rival',
      points: [],
      offers: [{ ...vp, id: 'bad', label: 'Peer panel', requests: [] }],
      bindings: [{ offer: 'bad', target: 'owner/panels' }],
    }),
  };
  await act(async () => {
    await authority.replaceSources([rival, peer, owner]);
  });
  const ownerTab = tab('Overview');
  const sibling = tab('Peer panel (peer/inspect)');
  expect(readAsset).not.toHaveBeenCalled();
  readAsset.mockImplementationOnce(() =>
    assetRead(Promise.reject(new Error('Private contributor failure'))),
  );
  fireEvent.click(tab('Peer panel (rival/bad)'));
  expect(await screen.findByText('View unavailable', { selector: 'strong' })).toBeVisible();
  expect(screen.queryByText('Private contributor failure')).toBeNull();
  fireEvent.click(sibling);
  expect(await screen.findByText(/^Inspect /)).toBeVisible();
  expect(tab('Overview')).toBe(ownerTab);
  expect(tab('Peer panel (peer/inspect)')).toBe(sibling);
});

// A detail header serves three commands beside the standard item. The page and menu are live; the native consent reply and contributor code are held by the test.
const commandOffers = [
  { ...mp, id: 'run', label: 'Run it', requests: ['tag'], action: { kind: 'command' } },
  {
    ...mp,
    id: 'wipe',
    label: 'Wipe it',
    requests: ['tag'],
    action: {
      kind: 'command',
      confirm: {
        title: 'Wipe the cache',
        body: 'Everything it holds is lost.',
        verb: 'Wipe',
        destructive: true,
      },
    },
  },
  { ...mp, id: 'fail', label: 'Fail it', requests: [], action: { kind: 'command' } },
] as const;
const commander: ExtensionSource = {
  id: 'cmd',
  generation: 'cmd-life',
  ordinaryReady: false,
  manifest: JSON.stringify({
    schemaVersion: 2,
    id: 'cmd',
    points: [],
    offers: commandOffers,
    bindings: commandOffers.map((offer) => ({
      offer: offer.id,
      target: 'owner/actions',
      ...(offer.id === 'run' ? { when: [{ field: 'tag', equals: 'enabled' }] } : {}),
    })),
  }),
};
const commandCode = `System.register([],function(ex){return {execute:function(){
  ex('run',function(p,c){return __command('run',p,c);});
  ex('wipe',function(p,c){return __command('wipe',p,c);});
  ex('fail',function(p,c){return __command('fail',p,c);});
}};});`;
const command =
  vi.fn<
    (
      name: string,
      input: Readonly<Record<string, unknown>>,
      context: { readonly signal: AbortSignal },
    ) => unknown
  >();

async function mountCommander(kind: 'detail' | 'overview' = 'detail') {
  vi.stubGlobal('__command', command);
  command.mockReset().mockReturnValue({ ok: true });
  const mounted = await mount(
    kind === 'overview' ? view('connection', scope, true) : view(),
    kind,
    peer,
    kind === 'overview'
      ? [{ label: 'Connection', icon: 'server', text: 'West cluster', role: 'connection' }]
      : [],
  );
  readAsset.mockImplementation((id: string, _generation: string, role: string) =>
    assetRead(role === 'features' ? (id === 'cmd' ? commandCode : features) : views),
  );
  await act(async () => {
    await mounted.authority.replaceSources([peer, commander, owner]);
  });
  return mounted;
}

/** The held run of the next command: `gate` is what the contributor's code answers when the test lets it. */
function holding() {
  const gate = Promise.withResolvers<unknown>();
  command.mockReturnValueOnce(gate.promise);
  return gate;
}

const item = (name: string) => screen.getByRole('menuitem', { name });
const COMMAND_MENU = [
  'Copy name',
  'Fail it',
  'Run it',
  'Wipe it',
  'Describe item',
  'Show inspection',
];

it("runs a command chosen in the owner's header menu: the item says that it runs while it does, a menu opened meanwhile does not end it, and its message is the contributor's notice", async () => {
  const { notices } = await mountCommander();
  const gate = holding();
  const user = userEvent.setup();
  await user.click(trigger());
  expect(drawn()).toEqual(COMMAND_MENU);
  expect(item('Run it')).toHaveAttribute('aria-description', 'cmd');
  await user.click(item('Run it'));
  await waitFor(() => {
    expect(command).toHaveBeenCalledOnce();
  });
  expect(command.mock.calls[0].slice(0, 2)).toEqual(['run', { tag: 'enabled' }]);
  await user.click(trigger());
  expect(item('Run it')).toHaveAttribute('aria-disabled', 'true');
  expect(item('Run it')).toHaveAttribute('aria-description', 'Running…; cmd');
  await user.click(item('Run it'));
  expect(command).toHaveBeenCalledOnce();
  await user.keyboard('{Escape}');
  expect(told(notices())).toEqual([]);
  await act(async () => {
    gate.resolve({ ok: true, message: 'Ran with enabled' });
  });
  expect(told(notices())).toEqual([['cmd', 'Run it · wheel', 'Ran with enabled', 'info']]);
  await user.click(trigger());
  expect(item('Run it')).not.toHaveAttribute('aria-disabled');
});

it('keeps a detail command busy while native consent is pending and frees it without running on denial', async () => {
  const { notices } = await mountCommander();
  const answer = Promise.withResolvers<boolean>();
  confirmation.mockReturnValueOnce(
    Object.assign(answer.promise, { cancel: async () => undefined }),
  );
  const user = userEvent.setup();
  await user.click(trigger());
  await user.click(item('Wipe it'));
  expect(confirmation).toHaveBeenCalledExactlyOnceWith(
    'cmd',
    expect.objectContaining({
      point: 'owner/actions',
      offer: 'cmd/wipe',
      target: expect.objectContaining({ label: 'wheel' }),
    }),
  );
  expect(screen.queryByRole('dialog', { name: 'Wipe the cache' })).toBeNull();
  expect(command).not.toHaveBeenCalled();
  expect(readAsset.mock.calls.filter(([, , role]) => role === 'features')).toEqual([]);
  await user.click(trigger());
  expect(item('Wipe it')).toHaveAttribute('aria-disabled', 'true');
  await act(async () => {
    answer.resolve(false);
  });
  expect(item('Wipe it')).not.toHaveAttribute('aria-disabled');
  expect([command.mock.calls.length, told(notices())]).toEqual([0, []]);
});

it("names what a command chosen in the header menu of an overview page is for by the page's own heading, the name of its connection, the key of its scope never being a name", async () => {
  const { notices } = await mountCommander('overview');
  const user = userEvent.setup();
  await user.click(screen.getByRole('button', { name: 'More actions for West cluster' }));
  await user.click(item('Run it'));
  await waitFor(() => {
    expect(told(notices())).toEqual([['cmd', 'Run it · West cluster', 'Run it finished.', 'info']]);
  });
});

type Mounted = Awaited<ReturnType<typeof mountCommander>>;
it.each([
  [
    'its contributor being withdrawn, which ends it: its signal is aborted and what it answers is dropped',
    async ({ authority }: Mounted) => {
      await authority.replaceSources([peer, owner]);
    },
    true,
  ],
  [
    'the owner changing the very fact that gates its offer, which takes the item out of the menu',
    async ({ set }: Mounted) => {
      set(ready(view('first', { tag: 'changed' })));
    },
    false,
  ],
  [
    'the page leaving its connection',
    async ({ changeConnection }: Mounted) => {
      changeConnection('east');
    },
    false,
  ],
])(
  'tells what a started command came to wherever the person is by then, titled with the item and what it was chosen for, unless its contributor was withdrawn: %s',
  async (_what, move, ended) => {
    const mounted = await mountCommander();
    const gate = holding();
    const user = userEvent.setup();
    await user.click(trigger());
    await user.click(item('Run it'));
    await waitFor(() => {
      expect(command).toHaveBeenCalledOnce();
    });
    await act(async () => {
      await move(mounted);
    });
    await waitFor(() => {
      expect(command.mock.calls[0][2].signal.aborted).toBe(ended);
    });
    await act(async () => {
      gate.resolve({ ok: true, message: 'Done anyway' });
    });
    expect(told(mounted.notices())).toEqual(
      ended ? [] : [['cmd', 'Run it · wheel', 'Done anyway', 'info']],
    );
  },
);

it('keeps a chosen tab of the owner’s own point when the owner is loaded again and nothing is offered at the host’s points', async () => {
  const { authority, plugins } = await mount();
  fireEvent.click(tab('Peer panel (peer/inspect)'));
  await waitFor(() => {
    expect(tab('Peer panel (peer/inspect)')).toHaveAttribute('aria-selected', 'true');
  });
  const [entry] = plugins.getSnapshot();
  await act(async () => {
    plugins.set([{ id: 'owner', name: 'Owner', phase: 'loading' }]);
    await authority.replaceSources([peer]);
  });
  await act(async () => {
    await authority.replaceSources([peer, { ...owner, generation: 'owner-next' }]);
    plugins.set([{ ...entry, generation: 'owner-next' }]);
  });
  await act(async () => new Promise((resolve) => setTimeout(resolve, 100)));
  expect(tab('Peer panel (peer/inspect)')).toHaveAttribute('aria-selected', 'true');
});

it('keeps a tab of the owner’s own point when the owner is loaded again while the window is hidden', async () => {
  const { authority, plugins } = await mount();
  fireEvent.click(tab('Peer panel (peer/inspect)'));
  await waitFor(() => {
    expect(tab('Peer panel (peer/inspect)')).toHaveAttribute('aria-selected', 'true');
  });
  let hidden = true;
  const spy = vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden);
  act(() => {
    document.dispatchEvent(new Event('visibilitychange'));
  });
  const [entry] = plugins.getSnapshot();
  await act(async () => {
    plugins.set([{ id: 'owner', name: 'Owner', phase: 'loading' }]);
    await authority.replaceSources([peer]);
  });
  await act(async () => {
    await authority.replaceSources([peer, { ...owner, generation: 'owner-next' }]);
    plugins.set([{ ...entry, generation: 'owner-next' }]);
  });
  await act(async () => new Promise((resolve) => setTimeout(resolve, 100)));
  hidden = false;
  act(() => {
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await waitFor(() => {
    expect(tab('Peer panel (peer/inspect)')).toHaveAttribute('aria-selected', 'true');
  });
  spy.mockRestore();
});
