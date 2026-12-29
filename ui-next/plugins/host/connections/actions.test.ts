import { describe, expect, it, vi, type Mock } from 'vitest';
import type { Route, TabsStore } from '../../../shell';
import type { ExtensionViewRoute } from '../../../shell/core/tabs';
import { restate } from '../../../shell/core/tabs/restate';
import { boot, cloudPage, doneId, stackPage, type Harness } from '../../../shell/core/tabs/testing';
import type { ExtensionBinding } from '../extensions/extensionAuthority';
import type { PluginEntry } from '../../loader/pluginStore';
import { createConnectionActions } from './actions';
import { type ConnectionActions } from '../../../shell/connections/contracts';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import type { ConnectOutcome } from '../../../shell/connections/types';

// What choosing a connection does (HM1): the connection is started first and only a connected one is routed to; the tab keeps its page when it is a list, goes to the list when it is an object's page, and a failure leaves the tab where it was.

const route = (contribution: string, connection?: string): Route => ({
  plugin: 'acme',
  contribution,
  params: connection === undefined ? {} : { connection },
});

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
      sheet: {
        kind: 'custom',
        scope: 'connection',
        title: 'Item',
        definition: { list: { page: 'items', label: 'Items' } },
      },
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

function world(
  first: Route | undefined,
  outcome: Promise<ConnectOutcome> | ConnectOutcome | (() => Promise<ConnectOutcome>) = {
    status: 'connected',
  },
  windowed = false,
): World {
  let current = first;
  let moves = 0;
  const connect = vi.fn(async () => (typeof outcome === 'function' ? outcome() : outcome));
  const navigate = vi.fn(() => ({ status: 'done', id: 't1' }));
  const open = vi.fn(() => ({ status: 'done', id: 't2', focused: true }));
  const tabs = {
    getSnapshot: () => ({
      active: current === undefined ? null : 't1',
      tabs:
        current === undefined
          ? {}
          : { t1: { face: { title: 'Items' }, moves, location: { route: current } } },
    }),
    subscribe: () => () => undefined,
    navigate,
    open,
    // Where the app has windows its tab store says so; a browser's has none (`withWindows`).
    windows: windowed ? {} : undefined,
  } as unknown as TabsStore;
  const plugins = { getSnapshot: () => [entry], subscribe: () => () => undefined };
  const actions = createConnectionActions({
    tabs,
    plugins,
    connections: {
      connect,
      getSnapshot: () => ({ connections: [] }),
    } as unknown as ConnectionsStore,
  });
  return {
    actions,
    connect,
    navigate,
    open,
    move: (to) => {
      current = to;
      moves += 1;
    },
  };
}

describe("a press on a connection on the plugin's own page or in its sidebar", () => {
  it('says where it was pressed, so that the model knows whether the person is still there, wherever the press was', async () => {
    const w = world(route('landing'));
    for (const source of ['landing', 'sidebar', 'home', 'palette', 'problems']) {
      await w.actions.go('acme', 'south', { how: 'smart', source });
      expect(w.open).toHaveBeenLastCalledWith(
        { route: route('items', 'south') },
        { how: 'smart', source, follow: { tab: 't1', moves: 0 } },
      );
    }

    w.move(undefined);
    await w.actions.go('acme', 'south', { how: 'smart', source: 'home' });
    expect(w.open).toHaveBeenLastCalledWith(
      { route: route('items', 'south') },
      { how: 'smart', source: 'home', follow: { tab: '', moves: 0 } },
    );
  });

  it('is not left behind for a tab that was opened in the background meanwhile: that press asked for nothing on screen', async () => {
    const north = Promise.withResolvers<ConnectOutcome>();
    const w = world(route('landing'));
    w.connect.mockImplementationOnce(async () => north.promise);
    const first = w.actions.go('acme', 'north', { how: 'smart', source: 'home' });
    await w.actions.go('acme', 'south', { how: 'background', source: 'home' });
    north.resolve({ status: 'connected' });
    await first;
    expect(w.open).toHaveBeenLastCalledWith(
      { route: route('items', 'north') },
      { how: 'smart', source: 'home', follow: { tab: 't1', moves: 0 } },
    );
  });

  it('counts a press as left behind when another connection was pressed while its own was starting, and not when the same one was pressed again', async () => {
    const starts: Array<(outcome: ConnectOutcome) => void> = [];
    const w = world(
      route('landing'),
      async () =>
        new Promise<ConnectOutcome>((resolve) => {
          starts.push(resolve);
        }),
    );
    const presses = ['north', 'north', 'south'].map(async (key) =>
      w.actions.go('acme', key, { how: 'smart', source: 'landing' }),
    );
    for (const connected of starts) {
      connected({ status: 'connected' });
    }

    await Promise.all(presses);
    const followed = w.open.mock.calls.map(([to, options]) => [
      (to as { route: Route }).route.params.connection,
      (options as { follow: { tab: string } }).follow.tab,
    ]);
    expect(followed).toEqual([
      ['north', ''],
      ['north', ''],
      ['south', 't1'],
    ]);
  });
});

describe('switching the tab on screen to another connection', () => {
  it('says that a start a person cancelled was cancelled, which is no error to show', async () => {
    const w = world(route('jobs', 'north'), async () => ({
      status: 'failed',
      state: 'failed',
      reason: 'Connecting was cancelled.',
      cancelled: true,
    }));

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({
      ok: false,
      reason: 'Connecting was cancelled.',
      cancelled: true,
    });
    expect(w.navigate).not.toHaveBeenCalled();
  });

  it('starts the connection first and then asks for the same list page in the new connection, or the tab that already shows it (reuse)', async () => {
    const w = world(route('jobs', 'north'));

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: true });

    expect(w.connect).toHaveBeenCalledWith('acme', 'south');
    expect(w.navigate).toHaveBeenCalledWith(
      't1',
      { route: route('jobs', 'south') },
      { history: 'replace', source: 'connection', reuse: true },
    );
    expect(w.connect.mock.invocationCallOrder[0]).toBeLessThan(
      w.navigate.mock.invocationCallOrder[0] ?? 0,
    );
  });

  it("leaves the page of one object that the plugin draws itself for the list, as it leaves a detail page: the object is the old connection's", async () => {
    const w = world({ ...route('sheet', 'north'), params: { connection: 'north', name: 'a' } });

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: true });

    expect(w.navigate).toHaveBeenCalledWith(
      't1',
      { route: route('items', 'south') },
      { history: 'replace', source: 'connection', reuse: true },
    );
  });

  it('keeps an overview page when the connection changes: it is the page of a scope, not of an object, so the new connection has its own and the tab does not go to a list', async () => {
    const w = world(route('overview', 'north'));

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: true });

    expect(w.navigate).toHaveBeenCalledWith(
      't1',
      { route: route('overview', 'south') },
      { history: 'replace', source: 'connection', reuse: true },
    );
  });

  it("goes from a page that is read in no connection to the plugin's first page in the connection: the page has no connection to change, and a page of a connection that is a custom page is kept like a list", async () => {
    const landing = world(route('landing'));
    await expect(landing.actions.switchTab('t1', 'south')).resolves.toEqual({ ok: true });
    expect(landing.navigate).toHaveBeenCalledWith(
      't1',
      { route: route('items', 'south') },
      { history: 'replace', source: 'connection', reuse: true },
    );

    const settings = world(route('settings', 'north'));
    await settings.actions.switchTab('t1', 'south');
    expect(settings.navigate).toHaveBeenCalledWith(
      't1',
      { route: route('settings', 'south') },
      expect.anything(),
    );
  });

  it("takes an object's page to the list it belongs to, since the object is the old connection's, and to the plugin's first page when it has none", async () => {
    const object = world({
      plugin: 'acme',
      contribution: 'item',
      params: { connection: 'north', name: 'orders-api' },
    });
    await object.actions.switchTab('t1', 'south');
    expect(object.navigate).toHaveBeenCalledWith(
      't1',
      { route: route('items', 'south') },
      expect.anything(),
    );

    const orphan = world(route('orphan', 'north'));
    await orphan.actions.switchTab('t1', 'south');
    expect(orphan.navigate).toHaveBeenCalledWith(
      't1',
      { route: route('items', 'south') },
      expect.anything(),
    );
  });

  it("goes to the plugin's first page when the tab is on a page the plugin no longer has", async () => {
    const w = world(route('gone', 'north'));

    await w.actions.switchTab('t1', 'south');

    expect(w.navigate).toHaveBeenCalledWith(
      't1',
      { route: route('items', 'south') },
      expect.anything(),
    );
  });

  it('leaves the tab where it is, and says why, when the connection did not start', async () => {
    const w = world(route('items', 'north'), {
      status: 'failed',
      state: 'unauthorized',
      reason: 'The connection needs you to sign in.',
    });

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({
      ok: false,
      reason: 'The connection needs you to sign in.',
    });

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
    expect(w.navigate).toHaveBeenCalledWith(
      't1',
      { route: route('items', 'east') },
      expect.anything(),
    );
  });

  it('answers a superseded choice that fails with ok: the failure belongs to the choice that stands, which here connected', async () => {
    const w = world(route('items', 'north'));
    const south = Promise.withResolvers<ConnectOutcome>();
    const east = Promise.withResolvers<ConnectOutcome>();
    w.connect
      .mockImplementationOnce(async () => south.promise)
      .mockImplementationOnce(async () => east.promise);

    const first = w.actions.switchTab('t1', 'south');
    const second = w.actions.switchTab('t1', 'east');
    east.resolve({ status: 'connected' });
    south.resolve({ status: 'failed', reason: 'The server did not answer.' } as ConnectOutcome);

    expect(await first).toEqual({ ok: true });
    expect(await second).toEqual({ ok: true });
    expect(w.navigate).toHaveBeenCalledTimes(1);
    expect(w.navigate).toHaveBeenCalledWith(
      't1',
      { route: route('items', 'east') },
      expect.anything(),
    );
  });

  it('leaves a tab alone that went to another plugin while the connection started', async () => {
    const slow = Promise.withResolvers<ConnectOutcome>();
    const w = world(route('items', 'north'), slow.promise);

    const pending = w.actions.switchTab('t1', 'south');
    w.move({ plugin: 'other', contribution: 'x', params: {} });
    slow.resolve({ status: 'connected' });

    await expect(pending).resolves.toMatchObject({ ok: false, told: true });
    expect(w.navigate).not.toHaveBeenCalled();
  });

  it('refuses a tab that is closed', async () => {
    const w = world(undefined);

    await expect(w.actions.switchTab('t1', 'south')).resolves.toEqual({
      ok: false,
      reason: 'This tab is closed.',
    });
  });
});

// G5: the start of a connection takes its time, and the person does not wait for it. Over the real tab model, with a start that the test ends: a change belongs to the page it was asked on, and one that ends late leaves the tab and says so.
describe('a change of connection that is still starting', () => {
  const bound = Object.create(null) as ExtensionBinding;
  const view: ExtensionViewRoute = {
    kind: 'extension-view',
    plugin: 'stack',
    point: 'tools',
    offer: 'peer/manager',
    connection: 'north',
  };
  function late() {
    const h = boot({ home: false });
    const north = h.open(stackPage('services', { connection: 'north' }));
    const starts = new Map<string, PromiseWithResolvers<ConnectOutcome>>();
    const notify = vi.fn();
    const say = vi.fn();
    const stack = {
      id: 'stack',
      phase: 'ready',
      contribution: {
        home: 'services',
        pages: { services: { kind: 'list', definition: { title: 'Services' } } },
      },
    } as unknown as PluginEntry;
    const row = (key: string, name: string) => ({ plugin: 'stack', key, name, state: 'connected' });
    const connections = {
      connect: async (_plugin: string, key: string) => {
        const start = Promise.withResolvers<ConnectOutcome>();
        starts.set(key, start);
        return key === 'north' ? { status: 'connected' } : start.promise;
      },
      getSnapshot: () => ({
        loaded: true,
        failed: false,
        connections: [row('north', 'North yard'), row('south', 'South yard')],
      }),
    } as unknown as ConnectionsStore;
    const viewBinding = vi.fn<() => ExtensionBinding | undefined>(() => bound);
    const actions = createConnectionActions({
      tabs: h.store,
      plugins: { getSnapshot: () => [stack], subscribe: () => () => undefined },
      connections,
      viewBinding,
      notify,
      say,
    });
    const end = (outcome: ConnectOutcome = { status: 'connected' }) =>
      starts.get('south')?.resolve(outcome);
    const at = (id = north) => h.state().tabs[id]?.location.route;
    return { h, north, notify, say, actions, end, at, viewBinding };
  }

  const said = (detail: string) => ({
    severity: 'info',
    title: 'services did not open in South yard',
    detail,
    initiator: 'user',
  });
  const LEFT = 'You went to another page first.';
  const title = (h: Harness, id: string) => h.state().tabs[id]?.face.title ?? '';

  it.each<[string, (w: ReturnType<typeof late>) => void]>([
    ['went to another tab', ({ h }) => h.open(cloudPage('buckets'))],
    [
      'went to another tab and came back',
      ({ h, north }) => {
        h.open(cloudPage('buckets'));
        h.store.activate(north);
      },
    ],
    [
      'went to another page in the tab',
      ({ h, north }) =>
        h.store.navigate(north, stackPage('service', { name: 'api', connection: 'north' })),
    ],
    [
      'went to another page in the tab and back',
      ({ h, north }) => {
        h.store.navigate(north, stackPage('service', { name: 'api', connection: 'north' }));
        h.store.back(north);
      },
    ],
  ])(
    'leaves the tab and the screen as they are when the person %s, and says so',
    async (_what, go) => {
      const w = late();
      const name = title(w.h, w.north);
      const pending = w.actions.switchTab(w.north, 'south');
      go(w);
      const before = w.h.state();
      expect(w.actions.pending.of(w.north)).toBeUndefined();
      w.end();

      await expect(pending).resolves.toEqual({ ok: false, reason: LEFT, told: true });
      expect(w.h.state()).toBe(before);
      expect(w.notify).toHaveBeenCalledExactlyOnceWith({
        ...said(LEFT),
        title: `${name} did not open in South yard`,
      });
    },
  );

  it('is ended by choosing the connection the tab is in: nothing changes, and nothing is said of a change the person took back', async () => {
    const { h, north, notify, actions, end } = late();
    const pending = actions.switchTab(north, 'south');
    expect(actions.pending.of(north)).toBe('south');
    await expect(actions.switchTab(north, 'north')).resolves.toEqual({ ok: true });
    expect(actions.pending.of(north)).toBeUndefined();
    const before = h.state();
    end();

    await expect(pending).resolves.toEqual({ ok: true });
    expect(h.state()).toBe(before);
    expect(notify).not.toHaveBeenCalled();
  });

  it('says a start that failed after the person left, with why', async () => {
    const { h, north, notify, actions, end } = late();
    const pending = actions.switchTab(north, 'south');
    h.open(cloudPage('buckets'));
    end({ status: 'failed', state: 'unreachable', reason: 'Connection refused.' });

    await expect(pending).resolves.toEqual({
      ok: false,
      reason: 'Connection refused.',
      told: true,
    });
    expect(notify).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ severity: 'warning', detail: 'Connection refused.' }),
    );
  });

  it('says a start that failed on the page itself only where the list it was chosen in is closed', async () => {
    for (const [open, times] of [
      [true, 0],
      [false, 1],
    ] as const) {
      const { north, notify, actions, end } = late();
      const pending = actions.switchTab(north, 'south', () => open);
      end({ status: 'failed', state: 'unreachable', reason: 'Connection refused.' });
      await expect(pending).resolves.toMatchObject({ ok: false, reason: 'Connection refused.' });
      expect(notify).toHaveBeenCalledTimes(times);
    }
  });

  it('is not left by a page that sets its own parameters, however often, and goes to the page in the new connection as a change that did not wait does', async () => {
    const { h, north, notify, actions, end, at } = late();
    const pending = actions.switchTab(north, 'south');
    // The route is said in fuller words first, as a list that arrives does.
    h.store.apply((state, ctx) =>
      restate(state, ctx, (route) =>
        route.kind === undefined ? { ...route, params: { ...route.params, group: 'shop' } } : route,
      ),
    );
    h.store.replace(north, stackPage('services', { connection: 'north', name: 'two' }).route);
    h.store.navigate(north, stackPage('services', { connection: 'north', name: 'three' }), {
      history: 'push',
      source: 'page',
      byPage: true,
    });
    expect(actions.pending.of(north)).toBe('south');
    end();

    await expect(pending).resolves.toEqual({ ok: true });
    expect(at(h.current())).toEqual(stackPage('services', { connection: 'south' }).route);
    expect(at()).toMatchObject({ params: { connection: 'north', name: 'three' } });
    expect(notify).not.toHaveBeenCalled();
  });

  it('is not left by a view that sets its own parameters either, replaced and pushed', async () => {
    const { h, notify, actions, end, at } = late();
    const id = doneId(h.store.open({ route: view }));
    const pending = actions.switchTab(id, 'south', () => false);
    h.store.replace(id, { ...view, params: { at: 'one' } });
    h.store.navigate(
      id,
      { route: { ...view, params: { at: 'two' } } },
      { history: 'push', source: 'page', byPage: true },
    );
    expect(actions.pending.of(id)).toBe('south');
    end();

    await expect(pending).resolves.toEqual({ ok: true });
    expect(at(h.current())).toEqual({ ...view, connection: 'south' });
    expect(at(id)).toEqual({ ...view, params: { at: 'two' } });
    expect(notify).not.toHaveBeenCalled();
  });

  it('is told of when it is refused in the end, also where the list it was chosen in is still open: that says a start that failed and nothing else', async () => {
    const { h, notify, actions, end, viewBinding } = late();
    const id = doneId(h.store.open({ route: view }));
    const pending = actions.switchTab(id, 'south', () => true);
    viewBinding.mockReturnValue(undefined);
    const before = h.state();
    end();

    await expect(pending).resolves.toEqual({ ok: false, reason: 'View unavailable.', told: true });
    expect(h.state()).toBe(before);
    expect(notify).toHaveBeenCalledExactlyOnceWith({
      severity: 'warning',
      title: `${title(h, id)} did not open in South yard`,
      detail: 'View unavailable.',
      initiator: 'user',
    });

    // The next choice is refused before anything starts, and says so too.
    await expect(actions.switchTab(id, 'south', () => true)).resolves.toEqual({
      ok: false,
      reason: 'View unavailable.',
      told: true,
    });
    expect(notify).toHaveBeenCalledTimes(2);
    // The palette, which has no such list, says every refusal itself.
    await expect(actions.goOrSwitch('stack', 'south')).resolves.toEqual({
      ok: false,
      reason: 'View unavailable.',
    });
    expect(notify).toHaveBeenCalledTimes(2);
  });

  const service = (name: string) => stackPage('service', { name, connection: 'north' });
  it.each<[string, (w: ReturnType<typeof late>) => void]>([
    [
      'a link to another object on the same page',
      ({ h, north }) => h.store.navigate(north, service('b')),
    ],
    ['an open of another object that takes the tab', ({ h }) => h.store.open(service('b'))],
    [
      'a change of scope to another object',
      ({ h, north }) => h.store.navigate(north, service('b'), { history: 'replace' }),
    ],
    ['Back to an entry that the page made itself', ({ h, north }) => h.store.back(north)],
    [
      'Back and Forward again',
      ({ h, north }) => {
        h.store.back(north);
        h.store.forward(north);
      },
    ],
    [
      'a link there and Back',
      ({ h, north }) => {
        h.store.navigate(north, service('b'));
        h.store.back(north);
      },
    ],
  ])('is ended by %s: the person moved, whatever page they came to', async (_what, go) => {
    const w = late();
    w.h.store.navigate(w.north, service('a'));
    w.h.store.navigate(
      w.north,
      stackPage('service', { name: 'a', group: 'own', connection: 'north' }),
      { history: 'push', source: 'page', byPage: true },
    );
    const pending = w.actions.switchTab(w.north, 'south');
    go(w);
    expect(w.actions.pending.of(w.north)).toBeUndefined();
    const before = w.h.state();
    w.end();

    await expect(pending).resolves.toEqual({ ok: false, reason: LEFT, told: true });
    expect(w.h.state()).toBe(before);
    expect(w.notify).toHaveBeenCalledOnce();
  });

  it('says nothing of a sign-in that the person cancelled, wherever they are and whatever the change was asked with', async () => {
    const cancelled: ConnectOutcome = {
      status: 'failed',
      state: 'unauthorized',
      reason: 'The connection needs you to sign in.',
      cancelled: true,
    };
    const w = late();
    const change = w.actions.switchTab(w.north, 'south', () => false);
    w.h.open(cloudPage('buckets'));
    w.end(cancelled);
    await expect(change).resolves.toEqual({ ok: false, reason: cancelled.reason, cancelled: true });

    const open = w.actions.go('stack', 'south', { how: 'smart', source: 'home' });
    w.h.open(cloudPage('volumes'));
    w.end(cancelled);
    await expect(open).resolves.toEqual({ ok: false, reason: cancelled.reason, cancelled: true });
    expect(w.notify).not.toHaveBeenCalled();
  });

  it('is not left by a route that is said in fuller words: the page is the same', async () => {
    const { h, north, actions, end, at } = late();
    const pending = actions.switchTab(north, 'south');
    h.store.apply((state, ctx) =>
      restate(state, ctx, (route) =>
        route.kind === undefined
          ? { ...route, params: { ...route.params, connection: 'north', group: 'shop' } }
          : route,
      ),
    );
    end();

    await expect(pending).resolves.toEqual({ ok: true });
    expect(at(h.current())).toMatchObject({ params: { connection: 'south' } });
  });

  it('is told to who draws it: when it begins, when it is left and when it ends', async () => {
    const { h, north, actions, end } = late();
    const heard: Array<string | undefined> = [];
    const stop = actions.pending.subscribe(() => heard.push(actions.pending.of(north)));
    const pending = actions.switchTab(north, 'south');
    h.open(cloudPage('buckets'));
    end();
    await pending;
    expect(heard[0]).toBe('south');
    expect(heard.slice(1).every((key) => key === undefined)).toBe(true);
    expect(heard.length).toBeGreaterThan(1);
    stop();
  });

  it('opens the page there, or shows the tab that is there already, keeps the tab it was asked in with what is typed there, and announces it once', async () => {
    const { h, north, notify, say, actions, end, at } = late();
    h.store.setUnsaved(north, true);
    const before = h.state().tabs[north];
    for (const count of [1, 2]) {
      const pending = actions.switchTab(north, 'south');
      end();
      await expect(pending).resolves.toEqual({ ok: true });
      expect(h.ids()).toHaveLength(2);
      expect(at(h.current())).toEqual(stackPage('services', { connection: 'south' }).route);
      expect(h.store.canBack()).toBe(false);
      expect(h.state().tabs[north]).toBe(before);
      expect(say).toHaveBeenCalledTimes(count);
      expect(say).toHaveBeenLastCalledWith(`${title(h, h.current())}, South yard`);
      h.store.activate(north);
    }

    expect(notify).not.toHaveBeenCalled();
  });

  it('fills the tab of a page that waits for a choice, and opens no second one', async () => {
    const { h, north, actions, end, at } = late();
    const waiting = 'waiting';
    h.store.adopt({
      id: waiting,
      route: { plugin: 'stack', contribution: 'services', params: {} },
      pinned: false,
    });
    h.store.close(north);
    const pending = actions.switchTab(waiting, 'south');
    end();
    await expect(pending).resolves.toEqual({ ok: true });
    expect(h.ids()).toEqual([waiting]);
    expect(at(waiting)).toMatchObject({ params: { connection: 'south' } });
    expect(h.store.canBack(waiting)).toBe(false);
  });

  it('says an open from elsewhere that failed after the person left, and marks it as told', async () => {
    const { h, notify, actions, end } = late();
    const pending = actions.go('stack', 'south', { how: 'smart', source: 'home' });
    h.open(cloudPage('buckets'));
    end({ status: 'failed', state: 'unreachable', reason: 'Connection refused.' });
    await expect(pending).resolves.toEqual({
      ok: false,
      reason: 'Connection refused.',
      told: true,
    });
    expect(notify).toHaveBeenCalledExactlyOnceWith({
      severity: 'warning',
      title: "Couldn't open South yard",
      detail: 'Connection refused.',
      initiator: 'user',
    });
  });
});

describe('going to a connection from anywhere', () => {
  it("starts it and opens the plugin's first page in it with the options it was given", async () => {
    const w = world(undefined);

    await expect(
      w.actions.go('acme', 'south', { how: 'background', source: 'home' }),
    ).resolves.toEqual({ ok: true });

    expect(w.open).toHaveBeenCalledWith(
      { route: route('items', 'south') },
      { how: 'background', source: 'home', follow: { tab: '', moves: 0 } },
    );
  });

  it('opens nothing, and says why, when the connection did not start', async () => {
    const w = world(undefined, {
      status: 'failed',
      state: 'unreachable',
      reason: 'The server did not answer.',
    });

    await expect(w.actions.go('acme', 'south', { how: 'smart' })).resolves.toEqual({
      ok: false,
      reason: 'The server did not answer.',
    });

    expect(w.open).not.toHaveBeenCalled();
  });

  it('opens the page of a connection that now points elsewhere without it, where a person is told', async () => {
    const w = world(undefined, {
      status: 'failed',
      state: 'failed',
      reason: 'This connection now points at another cluster.',
      moved: true,
    });

    await expect(w.actions.go('acme', 'south', { how: 'smart' })).resolves.toEqual({ ok: true });

    expect(w.open).toHaveBeenCalledWith(
      { route: route('items', 'south') },
      { how: 'smart', follow: { tab: '', moves: 0 } },
    );
  });

  it("from the palette switches the tab on screen when it is the plugin's, and opens a tab when it is another plugin's", async () => {
    const mine = world(route('jobs', 'north'));
    await mine.actions.goOrSwitch('acme', 'south');
    expect(mine.navigate).toHaveBeenCalledTimes(1);
    expect(mine.open).not.toHaveBeenCalled();

    const other = world({ plugin: 'other', contribution: 'x', params: {} });
    await other.actions.goOrSwitch('acme', 'south');
    expect(other.open).toHaveBeenCalledWith(
      { route: route('items', 'south') },
      { how: 'smart', source: 'palette', follow: { tab: 't1', moves: 0 } },
    );
    expect(other.navigate).not.toHaveBeenCalled();
  });
});

describe('going to a connection in a window of its own', () => {
  it('is refused before the connection is started where the app has no window to open, in the sentence a person reads: nothing starts and nothing opens', async () => {
    const w = world(undefined);

    await expect(
      w.actions.go('acme', 'north', { how: 'window', source: 'landing' }),
    ).resolves.toEqual({ ok: false, reason: 'A new window opens in the desktop app.' });
    expect(w.connect).not.toHaveBeenCalled();
    expect(w.open).not.toHaveBeenCalled();
  });

  it('starts the connection and asks the open model for the window where the app has windows', async () => {
    const w = world(undefined, undefined, true);

    await expect(w.actions.go('acme', 'north', { how: 'window', source: 'home' })).resolves.toEqual(
      { ok: true },
    );
    expect(w.connect).toHaveBeenCalledExactlyOnceWith('acme', 'north');
    expect(w.open).toHaveBeenCalledExactlyOnceWith(
      { route: { plugin: 'acme', contribution: 'items', params: { connection: 'north' } } },
      { how: 'window', source: 'home', follow: { tab: '', moves: 0 } },
    );
  });
});

describe('a connection that now points elsewhere, chosen over a draft', () => {
  it('is gone to once the person said to discard it, where its page tells them', async () => {
    const open = vi
      .fn()
      .mockReturnValueOnce({ status: 'confirm' })
      .mockReturnValue({ status: 'done', id: 't2', focused: true });
    const actions = createConnectionActions({
      tabs: { getSnapshot: () => ({ active: null, tabs: {} }), open } as unknown as TabsStore,
      plugins: { getSnapshot: () => [entry], subscribe: () => () => undefined },
      connections: {
        connect: vi.fn(async () => ({
          status: 'failed',
          state: 'failed',
          reason: 'moved',
          moved: true,
        })),
        getSnapshot: () => ({
          loaded: true,
          failed: false,
          connections: [{ plugin: 'acme', key: 'south', state: 'disconnected', moved: 'move-1' }],
        }),
      } as unknown as ConnectionsStore,
      askDiscard: (_result, confirm) => {
        confirm();
      },
    });

    await expect(actions.go('acme', 'south', { how: 'smart', source: 'palette' })).resolves.toEqual(
      { ok: true },
    );
    expect(open).toHaveBeenLastCalledWith(
      expect.anything(),
      expect.objectContaining({ confirmed: true }),
    );
  });
});

describe('a plugin that is put elsewhere on the rail while the window asks whether to discard a draft', () => {
  // The store gives a plugin another entry object when the host's rail puts it elsewhere, and the load is the same: the open that was confirmed goes through. A plugin that was loaded again in the meantime is another load, and it does not.
  function asking(replacement: PluginEntry) {
    let entries: readonly PluginEntry[] = [entry];
    const open = vi
      .fn()
      .mockReturnValueOnce({ status: 'confirm' })
      .mockReturnValue({ status: 'done', id: 't2', focused: true });
    const tabs = { getSnapshot: () => ({ active: null, tabs: {} }), open } as unknown as TabsStore;
    const connections = {
      connect: vi.fn(async () => ({ status: 'connected' })),
      getSnapshot: () => ({
        loaded: true,
        failed: false,
        connections: [{ plugin: 'acme', key: 'north', state: 'connected' }],
      }),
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
    return {
      go: async () => actions.go('acme', 'north', { how: 'smart', source: 'palette' }),
      open,
    };
  }

  it('opens the page: it is the same load', async () => {
    const w = asking({ ...entry, place: 0 });
    await expect(w.go()).resolves.toEqual({ ok: true });
    expect(w.open).toHaveBeenCalledTimes(2);
    expect(w.open).toHaveBeenLastCalledWith(
      expect.anything(),
      expect.objectContaining({ confirmed: true }),
    );
  });

  it('does not open it for a plugin that was loaded again: the answer is that the plugin is not available', async () => {
    const w = asking({
      ...entry,
      contribution: {
        ...(entry as Extract<PluginEntry, { readonly phase: 'ready' }>).contribution,
      },
    } as PluginEntry);
    await expect(w.go()).resolves.toEqual({ ok: false, reason: 'This plugin is not available.' });
    expect(w.open).toHaveBeenCalledTimes(1);
  });
});
