import { describe, expect, it, vi } from 'vitest';
import { takeAsk } from './needs/ask';
import { followNeeds } from './needsYou';
import type { Health, Target } from './types';

const of = (datasource: string, over: Partial<Health> = {}): Health => ({
  pluginId: 'alpha',
  connection: 'default',
  datasource,
  lastGood: 0,
  since: 0,
  class: '',
  stopped: [],
  unansweredSince: 0,
  ...over,
});
const down = (datasource: string, over: Partial<Health> = {}): Health =>
  of(datasource, { since: 5, class: 'unreachable', ...over });

/** The saved sources of each connection: a connection that is not named keeps none that can be listed. */
const SAVED: Readonly<Record<string, readonly string[]>> = {
  'alpha/default': ['a', 'b', 'c', 'd'],
};

/** A host whose health is answered when the test says, and told of when the test says. */
function host() {
  const reads: Array<(health: readonly Health[]) => void> = [];
  const listeners = new Set<() => void>();
  const list = vi.fn(async ({ plugin, connection }: Target) => {
    const ids = SAVED[`${plugin}/${connection}`];
    if (ids === undefined) {
      throw new Error('this connection keeps no sources');
    }

    return {
      datasources: ids.map((id) => ({
        id,
        name: id,
        type: 'metrics',
        credentialSlot: '',
        settings: [],
      })),
      droppedValues: 0,
    };
  });
  return {
    reads,
    listeners,
    list,
    change: () => {
      for (const listener of listeners) {
        listener();
      }
    },
    client: {
      list,
      // `alpha` keeps sources on its one connection; `gamma` keeps none.
      providers: async () => [
        {
          pluginId: 'alpha',
          name: 'Alpha',
          connections: [{ connection: 'default', name: 'Built in' }],
        },
      ],
      health: async () =>
        new Promise<readonly Health[]>((answer) => {
          reads.push(answer);
        }),
      onHealth: (listener: () => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
    },
  };
}

const settle = async () =>
  new Promise<void>((done) => {
    setTimeout(done, 0);
  });

describe('how many sources need the person', () => {
  it('counts the saved sources that fail, and none that works, was not read or only gives no answer: what the page lists', async () => {
    const { client, reads } = host();
    const told: number[] = [];
    followNeeds((count) => told.push(count), client);
    reads[0]?.([down('a'), down('b'), of('c', { lastGood: 5 }), of('d', { unansweredSince: 5 })]);
    await settle();

    expect(told).toEqual([2]);
  });

  it('counts nothing of what a connection itself reads and fails at, which is no source of the page', async () => {
    const { client, reads, list } = host();
    const told: number[] = [];
    followNeeds((count) => told.push(count), client);
    reads[0]?.([
      // A connection's own source has no datasource; one that the plugin names is in no list of saved sources.
      down('', { pluginId: 'gamma', connection: 'east' }),
      down('its-own', { pluginId: 'gamma', connection: 'east' }),
      down('gone'),
    ]);
    await settle();

    expect(told).toEqual([0]);
    expect(list.mock.calls.map(([target]) => target)).toEqual([
      { plugin: 'alpha', connection: 'default' },
    ]);
  });

  it('lists nothing while nothing fails', async () => {
    const { client, reads, list } = host();
    followNeeds(() => undefined, client);
    reads[0]?.([of('a', { lastGood: 5 })]);
    await settle();

    expect(list).not.toHaveBeenCalled();
  });

  it('gives what opens the first source that needs the person, and nothing where none does', async () => {
    const { client, reads, change } = host();
    const shows: Array<(() => void) | undefined> = [];
    followNeeds((_count, show) => shows.push(show), client);
    reads[0]?.([down('b')]);
    await settle();
    takeAsk();
    shows[0]?.();

    expect(takeAsk()).toEqual({
      kind: 'open',
      target: { plugin: 'alpha', connection: 'default' },
      id: 'b',
    });
    change();
    reads[1]?.([]);
    await settle();
    expect(shows[1]).toBeUndefined();
  });

  it('reads again when the host says that a health changed, and an answer that was overtaken is not told', async () => {
    const { client, reads, change } = host();
    const told: number[] = [];
    followNeeds((count) => told.push(count), client);
    change();
    reads[1]?.([]);
    await settle();
    reads[0]?.([down('a')]);
    await settle();

    expect(told).toEqual([0]);
  });

  const busy = () =>
    new Error(
      JSON.stringify({
        type: 'about:blank',
        code: 'UNAVAILABLE',
        title: 'Unavailable',
        status: 503,
        detail: 'Another operation on this connection is running.',
      }),
    );
  const kept = async () => ({
    datasources: [{ id: 'a', name: 'a', type: 'metrics', credentialSlot: '', settings: [] }],
    droppedValues: 0,
  });

  it('asks a busy connection again, as when every window lists the same one at once', async () => {
    const { client, reads, list } = host();
    list.mockRejectedValueOnce(busy()).mockRejectedValueOnce(busy());
    const told: number[] = [];
    followNeeds((count) => told.push(count), client, [0, 0, 0]);
    reads[0]?.([down('a')]);
    await vi.waitFor(() => {
      expect(told).toEqual([1]);
    });
    expect(list).toHaveBeenCalledTimes(3);
  });

  it('never takes a list that fails for one with no source: what was said stands, and a source listed before is still counted', async () => {
    const { client, reads, list, change } = host();
    list.mockImplementation(async () => {
      throw new Error('the host did not answer');
    });
    const told: number[] = [];
    followNeeds((count) => told.push(count), client, []);
    reads[0]?.([down('a')]);
    await settle();
    expect(told).toEqual([]);

    list.mockImplementation(kept);
    change();
    reads[1]?.([down('a')]);
    await settle();
    list.mockImplementation(async () => {
      throw busy();
    });
    change();
    reads[2]?.([down('a')]);
    await settle();

    expect(told).toEqual([1, 1]);
  });

  it('stops following, and tells nothing of a read that was still running', async () => {
    const { client, reads, listeners } = host();
    const told: number[] = [];
    followNeeds((count) => told.push(count), client)();
    reads[0]?.([down('a')]);
    await settle();

    expect(listeners.size).toBe(0);
    expect(told).toEqual([]);
  });
});
