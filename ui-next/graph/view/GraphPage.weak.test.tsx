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
import { createGraphDouble } from '../../testing/graphDouble';
import { GRAPH_PAGE, paramsOf } from '../route';
import {
  CHOSE_RINGS,
  fakeConnections,
  fakeKinds,
  fakeRecorded,
  farNode,
  info,
  keyEdge,
  neighbourhood,
  node,
  REQUEST,
  settle,
} from '../testing';
import { graphPageOf } from '../page';
import { createGraphBody, type GraphPageDeps } from './GraphPage';

// The page over the runtime's own graph client, against a double of the host's graph arm: what the page draws is what that client keeps of the events the arm tells of its neighbourhood.
const host = vi.hoisted(() => ({
  reads: new Map<string, string>(),
  graph: undefined as
    | undefined
    | { readonly viewId: string; readonly emit: (event: unknown) => void },
  bound: undefined as undefined | (() => void),
}));

vi.mock('../../../packages/omniviewdev-runtime/src/viewdata/client', () => ({
  DOCUMENT: 'document-one',
  Open: async (request: { readonly binding: string }) => {
    const viewId = `v${String(host.reads.size + 1)}`;
    const binding: unknown = JSON.parse(request.binding);
    host.reads.set(
      viewId,
      typeof binding === 'object' && binding !== null && 'read' in binding
        ? String(binding.read)
        : '',
    );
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
    if (host.reads.get(viewId) === 'neighbourhood') {
      host.graph = { viewId, emit };
      host.bound?.();
    }

    return () => undefined;
  },
  closeHostView: async () => undefined,
}));
vi.mock('../../../packages/omniviewdev-runtime/src/eventsReconnect', () => ({
  onEventsReconnect: () => () => undefined,
  observeEventsLink: () => () => undefined,
}));

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = node('widgets', 'w1', 0, 'live', CHECKOUT);
const QUIET = neighbourhood([CENTRE]);
const LINKED = neighbourhood(
  [CENTRE, farNode('orbit', 'east', 'balancers', 'lb-1', 1)],
  [keyEdge(0, 1, 'weak')],
);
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

afterEach(cleanup);

/** The page on a resource with the probable links chosen, its neighbourhood bound and told once. */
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
  const tabs: TabsStore = createTabsStore({
    contributions: createContributions({ plugins, frames: new Published() }),
  });
  tabs.open(
    { route: { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: paramsOf(REQUEST) } },
    { how: 'new' },
  );
  const tabId = tabs.getSnapshot().order[0] ?? '';
  tabs.setPageState(tabId, { ...CHOSE_RINGS, links: 'all' });
  const { promise: bound, resolve } = Promise.withResolvers<void>();
  host.bound = resolve;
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
  });
  await act(async () => {
    await bound;
  });

  let sequence = 0;
  return {
    history,
    /** The arm read the neighbourhood again and found another answer, which it tells the view. */
    tells: async (answer: typeof QUIET) => {
      sequence += 1;
      await act(async () => {
        host.graph?.emit({
          viewId: host.graph.viewId,
          viewGeneration: 'g1',
          sequence: String(sequence),
          kind: 'answer',
          graph: { read: 'neighbourhood', answer: JSON.parse(JSON.stringify(answer)) as unknown },
          state: READY,
        });
        await settle();
      });
    },
  };
}

const drawn = (name: RegExp) => screen.queryByRole('group', { name });

describe('the Graph page: a probable link that only the live index makes, on a quiet connection', () => {
  it('reaches the page when it opens and when it closes, and the page reads nothing of its own for it', async () => {
    const page = await followed();
    await page.tells(QUIET);
    expect(drawn(/^Graph, 1 resource and 0 relationships, /u)).not.toBeNull();

    await page.tells(LINKED);
    expect(drawn(/^Graph, 2 resources and 1 relationship, /u)).not.toBeNull();

    await page.tells(QUIET);
    expect(drawn(/^Graph, 1 resource and 0 relationships, /u)).not.toBeNull();
    expect(page.history.calls.neighbourhood).toEqual([]);
  });
});
