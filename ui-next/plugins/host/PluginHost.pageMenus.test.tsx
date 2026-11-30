import { MenuHost, menuTrigger, PageHeader, useMenu, type MenuItem, type MenuSource } from '@omniviewdev/kit';
import { PluginManager } from '@omniviewdev/runtime/api';
import type { ExtensionEdge, ExtensionOffer, ExtensionPoint } from '@omniviewdev/runtime/internal/extensions-v1';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useMemo, useState, useSyncExternalStore } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest';
import type { MenuOutlet, RowDetail } from '../../page';
import { useNotices, type NoticesStore, type TabsStore } from '../../shell';
import { STATE_VERSION } from '../../shell/core/tabs';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import { openSession, SESSION_VERSION, type LoadedSession } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import type { ContextV1, CustomPageContextV1, CustomPageV1, DetailPageV1, DetailPageViewV1, DetailSource, ListPageV1, ListPageViewV1, SidebarNodeV1 } from '../contract/v1';
import { acme } from '../testing';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import { ExtensionAuthorityContext } from './extensionAuthorityContext';
import { pluginSource, unusedVerbs } from './homeTesting';
import { PluginHost } from './PluginHost';
import { NO_ROUTE } from './route';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 600 : 0;
} });
Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: function get(this: HTMLElement) {
  return this.getAttribute('role') === 'region' ? 1117 : 0;
} });

// The menus an owner's list and custom pages register themselves, through the real host and the kit's real menu: a list's rows (one menu for the table, made for the row of an opening and the facts it publishes for it), a list's header and a custom page's
// `context.extensions.menu`. The owner has one menu point, `actions`, with the field `tag`; the contributor's `Always item` has no condition and its `Gated item` is for `tag` `on`; `Show inspection` opens a tab of the owner's detail strip, which no list and no custom
// page has. With `tool`, the owner also has a sidebar (point `tools`) and the contributor an `Open tool` item that opens its view there: offered where the page has the sidebar to open it in, and not on a page read in no connection.

const readAsset = vi.fn();
const network = vi.fn<typeof fetch>().mockRejectedValue(new Error('Unexpected transport outside the page menu fixture'));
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
const mp = { kind: 'menu', protocol: 'owner/actions@1', fields: { tag: 'string' }, optional: ['tag'] } as const;
const vp = { kind: 'view', protocol: 'owner/panels@1', fields: {} } as const;
const tp = { kind: 'view', protocol: 'owner/tools@1', fields: {} } as const;
const points: readonly ExtensionPoint[] = [
  { ...mp, id: 'actions', label: 'Item actions', placement: 'context-menu', contract: locator('actions') },
  { ...vp, id: 'panels', label: 'Panels', placement: 'detail-tab', contract: locator('panels') },
];
const toolPoint: ExtensionPoint = { ...tp, id: 'tools', label: 'Tools', placement: 'sidebar', contract: locator('tools') };
const offers = [
  { ...mp, id: 'always', label: 'Always item', requests: [], action: { kind: 'info' } },
  { ...mp, id: 'gated', label: 'Gated item', requests: ['tag'], action: { kind: 'info' } },
  { ...mp, id: 'show', label: 'Show inspection', requests: [], action: { kind: 'openView', point: 'owner/panels', offer: 'inspect' } },
  { ...vp, id: 'inspect', label: 'Inspection', requests: [] },
] as const satisfies readonly ExtensionOffer[];
const toolOffers = [
  { ...tp, id: 'tool', label: 'Peer tool', requests: [] },
  { ...mp, id: 'open-tool', label: 'Open tool', requests: [], action: { kind: 'openView', point: 'owner/tools', offer: 'tool' } },
] as const satisfies readonly ExtensionOffer[];
const edges: readonly ExtensionEdge[] = [
  { target: 'owner/actions', offer: 'always' }, { target: 'owner/actions', offer: 'gated', when: [{ field: 'tag', equals: 'on' }] },
  { target: 'owner/actions', offer: 'show' }, { target: 'owner/panels', offer: 'inspect' },
];
const toolEdges: readonly ExtensionEdge[] = [{ target: 'owner/tools', offer: 'tool' }, { target: 'owner/actions', offer: 'open-tool' }];
const manifest = (id: string, parts: { readonly points?: readonly ExtensionPoint[]; readonly offers?: readonly ExtensionOffer[]; readonly bindings?: readonly ExtensionEdge[] }) =>
  JSON.stringify({ schemaVersion: 1, id, points: parts.points ?? [], offers: parts.offers ?? [], bindings: parts.bindings ?? [] });
const owner: ExtensionSource = { id: 'owner', generation: 'owner-life', ordinaryReady: true, manifest: manifest('owner', { points }) };
const peer: ExtensionSource = { id: 'peer', generation: 'peer-life', ordinaryReady: false, manifest: manifest('peer', { offers, bindings: edges }) };
const ownerTools: ExtensionSource = { ...owner, manifest: manifest('owner', { points: [...points, toolPoint] }) };
const peerTools: ExtensionSource = { ...peer, manifest: manifest('peer', { offers: [...offers, ...toolOffers], bindings: [...edges, ...toolEdges] }) };

type Row = { readonly key: string; readonly name: string; readonly tag: string };
const ROWS: readonly Row[] = [{ key: 'a', name: 'alpha', tag: 'on' }, { key: 'b', name: 'beta', tag: 'off' }, { key: 'c', name: 'gamma', tag: 'on' }];
const OWN: readonly MenuItem[] = [{ kind: 'action', id: 'own', label: 'Pin to board', onSelect: () => undefined }];
const HEADER_OUTLET: MenuOutlet = { point: 'actions', context: { tag: 'on' } };
const SIDEBAR_NODES: readonly SidebarNodeV1[] = [{ id: 'browse', label: 'Browse', icon: 'layers', expanded: true, children: [{ id: 'items', label: 'Items', icon: 'box' }] }];

const noShells: readonly never[] = [];
const listRoute = { plugin: 'owner', contribution: 'items', params: { connection: 'west' } };
const itemRoute = (name: string) => ({ plugin: 'owner', contribution: 'item', params: { name, connection: 'west' } });
const boardRoute = { plugin: 'owner', contribution: 'board', params: { connection: 'west' } };
const landingRoute = { plugin: 'owner', contribution: 'landing', params: {} };

/** What the board's card says its menu is about unless a test gives another thing: the name of its row. `undefined` is a call that gives no `about` at all. */
const ROW_NAME = Symbol('the name of the row');
/** What the board last asked of the host: the helper it was given and what it answered, to tell the page's own items given back as they were from a new list. */
const probe: { extensions: CustomPageContextV1['extensions']; last: readonly MenuItem[] | MenuSource | undefined; notices: NoticesStore | undefined; about: unknown } = { extensions: undefined, last: undefined, notices: undefined, about: ROW_NAME };
/** How many times the list's data hook was called. */
const counts = { usePage: 0 };

/** The owner's detail page of a row (`item`), as the test that mounts the list sets it up: whether its data is here and whether it is being refreshed (`ready` brings the data and ends the refresh), the key it gives each object, and whether its view places the tab at all. */
const arrival = { state: { loaded: true, refreshing: false }, places: true, key: (row: Row): string => row.key, listeners: new Set<() => void>() };
const subscribeArrival = (fn: () => void) => {
  arrival.listeners.add(fn);
  return () => {
    arrival.listeners.delete(fn);
  };
};

function useItem({ route }: ContextV1): DetailPageViewV1 {
  const { loaded, refreshing } = useSyncExternalStore(subscribeArrival, () => arrival.state);
  const row = ROWS.find((candidate) => candidate.name === route.params.name);
  const source = useMemo<DetailSource>(() => (loaded && row !== undefined
    ? { state: { kind: 'ready' }, refreshing, refresh: async () => undefined,
      view: { extensionScopeKey: arrival.key(row), ...(arrival.places ? { tabOutlet: { point: 'panels', context: {} } } : {}), tabs: { overview: { kind: 'overview', sections: [] } } } }
    : { state: { kind: 'loading' }, view: undefined, refreshing: false, refresh: async () => undefined }), [loaded, refreshing, row]);
  return { source };
}

const itemPage = (tabPoints?: readonly string[]): DetailPageV1 => ({
  kind: 'detail',
  definition: { kind: 'Item', tile: { icon: 'box' }, identity: { name: 'name' }, list: { page: 'items', label: 'Items' }, tabs: [{ id: 'overview', label: 'Overview' }], ...(tabPoints ? { tabPoints } : {}) },
  usePage: useItem,
});

/** The board: a card menu, a trigger for a menu of the page and the header the kit draws, each asking the host for the contributors' items for facts of its own INSIDE its menu's opening, from the one `useMenu` of its own. */
function Board({ context }: { readonly context: CustomPageContextV1 }) {
  const { extensions } = context;
  probe.notices = useNotices().store;
  const card = useMenu((key) => {
    probe.extensions = extensions;
    const about = probe.about === ROW_NAME ? ROWS.find((row) => row.key === key)?.name : probe.about;
    probe.last = extensions?.menu({ point: 'actions', context: { tag: key === 'a' ? 'on' : 'off' } }, key ?? '', OWN, about as string | undefined) ?? OWN;
    return probe.last;
  });
  const page = useMenu(() => extensions?.menu({ point: 'actions', context: { tag: 'on' } }, 'board', OWN) ?? OWN);
  return (
    <div>
      <button type="button" {...menuTrigger(page)}>Page actions</button>
      <button type="button" {...menuTrigger(card, 'a', 'context')}>Card a</button>
      <button type="button" {...menuTrigger(card, 'b', 'context')}>Card b</button>
      <PageHeader title="Board" commands={{ menu: [{ id: 'sort', label: 'Sort board', onSelect: () => undefined }] }}
        extendMenu={{ present: true, items: () => extensions?.menu({ point: 'actions', context: { tag: 'on' } }, 'board', []) ?? [] }} />
    </div>
  );
}

/** A page that asks the host at RENDER, which the contract does not allow: what the host promises is that it harms no menu that is open. */
function EagerBoard({ context }: { readonly context: CustomPageContextV1 }) {
  const { extensions } = context;
  probe.notices = useNotices().store;
  const [bumps, setBumps] = useState(0);
  extensions?.menu({ point: 'actions', context: { tag: 'on' } }, 'render', []);
  const card = useMenu((key) => extensions?.menu({ point: 'actions', context: { tag: key === 'a' ? 'on' : 'off' } }, key ?? '', OWN) ?? OWN);
  return (
    <div>
      <button type="button" onClick={() => {
        setBumps(bumps + 1);
      }}>{`bump ${String(bumps)}`}</button>
      <button type="button" {...menuTrigger(card, 'a', 'context')}>Card a</button>
    </div>
  );
}

const boardPage: CustomPageV1 = { kind: 'custom', scope: 'connection', title: 'Board', icon: 'layers', Body: Board };
const landingPage: CustomPageV1 = { kind: 'custom', scope: 'plugin', title: 'Landing', icon: 'layers', Body: Board };

const rowOutlet = vi.fn<(row: Row) => MenuOutlet | undefined>((row) => ({ point: 'actions', context: { tag: row.tag } }));
const rowDetail = vi.fn<(row: Row) => RowDetail | undefined>((row) => ({ page: 'item', params: { name: row.name } }));
/** What the list says a row is called: its name, unless a test says otherwise. A host with a plugin that is wrong here must say no row, never the row's key. */
const rowLabel = vi.fn<(row: Row) => unknown>((row) => row.name);

type Options = {
  readonly header?: boolean; readonly commands?: boolean; readonly outlet?: boolean; readonly menu?: boolean; readonly connected?: boolean;
  /** The owner has a sidebar and the contributor a tool to open in it. */
  readonly tool?: boolean;
  /** The board asks at render. */
  readonly eager?: boolean;
  /** A second tab, the board's, to switch to. */
  readonly two?: boolean;
  /** The list says where each row's page is (`item`, the owner's detail page, which has the contributor's tab). `uid`: the page names its objects by a key of its own and the list states it. `replaced`: the page names another key than the list's. `loading`: its data is on its way until `ready`. `refreshing`: its data is here and being refreshed until `ready`. `nothing`: its view places no tab. */
  readonly detail?: 'page' | 'uid' | 'replaced' | 'loading' | 'refreshing' | 'nothing';
  /** The tab points the owner's detail page states that it places (`DetailPageDefinition.tabPoints`). */
  readonly tabPoints?: readonly string[];
  /** The contributor of commands is a plugin with pages of its own (Acme's), where it is otherwise route-less. */
  readonly contributor?: boolean;
};

async function mount(kind: 'list' | 'board' | 'landing', { header = false, commands = true, outlet = true, menu = true, connected = true, tool = false, eager = false, two = false, detail, tabPoints, contributor = false }: Options = {}) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources(tool ? [peerTools, ownerTools] : [peer, owner]);
  let rows = ROWS;
  let notices: NoticesStore | undefined;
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
    notices = useNotices().store;
    const current = useSyncExternalStore((fn) => {
      listeners.add(fn);
      return () => {
        listeners.delete(fn);
      };
    }, () => rows);
    const source = useMemo(() => ({ state: { kind: 'ready' as const }, rows: current, complete: true, refreshing: false, refresh: async () => undefined }), [current]);
    return { frame: { tab: { title: 'Items', icon: 'box' }, path: ['Owner', 'Items'] }, source, ...(header ? { headerMenuOutlet: HEADER_OUTLET } : {}) };
  };

  arrival.state = { loaded: detail !== 'loading', refreshing: detail === 'refreshing' };
  arrival.places = detail !== 'nothing';
  arrival.key = detail === 'replaced' ? (row) => `${row.key}-again` : detail === 'uid' ? (row) => `uid-${row.name}` : (row) => row.key;
  rowDetail.mockImplementation((row) => ({ page: 'item', params: { name: row.name }, ...(detail === 'uid' ? { key: `uid-${row.name}` } : {}) }));
  readAsset.mockImplementation((_id, _generation, role) => assetRead(role === 'features' ? features : tool ? views : inspectViews));
  const ready = () => {
    act(() => {
      arrival.state = { loaded: true, refreshing: false };
      for (const fn of arrival.listeners) {
        fn();
      }
    });
  };

  const list: ListPageV1<Row> = {
    kind: 'list',
    definition: {
      title: 'Items',
      nouns: { one: 'Item', other: 'Items' },
      columns: [{ id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => <button type="button">{row.name}</button> }],
      lines: 1,
      getRowKey: (row) => row.key,
      searchText: (row) => row.name,
      ...(commands ? { commands: { menu: [{ id: 'export', label: 'Export items', onSelect: () => undefined }] } } : {}),
      ...(menu ? { rowMenu: () => [{ kind: 'action' as const, id: 'copy', label: 'Copy name', onSelect: () => undefined }] } : {}),
      ...(outlet ? { rowOutlet } : {}),
      ...(detail ? { rowDetail: (row: Row) => rowDetail(row) } : {}),
      rowLabel: (row: Row) => rowLabel(row) as string | undefined,
    },
    usePage,
  };
  const board: CustomPageV1 = eager ? { ...boardPage, Body: EagerBoard } : boardPage;
  const contribution = acme({
    pages: { ...acme().pages, items: list, board, landing: landingPage, item: itemPage(tabPoints) },
    home: 'items',
    landing: kind === 'landing' ? 'landing' : undefined,
    ...(tool ? { sidebar: { label: 'Owner navigation', title: 'Owner', outlet: 'tools', nodes: SIDEBAR_NODES, useNodes: () => SIDEBAR_NODES } } : {}),
  });
  const plugins = pluginSource([{ id: 'owner', phase: 'ready', name: 'Owner', contribution, generation: owner.generation },
    ...(contributor ? [{ id: 'cmd', phase: 'ready' as const, name: 'Cmd', contribution: acme() }] : [])]);
  const here = kind === 'list' ? listRoute : kind === 'board' ? boardRoute : landingRoute;
  const tabs = [
    { id: 'T', pinned: false, preview: false, route: here, history: { entries: [here], index: 0 } },
    ...(two ? [{ id: 'U', pinned: false, preview: false, route: boardRoute, history: { entries: [boardRoute], index: 0 } }] : []),
  ];
  const text = JSON.stringify({ version: SESSION_VERSION, tabs: { version: STATE_VERSION, active: 'T', tabs } });
  const session = openSession(memoryStorage(text).storage, text);
  let store: TabsStore | undefined;
  const captured: LoadedSession = { ...session, attach: (parts) => {
    store = parts.tabs as TabsStore;
    return session.attach(parts);
  } };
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

  const states = async () => {
    reads += 1;
    return { owner: [{ connection: { id: listed, name: listed }, readiness: connected ? 'CONNECTED' : 'DISCONNECTED' }] };
  };

  render(<MenuHost><ExtensionAuthorityContext.Provider value={authority}><PluginHost plugins={plugins} inventory="ready" link={NO_ROUTE} onRetry={vi.fn()} onRetryInventory={vi.fn()}
    terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }} session={captured}
    connections={{ ...unusedVerbs, states,
      start: async () => ({ status: 'CONNECTED' }), onSync: () => () => undefined, onStatus: (notify) => {
        statuses.add(notify);
        return () => {
          statuses.delete(notify);
        };
      } }} /></ExtensionAuthorityContext.Provider></MenuHost>);
  await (kind === 'list' ? screen.findByRole('button', { name: 'alpha' }) : screen.findByRole('button', { name: 'Card a' }));
  return { authority, set, relist, relisted, ready, tabs: () => store!, notices: () => notices ?? probe.notices! };
}

beforeAll(() => {
  installDialog();
  installPopover();
  vi.stubGlobal('fetch', network);
});
afterAll(() => {
  teardown();
  vi.unstubAllGlobals();
});
const assetRead = (text: string | Promise<string>): PromiseLike<string> & { cancel(): Promise<void> } => Object.assign(Promise.resolve(text), { cancel: async () => undefined });
beforeEach(() => {
  network.mockClear();
  rowOutlet.mockClear();
  rowDetail.mockClear();
  rowLabel.mockReset().mockImplementation((row) => row.name);
  counts.usePage = 0;
  probe.extensions = undefined;
  probe.last = undefined;
  probe.about = ROW_NAME;
  vi.spyOn(PluginManager, 'ReadExtensionAsset').mockImplementation(readAsset);
  readAsset.mockReset().mockImplementation((_id, _generation, role) => assetRead(role === 'features' ? features : views));
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  expect(network).not.toHaveBeenCalled();
});

const rowOf = (name: string) => screen.getByRole('button', { name }).closest('tr')!;
/** What the open menu draws, in order, by the labels of its items. */
const drawn = () => within(screen.getByRole('menu')).getAllByRole('menuitem').map((item) => item.getAttribute('aria-label'));
const told = (store: NoticesStore) => store.selectors.recent().map((record) => [record.source, record.title, record.text, record.severity]);
const openRow = (name: string) => fireEvent.contextMenu(rowOf(name), { button: 2, clientX: 40, clientY: 60 });
const openCard = (name: string) => fireEvent.contextMenu(screen.getByRole('button', { name }), { button: 2 });
const more = (title: string) => screen.getByRole('button', { name: `More actions for ${title}` });

it('adds what contributors offer to the menu of a row after the page\'s own items, for the facts of that row, and asks for nothing until the menu opens', async () => {
  const { authority } = await mount('list');
  const place = vi.spyOn(authority, 'setPlacement');
  expect(rowOutlet).not.toHaveBeenCalled();
  expect(rowLabel).not.toHaveBeenCalled();
  expect(place).not.toHaveBeenCalled();
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
  const rule = screen.getByRole('separator');
  expect([rule.previousElementSibling?.getAttribute('aria-label'), rule.nextElementSibling?.getAttribute('aria-label')]).toEqual(['Copy name', 'Always item']);
  expect(screen.getByRole('menuitem', { name: 'Gated item' })).toHaveAttribute('aria-description', 'peer');
  expect(rowOutlet.mock.calls.map(([row]) => row.key)).toEqual(['a']);
  expect(rowLabel.mock.calls.map(([row]) => row.key)).toEqual(['a']);
  expect(place).toHaveBeenCalledOnce();
  await userEvent.setup().keyboard('{Escape}');
  openRow('beta');
  expect(drawn()).toEqual(['Copy name', 'Always item']);
  expect(readAsset).not.toHaveBeenCalled();
});

it('leaves out an item that opens a tab where the page has no strip to open it in', async () => {
  await mount('list');
  openRow('alpha');
  expect(screen.queryByRole('menuitem', { name: 'Show inspection' })).toBeNull();
});

// A row whose list says where its page is (`rowDetail`, the value its link to that page is given) is also offered the items that open a TAB of that page: the choice opens the page in the tab the menu was opened in, and selects the tab once the page is ready and settled.
const choose = async (label: string) => userEvent.setup().click(screen.getByRole('menuitem', { name: label }));
const step = (name: 'Back' | 'Forward') => within(screen.getByRole('group', { name: 'Navigation' })).getByRole('button', { name });
/** Where the window's one tab has been and where it stands in that. */
const history = (store: TabsStore) => {
  const { entries, index } = store.getSnapshot().tabs.T.history;
  return { entries, index };
};

/**
 * Opens a menu again until it draws what is expected. RTL's `waitFor` also runs its callback on every change of the document, and opening a menu is one: where the expectation does not hold it never gives the clock a turn and the run hangs instead of failing, so these polls use `vi.waitFor`, which polls on a timer alone.
 */
const reopened = async (show: () => void, expectation: () => void) => vi.waitFor(() => {
  show();
  expectation();
});
/** The wording of the notice that tells the person a chosen view is not there. */
const UNAVAILABLE = (object: string) => [['peer', 'Show inspection', `That view is not available for ${object}.`, 'info']];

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

it('opens the page of the row in the tab the menu was opened in, with the contributor\'s tab selected, and Back returns to the list', async () => {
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

it.each<[string, readonly string[], boolean]>([['the point of the tab', ['panels'], true], ['another point', ['other'], false], ['no point', [], false]])(
  'offers a row the item that opens a tab only when the page, which states the tab points it places, lists the point of that tab: %s',
  async (_name, tabPoints, offered) => {
    await mount('list', { detail: 'page', tabPoints });
    openRow('alpha');
    expect(drawn().includes('Show inspection')).toBe(offered);
  },
);

it.each<[string, () => unknown, string]>([
  ['a page that is not a detail page', () => ({ page: 'items', params: { name: 'alpha' } }), '"items"'],
  ['a page the plugin does not have', () => ({ page: 'missing', params: { name: 'alpha' } }), '"missing"'],
  ['a page that is an accessor', () => Object.defineProperty({ params: { name: 'alpha' } }, 'page', { enumerable: true, get: () => 'item' }), 'no page'],
  ['no parameters', () => ({ page: 'item' }), '"name"'],
  ['parameters that are not an object', () => ({ page: 'item', params: 'alpha' }), 'not an object'],
  ['a name that is not text', () => ({ page: 'item', params: { name: 3 } }), '"name"'],
  ['a connection', () => ({ page: 'item', params: { name: 'alpha', connection: 'east' } }), '"connection"'],
  ['a parameter the page does not address an object by', () => ({ page: 'item', params: { name: 'alpha', section: 'ports' } }), '"section"'],
  ['a key that is not text', () => ({ page: 'item', params: { name: 'alpha' }, key: 3 }), 'key'],
  ['an empty key', () => ({ page: 'item', params: { name: 'alpha' }, key: '' }), 'key'],
  ['a key of 257 characters', () => ({ page: 'item', params: { name: 'alpha' }, key: 'k'.repeat(257) }), 'key'],
  ['a failure', () => {
    throw new Error('Private failure');
  }, 'Private failure'],
])('offers a row no item that opens a tab and says why in the console, once for the list, when its list answers %s', async (_name, answer, said) => {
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
});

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
  await reopened(() => {
    openRow('alpha');
  }, () => {
    expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item', 'Open tool']);
  });
  await userEvent.setup().keyboard('{Escape}');
  openRow('beta');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Open tool', 'Show inspection']);
  await choose('Open tool');
  expect(await screen.findByText('Tool body')).toBeVisible();
});

it('ends an open menu of a row that offers a tab when the contributor is loaded again, and offers the new load\'s tab to the next', async () => {
  const { authority } = await mount('list', { detail: 'page' });
  openRow('alpha');
  expect(drawn()).toContain('Show inspection');
  await act(async () => {
    await authority.replaceSources([{ ...peer, generation: 'peer-life-2' }, owner]);
  });
  expect(screen.queryByRole('menu')).toBeNull();
  await reopened(() => {
    openRow('alpha');
  }, () => {
    expect(drawn()).toContain('Show inspection');
  });
});

it.each<[string, string, string, Options]>([
  ['a tab', 'Show inspection', 'peer/inspect', { detail: 'page' }],
  ['a sidebar tool', 'Open tool', 'peer/tool', { tool: true }],
])('ends an open menu of a row when the view its item opens, %s, is switched off, which is an offer at another point than the menu\'s, and leaves the item out until it is on again', async (_name, label, off, options) => {
  const { authority } = await mount('list', options);
  const switchTo = (...disabled: string[]) => {
    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set(disabled) });
    });
  };

  await reopened(() => {
    openRow('alpha');
  }, () => {
    expect(drawn()).toContain(label);
  });
  switchTo(off);
  expect(screen.queryByRole('menu')).toBeNull();
  openRow('alpha');
  expect(drawn()).not.toContain(label);
  await userEvent.setup().keyboard('{Escape}');
  switchTo();
  await reopened(() => {
    openRow('alpha');
  }, () => {
    expect(drawn()).toContain(label);
  });
});

it.each<[string, string]>([['the tab it opens', 'peer/inspect'], ['the item itself', 'peer/show']])('selects no tab when %s is switched off and on again after the choice and before the page is ready: what the page then lists is not what was chosen', async (_name, off) => {
  const { authority, ready, tabs } = await mount('list', { detail: 'loading' });
  openRow('alpha');
  await choose('Show inspection');
  await waitFor(() => {
    expect(history(tabs()).index).toBe(1);
  });
  for (const disabled of [new Set([off]), new Set<string>()]) {
    act(() => {
      authority.setSwitches({ enabled: true, disabled });
    });
  }

  ready();
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: false })).toBeVisible();
  expect(screen.getByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
  expect(readAsset).not.toHaveBeenCalled();
});

it('selects no tab when the connection is lost after the choice and back again before the page is ready', async () => {
  const { relisted, ready, tabs } = await mount('list', { detail: 'loading' });
  openRow('alpha');
  await choose('Show inspection');
  await waitFor(() => {
    expect(history(tabs()).index).toBe(1);
  });
  await relisted('east');
  await relisted('west');
  ready();
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: false })).toBeVisible();
  expect(screen.getByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
});

// A choice is for the showing of the page it opened. The tab model calls another showing of an equal route stale by the location it is at (the object it keeps for each entry) and by the tab and the visit.
it('applies a choice to the showing of the page it opened: Back before the page is ready and Forward after it shows the page with no tab selected, and tells nobody', async () => {
  const { ready, tabs, notices } = await mount('list', { detail: 'loading' });
  openRow('alpha');
  await choose('Show inspection');
  await waitFor(() => {
    expect(history(tabs()).index).toBe(1);
  });
  fireEvent.click(step('Back'));
  expect(await screen.findByRole('button', { name: 'alpha' })).toBeVisible();
  ready();
  fireEvent.click(step('Forward'));
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: false })).toBeVisible();
  expect(screen.getByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
  expect(told(notices())).toEqual([]);
});

it('applies a choice to the showing of the page it opened: Back before the page is ready and a plain open of the same page after it select no tab', async () => {
  const { ready, tabs, notices } = await mount('list', { detail: 'loading' });
  openRow('alpha');
  await choose('Show inspection');
  await waitFor(() => {
    expect(history(tabs()).index).toBe(1);
  });
  fireEvent.click(step('Back'));
  expect(await screen.findByRole('button', { name: 'alpha' })).toBeVisible();
  act(() => {
    tabs().open({ route: itemRoute('alpha') }, { how: 'here' });
  });
  ready();
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: false })).toBeVisible();
  expect(screen.getByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
  expect(told(notices())).toEqual([]);
});

it('applies a choice to the showing of the page it opened: a reload of the tab before the page is ready selects no tab', async () => {
  const { ready, tabs, notices } = await mount('list', { detail: 'loading' });
  openRow('alpha');
  await choose('Show inspection');
  await waitFor(() => {
    expect(history(tabs()).index).toBe(1);
  });
  act(() => {
    tabs().reload();
  });
  ready();
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: false })).toBeVisible();
  expect(screen.getByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
  expect(told(notices())).toEqual([]);
});

it('applies a choice to the tab it was made in: another tab shown and this one again before the page is ready selects no tab', async () => {
  const { ready, tabs, notices } = await mount('list', { detail: 'loading', two: true });
  openRow('alpha');
  await choose('Show inspection');
  await waitFor(() => {
    expect(history(tabs()).index).toBe(1);
  });
  fireEvent.click(screen.getByRole('tab', { name: /Board/ }));
  fireEvent.click(screen.getByRole('tab', { name: 'alpha · Item, west' }));
  ready();
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: false })).toBeVisible();
  expect(screen.getByRole('tab', { name: 'Overview', selected: true })).toBeVisible();
  expect(told(notices())).toEqual([]);
});

it('asks before it leaves a tab that has unsaved changes: nothing opens when the person cancels, and the tab is selected when they discard', async () => {
  const { tabs } = await mount('list', { detail: 'page' });
  act(() => {
    tabs().setUnsaved('T', true);
  });
  openRow('alpha');
  await choose('Show inspection');
  fireEvent.click(await screen.findByRole('button', { name: 'Cancel' }));
  expect(history(tabs())).toEqual({ entries: [listRoute], index: 0 });
  openRow('alpha');
  await choose('Show inspection');
  fireEvent.click(await screen.findByRole('button', { name: 'Discard' }));
  expect(await screen.findByRole('tab', { name: 'Inspection', selected: true })).toBeVisible();
});

it('shows at most three items of one contributor in the menu of a row, so that another contributor\'s are never hidden behind them', async () => {
  // `aaa` sorts first and offers five information items; the limit is the authority's, which the helper asks and adds none of its own.
  const ids = ['a', 'b', 'c', 'd', 'e'];
  const crowd: ExtensionSource = { id: 'aaa', generation: 'aaa-life', ordinaryReady: false, manifest: JSON.stringify({ schemaVersion: 1, id: 'aaa', points: [],
    offers: ids.map((id) => ({ ...mp, id, label: `Item ${id}`, requests: [], action: { kind: 'info' } })), bindings: ids.map((id) => ({ target: 'owner/actions', offer: id })) }) };
  const { authority } = await mount('list');
  await act(async () => {
    await authority.replaceSources([crowd, peer, owner]);
  });
  openRow('beta');
  expect(drawn()).toEqual(['Copy name', 'Item a', 'Item b', 'Item c', 'Always item']);
});

const SURFACES: Array<[string, () => Promise<{ readonly authority: ExtensionAuthority }>]> = [
  ['a row of a list', async () => {
    const shown = await mount('list');
    openRow('alpha');
    return shown;
  }],
  ['the header of a list', async () => {
    const shown = await mount('list', { header: true });
    await userEvent.setup().click(more('Items'));
    return shown;
  }],
  ['a card of a custom page', async () => {
    const shown = await mount('board');
    openCard('Card a');
    return shown;
  }],
  ['a menu of a custom page', async () => {
    const shown = await mount('board');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Page actions' }));
    return shown;
  }],
  ['the header of a custom page', async () => {
    const shown = await mount('board');
    await userEvent.setup().click(more('Board'));
    return shown;
  }],
];

it.each(SURFACES)('ends an open menu of %s when its contributor goes away', async (_name, show) => {
  const { authority } = await show();
  expect(drawn()).toContain('Always item');
  act(() => {
    authority.retireSource('peer');
  });
  expect(screen.queryByRole('menu')).toBeNull();
});

it.each(SURFACES)('ends an open menu of %s when the offer it lists is switched off', async (_name, show) => {
  const { authority } = await show();
  expect(drawn()).toContain('Always item');
  act(() => {
    authority.setSwitches({ enabled: true, disabled: new Set(['peer/always']) });
  });
  expect(screen.queryByRole('menu')).toBeNull();
});

const NEXT_MENUS: Array<[string, 'list' | 'board', () => void, string]> = [
  ['a row of a list', 'list', () => openRow('alpha'), 'Copy name'],
  ['a card of a custom page', 'board', () => openCard('Card a'), 'Pin to board'],
];

it.each(NEXT_MENUS)('leaves an offer that is switched off out of the next menu of %s, leaves every offer out while extensions are off, and has them back when they are on again', async (_name, kind, open, own) => {
  const { authority } = await mount(kind);
  const user = userEvent.setup();
  const switchTo = (enabled: boolean, ...off: string[]) => {
    act(() => {
      authority.setSwitches({ enabled, disabled: new Set(off) });
    });
  };

  switchTo(true, 'peer/gated');
  open();
  expect(drawn()).toEqual([own, 'Always item']);
  await user.keyboard('{Escape}');
  switchTo(false);
  open();
  expect(drawn()).toEqual([own]);
  await user.keyboard('{Escape}');
  switchTo(true);
  open();
  expect(drawn()).toEqual([own, 'Always item', 'Gated item']);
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

it('keeps an open row menu while the rows change but its own facts do not, and ends it with its row', async () => {
  const { set } = await mount('list');
  openRow('alpha');
  set([ROWS[0], { ...ROWS[1], tag: 'on' }, ROWS[2]]);
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
  set([ROWS[1], ROWS[2]]);
  expect(screen.queryByRole('menu')).toBeNull();
});

it('keeps the menu of a row for that row\'s facts when the rows are put in another order under it', async () => {
  const { set } = await mount('list');
  openRow('gamma');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
  // The first row is now beta, whose facts do not allow the gated item: a menu that took the first row's facts for gamma's would end.
  set([ROWS[1], ROWS[2], ROWS[0]]);
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
});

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

it('ends an open menu when the connection it was opened in is no longer the page\'s', async () => {
  const { relist } = await mount('board');
  openCard('Card a');
  expect(drawn()).toContain('Gated item');
  relist('east');
  await waitFor(() => {
    expect(screen.queryByRole('menu')).toBeNull();
  });
});

it('makes the rows of a list triggers for the contributors\' items alone when it has an outlet and no menu of its own', async () => {
  await mount('list', { menu: false });
  openRow('alpha');
  expect(drawn()).toEqual(['Always item', 'Gated item']);
});

it('adds the contributors\' items to the header menu of a list after its own', async () => {
  await mount('list', { header: true });
  await userEvent.setup().click(more('Items'));
  expect(drawn()).toEqual(['Export items', 'Always item', 'Gated item']);
});

it('draws the ⋯ of a list for the contributors\' items alone when the list has none of its own, and takes it away with them', async () => {
  const { authority } = await mount('list', { header: true, commands: false });
  await userEvent.setup().click(await screen.findByRole('button', { name: 'More actions for Items' }));
  expect(drawn()).toEqual(['Always item', 'Gated item']);
  await userEvent.setup().keyboard('{Escape}');
  act(() => {
    authority.retireSource('peer');
  });
  expect(screen.queryByRole('button', { name: 'More actions for Items' })).toBeNull();
});

it('gives a custom page its own items as they are when nothing is eligible, and the contributors\' behind one separator when something is', async () => {
  const { authority } = await mount('board');
  const user = userEvent.setup();
  openCard('Card b');
  expect(drawn()).toEqual(['Pin to board', 'Always item']);
  await user.keyboard('{Escape}');
  openCard('Card a');
  expect(drawn()).toEqual(['Pin to board', 'Always item', 'Gated item']);
  expect(screen.getAllByRole('separator')).toHaveLength(1);
  await user.keyboard('{Escape}');
  act(() => {
    authority.retireSource('peer');
  });
  openCard('Card a');
  expect(probe.last).toBe(OWN);
  expect(drawn()).toEqual(['Pin to board']);
});

it('adds the contributors\' items alone to the header the page draws when it asks with no items of its own', async () => {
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
  expect(screen.getByRole('region', { name: 'Items' })).toHaveAttribute('data-extension-slot', 'owner');
  expect(more('Items')).toHaveAttribute('data-extension-slot', 'owner/actions');
  cleanup();
  await mount('list', { header: true, outlet: false });
  expect(screen.getByRole('region', { name: 'Items' })).not.toHaveAttribute('data-extension-slot');
});

it('marks the page of a custom page with the points it has placed once a menu opens, takes the mark away while the page is hidden, and says it again when the page is shown', async () => {
  await mount('list', { two: true });
  const board = () => [...document.querySelectorAll('[data-page-slot]')].find((page) => page.querySelector('[aria-label="More actions for Board"]'))!;
  const choose = async (name: RegExp) => act(async () => {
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

it.each<[string, 'list' | 'board']>([['a row of a list', 'list'], ['a card of a custom page', 'board']])('offers the contributor\'s sidebar tool in %s, which has the plugin\'s sidebar to open it in, and opens it', async (_name, kind) => {
  await mount(kind, { tool: true });
  await waitFor(() => {
    if (kind === 'list') {
      openRow('alpha');
    } else {
      openCard('Card a');
    }

    expect(drawn()).toEqual([kind === 'list' ? 'Copy name' : 'Pin to board', 'Always item', 'Gated item', 'Open tool']);
  });
  await userEvent.setup().click(screen.getByRole('menuitem', { name: 'Open tool' }));
  expect(await screen.findByText('Tool body')).toBeVisible();
});

it.each<[string, 'list' | 'board']>([['a row of a list', 'list'], ['a card of a custom page', 'board']])('ends an open menu of %s that offers the tool when the contributor is loaded again, and offers the new load\'s tool to the next', async (_name, kind) => {
  const { authority } = await mount(kind, { tool: true });
  const show = () => {
    if (kind === 'list') {
      openRow('alpha');
    } else {
      openCard('Card a');
    }
  };

  await waitFor(() => {
    show();
    expect(drawn()).toContain('Open tool');
  });
  await act(async () => {
    await authority.replaceSources([{ ...peerTools, generation: 'peer-life-2' }, ownerTools]);
  });
  expect(screen.queryByRole('menu')).toBeNull();
  await waitFor(() => {
    show();
    expect(drawn()).toContain('Open tool');
  });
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
  expect(probe.extensions!.menu({ point: 'actions', context: { tag: 'on' } }, 'k', OWN)).not.toBe(OWN);
  expect(end).not.toHaveBeenCalled();
  cleanup();
  expect(end).toHaveBeenCalledOnce();
});

it('gives back the page\'s own items for an outlet that is not one of the plugin\'s menu points, a malformed outlet and a key that is too long', async () => {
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

it.each<[string, Options]>([['a list that places no point', { outlet: false, menu: false }], ['a list that places a point in its rows', {}]])('does not call the data hook of %s again when the window switches tabs', async (_name, options) => {
  await mount('list', { ...options, two: true });
  counts.usePage = 0;
  await act(async () => {
    fireEvent.click(screen.getByRole('tab', { name: /Board/ }));
  });
  await act(async () => {
    fireEvent.click(screen.getByRole('tab', { name: /Items/ }));
  });
  expect(counts.usePage).toBe(0);
});

// THE COMMAND ACTION (EX8) on every surface the helper serves: a contributor `cmd` whose `Run it` takes the facts of the point and whose code the test holds at a gate, added to the window after it was mounted. The real page, the kit's menu and the host's notices; the contributor's code is the test's.
const commandOffer = { ...mp, id: 'run', label: 'Run it', requests: ['tag'], action: { kind: 'command' } } as const;
const commander: ExtensionSource = { id: 'cmd', generation: 'cmd-life', ordinaryReady: false, manifest: manifest('cmd', { offers: [commandOffer], bindings: [{ target: 'owner/actions', offer: 'run' }] }) };
const commandCode = 'System.register([],function(ex){return {execute:function(){ex(\'run\',function(p,c){return __command(p,c);});}};});';
const command = vi.fn<(input: Readonly<Record<string, unknown>>, context: { readonly signal: AbortSignal; readonly openPage: (page: string, params?: Readonly<Record<string, string>>, connection?: string) => void }) => unknown>();

/** The window mounted, the contributor of commands added to it, and the menu opened by `show`. */
async function commanding(show: (shown: Awaited<ReturnType<typeof mount>>) => Promise<void> | void, kind: 'list' | 'board' | 'landing' = 'list', options: Options = {}) {
  vi.stubGlobal('__command', command);
  command.mockReset().mockReturnValue({ ok: true });
  const shown = await mount(kind, options);
  readAsset.mockImplementation((id: string, _generation: string, role: string) => assetRead(role === 'features' ? (id === 'cmd' ? commandCode : features) : views));
  await act(async () => {
    await shown.authority.replaceSources([peer, commander, owner]);
  });
  await show(shown);
  return shown;
}

const runIt = () => screen.getByRole('menuitem', { name: 'Run it' });
const COMMAND_SURFACES: Array<[string, 'list' | 'board' | 'landing', Options, string, (shown: Awaited<ReturnType<typeof mount>>) => Promise<void> | void]> = [
  ['a row of a list', 'list', {}, 'Run it · alpha', () => {
    openRow('alpha');
  }],
  ['the header of a list', 'list', { header: true }, 'Run it · Items', async () => userEvent.setup().click(more('Items'))],
  ['the header of a landing, a page read in no connection', 'landing', {}, 'Run it · Landing', async () => userEvent.setup().click(more('Board'))],
  ['a card of a custom page that states its name', 'board', {}, 'Run it · alpha', () => {
    openCard('Card a');
  }],
  ['a menu of a custom page that states no name, which is about the page', 'board', {}, 'Run it · Board', async () => userEvent.setup().click(screen.getByRole('button', { name: 'Page actions' }))],
];

it.each(COMMAND_SURFACES)('runs a command chosen in %s with the facts that surface publishes, and tells its message as the contributor\'s notice, titled with what it was chosen for', async (_name, kind, options, title, show) => {
  const { notices } = await commanding(show, kind, options);
  const user = userEvent.setup();
  expect(drawn()).toContain('Run it');
  await user.click(runIt());
  await waitFor(() => {
    expect(told(notices())).toEqual([['cmd', title, 'Run it finished.', 'info']]);
  });
  expect(command.mock.calls.map(([input]) => input)).toEqual([{ tag: 'on' }]);
  expect(readAsset.mock.calls.filter(([id, , role]) => id === 'cmd' && role === 'features')).toHaveLength(1);
});

it.each(COMMAND_SURFACES)('tells information chosen in %s as the contributor\'s notice, titled with what it was chosen for, as a command\'s is', async (_name, kind, options, title, show) => {
  const shown = await mount(kind, options);
  await show(shown);
  await userEvent.setup().click(screen.getByRole('menuitem', { name: 'Always item' }));
  await waitFor(() => {
    expect(told(shown.notices())).toEqual([['peer', `Always item${title.slice('Run it'.length)}`, 'Always told', 'info']]);
  });
});

const NO_ROW = '[plugins] owner page items: its rowLabel failed, so a command chosen in a row names no row';
it.each<[string, () => unknown, string | undefined]>([
  ['says nothing of it', () => undefined, undefined],
  ['throws', () => {
    throw new Error('it broke');
  }, 'it broke'],
  ['gives what is not text', () => 42, 'its answer is not text of at most 256 characters'],
  ['gives text longer than a name may be', () => 'x'.repeat(257), 'its answer is not text of at most 256 characters'],
  ['gives words that are nothing once the host has cleaned them', () => '\u200b\u202e ', undefined],
])('says no row, and never the row\'s key, when the list %s, and says its error only for an answer that is no text of a name\'s length', async (_what, label, fault) => {
  const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
  rowLabel.mockImplementation(label);
  const { notices } = await commanding(() => {
    openRow('alpha');
  });
  await userEvent.setup().click(runIt());
  await waitFor(() => {
    expect(told(notices())).toEqual([['cmd', 'Run it', 'Run it finished.', 'info']]);
  });
  expect(error.mock.calls.map(([message, cause]) => [message, cause instanceof Error ? cause.message : cause])).toEqual(fault === undefined ? [] : [[NO_ROW, fault]]);
});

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
  expect(error.mock.calls.filter(([message]) => String(message).includes('rowLabel'))).toHaveLength(1);
  expect(error.mock.calls.find(([message]) => String(message).includes('rowLabel'))?.[0]).toBe('[plugins] owner page items: its rowLabel failed, so a command chosen in a row names no row');
  rowLabel.mockImplementation(() => undefined); // Nothing to say of a row is not a failure.
  error.mockClear();
  await userEvent.setup().keyboard('{Escape}');
  openRow('gamma');
  expect(error).not.toHaveBeenCalled();
});

const NO_ABOUT = '[plugins] owner page board: the about it gives its menu is not text of at most 256 characters, so a command chosen in it names the page';
it.each<[string, unknown, string, boolean]>([
  ['gives none, so the menu is about the page', undefined, 'Run it · Board', false],
  ['gives words that are nothing once the host has cleaned them, a name that says nothing and not an omission, so the menu is about nothing', '\u200b\u202e ', 'Run it', false],
  ['gives what is not text, which is its error, so the menu is about the page', 42, 'Run it · Board', true],
  ['gives text longer than a name may be, which is its error, so the menu is about the page', 'x'.repeat(257), 'Run it · Board', true],
])('a card of a custom page that %s tells a command chosen in it as the notice titled with the item and what it is about, and says its error once', async (_what, about, title, fault) => {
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
});

const askOffer = { ...mp, id: 'ask', label: 'Ask it', requests: ['tag'], action: { kind: 'command', confirm: { title: 'Ask the cluster', body: 'It changes nothing.', verb: 'Ask' } } } as const;
const asker: ExtensionSource = { id: 'cmd', generation: 'cmd-life', ordinaryReady: false, manifest: manifest('cmd', { offers: [askOffer], bindings: [{ target: 'owner/actions', offer: 'ask' }] }) };

it('asks which row a command is for by the name the list gives it, and says it so in the result, whatever opaque key the list gives its rows', async () => {
  vi.stubGlobal('__command', command);
  command.mockReset().mockReturnValue({ ok: true });
  const { authority, set, notices } = await mount('list');
  readAsset.mockImplementation(() => assetRead('System.register([],function(ex){return {execute:function(){ex(\'ask\',function(p,c){return __command(p,c);});}};});'));
  await act(async () => {
    await authority.replaceSources([peer, asker, owner]);
  });
  set(ROWS.map((row) => ({ ...row, key: `row:${row.name}-9f3c0b` }))); // A key no person reads: a per-read hash.
  openRow('alpha');
  const user = userEvent.setup();
  await user.click(screen.getByRole('menuitem', { name: 'Ask it' }));
  const dialog = await screen.findByRole('dialog', { name: 'Ask the cluster' });
  expect(within(dialog).getByText('From cmd · alpha')).toBeVisible();
  expect(dialog.textContent).not.toContain('row:');
  await user.click(within(dialog).getByRole('button', { name: 'Ask' }));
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
  set(ROWS.map(row => row.key === 'a' ? { ...row, tag: 'off' } : row)); // The row's facts change under the run.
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

it('runs a command from a row with that row\'s facts, keeps it running when the menu of another row is opened, and runs the same item of that other row beside it', async () => {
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
  expect(told(notices()).map(([, , text]) => text).sort()).toEqual(['First row', 'Second row']);
  openRow('alpha');
  expect(runIt()).not.toHaveAttribute('aria-disabled');
});

it('opens a page of its own plugin in a new tab that does not take the focus, so that its answer is still told, and refuses a page that plugin does not have, the owner\'s included, in its own words: it can open nothing else', async () => {
  const { notices } = await commanding(() => {
    openRow('alpha');
  }, 'list', { contributor: true });
  const user = userEvent.setup();
  command.mockImplementationOnce((_input, context) => {
    context.openPage('gadgets', { seen: 'yes' }, 'west');
    return { ok: true, message: 'Opened its own page' };
  });
  expect(screen.queryByRole('tab', { name: /Gadgets/ })).toBeNull();
  await user.click(runIt());
  expect(await screen.findByRole('tab', { name: /Gadgets/ })).toHaveAttribute('aria-selected', 'false');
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
    expect(told(notices())[0]).toEqual(['cmd', 'Run it · alpha', 'Acme has no page items.', 'error']); // By the name the plugin gives itself; the newest is first.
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
    expect(told(notices())).toEqual([['cmd', 'Run it · alpha', 'cmd has no page widgets.', 'error']]);
  });
});
