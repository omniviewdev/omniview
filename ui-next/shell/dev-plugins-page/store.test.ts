import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { RESTARTED } from './output';
import { createDevPluginsStore, type DevPluginsStore } from './store';
import type { WirePlugin } from './core/types';
import { createMemoryHost, devPlugin, stoppedPlugin, type MemoryHost } from './testing';

// The store over the in-memory host: when it listens, what it holds, what it keeps the same, what it does with an action and its failure, and the one listener of the host's output event that every output shares.

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

/** The host's promises have all run: time moves by nothing, and the pending jobs are let through. */
const settle = async (): Promise<void> => {
  await vi.advanceTimersByTimeAsync(0);
};

const refusal = (detail: string) => ({
  type: 'omniview:internal',
  title: 'Could not run',
  status: 409,
  detail,
});

type World = {
  readonly host: MemoryHost;
  readonly store: DevPluginsStore;
  readonly warn: Mock<(message: string, error?: unknown) => void>;
};

function world(
  plugins = [
    devPlugin({ id: 'orders', name: 'Orders' }),
    stoppedPlugin({ id: 'billing', name: 'Billing' }),
  ],
): World {
  const host = createMemoryHost(plugins);
  const warn = vi.fn<(message: string, error?: unknown) => void>();
  return {
    host,
    warn,
    store: createDevPluginsStore({
      client: host.client,
      warn,
      clock: () => Date.parse('2026-12-08T11:00:00Z'),
    }),
  };
}

/** Listens to the store the way a page does, and answers what stops it. */
const listen = (store: DevPluginsStore, listener: () => void = () => undefined): (() => void) =>
  store.subscribe(listener);

describe('what the store listens to', () => {
  it('listens to nothing, and reads nothing, until somebody listens to it', () => {
    const { host, store } = world();
    expect(host.listening()).toEqual({ changed: 0, log: 0, reconnect: 0 });
    expect(host.calls).toEqual([]);
    expect(store.getSnapshot().status).toBe('loading');
  });

  it("subscribes to the host's event and its reconnection, and reads the list, when the first listener comes; a second adds nothing", async () => {
    const { host, store } = world();
    listen(store);
    listen(store);
    expect(host.listening()).toEqual({ changed: 1, log: 0, reconnect: 1 });
    await settle();
    expect(host.calls).toEqual(['list']);
  });

  it('lets go of everything when the last listener leaves, and keeps what it read, so a page shown again has its cards at once while it reads again', async () => {
    const { host, store } = world();
    const first = listen(store);
    const second = listen(store);
    await settle();
    const held = store.getSnapshot();
    first();
    expect(host.listening().changed).toBe(1);
    second();
    expect(host.listening()).toEqual({ changed: 0, log: 0, reconnect: 0 });
    expect(store.getSnapshot()).toBe(held);
    listen(store);
    expect(store.getSnapshot().plugins).toHaveLength(2);
    await settle();
    expect(host.calls).toEqual(['list', 'list']);
  });

  it('gives up the read that is pending when the last listener leaves, and says nothing of it', async () => {
    const { host, store, warn } = world();
    host.hold('list');
    const stop = listen(store);
    stop();
    await settle();
    expect(store.getSnapshot().status).toBe('loading');
    expect(warn).not.toHaveBeenCalled();
  });
});

describe('what the store holds', () => {
  it('is loading until the first read ends, and then holds every plugin in the order the host sent them, with the phase that most needs attention', async () => {
    const { store } = world([
      devPlugin({ id: 'b', name: 'Beta' }),
      devPlugin({ id: 'a', name: 'Alpha', phase: 'failed' }),
    ]);
    listen(store);
    expect(store.getSnapshot()).toMatchObject({ status: 'loading', plugins: [] });
    await settle();
    expect(store.getSnapshot()).toMatchObject({ status: 'ready', worst: 'failed' });
    expect(store.getSnapshot().plugins.map((plugin) => plugin.id)).toEqual(['b', 'a']);
  });

  it('says the first read failed when it did, and reads again when it is asked to', async () => {
    const { host, store, warn } = world();
    host.fail('list', new Error('unavailable'));
    listen(store);
    await settle();
    expect(store.getSnapshot().status).toBe('failed');
    expect(warn).toHaveBeenCalledTimes(1);
    await store.refresh();
    expect(store.getSnapshot().status).toBe('ready');
    expect(store.getSnapshot().plugins).toHaveLength(2);
  });

  it('keeps what it had when a later read fails: the page is not emptied by a hiccup', async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    host.fail('list', new Error('unavailable'));
    await store.refresh();
    expect(store.getSnapshot()).toMatchObject({ status: 'ready' });
    expect(store.getSnapshot().plugins).toHaveLength(2);
  });

  it("takes the snapshot the host's event brings, and is told once for it", async () => {
    const { host, store } = world();
    const listener = vi.fn();
    listen(store, listener);
    await settle();
    listener.mockClear();
    host.set([devPlugin({ id: 'orders', name: 'Orders', phase: 'building' })]);
    expect(listener).toHaveBeenCalledTimes(1);
    expect(store.getSnapshot().plugins.map((plugin) => [plugin.id, plugin.phase])).toEqual([
      ['orders', 'building'],
    ]);
  });

  it("keeps the later snapshot when an earlier one comes after it: the host's events may arrive out of order, and a read may return after one", async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    host.set([devPlugin({ id: 'orders', phase: 'building' })]);
    const newest = store.getSnapshot();
    host.say({
      revision: newest.revision - 1,
      plugins: [devPlugin({ id: 'orders', phase: 'stopped' })],
      worst: 'stopped',
    });
    expect(store.getSnapshot()).toBe(newest);
    expect(store.getSnapshot().plugins[0]?.phase).toBe('building');
  });

  it('is not told when the host says what it said: the same plugins, the same revision', async () => {
    const { host, store } = world();
    const listener = vi.fn();
    listen(store, listener);
    await settle();
    listener.mockClear();
    await store.refresh();
    expect(listener).not.toHaveBeenCalled();
    expect(host.calls.filter((call) => call === 'list')).toHaveLength(2);
  });

  it('keeps the very object of a plugin that says what it said, and gives another to the one that changed, so that a card is drawn again only for its own plugin', async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    const [orders, billing] = store.getSnapshot().plugins;
    host.set([
      devPlugin({ id: 'orders', name: 'Orders' }),
      stoppedPlugin({
        id: 'billing',
        name: 'Billing',
        error: 'The start failed.',
        phase: 'failed',
      }),
    ]);
    const [ordersNow, billingNow] = store.getSnapshot().plugins;
    expect(ordersNow).toBe(orders);
    expect(billingNow).not.toBe(billing);
    expect(billingNow?.error).toBe('The start failed.');
  });

  it('keeps the plugins array when no plugin changed, and does not hold a member the host did not promise', async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    const plugins = store.getSnapshot().plugins;
    host.set(host.snapshot().plugins ?? []);
    expect(store.getSnapshot().plugins).toBe(plugins);
    const noisy: WirePlugin & { readonly token: string } = {
      ...devPlugin({ id: 'orders' }),
      token: 'secret',
    };
    host.set([noisy]);
    expect(JSON.stringify(store.getSnapshot())).not.toContain('secret');
  });

  it('reads the host again when the events connection came back, and takes its snapshot though the host started over and its revisions begin again', async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    for (let index = 0; index < 5; index += 1) {
      host.set([devPlugin({ id: 'orders', name: `Orders ${String(index)}` })]);
    }

    expect(store.getSnapshot().revision).toBe(6);
    host.restart([devPlugin({ id: 'fresh', name: 'Fresh' })]);
    // Before the connection is back, the host's revision 1 is an earlier one and is not taken.
    await store.refresh();
    expect(store.getSnapshot().plugins.map((plugin) => plugin.id)).toEqual(['orders']);
    host.reconnect();
    await settle();
    expect(store.getSnapshot().plugins.map((plugin) => plugin.id)).toEqual(['fresh']);
    expect(store.getSnapshot().revision).toBe(1);
  });
});

describe('an action', () => {
  it('is asked of the host, shown as asked until the host answers, and followed by a read of the list', async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    const hold = host.hold('run');
    const done = store.run('orders', 'rebuild');
    expect(store.getSnapshot().asked).toEqual({ orders: 'rebuild' });
    hold.release();
    await done;
    expect(store.getSnapshot().asked).toEqual({});
    expect(host.calls).toEqual(['list', 'run:rebuild:orders', 'list']);
  });

  it("says why it failed, in the host's sentence, and keeps it until the next action or until the person dismisses it", async () => {
    const { host, store, warn } = world();
    listen(store);
    await settle();
    host.fail('run', refusal('The plugin is running: stop it first.'));
    await store.run('billing', 'start');
    expect(store.getSnapshot().failures).toEqual({
      billing: 'Couldn\u2019t start Billing. The plugin is running: stop it first.',
    });
    expect(store.getSnapshot().asked).toEqual({});
    expect(warn).toHaveBeenCalledTimes(1);
    store.dismiss('billing');
    expect(store.getSnapshot().failures).toEqual({});
    host.fail('run', refusal('Again.'));
    await store.run('billing', 'start');
    host.set([stoppedPlugin({ id: 'billing', name: 'Billing' })]);
    await store.run('billing', 'start');
    expect(store.getSnapshot().failures).toEqual({});
  });

  it("names the action and the plugin first, then says what the host said: a failure that is no envelope has only the runtime's own words", async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    host.fail('run', new Error('connection reset'));
    await store.run('orders', 'reload');
    expect(store.getSnapshot().failures.orders).toBe(
      'Couldn\u2019t reload Orders. The operation could not be completed.',
    );
    expect(store.getSnapshot().failures.orders).not.toContain('connection reset');
  });

  it('forgets the failure of a plugin that is not linked any more', async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    host.fail('run', refusal('No.'));
    await store.run('billing', 'start');
    expect(store.getSnapshot().failures).toEqual({ billing: 'Couldn\u2019t start Billing. No.' });
    host.set([devPlugin({ id: 'orders', name: 'Orders' })]);
    expect(store.getSnapshot().failures).toEqual({});
  });

  it('asks nothing of the host, and reads nothing, for a dismissal', async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    const before = store.getSnapshot();
    store.dismiss('orders');
    expect(store.getSnapshot()).toBe(before);
    expect(host.calls).toEqual(['list']);
  });
});

describe('the output of a plugin', () => {
  it('is one object for a plugin, and reads nothing until somebody reads it', () => {
    const { host, store } = world();
    expect(store.output('orders')).toBe(store.output('orders'));
    expect(store.output('orders')).not.toBe(store.output('billing'));
    expect(host.listening().log).toBe(0);
    expect(host.calls).toEqual([]);
  });

  it("shares one listener of the host's output event between every output that is read, and lets go of it when the last one is not", async () => {
    const { host, store } = world();
    const orders = store.output('orders').subscribe(() => undefined);
    const billing = store.output('billing').subscribe(() => undefined);
    await settle();
    expect(host.listening().log).toBe(1);
    orders();
    expect(host.listening().log).toBe(1);
    billing();
    expect(host.listening().log).toBe(0);
  });

  it('hands each output the lines of its own plugin out of a batch that carries those of both', async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    const orders = store.output('orders');
    const billing = store.output('billing');
    orders.subscribe(() => undefined);
    billing.subscribe(() => undefined);
    await settle();
    orders.getFeed().read(10);
    billing.getFeed().read(10);
    host.emit([
      {
        seq: 1,
        timestamp: '',
        source: 'vite',
        level: 'info',
        message: 'for orders',
        pluginID: 'orders',
      },
      {
        seq: 1,
        timestamp: '',
        source: 'vite',
        level: 'info',
        message: 'for billing',
        pluginID: 'billing',
      },
    ]);
    expect(
      orders
        .getFeed()
        .read(10)
        .lines.map((line) => line.text),
    ).toEqual(['for orders']);
    expect(
      billing
        .getFeed()
        .read(10)
        .lines.map((line) => line.text),
    ).toEqual(['for billing']);
  });

  it('is told what its plugin is as the snapshot changes: a plugin started again is a new session, read from its start', async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    host.write('orders', ['old 1', 'old 2'], { quiet: true });
    const output = store.output('orders');
    output.subscribe(() => undefined);
    await settle();
    expect(
      output
        .getFeed()
        .read(10)
        .lines.map((line) => line.text),
    ).toEqual(['old 1', 'old 2']);
    host.newSession('orders');
    host.write('orders', ['new 1'], { quiet: true });
    host.set([
      devPlugin({ id: 'orders', name: 'Orders', generation: 'orders-g2' }),
      stoppedPlugin({ id: 'billing', name: 'Billing' }),
    ]);
    await settle();
    expect(
      output
        .getFeed()
        .read(10)
        .lines.map((line) => line.text),
    ).toEqual([RESTARTED, 'new 1']);
  });

  it('reads from its cursor again when the events connection came back', async () => {
    const { host, store } = world();
    listen(store);
    await settle();
    host.write('orders', ['one'], { quiet: true });
    const output = store.output('orders');
    output.subscribe(() => undefined);
    await settle();
    output.getFeed().read(10);
    host.write('orders', ['two while away'], { quiet: true });
    host.reconnect();
    await settle();
    expect(
      output
        .getFeed()
        .read(10)
        .lines.map((line) => line.text),
    ).toEqual(['two while away']);
  });
});
