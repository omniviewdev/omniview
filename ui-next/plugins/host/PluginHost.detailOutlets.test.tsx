import { MenuHost } from '@omniviewdev/kit';
import { PluginManager } from '@omniviewdev/runtime/api';
import type { ExtensionEdge, ExtensionOffer, ExtensionPoint } from '@omniviewdev/runtime/internal/extensions-v1';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest';
import { useSyncExternalStore } from 'react';
import { useNotices, type NoticesStore } from '../../shell';
import { STATE_VERSION, type TabsStore } from '../../shell/core/tabs';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import type { DetailPageV1, DetailPageViewV1, DetailSource, DetailView, OverviewPageV1 } from '../contract/v1';
import { acme } from '../testing';
import { ExtensionAuthority, type ExtensionSource } from './extensionAuthority';
import { ExtensionAuthorityContext } from './extensionAuthorityContext';
import { detailMenuTarget, subscribeDetailTarget } from './detailMenuTarget';
import { pluginSource, unusedVerbs } from './homeTesting';
import { PluginHost } from './PluginHost';
import { NO_ROUTE } from './route';

// Everything from manifest decoding through named System.register dispatch and the real page/kit is live.
const readAsset = vi.fn();
// A leaked desktop call (including a late cancellation) must fail this native-free fixture, never reach localhost.
const network = vi.fn<typeof fetch>().mockRejectedValue(new Error('Unexpected transport outside the detail fixture'));
const views = `System.register(['react/jsx-runtime'],function(ex){var jsx;return {setters:[function(m){jsx=m.jsx;}],execute:function(){
  ex('inspect',function Inspect(p){return jsx('button',{children:'Inspect '+JSON.stringify(p)});});
  ex('notes',function Notes(p){return jsx('p',{children:'Peer notes: '+p.related.state});});
}};});`;
const features = `System.register([],function(ex){return {execute:function(){
  ex('describe',function(p){return {text:'About '+p.tag};});
  ex('usage',function(p){return {label:'Measured',value:String(p.used)+'/'+String(p.capacity)};});
}};});`;
const locator = (name: string) => ({ package: '@unit/points', version: '1.0.0', export: name });
const vp = { kind: 'view', protocol: 'owner/item@1', fields: { note: 'string', tag: 'string' }, optional: ['note', 'tag'], read: { id: 'owner/edges@1', row: { direction: 'string' } } } as const;
const mp = { kind: 'menu', protocol: 'owner/actions@1', fields: { tag: 'string' }, optional: ['tag'] } as const;
const sp = { kind: 'section', protocol: 'visuals/utilization@1' } as const;
const points: readonly ExtensionPoint[] = [
  { ...vp, id: 'panels', label: 'Panels', placement: 'detail-tab', contract: locator('panels') },
  { ...mp, id: 'actions', label: 'Item actions', placement: 'context-menu', contract: locator('actions') },
  { ...sp, id: 'facts', label: 'Measurements', placement: 'overview-section', contract: locator('facts') },
  { ...sp, id: 'a-facts', label: 'Other measurements', placement: 'overview-section', contract: locator('moreFacts') },
];
const offers = [
  { ...vp, id: 'notes', label: 'Peer panel', requests: [], requestRead: true },
  { ...vp, id: 'inspect', label: 'Peer panel', requests: ['note', 'tag'] },
  { ...mp, id: 'describe', label: 'Describe item', requests: ['tag'], action: { kind: 'info' } },
  { ...mp, id: 'show', label: 'Show inspection', requests: [], action: { kind: 'openView', point: 'owner/panels', offer: 'inspect' } },
  { ...sp, id: 'usage', label: 'Usage', requests: ['capacity', 'used'] },
] as const satisfies readonly ExtensionOffer[];
const edges: readonly ExtensionEdge[] = [
  { target: 'owner/panels', offer: 'notes' }, { target: 'owner/panels', offer: 'inspect', when: [{ field: 'tag', equals: 'enabled' }] },
  { target: 'owner/actions', offer: 'describe' }, { target: 'owner/actions', offer: 'show' }, { target: 'owner/facts', offer: 'usage' },
];
const owner: ExtensionSource = { id: 'owner', generation: 'owner-life', ordinaryReady: true,
  manifest: JSON.stringify({ schemaVersion: 1, id: 'owner', points, offers: [], bindings: [] }) };
const peer: ExtensionSource = { id: 'peer', generation: 'peer-life', ordinaryReady: false,
  manifest: JSON.stringify({ schemaVersion: 1, id: 'peer', points: [], offers, bindings: edges }) };
// A source minus some of its offers (and their bindings) under a new generation: the way a contribution is withdrawn.
const without = (source: ExtensionSource, ids: readonly string[]): ExtensionSource => {
  const manifest = JSON.parse(source.manifest) as { offers: Array<{ id: string }>; bindings: Array<{ offer: string }> };
  const keep = (id: string) => !ids.includes(id);
  return { ...source, generation: `${source.generation}-reduced`,
    manifest: JSON.stringify({ ...manifest, offers: manifest.offers.filter(o => keep(o.id)), bindings: manifest.bindings.filter(b => keep(b.offer)) }) };
};

const route = { plugin: 'owner', contribution: 'item', params: { name: 'wheel', connection: 'west' } };
const origin = { owner: 'owner', connection: 'west', extensionScopeKey: 'first', route: { page: 'item', params: { name: 'wheel' } } };
const tab = (name: string) => screen.getByRole('tab', { name });
const scope = { tag: 'enabled' };
function view(key = 'first', context: Readonly<Record<string, string>> = scope, overview: boolean | 'duplicate' = false): DetailView {
  return { extensionScopeKey: key, tabOutlet: { point: 'panels', context }, headerMenuOutlet: { point: 'actions', context },
    commands: { menu: [{ id: 'copy', label: 'Copy name', onSelect: () => undefined }] }, tabs: {
      main: { kind: 'overview', sections: [{ kind: 'kv', id: 'info', title: 'Owner facts', rows: [{ label: 'Type', value: 'Wheel' }] }],
        ...(overview ? { outlets: [{ point: 'facts', context: { used: 0, capacity: 3 } },
          ...(overview === 'duplicate' ? [{ point: 'facts', context: { used: 9, capacity: 10 } }] : [])] } : {}) },
      activity: { kind: 'custom', content: 'Owner activity' },
    } };
}

const ready = (v: DetailView): DetailSource => ({ state: { kind: 'ready' }, refreshing: false, refresh: async () => undefined, view: v });
const noShells: readonly never[] = [];
async function mount(initial = view(), kind: 'detail' | 'overview' = 'detail', contributor: ExtensionSource = peer, lane: DetailPageViewV1['scope'] = []) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources([contributor, owner]);
  let source = ready(initial);
  let notices!: NoticesStore;
  const listeners = new Set<() => void>();
  const subscribe = (fn: () => void) => {
    listeners.add(fn); return () => {
      listeners.delete(fn);
    };
  };

  const set = (next: DetailSource) => {
    act(() => {
      source = next; for (const fn of listeners) {
        fn();
      }
    });
  };

  // The page's hook runs in the window, so it can hand the test the window's own notices.
  const usePage = () => {
    notices = useNotices().store;
    return { scope: lane, source: useSyncExternalStore(subscribe, () => source) };
  };

  const page: DetailPageV1 = { kind: 'detail', definition: { kind: 'Item', tile: { icon: 'box' }, identity: { name: 'name', facets: ['region'] }, list: { page: 'widgets', label: 'Widgets' },
    tabs: [{ id: 'main', label: 'Overview' }, { id: 'activity', label: 'Activity' }, { id: '~view/owner/panels/peer/inspect', label: 'Owner reserved' }] }, usePage };
  const landing: OverviewPageV1 = { kind: 'overview', definition: { title: 'Overview', tile: { icon: 'box' }, tabs: [{ id: 'main', label: 'Overview' }, { id: 'activity', label: 'Activity' }] }, usePage };
  const contribution = acme({ pages: { ...acme().pages, item: page, landing } });
  const plugins = pluginSource([{ id: 'owner', phase: 'ready', name: 'Owner', contribution, generation: owner.generation }]);
  const here = kind === 'detail' ? route : { plugin: 'owner', contribution: 'landing', params: { connection: 'west' } };
  const text = JSON.stringify({ version: SESSION_VERSION, tabs: { version: STATE_VERSION, active: 'T', tabs: [{ id: 'T', pinned: false, preview: false, route: here, history: { entries: [here], index: 0 } }] } });
  const session = openSession(memoryStorage(text).storage, text);
  let tabs!: TabsStore;
  let listed = 'west';
  const connectionEvents = new Set<() => void>();
  const changeConnection = (key: string) => {
    act(() => {
      listed = key; connectionEvents.forEach(fn => {
        fn();
      });
    });
  };

  render(<MenuHost><ExtensionAuthorityContext.Provider value={authority}><PluginHost plugins={plugins} inventory="ready" link={NO_ROUTE} onRetry={vi.fn()} onRetryInventory={vi.fn()}
    terminals={{ shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }}
    session={{ ...session, attach: parts => {
      tabs = parts.tabs as TabsStore; return session.attach(parts);
    } }}
    connections={{ ...unusedVerbs, states: async () => ({ owner: [{ connection: { id: listed, name: listed }, readiness: 'CONNECTED' }] }),
      start: async () => ({ status: 'CONNECTED' }), onSync: () => () => undefined, onStatus: notify => {
        connectionEvents.add(notify); return () => {
          connectionEvents.delete(notify);
        };
      } }} /></ExtensionAuthorityContext.Provider></MenuHost>);
  await (kind === 'detail' ? screen.findByRole('tab', { name: 'Peer panel (peer/inspect)' }) : screen.findByRole('heading', { name: 'Usage' }));
  return { tabs, set, authority, changeConnection, notices: () => notices };
}

beforeAll(() => {
  installDialog(); installPopover();
  vi.stubGlobal('fetch', network);
});
afterAll(() => {
  teardown(); vi.unstubAllGlobals();
});
function assetRead(text: string | Promise<string>, cancel: () => Promise<void> = async () => undefined): PromiseLike<string> & { cancel(): Promise<void> } {
  return Object.assign(Promise.resolve(text), { cancel });
}

beforeEach(() => {
  network.mockClear();
  vi.spyOn(PluginManager, 'ReadExtensionAsset').mockImplementation(readAsset);
  readAsset.mockReset().mockImplementation((_id, _generation, role) => assetRead(role === 'features' ? features : views));
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  expect(network).not.toHaveBeenCalled();
});

it('lists ordered rich tabs without code, avoids owner IDs and mounts only on selection inside the existing document', async () => {
  const { tabs, authority } = await mount();
  const strip = screen.getByRole('tablist', { name: 'Item sections' });
  const faces = within(strip).getAllByRole('tab');
  expect(faces.map(f => f.textContent)).toEqual(['Overview', 'Activity', 'Owner reserved', 'Peer panel (peer/inspect)', 'Peer panel (peer/notes)']);
  expect(new Set(faces.map(f => f.id)).size).toBe(faces.length);
  act(() => {
    faces[3].focus();
  });
  expect(readAsset).not.toHaveBeenCalled();
  const activity = tab('Activity');
  fireEvent.click(activity);
  const ownerState = tabs.getSnapshot().tabs.T;
  fireEvent.keyDown(activity, { key: 'End' });
  expect(await screen.findByText('Peer notes: unavailable')).toBeVisible();
  fireEvent.keyDown(faces[4], { key: 'ArrowLeft' });
  const button = await screen.findByRole('button', { name: 'Inspect {"input":{"tag":"enabled"}}' });
  expect(within(screen.getByRole('tabpanel', { name: 'Peer panel (peer/inspect)' })).getByRole('button')).toBe(button);
  act(() => {
    button.focus();
  });
  const late: ExtensionSource = { id: 'zeta', generation: 'z', ordinaryReady: false,
    manifest: JSON.stringify({ schemaVersion: 1, id: 'zeta', points: [], offers: [{ ...vp, id: 'late', label: 'Late panel', requests: [] }], bindings: [{ offer: 'late', target: 'owner/panels' }] }) };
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
  expect(detailMenuTarget(authority, { ...origin, connection: 'east' }, 'owner/panels', 'peer/inspect')).toBeUndefined();
  expect(detailMenuTarget(authority, { ...origin, route: { page: 'item', params: { name: 'other' } } }, 'owner/panels', 'peer/inspect')).toBeUndefined();
  expect(detailMenuTarget(authority, { ...origin, route: { page: 'item', params: { name: 'wheel', region: 'elsewhere' } } }, 'owner/panels', 'peer/inspect')).toBeUndefined();
  expect(detailMenuTarget(authority, { ...origin, route: { page: 'item', params: { name: 'wheel', container: 'private' } } }, 'owner/panels', 'peer/inspect')).toBeDefined();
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
  for (const next of [{ ...ready(view()), state: { kind: 'failed' } }, { ...ready(view()), refreshing: true }, ready(view('x'.repeat(257)))] as const) {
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
    expect(screen.queryByRole('tab', { name: /Peer panel/ })).toBeNull();
    expect(detailMenuTarget(authority, origin, 'owner/panels', 'peer/inspect')).toBeUndefined();
  } finally {
    Reflect.deleteProperty(document, 'hidden');
  }

  act(() => {
    document.dispatchEvent(new Event('visibilitychange'));
  });
  expect(tab('Overview')).toHaveAttribute('aria-selected', 'true');
});

it('puts only the first section after owner sections and says that a repeated outlet was ignored', async () => {
  const warning = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  await mount(view('first', scope, 'duplicate'));
  expect(await screen.findByText('0/3')).toBeVisible();
  expect(screen.queryByText('9/10')).toBeNull();
  expect(warning.mock.calls).toEqual([['[extensions] Ignored repeated Overview outlet owner/facts.']]);
  warning.mockRestore();
  const ownerHeading = screen.getByRole('heading', { name: 'Owner facts' });
  const usage = screen.getByRole('heading', { name: 'Usage' });
  expect(ownerHeading.compareDocumentPosition(usage) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

it('marks each place a detail page places, for the overlay of the places plugins extend: the strip, the Overview and the header menu\u2019s trigger', async () => {
  await mount(view('first', scope, true));
  expect(screen.getByRole('tablist', { name: 'Item sections' })).toHaveAttribute('data-extension-slot', 'owner/panels');
  expect(screen.getByRole('tabpanel', { name: 'Overview' })).toHaveAttribute('data-extension-slot', 'owner/facts');
  expect(screen.getByRole('button', { name: 'More actions for wheel' })).toHaveAttribute('data-extension-slot', 'owner/actions');
  await userEvent.setup().click(tab('Peer panel (peer/inspect)'));
  expect(screen.getByRole('tabpanel', { name: 'Peer panel (peer/inspect)' })).not.toHaveAttribute('data-extension-slot');
});

const trigger = () => screen.getByRole('button', { name: 'More actions for wheel' });
/** What the open menu draws, in order, by the labels of its items. */
const drawn = () => within(screen.getByRole('menu')).getAllByRole('menuitem').map(item => item.getAttribute('aria-label'));
/** What the window was told, as the contributor's notices: who said it, under which title, in which words. */
const told = (store: NoticesStore) => store.selectors.recent().map(record => [record.source, record.title, record.text, record.severity]);

it('adds the contributor\'s items to the owner\'s header menu after its own, named by the contributor, by mouse and by keyboard, and tells information as its notice', async () => {
  const { notices } = await mount();
  const user = userEvent.setup();
  await user.click(trigger());
  expect(drawn()).toEqual(['Copy name', 'Describe item', 'Show inspection']);
  const rule = screen.getByRole('separator');
  expect([rule.previousElementSibling?.getAttribute('aria-label'), rule.nextElementSibling?.getAttribute('aria-label')]).toEqual(['Copy name', 'Describe item']);
  expect(screen.getByRole('menuitem', { name: 'Describe item' })).toHaveAttribute('aria-description', 'peer');
  expect(screen.getByRole('menuitem', { name: 'Copy name' })).not.toHaveAttribute('aria-description');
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
  const crowd: ExtensionSource = { id: 'aaa', generation: 'aaa-life', ordinaryReady: false, manifest: JSON.stringify({ schemaVersion: 1, id: 'aaa', points: [],
    offers: ids.map(id => ({ ...mp, id, label: `Item ${id}`, requests: [], action: { kind: 'info' } })), bindings: ids.map(id => ({ target: 'owner/actions', offer: id })) }) };
  const { authority } = await mount();
  await act(async () => {
    await authority.replaceSources([crowd, peer, owner]);
  });
  const user = userEvent.setup();
  await user.click(trigger());
  expect(drawn()).toEqual(['Copy name', 'Item a', 'Item b', 'Item c', 'Describe item', 'Show inspection']);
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

it('dismisses an open header menu when a person turns off an offer it lists, and gives the focus back to its trigger', async () => {
  const { authority } = await mount();
  const user = userEvent.setup();
  await user.click(trigger());
  await user.keyboard('{ArrowDown}');
  expect(document.activeElement?.closest('[role="menu"]')).not.toBeNull();
  act(() => {
    authority.setSwitches({ enabled: true, disabled: new Set(['peer/describe']) });
  });
  expect(screen.queryByRole('menu')).toBeNull();
  await waitFor(() => {
    expect(trigger()).toHaveFocus();
  });
  await user.click(trigger());
  expect(drawn()).toEqual(['Copy name', 'Show inspection']);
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

it('draws the ⋯ for the contributor\'s items alone when the owner has none of its own, on the page of a connection, and takes it away and brings it back with them', async () => {
  const { authority } = await mount({ ...view('connection', scope, true), commands: undefined }, 'overview');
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
  const names = () => within(strip).getAllByRole('tab').map(face => face.textContent);
  const everything = ['Overview', 'Activity', 'Owner reserved', 'Peer panel (peer/inspect)', 'Peer panel (peer/notes)'];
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
    authority.setSwitches({ enabled: true, disabled: new Set(['peer/notes', 'peer/usage', 'peer/describe']) });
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
  expect(await screen.findByRole('tab', { name: 'Peer panel (peer/notes)' })).toHaveAttribute('aria-selected', 'false');
  expect(screen.queryByText(/^Peer notes/)).toBeNull();
});

it('caps visible cards across points in owner order without displacing surviving cards or owner content', async () => {
  const { authority, set } = await mount();
  const target = 'owner/a-facts';
  const others: ExtensionSource[] = ['z', 'y', 'x', 'w'].map(id => ({
    id, generation: 'extra', ordinaryReady: false,
    manifest: JSON.stringify({ schemaVersion: 1, id, points: [], offers: [{ ...sp, id: 'fact', label: 'Extra', requests: [] }], bindings: [{ offer: 'fact', target }] }),
  }));
  await act(async () => {
    await authority.replaceSources([...others, peer, owner]);
  });
  readAsset.mockImplementation((id, _generation, role) => assetRead(id === 'peer' ? (role === 'features' ? features : views) :
    `System.register([],function(ex){return {execute:function(){ex('fact',function(){return ${id === 'w' ? '{label:\'Bad\',value:13}' : `{label:'Observed',value:'Answer ${id}'}`};});}};});`));
  const normal = view();
  const main = normal.tabs.main;
  if (main.kind !== 'overview') {
    throw new Error('Expected owner Overview');
  }

  const ownerHeading = screen.getByRole('heading', { name: 'Owner facts' });
  set(ready({ ...normal, tabs: { ...normal.tabs, main: { ...main, outlets: [{ point: 'facts', context: { used: 0, capacity: 3 } }, { point: 'a-facts', context: {} }] } } }));
  expect(await screen.findByText('Answer y')).toBeVisible();
  await waitFor(() => {
    expect(screen.getByRole('status', { name: 'Extra (w/fact)' })).toHaveTextContent('Information unavailable.');
  });
  const headings = screen.getAllByRole('heading', { level: 2 }).map(h => h.textContent);
  expect(headings.slice(headings.indexOf('Owner facts'))).toEqual(['Owner facts', 'Usage', 'Extra (w/fact)', 'Extra (x/fact)', 'Extra (y/fact)']);
  expect(readAsset.mock.calls.some(([id]) => id === 'z')).toBe(false);
  const survivor = await screen.findByText('Answer x');
  await act(async () => {
    await authority.replaceSources([...others.filter(p => p.id !== 'w'), peer, owner]);
  });
  expect(await screen.findByText('Answer z')).toBeVisible();
  expect(screen.getByText('Answer x')).toBe(survivor);
  expect(screen.getByRole('heading', { name: 'Owner facts' })).toBe(ownerHeading);
});

it.each(['success', 'failure'])('retires an in-flight info choice across A → B → A and fences late %s', async outcome => {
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
});

it('refreshes an admitted selection on changed effective facts without retaining old Body state', async () => {
  const { set } = await mount();
  const face = tab('Peer panel (peer/inspect)');
  fireEvent.click(face);
  const before = await screen.findByRole('button', { name: 'Inspect {"input":{"tag":"enabled"}}' });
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
  const base = { ...view(), commands: { primary: { id: 'owner-run', label: 'Owner command', onSelect: run } } };
  const trap = vi.fn(() => {
    throw new Error('Private adapter failure');
  });
  for (const adapter of [{ point: 'peer/panels', context: scope }, { point: 'actions', context: scope },
    { point: 'panels', context: scope, extra: true }, Object.defineProperty({ point: 'panels' }, 'context', { enumerable: true, get: trap })]) {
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
  const closed = Array.from({ length: 12 }, (_, i) => ({ ...mp, id: `closed${i}`, label: `Unreachable ${i}`, requests: [],
    action: { kind: 'openView', point: 'owner/panels', offer: 'missing' } }));
  const source: ExtensionSource = { id: 'aaa', generation: 'a', ordinaryReady: false,
    manifest: JSON.stringify({ schemaVersion: 1, id: 'aaa', points: [], offers: [...closed, { ...vp, id: 'missing', label: 'Hidden destination', requests: ['tag'] }],
      bindings: [...closed.map(o => ({ offer: o.id, target: 'owner/actions' })), { offer: 'missing', target: 'owner/panels', when: [{ field: 'tag', equals: 'other' }] }] }) };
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
    expect(screen.queryByText(/^Inspect /)).toBeNull();
  });
  expect(detailMenuTarget(authority, origin, 'owner/panels', 'peer/inspect')).toBeUndefined();
  unsubscribe();
});

it('isolates one contributor load failure and preserves an independently installed sibling', async () => {
  const { authority } = await mount();
  const rival: ExtensionSource = { id: 'rival', generation: 'r', ordinaryReady: false,
    manifest: JSON.stringify({ schemaVersion: 1, id: 'rival', points: [], offers: [{ ...vp, id: 'bad', label: 'Peer panel', requests: [] }],
      bindings: [{ offer: 'bad', target: 'owner/panels' }] }) };
  await act(async () => {
    await authority.replaceSources([rival, peer, owner]);
  });
  const ownerTab = tab('Overview');
  const sibling = tab('Peer panel (peer/inspect)');
  expect(readAsset).not.toHaveBeenCalled();
  readAsset.mockImplementationOnce(() => assetRead(Promise.reject(new Error('Private contributor failure'))));
  fireEvent.click(tab('Peer panel (rival/bad)'));
  expect(await screen.findByText('View unavailable', { selector: 'strong' })).toBeVisible();
  expect(screen.queryByText('Private contributor failure')).toBeNull();
  fireEvent.click(sibling);
  expect(await screen.findByText(/^Inspect /)).toBeVisible();
  expect(tab('Overview')).toBe(ownerTab);
  expect(tab('Peer panel (peer/inspect)')).toBe(sibling);
});

// THE COMMAND ACTION (EX8) on a detail page's header: a contributor `cmd` with three commands beside the standard one, whose code the test holds at a gate. Everything else is the real window: the page, the kit's menu, the host's notices and its dialog.
const commandOffers = [
  { ...mp, id: 'run', label: 'Run it', requests: ['tag'], action: { kind: 'command' } },
  { ...mp, id: 'wipe', label: 'Wipe it', requests: ['tag'], action: { kind: 'command', confirm: { title: 'Wipe the cache', body: 'Everything it holds is lost.', verb: 'Wipe', destructive: true } } },
  { ...mp, id: 'fail', label: 'Fail it', requests: [], action: { kind: 'command' } },
] as const;
const commander: ExtensionSource = { id: 'cmd', generation: 'cmd-life', ordinaryReady: false,
  manifest: JSON.stringify({ schemaVersion: 1, id: 'cmd', points: [], offers: commandOffers, bindings: commandOffers.map(offer => ({ offer: offer.id, target: 'owner/actions', ...(offer.id === 'run' ? { when: [{ field: 'tag', equals: 'enabled' }] } : {}) })) }) };
const commandCode = `System.register([],function(ex){return {execute:function(){
  ex('run',function(p,c){return __command('run',p,c);});
  ex('wipe',function(p,c){return __command('wipe',p,c);});
  ex('fail',function(p,c){return __command('fail',p,c);});
}};});`;
const command = vi.fn<(name: string, input: Readonly<Record<string, unknown>>, context: { readonly signal: AbortSignal }) => unknown>();

async function mountCommander(kind: 'detail' | 'overview' = 'detail') {
  vi.stubGlobal('__command', command);
  command.mockReset().mockReturnValue({ ok: true });
  vi.spyOn(Element.prototype, 'getClientRects').mockImplementation(function stub(this: Element) {
    return (this.closest('[hidden]') === null ? [{ width: 1, height: 1 }] : []) as unknown as DOMRectList;
  });
  const mounted = await mount(kind === 'overview' ? view('connection', scope, true) : view(), kind, peer, kind === 'overview' ? [{ label: 'Connection', icon: 'server', text: 'West cluster', role: 'connection' }] : []);
  readAsset.mockImplementation((id: string, _generation: string, role: string) => assetRead(role === 'features' ? (id === 'cmd' ? commandCode : features) : views));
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
const COMMAND_MENU = ['Copy name', 'Fail it', 'Run it', 'Wipe it', 'Describe item', 'Show inspection'];

it('runs a command chosen in the owner\'s header menu: the item says that it runs while it does, a menu opened meanwhile does not end it, and its message is the contributor\'s notice', async () => {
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

it('asks first, in the host\'s own dialog, for a command that declares a question: Cancel runs nothing, and its verb runs it, in the danger tone with the focus on Cancel', async () => {
  const { notices } = await mountCommander();
  const user = userEvent.setup();
  await user.click(trigger());
  await user.click(item('Wipe it'));
  const dialog = await screen.findByRole('dialog', { name: 'Wipe the cache', description: 'Everything it holds is lost.' });
  expect(within(dialog).getByText('From cmd · wheel')).toBeVisible(); // The object's name, which is the page's own title: the key of its scope is never said.
  expect(dialog.textContent).not.toContain('first');
  expect(document.activeElement).toBe(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(within(dialog).getByRole('button', { name: 'Wipe' })).toHaveAttribute('data-ov-tone', 'danger');
  expect(command).not.toHaveBeenCalled();
  expect(readAsset.mock.calls.filter(([, , role]) => role === 'features')).toEqual([]); // None of the contributor's code was read to ask.
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(screen.queryByRole('dialog', { name: 'Wipe the cache' })).toBeNull();
  expect([command.mock.calls.length, told(notices())]).toEqual([0, []]);
  await user.click(trigger());
  expect(item('Wipe it')).not.toHaveAttribute('aria-disabled'); // A person who cancelled leaves nothing running.
  await user.click(item('Wipe it'));
  await user.click(within(await screen.findByRole('dialog', { name: 'Wipe the cache' })).getByRole('button', { name: 'Wipe' }));
  await waitFor(() => {
    expect(told(notices())).toEqual([['cmd', 'Wipe it · wheel', 'Wipe it finished.', 'info']]);
  });
  expect(command.mock.calls.map(([name]) => name)).toEqual(['wipe']);
});

it('tells a command that failed as an error, with its reason, and records it against its offer', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  const { notices, authority } = await mountCommander();
  command.mockReturnValueOnce({ ok: false, reason: 'The cache is locked.' });
  const user = userEvent.setup();
  await user.click(trigger());
  await user.click(item('Fail it'));
  await waitFor(() => {
    expect(told(notices())).toEqual([['cmd', 'Fail it · wheel', 'The cache is locked.', 'error']]);
  });
  expect([...authority.diagnostics.getSnapshot().records.values()].flatMap(record => record.failure ? [record.failure.sentence] : [])).toEqual(['cmd › Fail it failed in owner › Item actions: The cache is locked.']);
});

it('names what a command chosen in the header menu of an overview page is for by the page\'s own heading, the name of its connection, the key of its scope never being a name', async () => {
  const { notices } = await mountCommander('overview');
  const user = userEvent.setup();
  await user.click(screen.getByRole('button', { name: 'More actions for West cluster' }));
  await user.click(item('Run it'));
  await waitFor(() => {
    expect(told(notices())).toEqual([['cmd', 'Run it · West cluster', 'Run it finished.', 'info']]);
  });
});

it('tells nothing of a started command whose contributor was withdrawn: its signal is aborted and what it answers is dropped', async () => {
  const mounted = await mountCommander();
  const gate = holding();
  const user = userEvent.setup();
  await user.click(trigger());
  await user.click(item('Run it'));
  await waitFor(() => {
    expect(command).toHaveBeenCalledOnce();
  });
  await act(async () => {
    await mounted.authority.replaceSources([peer, owner]);
  });
  await waitFor(() => {
    expect(command.mock.calls[0][2].signal.aborted).toBe(true);
  });
  await act(async () => {
    gate.resolve({ ok: true, message: 'Late' });
  });
  expect(told(mounted.notices())).toEqual([]);
});

it.each([
  ['the owner changing the very fact that gates its offer, which takes the item out of the menu', async ({ set }: Awaited<ReturnType<typeof mountCommander>>) => {
    set(ready(view('first', { tag: 'changed' })));
  }],
  ['the page leaving its connection', async ({ changeConnection }: Awaited<ReturnType<typeof mountCommander>>) => {
    changeConnection('east');
  }],
])('tells what a started command came to wherever the person is by then, titled with the item and what it was chosen for: %s changes nothing', async (_what, move) => {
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
  expect(command.mock.calls[0][2].signal.aborted).toBe(false);
  await act(async () => {
    gate.resolve({ ok: true, message: 'Done anyway' });
  });
  expect(told(mounted.notices())).toEqual([['cmd', 'Run it · wheel', 'Done anyway', 'info']]);
});

it('does not run a command whose contributor was withdrawn after the menu listed it', async () => {
  const { authority } = await mountCommander();
  const user = userEvent.setup();
  await user.click(trigger());
  const stale = item('Run it');
  await act(async () => {
    await authority.replaceSources([peer, owner]);
  });
  fireEvent.click(stale);
  expect(command).not.toHaveBeenCalled();
});
