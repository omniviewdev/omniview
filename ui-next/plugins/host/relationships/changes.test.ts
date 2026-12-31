import { describe, expect, it, vi } from 'vitest';
import { addListener, tellAll } from '../../../listen';
import { relistAfterChanges, type ChangeRecords } from './changes';

type Record = ReturnType<ChangeRecords['getSnapshot']>[number];
type State = NonNullable<Record['task']>['state'];

const NOW = Date.now();
const run = (id: string, state: State, over: Partial<Record> = {}): Record => ({
  id,
  kind: 'task',
  severity: 'info',
  createdAt: new Date(NOW + 60_000).toISOString(),
  source: { pluginID: 'acme', connectionID: 'north' },
  actor: { kind: 'you' },
  action: { id: 'edit', label: 'Edit', scope: 'instance', effect: 'write', digest: '' },
  presentation: { title: id },
  task: { state, cancellation: 'unsupported' },
  visibility: { read: false },
  ...over,
});

function follow(records: readonly Record[]) {
  const listeners = new Set<() => void>();
  let now = records;
  // oxlint-disable-next-line typescript/promise-function-async -- a call of the host answers a promise that has a `cancel` of its own, which an async function would wrap away
  const heard = vi.fn(() =>
    Object.assign(Promise.resolve({ outcome: 'started', retryAt: '' } as const), {
      cancel: () => undefined,
    }),
  );
  const stop = relistAfterChanges(
    { getSnapshot: () => now, subscribe: (listener) => addListener(listeners, listener) },
    heard,
  );
  return {
    heard,
    stop,
    say: (...next: readonly Record[]) => {
      now = next;
      tellAll(listeners);
    },
  };
}

const on = (type: string): Partial<Record> => ({
  source: {
    pluginID: 'acme',
    connectionID: 'north',
    resource: {
      route: { connection: 'north' },
      reference: { address: { provider: 'acme', authority: 'a', type, scope: [], id: 'one' } },
    },
  },
});

describe('the end of what a person changed', () => {
  it('lists the types that the members of a batch wrote, and all of them only where one does not say', () => {
    const batch = run('batch', 'succeeded', { action: undefined, batchSize: 2 });
    const member = (id: string, state: State, over: Partial<Record>) =>
      run(id, state, { batchChild: true, parentId: 'batch', ...over });
    const known = follow([]);
    known.say(
      batch,
      member('1', 'succeeded', on('records')),
      member('2', 'unknown', on('zones')),
      member('3', 'failed', on('checks')),
    );
    expect(known.heard.mock.calls).toEqual([
      [
        {
          pluginID: 'acme',
          route: { connection: 'north' },
          types: ['records', 'zones'],
          written: true,
        },
      ],
    ]);

    const late = follow([]);
    late.say(batch, member('1', 'succeeded', on('records')), member('2', 'running', on('zones')));
    late.say(batch, member('1', 'succeeded', on('records')), member('2', 'succeeded', on('zones')));
    late.say(batch, member('1', 'succeeded', on('records')), member('2', 'succeeded', on('zones')));
    expect(late.heard.mock.calls.map((call: readonly unknown[]) => call[0])).toEqual([
      { pluginID: 'acme', route: { connection: 'north' }, types: ['records'], written: true },
      { pluginID: 'acme', route: { connection: 'north' }, types: ['zones'], written: true },
    ]);

    const unsaid = follow([]);
    unsaid.say(batch, member('1', 'succeeded', on('records')), member('2', 'succeeded', {}));
    expect(unsaid.heard.mock.calls).toEqual([
      [{ pluginID: 'acme', route: { connection: 'north' }, written: true }],
    ]);
  });

  it('has the connection list the types that were written, in one request for each connection', () => {
    const { heard, say } = follow([]);
    say(
      run('a', 'succeeded', on('records')),
      run('b', 'succeeded', on('zones')),
      run('c', 'succeeded', { source: { pluginID: 'acme', connectionID: 'south' } }),
    );
    expect(heard.mock.calls).toEqual([
      [
        {
          pluginID: 'acme',
          route: { connection: 'north' },
          types: ['records', 'zones'],
          written: true,
        },
      ],
      [{ pluginID: 'acme', route: { connection: 'south' }, written: true }],
    ]);
  });

  it('has all of a connection listed where one of the records does not say what it wrote', () => {
    const { heard, say } = follow([]);
    say(run('a', 'succeeded', on('records')), run('b', 'succeeded'));
    expect(heard.mock.calls).toEqual([
      [{ pluginID: 'acme', route: { connection: 'north' }, written: true }],
    ]);
  });

  it('is told once, when the run has succeeded, also of one that was over before it was seen going on', () => {
    const { heard, say } = follow([run('a', 'running')]);
    say(run('a', 'running'));
    expect(heard).not.toHaveBeenCalled();
    say(run('a', 'succeeded'));
    say(run('a', 'succeeded'));
    expect(heard).toHaveBeenCalledTimes(1);
    say(run('a', 'succeeded'), run('b', 'succeeded'));
    expect(heard).toHaveBeenCalledTimes(2);
  });

  it('is told of the batch, and not of each of its members', () => {
    const { heard, say } = follow([]);
    say(run('m1', 'succeeded', { batchChild: true, parentId: 'all' }), run('all', 'running'));
    expect(heard).not.toHaveBeenCalled();
    say(run('m1', 'succeeded', { batchChild: true, parentId: 'all' }), run('all', 'succeeded'));
    expect(heard).toHaveBeenCalledTimes(1);
  });

  it.each([
    ['a read', { action: { effect: 'read' } }],
    ['what an agent did', { actor: { kind: 'agent' } }],
    ['what is on no connection', { source: { pluginID: 'acme' } }],
    ['what had ended before', { createdAt: new Date(NOW - 60_000).toISOString() }],
  ])('is not told of %s', (_, over) => {
    const { heard, say } = follow([]);
    say(run('a', 'succeeded', over as Partial<Record>));
    expect(heard).not.toHaveBeenCalled();
  });

  it('is told of a run of which nobody knows the end: it may have changed something', () => {
    const { heard, say } = follow([run('a', 'running')]);
    say(run('a', 'unknown'));
    expect(heard).toHaveBeenCalledTimes(1);
  });

  it('is told of a batch that failed where one of its members changed something, and not where none did', () => {
    const member = { batchChild: true, parentId: 'all' };
    const batch = { action: undefined, batchSize: 2 };
    const { heard, say } = follow([run('all', 'running', batch)]);
    say(
      run('m1', 'succeeded', member),
      run('m2', 'failed', member),
      run('all', 'failed', batch),
      run('m3', 'failed', { ...member, parentId: 'none' }),
      run('none', 'failed', batch),
    );
    expect(heard).toHaveBeenCalledTimes(1);
  });

  it('is not told of a run that did not succeed, nor after the end', () => {
    const { heard, say, stop } = follow([run('a', 'running')]);
    say(run('a', 'failed'));
    stop();
    say(run('b', 'succeeded'));
    expect(heard).not.toHaveBeenCalled();
  });
});
