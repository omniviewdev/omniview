import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { Activity, createElement } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { MenuHost } from '@omniviewdev/kit';
import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import { createTabsStore, type TabsStore } from '../../shell';
import { NOT_LIVE } from '../../shell/core/history/NotLive';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import type { HostConnections } from '../../plugins/host/connections';
import { createContributions, type PluginSource } from '../../plugins/host/contributions';
import { HOST_PLUGIN, registerHostPage, type HostPageDefinition } from '../../plugins/host/hostPages';
import { Published } from '../../plugins/host/published';
import type * as Api from '@omniviewdev/runtime/api';
import { createGraphDouble, deltaOf, type GraphDouble } from '../../testing/graphDouble';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import { GRAPH_PAGE, paramsOf } from '../route';
import { actionRun, address, catalogOf, changePage, coverageResult, edge, edgeChange, nodeChange, fakeConnections, fakeKinds, fakeRecorded, info, installDialog, joinsAnswer, keyOf, match, matches, neighbourhood, node, PLUGIN, recording, REQUEST, settle, version, versions, type FakeKinds } from '../testing';
import { createGraphPage, type GraphPageDeps } from './GraphPage';

// The page, whole, over a host that counts every call and answers when the test says. Its timers are the window's own (`setTimeout`) under the fake clock of the test: ten minutes pass with the host saying nothing, and what the page does in them is counted.

// What the page binds is what the double of the host says of it, for the window that is mounted (`mount`).
const graph = vi.hoisted(() => ({ use: undefined as ((binding: unknown) => unknown) | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => graph.use?.(binding),
}));

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const READ = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1), node('sprockets', 's2', 1, 'removed')], [edge(0, 1), edge(0, 2)]);
const NOW_MS = 1_700_000_000_000;
const TEN_MINUTES = 10 * 60 * 1000;
/** An instant of the wire, in microseconds, `ms` after the clock of the page. */
const instant = (ms: number): string => String((NOW_MS + ms) * 1000);

// The canvas is measured, so that the view is fitted when the graph is first drawn: the size of a box in a window.
beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 900 });
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: () => 600 });
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {
        return undefined;
      }

      unobserve() {
        return undefined;
      }

      disconnect() {
        return undefined;
      }
    },
  );
});

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

/** The window's timers, as `index.ts` makes them. */
const windowTimers: GraphPageDeps['timers'] = {
  after: (ms, run) => {
    const timer = setTimeout(run, ms);
    return () => {
      clearTimeout(timer);
    };
  },
};

type Mounted = {
  readonly history: GraphDouble;
  readonly kinds: FakeKinds;
  readonly container: HTMLElement;
  /** Shows or hides the tab, as the window does when another tab is chosen. */
  readonly show: (mode: 'visible' | 'hidden') => void;
};

/** A window with one Graph tab on `params`, over fakes, in a tab that is shown or hidden. */
function mount(params: Record<string, string> = paramsOf(REQUEST)): Mounted {
  const history = createGraphDouble();
  graph.use = history.bindings.use as (binding: unknown) => unknown;
  const kinds = fakeKinds();
  const connections = fakeConnections();
  const recorded = fakeRecorded();
  const deps: GraphPageDeps = {
    history: history.reads,
    kinds: kinds.port,
    recorded: () => recorded.source as unknown as RecordedStore,
    clock: { now: () => NOW_MS, tick: () => 0 },
    timers: windowTimers,
    unavailable: () => undefined,
  };
  const page: HostPageDefinition = createGraphPage(deps);
  registerHostPage(page);
  const plugins: PluginSource = { getSnapshot: () => [], subscribe: () => () => undefined };
  const tabs: TabsStore = createTabsStore({ contributions: createContributions({ plugins, frames: new Published() }) });
  tabs.open({ route: { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params } }, { how: 'new' });
  const tabId = tabs.getSnapshot().order[0] ?? '';
  const body = (mode: 'visible' | 'hidden') => <MenuHost><Activity mode={mode}>{createElement(page.Page, { tabs, tabId, plugins, onRetry: vi.fn(), openPlugin: vi.fn(), connections: { store: connections.source } as unknown as HostConnections, openSettings: vi.fn() })}</Activity></MenuHost>;
  const view = render(body('visible'));
  return {
    history,
    kinds,
    container: view.container,
    show: (mode) => {
      view.rerender(body(mode));
    },
  };
}

/** How many calls of each kind the host has had. */
const counts = (made: Mounted): Record<string, number> => Object.fromEntries(Object.entries(made.history.calls).map(([name, list]) => [name, list.length]));

/** The host says that something changed in the connection. */
const tells = async (made: Mounted, flags: { readonly data?: boolean; readonly recording?: boolean } = { data: true }): Promise<void> => {
  await act(async () => {
    made.history.bindings.signal(flags);
    await settle();
  });
};

/** Lets `ms` of the clock pass, and what is made of them is settled. */
const pass = async (ms: number): Promise<void> => {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
};

/** The page on Explore, with the access, the neighbourhood, the changes of the axis and the coverage answered. */
async function explored(params: Record<string, string> = paramsOf(REQUEST), read = READ): Promise<Mounted> {
  const made = mount(params);
  await act(async () => {
    made.history.calls.info[0]?.resolve(info());
    await settle();
  });
  await act(async () => {
    made.history.calls.neighbourhood[0]?.resolve({ ...read, settled: instant(1_000) });
    await settle();
  });
  await act(async () => {
    made.history.calls.changes[0]?.resolve({ ...changePage(), settled: instant(1_000) });
    made.history.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();
  });
  return made;
}

/** The History view pinned to a version, with its first action page in flight. */
async function pinnedActions(): Promise<Mounted> {
  const made = mount({ ...paramsOf(REQUEST), view: 'history', at: instant(-1_000) });
  await act(async () => {
    made.history.calls.info[0]?.resolve(info());
    await settle();
    made.history.calls.history[0]?.resolve(versions([version(instant(-10_000), '', { incarnation: 'uid-1' })]));
    made.history.calls.coverage[0]?.resolve(coverageResult([]));
    await settle();
  });
  return made;
}

describe('the Graph page, told nothing', () => {
  it('makes no call to the history in ten minutes of Explore, with a resource selected', async () => {
    const made = await explored();
    await act(async () => {
      screen.getByRole('group', { name: /^Graph, / }).focus();
      await settle();
    });
    const before = counts(made);

    await pass(TEN_MINUTES);

    expect(counts(made)).toEqual(before);
    // It is not quiet because it is deaf: the host's word is what it reads on.
    await tells(made);
    expect(counts(made).neighbourhood).toBe(before.neighbourhood + 1);
  });

  it('makes no call in ten minutes of the History view', async () => {
    const made = mount({ plugin: PLUGIN, connection: 'north', resource: keyOf(address('widgets', 'w1', CHECKOUT)), view: 'history' });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.history.calls.history[0]?.resolve({ ...versions([version('1000')]), settled: instant(1_000) });
      made.history.calls.coverage[0]?.resolve(coverageResult([]));
      await settle();
    });
    const before = counts(made);

    await pass(TEN_MINUTES);

    expect(counts(made)).toEqual(before);
    await tells(made);
    expect(counts(made).history).toBe(before.history + 1);
  });

  it('has no timer pending and makes no call across several minutes once its first reads have settled', async () => {
    const made = await explored();
    await pass(1_000);
    const before = counts(made);

    for (let minute = 0; minute < 5; minute += 1) {
      await pass(60_000);
      expect(vi.getTimerCount(), 'nothing waits to read').toBe(0);
    }

    expect(counts(made)).toEqual(before);
  });

  it('makes the reads a signal of the host calls for, once, and nothing else', async () => {
    const made = await explored();
    await pass(1_000);
    const before = counts(made);
    const delta = (): Record<string, number> => Object.fromEntries(Object.entries(counts(made)).map(([name, count]) => [name, count - (before[name] ?? 0)]).filter(([, count]) => count !== 0));

    await tells(made);
    await pass(60_000);

    expect(delta(), 'the signal is for the data: what is drawn is read again, once').toEqual({ neighbourhood: 1 });
    expect(vi.getTimerCount()).toBe(0);
  });

  it('reads the list the finder shows with the graph for a signal, once each, and nothing else', async () => {
    const made = await explored();
    await act(async () => {
      made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
      await settle();
    });
    await act(async () => {
      fireEvent.change(screen.getByRole('combobox', { name: 'Kind' }), { target: { value: 'widgets' } });
      await settle();
    });
    await act(async () => {
      made.history.calls.find[0]?.resolve(matches([match('widgets', 'w1', CHECKOUT)]));
      await settle();
    });
    await pass(1_000);
    const before = counts(made);
    const delta = (): Record<string, number> => Object.fromEntries(Object.entries(counts(made)).map(([name, count]) => [name, count - (before[name] ?? 0)]).filter(([, count]) => count !== 0));

    await tells(made);
    await pass(60_000);

    expect(delta(), 'what is drawn, and the list beside it, is read again once each').toEqual({ find: 1, neighbourhood: 1 });
    expect(vi.getTimerCount()).toBe(0);
  });

  it('invalidates a pinned action cursor on a recording change and drops reads from before a clear', async () => {
    const made = await pinnedActions();
    await act(async () => {
      made.history.calls.actionRuns[0]?.resolve({ runs: [actionRun('widget.create')], next: 'old-cursor', skipped: [] });
      await settle();
    });

    const before = counts(made);
    await pass(TEN_MINUTES);
    expect(counts(made)).toEqual(before);
    fireEvent.click(screen.getByRole('button', { name: 'Load more actions' }));
    const stale = made.history.calls.actionRuns[1];
    expect(stale?.request.cursor).toBe('old-cursor');

    await tells(made, { recording: true });
    expect(stale?.cancelled()).toBe(true);
    const fresh = made.history.calls.actionRuns[2];
    expect(fresh?.request).toMatchObject({ cursor: '', target: { reference: { incarnation: 'uid-1' } } });
    expect(screen.queryByText('widget.create')).toBeNull();

    await act(async () => {
      made.history.calls.info[1]?.resolve(info({ recording: recording({ clearing: true, environment: false, cleared: instant(100) }) }));
      await settle();
    });
    expect(fresh?.cancelled()).toBe(true);
    await act(async () => {
      fresh?.resolve({ runs: [actionRun('widget.repair')], next: 'replacement-cursor', skipped: [] });
      stale?.resolve({ runs: [actionRun('widget.stale')], next: '', skipped: [] });
      await settle();
    });

    expect(screen.queryByText('widget.repair')).toBeNull();
    expect(screen.queryByText('widget.stale')).toBeNull();
    expect(screen.queryByRole('region', { name: 'Actions' })).toBeNull();
    expect(made.history.calls.actionRuns).toHaveLength(3);
  });

  it('lets an action first page finish and refreshes once for the signals that came during it', async () => {
    const made = await pinnedActions();
    const first = made.history.calls.actionRuns[0];
    for (let signal = 0; signal < 3; signal += 1) {
      await tells(made);
    }

    expect(first?.cancelled()).toBe(false);
    expect(made.history.calls.actionRuns).toHaveLength(1);
    await act(async () => {
      first?.resolve({ runs: [actionRun('widget.create')], next: '', skipped: [] });
      await settle();
    });
    expect(made.history.calls.actionRuns).toHaveLength(2);
    expect(screen.getByText('widget.create')).toBeDefined();

    await act(async () => {
      made.history.calls.actionRuns[1]?.resolve({ runs: [actionRun('widget.repair')], next: '', skipped: [] });
      await settle();
    });
    expect(made.history.calls.actionRuns).toHaveLength(2);
    expect(screen.getByText('widget.repair')).toBeDefined();
  });

  it('reaches page three under repeated data signals and refreshes the newest actions on request', async () => {
    const made = await pinnedActions();
    await act(async () => {
      made.history.calls.actionRuns[0]?.resolve({ runs: [actionRun('widget.create')], next: 'old-cursor', skipped: [] });
      await settle();
    });

    await tells(made);
    fireEvent.click(screen.getByRole('button', { name: 'Load more actions' }));
    await tells(made);
    await tells(made);
    expect(made.history.calls.actionRuns).toHaveLength(2);
    await act(async () => {
      made.history.calls.actionRuns[1]?.resolve({ runs: [actionRun('widget.repair')], next: 'new-cursor', skipped: [] });
      await settle();
    });

    const second = made.history.calls.actionRuns[2];
    expect(second?.request.cursor).toBe('new-cursor');
    await tells(made);
    expect(second?.cancelled()).toBe(false);
    expect(made.history.calls.actionRuns).toHaveLength(3);
    await act(async () => {
      second?.resolve({ runs: [actionRun('widget.create', { started: '1699999998000000', finished: '1699999999000000' })], next: 'page-three', skipped: [] });
      await settle();
    });

    await tells(made);
    expect(made.history.calls.actionRuns).toHaveLength(3);
    fireEvent.click(screen.getByRole('button', { name: 'Load more actions' }));
    const third = made.history.calls.actionRuns[3];
    expect(third?.request.cursor).toBe('page-three');
    await tells(made);
    expect(third?.cancelled()).toBe(false);
    await act(async () => {
      third?.resolve({ runs: [actionRun('widget.inspect', { started: '1699999996000000', finished: '1699999997000000' })], next: '', skipped: [] });
      await settle();
    });

    expect(made.history.calls.actionRuns).toHaveLength(4);
    expect(screen.getByText('widget.repair')).toBeDefined();
    expect(screen.getByText('widget.create')).toBeDefined();
    expect(screen.getByText('widget.inspect')).toBeDefined();

    fireEvent.click(screen.getByRole('button', { name: 'Refresh actions' }));
    const refreshed = made.history.calls.actionRuns[4];
    expect(refreshed?.request.cursor).toBe('');
    expect(screen.getByText('widget.inspect')).toBeDefined();
    await act(async () => {
      refreshed?.resolve({ runs: [actionRun('widget.update')], next: '', skipped: [] });
      await settle();
    });
    expect(screen.getByText('widget.update')).toBeDefined();
    expect(screen.queryByText('widget.inspect')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Refresh actions' })).toBeNull();
  });

  it('restarts a cancelled initial action read on show even before a live grant', async () => {
    const made = await pinnedActions();
    const stopped = made.history.calls.actionRuns[0];
    await act(async () => {
      made.show('hidden');
      await settle();
    });
    expect(stopped?.cancelled()).toBe(true);
    await act(async () => {
      made.history.bindings.live(false);
      made.show('visible');
      await settle();
    });

    const read = made.history.calls.actionRuns[1];
    expect(read?.request.cursor).toBe('');
    await act(async () => {
      read?.resolve({ runs: [actionRun('widget.repair')], next: '', skipped: [] });
      stopped?.resolve({ runs: [actionRun('widget.stale')], next: '', skipped: [] });
      await settle();
    });
    expect(screen.getByText('widget.repair')).toBeDefined();
    expect(screen.queryByText('widget.stale')).toBeNull();
  });

  it('keeps rows on a transient refresh failure and offers a fresh first-page retry', async () => {
    const made = await pinnedActions();
    await act(async () => {
      made.history.calls.actionRuns[0]?.resolve({ runs: [actionRun('widget.create')], next: 'old-cursor', skipped: [] });
      await settle();
    });
    await tells(made);
    await act(async () => {
      made.history.calls.actionRuns[1]?.reject(new Error('History service busy'));
      await settle();
    });

    expect(screen.getByText('widget.create')).toBeDefined();
    expect(screen.getByText('Actions not refreshed')).toBeDefined();
    fireEvent.click(screen.getByRole('button', { name: 'Retry actions' }));
    const retried = made.history.calls.actionRuns[2];
    expect(retried?.request.cursor).toBe('');
    await act(async () => {
      retried?.resolve({ runs: [actionRun('widget.repair')], next: '', skipped: [] });
      await settle();
    });
    expect(screen.getByText('widget.repair')).toBeDefined();
    expect(screen.queryByText('Actions not refreshed')).toBeNull();
  });

  it('keeps a completed empty action list while waiting for the live grant and while refreshing', async () => {
    const made = await pinnedActions();
    await act(async () => {
      made.history.calls.actionRuns[0]?.resolve({ runs: [], next: '', skipped: [] });
      await settle();
    });
    await act(async () => {
      made.show('hidden');
      await settle();
    });
    await act(async () => {
      made.history.bindings.live(false);
      made.show('visible');
      await settle();
    });

    expect(made.history.calls.actionRuns).toHaveLength(1);
    expect(screen.getByText('No action runs')).toBeDefined();
    await act(async () => {
      made.history.bindings.live(true);
      await settle();
    });

    expect(made.history.calls.actionRuns).toHaveLength(2);
    expect(screen.getByText('No action runs')).toBeDefined();
    expect(screen.queryByText('Reading actions')).toBeNull();
    await act(async () => {
      made.history.calls.actionRuns[1]?.resolve({ runs: [actionRun('widget.repair')], next: '', skipped: [] });
      await settle();
    });
    expect(screen.getByText('widget.repair')).toBeDefined();
    expect(screen.queryByText('No action runs')).toBeNull();
  });

  it('makes no call in ten minutes of the Query view', async () => {
    const made = mount({ plugin: PLUGIN, connection: 'north', view: 'query' });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.history.calls.catalog[0]?.resolve({ ...catalogOf(), settled: instant(1_000) });
      await settle();
    });
    const before = counts(made);

    await pass(TEN_MINUTES);

    expect(counts(made)).toEqual(before);
    await tells(made);
    expect(counts(made).catalog).toBe(before.catalog + 1);
  });

  it('makes no call in ten minutes of a comparison that ends now', async () => {
    const made = mount({ ...paramsOf(REQUEST), at: instant(-3_600_000), compare: 'live' });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.history.calls.neighbourhood[0]?.resolve({ ...READ, settled: instant(1_000) });
      made.history.calls.neighbourhood[1]?.resolve({ ...READ, settled: instant(1_000) });
      made.history.calls.changes.filter((call) => call.request.limit === 0).at(-1)?.resolve({ ...changePage(), settled: instant(1_000) });
      await settle();
    });
    const before = counts(made);

    await pass(TEN_MINUTES);

    expect(counts(made)).toEqual(before);
    await tells(made);
    expect(counts(made).neighbourhood).toBe(before.neighbourhood + 2);
  });

  it('draws no mark that a quiet graph is old, however long it is quiet, and no mark that it is updating or not live', async () => {
    const made = await explored();

    await pass(TEN_MINUTES);

    expect(screen.queryByRole('img', { name: /^Updating/ })).toBeNull();
    expect(screen.queryByRole('img', { name: NOT_LIVE })).toBeNull();
    expectNoProse(made.container);
  });
});

describe('the Graph page, told that the history changed', () => {
  it('reads the graph again once for any number of signals that came while a read ran, and draws what the read says', async () => {
    const made = await explored();
    await tells(made);
    const slow = made.history.calls.neighbourhood.at(-1);
    expect(made.history.calls.neighbourhood).toHaveLength(2);

    for (let signal = 0; signal < 30; signal += 1) {
      await tells(made);
    }

    expect(made.history.calls.neighbourhood, 'one at a time').toHaveLength(2);
    await act(async () => {
      slow?.resolve({ ...neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)]), settled: instant(5_000) });
      await settle();
    });
    expect(made.history.calls.neighbourhood, 'and one more for all of them').toHaveLength(3);
    expect(screen.getByRole('group', { name: /^Graph, 1 resource and 0 relationships/u })).toBeDefined();
  });

  it('reads nothing while the tab is hidden, whatever the host says, and once when it is shown again', async () => {
    const made = await explored();
    await act(async () => {
      made.show('hidden');
      await settle();
    });
    expect(made.history.bindings.held()).toEqual([]);

    const before = counts(made);
    await tells(made);
    await pass(TEN_MINUTES);
    expect(counts(made), 'hidden: nothing').toEqual(before);

    await act(async () => {
      made.show('visible');
      await settle();
    });
    expect(counts(made), 'shown: one read of each part, and of what came after the graph was read, which the host tells with the first page of the feed and the page applies').toEqual({ ...before, info: before.info + 1, changes: before.changes + 1, coverage: before.coverage + 1 });
  });

  it('reads nothing for the time axis while it is collapsed to its readout, whatever the host says, and its changes and its coverage once when it is shown again', async () => {
    const made = await explored();
    await act(async () => {
      made.history.calls.coverage.at(-1)?.resolve(coverageResult([]));
      await settle();
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Hide the time axis' }));
      await settle();
    });
    const before = counts(made);

    await tells(made);
    await act(async () => {
      made.history.calls.neighbourhood.at(-1)?.resolve({ ...READ, settled: instant(5_000) });
      await settle();
    });
    await pass(TEN_MINUTES);
    expect(counts(made), 'the graph is read again for the signal, the axis is not').toEqual({ ...before, neighbourhood: before.neighbourhood + 1 });

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Show the time axis' }));
      await settle();
    });
    expect(counts(made), 'shown: one read of each').toEqual({ ...before, neighbourhood: before.neighbourhood + 1, changes: before.changes + 1, coverage: before.coverage + 1 });
  });

  it('says that the page is not live, reads nothing then, and reads once when it is live again', async () => {
    const made = await explored();
    await act(async () => {
      made.history.bindings.live(false);
      await settle();
    });
    await pass(10_000);
    expect(screen.getByRole('img', { name: NOT_LIVE })).toBeDefined();

    const before = counts(made);
    await tells(made);
    await pass(TEN_MINUTES);
    expect(counts(made)).toEqual(before);

    await act(async () => {
      made.history.bindings.live(true);
      await settle();
    });
    expect(counts(made).neighbourhood).toBe(before.neighbourhood + 1);
    expect(screen.queryByRole('img', { name: NOT_LIVE })).toBeNull();
  });
});

describe('the Graph page, with the finder and the map of a connection it was opened on with none', () => {
  /** A Graph tab opened on no connection, as the command palette opens it: the page adopts the only connection that records, draws the map of its kinds, and the person chooses the kind Widget, so that the finder's first page is in flight. */
  async function finding(): Promise<Mounted> {
    const made = mount({});
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget'], ['sprockets', 'Sprocket']]));
      made.history.calls.catalog[0]?.resolve(catalogOf());
      made.history.calls.joins[0]?.resolve(joinsAnswer([]));
      await settle();
    });
    await act(async () => {
      fireEvent.change(screen.getByRole('combobox', { name: 'Kind' }), { target: { value: 'widgets' } });
      await settle();
    });
    return made;
  }

  const rows = (): string[] => within(screen.getByRole('list', { name: 'Matching resources' })).getAllByRole('button').map((row) => row.textContent ?? '');

  it('adopts the connection once when it is opened on none: one read of what the host records of it, and one binding of it, which nothing lets go of', async () => {
    const made = mount({});
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });

    expect(made.history.calls.info).toHaveLength(1);
    expect(made.history.bindings.held('info')).toEqual([{ source: 'graph', read: 'info', request: { pluginID: PLUGIN, route: { connection: 'north' } } }]);
  });

  it('lists a resource that was deleted as removed, with the switch on, and drops it with the switch off, as the history changes and with nobody touching it', async () => {
    const made = await finding();
    await act(async () => {
      made.history.calls.find[0]?.resolve(matches([match('widgets', 'w-a', CHECKOUT), match('widgets', 'w-b', CHECKOUT)]));
      await settle();
    });
    expect(rows().map((row) => row.slice(0, 3))).toEqual(['w-a', 'w-b']);
    expect(within(screen.getByRole('complementary', { name: 'Details' })).getByText('12')).toBeDefined();
    const before = counts(made);

    await tells(made);
    expect(counts(made).find, 'one read of the list for the signal').toBe(before.find + 1);
    expect(counts(made).catalog, 'and one of what the history holds, which the card counts').toBe(before.catalog + 1);
    expect(counts(made).neighbourhood, 'and no graph: none is centred').toBe(before.neighbourhood);
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([match('widgets', 'w-a', CHECKOUT), match('widgets', 'w-b', CHECKOUT, 'removed', { at: instant(-5_000) }), match('widgets', 'w-c', CHECKOUT)]));
      made.history.calls.catalog.at(-1)?.resolve(catalogOf({ types: [{ name: 'widgets', count: 11 }, { name: 'sprockets', count: 3 }] }));
      await settle();
    });

    expect(rows().map((row) => row.slice(0, 3)), 'what came is listed').toEqual(['w-a', 'w-b', 'w-c']);
    expect(within(screen.getByRole('button', { name: /^w-b/u })).getByRole('img', { name: 'Removed' }), 'what went is listed as removed').toBeDefined();
    expect(within(screen.getByRole('complementary', { name: 'Details' })).getByText('11'), 'and the card counts what the history holds').toBeDefined();
    expect(within(screen.getByRole('complementary', { name: 'Details' })).queryByText('12')).toBeNull();

    await act(async () => {
      fireEvent.click(screen.getByRole('switch', { name: 'Show removed resources' }));
      await settle();
    });
    expect(made.history.calls.find.at(-1)?.request).toMatchObject({ includeRemoved: false, cursor: '' });
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([match('widgets', 'w-a', CHECKOUT), match('widgets', 'w-c', CHECKOUT)]));
      await settle();
    });
    expect(rows().map((row) => row.slice(0, 3)), 'with the switch off the removed resource is not listed').toEqual(['w-a', 'w-c']);
  });

  it('reads the list and what the history holds once for any number of signals that came while they were read: ten in a burst are two reads of each', async () => {
    const made = await finding();
    await act(async () => {
      made.history.calls.find[0]?.resolve(matches([match('widgets', 'w-a', CHECKOUT)]));
      await settle();
    });
    const before = counts(made);

    for (let signal = 0; signal < 10; signal += 1) {
      await tells(made);
    }

    expect(counts(made)).toMatchObject({ find: before.find + 1, catalog: before.catalog + 1 });
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([match('widgets', 'w-a', CHECKOUT)]));
      made.history.calls.catalog.at(-1)?.resolve(catalogOf());
      await settle();
    });
    expect(counts(made)).toMatchObject({ find: before.find + 2, catalog: before.catalog + 2 });
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([match('widgets', 'w-a', CHECKOUT)]));
      made.history.calls.catalog.at(-1)?.resolve(catalogOf());
      await settle();
    });
    expect(counts(made), 'and no more').toMatchObject({ find: before.find + 2, catalog: before.catalog + 2 });
  });

  it('makes no call and waits for no timer in five idle minutes with the list drawn', async () => {
    const made = await finding();
    await act(async () => {
      made.history.calls.find[0]?.resolve(matches([match('widgets', 'w-a', CHECKOUT)]));
      await settle();
    });
    await pass(1_000);
    const before = counts(made);

    for (let minute = 0; minute < 5; minute += 1) {
      await pass(60_000);
      expect(vi.getTimerCount(), 'nothing waits to read').toBe(0);
    }

    expect(counts(made)).toEqual(before);
  });
});

// What a person sees of a page that updates: where each node is drawn, and the pan and zoom of the drawing. Each node is a group with its own translation, and the group above them holds the view.

type Picture = { readonly places: Record<string, string>; readonly view: string };

const pictureOf = (container: HTMLElement): Picture => {
  const places: Record<string, string> = {};
  for (const shape of container.querySelectorAll('svg g[data-ov-hue]')) {
    places[shape.getAttribute('data-ov-id') ?? ''] = shape.getAttribute('transform') ?? '';
  }

  return { places, view: container.querySelector('svg g[data-ov-hue]')?.parentElement?.parentElement?.getAttribute('transform') ?? '' };
};

/** What a refresh did to the picture, counted: the nodes in both pictures that moved, the nodes that came, the nodes that left, and whether the view was fitted again. */
const changeOf = (before: Picture, after: Picture): { readonly moved: number; readonly came: number; readonly left: number; readonly refits: number } => ({
  moved: Object.keys(before.places).filter((id) => id in after.places && after.places[id] !== before.places[id]).length,
  came: Object.keys(after.places).filter((id) => !(id in before.places)).length,
  left: Object.keys(before.places).filter((id) => !(id in after.places)).length,
  refits: before.view === after.view ? 0 : 1,
});

/** A resource on ring 0 and the sprockets of these numbers around it, each connected to it. */
const around = (numbers: readonly number[]): GraphNeighbourhood => neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), ...numbers.map((number) => node('sprockets', `s${String(number)}`, 1))], numbers.map((_, index) => edge(0, index + 1)));
const range = (from: number, to: number): number[] => Array.from({ length: to - from }, (_, index) => from + index);

/** The key the page gives a resource of the graph. */
const resourceId = (type: string, id: string): string => keyOf(address(type, id));

/** The host says the history changed, and the read for it answers with `read`, `after` ms on. */
async function updated(made: Mounted, read: GraphNeighbourhood, after: number): Promise<void> {
  await tells(made);
  await act(async () => {
    made.history.calls.neighbourhood.at(-1)?.resolve({ ...read, settled: instant(after) });
    await settle();
  });
}

describe('the Graph page, while it updates', () => {
  it('moves no node that stays, fits the view again never, and draws what came and what left, in every refresh of a graph that grows and shrinks', async () => {
    const made = await explored(paramsOf(REQUEST), around(range(0, 12)));
    const first = pictureOf(made.container);
    expect(Object.keys(first.places)).toHaveLength(13);
    expect(first.view).not.toBe('');

    let before = first;
    const rounds: Array<readonly number[]> = [range(0, 16), range(0, 24), range(4, 24), range(8, 20), range(0, 30), range(0, 12)];
    for (const [round, numbers] of rounds.entries()) {
      await updated(made, around(numbers), 2_000 + round * 1_000);
      const after = pictureOf(made.container);
      const change = changeOf(before, after);
      expect(change.moved, `round ${String(round)}: nodes that stay and moved`).toBe(0);
      expect(change.refits, `round ${String(round)}: refits of the view`).toBe(0);
      expect(Object.keys(after.places), `round ${String(round)}`).toHaveLength(1 + numbers.length);
      expect(change.came + change.left, `round ${String(round)}: something changed`).toBeGreaterThan(0);
      before = after;
    }
  });

  it('applies a delta of twenty changes with no read of the graph, moves no node that stays, fits the view again never, and draws what came', async () => {
    const made = await explored(paramsOf(REQUEST), around(range(0, 12)));
    const first = pictureOf(made.container);
    const reads = counts(made).neighbourhood;
    // Ten resources come, each joined to the centre: twenty changes in one delta.
    const arriving = range(12, 22);
    await act(async () => {
      made.history.bindings.more(
        deltaOf({
          nodes: arriving.map((number) => nodeChange('added', instant(2_000), 'sprockets', `s${String(number)}`)),
          edges: arriving.map((number) => edgeChange('added', instant(2_000), ['widgets', 'w1', CHECKOUT], ['sprockets', `s${String(number)}`])),
        }),
      );
      await settle();
    });

    expect(counts(made).neighbourhood, 'what the host tells is applied, and the graph is not read for it').toBe(reads);
    expect(changeOf(first, pictureOf(made.container))).toEqual({ moved: 0, came: 10, left: 0, refits: 0 });
  });

  it('reads the graph once more, and only once, when the host tells the feed from its start, and draws it as it is', async () => {
    const made = await explored(paramsOf(REQUEST), around(range(0, 12)));
    const first = pictureOf(made.container);
    const reads = counts(made).neighbourhood;

    await act(async () => {
      made.history.bindings.reset();
      await settle();
    });
    expect(counts(made).neighbourhood, 'one read').toBe(reads + 1);
    await act(async () => {
      made.history.calls.neighbourhood.at(-1)?.resolve({ ...around(range(0, 12)), settled: instant(2_000) });
      await settle();
    });

    expect(counts(made).neighbourhood, 'and none for what it said').toBe(reads + 1);
    expect(changeOf(first, pictureOf(made.container))).toEqual({ moved: 0, came: 0, left: 0, refits: 0 });
  });

  it('draws what a refresh brought without a node over another one, and keeps a node that comes back where it was', async () => {
    const made = await explored(paramsOf(REQUEST), around(range(0, 12)));
    const first = pictureOf(made.container);
    await updated(made, around(range(0, 8)), 2_000);
    await updated(made, around(range(0, 12)), 3_000);

    expect(pictureOf(made.container).places).toEqual(first.places);
  });

  it('keeps what is selected, and what is hovered, and the Legend that is open, through a refresh', async () => {
    const made = await explored(paramsOf(REQUEST), around(range(0, 12)));
    await act(async () => {
      screen.getByRole('group', { name: /^Graph, / }).focus();
      fireEvent.keyDown(screen.getByRole('group', { name: /^Graph, / }), { key: 'Enter' });
      await settle();
    });
    expect(made.container.querySelector('svg g[data-ov-centre="true"]')?.getAttribute('data-ov-selected')).toBe('true');

    const at = (id: string): { readonly clientX: number; readonly clientY: number } => {
      const picture = pictureOf(made.container);
      const own = /translate\(([^ ]+) ([^)]+)\)/.exec(picture.places[id] ?? '')!;
      const outer = /translate\(([^ ]+) ([^)]+)\) scale\(([^)]+)\)/.exec(picture.view)!;
      return { clientX: Number(outer[1]) + Number(outer[3]) * Number(own[1]), clientY: Number(outer[2]) + Number(outer[3]) * Number(own[2]) };
    };

    // Only the label rises above other nodes. The body must stay mounted while its activity changes.
    const hovered = resourceId('sprockets', 's5');
    const body = [...made.container.querySelectorAll('svg g[data-ov-hue]')].find(node => node.getAttribute('data-ov-id') === hovered)!;
    const foregroundLabel = () => [...(body.parentElement?.nextElementSibling?.children ?? [])]
      .find(label => label.getAttribute('transform') === body.getAttribute('transform'))?.querySelector('text')?.textContent;
    expect(foregroundLabel()).toBeUndefined();
    await act(async () => {
      fireEvent.pointerMove(made.container.querySelector('[aria-roledescription="graph"]')!, { ...at(hovered), pointerId: 1, pointerType: 'mouse' });
      await settle();
    });
    const label = foregroundLabel();
    expect(label).toMatch(/\S/);

    installDialog();
    // The Legend sheet is in the top layer, which the test environment draws as hidden: it is found by its label, and it is the same element after the refresh, opened as it was.
    const legend = (): HTMLElement | undefined => screen.queryAllByRole('dialog', { name: 'Legend', hidden: true })[0];
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'More' }), { detail: 1 });
      await settle();
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('menuitem', { name: 'Legend', hidden: true }), { detail: 1 });
      await settle();
    });
    const opened = legend();
    expect(opened).toBeDefined();

    await updated(made, around(range(0, 20)), 2_000);

    expect(made.container.querySelector('svg g[data-ov-centre="true"]')?.getAttribute('data-ov-selected'), 'what is selected stays selected').toBe('true');
    expect(body.isConnected).toBe(true);
    expect(foregroundLabel(), 'what is hovered stays hovered').toBe(label);
    expect(legend(), 'the Legend is the one that was opened').toBe(opened);
  });

  it('draws no mark that the graph is updated for a refresh that is over before it has lasted 400 ms, and draws it once, for at least 600 ms, for one that lasts longer', async () => {
    const made = await explored(paramsOf(REQUEST), around(range(0, 6)));
    let appeared = 0;
    const observer = new MutationObserver((records) => {
      for (const record of records) {
        for (const added of record.addedNodes) {
          if (added instanceof Element && (added.matches('[aria-label="Updating"]') || added.querySelector('[aria-label="Updating"]') !== null)) {
            appeared += 1;
          }
        }
      }
    });
    observer.observe(made.container, { childList: true, subtree: true });
    const mark = () => made.container.querySelector('[aria-label="Updating"]');

    // Quick: answered after 300 ms.
    await tells(made);
    await pass(300);
    await act(async () => {
      made.history.calls.neighbourhood.at(-1)?.resolve({ ...around(range(0, 8)), settled: instant(2_000) });
      await settle();
    });
    await pass(2_000);
    expect(appeared, 'a quick refresh draws nothing').toBe(0);
    expect(mark()).toBeNull();

    // Slow: answered after 450 ms.
    await tells(made);
    await pass(450);
    expect(mark(), 'drawn once it has lasted 400 ms').not.toBeNull();
    await act(async () => {
      made.history.calls.neighbourhood.at(-1)?.resolve({ ...around(range(0, 10)), settled: instant(3_000) });
      await settle();
    });
    await pass(300);
    expect(mark(), 'and stays after the read has ended, for at least 600 ms in all').not.toBeNull();
    await pass(400);
    expect(mark()).toBeNull();
    expect(appeared, 'drawn once, and not blinking').toBe(1);
    observer.disconnect();
  });
});
