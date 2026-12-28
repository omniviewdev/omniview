import { describe, expect, it } from 'vitest';
import type { ActivityRecordLike } from '../../panel/activity';
import { createActivityFeed } from '../../panel/activity';
import { createOperations } from '../../panel/operations';
import { names, stamp, task, type TaskOptions } from '../../panel/operations/testing';
import { classOf, listedAs, said } from './model';

type Run = Omit<TaskOptions, 'at'> & {
  readonly took?: number;
  readonly by?: 'you' | 'agent' | 'automation' | 'plugin';
  readonly more?: Partial<ActivityRecordLike>;
};

/** A run that ended now, or that goes on, `took` seconds after it began. */
function run(
  id: string,
  { took = 60, by = 'you', more, ...options }: Run = {},
): ActivityRecordLike {
  const ended =
    options.state !== undefined && options.state !== 'running' && options.state !== 'starting';
  return {
    ...task(id, { source: { pluginID: 'alpha', connectionID: 'c-1' }, ...options, at: -took }),
    ...(by === 'plugin' ? {} : { actor: { kind: by } }),
    ...(ended ? { finishedAt: stamp(0) } : {}),
    ...more,
  };
}

function rows(...records: readonly ActivityRecordLike[]) {
  const nothing = async () => undefined;
  const control = createActivityFeed({
    cancel: nothing,
    markRead: nothing,
    clear: nothing,
    restore: nothing,
  });
  const operations = createOperations({ feed: control.feed, resolve: names().resolve });
  const detach = operations.attach();
  control.push(records);
  const { rows: made } = operations.getSnapshot();
  detach();
  return made;
}

const told = (record: ActivityRecordLike) => rows(record).map(classOf)[0];

const asks = { state: 'starting', more: { asking: true } } as const;

describe('which runs are told', () => {
  it.each<[string, Run, boolean]>([
    ['a failure', { state: 'failed' }, true],
    ['a failure at once', { state: 'failed', took: 4 }, false],
    [
      'a failure at once of an action that a person ran, whose form is gone',
      {
        state: 'failed',
        took: 1,
        more: {
          action: { id: 'drain', label: 'Drain', scope: 'instance', effect: 'write', digest: 'd' },
        },
      },
      true,
    ],
    ['an outcome that nobody knows', { state: 'unknown' }, true],
    ['a success', { state: 'succeeded', took: 179 }, false],
    ['a success that took minutes', { state: 'succeeded', took: 180 }, true],
    ['a run that was stopped', { state: 'cancelled', took: 600 }, false],
    ['a run that was refused', { state: 'denied', took: 600 }, false],
    ['a run that goes on', { state: 'running', took: 600 }, false],
    [
      'a run that stalled',
      { state: 'running', more: { run: { revision: 1, blocked: true, stalled: true } } },
      true,
    ],
    [
      'a run that waits for something',
      { state: 'running', more: { run: { revision: 1, blocked: true } } },
      false,
    ],
    [
      'a run of which a part fails',
      { state: 'running', more: { run: { revision: 1, blocked: true, stalled: true, failed: 1 } } },
      false,
    ],
    [
      'the stalled run of an agent',
      {
        state: 'running',
        by: 'agent',
        more: { run: { revision: 1, blocked: true, stalled: true } },
      },
      false,
    ],
    ['a question', asks, true],
    ['the failure of an agent', { state: 'failed', by: 'agent' }, false],
    ['the long success of an agent', { state: 'succeeded', by: 'agent', took: 600 }, false],
    ['the question of an agent', { ...asks, by: 'agent' }, true],
    ["the failure of a plugin's own work", { state: 'failed', by: 'plugin' }, true],
    [
      "the long success of a plugin's own work",
      { state: 'succeeded', by: 'plugin', took: 600 },
      false,
    ],
    [
      'the long success of an automation',
      { state: 'succeeded', by: 'automation', took: 600 },
      false,
    ],
  ])('%s: %j is told: %s', (_name, options, expected) => {
    expect(told(run('a', options)) !== undefined).toBe(expected);
  });

  it('counts from the answer, not from the question', () => {
    const answered = (seconds: number) => ({ answeredAt: stamp(-seconds) });
    expect(told(run('a', { state: 'failed', took: 60, more: answered(1) }))).toBeUndefined();
    expect(told(run('a', { state: 'failed', took: 60, more: answered(6) }))).toBeDefined();
    expect(told(run('a', { state: 'succeeded', took: 200, more: answered(100) }))).toBeUndefined();
  });

  it('tells of a batch that a person ran and that failed at once, and says nothing of one that nothing of ran', () => {
    const batch = run('b', {
      title: 'Restart 2 items',
      state: 'failed',
      took: 1,
      more: { batchSize: 2 },
    });
    const of = (state: 'failed' | 'cancelled', batchSkipped?: boolean) => {
      const [parent, ...members] = rows(
        batch,
        ...[0, 1].map((index) =>
          run(`m${String(index)}`, {
            state,
            took: 1,
            more: { parentId: 'b', batchChild: true, batchSkipped },
          }),
        ),
      );
      return [classOf(parent), listedAs(parent), ...members.map(classOf)];
    };

    expect(of('failed')).toEqual(['failed', 'failed', undefined, undefined]);
    expect(of('cancelled', true)).toEqual([undefined, undefined, undefined, undefined]);
  });

  it('tells nothing of a failure that was dealt with', () => {
    expect(
      told(
        run('a', { state: 'failed', more: { visibility: { read: false, toastDismissed: true } } }),
      ),
    ).toBeUndefined();
  });
});

describe('what is said of a run', () => {
  const words = (...records: readonly ActivityRecordLike[]) => {
    const [row] = rows(...records);
    const { title, detail, severity, source, asks } = said(row, classOf(row)!);
    return [title, detail, severity, source, asks];
  };

  it("names what a person started, with the plugin, the connection and the cause, as the host's", () => {
    expect(
      words(run('a', { title: 'Update checkout', state: 'failed', message: 'exit status 1' })),
    ).toEqual([
      'Update checkout',
      'Failed · Alpha Cloud · north: exit status 1',
      'error',
      'host',
      false,
    ]);
    expect(words(run('a', { title: 'Update checkout', by: 'agent', ...asks }))).toEqual([
      'Update checkout',
      'Needs an answer · Alpha Cloud · north',
      'warning',
      'host',
      true,
    ]);
    expect(words(run('a', { title: 'Update checkout', state: 'succeeded', took: 600 }))).toEqual([
      'Update checkout',
      'Succeeded · Alpha Cloud · north',
      'success',
      'host',
      false,
    ]);
  });

  it("is the plugin's own for work that nobody started", () => {
    expect(
      words(run('a', { title: 'Index', state: 'unknown', by: 'plugin', message: 'Contact lost' })),
    ).toEqual([
      'Index',
      'Outcome unknown · Alpha Cloud · north: Contact lost',
      'warning',
      'alpha',
      false,
    ]);
  });

  it('says that it stalled, and is a toast alone', () => {
    const [row] = rows(
      run('a', {
        title: 'Roll out checkout',
        state: 'running',
        message: '2 of 3 ready',
        more: { run: { revision: 1, stalled: true } },
      }),
    );
    expect(said(row, 'look')).toMatchObject({
      detail: 'Stalled · Alpha Cloud · north: 2 of 3 ready',
      severity: 'warning',
      read: false,
      toastOnly: true,
    });
  });

  // The host kept, as the message of a change, where its yes came from: that is a fact of the run, and never why it failed.
  it.each([
    [
      'as an older host kept it',
      {
        title: 'Restart web',
        message: 'Confirmed in the window',
        details: 'The webhook denied it.',
      },
    ],
    [
      'as the host keeps it',
      {
        title: 'Restart web',
        message: 'The webhook denied it.',
        details: 'Confirmed in the window',
      },
    ],
  ])('gives the cause of a failure, and the yes as a fact beside it, %s', (_name, presentation) => {
    const [row] = rows(run('a', { state: 'failed', more: { presentation } }));
    const { detail, details } = said(row, 'failed');
    expect([detail, details, row.note]).toEqual([
      'Failed · Alpha Cloud · north: The webhook denied it.',
      undefined,
      'Confirmed in the window',
    ]);
  });

  it('gives no cause where only the yes was kept, and keeps the yes as the word of a success', () => {
    const failed = rows(run('a', { state: 'failed', message: 'Started from a form' }))[0];
    expect([said(failed, 'failed').detail, failed.note]).toEqual([
      'Failed · Alpha Cloud · north',
      'Started from a form',
    ]);
    const done = rows(
      run('a', { state: 'succeeded', took: 600, message: 'Started from a form' }),
    )[0];
    expect([said(done, 'ended').detail, done.note]).toEqual([
      'Succeeded · Alpha Cloud · north: Started from a form',
      undefined,
    ]);
  });

  it('counts the failures of a batch, once', () => {
    const batch = run('b', { title: 'Restart 3 items', state: 'failed', more: { batchSize: 3 } });
    const members = (['failed', 'succeeded', 'failed'] as const).map((state, index) =>
      run(`m${String(index)}`, { state, more: { parentId: 'b', batchChild: true } }),
    );
    expect(words(batch, ...members).slice(0, 2)).toEqual([
      'Restart 3 items',
      '2 of 3 failed · Alpha Cloud · north',
    ]);
  });

  it('does not call a batch failed of which no member failed and a part was done', () => {
    const batch = run('b', {
      title: 'Restart 2 items',
      state: 'failed',
      message: '1 succeeded, 1 skipped.',
      more: { batchSize: 2 },
    });
    const members = [
      run('m0', { state: 'succeeded', more: { parentId: 'b', batchChild: true } }),
      run('m1', {
        state: 'cancelled',
        more: { parentId: 'b', batchChild: true, batchSkipped: true },
      }),
    ];
    expect(words(batch, ...members).slice(1, 3)).toEqual([
      'Partially succeeded · Alpha Cloud · north: 1 succeeded, 1 skipped.',
      'warning',
    ]);
  });
});
