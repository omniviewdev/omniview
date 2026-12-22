import type { Cancellable } from '@omniviewdev/runtime/api';
import type { GraphHistoryInfo } from '@omniviewdev/runtime/models';
import type { HistoryHostV1, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useEffect, useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../../shell/palette/testing';
import type { RecordedState } from '../../shell/settings/model/recordedConnections';
import { recordedState } from '../../shell/settings/model/testing';
import type { ContextV1, DetailPageV1, DetailView } from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../testing';
import type { HistorySource } from './historyHost';
import { createGraphDouble } from '../../testing/graphDouble';
import { registerHostPage } from './hostPages';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import type { HostRoute } from './route';

// The history handle through the host, against an invented plugin (Acme) whose detail page offers a History tab only where its context has a handle. What is under test is what the host does with `ContextV1.history`: it gives the page a
// handle where the window has a history and records the page's connection and in no other place, follows the person's setting, lets the page offer a tab with the member of its view, and opens the Graph page in a new tab for the page's own plugin
// and connection. The history itself is a fake that answers at once.

const REFERENCE: ResourceReference = { address: { provider: 'acme', authority: 'saved', type: 'sprockets', scope: [{ dimension: 'bay', value: 'east' }], id: 'alpha' } };

/** What the page shows of the handle: what its first read said, and a button that shows the resource in the Graph page. */
function HistoryTab({ history }: { readonly history: HistoryHostV1 }) {
  const [said, setSaid] = useState('reading');
  useEffect(() => {
    void history.info().then((answer) => {
      setSaid(answer.available ? `available from ${answer.historyStart}` : `unavailable (${answer.reason ?? 'no reason'})`);
    });
  }, [history]);
  return (
    <div>
      <p>{`The history is ${said}.`}</p>
      <button
        type="button"
        onClick={() => {
          history.show({ reference: REFERENCE });
        }}
      >
        Show in Graph
      </button>
    </div>
  );
}

const view = (history: HistoryHostV1 | undefined): DetailView => ({
  state: { role: 'running', label: 'Running' },
  facts: [{ text: 'Sprocket' }],
  tabs: {
    overview: { kind: 'overview', sections: [{ id: 'details', kind: 'kv', title: 'Details', rows: [{ label: 'Bay', cell: { kind: 'text', text: 'east' } }] }] },
    ...(history === undefined ? {} : { history: { kind: 'custom', content: <HistoryTab history={history} /> } }),
  },
  ...(history === undefined ? {} : { extraTabs: [{ id: 'history', label: 'History', icon: 'history' }] }),
});

const sprocketPage: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/sprockets',
  definition: { kind: 'Sprocket', tile: { icon: 'box' }, identity: { name: 'name', facets: ['bay'] }, tabs: [{ id: 'overview', label: 'Overview' }] },
  usePage: (context: ContextV1) => ({
    scope: [{ label: 'Connection', icon: 'server', text: context.route.connection ?? 'none' }],
    source: { state: { kind: 'ready' }, view: view(context.history), refreshing: false, refresh: async () => undefined },
  }),
};

const entries: readonly PluginEntry[] = [{ id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme({ pages: { ...acme().pages, sprocket: sprocketPage } }) }];
const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
const noShells = Object.freeze([]);
const deep = (connection: string): HostRoute => ({ plugin: 'acme', page: 'sprocket', connection, params: { name: 'alpha', bay: 'east' } });

/** The history that answers `Info` at once; every other read waits for nothing and is not asked. */
const answered = <T,>(value: T): Cancellable<T> => Object.assign(Promise.resolve(value), { cancel: () => undefined });
const INFO: GraphHistoryInfo = { available: true, usage: { fileBytes: 0, logBytes: 0, usedBytes: 0, freeBytes: 0, historyStart: '' }, size: { usedBytes: 0, capBytes: 0, overCap: false }, historyStart: '1700000000000000', settings: [], neighbourhoodDepth: 2, skipped: [] };

/** The setting that says which connections are recorded: the test turns recording on and off. */
function setting(initial: RecordedState) {
  let state = initial;
  const listeners = new Set<() => void>();
  return {
    getSnapshot: () => state,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    markNoticed: async () => undefined,
    set: (next: RecordedState) => {
      state = next;
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}

const recording = (...connections: readonly string[]): RecordedState => recordedState(connections.map((connection) => ({ plugin: 'acme', connection })));

function sourceOf(recorded: HistorySource['recorded']): HistorySource {
  const never = (): Cancellable<never> => Object.assign(new Promise<never>(() => undefined), { cancel: () => undefined });
  return {
    reads: { info: () => answered(INFO), neighbourhood: never, changes: never, coverage: never, history: never, actionRuns: never, find: never },
    changes: createGraphDouble().changes.follower,
    authority: { resolve: () => answered({ target: { authority: 'current', provider: 'acme' } }) },
    catalog: never,
    refreshLinks: never,
    recorded,
    offered: () => true,
  };
}

function mount(route: HostRoute, over: Partial<PluginHostProps> = {}) {
  const props: PluginHostProps = { plugins, inventory: 'ready', link: route, onRetry: vi.fn(), onRetryInventory: vi.fn(), terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } }, ...over };
  return { ...render(<PluginHost {...props} />), user: userEvent.setup() };
}

const inStrip = (name: string) => screen.queryAllByRole('tab').find((tab) => tab.textContent === name && tab.closest('[aria-label="Sprocket sections"]') !== null);

beforeEach(() => {
  installDialog();
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
  // The Graph page of the build is not under test, and draws what it is given: the route it was opened with.
  registerHostPage({
    id: 'graph',
    title: 'Graph',
    icon: 'network',
    singleton: false,
    Page: ({ tabs, tabId }) => {
      const route = tabs.getSnapshot().tabs[tabId]?.location.route;
      return <p data-testid="graph-route">{JSON.stringify(route !== undefined && 'params' in route ? route.params : undefined)}</p>;
    },
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.location.hash = '';
});

describe('the history handle a page is given', () => {
  it('lets a page offer a tab where the window has a history and records the page\'s connection, and the page reads the history through the handle', async () => {
    const { user } = mount(deep('north'), { history: sourceOf(setting(recording('north'))) });

    expect(await screen.findByRole('tab', { name: 'History' })).toBeInTheDocument();
    expect(inStrip('Overview')).toBeDefined();
    await user.click(screen.getByRole('tab', { name: 'History' }));
    expect(await screen.findByText('The history is available from 1700000000000000.')).toBeInTheDocument();
  });

  it('gives a page no handle for a connection the window does not record, so it offers no tab', async () => {
    mount(deep('south'), { history: sourceOf(setting(recording('north'))) });

    expect(await screen.findByRole('heading', { level: 1, name: 'alpha' })).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'History' })).toBeNull();
  });

  it('gives a page no handle in a window with no history, and the page is drawn with the tabs of its definition', async () => {
    mount(deep('north'));

    expect(await screen.findByRole('heading', { level: 1, name: 'alpha' })).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'History' })).toBeNull();
    expect(screen.getByRole('tab', { name: 'Overview' })).toBeInTheDocument();
  });

  it('follows the person\'s setting: the tab appears when recording is turned on for the connection, and goes when it is turned off', async () => {
    const recorded = setting(recording());
    mount(deep('north'), { history: sourceOf(recorded) });
    expect(await screen.findByRole('heading', { level: 1, name: 'alpha' })).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'History' })).toBeNull();

    act(() => {
      recorded.set(recording('north'));
    });
    expect(await screen.findByRole('tab', { name: 'History' })).toBeInTheDocument();

    act(() => {
      recorded.set(recording());
    });
    expect(screen.queryByRole('tab', { name: 'History' })).toBeNull();
  });

  it('opens the Graph page in a new tab for the plugin and the connection of the page, and for the resource the page named', async () => {
    const { user } = mount(deep('north'), { history: sourceOf(setting(recording('north'))) });
    await user.click(await screen.findByRole('tab', { name: 'History' }));
    await user.click(await screen.findByRole('button', { name: 'Show in Graph' }));

    const route = JSON.parse((await screen.findByTestId('graph-route')).textContent ?? '{}') as Record<string, string>;
    expect(route).toEqual({ plugin: 'acme', connection: 'north', resource: JSON.stringify(['omniview.address.v1', 'acme', 'saved', 'sprockets', [['bay', 'east']], 'alpha']) });
  });
});
