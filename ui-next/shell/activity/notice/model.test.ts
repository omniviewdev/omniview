import { describe, expect, it } from 'vitest';
import type { ActivityRecordLike } from '../../panel/activity';
import { createActivityFeed } from '../../panel/activity';
import { createOperations } from '../../panel/operations';
import { names, stamp, task, type TaskOptions } from '../../panel/operations/testing';
import { lineOf, noticeOf } from './model';

type Run = Omit<TaskOptions, 'at'> & { readonly took?: number; readonly by?: 'you' | 'agent' | 'automation' | 'plugin'; readonly more?: Partial<ActivityRecordLike> };

/** A run that ended now, or that goes on, `took` seconds after it began. */
function run(id: string, { took = 60, by = 'you', more, ...options }: Run = {}): ActivityRecordLike {
  const ended = options.state !== undefined && options.state !== 'running' && options.state !== 'starting';
  return { ...task(id, { source: { pluginID: 'alpha', connectionID: 'c-1' }, ...options, at: -took }), ...(by === 'plugin' ? {} : { actor: { kind: by } }), ...(ended ? { finishedAt: stamp(0) } : {}), ...more };
}

function told(...records: readonly ActivityRecordLike[]) {
  const nothing = async () => undefined;
  const control = createActivityFeed({ cancel: nothing, markRead: nothing, clear: nothing, restore: nothing });
  const operations = createOperations({ feed: control.feed, resolve: names().resolve });
  const detach = operations.attach();
  control.push(records);
  const notice = noticeOf(operations.getSnapshot().rows);
  detach();
  return notice;
}

const line = (...records: readonly ActivityRecordLike[]): string | undefined => {
  const notice = told(...records);
  return notice === undefined ? undefined : lineOf(notice);
};

const asks = { state: 'starting', more: { asking: true } } as const;

describe('which runs are told', () => {
  it.each<[string, Run, boolean]>([
    ['a failure', { state: 'failed' }, true],
    ['a failure at once', { state: 'failed', took: 4 }, false],
    ['a failure at once of an action that a person ran, whose form is gone', { state: 'failed', took: 1, more: { action: { id: 'drain', label: 'Drain', scope: 'instance', effect: 'write', digest: 'd' } } }, true],
    ['an outcome that nobody knows', { state: 'unknown' }, true],
    ['a success', { state: 'succeeded', took: 179 }, false],
    ['a success that took minutes', { state: 'succeeded', took: 180 }, true],
    ['a run that was stopped', { state: 'cancelled', took: 600 }, false],
    ['a run that was refused', { state: 'denied', took: 600 }, false],
    ['a run that goes on', { state: 'running', took: 600 }, false],
    ['a run that stalled', { state: 'running', more: { run: { revision: 1, blocked: true, stalled: true } } }, true],
    ['a run that waits for something', { state: 'running', more: { run: { revision: 1, blocked: true } } }, false],
    ['a run of which a part fails', { state: 'running', more: { run: { revision: 1, blocked: true, stalled: true, failed: 1 } } }, false],
    ['the stalled run of an agent', { state: 'running', by: 'agent', more: { run: { revision: 1, blocked: true, stalled: true } } }, false],
    ['a question', asks, true],
    ['the failure of an agent', { state: 'failed', by: 'agent' }, false],
    ['the long success of an agent', { state: 'succeeded', by: 'agent', took: 600 }, false],
    ['the question of an agent', { ...asks, by: 'agent' }, true],
    ['the failure of a plugin\'s own work', { state: 'failed', by: 'plugin' }, true],
    ['the long success of a plugin\'s own work', { state: 'succeeded', by: 'plugin', took: 600 }, false],
    ['the long success of an automation', { state: 'succeeded', by: 'automation', took: 600 }, false],
  ])('%s: %j is told: %s', (_name, options, expected) => {
    expect(told(run('a', options)) !== undefined).toBe(expected);
  });

  it('counts from the answer, not from the question', () => {
    const answered = (seconds: number) => ({ answeredAt: stamp(-seconds) });
    expect(told(run('a', { state: 'failed', took: 60, more: answered(1) }))).toBeUndefined();
    expect(told(run('a', { state: 'failed', took: 60, more: answered(6) }))).toBeDefined();
    expect(told(run('a', { state: 'succeeded', took: 200, more: answered(100) }))).toBeUndefined();
  });

  it('tells nothing of a failure that was dealt with', () => {
    expect(told(run('a', { state: 'failed', more: { visibility: { read: false, toastDismissed: true } } }))).toBeUndefined();
  });
});

describe('what the one notice says', () => {
  it('names a run alone, with how it ended and the cause as its producer gave it', () => {
    expect(line(run('a', { title: 'Update checkout', state: 'failed', message: 'exit status 1' }))).toBe('Update checkout north failed: exit status 1');
  });

  it('counts several, what failed first, and leaves a success to the bar', () => {
    const notice = told(run('a', { title: 'One', ...asks }), run('b', { title: 'Two', state: 'succeeded', took: 600 }), run('c', { title: 'Three', state: 'failed' }), run('d', { title: 'Four', state: 'failed' }));
    expect(notice?.title).toBe('2 failed, 1 needs an answer');
    expect(notice?.rows.map(({ title }) => title)).toEqual(['Three', 'Four', 'One']);
    expect(notice?.stays).toBe(true);
  });

  it('counts the failures of a batch, once', () => {
    const batch = run('b', { title: 'Restart 3 items', state: 'failed', more: { batchSize: 3 } });
    const members = (['failed', 'succeeded', 'failed'] as const).map((state, index) => run(`m${String(index)}`, { state, more: { parentId: 'b', batchChild: true } }));
    expect(line(batch, ...members)).toBe('Restart 3 items north 2 of 3 failed');
  });

  it('tells of a batch that a person ran and that failed at once, and not of one that nothing of ran', () => {
    const batch = run('b', { title: 'Restart 2 items', state: 'failed', took: 1, more: { batchSize: 2 } });
    const members = (state: 'failed' | 'cancelled', batchSkipped?: boolean) => [0, 1].map((index) => run(`m${String(index)}`, { state, took: 1, more: { parentId: 'b', batchChild: true, batchSkipped } }));
    expect(line(batch, ...members('failed'))).toBe('Restart 2 items north 2 of 2 failed');
    expect(line(batch, ...members('cancelled', true))).toBeUndefined();
  });

  it('says once a reason that several share, and each name once', () => {
    const failed = (id: string, title: string) => run(id, { title, state: 'failed', message: 'The budget allows no disruption.' });
    const notice = told(failed('a', 'Run nightly'), failed('b', 'Run nightly'), failed('c', 'Run hourly'));
    expect(notice?.cause).toBe('The budget allows no disruption · Run nightly, Run hourly');
  });

  // The host kept, as the message of a change, where its yes came from: that is a fact of the run, and never why it failed.
  it.each([
    ['as an older host kept it', { title: 'Restart web', message: 'Confirmed in the window', details: 'The webhook denied it.' }],
    ['as the host keeps it', { title: 'Restart web', message: 'The webhook denied it.', details: 'Confirmed in the window' }],
  ])('gives the cause of a failure, and the yes as a fact beside it, %s', (_name, presentation) => {
    const notice = told(run('a', { state: 'failed', more: { presentation } }));
    expect([notice?.cause, notice?.rows[0].note, notice?.raw]).toEqual(['The webhook denied it.', 'Confirmed in the window', undefined]);
  });

  it('gives no cause where only the yes was kept, and keeps the yes as the word of a success', () => {
    const failed = told(run('a', { state: 'failed', message: 'Started from a form' }));
    expect([failed?.cause, failed?.rows[0].note]).toEqual([undefined, 'Started from a form']);
    const done = told(run('a', { state: 'succeeded', took: 600, message: 'Started from a form' }));
    expect([done?.cause, done?.rows[0].note]).toEqual(['Started from a form', undefined]);
  });

  it('lets a success go by itself', () => {
    expect(told(run('a', { state: 'succeeded', took: 600 }))?.stays).toBe(false);
  });
});
