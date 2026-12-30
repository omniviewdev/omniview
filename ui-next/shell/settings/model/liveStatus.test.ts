import { describe, expect, it } from 'vitest';
import { createLiveStatusStore, followLiveStatus, type LiveStatusClient } from './liveStatus';
import { category, setting } from './testing';
import type { HostSnapshot, SettingsChange } from './types';

// The host's setting `graph.liveStatus` is off until a current snapshot of the host says it is on. Nothing that is not a current host snapshot can turn it on, and a window that shows no graph holds no subscription. Until the host has
// answered the window does not know the setting, which is not the same as off: a page that was shown before takes no "off" from the store while it waits.

const graph = (value: unknown, fallback = false): HostSnapshot => ({
  categories: {
    graph: category('graph', 'Graph', '', '', [
      { ...setting('liveStatus', 'toggle', 'Live status', '', fallback), value },
    ]),
  },
});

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

describe("the window's live status preference", () => {
  it('is unknown until the host has answered, then off unless the host says it is on: off for a missing setting and a failed read, the declared default for an untouched one', async () => {
    const host = hostOf(async () => graph(true));
    const store = createLiveStatusStore(host.client);
    expect(store.getSnapshot(), 'nothing is read while nothing listens').toBeUndefined();
    expect(host.reads()).toBe(0);
    const stop = store.subscribe(() => undefined);
    expect(
      store.getSnapshot(),
      'and nothing is known before the host has answered',
    ).toBeUndefined();
    await settle();
    expect(store.getSnapshot()).toBe(true);

    host.answer(async () => ({ categories: {} }));
    host.say({ kind: 'host', categories: ['graph'] });
    await settle();
    expect(store.getSnapshot(), 'a host that declares no such setting turns nothing on').toBe(
      false,
    );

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
    expect(
      store.getSnapshot(),
      'a setting the person did not touch is what the host declares by default',
    ).toBe(true);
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
    expect(told, 'the first answer is news even when it says off').toBe(1);
    expect(host.listening()).toEqual({ changes: 1, reconnects: 1 });

    host.say({ kind: 'host', categories: ['terminal'] });
    host.say({ kind: 'plugin', pluginId: 'acme' });
    expect(host.reads()).toBe(1);
    host.answer(async () => graph(true));
    host.say({ kind: 'host', categories: ['terminal', 'graph'] });
    await settle();
    expect(store.getSnapshot()).toBe(true);
    expect(told).toBe(2);

    host.say({ kind: 'host', categories: ['graph'] });
    await settle();
    expect(told, 'an answer that says the same is told to no one').toBe(2);

    stopFirst();
    expect(host.listening()).toEqual({ changes: 1, reconnects: 1 });
    stopSecond();
    expect(host.listening()).toEqual({ changes: 0, reconnects: 0 });
    expect(
      store.getSnapshot(),
      'a window that shows no graph does not hold the opt-in',
    ).toBeUndefined();
  });

  it('ignores a read that was overtaken by a hide or by a newer read', async () => {
    const read = Promise.withResolvers<HostSnapshot>();
    const host = hostOf(async () => read.promise);
    const store = createLiveStatusStore(host.client);
    const stop = store.subscribe(() => undefined);
    stop();
    read.resolve(graph(true));
    await settle();
    expect(
      store.getSnapshot(),
      'a snapshot that was asked for before the window hid its graph never opts it in',
    ).toBeUndefined();
  });
});

describe("a page that follows the window's live status preference", () => {
  it('is told what the host answers and nothing before, so that a page shown again is not told "off" while the host is asked once more', async () => {
    const host = hostOf(async () => graph(true));
    const store = createLiveStatusStore(host.client);
    const told: boolean[] = [];
    const follow = () =>
      followLiveStatus(store, (enabled) => {
        told.push(enabled);
      });

    const hide = follow();
    expect(told, 'the host has not answered: the setting is not off').toEqual([]);
    await settle();
    expect(told).toEqual([true]);

    hide();
    const shown = follow();
    expect(told, 'the page is shown again and the store is asked once more').toEqual([true]);
    await settle();
    expect(told, 'only the answer reaches the page').toEqual([true, true]);

    host.answer(async () => graph(false));
    host.say({ kind: 'host', categories: ['graph'] });
    await settle();
    expect(told).toEqual([true, true, false]);
    shown();
    host.answer(async () => graph(true));
    host.say({ kind: 'host', categories: ['graph'] });
    await settle();
    expect(told, 'a page that is let go of is told nothing').toEqual([true, true, false]);
  });

  it('is told "off" when the host cannot answer, because nothing then says it is on', async () => {
    const host = hostOf(async () => {
      throw new Error('unavailable');
    });
    const store = createLiveStatusStore(host.client);
    const told: boolean[] = [];
    const stop = followLiveStatus(store, (enabled) => {
      told.push(enabled);
    });
    await settle();
    expect(told).toEqual([false]);
    stop();
  });
});
