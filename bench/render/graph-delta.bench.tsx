/// <reference types="vite/client" />

/**
 * Graph page, following live: the host tells a delta of twenty changes to a neighbourhood of 250 resources (the shape of the Large fixture),
 * and one sample runs until the canvas draws them. The changes are applied to the graph the page holds, so the graph is not read again,
 * and no node that stays may move: a sample that moves one fails.
 */
import { Activity, createElement } from 'react';
import { flushSync } from 'react-dom';
import { describe, vi } from 'vitest';
import { MenuHost, ThemeProvider } from '@omniviewdev/kit';
import '@omniviewdev/kit/styles.css';
import '../../ui-next/global.css';
import type * as Api from '@omniviewdev/runtime/api';
import { createGraphPage, type GraphPageDeps } from '../../ui-next/graph/view/GraphPage';
import { GRAPH_PAGE, paramsOf } from '../../ui-next/graph/route';
import { changePage, coverageResult, edge, edgeChange, fakeConnections, fakeKinds, fakeRecorded, info, neighbourhood, node, nodeChange, REQUEST } from '../../ui-next/graph/testing';
import { createTabsStore, type TabsStore } from '../../ui-next/shell';
import type { RecordedStore } from '../../ui-next/shell/settings/model/recordedConnections';
import type { HostConnections } from '../../ui-next/plugins/host/connections';
import { createContributions, type PluginSource } from '../../ui-next/plugins/host/contributions';
import { HOST_PLUGIN, registerHostPage, type HostPageDefinition } from '../../ui-next/plugins/host/hostPages';
import { Published } from '../../ui-next/plugins/host/published';
import { createGraphDouble, deltaOf, type GraphDouble } from '../../ui-next/testing/graphDouble';

import { screenBench } from './harness/bench';
import { forceLayout, mount, waitFor, type Mounted } from './harness/dom';

// What the page binds is what the double of the host says of it, as it is in the page's tests.
const graph = vi.hoisted(() => ({ use: undefined as ((binding: unknown) => unknown) | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => graph.use?.(binding),
}));

const NOW_MS = 1_700_000_000_000;
/** An instant of the wire, in microseconds, `ms` after the clock of the page. */
const instant = (ms: number): string => String((NOW_MS + ms) * 1000);
const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];

// Distribute 225 leaves over 24 hubs. The first nine hubs get a tenth leaf.
const NODES = 250;
const HUBS = 24;
const LEAVES = NODES - HUBS - 1;
/** Ten of the resources on the outer ring come and go in a sample: ten resources and the ten relationships that join them are twenty changes. */
const COMING_AND_GOING = 10;

const hubId = (hub: number): string => `h${String(hub)}`;
const leafId = (hub: number, leaf: number): string => `s${String(hub)}-${String(leaf)}`;

const READ = neighbourhood(
  [
    node('widgets', 'w1', 0, 'live', CHECKOUT),
    ...Array.from({ length: HUBS }, (_, hub) => node('sprockets', hubId(hub), 1)),
    ...Array.from({ length: LEAVES }, (_, index) => node('sprockets', leafId(index % HUBS, Math.floor(index / HUBS)), 2)),
  ],
  [
    ...Array.from({ length: HUBS }, (_, hub) => edge(0, 1 + hub)),
    ...Array.from({ length: LEAVES }, (_, index) => edge(1 + (index % HUBS), 1 + HUBS + index)),
  ],
);

/** Where each node is drawn: each is a group with its own translation. */
const placesOf = (container: HTMLElement): ReadonlyMap<string, string> => new Map(Array.from(container.querySelectorAll('svg g[data-ov-hue]'), (shape): [string, string] => [shape.getAttribute('data-ov-id') ?? '', shape.getAttribute('transform') ?? '']));

/** The twenty changes of sample `round`: the resources on the outer ring go in an even round and come back in an odd one. */
function deltaFor(round: number) {
  const kind = round % 2 === 0 ? 'removed' : 'added';
  const at = instant(2_000 + round);
  const going = Array.from({ length: COMING_AND_GOING }, (_, index) => ({ hub: Math.floor(index / 5), leaf: index % 5 }));

  return deltaOf({
    nodes: going.map(({ hub, leaf }) => nodeChange(kind, at, 'sprockets', leafId(hub, leaf))),
    edges: going.map(({ hub, leaf }) => edgeChange(kind, at, ['sprockets', hubId(hub)], ['sprockets', leafId(hub, leaf)])),
  });
}

type Opened = { readonly host: GraphDouble; readonly shown: Mounted; readonly first: ReadonlyMap<string, string> };

let opened: Opened | undefined;
let round = 0;

/** The page on Explore over the host's double, with the access, the neighbourhood, the changes of the axis and the coverage answered, and every node drawn. */
async function open(): Promise<void> {
  const host = createGraphDouble();
  graph.use = host.bindings.use as (binding: unknown) => unknown;
  const kinds = fakeKinds();
  const connections = fakeConnections();
  const recorded = fakeRecorded();
  const deps: GraphPageDeps = {
    history: host.reads,
    kinds: kinds.port,
    recorded: () => recorded.source as unknown as RecordedStore,
    clock: { now: () => NOW_MS, tick: () => 0 },
    timers: {
      after: (ms, run) => {
        const timer = setTimeout(run, ms);
        return () => {
          clearTimeout(timer);
        };
      },
    },
    unavailable: () => undefined,
  };
  const page: HostPageDefinition = createGraphPage(deps);
  registerHostPage(page);
  const plugins: PluginSource = { getSnapshot: () => [], subscribe: () => () => undefined };
  const tabs: TabsStore = createTabsStore({ contributions: createContributions({ plugins, frames: new Published() }) });
  tabs.open({ route: { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: paramsOf(REQUEST) } }, { how: 'new' });
  const tabId = tabs.getSnapshot().order[0] ?? '';
  const shown = mount(
    <ThemeProvider>
      <MenuHost>
        <Activity mode="visible">{createElement(page.Page, { tabs, tabId, plugins, onRetry: vi.fn(), openPlugin: vi.fn(), connections: { store: connections.source } as unknown as HostConnections, openSettings: vi.fn() })}</Activity>
      </MenuHost>
    </ThemeProvider>,
  );

  // A call is waited for by how many were made: a call that is waited for itself is a promise, and the wait would end only when it is answered.
  await waitFor(() => host.calls.info.length > 0, { label: 'the page asks what the host records' });
  host.calls.info[0]?.resolve(info());
  await waitFor(() => host.calls.neighbourhood.length > 0, { label: 'the page reads the graph' });
  host.calls.neighbourhood[0]?.resolve({ ...READ, settled: instant(1_000) });
  await waitFor(() => host.calls.changes.length > 0 && host.calls.coverage.length > 0, { label: 'the page reads the axis' });
  host.calls.changes[0]?.resolve({ ...changePage(), settled: instant(1_000) });
  host.calls.coverage[0]?.resolve(coverageResult([]));
  await waitFor(() => placesOf(shown.container).size === NODES, { label: 'every node is drawn' });

  opened = { host, shown, first: placesOf(shown.container) };
  round = 0;
}

function close(): void {
  opened?.shown.unmount();
  opened = undefined;
  graph.use = undefined;
}

/** One sample: the host tells twenty changes, until the canvas draws them; and nothing that stays has moved, and the graph was not read again. */
async function applyTwenty(): Promise<void> {
  if (!opened) throw new Error('the page is not open');
  const { host, shown, first } = opened;
  const reads = host.calls.neighbourhood.length;
  const gone = round % 2 === 0;
  const delta = deltaFor(round);
  round += 1;

  flushSync(() => {
    host.bindings.more(delta);
  });
  const now = await waitFor(
    () => {
      const places = placesOf(shown.container);

      return places.size === (gone ? NODES - COMING_AND_GOING : NODES) ? places : undefined;
    },
    { label: gone ? 'the nodes that went are not drawn' : 'the nodes that came back are drawn' },
  );
  forceLayout();

  const moved = [...now].filter(([id, place]) => first.get(id) !== place);
  if (moved.length > 0) throw new Error(`${String(moved.length)} nodes moved, the first of them ${moved[0]?.[0] ?? ''}`);
  if (host.calls.neighbourhood.length !== reads) throw new Error('the graph was read again for changes that can be applied');
}

describe('graph page', () => {
  screenBench('graph page: apply 20 changes to 250 resources', applyTwenty, { setup: open, teardown: close });
});
