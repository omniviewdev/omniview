import { Link } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createActivityFeed } from '../../shell/panel/activity';
import { task } from '../../shell/panel/operations/testing';
import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore } from '../../shell';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { memoryStorage } from '../../shell/session/testing';
import type {
  ConnectionVerbResultV1,
  ContributionV1,
  CustomPageContextV1,
  InspectRecordV1,
  SidebarContextV1,
  SidebarNodeV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../testing';
import type { ConnectionsApi, StateRecord } from './connections/api';
import type * as folderPicker from './window/folderPicker';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE, type HostRoute } from './pages/route';

// jsdom makes no press that is a person's: each look is at a new one.
const { pickFolder } = vi.hoisted(() => ({
  pickFolder: vi.fn<(plugin: string, setting: string) => Promise<string>>(),
}));
vi.mock('./window/folderPicker', async (original) => ({
  ...(await original<typeof folderPicker>()),
  pickFolder,
}));
vi.mock('./pages/presses', () => {
  let presses = 0;
  return {
    countPresses: () => undefined,
    lastPress: () => {
      presses += 1;
      return presses;
    },
  };
});

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

// jsdom has no modal dialog: stand-ins that open and close the element, as the attribute does (what a modal does in a real engine is the browser's to show).
const modal = HTMLDialogElement.prototype as unknown as {
  showModal?: () => void;
  close?: () => void;
};
modal.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

modal.close ??= function close(this: HTMLDialogElement) {
  this.removeAttribute('open');
};

// The host's one clipboard function: a Copy control of a quick view's row copies through it and through nothing else.
const clipboard = vi.hoisted(() => vi.fn<(text: string) => Promise<boolean>>());
vi.mock('../../shell/panel/logs/clipboard', () => ({ copyToClipboard: clipboard }));

/** What the quick views of these pages called of their own: the primary command, and `onClose`, by the name of the widget. */
const calls: { primary: string[]; closed: string[] } = { primary: [], closed: [] };
/** The record of a widget: a title, two rows (the second with a Copy control) and the page's own callbacks. */
const quick = (name: string): InspectRecordV1 => ({
  title: `Widget ${name}`,
  rows: [
    { label: 'Kind', value: 'Widget' },
    { label: 'ID', value: `id-${name}`, copy: true },
  ],
  primary: {
    label: 'Open widget',
    onSelect: () => {
      calls.primary.push(name);
    },
  },
  onClose: () => {
    calls.closed.push(name);
  },
});

/** A record whose own functions throw: what the host does with a page's bug. */
const throwing: InspectRecordV1 = {
  title: 'Widget throwing',
  primary: {
    label: 'Open widget',
    onSelect: () => {
      throw new Error('select boom');
    },
  },
  onClose: () => {
    throw new Error('close boom');
  },
};

// The plugin's landing through the host (KL2), against an invented plugin (Acme) that declares one: a custom page of scope `plugin` that lists the plugin's connections from `context.connections` and opens one. The host's connection API is a fake with two
// connections of Acme and a start that connects; the list can be held on its way, so that an open that waits for it is seen to wait.

const NORTH = 'north-1';
const SOUTH = 'south-2';

function fakeHost() {
  const readiness: Record<string, string> = { [NORTH]: 'DISCONNECTED', [SOUTH]: 'CONNECTED' };
  let gate: PromiseWithResolvers<void> | undefined;
  const record = (id: string, name: string): StateRecord => ({
    connection: { id, name },
    readiness: readiness[id] ?? 'DISCONNECTED',
  });
  const api: ConnectionsApi = {
    check: vi.fn(async () => Promise.resolve({ status: 'CONNECTED' })),
    stop: vi.fn(async (_plugin: string, key: string) => {
      readiness[key] = 'DISCONNECTED';
      return Promise.resolve(undefined);
    }),
    accept: async () => undefined,
    remove: vi.fn(async () => Promise.resolve()),
    rename: vi.fn(async () => Promise.resolve()),
    load: vi.fn(async () => Promise.resolve([])),
    states: vi.fn(async () => {
      await gate?.promise;
      return { acme: [record(NORTH, 'north'), record(SOUTH, 'south')] };
    }),
    start: vi.fn(async (_plugin: string, key: string) => {
      readiness[key] = 'CONNECTED';
      return Promise.resolve({ status: 'CONNECTED' });
    }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  return {
    api,
    hold: () => {
      gate = Promise.withResolvers<void>();
    },
    release: () => {
      gate?.resolve();
    },
  };
}

function Landing({ context }: { readonly context: CustomPageContextV1 }) {
  const { connections } = context;
  const view = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  const [answer, setAnswer] = useState('');
  // What the person typed: the page's own state, which a change of the page's parameters must not take from it (KL7).
  const [typed, setTyped] = useState('');
  const said = (result: ConnectionVerbResultV1) => {
    setAnswer(result.ok ? 'done' : result.cancelled === true ? 'cancelled' : result.reason);
  };

  return (
    <section aria-label="Acme landing">
      <h1>Acme home</h1>
      <p>{`Filter: ${context.route.params.filter ?? 'all'}`}</p>
      <input
        aria-label="Search"
        value={typed}
        onChange={(event) => {
          setTyped(event.target.value);
        }}
      />
      <button
        type="button"
        onClick={() => {
          context.setParams({ filter: 'attention' });
        }}
      >
        Set the filter
      </button>
      <button
        type="button"
        onClick={() => {
          context.setParams({ filter: 'connected' }, { history: 'push' });
        }}
      >
        Push the filter
      </button>
      <button
        type="button"
        onClick={() => {
          // Plugin code that is not typed as the contract asks: the host reads what it is given.
          context.setParams({ filter: 3 } as unknown as Readonly<Record<string, string>>);
        }}
      >
        Ask for a number
      </button>
      <button
        type="button"
        onClick={() => {
          context.openPage?.({ page: 'all', params: { topic: 'alpha' } });
        }}
      >
        Open all
      </button>
      <button
        type="button"
        onClick={() => {
          context.openPage?.({ page: 'all' }, { newTab: true });
        }}
      >
        Open all in a new tab
      </button>
      <button
        type="button"
        onClick={() => {
          for (let count = 0; count < 10; count += 1) {
            context.openPage?.({ page: 'all' }, { newTab: true });
          }
        }}
      >
        Open ten new tabs
      </button>
      <button
        type="button"
        onClick={() => {
          context.openPage?.({ page: 'nowhere' });
        }}
      >
        Open nowhere
      </button>
      <button
        type="button"
        onClick={() => {
          context.settings?.open();
        }}
      >
        Open settings
      </button>
      <button
        type="button"
        onClick={() => {
          context.inspector?.show(quick('alpha'));
        }}
      >
        Inspect alpha
      </button>
      <button
        type="button"
        onClick={() => {
          context.inspector?.show(quick('beta'));
        }}
      >
        Inspect beta
      </button>
      <button
        type="button"
        onClick={() => {
          context.inspector?.show(null);
        }}
      >
        Inspect nothing
      </button>
      <button
        type="button"
        onClick={() => {
          setAnswer(`room: ${String(context.inspector?.hasRoom?.())}`);
        }}
      >
        Ask for room
      </button>
      <button
        type="button"
        onClick={() => {
          // A record the host does not admit: a title that is nothing once cleaned.
          context.inspector?.show({ title: ' ' });
        }}
      >
        Inspect badly
      </button>
      <button
        type="button"
        onClick={() => {
          context.inspector?.show(throwing);
        }}
      >
        Inspect throwing
      </button>
      <button
        type="button"
        onClick={() => {
          // A record whose primary command replaces it with one that has none: the control that was pressed goes with the record it was in.
          context.inspector?.show({
            ...quick('alpha'),
            primary: {
              label: 'Open widget',
              onSelect: () => {
                context.inspector?.show({ title: 'Replacement' });
              },
            },
          });
        }}
      >
        Inspect then replace
      </button>
      <Link to={{ page: 'landing', params: { filter: 'connected' } }}>Link to connected</Link>
      <Link to={{ page: 'all' }}>Link to all</Link>
      <p role="status">
        {view.loaded
          ? `${String(view.connections.length)} connections`
          : 'Reading the connections…'}
      </p>
      <p aria-label="Last answer">{answer}</p>
      {view.connections.map((connection) => (
        <div key={connection.key}>
          <button
            type="button"
            onClick={() => {
              void connections.open(connection.key);
            }}
          >
            {`Open ${connection.name}`}
          </button>
          <button
            type="button"
            onClick={() => {
              void connections.open(connection.key, { newWindow: true }).then(said);
            }}
          >
            {`Open ${connection.name} in a window`}
          </button>
          <button
            type="button"
            onClick={() => {
              void connections.disconnect(connection.key).then(said);
            }}
          >
            {`Disconnect ${connection.name}`}
          </button>
        </div>
      ))}
    </section>
  );
}

/** A second page of the plugin that is read in no connection, with a state of its own. */
function All({ context }: { readonly context: CustomPageContextV1 }) {
  const [typed, setTyped] = useState('');
  return (
    <section aria-label="Acme all">
      <h1>Acme all</h1>
      <p>{`Topic: ${context.route.params.topic ?? 'none'}`}</p>
      <input
        aria-label="Search all"
        value={typed}
        onChange={(event) => {
          setTyped(event.target.value);
        }}
      />
      <Link to={{ page: 'landing' }}>Link to the landing</Link>
    </section>
  );
}

/** What a page of a connection was last given to change its own parameters and to open things with: a test keeps the calls a page left behind. */
const given: {
  setParams: CustomPageContextV1['setParams'] | undefined;
  openPage: CustomPageContextV1['openPage'];
  settings: CustomPageContextV1['settings'];
  inspector: CustomPageContextV1['inspector'];
  openExternal?: CustomPageContextV1['openExternal'];
  stopRun?: CustomPageContextV1['stopRun'];
} = { setParams: undefined, openPage: undefined, settings: undefined, inspector: undefined };

/** A page of a connection (scope `connection`): it reads the connection and a parameter, changes the parameter itself, and links to the same page in another connection. */
function Settings({ context }: { readonly context: CustomPageContextV1 }) {
  const [typed, setTyped] = useState('');
  const { setParams, openPage, settings, inspector, openExternal, stopRun } = context;
  useEffect(() => {
    Object.assign(given, { setParams, openPage, settings, inspector, openExternal, stopRun });
  }, [setParams, openPage, settings, inspector, openExternal, stopRun]);
  return (
    <section aria-label="Acme settings">
      <h1>Acme settings</h1>
      <p>{`Connection: ${context.route.connection ?? 'none'}`}</p>
      <p>{`Tab: ${context.route.params.tab ?? 'none'}`}</p>
      <input
        aria-label="Note"
        value={typed}
        onChange={(event) => {
          setTyped(event.target.value);
        }}
      />
      <button
        type="button"
        onClick={() => {
          context.setParams({ tab: 'logs' });
        }}
      >
        Show the logs
      </button>
      <button
        type="button"
        onClick={() => {
          context.inspector?.show(quick('north'));
        }}
      >
        Inspect here
      </button>
      <button
        type="button"
        onClick={() => {
          context.openPage?.({ page: 'settings', params: { tab: 'metrics' } }, { newTab: true });
        }}
      >
        Open this page in a new tab
      </button>
      <Link to={{ page: 'settings', params: { connection: SOUTH } }}>Show south</Link>
    </section>
  );
}

/**
 * A page written as the contract asks of one that keeps a quick view open: it mirrors its own open state in an effect that calls `show`, so what the host drops with the page (another tab) is back when the page is on screen again, and its `onClose` is the person's close.
 */
function Mirror({ context }: { readonly context: CustomPageContextV1 }) {
  const { inspector, openPage } = context;
  const [open, setOpen] = useState<string>();
  useEffect(() => {
    inspector?.show(
      open === undefined
        ? null
        : {
            ...quick(open),
            onClose: () => {
              calls.closed.push(open);
              setOpen(undefined);
            },
          },
    );
  }, [inspector, open]);
  return (
    <section aria-label="Acme mirror">
      <h1>Acme mirror</h1>
      <button
        type="button"
        onClick={() => {
          setOpen('alpha');
        }}
      >
        Open alpha
      </button>
      <button
        type="button"
        onClick={() => {
          setOpen('beta');
        }}
      >
        Open beta
      </button>
      <button
        type="button"
        onClick={() => {
          openPage?.({ page: 'mirror' }, { newTab: true });
        }}
      >
        Another tab
      </button>
    </section>
  );
}

/** Acme, with a landing or without one: the same plugin otherwise. */
const entry = (
  landing: boolean,
  sidebar: ContributionV1['sidebar'] = acme().sidebar,
): PluginEntry => ({
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: landing
    ? acme({
        pages: {
          ...acme().pages,
          landing: {
            kind: 'custom',
            scope: 'plugin',
            title: 'Acme home',
            icon: 'house',
            Body: Landing,
          },
          all: { kind: 'custom', scope: 'plugin', title: 'Acme all', icon: 'server', Body: All },
          settings: {
            kind: 'custom',
            scope: 'connection',
            title: 'Acme settings',
            icon: 'settings-2',
            Body: Settings,
          },
          mirror: {
            kind: 'custom',
            scope: 'plugin',
            title: 'Acme mirror',
            icon: 'server',
            Body: Mirror,
          },
        },
        landing: 'landing',
        sidebar,
      })
    : acme(),
});

const link = (page: string | undefined): HostRoute => ({
  plugin: 'acme',
  page,
  connection: undefined,
  params: {},
});

/** A saved window whose tabs are these, the last on screen: `[id, plugin, page, title, params?]`. */
const saved = (
  ...tabs: ReadonlyArray<
    readonly [string, string, string, string, Readonly<Record<string, string>>?]
  >
) =>
  openSession(
    memoryStorage().storage,
    JSON.stringify({
      version: SESSION_VERSION,
      tabs: {
        version: 2,
        active: tabs.at(-1)?.[0] ?? null,
        tabs: tabs.map(([id, plugin, page, title, params = {}]) => ({
          id,
          route: { plugin, contribution: page, params },
          key:
            Object.keys(params).length === 0
              ? `${plugin}:${page}`
              : `${plugin}:${page}?${JSON.stringify(params)}`,
          face: {
            title,
            icon: 'box',
            path: [],
            facets: [],
            pluginName: plugin === 'host' ? '' : 'Acme plugin',
            singleton: false,
            identity: 'key',
          },
          pinned: false,
          preview: false,
          history: { entries: [{ plugin, contribution: page, params }], index: 0 },
        })),
      },
      rail: null,
      panel: { version: 1 },
    }),
  );

function mount(plugin: PluginEntry, over: Partial<PluginHostProps> = {}, host = fakeHost()) {
  const entries: readonly PluginEntry[] = [plugin];
  const props: PluginHostProps = {
    plugins: { getSnapshot: () => entries, subscribe: () => () => undefined },
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    panel: createPanelStore(),
    connections: host.api,
    ...over,
  };
  render(<PluginHost {...props} />);
  return { host, user: userEvent.setup() };
}

const faces = (): Array<string | null> =>
  screen.queryAllByRole('tab').map((tab) => tab.textContent);
const heading = async () => screen.findByRole('heading', { level: 1, name: 'Acme home' });
const row = (container: HTMLElement) => within(container).getByRole('button', { name: /Acme/ });
const rail = () => within(screen.getByRole('group', { name: 'Plugins' }));

// The native window's least width: jsdom's own 1,024 draws no right region.
const ownWidth = window.innerWidth;
const width = (value: number) =>
  Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value });
beforeEach(() => {
  width(1280);
});
afterEach(() => {
  cleanup();
  width(ownWidth);
});

describe('a plugin that declares a landing', () => {
  it("is what Home's row, the rail and + open, with no choosing of a connection and without waiting for the list of connections", async () => {
    const host = fakeHost();
    host.hold();
    const { user } = mount(entry(true), { session: saved(['h', 'host', 'home', 'Home']) }, host);

    await user.click(row(await screen.findByRole('region', { name: 'Plugins you can open' })));
    expect(await heading()).toBeInTheDocument();
    expect(faces()).toEqual(['Home', 'Acme home']);
    expect(screen.queryByText(/Choose one of the connections/)).toBeNull();
    // The list has not come back, and the landing is open and says so.
    expect(
      within(screen.getByRole('region', { name: 'Acme landing' })).getByRole('status'),
    ).toHaveTextContent('Reading the connections…');
    host.release();

    await user.click(screen.getByRole('tab', { name: 'Home' }));
    await user.click(rail().getByRole('button', { name: 'Acme' }));
    await waitFor(() => {
      expect(screen.getByRole('tab', { name: 'Acme home' })).toHaveAttribute(
        'aria-selected',
        'true',
      );
    });

    await user.click(screen.getByRole('button', { name: 'New tab' }));
    expect(faces()).toEqual(['Home', 'Acme home', 'Acme home']);
  });

  it('is what a route to a page of a connection that names no connection opens, with two connections and none used: the plugin chooses nothing for the person', async () => {
    mount(entry(true), { link: link('widgets') });

    expect(await heading()).toBeInTheDocument();
    expect(faces()).toEqual(['Acme home']);
  });

  it('opens a tab for a connection that is pressed: the host starts it first, and the landing stays', async () => {
    const { user, host } = mount(entry(true), { link: link(undefined) });

    await user.click(await screen.findByRole('button', { name: 'Open north' }));

    await waitFor(() => {
      expect(faces()).toEqual(['Acme home', 'Widgets']);
    });
    expect(host.api.start).toHaveBeenCalledExactlyOnceWith('acme', NORTH);
    expect(screen.getByRole('tab', { name: /Widgets/ })).toHaveAttribute('aria-selected', 'true');
  });

  it('keeps the landing and opens the connection behind it when the command key is held on the press', async () => {
    const { user } = mount(entry(true), { link: link(undefined) });

    await user.keyboard('{Control>}');
    await user.click(await screen.findByRole('button', { name: 'Open north' }));
    await user.keyboard('{/Control}');

    await waitFor(() => {
      expect(faces()).toEqual(['Acme home', 'Widgets']);
    });
    expect(screen.getByRole('tab', { name: 'Acme home' })).toHaveAttribute('aria-selected', 'true');
  });

  it("has no scope lane and no sidebar while it is on screen, and the plugin's rail entry is current; a page of a connection has the sidebar back", async () => {
    const { user } = mount(entry(true), { link: link(undefined) });
    await heading();

    expect(screen.queryByRole('group', { name: 'Acme scope' })).toBeNull();
    expect(screen.queryByRole('navigation', { name: 'Acme navigation' })).toBeNull();
    expect(rail().getByRole('button', { name: 'Acme' })).toHaveAttribute('aria-current', 'true');

    await user.click(await screen.findByRole('button', { name: 'Open south' }));
    expect(await screen.findByRole('navigation', { name: 'Acme navigation' })).toBeInTheDocument();
  });

  it('comes back with a saved window: drawn from the face it was saved with until its plugin has loaded, and then as the page', () => {
    let entries: readonly PluginEntry[] = [{ id: 'acme', name: 'Acme plugin', phase: 'loading' }];
    const listeners = new Set<() => void>();
    const plugins = {
      getSnapshot: () => entries,
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
    };
    mount(entry(true), { plugins, session: saved(['l', 'acme', 'landing', 'Acme home']) });
    expect(faces()).toEqual(['Acme home']);
    expect(screen.queryByRole('heading', { level: 1, name: 'Acme home' })).toBeNull();

    act(() => {
      entries = [entry(true)];
      for (const listener of [...listeners]) {
        listener();
      }
    });

    expect(screen.getByRole('heading', { level: 1, name: 'Acme home' })).toBeInTheDocument();
    expect(faces()).toEqual(['Acme home']);
  });
});

describe('the verbs of a landing', () => {
  it("asks the person in the host's own dialog before it stops a connection, naming the connection and the tabs of it that are open: a no stops nothing and the plugin is told so, a yes stops it", async () => {
    const { user, host } = mount(entry(true), { link: link(undefined) });
    // Opened behind the landing, which the person stays on.
    await user.keyboard('{Control>}');
    await user.click(await screen.findByRole('button', { name: 'Open south' }));
    await user.keyboard('{/Control}');
    await waitFor(() => {
      expect(faces()).toEqual(['Acme home', 'Widgets']);
    });

    await user.click(await screen.findByRole('button', { name: 'Disconnect south' }));
    const dialog = await screen.findByRole('dialog', { name: 'Disconnect' });

    expect(within(dialog).getByText('south')).toBeInTheDocument();
    expect(
      within(dialog).getByText('1 open tab of south will lose the connection.'),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByLabelText('Last answer')).toHaveTextContent('cancelled');
    expect(host.api.stop).not.toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: 'Disconnect south' }));
    await user.click(
      within(await screen.findByRole('dialog', { name: 'Disconnect' })).getByRole('button', {
        name: 'Disconnect',
      }),
    );
    await waitFor(() => {
      expect(screen.getByLabelText('Last answer')).toHaveTextContent('done');
    });
    expect(host.api.stop).toHaveBeenCalledExactlyOnceWith('acme', SOUTH);
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});

describe('a plugin that declares none', () => {
  it("is completed as it was: Home's row opens Home, where the window would choose", async () => {
    const { user } = mount(entry(false));

    await user.click(row(screen.getByRole('region', { name: 'Plugins you can open' })));

    expect(await screen.findByRole('heading', { level: 1, name: 'Home' })).toBeInTheDocument();
    expect(faces()).toEqual(['Home']);
  });
});

// The plugin's sidebar on its landing (KL5): Acme's hook answers a navigator for the landing from the connections it is given (an entry that opens the landing, one that opens it with a parameter, and a group of its connections, each a leaf that opens that connection, with a badge on the
// ones that are not connected), and nothing for a page of a connection, where its skeleton stands.
const seen: SidebarContextV1[] = [];

function useNavigator(context: SidebarContextV1): readonly SidebarNodeV1[] | undefined {
  seen.push(context);
  const { connections, route } = context;
  const view = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  return useMemo(
    () =>
      route.page === 'landing'
        ? [
            { id: 'landing', label: 'All', icon: 'layers', count: view.connections.length },
            {
              id: 'attention',
              label: 'Needs attention',
              icon: 'bell',
              count: view.connections.filter((connection) => connection.role === 'attention')
                .length,
              page: 'landing',
              params: { filter: 'attention' },
            },
            {
              id: 'connections',
              label: 'Connections',
              icon: 'server',
              children: view.connections.map((connection): SidebarNodeV1 => ({
                id: `connection-${connection.key}`,
                label: connection.name,
                icon: 'server',
                tone: 'green',
                connection: connection.key,
                ...(connection.role === 'healthy'
                  ? {}
                  : { status: { role: connection.role, label: connection.word } }),
              })),
            },
          ]
        : undefined,
    [route.page, view],
  );
}

describe('a plugin whose sidebar answers on its landing', () => {
  const navigated = () => entry(true, { ...acme().sidebar, useNodes: useNavigator });
  const sidebar = async () =>
    within(await screen.findByRole('navigation', { name: 'Acme navigation' }));

  it("draws what its hook answers for the landing and no skeleton under it, and the hook is given a route that names no connection and the plugin's connections; a badge is part of what its row says", async () => {
    seen.length = 0;
    const { user } = mount(navigated(), { link: link(undefined) });
    const tree = await sidebar();

    expect(await tree.findByRole('treeitem', { name: 'All, 2' })).toBeInTheDocument();
    expect(tree.queryByRole('treeitem', { name: 'Group' })).toBeNull();
    await user.click(tree.getByRole('treeitem', { name: 'Connections' }));
    expect(tree.getAllByRole('treeitem').map((item) => item.textContent)).toEqual([
      'All 2',
      'Needs attention 0',
      'Connections',
      'north',
      'south',
    ]);
    expect(seen.at(-1)?.route).toEqual({ page: 'landing', connection: undefined, params: {} });
    expect(seen.at(-1)?.connections.open).toEqual(expect.any(Function));
  });

  it('opens the landing with the parameters of an entry, in the tab on screen, and selects that entry and no other: the page reads the parameters', async () => {
    const { user } = mount(navigated(), { link: link(undefined) });
    const tree = await sidebar();
    expect(await tree.findByRole('treeitem', { name: 'All, 2' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    expect(screen.getByText('Filter: all')).toBeInTheDocument();

    await user.click(tree.getByRole('treeitem', { name: 'Needs attention, 0' }));

    expect(await screen.findByText('Filter: attention')).toBeInTheDocument();
    expect(tree.getByRole('treeitem', { name: 'Needs attention, 0' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    expect(tree.getByRole('treeitem', { name: 'All, 2' })).toHaveAttribute(
      'aria-selected',
      'false',
    );
    expect(faces()).toEqual(['Acme home']);
  });

  it("opens a connection from the entry that names it, as a press on one of Home's rows does: the host starts it first, and the connection's home opens beside the landing", async () => {
    const { user, host } = mount(navigated(), { link: link(undefined) });
    const tree = await sidebar();
    await user.click(await tree.findByRole('treeitem', { name: 'Connections' }));

    await user.click(tree.getByRole('treeitem', { name: /^north/ }));

    await waitFor(() => {
      expect(faces()).toEqual(['Acme home', 'Widgets']);
    });
    expect(host.api.start).toHaveBeenCalledExactlyOnceWith('acme', NORTH);
  });

  it("says why when the connection cannot be opened, as the host says it of a row of Problems: an error notice that names the connection, with the host's sentence, and no tab opens", async () => {
    const { user, host } = mount(navigated(), { link: link(undefined) });
    vi.mocked(host.api.start).mockResolvedValueOnce({ status: 'UNAUTHORIZED' });
    const tree = await sidebar();
    await user.click(await tree.findByRole('treeitem', { name: 'Connections' }));

    await user.click(tree.getByRole('treeitem', { name: /^north/ }));

    const notice = await screen.findByRole('alert', { name: "Error: Couldn't open north" });
    expect(within(notice).getByText('The connection needs you to sign in.')).toBeInTheDocument();
    expect(faces()).toEqual(['Acme home']);
  });

  it('comes back from a saved window at the place it was saved at: the parameters of the landing are kept, the page reads them and the entry that opens them is selected', async () => {
    mount(navigated(), {
      session: saved(['l', 'acme', 'landing', 'Acme home', { filter: 'attention' }]),
    });

    expect(await screen.findByText('Filter: attention')).toBeInTheDocument();
    expect(
      await (await sidebar()).findByRole('treeitem', { name: 'Needs attention, 0' }),
    ).toHaveAttribute('aria-selected', 'true');
  });
});

// A plugin with no hook has its declared entries, and on a page that is read in no connection those of them that need none.
describe('a plugin with no sidebar hook on a page that is read in no connection', () => {
  const sidebar: ContributionV1['sidebar'] = {
    ...acme().sidebar,
    nodes: [...acme().sidebar.nodes, { id: 'all', label: 'Everything', icon: 'server' }],
  };
  const tree = async () =>
    within(await screen.findByRole('navigation', { name: 'Acme navigation' }));

  it('draws the declared entries that need no connection, and no other', async () => {
    const { user } = mount(entry(true, sidebar), { link: link(undefined) });
    await heading();

    const entries = await tree();
    expect(entries.getAllByRole('treeitem').map((item) => item.textContent)).toEqual([
      'Everything',
    ]);
    await user.click(entries.getByRole('treeitem', { name: 'Everything' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'Acme all' })).toBeInTheDocument();
    expect(entries.getByRole('treeitem', { name: 'Everything' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
  });

  it("shows them beside its landing when its rail entry is pressed on another plugin's page", async () => {
    const other: PluginEntry = {
      id: 'other',
      name: 'Other plugin',
      phase: 'ready',
      contribution: acme({ plugin: { name: 'Other' } }),
    };
    const entries: readonly PluginEntry[] = [other, entry(true, sidebar)];
    const { user } = mount(entry(true, sidebar), {
      plugins: { getSnapshot: () => entries, subscribe: () => () => undefined },
      session: saved(['o', 'other', 'widgets', 'Widgets']),
    });

    await user.click(
      await within(await screen.findByRole('group', { name: 'Plugins' })).findByRole('button', {
        name: 'Acme',
      }),
    );

    expect(await (await tree()).findByRole('treeitem', { name: 'Everything' })).toBeInTheDocument();
    expect(faces()).toEqual(['Widgets', 'Acme home']);
  });
});

// A custom page changes its own parameters in place (KL7): `context.setParams`, a link, an entry of the sidebar, and Back and Forward all move the tab to the same page with other parameters, and the Body, with what it keeps in state, is the same one before and after.
describe('a custom page that changes its own parameters', () => {
  const navigated = () => entry(true, { ...acme().sidebar, useNodes: useNavigator });
  const tree = async () =>
    within(await screen.findByRole('navigation', { name: 'Acme navigation' }));
  const search = () => screen.getByRole('textbox', { name: 'Search' });
  const back = () => screen.getByRole('button', { name: 'Back' });
  const forward = () => screen.getByRole('button', { name: 'Forward' });

  it("is given the new parameters by setParams while its Body stays, with what it keeps in state: the sidebar's current entry follows, and nothing is added to the tab's history", async () => {
    const { user } = mount(navigated(), { link: link(undefined) });
    await user.type(await screen.findByRole('textbox', { name: 'Search' }), 'abc');
    const field = search();

    await user.click(screen.getByRole('button', { name: 'Set the filter' }));

    expect(await screen.findByText('Filter: attention')).toBeInTheDocument();
    expect(search()).toBe(field);
    expect(field).toHaveValue('abc');
    expect((await tree()).getByRole('treeitem', { name: 'Needs attention, 0' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    expect(back()).toHaveAttribute('aria-disabled', 'true');
  });

  it('steps through the parameters it pushed with Back and Forward, in place: the Body is the one it started with at every step', async () => {
    const { user } = mount(navigated(), { link: link(undefined) });
    await user.type(await screen.findByRole('textbox', { name: 'Search' }), 'abc');
    const field = search();

    await user.click(screen.getByRole('button', { name: 'Push the filter' }));
    expect(await screen.findByText('Filter: connected')).toBeInTheDocument();
    expect(back()).not.toHaveAttribute('aria-disabled');
    await user.click(back());
    expect(await screen.findByText('Filter: all')).toBeInTheDocument();
    await user.click(forward());

    expect(await screen.findByText('Filter: connected')).toBeInTheDocument();
    expect(search()).toBe(field);
    expect(field).toHaveValue('abc');
  });

  it("keeps the Body when a link or an entry of the sidebar opens the same page with other parameters, as setParams does: the place is one tab, and the tab's Body is not drawn again", async () => {
    const { user } = mount(navigated(), { link: link(undefined) });
    await user.type(await screen.findByRole('textbox', { name: 'Search' }), 'abc');
    const field = search();

    await user.click(screen.getByRole('link', { name: 'Link to connected' }));
    expect(await screen.findByText('Filter: connected')).toBeInTheDocument();
    await user.click((await tree()).getByRole('treeitem', { name: 'Needs attention, 0' }));

    expect(await screen.findByText('Filter: attention')).toBeInTheDocument();
    expect(search()).toBe(field);
    expect(field).toHaveValue('abc');
    expect(faces()).toEqual(['Acme home']);
  });

  it('is kept by tab and not by place: two tabs of one page with different parameters have a Body each, and a change in one leaves the other as it was', async () => {
    const { user } = mount(navigated(), { link: link(undefined) });
    await user.type(await screen.findByRole('textbox', { name: 'Search' }), 'abc');
    await user.click(screen.getByRole('button', { name: 'Set the filter' }));
    expect(await screen.findByText('Filter: attention')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'New tab' }));
    expect(await screen.findByText('Filter: all')).toBeInTheDocument();
    expect(search()).toHaveValue('');
    await user.type(search(), 'xyz');
    await user.click(screen.getByRole('button', { name: 'Push the filter' }));
    expect(await screen.findByText('Filter: connected')).toBeInTheDocument();

    await user.click(screen.getAllByRole('tab')[0]);
    expect(await screen.findByText('Filter: attention')).toBeInTheDocument();
    expect(search()).toHaveValue('abc');
    await user.click(screen.getAllByRole('tab')[1]);
    expect(await screen.findByText('Filter: connected')).toBeInTheDocument();
    expect(search()).toHaveValue('xyz');
  });

  it('is drawn again from scratch when the tab goes to another page: the page it left has none of what it kept when the tab comes back to it', async () => {
    const { user } = mount(navigated(), { link: link(undefined) });
    await user.type(await screen.findByRole('textbox', { name: 'Search' }), 'abc');

    await user.click(screen.getByRole('link', { name: 'Link to all' }));
    expect(await screen.findByRole('heading', { name: 'Acme all' })).toBeInTheDocument();
    await user.click(back());

    expect(await screen.findByRole('heading', { name: 'Acme home' })).toBeInTheDocument();
    expect(search()).toHaveValue('');
  });

  it('ignores a call that holds anything but text, with one line in the console: the route stays as it was', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { user } = mount(navigated(), {
      session: saved(['l', 'acme', 'landing', 'Acme home', { filter: 'attention' }]),
    });
    await user.click(await screen.findByRole('button', { name: 'Ask for a number' }));

    expect(screen.getByText('Filter: attention')).toBeInTheDocument();
    expect(back()).toHaveAttribute('aria-disabled', 'true');
    expect(
      warn.mock.calls.filter(([line]) => typeof line === 'string' && line.startsWith('[plugins]')),
    ).toEqual([
      ['[plugins] acme page landing: setParams was ignored: the parameter "filter" is not text'],
    ]);
    warn.mockRestore();
  });

  it("does nothing for a call that names the parameters the page has: no entry is added to the tab's history, even for a push", async () => {
    const { user } = mount(navigated(), {
      session: saved(['l', 'acme', 'landing', 'Acme home', { filter: 'connected' }]),
    });
    await user.click(await screen.findByRole('button', { name: 'Push the filter' }));

    expect(screen.getByText('Filter: connected')).toBeInTheDocument();
    expect(back()).toHaveAttribute('aria-disabled', 'true');
  });

  it('keeps the connection a page of a connection is read in when it sets its own parameters, and its Body with them: a call never changes the scope', async () => {
    const { user } = mount(navigated(), {
      link: { plugin: 'acme', page: 'settings', connection: NORTH, params: {} },
    });
    await user.type(await screen.findByRole('textbox', { name: 'Note' }), 'abc');
    const field = screen.getByRole('textbox', { name: 'Note' });

    await user.click(screen.getByRole('button', { name: 'Show the logs' }));

    expect(await screen.findByText('Tab: logs')).toBeInTheDocument();
    expect(screen.getByText(`Connection: ${NORTH}`)).toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Note' })).toBe(field);
    expect(field).toHaveValue('abc');
  });

  it('holds a call to the page that made it: one a page of another connection left behind, and one from before the page was drawn again, change nothing; the page that is drawn can', async () => {
    const openSettingsWindow = vi.fn(async (_target?: string) => undefined);
    const { user } = mount(navigated(), {
      link: { plugin: 'acme', page: 'settings', connection: NORTH, params: {} },
      openSettingsWindow,
    });
    expect(await screen.findByText(`Connection: ${NORTH}`)).toBeInTheDocument();
    const left = { ...given };
    // What a callback a page left behind does, if the host did not hold it: change the parameters, go to another page, ask for Settings.
    const callLeft = () => {
      act(() => {
        left.setParams?.({ tab: 'logs' });
        left.openPage?.({ page: 'all' });
        left.settings?.open();
        left.inspector?.show(quick('left'));
      });
    };

    // South's page is another tab: north's is not on screen, and a call from it changes neither.
    await user.click(screen.getByRole('link', { name: 'Show south' }));
    expect(await screen.findByText(`Connection: ${SOUTH}`)).toBeInTheDocument();
    callLeft();
    for (const tab of screen.getAllByText(/^Tab:/)) {
      expect(tab).toHaveTextContent('Tab: none');
    }

    expect(screen.queryByRole('complementary')).toBeNull();
    fireEvent(
      screen.getByRole('tab', { selected: true, name: /south/ }),
      new MouseEvent('auxclick', { button: 1, bubbles: true, cancelable: true }),
    );
    await user.click(screen.getByRole('tab', { name: /north/ }));
    expect(await screen.findByText(`Connection: ${NORTH}`)).toBeInTheDocument();

    // Back is north's page again, drawn anew: the callbacks of the page that was are still not its own.
    act(() => {
      given.openPage?.({ page: 'widgets' });
    });
    await user.click(back());
    expect(await screen.findByText(`Connection: ${NORTH}`)).toBeInTheDocument();
    callLeft();
    expect(screen.getByText('Tab: none')).toBeInTheDocument();
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(faces()).toHaveLength(1);
    expect(openSettingsWindow).not.toHaveBeenCalled();

    act(() => {
      given.setParams?.({ tab: 'logs' });
    });
    expect(await screen.findByText('Tab: logs')).toBeInTheDocument();
    expect(screen.getByText(`Connection: ${NORTH}`)).toBeInTheDocument();
    // A quick view the page that is drawn shows is its own: the one that left shows none.
    act(() => {
      given.inspector?.show(quick('north'));
    });
    expect(await screen.findByRole('complementary', { name: 'Widget north' })).toBeInTheDocument();
    act(() => {
      given.openPage?.({ page: 'all' });
      given.settings?.open();
    });
    expect(await screen.findByRole('heading', { name: 'Acme all' })).toBeInTheDocument();
    expect(openSettingsWindow).toHaveBeenCalledExactlyOnceWith(
      '/settings?section=plugins&plugin=acme',
    );
  });

  it("stops a run on an object of its own connection on the person's yes, whatever that connection is in, and not from a page that has left", async () => {
    const reference = {
      address: { provider: 'acme', authority: 'a1', type: 'widgets', scope: [], id: 'web' },
    };
    const run = (
      id: string,
      connection: string,
      cancellation: 'available' | 'requested' = 'available',
    ) =>
      task(id, {
        cancellation,
        source: {
          pluginID: 'acme',
          connectionID: connection,
          resource: { route: { connection }, reference },
        },
      });
    const cancel = vi.fn(async (id: string) => run(id, NORTH, 'requested'));
    const { feed, push } = createActivityFeed({
      askStop: async () => ({ id: 'q-1' }),
      cancel,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
      readRun: undefined,
    });
    push([run('r-north', NORTH), run('r-south', SOUTH)]);
    const { user } = mount(navigated(), {
      link: { plugin: 'acme', page: 'settings', connection: NORTH, params: {} },
      activity: feed,
    });
    expect(await screen.findByText(`Connection: ${NORTH}`)).toBeInTheDocument();
    const left = given.stopRun;
    let heard: Promise<string> | undefined;
    await user.click(screen.getByText(`Connection: ${NORTH}`));
    act(() => {
      heard = left?.({ reference });
    });
    await user.click(
      within(await screen.findByRole('dialog', { name: /^Stop / })).getByRole('button', {
        name: 'Stop',
      }),
    );
    expect(await heard).toBe('reached');
    expect(cancel).toHaveBeenCalledExactlyOnceWith('r-north', 'q-1');

    await user.click(screen.getByRole('link', { name: 'Show south' }));
    expect(await screen.findByText(`Connection: ${SOUTH}`)).toBeInTheDocument();
    expect(await left?.({ reference })).toBe('failed');
    expect(cancel).toHaveBeenCalledOnce();
  });

  it('asks for a folder for a setting of its own plugin, and not from a page that has left', async () => {
    pickFolder.mockResolvedValue('added');
    vi.spyOn(document, 'hasFocus').mockReturnValue(true);
    const { user } = mount(navigated(), {
      link: { plugin: 'acme', page: 'settings', connection: NORTH, params: {} },
      userActivation: () => true,
    });
    expect(await screen.findByText(`Connection: ${NORTH}`)).toBeInTheDocument();
    const left = given.settings?.pickFolder;
    expect(await left?.('folders')).toBe('added');
    expect(pickFolder).toHaveBeenCalledExactlyOnceWith('acme', 'folders');

    await user.click(screen.getByRole('link', { name: 'Show south' }));
    expect(await screen.findByText(`Connection: ${SOUTH}`)).toBeInTheDocument();
    expect(await left?.('folders')).toBe('failed');
    expect(pickFolder).toHaveBeenCalledTimes(1);
  });

  it('opens an address outside the app through the host for a press, and not from a page that has left or while no press is under way', async () => {
    const openExternal = vi.fn(async () => undefined);
    const front = vi.spyOn(document, 'hasFocus').mockReturnValue(true);
    let acting = true;
    mount(navigated(), {
      link: { plugin: 'acme', page: 'settings', connection: NORTH, params: {} },
      ports: { openExternal },
      userActivation: () => acting,
    });
    expect(await screen.findByText(`Connection: ${NORTH}`)).toBeInTheDocument();
    const left = given.openExternal!;
    await expect(left('https://example.com/')).resolves.toEqual({ ok: true });
    acting = false;
    await expect(left('https://example.com/')).resolves.toEqual({ ok: false, reason: 'no-press' });
    acting = true;
    front.mockReturnValue(false);
    await expect(left('https://example.com/')).resolves.toEqual({
      ok: false,
      reason: 'not-in-front',
    });
    front.mockReturnValue(true);
    fireEvent.click(screen.getByRole('link', { name: 'Show south' }), { altKey: true });
    expect(await screen.findByText(`Connection: ${SOUTH}`)).toBeInTheDocument();
    await expect(left('https://example.com/')).resolves.toEqual({
      ok: false,
      reason: 'not-in-front',
    });
    expect(openExternal).toHaveBeenCalledExactlyOnceWith('https://example.com/');
    front.mockRestore();
  });
});

// A custom page opens things of its own plugin (LH1): another page of it, as a link would, and the window's Settings on its page. The host binds both to the plugin whose page calls.
describe('a custom page that opens another page of its plugin and its page of Settings', () => {
  it('goes to the page as a link does, with its parameters: in the tab on screen, with Back to the page it left, and in a new tab when asked', async () => {
    const { user } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Open all' }));

    expect(await screen.findByRole('heading', { name: 'Acme all' })).toBeInTheDocument();
    expect(screen.getByText('Topic: alpha')).toBeInTheDocument();
    expect(faces()).toEqual(['Acme all']);
    await user.click(screen.getByRole('button', { name: 'Back' }));
    await user.click(await screen.findByRole('button', { name: 'Open all in a new tab' }));

    await waitFor(() => {
      expect(faces()).toEqual(['Acme home', 'Acme all']);
    });
    expect(screen.getByText('Topic: none')).toBeInTheDocument();
  });

  it('ignores a page its plugin does not have, with one line in the console: nothing opens', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { user } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Open nowhere' }));

    expect(faces()).toEqual(['Acme home']);
    expect(
      warn.mock.calls.filter(([line]) => typeof line === 'string' && line.startsWith('[plugins]')),
    ).toEqual([
      ['[plugins] acme page landing: openPage was ignored: the plugin has no page "nowhere"'],
    ]);
    warn.mockRestore();
  });

  it("shows the window's Settings on the page of the plugin whose page asks, which the host names: the page names none", async () => {
    const openSettingsWindow = vi.fn(async (_target?: string) => undefined);
    const { user } = mount(entry(true), { link: link(undefined), openSettingsWindow });
    await user.click(await screen.findByRole('button', { name: 'Open settings' }));

    expect(openSettingsWindow).toHaveBeenCalledExactlyOnceWith(
      '/settings?section=plugins&plugin=acme',
    );
  });

  it('opens a page of a connection in the connection the calling page is read in', async () => {
    const { user } = mount(entry(true), {
      link: { plugin: 'acme', page: 'settings', connection: NORTH, params: {} },
    });
    await user.click(await screen.findByRole('button', { name: 'Open this page in a new tab' }));

    expect(await screen.findByText('Tab: metrics')).toBeInTheDocument();
    expect(faces()).toHaveLength(2);
  });
});

// A custom page shows a quick view of one thing (LH4c): `context.inspector.show(record)` draws the record on the kit's panel in the window's right region, beside the page. The host admits the record first, drops it with the page, the connection or the tab, and holds the page's own callbacks to the page.
describe('a custom page that shows a quick view', () => {
  const region = async (name: string) => screen.findByRole('complementary', { name });
  const told = () => document.querySelector('[data-notices-part="live"]')?.textContent;

  beforeEach(() => {
    calls.primary.length = 0;
    calls.closed.length = 0;
    clipboard.mockReset().mockResolvedValue(true);
  });

  it('draws the record beside the page in a region named by its title, with its rows and its primary command, and show(null) takes it away without calling onClose', async () => {
    const { user } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Inspect alpha' }));

    const view = await region('Widget alpha');
    expect(
      within(view).getByRole('heading', { level: 2, name: 'Widget alpha' }),
    ).toBeInTheDocument();
    expect(within(view).getByText('id-alpha')).toBeInTheDocument();
    expect(screen.getByRole('main')).not.toContainElement(view);
    expect(
      screen.getByRole('main').compareDocumentPosition(view) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    await user.click(within(view).getByRole('button', { name: 'Open widget' }));
    expect(calls.primary).toEqual(['alpha']);

    await user.click(screen.getByRole('button', { name: 'Inspect nothing' }));
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(calls).toEqual({ primary: ['alpha'], closed: [] });
  });

  it('replaces the record in place: the same region with the new title and rows, and the focus where it was', async () => {
    const { user } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Inspect alpha' }));
    const view = await region('Widget alpha');
    expect(view).toHaveFocus();

    const control = screen.getByRole('button', { name: 'Inspect beta' });
    await user.click(control);

    expect(await region('Widget beta')).toBe(view);
    expect(within(view).getByText('id-beta')).toBeInTheDocument();
    expect(control).toHaveFocus();
    expect(screen.queryByRole('complementary', { name: 'Widget alpha' })).toBeNull();
  });

  it('drops it, with no call of onClose, when the tab or the page changes, and keeps it when the parameters alone change', async () => {
    const { user } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Inspect alpha' }));
    await region('Widget alpha');

    await user.click(screen.getByRole('button', { name: 'Set the filter' }));
    expect(await screen.findByText('Filter: attention')).toBeInTheDocument();
    expect(screen.getByRole('complementary', { name: 'Widget alpha' })).toBeInTheDocument();

    // Another tab: the page is hidden, and when it is shown again it has none.
    await user.click(screen.getByRole('button', { name: 'New tab' }));
    await waitFor(() => {
      expect(faces()).toHaveLength(2);
    });
    expect(screen.queryByRole('complementary')).toBeNull();
    await user.click(screen.getAllByRole('tab')[0]);
    expect(await screen.findByText('Filter: attention')).toBeInTheDocument();
    expect(screen.queryByRole('complementary')).toBeNull();

    // Another page, and Back to the landing drawn anew.
    await user.click(screen.getByRole('button', { name: 'Inspect alpha' }));
    await region('Widget alpha');
    await user.click(screen.getByRole('button', { name: 'Open all' }));
    expect(await screen.findByRole('heading', { name: 'Acme all' })).toBeInTheDocument();
    expect(screen.queryByRole('complementary')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(await screen.findByRole('heading', { name: 'Acme home' })).toBeInTheDocument();
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(calls.closed).toEqual([]);
  });

  it('drops it, with no call of onClose, when the connection the page is read in changes', async () => {
    const { user } = mount(entry(true), {
      link: { plugin: 'acme', page: 'settings', connection: NORTH, params: {} },
    });
    await user.click(await screen.findByRole('button', { name: 'Inspect here' }));
    await region('Widget north');

    fireEvent.click(screen.getByRole('link', { name: 'Show south' }), { altKey: true });
    expect(await screen.findByText(`Connection: ${SOUTH}`)).toBeInTheDocument();

    expect(screen.queryByRole('complementary')).toBeNull();
    expect(calls.closed).toEqual([]);
  });

  it('calls onClose once when the person closes it with Close or with Escape inside it', async () => {
    const { user } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Inspect alpha' }));
    await user.click(within(await region('Widget alpha')).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(calls.closed).toEqual(['alpha']);

    await user.click(screen.getByRole('button', { name: 'Inspect beta' }));
    expect(await region('Widget beta')).toHaveFocus();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('complementary')).toBeNull();
    expect(calls.closed).toEqual(['alpha', 'beta']);
  });

  it("contains a primary command and an onClose that throw: the page is told in the console, the person's Close and Escape still end the view, and the shell stands", async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { user } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Inspect throwing' }));
    const view = await region('Widget throwing');
    await user.click(within(view).getByRole('button', { name: 'Open widget' }));
    await user.click(within(view).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('complementary')).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Inspect throwing' }));
    await region('Widget throwing');
    await user.keyboard('{Escape}');

    expect(screen.queryByRole('complementary')).toBeNull();
    expect(screen.getByRole('tab', { name: 'Acme home' })).toBeInTheDocument();
    expect(
      error.mock.calls.filter(([line]) => typeof line === 'string' && line.startsWith('[plugins]')),
    ).toEqual([
      ['[plugins] acme page landing: primary.onSelect threw', new Error('select boom')],
      ['[plugins] acme page landing: onClose threw', new Error('close boom')],
      ['[plugins] acme page landing: onClose threw', new Error('close boom')],
    ]);
    error.mockRestore();
  });

  it("draws nothing in a window too narrow for the region and calls onClose, as the person's close would", async () => {
    const wide = window.innerWidth;
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      writable: true,
      value: 1028,
    });
    try {
      const { user } = mount(entry(true), { link: link(undefined) });
      await user.click(await screen.findByRole('button', { name: 'Inspect alpha' }));

      await waitFor(() => {
        expect(calls.closed).toEqual(['alpha']);
      });
      expect(screen.queryByRole('complementary')).toBeNull();
    } finally {
      Object.defineProperty(window, 'innerWidth', {
        configurable: true,
        writable: true,
        value: wide,
      });
    }
  });

  it('tells the page, before it shows anything, whether the window is wide enough to draw the region', async () => {
    const wide = window.innerWidth;
    const { user } = mount(entry(true), { link: link(undefined) });
    const asking = async (value: number) => {
      Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value });
      await user.click(await screen.findByRole('button', { name: 'Ask for room' }));
      return screen.getByLabelText('Last answer').textContent;
    };

    try {
      expect([await asking(1029), await asking(1028)]).toEqual(['room: true', 'room: false']);
    } finally {
      Object.defineProperty(window, 'innerWidth', {
        configurable: true,
        writable: true,
        value: wide,
      });
    }
  });

  it('contains an onClose that throws in a window too narrow for the region: the effect that asks the page to close it does not take the shell down', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const wide = window.innerWidth;
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      writable: true,
      value: 1028,
    });
    try {
      const { user } = mount(entry(true), { link: link(undefined) });
      await user.click(await screen.findByRole('button', { name: 'Inspect throwing' }));

      await waitFor(() => {
        expect(
          error.mock.calls.filter(
            ([line]) => typeof line === 'string' && line.startsWith('[plugins]'),
          ),
        ).toEqual([['[plugins] acme page landing: onClose threw', new Error('close boom')]]);
      });
      expect(screen.getByRole('tab', { name: 'Acme home' })).toBeInTheDocument();
      expect(screen.queryByRole('complementary')).toBeNull();
    } finally {
      Object.defineProperty(window, 'innerWidth', {
        configurable: true,
        writable: true,
        value: wide,
      });
      error.mockRestore();
    }
  });

  it('refuses a record that is not admitted with one line in the console and draws nothing: the record on screen goes with it', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { user } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Inspect alpha' }));
    await region('Widget alpha');

    await user.click(screen.getByRole('button', { name: 'Inspect badly' }));

    expect(screen.queryByRole('complementary')).toBeNull();
    expect(
      warn.mock.calls.filter(([line]) => typeof line === 'string' && line.startsWith('[plugins]')),
    ).toEqual([['[plugins] acme page landing: inspector.show was refused: the title is empty']]);
    warn.mockRestore();
  });

  it("copies a row through the host's own clipboard function and says so, and says when it could not", async () => {
    const { user } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Inspect alpha' }));
    await user.click(within(await region('Widget alpha')).getByRole('button', { name: 'Copy ID' }));

    expect(clipboard).toHaveBeenCalledExactlyOnceWith('id-alpha');
    await waitFor(() => {
      expect(told()).toBe('Copied to the clipboard.');
    });

    clipboard.mockResolvedValueOnce(false);
    await user.click(screen.getByRole('button', { name: 'Copy ID' }));
    await waitFor(() => {
      expect(told()).toBe("Couldn't copy. The clipboard isn't available here.");
    });
  });

  // A page that keeps something open mirrors its own state in an effect (the contract says so): the host drops a quick view with the page, and the effect gives it back when the page is on screen again.
  it("is brought back by a page that mirrors its open state: dropped with the page by another tab, it is there when the page is shown again, and the person's close ends it for good", async () => {
    const { user } = mount(entry(true), { link: link('mirror') });
    await user.click(await screen.findByRole('button', { name: 'Open alpha' }));
    await region('Widget alpha');

    await user.click(screen.getByRole('button', { name: 'Another tab' }));
    await waitFor(() => {
      expect(faces()).toHaveLength(2);
    });
    expect(screen.queryByRole('complementary')).toBeNull();

    await user.click(screen.getAllByRole('tab')[0]);
    await user.click(within(await region('Widget alpha')).getByRole('button', { name: 'Close' }));
    expect(calls.closed).toEqual(['alpha']);

    await user.click(screen.getAllByRole('tab')[1]);
    await user.click(screen.getAllByRole('tab')[0]);
    expect(screen.queryByRole('complementary')).toBeNull();
  });

  it('holds a quick view for each tab: each page gets its own back when its tab is shown, and closing one leaves the other', async () => {
    const { user } = mount(entry(true), { link: link('mirror') });
    await user.click(await screen.findByRole('button', { name: 'Open alpha' }));
    await user.click(screen.getByRole('button', { name: 'Another tab' }));
    await waitFor(() => {
      expect(faces()).toHaveLength(2);
    });
    await user.click(await screen.findByRole('button', { name: 'Open beta' }));
    await region('Widget beta');

    await user.click(screen.getAllByRole('tab')[0]);
    await region('Widget alpha');
    expect(screen.queryByRole('complementary', { name: 'Widget beta' })).toBeNull();

    await user.click(screen.getAllByRole('tab')[1]);
    await user.click(within(await region('Widget beta')).getByRole('button', { name: 'Close' }));
    await user.click(screen.getAllByRole('tab')[0]);
    await region('Widget alpha');
    expect(calls.closed).toEqual(['beta']);
  });

  it('is dropped when its plugin is reloaded, and a callback the page of before left behind shows nothing in the page that is drawn again', async () => {
    let entries: readonly PluginEntry[] = [entry(true)];
    const listeners = new Set<() => void>();
    const plugins = {
      getSnapshot: () => entries,
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
    };
    const swap = (next: readonly PluginEntry[]) => {
      act(() => {
        entries = next;
        for (const listener of [...listeners]) {
          listener();
        }
      });
    };

    const { user } = mount(entry(true), {
      plugins,
      link: { plugin: 'acme', page: 'settings', connection: NORTH, params: {} },
    });
    await user.click(await screen.findByRole('button', { name: 'Inspect here' }));
    await region('Widget north');
    const left = { ...given };

    swap([{ id: 'acme', name: 'Acme plugin', phase: 'loading' }]);
    expect(screen.queryByRole('complementary')).toBeNull();
    swap([entry(true)]);
    expect(await screen.findByText(`Connection: ${NORTH}`)).toBeInTheDocument();
    act(() => {
      left.inspector?.show(quick('left'));
    });

    expect(screen.queryByRole('complementary')).toBeNull();
    expect(calls.closed).toEqual([]);
  });

  it('keeps the keyboard in the region when a replacement has no primary command: the control that was pressed goes with the old record, and the focus goes to the region', async () => {
    const { user } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Inspect then replace' }));
    await user.click(
      within(await region('Widget alpha')).getByRole('button', { name: 'Open widget' }),
    );

    expect(await region('Replacement')).toHaveFocus();
    expect(screen.queryByRole('button', { name: 'Open widget' })).toBeNull();
  });
});

// The sidebar's hook is told the route's parameters (KL7): the navigator of a landing carries the ones the page keeps in its route (here `sort`) to the entries it opens, so the entry of the place on screen is the one that is selected. A group that says `expanded` starts open.
describe("the sidebar hook of a plugin on its landing, told the route's parameters", () => {
  const heard: SidebarContextV1[] = [];

  function useCarrying(context: SidebarContextV1): readonly SidebarNodeV1[] | undefined {
    heard.push(context);
    const { connections, route } = context;
    const view = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
    const { sort } = route.params;
    return useMemo(
      () =>
        route.page === 'landing'
          ? [
              { id: 'landing', label: 'All', icon: 'layers' },
              {
                id: 'attention',
                label: 'Needs attention',
                icon: 'bell',
                page: 'landing',
                params: { filter: 'attention', ...(sort === undefined ? {} : { sort }) },
              },
              {
                id: 'connections',
                label: 'Connections',
                icon: 'server',
                expanded: true,
                children: view.connections.map((connection): SidebarNodeV1 => ({
                  id: `connection-${connection.key}`,
                  label: connection.name,
                  icon: 'server',
                  connection: connection.key,
                })),
              },
            ]
          : undefined,
      [route.page, sort, view],
    );
  }

  it('is given them as text, so that the entry that carries them is the one selected, and the group that says it starts open is open, with the hook told so', async () => {
    heard.length = 0;
    mount(entry(true, { ...acme().sidebar, useNodes: useCarrying }), {
      session: saved(['l', 'acme', 'landing', 'Acme home', { filter: 'attention', sort: 'state' }]),
    });
    const tree = within(await screen.findByRole('navigation', { name: 'Acme navigation' }));

    expect(await tree.findByRole('treeitem', { name: 'Needs attention' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    expect(tree.getByRole('treeitem', { name: 'All' })).toHaveAttribute('aria-selected', 'false');
    expect(heard.at(-1)?.route).toEqual({
      page: 'landing',
      connection: undefined,
      params: { filter: 'attention', sort: 'state' },
    });
    expect(await tree.findByRole('treeitem', { name: /^north/ })).toBeInTheDocument();
    expect(heard.at(-1)?.open).toEqual(['connections']);
  });
});

// What the sidebar is called on a page that is read in no connection (KL7): the plugin may say, and a member it leaves out is the sidebar's own.
describe('the words of a sidebar on a page read in no connection', () => {
  const scoped = (pluginScope: NonNullable<ContributionV1['sidebar']['pluginScope']>) =>
    entry(true, { ...acme().sidebar, pluginScope, useNodes: useNavigator });

  it("are the plugin's own on the landing, for the heading and the landmark, and the sidebar's own on a page of a connection", async () => {
    const { user } = mount(scoped({ title: 'Connections', label: 'Acme connections' }), {
      link: link(undefined),
    });
    const landing = within(await screen.findByRole('navigation', { name: 'Acme connections' }));
    expect(landing.getByRole('heading', { level: 2, name: 'Connections' })).toBeInTheDocument();

    await user.click(await landing.findByRole('treeitem', { name: 'Connections' }));
    await user.click(landing.getByRole('treeitem', { name: /^north/ }));

    const own = within(await screen.findByRole('navigation', { name: 'Acme navigation' }));
    expect(own.getByRole('heading', { level: 2, name: 'Acme' })).toBeInTheDocument();
  });

  it("fall back to the sidebar's own for a member the plugin leaves out", async () => {
    mount(scoped({ title: 'Connections' }), { link: link(undefined) });

    const landing = within(await screen.findByRole('navigation', { name: 'Acme navigation' }));
    expect(landing.getByRole('heading', { level: 2, name: 'Connections' })).toBeInTheDocument();
  });
});

// What a page opens in a loop (LH1): the new tabs of one page are bounded, and told once.
describe('a custom page that opens new tabs in a loop', () => {
  it('opens at most eight from one page in a second, and says so once in the console', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { user } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Open ten new tabs' }));

    await waitFor(() => {
      expect(faces()).toHaveLength(9);
    });
    expect(
      warn.mock.calls.filter(([line]) => typeof line === 'string' && line.startsWith('[plugins]')),
    ).toEqual([['[plugins] acme page landing: openPage was ignored: at most 8 new tabs a second']]);
    warn.mockRestore();
  });
});

describe('a custom page that opens pages of another area in a loop', () => {
  it('is held to eight opens in a second, as with `newTab`, and says so once', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    mount(entry(true), {
      link: { plugin: 'acme', page: 'settings', connection: NORTH, params: {} },
    });
    expect(await screen.findByText(`Connection: ${NORTH}`)).toBeInTheDocument();
    const { openPage } = given;
    act(() => {
      for (let n = 0; n < 10; n += 1) {
        openPage?.({ page: 'all', params: { n: String(n) } });
      }
    });
    // The first one opens a tab, and the ones after it are pages of that tab.
    expect(faces()).toEqual(['Acme settings', 'Acme all']);
    expect(
      warn.mock.calls.filter(([line]) => typeof line === 'string' && line.startsWith('[plugins]')),
    ).toEqual([
      ['[plugins] acme page settings: openPage was ignored: at most 8 new tabs a second'],
    ]);
    warn.mockRestore();
  });

  it('counts no page of its own connection: each goes where the one before it was', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    mount(entry(true), {
      link: { plugin: 'acme', page: 'settings', connection: NORTH, params: {} },
    });
    expect(await screen.findByText(`Connection: ${NORTH}`)).toBeInTheDocument();
    const { openPage } = given;
    act(() => {
      for (let n = 0; n < 10; n += 1) {
        openPage?.({ page: 'settings', params: { tab: String(n) } });
      }
    });
    expect(faces()).toHaveLength(1);
    expect(await screen.findByText('Tab: 9')).toBeInTheDocument();
    expect(warn).not.toHaveBeenCalled();
    warn.mockRestore();
  });
});

// Where the app has no window to open (a browser), a connection opened in a window is refused BEFORE it is started (LH1): the landing's open says the sentence, and Home's Shift click is the same call (`actions.go`).
describe('a connection opened in a window where the app has none', () => {
  it("is refused by the landing's open before the connection is started: the page says the sentence, nothing starts and no tab opens", async () => {
    const { user, host } = mount(entry(true), { link: link(undefined) });
    await user.click(await screen.findByRole('button', { name: 'Open north in a window' }));

    await waitFor(() => {
      expect(screen.getByLabelText('Last answer')).toHaveTextContent(
        'A new window opens in the desktop app.',
      );
    });
    const { promise, resolve } = Promise.withResolvers<void>();
    setTimeout(resolve, 20);
    await act(async () => promise);
    expect(host.api.start).not.toHaveBeenCalled();
    expect(faces()).toEqual(['Acme home']);
  });

  it("is refused by Home's Shift click before the connection is started: nothing starts and no tab opens", async () => {
    const { host } = mount(entry(true), { session: saved(['h', 'host', 'home', 'Home']) });
    fireEvent.click(
      within(await screen.findByRole('region', { name: 'Connections' })).getByRole('button', {
        name: /^north/,
      }),
      { shiftKey: true },
    );

    const { promise, resolve } = Promise.withResolvers<void>();
    setTimeout(resolve, 20);
    await act(async () => promise);
    expect(host.api.start).not.toHaveBeenCalled();
    expect(faces()).toEqual(['Home']);
  });
});
