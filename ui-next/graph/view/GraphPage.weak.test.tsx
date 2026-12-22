// @vitest-environment jsdom
import { act, cleanup, render, screen } from '@testing-library/react';
import { createElement } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { MenuHost } from '@omniviewdev/kit';
import { createTabsStore, type TabsStore } from '../../shell';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import type { HostConnections } from '../../plugins/host/connections';
import { createContributions, type PluginSource } from '../../plugins/host/contributions';
import { HOST_PLUGIN, registerHostPage, type HostPageDefinition } from '../../plugins/host/hostPages';
import { Published } from '../../plugins/host/published';
import { createGraphDouble } from '../../testing/graphDouble';
import { GRAPH_PAGE, paramsOf } from '../route';
import { CHOSE_RINGS, changePage, fakeConnections, fakeKinds, fakeRecorded, farNode, info, keyEdge, neighbourhood, node, REQUEST, settle } from '../testing';
import { graphPageOf } from '../page';
import { createGraphBody, type GraphPageDeps } from './GraphPage';

// The page over the runtime's own graph client, against a double of the host's graph arm: what the page hears of its feed is what that client keeps of the events the arm tells.
const host = vi.hoisted(() => ({
  reads: new Map<string, string>(),
  feed: undefined as undefined | { readonly viewId: string; readonly emit: (event: unknown) => void },
  bound: undefined as undefined | (() => void),
}));

vi.mock('../../../packages/omniviewdev-runtime/src/viewdata/client', () => ({
  Open: async (request: { readonly binding: string }) => {
    const viewId = `v${String(host.reads.size + 1)}`;
    const binding: unknown = JSON.parse(request.binding);
    host.reads.set(viewId, typeof binding === 'object' && binding !== null && 'read' in binding ? String(binding.read) : '');
    return { viewId, pullCursor: 'c0' };
  },
  Sync: async () => undefined,
  Refresh: async () => undefined,
  Visible: async () => undefined,
  Close: async () => undefined,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/viewdata/store', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  listenToView: (viewId: string, _cursor: string, emit: (event: unknown) => void) => {
    if (host.reads.get(viewId) === 'changes') {
      host.feed = { viewId, emit };
      host.bound?.();
    }

    return () => undefined;
  },
  closeHostView: async () => undefined,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/eventsReconnect', () => ({ onEventsReconnect: () => () => undefined }));

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = node('widgets', 'w1', 0, 'live', CHECKOUT);
const QUIET = neighbourhood([CENTRE]);
const LINKED = neighbourhood([CENTRE, farNode('orbit', 'east', 'balancers', 'lb-1', 1)], [keyEdge(0, 1, 'weak')]);
const SETTLED = '1700000000000000';
const READY = { phase: 'ready', freshness: 'live', coverage: 'complete', source: { owner: 'graph', key: 'k' } };
/** The changes around the resource, which no link of the live index is part of: every answer of the feed is this one. */
const UNCHANGED = { ...changePage(), settled: SETTLED };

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

afterEach(cleanup);

/** The page on a resource with the probable links chosen, its graph read and its feed told once. */
async function followed() {
  const history = createGraphDouble();
  const deps: GraphPageDeps = {
    history: history.reads,
    kinds: fakeKinds().port,
    recorded: () => fakeRecorded().source as unknown as RecordedStore,
    clock: { now: () => 1_700_000_000_000, tick: () => 0 },
    timers: { after: () => () => undefined },
  };
  const page: HostPageDefinition = graphPageOf({ Page: createGraphBody(deps) }, () => undefined);
  registerHostPage(page);
  const plugins: PluginSource = { getSnapshot: () => [], subscribe: () => () => undefined };
  const tabs: TabsStore = createTabsStore({ contributions: createContributions({ plugins, frames: new Published() }) });
  tabs.open({ route: { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: paramsOf(REQUEST) } }, { how: 'new' });
  const tabId = tabs.getSnapshot().order[0] ?? '';
  tabs.setPageState(tabId, { ...CHOSE_RINGS, links: 'all' });
  const { promise: bound, resolve } = Promise.withResolvers<void>();
  host.bound = resolve;
  render(<MenuHost>{createElement(page.Page, { tabs, tabId, plugins, onRetry: vi.fn(), openPlugin: vi.fn(), connections: { store: fakeConnections().source } as unknown as HostConnections, openSettings: vi.fn() })}</MenuHost>);

  let answered = 0;
  /** Answers every read of the graph that was asked and not answered, and says how many there were. */
  const answer = async (read: typeof QUIET): Promise<number> => {
    const asked = history.calls.neighbourhood.slice(answered);
    answered += asked.length;
    await act(async () => {
      for (const call of asked) {
        call.resolve({ ...read, settled: SETTLED });
      }

      await settle();
    });
    return asked.length;
  };

  await act(async () => {
    history.calls.info[0]?.resolve(info());
    await settle();
  });
  await answer(QUIET);
  await act(async () => {
    await bound;
  });

  let generation = 1;
  let sequence = 0;
  const tell = async (kind: 'answer' | 'reset') => {
    sequence += 1;
    await act(async () => {
      host.feed?.emit({
        viewId: host.feed.viewId,
        viewGeneration: `g${String(generation)}`,
        sequence: String(sequence),
        kind,
        // Read from its own text each time, as an event off the wire is.
        ...(kind === 'answer' ? { graph: { read: 'changes', answer: JSON.parse(JSON.stringify(UNCHANGED)) as unknown }, state: READY } : {}),
      });
      await settle();
    });
  };

  await tell('answer');
  // A read that the feed's first page asks for is answered too, until the page asks for no more.
  const drain = async (): Promise<void> => ((await answer(QUIET)) > 0 ? drain() : undefined);
  await drain();

  return {
    answer,
    /** The arm reads the feed again and finds that it says what it said. */
    again: async () => tell('answer'),
    /** The arm finds that the links of the live index moved and the feed did not: it builds the view again. */
    moved: async () => {
      await tell('reset');
      generation += 1;
      sequence = 0;
      await tell('answer');
    },
  };
}

const drawn = (name: RegExp) => screen.queryByRole('group', { name });

describe('the Graph page: a probable link that only the live index makes, on a quiet connection', () => {
  it('reaches the page when it opens and when it closes, though the changes it follows say what they said', async () => {
    const page = await followed();
    expect(drawn(/^Graph, 1 resource and 0 relationships, /u)).not.toBeNull();

    // The same answer in the same view is the object the page holds: it is not heard of, which is why the arm opens a generation.
    await page.again();
    expect(await page.answer(QUIET)).toBe(0);

    await page.moved();
    expect(await page.answer(LINKED)).toBe(1);
    expect(drawn(/^Graph, 2 resources and 1 relationship, /u)).not.toBeNull();

    await page.moved();
    expect(await page.answer(QUIET)).toBe(1);
    expect(drawn(/^Graph, 1 resource and 0 relationships, /u)).not.toBeNull();
  });
});
