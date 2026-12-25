import { describe, expect, it } from 'vitest';
import { followNeeds } from './needsYou';
import type { Health } from './types';

const of = (datasource: string, over: Partial<Health> = {}): Health => ({ pluginId: 'alpha', connection: 'default', datasource, lastGood: 0, since: 0, class: '', stopped: [], unansweredSince: 0, ...over });

/** A host whose health is answered when the test says, and told of when the test says. */
function host() {
  const reads: Array<(health: readonly Health[]) => void> = [];
  const listeners = new Set<() => void>();
  return {
    reads,
    listeners,
    change: () => {
      for (const listener of listeners) {
        listener();
      }
    },
    client: {
      health: async () => new Promise<readonly Health[]>((answer) => {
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

const settle = async () => new Promise<void>((done) => {
  setTimeout(done, 0);
});

describe('how many sources need the person', () => {
  it('counts the sources that fail or give no answer, and none that works or was not read', async () => {
    const { client, reads } = host();
    const told: number[] = [];
    followNeeds((count) => told.push(count), client);
    reads[0]?.([of('a', { since: 5, class: 'unreachable' }), of('b', { unansweredSince: 5 }), of('c', { lastGood: 5 }), of('d')]);
    await settle();

    expect(told).toEqual([2]);
  });

  it('reads again when the host says that a health changed, and an answer that was overtaken is not told', async () => {
    const { client, reads, change } = host();
    const told: number[] = [];
    followNeeds((count) => told.push(count), client);
    change();
    reads[1]?.([]);
    await settle();
    reads[0]?.([of('a', { since: 5 })]);
    await settle();

    expect(told).toEqual([0]);
  });

  it('stops following, and tells nothing of a read that was still running', async () => {
    const { client, reads, listeners } = host();
    const told: number[] = [];
    followNeeds((count) => told.push(count), client)();
    reads[0]?.([of('a', { since: 5 })]);
    await settle();

    expect(listeners.size).toBe(0);
    expect(told).toEqual([]);
  });
});
