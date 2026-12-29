import { addressKey } from '@omniviewdev/runtime/api';
import type { GraphMatch, GraphMatches } from '@omniviewdev/runtime/models';
import type { ContributionV1, DetailPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPaletteStore, type PaletteStore, type TabsStore } from '../../../shell';
import type { Chip } from '../../../shell/core/palette/types';
import type { RecordedState } from '../../../shell/settings/model/recordedConnections';
import { createGraphDouble } from '../../../testing/graphDouble';
import { acme } from '../../testing';
import type { HostConnection } from '../../../shell/connections/types';
import {
  graphIdentifierSource,
  looksLikeIdentifier,
  resolveIdentifier,
} from './graphIdentifierSource';
import type { PluginEntry } from '../../loader/pluginStore';
import { openResolvedResource } from './resourceSearch';

// The palette's identifier search, over the palette's own store and the one double of the graph history: a pasted identifier is one read of the hub with the text as it is, the resources that hold it are the rows, and Enter opens the page that shows the one chosen.
// The host and the palette know no plugin: the plugins here are invented (`acme`, `other`), and the identifier is the one the history's own fixtures use.

const GROUP = 'sg-0a1b2c3d4e5f60002';

const GADGET_PAGE: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/gadgets',
  definition: {
    kind: 'Gadget',
    tile: { icon: 'box' },
    identity: { name: 'name' },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: () => ({
    scope: [],
    source: {
      state: { kind: 'ready' },
      view: undefined,
      refreshing: false,
      refresh: async () => undefined,
    },
  }),
};

const contributionOf = (
  resourceTarget: NonNullable<ContributionV1['palette']>['resourceTarget'],
): ContributionV1 =>
  acme({ pages: { ...acme().pages, gadget: GADGET_PAGE }, palette: { resourceTarget } });
const ready = (
  id: string,
  contribution = contributionOf(({ type, id: name }) =>
    type === 'gadgets' ? { page: 'gadget', params: { name } } : undefined,
  ),
): PluginEntry => ({ id, name: `${id} plugin`, phase: 'ready', contribution });

const connection = (
  plugin: string,
  key: string,
  state: HostConnection['state'] = 'connected',
): HostConnection => ({ plugin, key, name: key, state, reason: undefined });

const holder = (
  plugin: string,
  connectionKey: string,
  type: string,
  id: string,
  scope = 'east',
  removed = false,
): GraphMatch => {
  const address = {
    provider: 'acme',
    authority: 'v1',
    type,
    scope: [{ dimension: 'bay', value: scope }],
    id,
  };
  return {
    resource: {
      pluginID: plugin,
      route: { connection: connectionKey },
      reference: { address, incarnation: 'i1' },
      addressKey: addressKey(address) ?? '',
    },
    state: removed ? 'removed' : 'live',
    removed,
    removedAt: '',
    removedGap: '',
  };
};

const COVERAGE = {
  partial: false,
  unobserved: [],
  unobservedTotal: 0,
  historyStart: '',
  beforeHistoryStart: false,
  skipped: [],
};
const page = (matches: readonly GraphMatch[], over: Partial<GraphMatches> = {}): GraphMatches => ({
  matches,
  next: '',
  coverage: COVERAGE,
  truncation: { truncated: false, causes: [] },
  ...over,
});

/** The setting of the connections the person records: every one but the ones left out (`all`), or only the ones named (`chosen`). */
const recording = (
  recorded: 'all' | readonly string[],
): { readonly getSnapshot: () => RecordedState } => ({
  getSnapshot: () => ({
    phase: 'ready',
    mode: recorded === 'all' ? 'all' : 'chosen',
    chosen:
      recorded === 'all'
        ? []
        : recorded.map((entry) => ({
            plugin: entry.split('/')[0] ?? '',
            connection: entry.split('/')[1] ?? '',
          })),
    excluded: [],
    on: true,
    weakLinks: false,
    noticed: true,
  }),
});

type Options = {
  readonly connections?: readonly HostConnection[];
  readonly entries?: readonly PluginEntry[];
  readonly offered?: boolean;
  /** The connections the person records, as `plugin/connection`. */
  readonly recorded?: 'all' | readonly string[];
  readonly active?: { readonly pluginID: string; readonly connectionID: string };
};

function window(options: Options = {}) {
  const {
    connections = [connection('acme', 'north'), connection('other', 'south')],
    entries = [ready('acme'), ready('other')],
    offered = true,
    recorded = 'all',
    active,
  } = options;
  const graph = createGraphDouble();
  const open = vi.fn<TabsStore['open']>(() => ({
    status: 'done',
    id: 'next',
    change: 'created',
    focused: true,
  }));
  const location = { route: { plugin: 'acme', contribution: 'widgets', params: {} } };
  const tabs = {
    open,
    getSnapshot: () => ({ active: 'current', activeVisit: 1, tabs: { current: { location } } }),
  } as unknown as TabsStore;
  const refused = vi.fn<(message: string) => void>();
  const store: PaletteStore = createPaletteStore({
    open: (destination, how) => tabs.open(destination, how),
    openDeferred: openResolvedResource(
      resolveIdentifier,
      { getSnapshot: () => entries, subscribe: () => () => undefined },
      tabs,
      () => undefined,
      refused,
    ),
    onError: () => undefined,
  });
  const source = graphIdentifierSource({
    find: graph.reads.find,
    offered: () => offered,
    connections: () => connections,
    recorded: recording(recorded),
    active: () => active,
    connectionName: (plugin, key) => (plugin === 'other' ? `Other ${key}` : undefined),
  });
  expect(
    store.registerProvider({ plugin: 'host', pluginName: 'Omniview', ...source }),
  ).toMatchObject({ ok: true });
  return { graph, store, open, refused };
}

const type = async (store: PaletteStore, text: string, scope?: readonly Chip[]): Promise<void> => {
  store.open(scope === undefined ? {} : { scope });
  store.setQuery(text);
  await vi.advanceTimersByTimeAsync(200);
};

const rows = (store: PaletteStore) =>
  store.getSnapshot().rows.filter((row) => row.section.endsWith('identifiers'));
const sourceOf = (store: PaletteStore) =>
  store.getSnapshot().sources.find((one) => one.id === 'host:identifiers');

/** What the hub says of a connection that nothing is recorded of: the class `UNAVAILABLE`. */
const NOT_RECORDED = {
  code: 'UNAVAILABLE',
  title: 'Unavailable',
  message: 'No history is recorded for connection north.',
};

const chip = (kind: Chip['kind'], id: string, plugin = 'other'): Chip => ({
  kind,
  id,
  label: id,
  plugin,
  noun: kind,
  icon: 'box',
});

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
    expect(graph.calls.find[0]?.request).toEqual({
      target: { pluginID: 'acme', route: { connection: 'north' } },
      identifier: GROUP,
      limit: 20,
      includeRemoved: true,
    });

    graph.calls.find[0]?.resolve(
      page([
        holder('acme', 'north', 'gadgets', 'pump'),
        holder('other', 'south', 'gadgets', 'valve', 'west'),
      ]),
    );
    await vi.advanceTimersByTimeAsync(0);

    expect(rows(store).map((row) => [row.title.text, row.resourceContext])).toEqual([
      [
        'pump',
        {
          kindLabel: 'gadgets',
          kindVisual: expect.any(String),
          scope: 'east',
          connection: 'north',
        },
      ],
      [
        'valve',
        {
          kindLabel: 'gadgets',
          kindVisual: expect.any(String),
          scope: 'west',
          connection: 'Other south',
        },
      ],
    ]);
    expect(sourceOf(store)?.state).toBe('ready');
    expect(graph.calls.find).toHaveLength(1);
  });

  it("asks once for a word that is no identifier, and lists nothing for the hub's empty answer", async () => {
    const { graph, store } = window();
    await type(store, 'pumpkin');

    expect(graph.calls.find).toHaveLength(1);
    expect(graph.calls.find[0]?.request.identifier).toBe('pumpkin');
    graph.calls.find[0]?.resolve(page([]));
    await vi.advanceTimersByTimeAsync(0);

    expect(rows(store)).toEqual([]);
    expect(sourceOf(store)?.state).toBe('ready');
  });

  it('lists nothing when the hub sends no list for a find that nothing holds', async () => {
    const { graph, store } = window();
    await type(store, GROUP);
    graph.calls.find[0]?.resolve({ ...page([]), matches: null } as unknown as GraphMatches);
    await vi.advanceTimersByTimeAsync(0);

    expect(rows(store)).toEqual([]);
    expect(sourceOf(store)?.state).toBe('ready');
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

  it('marks the source partial while the live index is being built, when the hub cut the page, and when a connection did not answer', async () => {
    const indexing = {
      plugin: 'other',
      connection: 'south',
      type: 'gadgets',
      state: 'cold' as const,
    };
    const answers: ReadonlyArray<Partial<GraphMatches>> = [
      { coverage: { ...COVERAGE, indexing: [indexing] } },
      { truncation: { truncated: true, causes: ['rows'] } },
      { coverage: { ...COVERAGE, partial: true } },
    ];
    for (const answer of answers) {
      const one = window();
      await type(one.store, GROUP);
      one.graph.calls.find[0]?.resolve(page([holder('acme', 'north', 'gadgets', 'pump')], answer));
      await vi.advanceTimersByTimeAsync(0);
      expect(sourceOf(one.store)).toMatchObject({ state: 'partial', rows: 1 });
    }
  });

  it("shows a failed read as the source's own error, never as an empty list", async () => {
    const { graph, store } = window({ recorded: [] });
    await type(store, GROUP);
    graph.calls.find[0]?.reject(new Error('refused'));
    await vi.advanceTimersByTimeAsync(0);

    expect(rows(store)).toEqual([]);
    expect(sourceOf(store)).toMatchObject({
      state: 'error',
      message: 'Identifiers could not be searched.',
    });
  });
});

describe('when the source is asked', () => {
  it('is asked of text that may be an identifier, and of nothing a person types as a sentence or a short word', async () => {
    expect(['sg-0a1b2c', 'a.b', 'arn:x', 'a/b', 'abcdef'].map(looksLikeIdentifier)).toEqual([
      true,
      true,
      true,
      true,
      true,
    ]);
    expect(
      ['pump', 'open settings', 'new terminal', 'a b.c', 'abcde'].map(looksLikeIdentifier),
    ).toEqual([false, false, false, false, false]);

    for (const text of ['pump', 'open settings']) {
      const { graph, store } = window();
      await type(store, text);
      expect(graph.calls.find, text).toHaveLength(0);
    }
  });

  it('asks nothing when no connection is open, and nothing in a build with no history', async () => {
    const closed = window({
      connections: [
        connection('acme', 'north', 'disconnected'),
        connection('other', 'south', 'connecting'),
      ],
    });
    await type(closed.store, GROUP);
    expect(closed.graph.calls.find).toHaveLength(0);

    const absent = window({ offered: false });
    await type(absent.store, GROUP);
    expect(absent.graph.calls.find).toHaveLength(0);
  });

  it('asks nothing under a chip past the plugin: a connection, a type or a resource', async () => {
    for (const under of [
      chip('scope', 'south'),
      chip('type', 'gadgets'),
      chip('resource', 'valve'),
    ]) {
      const { graph, store } = window();
      await type(store, GROUP, [chip('plugin', 'other'), under]);
      expect(graph.calls.find, under.kind).toHaveLength(0);
    }
  });
});

describe('the connection the read is made through', () => {
  it('is one that the person records, over one that is live only', async () => {
    const { graph, store } = window({ recorded: ['other/south'] });
    await type(store, GROUP);

    expect(graph.calls.find[0]?.request).toMatchObject({
      target: { pluginID: 'other', route: { connection: 'south' } },
      includeRemoved: true,
    });
    graph.calls.find[0]?.resolve(page([holder('acme', 'north', 'gadgets', 'pump')]));
    await vi.advanceTimersByTimeAsync(0);
    expect(sourceOf(store)).toMatchObject({ state: 'ready', rows: 1 });
  });

  it('is the one the page on screen is read in, among the connections that are recorded, else the first', async () => {
    const connections = [
      connection('acme', 'north'),
      connection('acme', 'west'),
      connection('other', 'south'),
    ];
    const onScreen = window({
      connections,
      recorded: 'all',
      active: { pluginID: 'other', connectionID: 'south' },
    });
    await type(onScreen.store, GROUP);
    expect(onScreen.graph.calls.find[0]?.request.target).toEqual({
      pluginID: 'other',
      route: { connection: 'south' },
    });

    const recorded = window({
      connections,
      recorded: ['acme/west', 'other/south'],
      active: { pluginID: 'acme', connectionID: 'north' },
    });
    await type(recorded.store, GROUP);
    expect(recorded.graph.calls.find[0]?.request.target).toEqual({
      pluginID: 'acme',
      route: { connection: 'west' },
    });
  });

  it('is the one connection the window can search when none is recorded, and the answer says that it is the only one', async () => {
    const { graph, store } = window({
      recorded: [],
      active: { pluginID: 'other', connectionID: 'south' },
    });
    await type(store, GROUP);

    expect(graph.calls.find[0]?.request).toEqual({
      target: { pluginID: 'other', route: { connection: 'south' } },
      identifier: GROUP,
      limit: 20,
    });
    graph.calls.find[0]?.resolve(page([holder('other', 'south', 'gadgets', 'valve')]));
    await vi.advanceTimersByTimeAsync(0);

    expect(sourceOf(store)).toMatchObject({ state: 'partial', rows: 1 });
    expect(store.getSnapshot().runs.map((run) => run.label)).toContain(
      'Identifiers: Searched Other south only',
    );
  });

  it('asks again without the removed resources when the hub says that a connection the setting records has nothing recorded yet, and says that only that connection was searched', async () => {
    const { graph, store } = window();
    await type(store, GROUP);
    graph.calls.find[0]?.reject(NOT_RECORDED);
    await vi.advanceTimersByTimeAsync(0);

    expect(graph.calls.find).toHaveLength(2);
    expect(graph.calls.find[1]?.request).toEqual({
      target: { pluginID: 'acme', route: { connection: 'north' } },
      identifier: GROUP,
      limit: 20,
    });
    graph.calls.find[1]?.resolve(page([holder('acme', 'north', 'gadgets', 'pump')]));
    await vi.advanceTimersByTimeAsync(0);
    expect(sourceOf(store)).toMatchObject({ state: 'partial', rows: 1 });
    expect(store.getSnapshot().runs.map((run) => run.label)).toContain(
      'Identifiers: Searched north only',
    );
  });

  it("asks again for no other failure of a recorded read, which is the source's failure", async () => {
    for (const failure of [
      new Error('boom'),
      { code: 'FORBIDDEN', title: 'Forbidden', message: 'No.' },
      { code: 'TIMEOUT', title: 'Timeout', message: 'Slow.' },
    ]) {
      const { graph, store } = window();
      await type(store, GROUP);
      graph.calls.find[0]?.reject(failure);
      await vi.advanceTimersByTimeAsync(0);

      expect(graph.calls.find).toHaveLength(1);
      expect(sourceOf(store)).toMatchObject({
        state: 'error',
        message: 'Identifiers could not be searched.',
      });
    }
  });
});

describe('a source that answers late', () => {
  it("is cut short after its deadline: no rows, partial, and the hub read ended, while the palette's other sources are not held for the five seconds a source may take", async () => {
    const { graph, store } = window();
    await type(store, 'settings');
    expect(graph.calls.find).toHaveLength(1);

    // `type` ran the clock 200 ms: the debounce is 150, so the source was asked 50 ms ago.
    await vi.advanceTimersByTimeAsync(349);
    expect(graph.calls.find[0]?.cancelled()).toBe(false);
    expect(store.getSnapshot().searching).toBe(true);

    await vi.advanceTimersByTimeAsync(1);
    expect(graph.calls.find[0]?.cancelled()).toBe(true);
    expect(store.getSnapshot().searching).toBe(false);
    expect(rows(store)).toEqual([]);
    expect(sourceOf(store)).toMatchObject({ state: 'partial', rows: 0 });
  });

  it('is not cut short when it answers before its deadline', async () => {
    const { graph, store } = window();
    await type(store, GROUP);
    await vi.advanceTimersByTimeAsync(349);
    graph.calls.find[0]?.resolve(page([holder('acme', 'north', 'gadgets', 'pump')]));
    await vi.advanceTimersByTimeAsync(1000);

    expect(graph.calls.find[0]?.cancelled()).toBe(false);
    expect(sourceOf(store)).toMatchObject({ state: 'ready', rows: 1 });
  });
});

describe('a palette narrowed to a plugin', () => {
  it('asks for every match the hub holds and keeps the resources of that plugin, so that matches of others do not take its place', async () => {
    const { graph, store } = window({
      connections: [connection('acme', 'north', 'disconnected'), connection('other', 'south')],
    });
    await type(store, GROUP, [chip('plugin', 'other')]);

    expect(graph.calls.find[0]?.request).toMatchObject({
      target: { pluginID: 'other', route: { connection: 'south' } },
      limit: 250,
    });
    graph.calls.find[0]?.resolve(
      page([
        holder('acme', 'north', 'gadgets', 'pump'),
        holder('other', 'south', 'gadgets', 'valve'),
      ]),
    );
    await vi.advanceTimersByTimeAsync(0);
    expect(rows(store).map((row) => row.title.text)).toEqual(['valve']);
  });

  it('says that the answer is partial when the rows it keeps are fewer than the rows of that plugin the hub answered', async () => {
    const { graph, store } = window({ connections: [connection('other', 'south')] });
    await type(store, GROUP, [chip('plugin', 'other')]);
    graph.calls.find[0]?.resolve(
      page(
        Array.from({ length: 21 }, (_, index) =>
          holder('other', 'south', 'gadgets', `valve-${String(index).padStart(2, '0')}`),
        ),
      ),
    );
    await vi.advanceTimersByTimeAsync(0);

    expect(sourceOf(store)).toMatchObject({ state: 'partial', rows: 20 });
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
    expect(open.mock.calls[0]?.[0]).toEqual({
      route: {
        plugin: 'other',
        contribution: 'gadget',
        params: { name: 'valve', connection: 'south' },
      },
    });
  });

  it('opens nothing for a kind its plugin claims and maps to no page, and says so', async () => {
    const { graph, store, open } = window({
      entries: [
        ready('acme'),
        ready(
          'other',
          contributionOf(() => undefined),
        ),
      ],
    });
    await type(store, GROUP);
    graph.calls.find[0]?.resolve(page([holder('other', 'south', 'gadgets', 'cog')]));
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
    await expect(
      resolveIdentifier('0b2d3a52-8f0f-4a23-9c1c-2f5d8b7c9e10', signal),
    ).resolves.toBeUndefined();
    await expect(resolveIdentifier('identifier:not json', signal)).resolves.toBeUndefined();
    await expect(
      resolveIdentifier('identifier:["acme","north","not a key",""]', signal),
    ).resolves.toBeUndefined();
    await expect(resolveIdentifier('identifier:["acme","north"]', signal)).resolves.toBeUndefined();
  });
});
