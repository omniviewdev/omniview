import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { createActivityFeed } from '../../../shell/panel/activity';
import { createOperations } from '../../../shell/panel/operations';
import * as homeModel from './homeModel';
import { putAway } from './putAway';
import { followNeeds } from './followNeeds';
import type { LoadFailure } from '../../loader/failure';
import {
  connection,
  connectionStore,
  hostConnections,
  pluginSource,
  readyEntry,
} from './homeTesting';

const done = async (): Promise<undefined> => Promise.resolve(undefined);

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
  window.localStorage.clear();
});

it('counts what Home says that needs the person, once for all that changes at once, until it is stopped', () => {
  const host = hostConnections(connectionStore([connection('acme', 'a', 'one', 'failed')]));
  const operations = createOperations({
    feed: createActivityFeed({ cancel: done, markRead: done, clear: done, restore: done }).feed,
    resolve: { plugin: (id) => ({ id: id ?? 'host', name: 'Acme' }), connection: () => undefined },
  });
  const tell = vi.fn<(count: number) => void>();
  const stop = followNeeds(pluginSource([readyEntry('acme', 'Acme')]), host, operations)(tell);
  vi.runAllTimers();
  expect(tell.mock.calls).toEqual([[1]]);
  const states = (...of: ReadonlyArray<'failed' | 'connected' | 'forbidden'>) => {
    host.store.set({
      connections: of.map((state, at) => connection('acme', `c${String(at)}`, 'n', state)),
    });
  };

  states('failed', 'forbidden');
  states('connected', 'connected');
  states('failed', 'forbidden', 'connected');
  vi.runAllTimers();
  expect(tell.mock.calls).toEqual([[1], [2]]);
  // What it counts and nothing else is read again.
  const made = vi.spyOn(host.organization, 'getSnapshot');
  const looked = vi.spyOn(homeModel, 'homeModelOf');
  host.store.set({ failed: true });
  vi.runAllTimers();
  expect(made).toHaveBeenCalled();
  expect(looked).not.toHaveBeenCalled();
  putAway.add(
    [{ of: 'failed:["acme","c0"]', as: JSON.stringify(['failed', null, null]) }],
    () => true,
  );
  vi.runAllTimers();
  expect(tell.mock.calls).toEqual([[1], [2], [1]]);
  stop();
  states('connected');
  vi.runAllTimers();
  expect(tell).toHaveBeenCalledTimes(3);
});

it('tells of a plugin that fails again however soon after it was started again, though its line was put away', () => {
  const operations = createOperations({
    feed: createActivityFeed({ cancel: done, markRead: done, clear: done, restore: done }).feed,
    resolve: { plugin: (id) => ({ id: id ?? 'host', name: 'Beta' }), connection: () => undefined },
  });
  const broken: LoadFailure = { kind: 'broken', message: '', detail: '' };
  const again: LoadFailure = { kind: 'unloaded', cause: 'reloaded', message: '' };
  const beta = (failure: LoadFailure) => [
    { id: 'beta', name: 'Beta', phase: 'failed', failure } as const,
  ];
  const plugins = pluginSource(beta(broken));
  const tell = vi.fn<(count: number) => void>();
  const stop = followNeeds(plugins, undefined, operations)(tell);
  vi.runAllTimers();
  putAway.add([{ of: 'load:beta', as: '', here: true }], () => true);
  vi.runAllTimers();
  expect(tell.mock.calls).toEqual([[1], [0]]);
  plugins.set(beta(again));
  plugins.set(beta(broken));
  vi.runAllTimers();
  expect(tell.mock.calls).toEqual([[1], [0], [1]]);
  // Put away while it starts, it goes at once, and the failure after that is another one.
  plugins.set(beta(again));
  vi.runAllTimers();
  putAway.add([{ of: 'load:beta', as: '', here: true }], () => true);
  vi.runAllTimers();
  expect(tell.mock.calls.slice(3)).toEqual([[0]]);
  plugins.set(beta(broken));
  vi.runAllTimers();
  expect(tell.mock.calls.slice(4)).toEqual([[1]]);
  stop();
});

it('counts what waits on the Credentials page, and hears when it changes', () => {
  const operations = createOperations({
    feed: createActivityFeed({ cancel: done, markRead: done, clear: done, restore: done }).feed,
    resolve: { plugin: (id) => ({ id: id ?? 'host', name: 'Acme' }), connection: () => undefined },
  });
  let badge: { readonly count: number; readonly label: string } | undefined;
  const listeners = new Set<() => void>();
  const host = {
    ...hostConnections(connectionStore([])),
    credentials: {
      getSnapshot: () => badge,
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      },
    },
  };
  const tell = vi.fn<(count: number) => void>();
  const stop = followNeeds(pluginSource([]), host, operations)(tell);
  vi.runAllTimers();
  expect(tell).not.toHaveBeenCalled();
  badge = { count: 1, label: '1 needs your action' };
  for (const listener of listeners) {
    listener();
  }

  vi.runAllTimers();
  expect(tell.mock.calls).toEqual([[1]]);
  stop();
  expect(listeners.size).toBe(0);
});
