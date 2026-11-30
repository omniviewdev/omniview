import { MenuHost, menuTrigger, PageHeader, useMenu, type MenuItem, type MenuSource } from '@omniviewdev/kit';
import { PluginManager } from '@omniviewdev/runtime/api';
import type { ExtensionEdge, ExtensionOffer, ExtensionPoint } from '@omniviewdev/runtime/internal/extensions-v1';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useMemo, useState, useSyncExternalStore } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest';
import type { MenuOutlet } from '../../page';
import { useNotices, type NoticesStore } from '../../shell';
import { STATE_VERSION } from '../../shell/core/tabs';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import type { CustomPageContextV1, CustomPageV1, ListPageV1, ListPageViewV1, SidebarNodeV1 } from '../contract/v1';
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
const boardRoute = { plugin: 'owner', contribution: 'board', params: { connection: 'west' } };
const landingRoute = { plugin: 'owner', contribution: 'landing', params: {} };

/** What the board last asked of the host: the helper it was given and what it answered, to tell the page's own items given back as they were from a new list. */
const probe: { extensions: CustomPageContextV1['extensions']; last: readonly MenuItem[] | MenuSource | undefined; notices: NoticesStore | undefined } = { extensions: undefined, last: undefined, notices: undefined };
/** How many times the list's data hook was called. */
const counts = { usePage: 0 };

/** The board: a card menu, a trigger for a menu of the page and the header the kit draws, each asking the host for the contributors' items for facts of its own INSIDE its menu's opening, from the one `useMenu` of its own. */
function Board({ context }: { readonly context: CustomPageContextV1 }) {
  const { extensions } = context;
  probe.notices = useNotices().store;
  const card = useMenu((key) => {
    probe.extensions = extensions;
    probe.last = extensions?.menu({ point: 'actions', context: { tag: key === 'a' ? 'on' : 'off' } }, key ?? '', OWN) ?? OWN;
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

type Options = {
  readonly header?: boolean; readonly commands?: boolean; readonly outlet?: boolean; readonly menu?: boolean; readonly connected?: boolean;
  /** The owner has a sidebar and the contributor a tool to open in it. */
  readonly tool?: boolean;
  /** The board asks at render. */
  readonly eager?: boolean;
  /** A second tab, the board's, to switch to. */
  readonly two?: boolean;
};

async function mount(kind: 'list' | 'board' | 'landing', { header = false, commands = true, outlet = true, menu = true, connected = true, tool = false, eager = false, two = false }: Options = {}) {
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
    },
    usePage,
  };
  const board: CustomPageV1 = eager ? { ...boardPage, Body: EagerBoard } : boardPage;
  const contribution = acme({
    pages: { ...acme().pages, items: list, board, landing: landingPage },
    home: 'items',
    landing: kind === 'landing' ? 'landing' : undefined,
    ...(tool ? { sidebar: { label: 'Owner navigation', title: 'Owner', outlet: 'tools', nodes: SIDEBAR_NODES, useNodes: () => SIDEBAR_NODES } } : {}),
  });
  const plugins = pluginSource([{ id: 'owner', phase: 'ready', name: 'Owner', contribution, generation: owner.generation }]);
  const here = kind === 'list' ? listRoute : kind === 'board' ? boardRoute : landingRoute;
  const tabs = [
    { id: 'T', pinned: false, preview: false, route: here, history: { entries: [here], index: 0 } },
    ...(two ? [{ id: 'U', pinned: false, preview: false, route: boardRoute, history: { entries: [boardRoute], index: 0 } }] : []),
  ];
  const text = JSON.stringify({ version: SESSION_VERSION, tabs: { version: STATE_VERSION, active: 'T', tabs } });
  const session = openSession(memoryStorage(text).storage, text);
  let listed = 'west';
  const statuses = new Set<() => void>();
  const relist = (key: string) => {
    act(() => {
      listed = key;
      for (const fn of statuses) {
        fn();
      }
    });
  };

  render(<MenuHost><ExtensionAuthorityContext.Provider value={authority}><PluginHost plugins={plugins} inventory="ready" link={NO_ROUTE} onRetry={vi.fn()} onRetryInventory={vi.fn()}
    terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }} session={session}
    connections={{ ...unusedVerbs, states: async () => ({ owner: [{ connection: { id: listed, name: listed }, readiness: connected ? 'CONNECTED' : 'DISCONNECTED' }] }),
      start: async () => ({ status: 'CONNECTED' }), onSync: () => () => undefined, onStatus: (notify) => {
        statuses.add(notify);
        return () => {
          statuses.delete(notify);
        };
      } }} /></ExtensionAuthorityContext.Provider></MenuHost>);
  await (kind === 'list' ? screen.findByRole('button', { name: 'alpha' }) : screen.findByRole('button', { name: 'Card a' }));
  return { authority, set, relist, notices: () => notices ?? probe.notices! };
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
  counts.usePage = 0;
  probe.extensions = undefined;
  probe.last = undefined;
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
  expect(place).not.toHaveBeenCalled();
  openRow('alpha');
  expect(drawn()).toEqual(['Copy name', 'Always item', 'Gated item']);
  const rule = screen.getByRole('separator');
  expect([rule.previousElementSibling?.getAttribute('aria-label'), rule.nextElementSibling?.getAttribute('aria-label')]).toEqual(['Copy name', 'Always item']);
  expect(screen.getByRole('menuitem', { name: 'Gated item' })).toHaveAttribute('aria-description', 'peer');
  expect(rowOutlet.mock.calls.map(([row]) => row.key)).toEqual(['a']);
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

it('serves a page read in no connection, the landing, with no connection to verify, and offers there information and not the tool it has no sidebar to open', async () => {
  const { notices } = await mount('landing', { tool: true });
  openCard('Card a');
  expect(drawn()).toEqual(['Pin to board', 'Always item', 'Gated item']);
  await userEvent.setup().click(screen.getByRole('menuitem', { name: 'Always item' }));
  await waitFor(() => {
    expect(told(notices())).toEqual([['peer', 'Always item', 'Always told', 'info']]);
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
  expect(told(notices())).toEqual([['peer', 'Gated item', 'About on', 'info']]);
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
