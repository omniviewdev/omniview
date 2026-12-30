import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { createActivityFeed } from '../../../shell/panel/activity';
import { createOperations } from '../../../shell/panel/operations';
import * as homeModel from './homeModel';
import { putAway } from './putAway';
import { followNeeds } from './followNeeds';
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
