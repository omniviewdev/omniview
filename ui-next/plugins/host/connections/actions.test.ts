import { describe, expect, it, vi, type Mock } from 'vitest';
import type { Route, TabsStore } from '../../../shell';
import type { PluginEntry } from '../../loader/pluginStore';
import { createConnectionActions, type ConnectionActions } from './actions';
import type { ConnectionsStore } from './store';
import type { ConnectOutcome } from './types';

// What choosing a connection does (HM1): the connection is started first and only a connected one is routed to; the tab keeps its page when it is a list, goes to the list when it is an object's page, and a failure leaves the tab where it was.

const route = (contribution: string, connection?: string): Route => ({ plugin: 'acme', contribution, params: connection === undefined ? {} : { connection } });

const entry = {
  id: 'acme',
  phase: 'ready',
  contribution: {
    home: 'items',
    pages: {
      items: { kind: 'list', definition: { title: 'Items' } },
      jobs: { kind: 'list', definition: { title: 'Jobs' } },
      overview: { kind: 'overview', definition: { title: 'Overview' } },
      landing: { kind: 'custom', scope: 'plugin', title: 'Landing' },
      settings: { kind: 'custom', scope: 'connection', title: 'Settings' },
      item: { kind: 'detail', definition: { list: { page: 'items', label: 'Items' } } },
      sheet: { kind: 'custom', scope: 'connection', title: 'Item', definition: { list: { page: 'items', label: 'Items' } } },
      orphan: { kind: 'detail', definition: {} },
    },
  },
} as unknown as PluginEntry;

type World = {
  readonly actions: ConnectionActions;
  readonly connect: Mock;
  readonly navigate: Mock;
  readonly open: Mock;
  readonly move: (to: Route | undefined) => void;
};

function world(first: Route | undefined, outcome: Promise<ConnectOutcome> | ConnectOutcome | (() => Promise<ConnectOutcome>) = { status: 'connected' }, windowed = false): World {
  let current = first;
  const connect = vi.fn(async () => (typeof outcome === 'function' ? outcome() : outcome));
  const navigate = vi.fn(() => ({ status: 'done', id: 't1' }));
  const open = vi.fn(() => ({ status: 'done', id: 't2', focused: true }));
  const tabs = {
    getSnapshot: () => ({ active: current === undefined ? null : 't1', tabs: current === undefined ? {} : { t1: { location: { route: current, key: `k:${current.contribution}` } } } }),
    navigate,
    open,
    // Where the app has windows its tab store says so; a browser's has none (`withWindows`).
    windows: windowed ? {} : undefined,
  } as unknown as TabsStore;
  const plugins = { getSnapshot: () => [entry], subscribe: () => () => undefined };
  const actions = createConnectionActions({ tabs, plugins, connections: { connect } as unknown as ConnectionsStore });
  return {
    actions,
    connect,
    navigate,
    open,
    move: (to) => {
      current = to;
    },
  };
}

describe('a press on a connection on the plugin\'s own page or in its sidebar', () => {
  it('follows the link: says where it was pressed, so that the model knows whether the person is still there, and says nothing of it for any other press', async () => {
    const w = world(route('landing'));
    for (const source of ['landing', 'sidebar']) {
      await w.actions.go('acme', 'south', { how: 'smart', source });
      expect(w.open).toHaveBeenLastCalledWith({ route: route('items', 'south') }, { how: 'smart', source, follow: { tab: 't1', key: 'k:landing' } });
    }

    await w.actions.go('acme', 'south', { how: 'smart', source: 'home' });
    expect(w.open).toHaveBeenLastCalledWith({ route: route('items', 'south') }, { how: 'smart', source: 'home' });
  });

  it('counts a press as left behind when another connection was pressed while its own was starting, and not when the same one was pressed again', async () => {
    const starts: Array<(outcome: ConnectOutcome) => void> = [];
    const w = world(route('landing'), async () => new Promise<ConnectOutcome>((resolve) => {
      starts.push(resolve);
    }));
    const presses = ['north', 'north', 'south'].map(async (key) => w.actions.go('acme', key, { how: 'smart', source: 'landing' }));
    for (const connected of starts) {
      connected({ status: 'connected' });
    }

    await Promise.all(presses);
    const followed = w.open.mock.calls.map(([to, options]) => [(to as { route: Route }).route.params.connection, (options as { follow: { tab: string } }).follow.tab]);
    expect(followed).toEqual([['north', ''], ['north', ''], ['south', 't1']]);
  });
});

describe('switching the tab on screen to another connection', () => {
  it('says that a start a person cancelled was cancelled, which is no error to show', async () => {
    const w = world(route('jobs', 'north'), async () => ({ status: 'failed', state: 'failed', reason: 'Connecting was cancelled.', cancelled: true }));

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: false, reason: 'Connecting was cancelled.', cancelled: true });
    expect(w.navigate).not.toHaveBeenCalled();
  });

  it('starts the connection first and then replaces the tab\'s history entry with the same list page in the new connection, unless another tab already shows it (reuse)', async () => {
    const w = world(route('jobs', 'north'));

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: true });

    expect(w.connect).toHaveBeenCalledWith('acme', 'south');
    expect(w.navigate).toHaveBeenCalledWith('t1', { route: route('jobs', 'south') }, { history: 'replace', source: 'connection', reuse: true });
    expect(w.connect.mock.invocationCallOrder[0]).toBeLessThan(w.navigate.mock.invocationCallOrder[0] ?? 0);
  });

  it('leaves the page of one object that the plugin draws itself for the list, as it leaves a detail page: the object is the old connection\'s', async () => {
    const w = world({ ...route('sheet', 'north'), params: { connection: 'north', name: 'a' } });

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: true });

    expect(w.navigate).toHaveBeenCalledWith('t1', { route: route('items', 'south') }, { history: 'replace', source: 'connection', reuse: true });
  });

  it('keeps an overview page when the connection changes: it is the page of a scope, not of an object, so the new connection has its own and the tab does not go to a list', async () => {
    const w = world(route('overview', 'north'));

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: true });

    expect(w.navigate).toHaveBeenCalledWith('t1', { route: route('overview', 'south') }, { history: 'replace', source: 'connection', reuse: true });
  });

  it('goes from a page that is read in no connection to the plugin\'s first page in the connection: the page has no connection to change, and a page of a connection that is a custom page is kept like a list', async () => {
    const landing = world(route('landing'));
    await expect(landing.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: true });
    expect(landing.navigate).toHaveBeenCalledWith('t1', { route: route('items', 'south') }, { history: 'replace', source: 'connection', reuse: true });

    const settings = world(route('settings', 'north'));
    await settings.actions.switchTab('t1', 'south');
    expect(settings.navigate).toHaveBeenCalledWith('t1', { route: route('settings', 'south') }, expect.anything());
  });

  it('takes an object\'s page to the list it belongs to, since the object is the old connection\'s, and to the plugin\'s first page when it has none', async () => {
    const object = world({ plugin: 'acme', contribution: 'item', params: { connection: 'north', name: 'orders-api' } });
    await object.actions.switchTab('t1', 'south');
    expect(object.navigate).toHaveBeenCalledWith('t1', { route: route('items', 'south') }, expect.anything());

    const orphan = world(route('orphan', 'north'));
    await orphan.actions.switchTab('t1', 'south');
    expect(orphan.navigate).toHaveBeenCalledWith('t1', { route: route('items', 'south') }, expect.anything());
  });

  it('goes to the plugin\'s first page when the tab is on a page the plugin no longer has', async () => {
    const w = world(route('gone', 'north'));

    await w.actions.switchTab('t1', 'south');

    expect(w.navigate).toHaveBeenCalledWith('t1', { route: route('items', 'south') }, expect.anything());
  });

  it('leaves the tab where it is, and says why, when the connection did not start', async () => {
    const w = world(route('items', 'north'), { status: 'failed', state: 'unauthorized', reason: 'The connection needs you to sign in.' });

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: false, reason: 'The connection needs you to sign in.' });

    expect(w.navigate).not.toHaveBeenCalled();
  });

  it('changes nothing when the tab is already in that connection', async () => {
    const w = world(route('items', 'south'));

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: true });

    expect(w.navigate).not.toHaveBeenCalled();
  });

  it('applies the later choice only: the earlier one answers and changes nothing', async () => {
    const slow = Promise.withResolvers<ConnectOutcome>();
    const w = world(route('items', 'north'), slow.promise);

    const first = w.actions.switchTab('t1', 'south');
    const second = w.actions.switchTab('t1', 'east');
    slow.resolve({ status: 'connected' });
    await Promise.all([first, second]);

    expect(w.navigate).toHaveBeenCalledTimes(1);
    expect(w.navigate).toHaveBeenCalledWith('t1', { route: route('items', 'east') }, expect.anything());
  });

  it('answers a superseded choice that fails with ok: the failure belongs to the choice that stands, which here connected', async () => {
    const w = world(route('items', 'north'));
    const south = Promise.withResolvers<ConnectOutcome>();
    const east = Promise.withResolvers<ConnectOutcome>();
    w.connect.mockImplementationOnce(async () => south.promise).mockImplementationOnce(async () => east.promise);

    const first = w.actions.switchTab('t1', 'south');
    const second = w.actions.switchTab('t1', 'east');
    east.resolve({ status: 'connected' });
    south.resolve({ status: 'failed', reason: 'The server did not answer.' } as ConnectOutcome);

    expect(await first).toEqual({ ok: true });
    expect(await second).toEqual({ ok: true });
    expect(w.navigate).toHaveBeenCalledTimes(1);
    expect(w.navigate).toHaveBeenCalledWith('t1', { route: route('items', 'east') }, expect.anything());
  });

  it('leaves a tab alone that went to another plugin while the connection started', async () => {
    const slow = Promise.withResolvers<ConnectOutcome>();
    const w = world(route('items', 'north'), slow.promise);

    const pending = w.actions.switchTab('t1', 'south');
    w.move({ plugin: 'other', contribution: 'x', params: {} });
    slow.resolve({ status: 'connected' });

    await expect(pending).resolves.toEqual({ ok: true });
    expect(w.navigate).not.toHaveBeenCalled();
  });

  it('refuses a tab that is closed', async () => {
    const w = world(undefined);

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: false, reason: 'This tab is closed.' });
  });
});

describe('going to a connection from anywhere', () => {
  it('starts it and opens the plugin\'s first page in it with the options it was given', async () => {
    const w = world(undefined);

    await expect(w.actions.go('acme', 'south', { how: 'background', source: 'home' })).resolves.toEqual({ ok: true });

    expect(w.open).toHaveBeenCalledWith({ route: route('items', 'south') }, { how: 'background', source: 'home' });
  });

  it('opens nothing, and says why, when the connection did not start', async () => {
    const w = world(undefined, { status: 'failed', state: 'unreachable', reason: 'The server did not answer.' });

    await expect(w.actions.go('acme', 'south', { how: 'smart' })).resolves.toEqual({ ok: false, reason: 'The server did not answer.' });

    expect(w.open).not.toHaveBeenCalled();
  });

  it('opens the page of a connection that now points elsewhere without it, where a person is told', async () => {
    const w = world(undefined, { status: 'failed', state: 'failed', reason: 'This connection now points at another cluster.', moved: true });

    await expect(w.actions.go('acme', 'south', { how: 'smart' })).resolves.toEqual({ ok: true });

    expect(w.open).toHaveBeenCalledWith({ route: route('items', 'south') }, { how: 'smart' });
  });

  it('from the palette switches the tab on screen when it is the plugin\'s, and opens a tab when it is another plugin\'s', async () => {
    const mine = world(route('jobs', 'north'));
    await mine.actions.goOrSwitch('acme', 'south');
    expect(mine.navigate).toHaveBeenCalledTimes(1);
    expect(mine.open).not.toHaveBeenCalled();

    const other = world({ plugin: 'other', contribution: 'x', params: {} });
    await other.actions.goOrSwitch('acme', 'south');
    expect(other.open).toHaveBeenCalledWith({ route: route('items', 'south') }, { how: 'smart', source: 'palette' });
    expect(other.navigate).not.toHaveBeenCalled();
  });
});

describe('going to a connection in a window of its own', () => {
  it('is refused before the connection is started where the app has no window to open, in the sentence a person reads: nothing starts and nothing opens', async () => {
    const w = world(undefined);

    await expect(w.actions.go('acme', 'north', { how: 'window', source: 'landing' })).resolves.toEqual({ ok: false, reason: 'A new window opens in the desktop app.' });
    expect(w.connect).not.toHaveBeenCalled();
    expect(w.open).not.toHaveBeenCalled();
  });

  it('starts the connection and asks the open model for the window where the app has windows', async () => {
    const w = world(undefined, undefined, true);

    await expect(w.actions.go('acme', 'north', { how: 'window', source: 'home' })).resolves.toEqual({ ok: true });
    expect(w.connect).toHaveBeenCalledExactlyOnceWith('acme', 'north');
    expect(w.open).toHaveBeenCalledExactlyOnceWith({ route: { plugin: 'acme', contribution: 'items', params: { connection: 'north' } } }, { how: 'window', source: 'home' });
  });
});

describe('a connection that now points elsewhere, chosen over a draft', () => {
  it('is gone to once the person said to discard it, where its page tells them', async () => {
    const open = vi.fn().mockReturnValueOnce({ status: 'confirm' }).mockReturnValue({ status: 'done', id: 't2', focused: true });
    const actions = createConnectionActions({
      tabs: { getSnapshot: () => ({ active: null, tabs: {} }), open } as unknown as TabsStore,
      plugins: { getSnapshot: () => [entry], subscribe: () => () => undefined },
      connections: {
        connect: vi.fn(async () => ({ status: 'failed', state: 'failed', reason: 'moved', moved: true })),
        getSnapshot: () => ({ loaded: true, failed: false, connections: [{ plugin: 'acme', key: 'south', state: 'disconnected', moved: 'move-1' }] }),
      } as unknown as ConnectionsStore,
      askDiscard: (_result, confirm) => {
        confirm();
      },
    });

    await expect(actions.go('acme', 'south', { how: 'smart', source: 'palette' })).resolves.toEqual({ ok: true });
    expect(open).toHaveBeenLastCalledWith(expect.anything(), expect.objectContaining({ confirmed: true }));
  });
});

describe('a plugin that is put elsewhere on the rail while the window asks whether to discard a draft', () => {
  // The store gives a plugin another entry object when the host's rail puts it elsewhere, and the load is the same: the open that was confirmed goes through. A plugin that was loaded again in the meantime is another load, and it does not.
  function asking(replacement: PluginEntry) {
    let entries: readonly PluginEntry[] = [entry];
    const open = vi.fn().mockReturnValueOnce({ status: 'confirm' }).mockReturnValue({ status: 'done', id: 't2', focused: true });
    const tabs = { getSnapshot: () => ({ active: null, tabs: {} }), open } as unknown as TabsStore;
    const connections = {
      connect: vi.fn(async () => ({ status: 'connected' })),
      getSnapshot: () => ({ loaded: true, failed: false, connections: [{ plugin: 'acme', key: 'north', state: 'connected' }] }),
    } as unknown as ConnectionsStore;
    const actions = createConnectionActions({
      tabs,
      plugins: { getSnapshot: () => entries, subscribe: () => () => undefined },
      connections,
      askDiscard: (_result, confirm) => {
        entries = [replacement];
        confirm();
      },
    });
    return { go: async () => actions.go('acme', 'north', { how: 'smart', source: 'palette' }), open };
  }

  it('opens the page: it is the same load', async () => {
    const w = asking({ ...entry, place: 0 });
    await expect(w.go()).resolves.toEqual({ ok: true });
    expect(w.open).toHaveBeenCalledTimes(2);
    expect(w.open).toHaveBeenLastCalledWith(expect.anything(), expect.objectContaining({ confirmed: true }));
  });

  it('does not open it for a plugin that was loaded again: the answer is that the plugin is not available', async () => {
    const w = asking({ ...entry, contribution: { ...(entry as Extract<PluginEntry, { readonly phase: 'ready' }>).contribution } } as PluginEntry);
    await expect(w.go()).resolves.toEqual({ ok: false, reason: 'This plugin is not available.' });
    expect(w.open).toHaveBeenCalledTimes(1);
  });
});
