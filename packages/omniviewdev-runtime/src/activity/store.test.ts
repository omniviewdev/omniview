import { describe, expect, it, vi } from 'vitest';
import { ActivityStore, connectActivityStore } from './store';
import type { ActivityRecord, ActivityChange, ActivitySnapshot } from './types';

function record(
  id: string,
  revision: number,
  state: 'running' | 'succeeded' = 'running',
): ActivityRecord {
  return {
    id,
    revision,
    kind: 'task',
    severity: 'info',
    source: {},
    createdAt: '2026-11-03T00:00:00Z',
    updatedAt: '2026-11-03T00:00:00Z',
    presentation: { title: id },
    task: { state, cancellation: 'available' },
    visibility: { collapsed: false, toastDismissed: false, read: false },
  };
}

describe('revisioned activity read model', () => {
  it('merges hydration without rolling back newer records or removals', () => {
    const store = new ActivityStore();
    store.applyChange({
      revision: 7,
      records: [record('task', 6, 'succeeded')],
      removedIds: ['removed'],
    });
    store.applySnapshot({ revision: 5, records: [record('task', 5), record('removed', 4)] });
    expect(store.getSnapshot().records.map((item) => [item.id, item.revision])).toEqual([
      ['task', 6],
    ]);
    store.applyChange({ revision: 3, records: [record('stale', 3)] });
    store.applyChange({ revision: 6, records: [record('removed', 6)] });
    expect(store.getSnapshot().records.map((item) => item.id)).toEqual(['task']);
  });

  it.each(['change', 'snapshot'] as const)('keeps host attribution when a %s races with tracked receipts', (source) => {
    const store = new ActivityStore();
    const receipt = record('action', 1);
    const actor = { kind: 'you' } as const;
    const observation = { revision: 1, records: [{ ...receipt, actor }] };
    store.applyRecord(receipt);
    if (source === 'change') store.applyChange(observation);
    else store.applySnapshot(observation);
    expect(store.getSnapshot().records).toEqual(observation.records);

    const finished = record('action', 2, 'succeeded');
    store.applyRecord(finished);
    expect(store.getSnapshot().records).toEqual([{ ...finished, actor }]);
  });

  it('takes the actor but not the old state from an observation that follows a newer receipt', () => {
    const store = new ActivityStore();
    const finished = record('action', 2, 'succeeded');
    const actor = { kind: 'you' } as const;
    store.applyRecord(finished);
    store.applyChange({ revision: 1, records: [{ ...record('action', 1), actor }] });
    expect(store.getSnapshot().records).toEqual([{ ...finished, actor }]);
  });

  it('publishes one coherent view for a batch with both records and removals', () => {
    const store = new ActivityStore();
    store.applyRecord(record('removed', 1));
    const views: string[][] = [];
    store.subscribe(() => views.push(store.getSnapshot().records.map((item) => item.id)));

    store.applyChange({
      revision: 6,
      records: [record('first', 4), record('second', 5), record('removed', 6)],
      removedIds: ['removed'],
    });

    expect(views).toEqual([['first', 'second']]);
  });

  it('does not revive records absent from a snapshot when a later batch overlaps it', () => {
    const store = new ActivityStore();
    store.applySnapshot({ revision: 5, records: [] });
    store.applyChange({
      revision: 7,
      records: [record('before', 4), record('at', 5), record('after', 7)],
    });
    expect(store.getSnapshot().records.map((item) => item.id)).toEqual(['after']);
  });

  it('treats snapshot absence as a tombstone and never replays stale snapshots', () => {
    const store = new ActivityStore();
    store.applyRecord(record('gone', 2));
    store.applySnapshot({ revision: 5, records: [] });
    store.applySnapshot({ revision: 3, records: [record('gone', 2)] });
    store.applyChange({ revision: 4, records: [record('gone', 4)] });
    expect(store.getSnapshot().records).toEqual([]);
  });

  it('accepts independent out-of-order records without losing newer updates or removals', () => {
    const store = new ActivityStore();
    store.applyChange({
      revision: 9,
      records: [record('new', 8, 'succeeded'), record('latest', 9)],
      removedIds: ['gone'],
    });
    store.applyChange({
      revision: 7,
      records: [record('gone', 5), record('new', 6), record('other', 7)],
      removedIds: ['latest'],
    });
    expect(store.getSnapshot().records.map((item) => [item.id, item.revision])).toEqual([
      ['latest', 9],
      ['new', 8],
      ['other', 7],
    ]);
  });

  it('keeps every displayed active row pinned after completion until center closes', () => {
    const store = new ActivityStore();
    store.openNotifications('active');
    store.applyRecord(record('late', 1));
    store.applyRecord(record('late', 2, 'succeeded'));
    expect(store.getSnapshot().pinnedIds.has('late')).toBe(true);
    store.closeNotifications();
    expect(store.getSnapshot().pinnedIds.size).toBe(0);
  });

  it('registers listener before arming and reconciles events racing the Attach response', async () => {
    const store = new ActivityStore();
    const order: string[] = [];
    let listener!: (change: ActivityChange) => void;
    const attachment = Promise.withResolvers<ActivitySnapshot>();
    const stop = vi.fn();
    const client = {
      subscribe: vi.fn().mockResolvedValue({ id: 'view', snapshot: { revision: 0, records: [] } }),
      listen: (_id: string, apply: (change: ActivityChange) => void) => {
        order.push('listen');
        listener = apply;
        return stop;
      },
      attach: vi.fn().mockImplementation(() => {
        order.push('attach');
        return attachment.promise;
      }),
      unsubscribe: vi.fn().mockResolvedValue(undefined),
    };
    const controller = new AbortController();
    const connection = connectActivityStore(store, client, controller.signal);
    await Promise.resolve();
    listener({
      revision: 4,
      records: [record('task', 3, 'succeeded'), record('other', 4)],
      removedIds: ['removed'],
    });
    attachment.resolve({ revision: 2, records: [record('removed', 1), record('task', 2)] });
    await connection;
    expect(order).toEqual(['listen', 'attach']);
    expect(store.getSnapshot().records.map((item) => [item.id, item.task?.state])).toEqual([
      ['other', 'running'],
      ['task', 'succeeded'],
    ]);
    controller.abort();
    expect(stop).toHaveBeenCalledOnce();
    expect(client.unsubscribe).toHaveBeenCalledWith('view');
  });
});
