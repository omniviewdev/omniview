import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { memoryStorage } from '../../../shell/session/testing';
import { forgetDropped, loadScopesWithin, scopesStorage } from './windowScopes';
import { SCOPES_SLOT } from '../scopes';
import { zones } from '../scopes/testing';

// Where a window keeps the scope a person chose in each connection, and how it reads it before it draws (SC1). The place is the host's window service, in a slot of its own (the session's and the notifications' have theirs), so what is under test is that the slot
// and the window are the right ones, that a place that does not answer does not hold the first draw back, and that a choice that was made is read back by the next window.

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe('scopesStorage', () => {
  it('keeps the choices in the slot `scopes` of the window the page is in, and reads and writes no other', async () => {
    const calls: string[] = [];
    let named = 0;
    const storage = scopesStorage({
      client: {
        GetState: async (name) =>
          Promise.resolve({
            [SCOPES_SLOT]: `read from ${name}`,
            session: 'not ours',
            notices: 'not ours either',
          }),
        SaveState: async (name, slot, json) => {
          calls.push(`${name}|${slot}|${json}`);
          return Promise.resolve();
        },
      },
      name: async () => {
        named += 1;
        return Promise.resolve('main');
      },
    });

    expect(await storage.read()).toBe('read from main');
    await storage.write('{"version":1,"choices":[]}');
    expect(calls).toEqual(['main|scopes|{"version":1,"choices":[]}']);
    expect(named).toBe(1);
  });

  it('answers undefined for a window that saved no choice, and asks for the name of the window again after it could not be had', async () => {
    let attempts = 0;
    const storage = scopesStorage({
      client: {
        GetState: async () => Promise.resolve({ session: 'not ours' }),
        SaveState: async () => Promise.resolve(),
      },
      name: async () => {
        attempts += 1;
        return attempts === 1
          ? Promise.reject(new Error('the runtime did not say'))
          : Promise.resolve('main');
      },
    });

    await expect(storage.read()).rejects.toThrow('the runtime did not say');
    expect(await storage.read()).toBeUndefined();
    expect(attempts).toBe(2);
  });
});

describe('loadScopesWithin', () => {
  const quiet = () => ({ log: vi.fn<(message: string, detail?: unknown) => void>() });

  it('starts from what the window saved', async () => {
    const memory = memoryStorage(
      JSON.stringify({
        version: 1,
        choices: [{ plugin: 'acme', connection: 'north', dimension: 'zone', values: ['b', 'a'] }],
      }),
    );
    const loaded = await loadScopesWithin(
      { read: memory.storage.read, write: memory.storage.write },
      quiet(),
    );

    expect(loaded.store.get('acme', 'north', [zones])).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['a', 'b'] },
    ]);
    expect(loaded.store.get('acme', 'south', [zones])).toEqual([
      { dimension: 'zone', match: 'any' },
    ]);
  });

  it('keeps a choice that was made: the next window reads it from the same place, after the quiet time and never before', async () => {
    const memory = memoryStorage();
    const place = { read: memory.storage.read, write: memory.storage.write };
    const first = await loadScopesWithin(place, quiet());
    const stop = first.attach({ lifecycle: { onHide: () => () => undefined } });

    first.store.set('acme', 'north', zones, ['a']);
    await vi.advanceTimersByTimeAsync(399);
    expect(memory.writes).toEqual([]);
    await vi.advanceTimersByTimeAsync(1);
    expect(memory.writes).toHaveLength(1);
    stop();

    const second = await loadScopesWithin(place, quiet());
    expect(second.store.get('acme', 'north', [zones])).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['a'] },
    ]);
  });

  it('does not wait for a place that never answers: after the deadline the window starts with every value and says why, once', async () => {
    const options = quiet();
    const pending = loadScopesWithin(
      {
        read: async () => Promise.withResolvers<string | undefined>().promise,
        write: async () => Promise.resolve(),
      },
      { ...options, deadline: 50 },
    );

    await vi.advanceTimersByTimeAsync(49);
    expect(options.log).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    const loaded = await pending;

    expect(loaded.store.get('acme', 'north', [zones])).toEqual([
      { dimension: 'zone', match: 'any' },
    ]);
    expect(options.log).toHaveBeenCalledTimes(1);
    expect(options.log.mock.calls[0]?.[0]).toBe(
      'The saved scope choices could not be read (it did not answer in 50 ms), so this window starts with every value and does not save any: a write would replace what is there.',
    );
  });

  it('saves nothing in a window that started because the place did not answer: a write would replace what the place holds', async () => {
    const written: string[] = [];
    const pending = loadScopesWithin(
      {
        read: async () => Promise.withResolvers<string | undefined>().promise,
        write: async (text) => {
          written.push(text);
          return Promise.resolve();
        },
      },
      { ...quiet(), deadline: 50 },
    );
    await vi.advanceTimersByTimeAsync(50);
    const loaded = await pending;
    const stop = loaded.attach({ lifecycle: { onHide: () => () => undefined } });

    loaded.store.set('acme', 'north', zones, ['a']);
    await vi.advanceTimersByTimeAsync(5_000);
    stop();

    expect(written).toEqual([]);
    expect(loaded.store.get('acme', 'north', [zones])).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['a'] },
    ]);
  });

  it('discards an answer that comes after the deadline: what the place says late is not what the window drew, and it starts no saving', async () => {
    const late = Promise.withResolvers<string | undefined>();
    const written: string[] = [];
    const options = quiet();
    const pending = loadScopesWithin(
      {
        read: async () => late.promise,
        write: async (text) => {
          written.push(text);
          return Promise.resolve();
        },
      },
      { ...options, deadline: 50 },
    );
    await vi.advanceTimersByTimeAsync(50);
    const loaded = await pending;
    const stop = loaded.attach({ lifecycle: { onHide: () => () => undefined } });

    late.resolve(
      JSON.stringify({
        version: 1,
        choices: [{ plugin: 'acme', connection: 'north', dimension: 'zone', values: ['late'] }],
      }),
    );
    await vi.advanceTimersByTimeAsync(5_000);
    loaded.store.set('acme', 'north', zones, ['b']);
    await vi.advanceTimersByTimeAsync(5_000);
    stop();

    expect(loaded.store.get('acme', 'north', [zones])).toEqual([
      { dimension: 'zone', match: 'oneOf', values: ['b'] },
    ]);
    expect(written).toEqual([]);
    expect(options.log).toHaveBeenCalledTimes(1);
  });

  it("makes a store of its own for each window that starts so: one window's choice is no other's", async () => {
    const never = {
      read: async () => Promise.withResolvers<string | undefined>().promise,
      write: async () => Promise.resolve(),
    };
    const one = loadScopesWithin(never, { ...quiet(), deadline: 10 });
    const other = loadScopesWithin(never, { ...quiet(), deadline: 10 });
    await vi.advanceTimersByTimeAsync(10);
    const [first, second] = await Promise.all([one, other]);

    first.store.set('acme', 'north', zones, ['a']);

    expect(second.store.get('acme', 'north', [zones])).toEqual([
      { dimension: 'zone', match: 'any' },
    ]);
  });

  it('leaves no timer behind when the place answers in time', async () => {
    const memory = memoryStorage();
    await loadScopesWithin(
      { read: memory.storage.read, write: memory.storage.write },
      { ...quiet(), deadline: 2_000 },
    );

    expect(vi.getTimerCount()).toBe(0);
  });
});

// What the window lets go of when its list of connections drops one (SC1): what the two stores cached for the connection. The choice saved for it stays (a connection may come back, and the window's next start has it).
describe('forgetDropped', () => {
  type Listed = {
    readonly plugin: string;
    readonly key: string;
    readonly name: string;
    readonly unnamed?: true;
  };
  const north: Listed = { plugin: 'acme', key: 'north', name: 'north' };
  const south: Listed = { plugin: 'acme', key: 'south', name: 'south' };

  /** A list of connections the test changes: another array each time, as the window's store gives one when something in it changes. */
  function listing(first: readonly Listed[]) {
    let connections = first;
    const heard = new Set<() => void>();
    return {
      list: {
        getSnapshot: () => ({ connections }),
        subscribe: (listener: () => void) => {
          heard.add(listener);
          return () => {
            heard.delete(listener);
          };
        },
      },
      change: (next: readonly Listed[]) => {
        connections = next;
        for (const listener of [...heard]) {
          listener();
        }
      },
      listeners: () => heard.size,
    };
  }

  /** The two stores' `forget`, in the order they were asked. */
  function forgetting() {
    const calls: string[] = [];
    return {
      calls,
      scopes: {
        selection: {
          forget: (plugin: string, connection: string) =>
            calls.push(`selection ${plugin}/${connection}`),
        },
        values: {
          forget: (plugin: string, connection: string) =>
            calls.push(`values ${plugin}/${connection}`),
        },
      },
    };
  }

  it('lets go of a connection that leaves the list, in both stores, and once', () => {
    const host = listing([north, south]);
    const { calls, scopes } = forgetting();
    forgetDropped(host.list, scopes);

    host.change([north]);
    expect(calls).toEqual(['selection acme/south', 'values acme/south']);

    host.change([north]);
    host.change([{ ...north }]);
    expect(calls).toHaveLength(2);
  });

  it('lets go of nothing for a connection that stays, that is renamed, that has no name yet, or that is added', () => {
    const host = listing([north, south]);
    const { calls, scopes } = forgetting();
    forgetDropped(host.list, scopes);

    host.change([north, south]);
    host.change([{ ...north, name: 'North prod' }, south]);
    host.change([
      { ...north, unnamed: true },
      south,
      { plugin: 'acme', key: 'east', name: 'east' },
    ]);

    expect(calls).toEqual([]);
  });

  it('tells the same key of two plugins apart, and lets go of a connection each time it leaves', () => {
    const host = listing([north, { ...north, plugin: 'other' }, south]);
    const { calls, scopes } = forgetting();
    forgetDropped(host.list, scopes);

    host.change([north, south]);
    expect(calls).toEqual(['selection other/north', 'values other/north']);

    host.change([north]);
    host.change([north, south]);
    host.change([north]);
    expect(calls.slice(2)).toEqual([
      'selection acme/south',
      'values acme/south',
      'selection acme/south',
      'values acme/south',
    ]);
  });

  it('lets go of what was in the list when it began to follow it, not before: a list that was not read yet drops nothing', () => {
    const host = listing([]);
    const { calls, scopes } = forgetting();
    forgetDropped(host.list, scopes);

    host.change([north, south]);
    host.change([north]);

    expect(calls).toEqual(['selection acme/south', 'values acme/south']);
  });

  it('stops with the function it answers', () => {
    const host = listing([north, south]);
    const { calls, scopes } = forgetting();
    const stop = forgetDropped(host.list, scopes);
    stop();
    host.change([]);

    expect(calls).toEqual([]);
    expect(host.listeners()).toBe(0);
  });
});
