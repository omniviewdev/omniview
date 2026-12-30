import { afterEach, describe, expect, it, vi } from 'vitest';
import { createActivity } from './activity';

afterEach(() => {
  vi.useRealTimers();
});

describe('background activity', () => {
  it('keeps overlapping runs of the same operation separate and ignores late replies after cancellation', () => {
    const work = createActivity();
    const first = work.start('Read records', 'c-1');
    const second = work.start('Read records', 'c-1');
    first.update('Waiting');
    second.update('Scanning', 0, 8);
    first.finish('cancelled');
    const before = work.getSnapshot();
    first.update('Scanning', 7, 8);
    first.finish('failed', 'Disconnected');
    second.update('Scanning', 0, 8);
    expect(work.getSnapshot()).toBe(before);
    expect(before.running).toMatchObject([{ stage: 'Scanning', completed: 0, total: 8 }]);
    expect(before.recent).toMatchObject([{ stage: 'Waiting', outcome: 'cancelled' }]);

    second.update('Applying');
    second.finish('done');
    const { running, recent } = work.getSnapshot();
    expect(running).toEqual([]);
    expect(recent.map((row) => row.outcome)).toEqual(['done', 'cancelled']);
    expect(recent[0]?.completed).toBeUndefined();
    expect(recent[0]?.total).toBeUndefined();
  });

  it('keeps the last measured step and monotonic duration even if the system clock changes', () => {
    vi.useFakeTimers();
    const work = createActivity();
    const task = work.start('Sync', 'c-1');
    vi.advanceTimersByTime(2500);
    vi.setSystemTime(Date.now() - 3600000);
    task.update('Scanning', 2, 7);
    task.finish('failed', 'Timed out');
    expect(work.getSnapshot().recent).toMatchObject([
      {
        stage: 'Scanning',
        completed: 2,
        total: 7,
        outcome: 'failed',
        detail: 'Timed out',
        elapsed: 2500,
      },
    ]);
  });

  it('bounds diagnostics before publication and never keeps credential-shaped text or terminal controls', () => {
    const work = createActivity();
    const task = work.start('\u001b[31mRead\u202e records\u001b[0m', 'c-1');
    task.update('Waiting for https://name:private@example.invalid/records');
    task.finish('failed', 'Request failed\nAuthorization: Bearer confidential');
    work.start('Another task', 'c-1').finish('failed', 'token=private');
    work.start('Long message', 'c-1').finish('failed', 'Slow. '.repeat(1000));
    const { recent } = work.getSnapshot();
    expect(recent.at(-1)?.title).toBe('Read records');
    expect(JSON.stringify(recent)).not.toMatch(/private|confidential|Authorization/);
    expect(recent[0]?.detail?.length).toBeLessThanOrEqual(240);
  });

  it('bounds retained work without losing the running count or cancelling unrelated tasks', () => {
    const work = createActivity();
    const tasks = Array.from({ length: 100 }, (_, index) => work.start(`Job ${index}`, 'c-1'));
    expect(work.getSnapshot().running.length).toBeLessThan(tasks.length);
    expect(work.getSnapshot().count).toBe(100);
    const last = tasks.pop();
    for (const task of tasks) {
      task.finish('done');
    }

    expect(work.getSnapshot().count).toBe(1);
    last?.finish('failed', 'Connection lost');
    const { count, running, recent } = work.getSnapshot();
    expect(count).toBe(0);
    expect(running).toEqual([]);
    expect(recent.length).toBeLessThan(100);
    expect(recent[0]).toMatchObject({
      title: 'Job 99',
      outcome: 'failed',
      detail: 'Connection lost',
    });
    expect(recent.some((row) => row.title === 'Job 0')).toBe(false);
  });
});
