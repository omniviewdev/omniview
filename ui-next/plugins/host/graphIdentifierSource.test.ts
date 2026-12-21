import { addressKey } from '@omniviewdev/runtime/api';
import type { GraphMatch, GraphMatches } from '@omniviewdev/runtime/models';
import type { ContributionV1, DetailPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPaletteStore, type PaletteStore, type TabsStore } from '../../shell';
import { createGraphDouble } from '../../testing/graphDouble';
import { acme } from '../testing';
import type { HostConnection } from './connections/types';
import { graphIdentifierSource, resolveIdentifier } from './graphIdentifierSource';
import type { PluginEntry } from './pluginStore';
import { openResolvedResource } from './resourceSearch';

// The palette's identifier search, over the palette's own store and the one double of the graph history: a pasted identifier is one read of the hub with the text as it is, the resources that hold it are the rows, and Enter opens the page that shows the one chosen.
// The host and the palette know no plugin: the plugins here are invented (`acme`, `other`), and the identifier is the one the history's own fixtures use.

const GROUP = 'sg-0a1b2c3d4e5f60002';

const GADGET_PAGE: DetailPageV1 = {
  kind: 'detail',
  definition: { kind: 'Gadget', tile: { icon: 'box' }, identity: { name: 'name' }, tabs: [{ id: 'overview', label: 'Overview' }] },
  usePage: () => ({ scope: [], source: { state: { kind: 'ready' }, view: undefined, refreshing: false, refresh: async () => undefined } }),
};

const contributionOf = (resourceTarget: NonNullable<ContributionV1['palette']>['resourceTarget']): ContributionV1 => acme({ pages: { ...acme().pages, gadget: GADGET_PAGE }, palette: { resourceTarget } });
const ready = (id: string, contribution = contributionOf(({ type, id: name }) => (type === 'gadgets' ? { page: 'gadget', params: { name } } : undefined))): PluginEntry => ({ id, name: `${id} plugin`, phase: 'ready', contribution });

const connection = (plugin: string, key: string, state: HostConnection['state'] = 'connected'): HostConnection => ({ plugin, key, name: key, state, reason: undefined });

const holder = (plugin: string, connectionKey: string, type: string, id: string, scope = 'east', removed = false): GraphMatch => {
  const address = { provider: 'acme', authority: 'v1', type, scope: [{ dimension: 'bay', value: scope }], id };
  return {
    resource: { pluginID: plugin, route: { connection: connectionKey }, reference: { address, incarnation: 'i1' }, addressKey: addressKey(address) ?? '' },
    state: removed ? 'removed' : 'live',
    removed,
    removedAt: '',
    removedGap: '',
  };
};

const COVERAGE = { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '', beforeHistoryStart: false, skipped: [] };
const page = (matches: readonly GraphMatch[], over: Partial<GraphMatches> = {}): GraphMatches => ({ matches, next: '', coverage: COVERAGE, truncation: { truncated: false, causes: [] }, ...over });

function window(options: { readonly connections?: readonly HostConnection[]; readonly entries?: readonly PluginEntry[]; readonly offered?: boolean } = {}) {
  const { connections = [connection('acme', 'north'), connection('other', 'south')], entries = [ready('acme'), ready('other')], offered = true } = options;
  const graph = createGraphDouble();
  const open = vi.fn<TabsStore['open']>(() => ({ status: 'done', id: 'next', change: 'created', focused: true }));
  const location = { route: { plugin: 'acme', contribution: 'widgets', params: {} } };
  const tabs = { open, getSnapshot: () => ({ active: 'current', activeVisit: 1, tabs: { current: { location } } }) } as unknown as TabsStore;
  const refused = vi.fn<(message: string) => void>();
  const store: PaletteStore = createPaletteStore({
    open: (destination, how) => tabs.open(destination, how),
    openDeferred: openResolvedResource(resolveIdentifier, { getSnapshot: () => entries, subscribe: () => () => undefined }, tabs, () => undefined, refused),
    onError: () => undefined,
  });
  const source = graphIdentifierSource({ find: graph.reads.find, offered: () => offered, connections: () => connections, connectionName: (plugin, key) => (plugin === 'other' ? `Other ${key}` : undefined) });
  expect(store.registerProvider({ plugin: 'host', pluginName: 'Omniview', ...source })).toMatchObject({ ok: true });
  return { graph, store, open, refused };
}

const type = async (store: PaletteStore, text: string): Promise<void> => {
  store.open({});
  store.setQuery(text);
  await vi.advanceTimersByTimeAsync(200);
};

const rows = (store: PaletteStore) => store.getSnapshot().rows.filter((row) => row.section.endsWith('identifiers'));

// The search is read when the first identifier is searched; a test that runs on fake timers has it read before, so that reading it waits on nothing.
beforeAll(async () => {
  await import('./graphIdentifierSearch');
});

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('a pasted identifier', () => {
  it('is one read of the hub with the text as it is, and the resources that hold it are rows, of every plugin and connection the hub answered', async () => {
    const { graph, store } = window();
    await type(store, `  ${GROUP} `);

    expect(graph.calls.find).toHaveLength(1);
    expect(graph.calls.find[0]?.request).toEqual({ target: { pluginID: 'acme', route: { connection: 'north' } }, identifier: GROUP, limit: 20 });

    graph.calls.find[0]?.resolve(page([holder('acme', 'north', 'gadgets', 'pump'), holder('other', 'south', 'gadgets', 'valve', 'west')]));
    await vi.advanceTimersByTimeAsync(0);

    expect(rows(store).map((row) => [row.title.text, row.resourceContext])).toEqual([
      ['pump', { kindLabel: 'gadgets', kindVisual: expect.any(String), scope: 'east', connection: 'north' }],
      ['valve', { kindLabel: 'gadgets', kindVisual: expect.any(String), scope: 'west', connection: 'Other south' }],
    ]);
    expect(store.getSnapshot().sources.find((one) => one.id === 'host:identifiers')?.state).toBe('ready');
    expect(graph.calls.find).toHaveLength(1);
  });

  it('asks once for a word that is no identifier, and lists nothing for the hub\'s empty answer', async () => {
    const { graph, store } = window();
    await type(store, 'pump');

    expect(graph.calls.find).toHaveLength(1);
    expect(graph.calls.find[0]?.request.identifier).toBe('pump');
    graph.calls.find[0]?.resolve(page([]));
    await vi.advanceTimersByTimeAsync(0);

    expect(rows(store)).toEqual([]);
    expect(store.getSnapshot().sources.find((one) => one.id === 'host:identifiers')?.state).toBe('ready');
  });

  it('ends the read of a superseded ask', async () => {
    const { graph, store } = window();
    await type(store, 'sg-0a1b');
    expect(graph.calls.find).toHaveLength(1);
    expect(graph.calls.find[0]?.cancelled()).toBe(false);

    store.setQuery(GROUP);
    await vi.advanceTimersByTimeAsync(200);

    expect(graph.calls.find[0]?.cancelled()).toBe(true);
    expect(graph.calls.find).toHaveLength(2);
    expect(graph.calls.find[1]?.request.identifier).toBe(GROUP);
    expect(graph.calls.find[1]?.cancelled()).toBe(false);
  });

  it('marks the source partial while the live index is being built, and when the hub cut the page', async () => {
    const indexing = { plugin: 'other', connection: 'south', type: 'gadgets', state: 'cold' as const };
    const cold = window();
    await type(cold.store, GROUP);
    cold.graph.calls.find[0]?.resolve(page([holder('acme', 'north', 'gadgets', 'pump')], { coverage: { ...COVERAGE, indexing: [indexing] } }));
    await vi.advanceTimersByTimeAsync(0);
    expect(cold.store.getSnapshot().sources.find((one) => one.id === 'host:identifiers')).toMatchObject({ state: 'partial', rows: 1 });

    const cut = window();
    await type(cut.store, GROUP);
    cut.graph.calls.find[0]?.resolve(page([holder('acme', 'north', 'gadgets', 'pump')], { truncation: { truncated: true, causes: ['rows'] } }));
    await vi.advanceTimersByTimeAsync(0);
    expect(cut.store.getSnapshot().sources.find((one) => one.id === 'host:identifiers')).toMatchObject({ state: 'partial', rows: 1 });
  });

  it('asks nothing when no connection is open, and nothing in a build with no history', async () => {
    const closed = window({ connections: [connection('acme', 'north', 'disconnected'), connection('other', 'south', 'connecting')] });
    await type(closed.store, GROUP);
    expect(closed.graph.calls.find).toHaveLength(0);

    const absent = window({ offered: false });
    await type(absent.store, GROUP);
    expect(absent.graph.calls.find).toHaveLength(0);
  });

  it('reads through a connection that is open, and keeps only the resources of the plugin the palette is narrowed to', async () => {
    const { graph, store } = window({ connections: [connection('acme', 'north', 'disconnected'), connection('other', 'south')] });
    store.open({ scope: [{ kind: 'plugin', id: 'other', label: 'Other', plugin: 'other', noun: 'plugin', icon: 'box' }] });
    store.setQuery(GROUP);
    await vi.advanceTimersByTimeAsync(200);

    expect(graph.calls.find[0]?.request.target).toEqual({ pluginID: 'other', route: { connection: 'south' } });
    graph.calls.find[0]?.resolve(page([holder('acme', 'north', 'gadgets', 'pump'), holder('other', 'south', 'gadgets', 'valve')]));
    await vi.advanceTimersByTimeAsync(0);
    expect(rows(store).map((row) => row.title.text)).toEqual(['valve']);
  });

  it('shows a failed read as the source\'s own error, never as an empty list', async () => {
    const { graph, store } = window();
    await type(store, GROUP);
    graph.calls.find[0]?.reject(new Error('refused'));
    await vi.advanceTimersByTimeAsync(0);

    expect(rows(store)).toEqual([]);
    expect(store.getSnapshot().sources.find((one) => one.id === 'host:identifiers')).toMatchObject({ state: 'error', message: 'Identifiers could not be searched.' });
  });
});

describe('choosing a row', () => {
  it('opens the page of the plugin that serves the resource, in the connection it is in, through the tab model', async () => {
    const { graph, store, open } = window();
    await type(store, GROUP);
    graph.calls.find[0]?.resolve(page([holder('other', 'south', 'gadgets', 'valve', 'west')]));
    await vi.advanceTimersByTimeAsync(0);

    const row = rows(store)[0];
    const result = store.activate(row?.id);
    expect(result.status).toBe('resolving');
    if (result.status === 'resolving') {
      await result.done;
    }

    expect(open).toHaveBeenCalledOnce();
    expect(open.mock.calls[0]?.[0]).toEqual({ route: { plugin: 'other', contribution: 'gadget', params: { name: 'valve', connection: 'south' } } });
  });

  it('opens nothing for a kind its plugin shows no page for, and says so', async () => {
    const { graph, store, open } = window();
    await type(store, GROUP);
    graph.calls.find[0]?.resolve(page([holder('other', 'south', 'sprockets', 'cog')]));
    await vi.advanceTimersByTimeAsync(0);

    const result = store.activate(rows(store)[0]?.id);
    if (result.status === 'resolving') {
      await result.done;
    }

    expect(open).not.toHaveBeenCalled();
    expect(store.getSnapshot().notice).toBe('No detail page is available for this resource.');
  });

  it('lists a resource that is gone as unavailable, with no way to open it', async () => {
    const { graph, store, open } = window();
    await type(store, GROUP);
    graph.calls.find[0]?.resolve(page([holder('acme', 'north', 'gadgets', 'pump', 'east', true)]));
    await vi.advanceTimersByTimeAsync(0);

    const row = rows(store)[0];
    expect(row?.availability).toMatchObject({ state: 'unavailable', reason: 'Removed' });
    expect(store.activate(row?.id)).toMatchObject({ status: 'refused', reason: 'unavailable' });
    expect(open).not.toHaveBeenCalled();
  });
});

describe('a reference that this source did not write', () => {
  it('names nothing', async () => {
    const signal = new AbortController().signal;
    await expect(resolveIdentifier('0b2d3a52-8f0f-4a23-9c1c-2f5d8b7c9e10', signal)).resolves.toBeUndefined();
    await expect(resolveIdentifier('identifier:not json', signal)).resolves.toBeUndefined();
    await expect(resolveIdentifier('identifier:["acme","north","not a key",""]', signal)).resolves.toBeUndefined();
    await expect(resolveIdentifier('identifier:["acme","north"]', signal)).resolves.toBeUndefined();
  });
});
