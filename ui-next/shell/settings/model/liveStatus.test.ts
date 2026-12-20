import { describe, expect, it } from 'vitest';
import { createLiveStatusStore, type LiveStatusClient } from './liveStatus';
import { category, setting } from './testing';
import type { HostSnapshot, SettingsChange } from './types';

// The host's setting `graph.liveStatus` is off until a current snapshot of the host says it is on. Nothing that is not a current host snapshot can turn it on, and a window that shows no graph holds no subscription.

const graph = (value: unknown, fallback = false): HostSnapshot => ({ categories: { graph: category('graph', 'Graph', '', '', [{ ...setting('liveStatus', 'toggle', 'Live status', '', fallback), value }]) } });

function hostOf(first: () => Promise<HostSnapshot>) {
  const listeners = new Set<(change: SettingsChange) => void>();
  const reconnects = new Set<() => void>();
  let snapshots = 0;
  let read = first;
  const client: LiveStatusClient = {
    snapshot: async () => {
      snapshots += 1;
      return read();
    },
    onChanged: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    onReconnect: (listener) => {
      reconnects.add(listener);
      return () => {
        reconnects.delete(listener);
      };
    },
  };
  return {
    client,
    reads: () => snapshots,
    answer: (next: () => Promise<HostSnapshot>) => {
      read = next;
    },
    say: (change: SettingsChange) => {
      for (const listener of [...listeners]) {
        listener(change);
      }
    },
    reconnect: () => {
      for (const listener of [...reconnects]) {
        listener();
      }
    },
    listening: () => ({ changes: listeners.size, reconnects: reconnects.size }),
  };
}

/** The store reads through promise chains only: let every one of them run. */
const settle = async (): Promise<void> => {
  for (let turn = 0; turn < 8; turn += 1) {
    await Promise.resolve();
  }
};

describe('the window\'s live status preference', () => {
  it('is off until the host says it is on, off again for a default, a missing setting and a failed read', async () => {
    const host = hostOf(async () => graph(true));
    const store = createLiveStatusStore(host.client);
    expect(store.getSnapshot(), 'nothing is read while nothing listens').toBe(false);
    expect(host.reads()).toBe(0);
    const stop = store.subscribe(() => undefined);
    expect(store.getSnapshot(), 'and nothing is on before the host has answered').toBe(false);
    await settle();
    expect(store.getSnapshot()).toBe(true);

    host.answer(async () => ({ categories: {} }));
    host.say({ kind: 'host', categories: ['graph'] });
    await settle();
    expect(store.getSnapshot(), 'a host that declares no such setting turns nothing on').toBe(false);

    host.answer(async () => graph(true));
    host.say({ kind: 'host', categories: ['graph'] });
    await settle();
    host.answer(async () => {
      throw new Error('unavailable');
    });
    host.reconnect();
    await settle();
    expect(store.getSnapshot(), 'a read that failed turns it off').toBe(false);

    host.answer(async () => graph(undefined, true));
    host.reconnect();
    await settle();
    expect(store.getSnapshot(), 'a setting the person did not touch is what the host declares by default').toBe(true);
    stop();
  });

  it('reads again only for a commit of the graph category, tells its listeners once for a change, and lets go of the host when the last listener does', async () => {
    const host = hostOf(async () => graph(false));
    const store = createLiveStatusStore(host.client);
    let told = 0;
    const stopFirst = store.subscribe(() => {
      told += 1;
    });
    const stopSecond = store.subscribe(() => undefined);
    await settle();
    expect(host.reads(), 'one read serves every listener').toBe(1);
    expect(host.listening()).toEqual({ changes: 1, reconnects: 1 });

    host.say({ kind: 'host', categories: ['terminal'] });
    host.say({ kind: 'plugin', pluginId: 'acme' });
    expect(host.reads()).toBe(1);
    host.answer(async () => graph(true));
    host.say({ kind: 'host', categories: ['terminal', 'graph'] });
    await settle();
    expect(store.getSnapshot()).toBe(true);
    expect(told).toBe(1);

    host.say({ kind: 'host', categories: ['graph'] });
    await settle();
    expect(told, 'an answer that says the same is told to no one').toBe(1);

    stopFirst();
    expect(host.listening()).toEqual({ changes: 1, reconnects: 1 });
    stopSecond();
    expect(host.listening()).toEqual({ changes: 0, reconnects: 0 });
    expect(store.getSnapshot(), 'a window that shows no graph does not hold the opt-in').toBe(false);
  });

  it('ignores a read that was overtaken by a hide or by a newer read', async () => {
    const read = Promise.withResolvers<HostSnapshot>();
    const host = hostOf(async () => read.promise);
    const store = createLiveStatusStore(host.client);
    const stop = store.subscribe(() => undefined);
    stop();
    read.resolve(graph(true));
    await settle();
    expect(store.getSnapshot(), 'a snapshot that was asked for before the window hid its graph never opts it in').toBe(false);
  });
});
