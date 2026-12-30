import { afterEach, describe, expect, it, vi } from 'vitest';
import { createActivity, type WindowActivity } from '../activity';
import type { ActivityRecordLike, TaskState } from '../panel/activity';
import { byNeed } from '../core/notices/order';
import { createActivityFeed } from '../panel/activity';
import { createOperations } from '../panel/operations';
import { names, stamp, T0, task, units, type TaskOptions } from '../panel/operations/testing';
import { classOf, listedAs } from './notice/model';
import {
  countOf,
  endedWhen,
  faceOf,
  hold,
  isOpenFailure,
  listed,
  nameOf,
  reachedOf,
  segmentsOf,
  successWhen,
  SUCCESS_SHOWN_MS,
  tally,
  trackOf,
  whyOf,
  type ActivityClass,
} from './model';
import { rankOf } from './order';
import { countKind, rowsOf } from './rows';

afterEach(() => {
  vi.useRealTimers();
});

const IDLE: WindowActivity = createActivity().getSnapshot();

type RunOptions = TaskOptions & {
  readonly object?: string;
  readonly action?: string;
  readonly ended?: number;
  readonly cleared?: boolean;
};

/** An action a person started on one object. */
function run(
  id: string,
  { object = 'web', action = 'restart', ended, cleared, ...options }: RunOptions = {},
): ActivityRecordLike {
  const base = task(id, {
    title: 'Restart',
    source: {
      pluginID: 'alpha',
      connectionID: 'c-1',
      resource: {
        route: { connection: 'c-1' },
        reference: {
          address: { provider: 'p', authority: '', type: 'service', scope: [], id: object },
        },
      },
    },
    ...options,
  });
  return {
    ...base,
    actor: { kind: 'you' },
    action: { id: action, label: 'Restart', scope: 'instance', effect: 'write', digest: '' },
    finishedAt: ended === undefined ? undefined : stamp(ended),
    visibility: { read: options.read ?? false, toastDismissed: cleared },
  };
}

function read(records: readonly ActivityRecordLike[], work = IDLE, error?: string) {
  const control = createActivityFeed({
    cancel: async () => undefined,
    markRead: async () => undefined,
    clear: async () => undefined,
    restore: async () => undefined,
  });
  const operations = createOperations({ feed: control.feed, resolve: names().resolve });
  operations.attach();
  control.push(records, error);
  return tally(operations.getSnapshot(), work);
}

const counts = (all: ReturnType<typeof read>) =>
  Object.fromEntries(
    (['failed', 'unknown', 'look', 'lost', 'running', 'plugin', 'ended'] as const)
      .map((kind) => [kind, countOf(all, kind)])
      .filter(([, count]) => count !== 0),
  );
const said = (all: ReturnType<typeof read>) =>
  segmentsOf(all).map(({ text, sub }) =>
    [text, sub].filter((part) => part !== undefined).join(' '),
  );

describe('the class of an activity', () => {
  it.each<[TaskState, ActivityClass]>([
    ['starting', 'running'],
    ['running', 'running'],
    ['paused', 'running'],
    ['succeeded', 'ended'],
    ['failed', 'failed'],
    ['denied', 'ended'],
    ['cancelled', 'ended'],
    ['unknown', 'unknown'],
  ])('of a task that is %s is %s', (state, kind) => {
    expect(counts(read([run('a', { state })]))).toEqual({ [kind]: 1 });
  });

  it("is the plugin's own for work nobody started, which never counts as running, and failed when that failed", () => {
    expect(counts(read([task('a'), run('b'), task('c', { state: 'failed' })]))).toEqual({
      plugin: 1,
      running: 1,
      failed: 1,
    });
  });

  it('is without contact for what ran when the service could last be read; what ended stays as it ended', () => {
    expect(counts(read([run('a'), run('b', { state: 'failed' })], IDLE, 'No answer.'))).toEqual({
      lost: 1,
      failed: 1,
    });
  });
});

describe('a run that only reads and that no person started', () => {
  const byAgent = (
    record: ActivityRecordLike,
    effect: 'read' | 'write' = 'read',
  ): ActivityRecordLike => ({
    ...record,
    actor: { kind: 'agent' },
    action: { id: 'look', label: 'Look', scope: 'instance', effect, digest: '' },
  });
  const shown = (all: ReturnType<typeof read>) => hold(all).rows.map((row) => row.id);

  it('is not in the list or in the bar once it went well, and is in the tool, under Background too', () => {
    const records = [
      byAgent(run('read', { state: 'succeeded', ended: 9 })),
      run('mine', { object: 'b', state: 'succeeded', ended: 5 }),
    ];
    const all = read(records);
    expect(shown(all)).toEqual(['mine']);
    expect(segmentsOf(all).map(({ text }) => text)).toEqual(
      segmentsOf(read(records.slice(1))).map(({ text }) => text),
    );
    const runs = listed(all);
    expect([
      countKind(runs, 'all'),
      countKind(runs, 'ended'),
      countKind(runs, 'background'),
    ]).toEqual([2, 2, 1]);
  });

  it('stays in the list where a person answered its question, and where it ended with a warning, seen or not', () => {
    const well = byAgent(run('a', { state: 'succeeded', ended: 9 }));
    for (const record of [
      { ...well, answeredAt: stamp(5) },
      ...(['warning', 'error'] as const).flatMap((severity) =>
        [false, true].map((seen) => ({ ...well, severity, visibility: { read: seen } })),
      ),
    ]) {
      const all = read([record]);
      expect(
        shown(all),
        JSON.stringify([record.answeredAt, record.severity, record.visibility]),
      ).toEqual(['a']);
      expect(countKind(listed(all), 'background')).toBe(0);
    }
  });

  it('is in the list while it runs, and when it did not go well', () => {
    for (const state of ['running', 'failed', 'unknown', 'cancelled'] as const) {
      const all = read([byAgent(run('a', { state }))]);
      expect(shown(all), state).toEqual(['a']);
      expect(countKind(listed(all), 'background'), state).toBe(0);
    }
  });

  it('is told from a write, from a read that a person started, and from one that nobody is named for', () => {
    const { actor: _actor, ...nameless } = byAgent(
      run('nameless', { object: 'c', state: 'succeeded' }),
    );
    const all = read([
      byAgent(run('write', { state: 'succeeded' }), 'write'),
      { ...byAgent(run('mine', { object: 'b', state: 'succeeded' })), actor: { kind: 'you' } },
      nameless,
    ]);
    expect(shown(all).toSorted()).toEqual(['mine', 'nameless', 'write']);
  });

  it("is this window's own too: gone from the list when it went well or was left, there while it runs and when it failed", () => {
    const work = createActivity();
    const begin = () => work.start('Reading relationships', 'a', { reads: true });
    const now = () => shown(read([], work.getSnapshot())).length;
    const first = begin();
    expect(now()).toBe(1);
    first.finish('done');
    begin().finish('cancelled');
    expect(now()).toBe(0);
    begin().finish('failed');
    expect(now()).toBe(1);
    work.start('Starting graph recording', 'b').finish('done');
    expect(now()).toBe(2);
  });

  it('says how it ended in the place it has in an open list', () => {
    const work = createActivity();
    const reading = work.start('Reading relationships', 'a', { reads: true });
    const open = hold(read([], work.getSnapshot()));
    reading.finish('done');
    expect(hold(read([], work.getSnapshot()), open).rows.map((row) => faceOf(row).word)).toEqual([
      'Succeeded',
    ]);
  });
});

describe('a failure', () => {
  it.each(['failed', 'unknown'] as const)(
    'that ended %s is counted until it was seen, and stays in the list until it is cleared',
    (state) => {
      expect(counts(read([run('a', { state })]))).toEqual({ [state]: 1 });
      const seen = read([run('a', { state, read: true })]);
      expect([counts(seen), said(seen), seen[state].map(isOpenFailure)]).toEqual([{}, [], [true]]);
      const cleared = read([run('a', { state, read: true, cleared: true })]);
      expect(counts(cleared)).toEqual({ ended: 1 });
      expect(faceOf(cleared.ended[0]).role).toBe('stopped');
    },
  );

  it('is not what a question nobody answered, or that was refused, came to: neither is counted', () => {
    const all = read([
      { ...run('a', { state: 'failed' }), unanswered: true },
      run('b', { object: 'b', state: 'denied' }),
    ]);
    expect(counts(all)).toEqual({ ended: 2 });
    expect(all.ended.map((row) => [faceOf(row), isOpenFailure(row)])).toEqual([
      [{ role: 'stopped', word: 'Not answered' }, false],
      [{ role: 'stopped', word: 'Denied' }, false],
    ]);
  });

  it('gives way to a later success on the same object, whatever the action, and to nothing else', () => {
    const failed = run('a', { state: 'failed', at: 10 });
    const kept = { failed: 1, ended: 1 };
    expect(counts(read([failed, run('b', { state: 'succeeded', at: 20 })]))).toEqual({ ended: 2 });
    expect(
      counts(read([failed, run('b', { state: 'succeeded', at: 5 })])),
      'an earlier success',
    ).toEqual(kept);
    expect(
      counts(read([failed, run('b', { state: 'succeeded', at: 20, object: 'api' })])),
      'another object',
    ).toEqual(kept);
    expect(
      counts(read([failed, run('b', { state: 'succeeded', at: 20, action: 'rollback' })])),
      'another action',
    ).toEqual({ ended: 2 });
    const looked = run('b', { state: 'succeeded', at: 20, action: 'view' });
    expect(
      counts(
        read([
          failed,
          {
            ...looked,
            action: { id: 'view', label: 'View', scope: 'instance', effect: 'read', digest: '' },
          },
        ]),
      ),
      'one that changes nothing',
    ).toEqual(kept);
    expect(counts(read([failed, run('b', { at: 20 })])), 'a run that goes on').toEqual({
      failed: 1,
      running: 1,
    });
  });
});

describe('runs that ask', () => {
  it('stand in the order of the host, in the glance, the tool and the bell, whenever they began and whoever began them', () => {
    const asks = (
      id: string,
      minute: number,
      turn: number,
      kind: 'you' | 'agent',
    ): ActivityRecordLike => ({
      ...run(id, { title: id, state: 'starting' }),
      createdAt: stamp(minute),
      asking: true,
      turn,
      actor: { kind },
    });
    const all = read([
      asks('page', 1, 20, 'you'),
      asks('own', 3, 5, 'you'),
      asks('agent', 2, 31, 'agent'),
      asks('later agent', 0, 32, 'agent'),
    ]);
    const order = ['own', 'page', 'agent', 'later agent'];
    expect(listed(all).map((row) => row.id)).toEqual(order);
    expect(
      rowsOf(listed(all).toReversed(), 'all', 0)
        .flatMap((row) => ('id' in row ? [row.id] : []))
        .slice(0, 4),
    ).toEqual(order);
    const needs = listed(all)
      .toReversed()
      .map((row) => ({
        id: row.id,
        asks: true,
        unread: true,
        rank: rankOf(row),
        time: row.startedAt,
      }));
    expect(needs.sort(byNeed).map(({ id }) => id)).toEqual(order);
  });
});

describe('a batch', () => {
  const parent = (state: TaskState): ActivityRecordLike => ({
    ...run('p', { title: 'Restart 300 services', state }),
    source: { pluginID: 'alpha', connectionID: 'c-1' },
    batchSize: 300,
  });
  const member = (index: number, state: TaskState): ActivityRecordLike => ({
    ...run(`m${String(index)}`, { object: `s-${String(index)}`, state }),
    parentId: 'p',
    batchChild: true,
  });

  it('is one activity: its members are counted by it and not beside it', () => {
    const all = read([
      parent('running'),
      ...Array.from({ length: 300 }, (_, index) =>
        member(index, index < 218 ? 'succeeded' : 'running'),
      ),
    ]);
    expect(counts(all)).toEqual({ running: 1 });
    expect(said(all)).toEqual(['Restart 300 services north 82 of 300 left']);
    expect(trackOf(all.running[0])).toMatchObject({
      total: 300,
      parts: expect.arrayContaining([
        { role: 'good', count: 218, label: 'succeeded' },
        { role: 'near', count: 82, label: 'running' },
      ]) as unknown,
    });
  });

  it('that a person stopped is no failure, and says how much of it was done', () => {
    const all = read([
      { ...parent('cancelled'), batchSize: 9 },
      ...Array.from({ length: 9 }, (_, index) =>
        index < 4
          ? member(index, 'succeeded')
          : { ...member(index, 'cancelled'), batchSkipped: index > 4 },
      ),
    ]);
    expect(counts(all)).toEqual({ ended: 1 });
    expect([
      faceOf(all.ended[0]),
      reachedOf(all.ended[0]),
      whyOf(all.ended[0]),
      classOf(all.ended[0]),
      listedAs(all.ended[0]),
    ]).toEqual([
      { role: 'stopped', word: 'Stopped' },
      '4 of 9 done',
      '4 of 9 done',
      undefined,
      undefined,
    ]);
  });

  it('that a person stopped says what still goes on', () => {
    const all = read([
      { ...parent('cancelled'), batchSize: 9 },
      member(1, 'succeeded'),
      member(2, 'running'),
      member(3, 'running'),
    ]);
    expect(whyOf(all.ended.find((row) => row.batch?.kind === 'parent') ?? all.ended[0])).toBe(
      '1 of 9 done, 2 running',
    );
  });

  it('whose members are only watched no longer says that they go on, and not that it was stopped', () => {
    const left = (index: number) => ({ ...member(index, 'cancelled'), unfollowed: true });
    const said = (state: TaskState, ...members: ActivityRecordLike[]) => {
      const all = read([{ ...parent(state), batchSize: 3 }, ...members]);
      const row = [...all.ended, ...all.failed].find((one) => one.batch?.kind === 'parent');
      return row === undefined ? [] : [faceOf(row).word, reachedOf(row)];
    };

    expect(said('cancelled', left(1), left(2), left(3))).toEqual([
      'Not watched',
      '0 of 3 done, 3 go on',
    ]);
    expect(said('cancelled', member(1, 'succeeded'), member(2, 'succeeded'), left(3))).toEqual([
      'Not watched',
      '2 of 3 done, 1 goes on',
    ]);
    expect(
      said('cancelled', left(1), { ...member(2, 'cancelled'), batchSkipped: true }),
      'one was not sent',
    ).toEqual(['Stopped', '0 of 3 done, 1 goes on']);
    expect(said('failed', member(1, 'failed'), left(2), left(3))).toEqual([
      'Failed',
      '1 failed, 2 go on',
    ]);
  });

  it('that failed says first how many of it did', () => {
    const all = read([
      { ...parent('failed'), batchSize: 9 },
      member(1, 'succeeded'),
      member(2, 'failed'),
      member(3, 'failed'),
    ]);
    expect(reachedOf(all.failed[0])).toBe('2 failed, 1 succeeded, 6 left');
  });

  it('of which no member failed is not called failed where a part was done', () => {
    const skipped = (index: number) => ({ ...member(index, 'cancelled'), batchSkipped: true });
    const face = (...members: ActivityRecordLike[]) =>
      faceOf(read([{ ...parent('failed'), batchSize: members.length }, ...members]).failed[0]).word;

    expect(face(member(1, 'succeeded'), skipped(2))).toBe('Partially succeeded');
    expect(face(member(1, 'succeeded'), member(2, 'unknown'), skipped(3))).toBe(
      'Partially succeeded',
    );
    expect(face(member(1, 'succeeded')), 'more were left out before it began').toBe(
      'Partially succeeded',
    );
    expect(face(member(1, 'failed'), skipped(2))).toBe('Failed');
    expect(
      faceOf(
        read([{ ...parent('failed'), batchSize: 2 }, member(1, 'succeeded'), skipped(2)]).failed[0],
      ).role,
      'nothing failed',
    ).toBe('attention');
    expect(
      faceOf(
        read([{ ...parent('failed'), batchSize: 2 }, member(1, 'succeeded'), member(2, 'failed')])
          .failed[0],
      ).role,
    ).toBe('error');
    const cut = read([{ ...parent('failed'), batchSize: 2 }, member(1, 'succeeded'), skipped(2)]);
    expect(said(cut)).toEqual(['Restart 300 services north partially succeeded']);
    expect(segmentsOf(cut, new Set(['p']))).toEqual([
      { class: 'failed', text: '1 partially succeeded', isCutShort: true },
    ]);
    const beside = read([
      { ...parent('failed'), batchSize: 2 },
      member(1, 'succeeded'),
      skipped(2),
      run('x', { state: 'failed' }),
    ]);
    expect(said(beside), 'one beside it did').toEqual(['2 failed']);
    const dealt = read([
      { ...parent('failed'), batchSize: 2, visibility: { read: true, toastDismissed: true } },
      member(1, 'succeeded'),
      skipped(2),
    ]);
    expect(faceOf(dealt.ended[0])).toEqual({ role: 'stopped', word: 'Partially succeeded' });
  });

  it('is counted as failed where a member ran, or where not all are known, and not where none ran', () => {
    const failed = { ...parent('failed'), batchSize: 2 };
    const skipped = (index: number) => ({ ...member(index, 'cancelled'), batchSkipped: true });
    expect(counts(read([failed, skipped(1), skipped(2)]))).toEqual({});
    expect(counts(read([failed, member(1, 'succeeded'), skipped(2)]))).toEqual({ failed: 1 });
    expect(counts(read([failed]))).toEqual({ failed: 1 });
  });

  it('needs a look while it runs and a member failed', () => {
    const all = read([parent('running'), member(1, 'failed'), member(2, 'running')]);
    expect(counts(all)).toEqual({ look: 1 });
    expect(said(all)).toEqual(['Restart 300 services north 1 failed']);
  });

  it('is said by the fact beside others: some of it failed', () => {
    expect(
      said(
        read([
          run('x', { state: 'failed' }),
          parent('running'),
          member(1, 'failed'),
          member(2, 'running'),
        ]),
      ),
    ).toEqual(['Restart web north failed', '1 failing']);
  });

  it('counts a member whose batch the window no longer holds as itself', () => {
    expect(counts(read([member(1, 'failed')]))).toEqual({ failed: 1 });
  });
});

describe('the words of the bar', () => {
  it('names the one that stands alone, with what it does to what and where', () => {
    expect(said(read([run('a', { progress: units('2', '8', 'files') })]))).toEqual([
      'Restart web north 2 of 8 files',
    ]);
    expect(said(read([run('a', { state: 'failed', ended: 60 })]))).toEqual([
      'Restart web north failed',
    ]);
    expect(segmentsOf(read([run('a', { state: 'failed', ended: 60 })]))[0]?.at).toBe(T0 + 60_000);
  });

  it('puts the worst first and counts the rest', () => {
    const all = read([
      run('a'),
      run('b', { object: 'b' }),
      task('c'),
      run('d', { object: 'd', state: 'unknown' }),
      run('e', { object: 'e', state: 'failed' }),
      run('f', { object: 'f', state: 'failed' }),
    ]);
    expect(said(all)).toEqual(['2 failed', '1 unknown', '2 running', '1 Alpha Cloud']);
  });

  it('says that work of several plugins is by plugins', () => {
    expect(said(read([task('a'), task('b', { source: { pluginID: 'beta' } })]))).toEqual([
      '2 by plugins',
    ]);
  });

  it('names the one failure that is new beside those that were seen', () => {
    expect(
      said(
        read([
          run('a', { state: 'failed', read: true }),
          run('b', { object: 'b', state: 'failed' }),
        ]),
      ),
    ).toEqual(['Restart b north failed']);
  });

  it('says the step a producer is at, and no second count', () => {
    const all = read([
      run('a', { progress: { kind: 'steps', current: '7', total: '9', label: 'Readiness' } }),
    ]);
    expect(said(all)).toEqual(['Restart web north Readiness']);
    expect(trackOf(all.running[0])?.text).toBe('Readiness');
  });

  it("names the run that ended last when nothing else is there, and never a plugin's own", () => {
    const done = run('a', { state: 'succeeded', ended: 10 });
    const own = task('c', { state: 'succeeded', at: 90 });
    expect(
      said(read([done, run('b', { object: 'b', state: 'succeeded', ended: 20 }), own])),
    ).toEqual(['Restart b north succeeded']);
    expect(
      said(read([done, run('b', { object: 'b', state: 'cancelled', ended: 20 }), own])),
      'a person stopped it',
    ).toEqual(['Restart b north stopped']);
    expect(
      said(read([done, run('b', { object: 'b', state: 'failed', read: true, ended: 20 })])),
      'a failure that was seen is not named again, and nothing older in its place',
    ).toEqual([]);
  });

  it('does not name a run that the person said no to: nothing was run, and what ended before it still is the last', () => {
    const declined = { ...run('b', { object: 'b', state: 'denied', ended: 20 }), declined: true };
    expect(said(read([run('a', { state: 'succeeded', ended: 10 }), declined]))).toEqual([
      'Restart web north succeeded',
    ]);
    expect(said(read([declined]))).toEqual([]);
    expect(faceOf(read([declined]).ended[0])).toEqual({ role: 'stopped', word: 'Canceled' });
  });

  it('says the same after a restart, which keeps no work of the window', () => {
    const records = [run('b', { state: 'cancelled', ended: 20 })];
    const window = createActivity();
    window.start('Read the list', 'c-1').finish('done');
    expect(said(read(records, window.getSnapshot()))).toEqual(said(read(records)));
    expect(said(read(records))).toEqual(['Restart web north stopped']);
  });

  it('says a name once, and cuts a long one in its middle', () => {
    expect(nameOf({ ...read([run('a', { title: 'Restart web' })]).running[0] })).toBe(
      'Restart web',
    );
    const [text] = said(read([run('a', { object: `payments-${'x'.repeat(60)}-eu-1` })]));
    expect(text).toMatch(/^Restart payments-x+…x+-eu-1 north$/);
  });
});

describe('the rows of a list', () => {
  it('are what needs an answer, what runs, then what ended, the newest first', () => {
    const all = read([
      run('old', { object: 'old', state: 'failed', at: 1, ended: 300 }),
      { ...run('waits', { object: 'waits', state: 'starting', at: 5 }), asking: true },
      run('runs', { object: 'runs', at: 90 }),
      run('runs-long', { object: 'runs-long', at: 2 }),
      run('done', { object: 'done', state: 'succeeded', at: 3, ended: 400 }),
      run('lost', { object: 'lost', state: 'unknown', at: 4, ended: 200 }),
      task('own', { at: 50 }),
    ]);
    expect(listed(all).map((row) => row.id)).toEqual([
      'waits',
      'runs',
      'own',
      'runs-long',
      'done',
      'old',
      'lost',
    ]);
  });

  it('say where the object is, by the values of its scope and never their names', () => {
    const scoped = (
      scope: ReadonlyArray<{ readonly dimension: string; readonly value: string }>,
    ) => {
      const record = run('a');
      const resource = record.source.resource!;
      return read([
        {
          ...record,
          source: {
            ...record.source,
            resource: {
              ...resource,
              reference: { address: { ...resource.reference.address, scope } },
            },
          },
        },
      ]).running[0].scope;
    };

    expect([scoped([{ dimension: 'zone', value: 'dock' }]), scoped([])]).toEqual([
      'dock',
      undefined,
    ]);
    const ofType = {
      ...task('a'),
      typeTarget: {
        provider: 'p',
        authority: '',
        type: 'service',
        scope: [
          { dimension: 'zone', match: 'oneOf', values: ['dock'] },
          { dimension: 'rack', match: 'any' },
        ],
      },
    } as const;
    expect(read([ofType]).plugin[0].scope).toBe('dock');
  });
});

describe('the rows of an open list', () => {
  const failed = (...ids: readonly string[]) =>
    ids.map((id) => run(id, { object: id, state: 'failed' }));
  const idsOf = (held: ReturnType<typeof hold>) => held.rows.map((row) => row.id);

  it('keep their order whatever becomes of them, and what is new comes at the end', () => {
    const opened = hold(read([...failed('a', 'b'), run('c', { object: 'c' })]));
    const later = hold(
      read([
        ...failed('new', 'b', 'c'),
        run('a', { object: 'a', state: 'failed', cleared: true }),
        run('d', { object: 'd' }),
      ]),
      opened,
    );
    expect(idsOf(later)).toEqual([...idsOf(opened), 'd', 'new']);
    expect(later.rows.find((row) => row.id === 'a')?.dealt).toBe(true);
    expect(later.rows.find((row) => row.id === 'c')?.state).toBe('failed');
    expect(later.opened).toBe(3);
  });

  it('stay as dealt with when the host drops their record', () => {
    const opened = hold(read(failed('a', 'b')));
    const later = hold(read(failed('b')), opened);
    expect(idsOf(later)).toEqual(idsOf(opened));
    expect(later.rows.find((row) => row.id === 'a')).toMatchObject({
      state: 'failed',
      dealt: true,
    });
  });

  it('are the same object while nothing changed', () => {
    const all = read(failed('a'));
    const opened = hold(all);
    expect(hold(all, opened)).toBe(opened);
  });

  it('are eight, and every failure of this window: no other place lists those', () => {
    const work = createActivity();
    for (let index = 0; index < 9; index += 1) {
      work.start('Read', `object-${String(index)}`).finish('failed');
    }

    const held = hold(read(failed('a', 'b'), work.getSnapshot()));
    expect(held.rows.filter((row) => row.id.startsWith('window:'))).toHaveLength(9);
    expect(hold(read(failed(...'abcdefghij'))).rows).toHaveLength(8);
  });

  it('say one that was not shown when it fails', () => {
    const many = Array.from({ length: 20 }, (_, index) =>
      run(`r${String(index)}`, { object: `r${String(index)}`, at: index }),
    );
    const opened = hold(read(many));
    const hidden = many.find((record) => !idsOf(opened).includes(record.id))!;
    const later = hold(
      read(
        many.map((record) =>
          record === hidden ? run(record.id, { object: record.id, state: 'failed' }) : record,
        ),
      ),
      opened,
    );
    expect(idsOf(later)).toEqual([...idsOf(opened), hidden.id]);
  });
});

describe("this window's own work", () => {
  it('counts beside the operations, with what it no longer lists', () => {
    const work = createActivity();
    for (let index = 0; index < 100; index += 1) {
      work.start(`Job ${String(index)}`, 'c-1');
    }

    expect(counts(read([run('a')], work.getSnapshot()))).toEqual({ running: 101 });
    expect(said(read([run('a')], work.getSnapshot()))).toEqual(['101 running']);
  });

  it('keeps a failure until it is cleared or the same work succeeds', () => {
    const work = createActivity();
    work.start('Read', 'c-1').finish('failed', 'Timed out');
    work.start('Sync', 'c-1').finish('failed');
    expect(counts(read([], work.getSnapshot()))).toEqual({ failed: 2 });
    work.start('Read', 'c-2').finish('done');
    expect(counts(read([], work.getSnapshot())), 'the same title on another object').toEqual({
      failed: 2,
      ended: 1,
    });
    work.start('Read', 'c-1').finish('done');
    expect(counts(read([], work.getSnapshot()))).toEqual({ failed: 1, ended: 3 });
    work.clear(work.getSnapshot().recent.find((row) => row.title === 'Sync')!.id);
    expect(counts(read([], work.getSnapshot()))).toEqual({ ended: 4 });
    work.restore(work.getSnapshot().recent.find((row) => row.title === 'Sync')!.id);
    expect(counts(read([], work.getSnapshot()))).toEqual({ failed: 1, ended: 3 });
  });

  it('is one failure however often the same work fails', () => {
    const work = createActivity();
    for (let index = 0; index < 10; index += 1) {
      work.start('Read', 'c-1').finish('failed');
    }

    expect(counts(read([], work.getSnapshot()))).toEqual({ failed: 1 });
  });
});

describe('the time of an end', () => {
  const at = new Date(2026, 11, 22, 14, 2);
  const on = (day: number, hour = 15) =>
    endedWhen(at, new Date(2026, 11, day, hour).getTime()).text;

  it('is the time today, the day with it for six days, then the date', () => {
    expect([on(22), on(23, 0), on(28), on(29)]).toEqual([
      '2:02 PM',
      'Tue 2:02 PM',
      'Tue 2:02 PM',
      'Dec 22, 2:02 PM',
    ]);
  });

  it('changes at midnight', () => {
    expect(endedWhen(at, at.getTime()).changesAt).toBe(new Date(2026, 11, 23).getTime());
  });

  it('is said of a success for ten minutes', () => {
    const until = at.getTime() + SUCCESS_SHOWN_MS;
    expect(successWhen(at, until - 1)).toEqual({ text: '2:02 PM', changesAt: until });
    expect(successWhen(at, until).text).toBe('');
  });
});
