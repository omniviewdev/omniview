import { describe, expect, it } from 'vitest';
import { createHostValue } from './hostValue';
import type { HostCategory, HostSnapshot, SettingsChange, SettingsClient } from './model/types';
import { setting } from './model/testing';

const flush = async (): Promise<void> => {
  for (let turn = 0; turn < 5; turn += 1) {
    await Promise.resolve();
  }
};

function client(initial: number) {
  let value = initial;
  const listeners = new Set<(change: SettingsChange) => void>();
  const reconnects = new Set<() => void>();
  const asked = { snapshots: 0, failing: false };
  const snapshot = async (): Promise<HostSnapshot> => {
    asked.snapshots += 1;
    if (asked.failing) {
      throw new Error('down');
    }

    const category: HostCategory = {
      id: 'notifications',
      label: 'Notifications',
      description: '',
      icon: '',
      settings: {
        toastDuration: { ...setting('toastDuration', 'integer', 'Duration', '', 8), value },
      },
    };
    return { categories: { notifications: category }, facts: {} } as unknown as HostSnapshot;
  };

  const api: SettingsClient = {
    snapshot,
    validate: async () => Promise.reject(new Error('unused')),
    commit: async () => Promise.reject(new Error('unused')),
    inventory: async () => Promise.resolve([]),
    onInventoryChanged: () => () => undefined,
    onChanged: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    onReconnect: (listener) => {
      reconnects.add(listener);
      return () => reconnects.delete(listener);
    },
  };
  return {
    api,
    asked,
    listeners,
    reconnects,
    set: (next: number) => {
      value = next;
    },
    tell: (change: SettingsChange) => {
      for (const listener of [...listeners]) {
        listener(change);
      }
    },
  };
}

const read = (category: HostCategory | undefined): number => {
  const held = category?.settings.toastDuration?.value;
  return typeof held === 'number' ? held : 8;
};

describe("a value of the host's settings that something outside the settings window reads", () => {
  it("is the fallback until the host has answered, then the host's value, and follows a commit of its category only", async () => {
    const host = client(15);
    const value = createHostValue({
      category: 'notifications',
      read,
      client: async () => Promise.resolve(host.api),
    });
    expect(value.get()).toBe(8);
    const stop = value.start();
    await flush();
    expect(value.get()).toBe(15);

    host.set(30);
    host.tell({ kind: 'host', categories: ['terminal'] });
    await flush();
    expect(value.get()).toBe(15);
    expect(host.asked.snapshots).toBe(1);

    host.tell({ kind: 'host', categories: ['notifications'] });
    await flush();
    expect(value.get()).toBe(30);

    host.set(4);
    for (const listener of host.reconnects) {
      listener();
    }

    await flush();
    expect(value.get()).toBe(4);
    stop();
  });

  it('listens to nothing after it is stopped, and keeps what it had when the host cannot answer', async () => {
    const host = client(15);
    const value = createHostValue({
      category: 'notifications',
      read,
      client: async () => Promise.resolve(host.api),
    });
    const stop = value.start();
    await flush();
    host.asked.failing = true;
    host.tell({ kind: 'host', categories: ['notifications'] });
    await flush();
    expect(value.get()).toBe(15);

    stop();
    expect(host.listeners.size).toBe(0);
    expect(host.reconnects.size).toBe(0);
    host.asked.failing = false;
    host.set(2);
    host.tell({ kind: 'host', categories: ['notifications'] });
    await flush();
    expect(value.get()).toBe(15);
  });

  it('registers nothing when it was stopped before the client had loaded, and keeps the fallback when the client cannot load', async () => {
    const host = client(15);
    const gate = Promise.withResolvers<SettingsClient>();
    const early = createHostValue({
      category: 'notifications',
      read,
      client: async () => gate.promise,
    });
    early.start()();
    gate.resolve(host.api);
    await flush();
    expect(host.listeners.size).toBe(0);
    expect(host.asked.snapshots).toBe(0);

    const broken = createHostValue({
      category: 'notifications',
      read,
      client: async () => Promise.reject(new Error('no chunk')),
    });
    broken.start();
    await flush();
    expect(broken.get()).toBe(8);
  });
});
