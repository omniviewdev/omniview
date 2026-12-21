import { describe, expect, it } from 'vitest';
import type { ResourceAddress } from '@omniviewdev/runtime/ui/v2';
import type { CustomPageV1, PageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { addressKey } from '../../../packages/omniviewdev-runtime/src/resource/v2/addressKey';
import type { SubjectV1 } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { createTabsStore, type Description, type Route } from '../../shell';
import type { TabRoute } from '../../shell/core/tabs';
import { createTabContextStore, type PageContextV1 } from '../../shell/core/context';
import { boot, session, tool } from '../../shell/core/panel/testing';
import { acme, widgetPage, WIDGETS } from '../testing';
import type { ActionEvidence } from './actions/host';
import { createPageContext, readInOf, type PageContextSource } from './context';
import { pageMayApply, type PageApplyWindow } from './pageApply';
import { APPLY_ACTION } from '../loader/pageApplyGate';
import type { ActionRequest } from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import { routeKey, type PageFrame } from './contributions';
import { registerHostPage } from './hostPages';
import { connection, connectionStore, pluginSource } from './homeTesting';
import type { PluginEntry } from './pluginStore';
import { Published } from './published';
import { createScopeSelection } from './scopes';

// The record of the page on screen for every kind of page, from the window's real stores: the tabs, the plugins, the connections, the scope choice, the per-tab store and the bottom panel. The action host is the one stand-in: it is given the evidence it
// would project (its own tests are `actions/host.test.ts`), because what is under test here is what the window makes of it.

const Body: CustomPageV1['Body'] = () => null;
// The host's pages these tests open, as the window registers them: a page of the host is one the host has registered, never a route whose plugin is the host's id.
for (const [id, title] of [['graph', 'Graph'], ['plugins', 'Plugins']] as const) {
  registerHostPage({ id, title, icon: 'box', Page: () => null });
}

const stub = (kind: PageV1['kind'], extra: Record<string, unknown> = {}): PageV1 => ({ kind, ...extra }) as unknown as PageV1;
const zone = { dimension: 'zone', label: 'Zone', icon: 'globe', words: { all: 'All zones', other: 'zones', search: 'Search zones', empty: 'No zones' } } as const;

const base = acme();
const contribution = acme({
  pages: {
    widgets: widgetPage('Widgets', base.pages.widgets && (() => ({ frame: { tab: { title: 'Widgets', icon: 'box' }, path: [], scope: [] }, source: { state: { kind: 'ready' }, rows: WIDGETS, complete: true, refreshing: false, refresh: async () => undefined } }))),
    filtered: stub('filter-list'),
    sprocket: stub('detail', { definition: { kind: 'Sprocket', identity: { name: 'name', facets: ['zone'] } } }),
    summary: stub('overview'),
    board: { kind: 'custom', scope: 'connection', title: 'Board', icon: 'box', Body },
    landing: { kind: 'custom', scope: 'plugin', title: 'Landing', icon: 'box', Body },
  },
  scopes: [zone],
});
const owner: PluginEntry = { id: 'acme', name: 'Acme', phase: 'ready', generation: 'first', contribution };
const north = connection('acme', 'north', 'North');
const south = connection('acme', 'south', 'South');

const address = (type: string, id: string, scope: ResourceAddress['scope'] = []): ResourceAddress => ({ provider: 'acme', authority: 'native', type, scope, id });
const keyOf = (value: ResourceAddress): string => addressKey(value) ?? '';

type Scene = ReturnType<typeof scene>;

function scene(options: { readonly entries?: readonly PluginEntry[]; readonly known?: ReturnType<typeof connectionStore> | null } = {}) {
  const plugins = pluginSource(options.entries ?? [owner]);
  const connections = options.known === null ? undefined : (options.known ?? connectionStore([north, south]));
  const described = new Map<string, Description>();
  const tabs = createTabsStore({
    contributions: {
      describe: (route: Route) => described.get(routeKey(route)) ?? { title: route.contribution, path: [route.plugin, route.contribution] },
      describeView: (route) => ({ title: `${route.point} view`, path: [route.plugin] }),
      availability: () => ({ state: 'available' }),
    },
  });
  const parts = createTabContextStore();
  const stopParts = parts.attach(tabs);
  const harness = boot({ hostTools: [tool('logs', 'Logs', 20), tool('terminal', 'Terminal', 30)], plugins: { acme: [] } });
  const scopes = createScopeSelection();
  let evidence: ActionEvidence | undefined;
  let version = 0;
  const listeners = new Set<() => void>();
  const actions = {
    evidence: () => evidence,
    snapshot: () => version,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  const frames = new Published<PageFrame>();
  const source: PageContextSource = createPageContext({ tabs, plugins, connections, scopes, parts, panel: harness.store, frames, actions: () => actions });
  const open = (route: TabRoute, description?: Description) => {
    if (description !== undefined) {
      described.set(routeKey(route), description);
    }

    tabs.open({ route }, { how: 'new' });
    const state = tabs.getSnapshot();
    return state.active ?? '';
  };

  return {
    tabs, plugins, connections, parts, scopes, panel: harness.store, frames, source, open, stopParts,
    actionEvidence: () => evidence,
    /** What the action host would project for the tab on screen now. */
    publish: (next: { readonly type?: SubjectV1; readonly instance?: SubjectV1 } | undefined) => {
      const { active, activeVisit } = tabs.getSnapshot();
      evidence = next === undefined ? undefined : { tabId: active ?? '', visit: activeVisit, ...next };
      version += 1;
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

const route = (page: string, params: Record<string, string> = { connection: 'north' }): Route => ({ plugin: 'acme', contribution: page, params });
// What the action host projects of the page's targets (`ActionHost.evidence()`): subjects, already bounded and admitted.
const typeTarget = (type = 'widgets'): SubjectV1 => ({ kind: 'type', route: { connection: 'north' }, plugin: 'acme', provider: 'acme', type });
const instanceTarget = (id: string, incarnation?: string, displayName?: string): SubjectV1 => ({
  kind: 'resource',
  route: { connection: 'north' },
  reference: { address: address('widgets', id), ...(incarnation === undefined ? {} : { incarnation }) },
  ...(displayName === undefined ? {} : { label: displayName }),
});
const resource = (id: string, type = 'widgets', over: Record<string, unknown> = {}): SubjectV1 => ({ kind: 'resource', route: { connection: 'north' }, reference: { address: address(type, id) }, ...over });

const record = (s: Scene): PageContextV1 => {
  const held = s.source.get();
  if (held === undefined) {
    throw new Error('Expected a record');
  }

  return held;
};

describe('the record of each kind of page', () => {
  it('has no record while no tab is on screen', () => {
    const s = scene();
    expect(s.source.get()).toBeUndefined();
    expect(s.source.facts()).toBeUndefined();
  });

  it('says a list is about its type, with the row the person focused and what they selected', () => {
    const s = scene();
    const tab = s.open(route('widgets'), { title: 'Widgets', path: ['Acme', 'north', 'Widgets'] });
    s.publish({ type: typeTarget(), instance: instanceTarget('a', 'one', 'alpha') });
    const selection = { count: 3, subjects: [resource('a'), resource('b')] };
    s.parts.set(s.parts.instance(tab, s.tabs.getSnapshot().tabs[tab].location)!, { selection });
    expect(record(s)).toEqual({
      v: 1,
      visit: s.tabs.getSnapshot().activeVisit,
      page: { plugin: 'acme', contribution: 'widgets', kind: 'list', title: 'Widgets', crumbs: ['Acme', 'north', 'Widgets'] },
      connection: 'north',
      subject: { kind: 'type', route: { connection: 'north' }, plugin: 'acme', provider: 'acme', type: 'widgets' },
      focus: { kind: 'resource', route: { connection: 'north' }, reference: { address: address('widgets', 'a'), incarnation: 'one' }, label: 'alpha' },
      selection,
      unsaved: false,
    });
  });

  it('lets the focus a page set win over the row the action host saw, and names the kind of a filter list', () => {
    const s = scene();
    const tab = s.open(route('filtered'));
    s.publish({ type: typeTarget(), instance: instanceTarget('a') });
    expect(record(s).page.kind).toBe('filter-list');
    expect(record(s).focus).toMatchObject({ reference: { address: { id: 'a' } } });
    s.parts.set(s.parts.instance(tab, s.tabs.getSnapshot().tabs[tab].location)!, { focus: resource('z') });
    expect(record(s).focus).toMatchObject({ reference: { address: { id: 'z' } } });
  });

  it('has no subject for a list that publishes no type, and no focus for a row of another connection', () => {
    const s = scene();
    s.open(route('widgets'));
    s.publish(undefined);
    expect(record(s).subject).toBeUndefined();
    s.publish({ type: typeTarget(), instance: { ...instanceTarget('a'), route: { connection: 'south' } } });
    expect(record(s).subject).toBeDefined();
    expect(record(s).focus).toBeUndefined();
  });

  it('says a detail page is about its resource: the instance of the action host with its incarnation, else the key the tab holds', () => {
    const s = scene();
    const about = address('sprockets', 's1', [{ dimension: 'zone', value: 'east' }]);
    s.open(route('sprocket', { connection: 'north', name: 's1', zone: 'east' }), {
      title: 's1 · Sprocket',
      path: ['Acme', 'north', 'Widgets', 's1'],
      context: { plugin: { id: 'acme', name: 'Acme' }, connection: { id: 'north', name: 'North', visual: 'conn:acme/north' }, resource: { kind: 'Sprocket', name: 's1' }, resourceKey: keyOf(about) },
    });
    expect(record(s).page).toMatchObject({ plugin: 'acme', contribution: 'sprocket', kind: 'detail' });
    expect(record(s).subject).toEqual({ kind: 'resource', route: { connection: 'north' }, reference: { address: about }, label: 's1' });
    // The action host's instance is the same resource: it carries the incarnation the page displays.
    s.publish({ instance: { kind: 'resource', route: { connection: 'north' }, reference: { address: about, incarnation: 'rev-7' } } });
    expect(record(s).subject).toEqual({ kind: 'resource', route: { connection: 'north' }, reference: { address: about, incarnation: 'rev-7' }, label: 's1' });
    // An instance of another resource is not the page's subject.
    s.publish({ instance: instanceTarget('other', 'rev-1') });
    expect(record(s).subject).toEqual({ kind: 'resource', route: { connection: 'north' }, reference: { address: about }, label: 's1' });
  });

  it('has no subject for a detail page that has not read its resource yet', () => {
    const s = scene();
    s.open(route('sprocket', { connection: 'north', name: 's1' }));
    expect(record(s).subject).toBeUndefined();
  });

  it('says an overview is about its connection, a custom page about none, and holds the focus of both', () => {
    const s = scene();
    const tab = s.open(route('summary'));
    expect(record(s)).toMatchObject({ page: { kind: 'overview' }, connection: 'north', subject: { kind: 'connection', route: { connection: 'north' } } });
    const board = s.open(route('board'));
    expect(record(s).page.kind).toBe('custom');
    expect(record(s).subject).toBeUndefined();
    s.parts.set(s.parts.instance(board, s.tabs.getSnapshot().tabs[board].location)!, { focus: resource('w') });
    expect(record(s).focus).toMatchObject({ reference: { address: { id: 'w' } } });
    expect(tab).not.toBe(board);
  });

  it('reads a page of no connection in none', () => {
    const s = scene({ known: connectionStore([north]) });
    s.open({ plugin: 'acme', contribution: 'landing', params: {} });
    expect(record(s).page.kind).toBe('custom');
    expect(record(s).connection).toBeUndefined();
    expect(record(s).scope).toBeUndefined();
  });

  it('says the Graph page is about the plugin, the connection and the resource of its request, and about none without one', () => {
    const s = scene();
    const about = address('widgets', 'a');
    s.open({ plugin: 'host', contribution: 'graph', params: { plugin: 'acme', connection: 'north', resource: keyOf(about) } }, { title: 'Graph', path: [] });
    expect(record(s)).toMatchObject({
      page: { plugin: 'acme', contribution: 'graph', kind: 'graph' },
      connection: 'north',
      subject: { kind: 'resource', route: { connection: 'north' }, reference: { address: about } },
    });
    s.open({ plugin: 'host', contribution: 'graph', params: {} }, { title: 'Graph', path: [] });
    const bare = record(s);
    expect(bare.page).toMatchObject({ plugin: '', contribution: 'graph', kind: 'graph' });
    expect(bare.connection).toBeUndefined();
    expect(bare.subject).toBeUndefined();
    // A connection with no plugin names nothing: a key means nothing without its plugin.
    s.open({ plugin: 'host', contribution: 'graph', params: { connection: 'north' } }, { title: 'Graph', path: [] });
    expect(record(s).connection).toBeUndefined();
  });

  it('lets the Graph page focus a resource of another connection, and no other page', () => {
    const s = scene();
    const tab = s.open({ plugin: 'host', contribution: 'graph', params: { plugin: 'acme', connection: 'north' } });
    const linked: SubjectV1 = { kind: 'resource', route: { connection: 'south' }, reference: { address: address('widgets', 'x') } };
    s.parts.set(s.parts.instance(tab, s.tabs.getSnapshot().tabs[tab].location)!, { focus: linked });
    expect(record(s).focus).toMatchObject({ route: { connection: 'south' } });
  });

  it('says an extension view is about the connection the window verified, and has no focus', () => {
    const s = scene();
    const tab = s.open({ kind: 'extension-view', plugin: 'acme', point: 'sidebar', offer: 'peer/manager', connection: 'north' });
    expect(record(s)).toMatchObject({ page: { plugin: 'acme', contribution: 'sidebar', kind: 'extension-view' }, connection: 'north', subject: { kind: 'connection', route: { connection: 'north' } } });
    s.parts.set(s.parts.instance(tab, s.tabs.getSnapshot().tabs[tab].location)!, { focus: resource('w') });
    expect(record(s).focus).toBeUndefined();
    s.connections?.set({ connections: [connection('acme', 'north', 'North', 'disconnected'), south] });
    expect(record(s).subject).toBeUndefined();
    expect(record(s).connection).toBe('north');
  });

  it('says a page of the host is a page of the host with nothing about it', () => {
    const s = scene();
    s.open({ plugin: 'host', contribution: 'plugins', params: {} }, { title: 'Plugins', path: [] });
    expect(record(s)).toEqual({ v: 1, visit: s.tabs.getSnapshot().activeVisit, page: { plugin: 'host', contribution: 'plugins', kind: 'host', title: 'Plugins', crumbs: [] }, unsaved: false });
  });

  it('says a page of a plugin that is not ready is a page of the host, with the plugin it was for', () => {
    const s = scene({ entries: [{ id: 'acme', name: 'Acme', phase: 'loading' }] });
    s.open(route('widgets'));
    expect(record(s)).toMatchObject({ page: { plugin: 'acme', contribution: 'widgets', kind: 'host' } });
    expect(record(s).connection).toBeUndefined();
  });

  it('says the connection a page is read in when the route names none and the plugin has one', () => {
    const s = scene({ known: connectionStore([north]) });
    s.open({ plugin: 'acme', contribution: 'widgets', params: {} });
    expect(record(s).connection).toBe('north');
    const two = scene();
    two.open({ plugin: 'acme', contribution: 'widgets', params: {} });
    expect(record(two).connection).toBeUndefined();
  });

  it('says the scope: the facet a detail page names, else the oneOf choices of the window, and nothing for every value', () => {
    const s = scene();
    s.open(route('widgets'));
    expect(record(s).scope).toBeUndefined();
    s.scopes.set('acme', 'north', zone, ['east', 'west']);
    expect(record(s).scope).toEqual([{ dimension: 'zone', values: ['east', 'west'] }]);
    s.scopes.set('acme', 'north', zone, []);
    expect(record(s).scope).toBeUndefined();
    s.scopes.set('acme', 'north', zone, ['west']);
    s.open(route('sprocket', { connection: 'north', name: 's1', zone: 'east' }));
    expect(record(s).scope).toEqual([{ dimension: 'zone', values: ['east'] }]);
  });

  it('says the scope of a detail page whose identity names two dimensions as both, never the window\'s choice', () => {
    const rack = { ...zone, dimension: 'rack', label: 'Rack' } as const;
    const pair = stub('detail', { definition: { kind: 'Pair', identity: { name: 'name', facets: ['zone', 'rack'] } } });
    const s = scene({ entries: [{ id: 'acme', name: 'Acme', phase: 'ready', generation: 'first', contribution: { ...contribution, scopes: [zone, rack], pages: { ...contribution.pages, pair } } }] });
    s.scopes.set('acme', 'north', zone, ['west']);
    s.open(route('pair', { connection: 'north', name: 'p1', zone: 'east', rack: 'r1' }));
    expect(record(s).scope).toEqual([{ dimension: 'zone', values: ['east'] }, { dimension: 'rack', values: ['r1'] }]);
    s.open(route('pair', { connection: 'north', name: 'p1', zone: 'east' }));
    expect(record(s).scope).toEqual([{ dimension: 'zone', values: ['east'] }]);
  });

  it('reads an extension view that names no connection in none, whatever connections the plugin has, and with no scope', () => {
    const s = scene({ known: connectionStore([north]) });
    s.scopes.set('acme', 'north', zone, ['east']);
    s.open({ kind: 'extension-view', plugin: 'acme', point: 'sidebar', offer: 'peer/manager' });
    const held = record(s);
    expect(held.page.kind).toBe('extension-view');
    expect(held.connection).toBeUndefined();
    expect(held.subject).toBeUndefined();
    expect(held.scope).toBeUndefined();
  });

  const frameOf = (about: PageFrame['about']): PageFrame => ({ tab: { title: 's1 · Sprocket', icon: 'box' }, path: [], scope: [], about });

  it('takes the resource of a detail route that names no connection from the frame, bound to the connection it was read in', () => {
    const s = scene({ known: connectionStore([north]) });
    const unnamed: Route = { plugin: 'acme', contribution: 'sprocket', params: { name: 's1' } };
    s.open(unnamed, { title: 's1 · Sprocket', path: [], context: { plugin: { id: 'acme', name: 'Acme' }, resource: { kind: 'Sprocket', name: 's1' } } });
    expect(record(s).connection).toBe('north');
    expect(record(s).subject).toBeUndefined();
    const about = address('sprockets', 's1');
    s.frames.publish(routeKey(unnamed), frameOf({ resourceKey: keyOf(about), connection: 'north' }));
    expect(record(s).subject).toMatchObject({ kind: 'resource', route: { connection: 'north' }, reference: { address: about }, label: 's1' });
    // The plugin's only connection becomes another while the frame is the one the page published in the first: the resource is not recast as the other's.
    s.connections?.set({ connections: [south] });
    expect(record(s).connection).toBe('south');
    expect(record(s).subject).toBeUndefined();
    s.frames.publish(routeKey(unnamed), frameOf({ resourceKey: keyOf(about), connection: 'south' }));
    expect(record(s).subject).toMatchObject({ route: { connection: 'south' }, reference: { address: about } });
  });

  it('says the unsaved flag of the tab', () => {
    const s = scene();
    const tab = s.open(route('board'));
    expect(record(s).unsaved).toBe(false);
    s.tabs.setUnsaved(tab, true);
    expect(record(s).unsaved).toBe(true);
  });
});

describe('the bottom panel in the record', () => {
  const sessionContext = { plugin: { id: 'acme', name: 'Acme' }, connection: { id: 'north', name: 'North', visual: 'conn:acme/north' }, resource: { kind: 'Worker', name: 'orders-api' } };

  it('says the tool on screen and its session\'s connection, never the session\'s title', () => {
    const s = scene();
    s.open(route('widgets'));
    expect(record(s).panel).toBeUndefined();
    const opened = s.panel.openSession(session('logs', 'acme', 'orders-api', { context: sessionContext }));
    expect(opened.status).toBe('done');
    const id = opened.status === 'done' ? opened.id : '';
    s.panel.revealSession(id);
    const before = record(s);
    expect(before.panel).toEqual({ tool: 'logs', subject: { kind: 'connection', route: { connection: 'north' } } });
    // A terminal program sets its own title: the record does not change at all.
    s.panel.retitleSession(id, 'SECRET-TITLE set by a program');
    expect(s.source.get()).toBe(before);
    expect(JSON.stringify(before)).not.toContain('SECRET-TITLE');
  });

  it('says the tool alone for a session that names no connection, and nothing once the panel is hidden', () => {
    const s = scene();
    s.open(route('widgets'));
    const opened = s.panel.openSession(session('terminal', 'acme', 'shell'));
    s.panel.revealSession(opened.status === 'done' ? opened.id : '');
    expect(record(s).panel).toEqual({ tool: 'terminal' });
    s.panel.hide();
    expect(record(s).panel).toBeUndefined();
  });
});

describe('a record that does not change', () => {
  it('is the same object for scroll, sort, typing in the filter, a detail sub-tab and a read again', () => {
    const s = scene();
    const tab = s.open(route('widgets'));
    s.publish({ type: typeTarget(), instance: instanceTarget('a') });
    const first = record(s);
    const facts = s.source.facts();
    const seen = new Set<unknown>([first]);
    let told = 0;
    const stop = s.source.subscribe(() => {
      told += 1;
    });
    for (const state of [{ scroll: { top: 40 } }, { sort: 'name', filter: 'al' }, { sort: 'name', filter: 'alp', tab: 'notes' }, { filter: 'alph' }]) {
      s.tabs.setPageState(tab, state);
      seen.add(s.source.get());
      seen.add(s.source.get());
    }

    // The page publishes what it published, and the window reads the same plugins and connections again.
    s.publish({ type: { ...typeTarget() }, instance: instanceTarget('a') });
    s.plugins.set([owner]);
    s.connections?.set({ connections: [north, south] });
    seen.add(s.source.get());
    stop();
    expect(seen.size).toBe(1);
    expect(s.source.facts()).toBe(facts);
    expect(told).toBe(0);
  });

  it('is a new object when what it says changes, and says so once', () => {
    const s = scene();
    s.open(route('widgets'));
    s.publish({ type: typeTarget() });
    let told = 0;
    const stop = s.source.subscribe(() => {
      told += 1;
    });
    const before = record(s);
    s.publish({ type: typeTarget(), instance: instanceTarget('a') });
    expect(told).toBe(1);
    const after = record(s);
    expect(after).not.toBe(before);
    // What did not change is the same object in the new record.
    expect(after.page).toBe(before.page);
    expect(after.subject).toBe(before.subject);
    stop();
  });

  it('is told of nothing by a store that changes nothing in the record, and nothing after the last reader leaves', () => {
    const s = scene();
    const tab = s.open(route('widgets'));
    let told = 0;
    const stop = s.source.subscribe(() => {
      told += 1;
    });
    s.tabs.setPageState(tab, { filter: 'x' });
    s.plugins.set([owner]);
    expect(told).toBe(0);
    s.tabs.setUnsaved(tab, true);
    expect(told).toBe(1);
    stop();
    s.tabs.setUnsaved(tab, false);
    expect(told).toBe(1);
  });

  it('gives a new visit and nothing else new for a switch to another tab and back', () => {
    const s = scene();
    const first = s.open(route('widgets'), { title: 'Widgets', path: ['Acme'] });
    s.publish({ type: typeTarget() });
    const before = record(s);
    s.open(route('summary'));
    expect(record(s).page.contribution).toBe('summary');
    s.tabs.activate(first);
    s.publish({ type: typeTarget() });
    const after = record(s);
    expect(after.visit).not.toBe(before.visit);
    expect({ ...after, visit: before.visit }).toEqual(before);
  });
});

describe('what a page may write', () => {
  it('writes the focus of its own tab, and a page of a background tab never changes the record of the tab on screen', () => {
    const s = scene();
    const first = s.open(route('board'));
    const firstPage = s.source.instanceOf(first, s.tabs.getSnapshot().tabs[first].location);
    s.open(route('summary'));
    const shown = record(s);
    s.source.setFocus(firstPage!, resource('background'));
    expect(s.source.get()).toBe(shown);
    expect(s.parts.get(first)?.focus).toMatchObject({ reference: { address: { id: 'background' } } });
    s.tabs.activate(first);
    expect(record(s).focus).toMatchObject({ reference: { address: { id: 'background' } } });
  });

  it('names no selection that was read in another scope or connection than the page is read in, from the moment that changes', () => {
    const s = scene();
    const tab = s.open(route('widgets'));
    const page = s.source.instanceOf(tab, s.tabs.getSnapshot().tabs[tab].location)!;
    const selection = { count: 2, subjects: [resource('a'), resource('b')] };
    const readIn = () => readInOf('north', s.scopes.get('acme', 'north', [zone]));
    s.source.setSelection(page, selection, readIn());
    expect(record(s).selection).toEqual(selection);
    const told: Array<PageContextV1 | undefined> = [];
    s.source.subscribe(() => {
      told.push(s.source.get());
    });
    // The person chooses another zone: the record is of the new scope at once, and has none of what was selected in the old.
    s.scopes.set('acme', 'north', zone, ['east']);
    expect(record(s).scope).toEqual([{ dimension: 'zone', values: ['east'] }]);
    expect(record(s).selection).toBeUndefined();
    expect(told.at(-1)?.selection).toBeUndefined();
    // The page that was in the other scope has not told the store yet, and a tab that is not shown can wait for ever: nothing of it comes back with the tab.
    const other = s.open(route('gadgets'));
    s.tabs.activate(tab);
    expect(other).not.toBe(tab);
    expect(record(s).selection).toBeUndefined();
    // What is selected again in this scope is named.
    s.source.setSelection(page, selection, readIn());
    expect(record(s).selection).toEqual(selection);
    // And one read in another connection is not this page's.
    s.source.setSelection(page, selection, readInOf('south', s.scopes.get('acme', 'north', [zone])));
    expect(record(s).selection).toBeUndefined();
  });

  it('names a selection that says no scope: its writer bound it to none', () => {
    const s = scene();
    const tab = s.open(route('widgets'));
    const selection = { count: 1, subjects: [resource('a')] };
    s.parts.set(s.parts.instance(tab, s.tabs.getSnapshot().tabs[tab].location)!, { selection });
    s.scopes.set('acme', 'north', zone, ['east']);
    expect(record(s).selection).toEqual(selection);
  });

  it('keeps the selection when the focus is written, and the focus when a page writes none', () => {
    const s = scene();
    const tab = s.open(route('widgets'));
    const page = s.source.instanceOf(tab, s.tabs.getSnapshot().tabs[tab].location)!;
    const selection = { count: 1, subjects: [resource('a')] };
    s.parts.set(page, { selection });
    s.source.setFocus(page, resource('b'));
    expect(s.parts.get(tab)).toMatchObject({ focus: { reference: { address: { id: 'b' } } }, selection: { count: 1 } });
    s.source.setFocus(page, undefined);
    expect(s.parts.get(tab)).toMatchObject({ selection: { count: 1 } });
    expect(s.parts.get(tab)?.focus).toBeUndefined();
  });

  it('refuses the write of a page the tab has left', () => {
    const s = scene();
    const tab = s.open(route('board'));
    const held = s.source.instanceOf(tab, s.tabs.getSnapshot().tabs[tab].location)!;
    s.tabs.navigate(tab, { route: route('summary') });
    s.source.setFocus(held, resource('late'));
    expect(s.parts.get(tab)).toBeUndefined();
    expect(record(s).focus).toBeUndefined();
  });

  it('drops the parts of a tab that closes', () => {
    const s = scene();
    const tab = s.open(route('board'));
    s.source.setFocus(s.source.instanceOf(tab, s.tabs.getSnapshot().tabs[tab].location)!, resource('w'));
    expect(s.parts.get(tab)).toBeDefined();
    s.tabs.close(tab);
    expect(s.parts.get(tab)).toBeUndefined();
  });
});

describe('what a page may apply', () => {
  // The window's own facts and the evidence the page published, read when the page runs the apply: the request names a record, and only the record on screen passes.
  const applyTo = (id: string, connection = 'north', incarnation = 'one'): ActionRequest => ({
    route: { connection }, action: APPLY_ACTION, reference: { address: address('widgets', id), incarnation }, input: { kind: 'null' },
  });
  const gate = (s: Scene): PageApplyWindow => ({ facts: () => s.source.facts(), evidence: () => s.actionEvidence() });

  it('the record the page on screen published and read, in its connection', () => {
    const s = scene();
    s.open(route('widgets'));
    s.publish({ type: typeTarget(), instance: instanceTarget('a', 'one') });
    expect(pageMayApply(gate(s), 'acme', applyTo('a'))).toBe(true);
    expect(pageMayApply(gate(s), 'other', applyTo('a'))).toBe(false);
    expect(pageMayApply(gate(s), 'acme', applyTo('a', 'south'))).toBe(false);
    expect(pageMayApply(gate(s), 'acme', applyTo('b'))).toBe(false);
    expect(pageMayApply(gate(s), 'acme', applyTo('a', 'north', 'two'))).toBe(false);
  });

  it('nothing once the page is in the background, or moved on to another record after it previewed', () => {
    const s = scene();
    const first = s.open(route('widgets'));
    s.publish({ type: typeTarget(), instance: instanceTarget('a', 'one') });
    s.open(route('board'));
    expect(pageMayApply(gate(s), 'acme', applyTo('a'))).toBe(false);
    s.tabs.activate(first);
    s.publish({ type: typeTarget(), instance: instanceTarget('b', 'one') });
    expect(pageMayApply(gate(s), 'acme', applyTo('a'))).toBe(false);
    expect(pageMayApply(gate(s), 'acme', applyTo('b'))).toBe(true);
  });

  it('nothing for a record of no connection the window proved', () => {
    const s = scene({ known: null });
    s.open(route('widgets'));
    s.publish({ type: typeTarget(), instance: instanceTarget('a', 'one') });
    expect(pageMayApply(gate(s), 'acme', applyTo('a'))).toBe(false);
  });
});

describe('what the record holds', () => {
  it('holds no text of a row, a log or a terminal: only labels', () => {
    const s = scene();
    const tab = s.open(route('widgets'), { title: 'Widgets', path: ['Acme', 'Widgets'] });
    s.publish({ type: typeTarget(), instance: instanceTarget('a', 'one', 'alpha') });
    const opened = s.panel.openSession(session('logs', 'acme', 'SECRET-LOG line one', { context: { plugin: { id: 'acme', name: 'Acme' }, connection: { id: 'north', name: 'North', visual: 'conn:acme/north' } } }));
    s.panel.revealSession(opened.status === 'done' ? opened.id : '');
    s.parts.set(s.parts.instance(tab, s.tabs.getSnapshot().tabs[tab].location)!, { selection: { count: 1, subjects: [resource('a', 'widgets', { label: 'alpha' })] } });
    const text = JSON.stringify(record(s));
    expect(text).not.toContain('SECRET');
    expect(text).toContain('alpha');
    expect(JSON.parse(text)).toEqual(record(s));
  });

  it('keeps one record for each window: two windows hold two', () => {
    const a = scene();
    const b = scene();
    a.open(route('widgets'));
    b.open(route('summary'));
    expect(record(a).page.contribution).toBe('widgets');
    expect(record(b).page.contribution).toBe('summary');
    a.open(route('board'));
    expect(record(b).page.contribution).toBe('summary');
  });

  it('has a record under 8 KiB for a list with 20 selected subjects', () => {
    const s = scene();
    const tab = s.open(route('widgets'), { title: 'Widgets', path: ['Acme', 'north', 'Widgets'] });
    s.publish({ type: typeTarget() });
    const subjects = Array.from({ length: 20 }, (_, at) => resource(`row-${String(at)}`, 'widgets', { label: `Widget ${String(at)}` }));
    s.parts.set(s.parts.instance(tab, s.tabs.getSnapshot().tabs[tab].location)!, { selection: { count: 25, subjects } });
    const held = record(s);
    expect(held.selection?.count).toBe(25);
    expect(held.selection?.subjects).toHaveLength(20);
    expect(new TextEncoder().encode(JSON.stringify(held)).length).toBeLessThanOrEqual(8192);
  });
});
