// @vitest-environment jsdom
import { act, cleanup, render, screen } from '@testing-library/react';
import { createElement } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { MenuHost } from '@omniviewdev/kit';
import { createTabsStore, type TabsStore } from '../../shell';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import type { HostConnections } from '../../shell/connections/contracts';
import { createContributions } from '../../plugins/host/context/contributions';
import { type PluginSource } from '../../plugins/loader/pluginSource';
import { registerHostPage, type HostPageDefinition } from '../../plugins/host/hostPages';
import { HOST_PLUGIN } from '../../shell/hostPage';
import { Published } from '../../plugins/host/context/published';
import { createGraphDouble, deltaOf } from '../../testing/graphDouble';
import { GRAPH_PAGE, paramsOf } from '../route';
import {
  changePage,
  CHOSE_RINGS,
  fakeConnections,
  fakeKinds,
  fakeRecorded,
  info,
  neighbourhood,
  node,
  nodeChange,
  REQUEST,
  settle,
} from '../testing';
import { graphPageOf } from '../page';
import { createGraphBody, type GraphPageDeps } from './GraphPage';
// The binding's hook loads its client when the first view is opened; loaded here, a cold load does not outlast the turns a test gives it.
import '../../../packages/omniviewdev-runtime/src/viewdata/graph';

// The page over the runtime's own graph client, which closes a view that the host denies: only a binding made again is told anything after it.
type View = {
  readonly id: string;
  readonly read: string;
  closed: boolean;
  emit?: (event: unknown) => void;
};

const host = vi.hoisted(() => ({ views: [] as View[] }));

vi.mock('../../../packages/omniviewdev-runtime/src/viewdata/client', () => ({
  DOCUMENT: 'document-one',
  Open: async (request: { readonly binding: string }) => {
    const binding = JSON.parse(request.binding) as { readonly read: string };
    const view = { id: `v${String(host.views.length + 1)}`, read: binding.read, closed: false };
    host.views.push(view);
    return { viewId: view.id, pullCursor: 'c0' };
  },
  Sync: async () => undefined,
  Refresh: async () => undefined,
  Visible: async () => undefined,
  Close: async () => undefined,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/viewdata/store', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  listenToView: (viewId: string, _cursor: string, emit: (event: unknown) => void) => {
    const view = host.views.find(({ id }) => id === viewId);
    if (view !== undefined) {
      view.emit = emit;
    }

    return () => undefined;
  },
  closeHostView: async (opened: { readonly viewId: string }) => {
    const view = host.views.find(({ id }) => id === opened.viewId);
    if (view !== undefined) {
      view.closed = true;
    }
  },
}));
vi.mock('../../../packages/omniviewdev-runtime/src/eventsReconnect', () => ({
  onEventsReconnect: () => () => undefined,
  observeEventsLink: () => () => undefined,
}));

const QUIET = neighbourhood([node('widgets', 'w1', 0, 'live', [['region', 'checkout']])]);
const READY = {
  phase: 'ready',
  freshness: 'live',
  coverage: 'complete',
  source: { owner: 'graph', key: 'k' },
};

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
    configurable: true,
    get: () => 900,
  });
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get: () => 600,
  });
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

afterEach(() => {
  cleanup();
  host.views.length = 0;
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
});

/** One turn of the queue that React's scheduler takes its work from, outside `act`. */
const task = async (): Promise<void> =>
  new Promise((resolve) => {
    setImmediate(resolve);
  });
const tasks = async (count: number): Promise<void> => {
  for (let turn = 0; turn < count; turn += 1) {
    await task();
  }
};

const openView = (read: string): View | undefined =>
  host.views.findLast((view) => view.read === read && !view.closed && view.emit !== undefined);

const tell = (view: View, sequence: number, told: Record<string, unknown>): void => {
  view.emit?.({
    viewId: view.id,
    viewGeneration: `g-${view.id}`,
    sequence: String(sequence),
    state: READY,
    ...told,
  });
};

async function drawn(): Promise<void> {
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
  const tabs: TabsStore = createTabsStore({
    contributions: createContributions({ plugins, frames: new Published() }),
  });
  tabs.open(
    { route: { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: paramsOf(REQUEST) } },
    { how: 'new' },
  );
  const tabId = tabs.getSnapshot().order[0] ?? '';
  tabs.setPageState(tabId, CHOSE_RINGS);
  render(
    <MenuHost>
      {createElement(page.Page, {
        tabs,
        tabId,
        plugins,
        onRetry: vi.fn(),
        openPlugin: vi.fn(),
        connections: { store: fakeConnections().source } as unknown as HostConnections,
        openSettings: vi.fn(),
      })}
    </MenuHost>,
  );
  await act(async () => {
    history.calls.info[0]?.resolve(info());
    await settle();
    await tasks(3);
  });
  await act(async () => {
    const view = openView('neighbourhood');
    if (view !== undefined) {
      tell(view, 1, { kind: 'answer', graph: { read: 'neighbourhood', answer: QUIET } });
    }

    await tasks(3);
  });
}

const graph = () =>
  screen.queryByRole('group', { name: /^Graph, 1 resource and 0 relationships, /u });

const SPACINGS: ReadonlyArray<readonly [string, () => Promise<void>]> = [
  ['in the same turn', async () => undefined],
  [
    'a microtask apart',
    async () => {
      await Promise.resolve();
    },
  ],
  ['one task apart', async () => tasks(1)],
  ['two tasks apart', async () => tasks(2)],
];

describe('the Graph page: a denied graph, and access that returns', () => {
  it.each(SPACINGS)('is bound again and drawn when two changes are told %s', async (_, apart) => {
    await drawn();
    expect(graph()).not.toBeNull();

    // As the window runs: React renders and runs effects when it gets to it, between the host's events and not when a test says.
    vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', false);
    const denied = openView('neighbourhood');
    if (denied !== undefined) {
      tell(denied, 2, { kind: 'status', state: { ...READY, phase: 'denied', freshness: 'stale' } });
    }

    await tasks(5);
    const feed = openView('changes');
    expect(feed, 'the connection is followed while the graph is withheld').toBeDefined();
    if (feed === undefined) {
      return;
    }

    tell(feed, 1, { kind: 'answer', graph: { read: 'changes', answer: changePage() } });
    await tasks(3);
    const change = (sequence: number) => {
      tell(feed, sequence, {
        kind: 'delta',
        graph: {
          read: 'changes',
          delta: deltaOf({ nodes: [nodeChange('modified', '2000000000', 'widgets', 'w1')] }),
        },
      });
    };

    change(2);
    await apart();
    change(3);
    await tasks(8);

    const again = openView('neighbourhood');
    expect(again, 'a view of the graph is open').toBeDefined();
    if (again !== undefined) {
      tell(again, 1, { kind: 'answer', graph: { read: 'neighbourhood', answer: QUIET } });
    }

    await tasks(8);
    expect(graph()).not.toBeNull();
    await settle();
  });
});
