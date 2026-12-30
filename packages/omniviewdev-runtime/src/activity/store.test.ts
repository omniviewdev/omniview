import { describe, expect, it, vi } from 'vitest';
import { ActivityStore, connectActivityStore, isActiveTask } from './store';
import type { ActivityAction, ActivityRecord, ActivityChange, ActivitySnapshot } from './types';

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

function streamingAttempt(attempt: 1 | 2) {
  const receipt: ActivityRecord = {
    ...record(`stream-${attempt}`, 2),
    source: { pluginID: 'alpha', connectionID: 'cluster' },
    action: {
      id: 'refresh',
      label: 'Refresh',
      streaming: true,
      effect: 'write',
      scope: 'type',
      digest: 'a'.repeat(64),
    },
    task: { state: 'starting', cancellation: 'unsupported' },
  };
  const projected: ActivityRecord = {
    ...receipt,
    actor: { kind: 'you' },
    retryRootId: 'stream-1',
    attempt,
    typeTarget: { provider: 'alpha', authority: 'authority', type: 'pod', scope: [] },
    task: { state: 'starting', cancellation: 'available', cancelEffect: 'stop' },
  };
  return { receipt, projected };
}

describe('revisioned activity read model', () => {
  it('takes the lender of a run, which is told after the run began at the same revision', () => {
    const store = new ActivityStore();
    const lender = { pluginID: 'beta', connectionID: 'north' };
    store.applySnapshot({ revision: 2, records: [record('lent', 2)] });
    store.applyChange({ revision: 2, records: [{ ...record('lent', 2), lender }] });
    expect(store.getSnapshot().records[0]?.lender).toEqual(lender);
  });

  it('takes a newer run of the same record revision, and never an older one', () => {
    const store = new ActivityStore();
    const at = (revision: number): ActivityRecord => ({
      ...record('import', 2),
      run: { revision },
    });
    const run = () => store.getSnapshot().records[0]?.run?.revision;
    store.applySnapshot({ revision: 2, records: [at(5)] });
    store.applyChange({ revision: 2, records: [at(6)] });
    expect(run()).toBe(6);
    store.applySnapshot({ revision: 2, records: [at(5)] });
    expect(run()).toBe(6);
  });

  it.each(['event before hydration', 'event after hydration'] as const)(
    'permanently withdraws same-revision alert fixes (%s)',
    (order) => {
      const store = new ActivityStore();
      const route = { connection: 'cluster' };
      const reference = {
        address: { provider: 'alpha', authority: 'authority', type: 'pod', scope: [], id: 'item' },
      };
      const open: ActivityAction = {
        id: 'open',
        kind: 'navigate-resource',
        label: 'Open',
        target: { pluginID: 'alpha', targetId: 'pod', representation: 'default', route, reference },
      };
      const fix: ActivityAction = {
        id: 'fix',
        kind: 'resource-action',
        label: 'Fix',
        intent: {
          pluginID: 'alpha',
          request: { action: 'restart', route, reference, input: { kind: 'null' } },
        },
      };
      const original: ActivityRecord = {
        ...record('alert', 2),
        kind: 'alert',
        alert: { state: 'firing', key: 'pressure', occurrences: 1 },
        presentation: { title: 'Pressure', actions: [open, fix] },
      };
      delete original.task;
      const redacted = { ...original, presentation: { title: 'Pressure', actions: [open] } };
      const snapshot = { revision: 5, records: [original] };
      if (order === 'event after hydration') store.applySnapshot(snapshot);
      store.applyChange({ revision: 5, records: [redacted] });

      // A preceding Attach or snapshot response with the same durable
      // revision cannot regrant authority.
      store.applySnapshot(snapshot);
      store.applyChange(snapshot);
      expect(store.getSnapshot().records).toEqual([redacted]);

      const refreshed: ActivityRecord = {
        ...original,
        revision: 6,
        alert: { state: 'firing', key: 'pressure', occurrences: 2 },
      };
      store.applyChange({ revision: 6, records: [refreshed] });
      store.applyChange({ revision: 5, records: [redacted] });
      expect(store.getSnapshot().records).toEqual([refreshed]);
    },
  );

  it.each(['change', 'snapshot'] as const)(
    'fills retry metadata from an equal-revision host %s',
    (frame) => {
      const store = new ActivityStore();
      const receipt: ActivityRecord = {
        ...record('attempt', 3),
        task: { state: 'failed', cancellation: 'unsupported' },
      };
      const projected: ActivityRecord = {
        ...receipt,
        actor: { kind: 'you' },
        retryRootId: 'root',
        attempt: 2,
        retryEligible: true,
        typeTarget: { provider: 'alpha', authority: 'authority', type: 'pod', scope: [] },
      };
      const observation = { revision: 3, records: [projected] };
      store.applyRecord(receipt);
      if (frame === 'change') store.applyChange(observation);
      else store.applySnapshot(observation);
      expect(store.getSnapshot().records).toEqual([projected]);
    },
  );

  it('does not restore a scoped batch Cancel from an equal-revision change', () => {
    const store = new ActivityStore();
    const receipt = record('batch', 2);
    const projected: ActivityRecord = {
      ...receipt,
      batchSize: 2,
      task: { state: 'running', cancellation: 'unsupported' },
    };
    store.applyRecord(receipt);
    store.applySnapshot({ revision: 2, records: [projected] });
    store.applyChange({ revision: 2, records: [{ ...receipt, batchSize: 2 }] });
    expect(store.getSnapshot().records).toEqual([projected]);
  });

  it.each([1, 2] as const)(
    'exposes Stop when the host projects streaming attempt %i at its receipt revision',
    (attempt) => {
      const store = new ActivityStore();
      const { receipt, projected } = streamingAttempt(attempt);
      store.applyRecord(receipt);
      expect(store.getSnapshot().records).toEqual([receipt]);

      store.applyChange({ revision: projected.revision, records: [projected] });
      expect(store.getSnapshot().records).toEqual([projected]);

      store.applyRecord(receipt);
      expect(store.getSnapshot().records).toEqual([projected]);
    },
  );

  describe.each<{ kind: string; available: ActivityRecord }>([
    {
      kind: 'batch',
      available: {
        ...record('batch', 2),
        batchSize: 3,
        task: { state: 'running', cancellation: 'available', cancelEffect: 'stop' },
      },
    },
    { kind: 'streaming attempt', available: streamingAttempt(1).projected },
    { kind: 'streaming retry', available: streamingAttempt(2).projected },
  ])('$kind cancellation', ({ available }) => {
    it.each(['available', 'unsupported'] as const)(
      'reconciles the rebound caller’s %s projection with late frames',
      (cancellation) => {
        const store = new ActivityStore();
        const unsupported: ActivityRecord = {
          ...available,
          task: { state: available.task!.state, cancellation: 'unsupported' },
        };
        const before = cancellation === 'available' ? unsupported : available;
        const after = cancellation === 'available' ? available : unsupported;
        const oldSnapshot = store.captureSnapshot();
        store.applyChange({ revision: 3, records: [before] });
        expect(store.getSnapshot().records).toEqual([before]);

        const reboundSnapshot = store.captureSnapshot();
        reboundSnapshot({ revision: 3, records: [after] });
        expect(store.getSnapshot().records).toEqual([after]);

        oldSnapshot({ revision: 3, records: [before] });
        expect(store.getSnapshot().records).toEqual([after]);
        store.applyChange({ revision: 3, records: [before] });
        if (available.action?.streaming && cancellation === 'available') {
          expect(store.getSnapshot().records).toEqual([unsupported]);
          store.applySnapshot({ revision: 3, records: [available] });
        }
        expect(store.getSnapshot().records).toEqual([after]);
        store.applyRecord(before);
        expect(store.getSnapshot().records).toEqual([after]);

        const finished: ActivityRecord = {
          ...after,
          revision: 4,
          task: { state: 'succeeded', cancellation: 'unsupported' },
        };
        store.applyChange({ revision: 4, records: [finished] });
        expect(store.getSnapshot().records).toEqual([finished]);
      },
    );
  });

  it.each(['before Ready', 'after Ready'] as const)(
    'keeps the Ready Stop grant when Attach arrives %s',
    (order) => {
      const store = new ActivityStore();
      const { receipt, projected } = streamingAttempt(1);
      const ready: ActivityRecord = {
        ...projected,
        revision: 3,
        task: { state: 'running', cancellation: 'available', cancelEffect: 'stop' },
      };
      const attach = store.captureSnapshot();
      const starting = { revision: 2, records: [{ ...projected, task: receipt.task }] };
      if (order === 'before Ready') attach(starting);
      store.applyChange({ revision: ready.revision, records: [ready] });
      if (order === 'after Ready') attach(starting);
      expect(store.getSnapshot().records).toEqual([ready]);
    },
  );

  it.each(['snapshot', 'change'] as const)(
    'accepts a caller denial from a %s despite newer durable hydration',
    (source) => {
      const store = new ActivityStore();
      const { receipt, projected } = streamingAttempt(1);
      store.applyChange({ revision: projected.revision, records: [projected] });
      const formerCaller = store.captureSnapshot();
      const replacementCaller = store.captureSnapshot();
      const newer: ActivityRecord = {
        ...projected,
        revision: 3,
        presentation: { ...projected.presentation, message: 'Still working' },
      };
      formerCaller({ revision: 4, records: [newer] });
      expect(store.getSnapshot().records).toEqual([newer]);

      const withdrawn = { ...newer, task: receipt.task };
      replacementCaller({
        revision: projected.revision,
        records: [source === 'snapshot' ? { ...projected, task: receipt.task } : projected],
      });
      if (source === 'change') {
        expect(store.getSnapshot().records).toEqual([newer]);
        store.applyChange({ revision: withdrawn.revision, records: [withdrawn] });
      }
      expect(store.getSnapshot().records).toEqual([withdrawn]);
    },
  );

  it('keeps an equal-revision Stop withdrawal until a read requested after the denial offers Stop', () => {
    const store = new ActivityStore();
    const { receipt, projected } = streamingAttempt(1);
    const offer = { revision: projected.revision, records: [projected] };
    store.applySnapshot(offer);
    const obsolete = store.captureSnapshot();
    const current = store.captureSnapshot();
    const withdrawn = { ...projected, task: receipt.task };
    store.applyChange({ revision: projected.revision, records: [withdrawn] });
    expect(store.getSnapshot().records).toEqual([withdrawn]);

    store.applyChange(offer);
    obsolete(offer);
    expect(store.getSnapshot().records).toEqual([withdrawn]);

    current(offer);
    expect(store.getSnapshot().records).toEqual([withdrawn]);

    const fresh = store.captureSnapshot();
    fresh(offer);
    expect(store.getSnapshot().records).toEqual([projected]);
  });

  it.each(['before', 'after'] as const)(
    'does not regrant batch Cancel from a newer receipt delivered %s caller denial',
    (order) => {
      const store = new ActivityStore();
      const granted: ActivityRecord = {
        ...record('batch', 2),
        batchSize: 2,
        task: { state: 'running', cancellation: 'available', cancelEffect: 'stop' },
      };
      store.applySnapshot({ revision: granted.revision, records: [granted] });
      const updated = {
        ...granted,
        revision: 4,
        visibility: { ...granted.visibility, read: true },
      };
      const denied: ActivityRecord = {
        ...granted,
        revision: 3,
        task: { state: 'running', cancellation: 'unsupported' },
      };
      const snapshot = store.captureSnapshot();
      if (order === 'before') {
        store.applyRecord(updated);
        expect(store.getSnapshot().records).toEqual([updated]);
      }
      snapshot({ revision: denied.revision, records: [denied] });
      if (order === 'after') store.applyRecord(updated);
      expect(store.getSnapshot().records).toEqual([{ ...updated, task: denied.task }]);
    },
  );

  it.each([1, 2] as const)(
    'shows a pending Stop only to the current owner of streaming attempt %i',
    (attempt) => {
      const store = new ActivityStore();
      const { receipt, projected } = streamingAttempt(attempt);
      store.applyChange({ revision: projected.revision, records: [projected] });

      const requested: ActivityRecord = {
        ...projected,
        revision: 3,
        task: { state: 'running', cancellation: 'requested', cancelEffect: 'stop' },
      };
      store.applyRecord(requested);
      expect(store.getSnapshot().records).toEqual([requested]);

      const progress: ActivityRecord = {
        ...receipt,
        revision: 4,
        presentation: {
          ...receipt.presentation,
          progress: { kind: 'indeterminate', message: 'Finishing work' },
        },
        task: { state: 'running', cancellation: 'unsupported' },
      };
      store.applyRecord(progress);
      const ownerView: ActivityRecord = {
        ...requested,
        revision: progress.revision,
        presentation: progress.presentation,
      };
      expect(store.getSnapshot().records).toEqual([ownerView]);

      const oldSnapshot = store.captureSnapshot();
      const reboundSnapshot = store.captureSnapshot();
      const viewerView: ActivityRecord = { ...ownerView, task: progress.task };
      reboundSnapshot({ revision: progress.revision, records: [viewerView] });
      expect(store.getSnapshot().records).toEqual([viewerView]);

      oldSnapshot({ revision: progress.revision, records: [ownerView] });
      expect(store.getSnapshot().records).toEqual([viewerView]);
      store.applyChange({ revision: progress.revision, records: [ownerView] });
      expect(store.getSnapshot().records).toEqual([viewerView]);

      const laterProgress = {
        ...progress,
        revision: 5,
        presentation: { ...progress.presentation, message: 'Waiting for provider' },
      };
      store.applyRecord(laterProgress);
      expect(store.getSnapshot().records).toEqual([
        {
          ...viewerView,
          revision: laterProgress.revision,
          presentation: laterProgress.presentation,
        },
      ]);

      const terminal: ActivityRecord = {
        ...laterProgress,
        revision: 6,
        task: { state: 'succeeded', cancellation: 'unsupported' },
      };
      store.applyRecord(terminal);
      expect(store.getSnapshot().records).toEqual([
        {
          ...viewerView,
          revision: terminal.revision,
          presentation: terminal.presentation,
          task: terminal.task,
        },
      ]);
      store.applyChange({ revision: ownerView.revision, records: [ownerView] });
      expect(store.getSnapshot().records[0]?.task).toEqual(terminal.task);
    },
  );

  it('keeps legacy task cancellation from ordinary receipts', () => {
    const store = new ActivityStore();
    const legacy: ActivityRecord = {
      ...record('legacy', 1),
      task: { state: 'running', cancellation: 'available', cancelEffect: 'stop' },
    };
    const requested: ActivityRecord = {
      ...legacy,
      revision: 2,
      task: { state: 'running', cancellation: 'requested', cancelEffect: 'stop' },
    };
    store.applyRecord(legacy);
    expect(store.getSnapshot().records[0]?.task).toEqual(legacy.task);
    store.applyRecord(requested);
    expect(store.getSnapshot().records[0]?.task).toEqual(requested.task);
  });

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

  it.each(['change', 'snapshot'] as const)(
    'keeps host attribution when a %s races with tracked receipts',
    (source) => {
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
    },
  );

  it('takes the actor but not the old state from an observation that follows a newer receipt', () => {
    const store = new ActivityStore();
    const finished = record('action', 2, 'succeeded');
    const actor = { kind: 'you' } as const;
    store.applyRecord(finished);
    store.applyChange({ revision: 1, records: [{ ...record('action', 1), actor }] });
    expect(store.getSnapshot().records).toEqual([{ ...finished, actor }]);
  });

  it('keeps the grant and origin across a newer receipt and a label-free change', () => {
    const store = new ActivityStore();
    const actor = { kind: 'automation', sessionLabel: 'grant-00' } as const;
    const origin = {
      kind: 'fix',
      checkID: 'fixture-check',
      checkVersion: '1',
      findingID: 'issue',
      fixID: 'repair',
    } as const;
    store.applyRecord(record('repair', 2));
    store.applySnapshot({ revision: 1, records: [{ ...record('repair', 1), actor, origin }] });
    expect(store.getSnapshot().records).toEqual([{ ...record('repair', 2), actor, origin }]);
    store.applyRecord(record('repair', 3));
    store.applyChange({
      revision: 4,
      records: [{ ...record('repair', 4, 'succeeded'), actor: { kind: 'automation' }, origin }],
    });
    expect(store.getSnapshot().records).toEqual([
      { ...record('repair', 4, 'succeeded'), actor, origin },
    ]);
  });

  it('keeps the label of an agent session that a snapshot gave when a change arrives without it', () => {
    const store = new ActivityStore();
    store.applySnapshot({
      revision: 1,
      records: [{ ...record('agent-task', 1), actor: { kind: 'agent', sessionLabel: '1234abcd' } }],
    });

    store.applyChange({
      revision: 2,
      records: [{ ...record('agent-task', 2, 'succeeded'), actor: { kind: 'agent' } }],
    });

    expect(store.getSnapshot().records.map((item) => [item.revision, item.actor])).toEqual([
      [2, { kind: 'agent', sessionLabel: '1234abcd' }],
    ]);
  });

  it('takes the label of an agent session from a snapshot at the revision of a record that came without one', () => {
    const store = new ActivityStore();
    store.applyChange({
      revision: 3,
      records: [{ ...record('agent-task', 3), actor: { kind: 'agent' } }],
    });
    expect(store.getSnapshot().records[0]?.actor).toEqual({ kind: 'agent' });

    store.applySnapshot({
      revision: 3,
      records: [{ ...record('agent-task', 3), actor: { kind: 'agent', sessionLabel: '1234abcd' } }],
    });

    expect(store.getSnapshot().records[0]?.actor).toEqual({
      kind: 'agent',
      sessionLabel: '1234abcd',
    });
  });

  it('shows no label for a session that no frame gave one for', () => {
    const store = new ActivityStore();
    store.applySnapshot({
      revision: 1,
      records: [{ ...record('agent-task', 1), actor: { kind: 'agent' } }],
    });
    store.applyChange({
      revision: 2,
      records: [{ ...record('agent-task', 2, 'succeeded'), actor: { kind: 'agent' } }],
    });
    store.applyChange({
      revision: 3,
      records: [{ ...record('other-task', 3), actor: { kind: 'agent', sessionLabel: '1234abcd' } }],
    });

    expect(store.getSnapshot().records.map((item) => [item.id, item.actor])).toEqual([
      ['agent-task', { kind: 'agent' }],
      ['other-task', { kind: 'agent', sessionLabel: '1234abcd' }],
    ]);
  });

  it('keeps the order and the untouched records through changes, additions, removals and a later creation time', () => {
    const store = new ActivityStore();
    const at = (id: string, revision: number, second: number): ActivityRecord => ({
      ...record(id, revision),
      createdAt: `2026-11-03T00:00:0${second}Z`,
    });
    store.applySnapshot({
      revision: 5,
      records: [at('a', 1, 1), at('c', 2, 3), at('b', 3, 3), at('d', 4, 5)],
    });
    const before = store.getSnapshot().records;
    expect(before.map((item) => item.id)).toEqual(['d', 'b', 'c', 'a']);

    store.applyChange({
      revision: 8,
      records: [at('c', 6, 3), at('e', 7, 4), at('a', 8, 6)],
      removedIds: ['b'],
    });
    const after = store.getSnapshot().records;
    expect(after.map((item) => [item.id, item.revision])).toEqual([
      ['a', 8],
      ['d', 4],
      ['e', 7],
      ['c', 6],
    ]);
    expect(after[1]).toBe(before[0]);
    expect(before.map((item) => item.id)).toEqual(['d', 'b', 'c', 'a']);
  });

  it.each(['snapshot', 'change', 'receipt'] as const)(
    'reads a state of a newer host in a %s as unknown',
    (frame) => {
      const store = new ActivityStore();
      const task = record('task', 1);
      // A newer host is not bound by this window's types.
      const queued = {
        ...task,
        task: { ...task.task!, state: 'queued' },
      } as unknown as ActivityRecord;
      const alert = {
        ...record('alert', 2),
        kind: 'alert',
        task: undefined,
        alert: { key: 'pressure', state: 'muted', occurrences: 1 },
      } as unknown as ActivityRecord;
      if (frame === 'snapshot') store.applySnapshot({ revision: 2, records: [queued, alert] });
      else if (frame === 'change') store.applyChange({ revision: 2, records: [queued, alert] });
      else [queued, alert].forEach(store.applyRecord);

      const states = () =>
        store.getSnapshot().records.map((item) => item.task?.state ?? item.alert?.state);
      expect(states()).toEqual(['unknown', 'unknown']);
      expect(store.getSnapshot().records.filter(isActiveTask)).toEqual([]);

      store.applyChange({ revision: 3, records: [record('task', 3)] });
      expect(states()).toEqual(['unknown', 'running']);
    },
  );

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

describe('the texts of messages that a call did not bring', () => {
  const told = (revision: number, title: string, id = 'told'): ActivityRecord => ({
    ...record(id, revision),
    kind: 'message',
    task: undefined,
    presentation: { title },
  });
  const connected = async (attachText: () => Promise<ActivitySnapshot>) => {
    const store = new ActivityStore();
    let change = (_: ActivityChange): void => undefined;
    const asked = vi.fn(attachText);
    const bare = { revision: 1, records: [told(1, '')] };
    await connectActivityStore(
      store,
      {
        subscribe: vi.fn().mockResolvedValue({ id: 'view', snapshot: bare }),
        listen: vi.fn((_id: string, apply: (next: ActivityChange) => void) => {
          change = apply;
          return vi.fn();
        }),
        attach: vi.fn().mockResolvedValue(bare),
        attachText: asked,
        unsubscribe: vi.fn().mockResolvedValue(undefined),
      },
      new AbortController().signal,
    );
    const settled = async () => {
      for (let turn = 0; turn < 5; turn += 1) await Promise.resolve();
    };
    return {
      store,
      asked,
      push: async (next: ActivityChange) => {
        change(next);
        await settled();
      },
      open: async () => {
        store.readTexts();
        await settled();
      },
      titles: () => store.getSnapshot().records.map(({ presentation }) => presentation.title),
    };
  };

  it('are asked for again at the next change, and then no more', async () => {
    const f = await connected(async () => ({
      revision: 2,
      records: [told(1, 'Feed closed'), told(2, 'Sync failed', 'next')],
    }));
    expect([f.asked.mock.calls, f.titles()]).toEqual([[], ['']]);
    await f.push({ revision: 2, records: [told(2, '', 'next')] });
    expect(f.titles().sort()).toEqual(['Feed closed', 'Sync failed']);
    await f.push({ revision: 3, records: [told(3, 'With its text', 'last')] });
    await f.open();
    expect(f.asked.mock.calls).toEqual([['view']]);
  });

  it('are asked for when a list is opened, also after a call that failed', async () => {
    let answers = false;
    const f = await connected(async () => {
      if (!answers) throw new Error('no answer');
      return { revision: 1, records: [told(1, 'Feed closed')] };
    });
    await f.open();
    expect(f.titles()).toEqual(['']);
    answers = true;
    await f.open();
    expect(f.titles()).toEqual(['Feed closed']);
  });

  it('are asked for again after a call that nobody answers', async () => {
    vi.useFakeTimers();
    try {
      let answers = false;
      const f = await connected(async () =>
        answers ? { revision: 1, records: [told(1, 'Feed closed')] } : new Promise(() => undefined),
      );
      await f.open();
      answers = true;
      await f.open();
      expect(f.titles()).toEqual(['']);
      await vi.advanceTimersByTimeAsync(10_000);
      await f.open();
      expect(f.titles()).toEqual(['Feed closed']);
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it('are asked for more and more seldom where they are refused', async () => {
    const f = await connected(async () => Promise.reject(new Error('refused')));
    for (let revision = 2; revision < 102; revision += 1)
      await f.push({ revision, records: [told(revision, '')] });
    expect(f.asked.mock.calls.length).toBeGreaterThan(2);
    expect(f.asked.mock.calls.length).toBeLessThan(10);
  });
});
