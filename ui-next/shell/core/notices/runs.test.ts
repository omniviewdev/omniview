import { describe, expect, it, vi } from 'vitest';
import { makeNotices, START } from './testing';
import type { NoticeInput, RunRow } from './types';

// The second source of the toasts and the list (`store.drawRuns`): the rows of runs that the activity service keeps, drawn as every other record, and read, cleared and brought back there.

const run = (id: string, more: Partial<RunRow> = {}): RunRow => ({
  id,
  source: 'host',
  title: `Upgrade ${id}`,
  detail: 'Failed · Cloud',
  severity: 'error',
  at: START,
  read: false,
  asks: false,
  rank: 3,
  toastOnly: false,
  actions: [{ route: { plugin: 'host', contribution: 'operations', params: { id } } }],
  ...more,
});

function drawn(...first: readonly RunRow[]) {
  const f = makeNotices();
  let rows = first;
  const heard = new Set<() => void>();
  const calls = { read: vi.fn(), clear: vi.fn(), restore: vi.fn() };
  const stop = f.store.drawRuns({
    rows: () => rows,
    subscribe: (listener) => {
      heard.add(listener);
      return () => {
        heard.delete(listener);
      };
    },
    ...calls,
  });
  return {
    ...f,
    ...calls,
    stop,
    say: (...next: readonly RunRow[]) => {
      rows = next;
      heard.forEach((listener) => {
        listener();
      });
    },
    titles: () => f.store.getSnapshot().recent.map(({ title }) => title),
    toasts: () =>
      f.store
        .getSnapshot()
        .toasts.items.map(({ record, summary }) => record?.title ?? summary?.count),
  };
}

describe('the runs among the notices', () => {
  it('stand in the list by their time, count for the bell, and have a toast only when it is raised', async () => {
    const f = drawn();
    f.store.notify({ title: 'First' });
    await f.clock.advance(2000);
    f.store.notify({ title: 'Third' });
    f.say(
      run('second', { at: START + 1000 }),
      run('last', { at: START + 3000 }),
      run('oldest', { at: START - 1 }),
    );
    expect(f.titles()).toEqual([
      'Upgrade last',
      'Third',
      'Upgrade second',
      'First',
      'Upgrade oldest',
    ]);
    expect([f.store.getSnapshot().bell.errors, f.toasts()]).toEqual([3, ['First', 'Third']]);
    f.store.toastRun('last');
    expect(f.toasts()).toEqual(['First', 'Third', 'Upgrade last']);
  });

  it('are saved nowhere, and go with their source', () => {
    const f = drawn(run('a'));
    f.store.notify({ title: 'Mine' });
    f.store.toastRun('a');
    expect(f.store.serialise().records.map(({ title }) => title)).toEqual(['Mine']);
    f.say();
    expect([f.titles(), f.toasts()]).toEqual([['Mine'], ['Mine']]);
    f.say(run('b'));
    f.stop();
    expect(f.titles()).toEqual(['Mine']);
  });

  it('do not take the place of the saved history', () => {
    const f = drawn(...Array.from({ length: 600 }, (_, index) => run(String(index))));
    f.store.notify({ title: 'Mine' });
    expect(f.titles()).toHaveLength(601);
    expect(f.store.serialise().records).toHaveLength(1);
  });

  it('have no limit of rate: 30 are 30 rows, and three toasts with the summary', () => {
    const ids = Array.from({ length: 30 }, (_, index) => String(index));
    const f = drawn(...ids.map((id) => run(id, { source: 'cloud' })));
    ids.forEach(f.store.toastRun);
    expect(f.titles()).toHaveLength(30);
    expect(f.toasts()).toEqual([28, 'Upgrade 28', 'Upgrade 29']);
  });

  it('are read where they are kept: once for a call, and here when the source says so', () => {
    const f = drawn(run('a'), run('b'), run('c', { read: true }));
    f.store.toastRun('a');
    f.store.readAll();
    expect(f.read.mock.calls).toEqual([[['a', 'b']]]);
    expect([f.toasts(), f.store.getSnapshot().counts.unread]).toEqual([[], 2]);
    f.say(run('a', { read: true }), run('b', { read: true }), run('c', { read: true }));
    expect(f.store.getSnapshot().counts.unread).toBe(0);
  });

  it('lose their toast when they are read elsewhere, and keep it when only their words change', () => {
    const f = drawn(run('a'));
    f.store.toastRun('a');
    f.say(run('a', { detail: 'Failed · Cloud: exit status 1' }));
    expect(f.store.getSnapshot().toasts.items.map(({ record }) => record?.text)).toEqual([
      'Failed · Cloud: exit status 1',
    ]);
    f.say(run('a', { read: true }));
    expect(f.toasts()).toEqual([]);
    expect(f.read).not.toHaveBeenCalled();
  });

  it('are cleared and brought back where they are kept, with the notices beside them', async () => {
    const f = drawn(run('a'), run('q', { asks: true }));
    f.store.notify({ title: 'Mine' });
    expect(f.store.clear().removed).toBe(2);
    expect(f.clear.mock.calls).toEqual([[['a']]]);
    expect(f.store.getSnapshot().undo?.count).toBe(2);
    f.say(run('q', { asks: true }));
    expect(f.titles()).toEqual(['Upgrade q']);
    f.store.undo();
    expect(f.restore.mock.calls).toEqual([[['a']]]);
    expect(f.store.remove('run:q').removed).toBe(0);
    expect([f.store.clear().removed, f.store.clear().removed]).toEqual([1, 0]);
    await f.clock.advance(11_000);
    f.store.clear();
    expect(f.store.getSnapshot().undo).toBeUndefined();
  });

  it('ask until they are answered, whatever their source, which no notice of a plugin can', async () => {
    const answer = vi.fn();
    const f = drawn(
      run('a', {
        source: 'cloud',
        severity: 'info',
        asks: true,
        actions: [{ id: 'answer', label: 'Answer', run: answer }],
      }),
    );
    f.store.toastRun('a');
    const claims = { id: 'b', toastOnly: true, asks: true, source: 'host' };
    const forged: NoticeInput = {
      title: 'Mine',
      severity: 'info',
      ...claims,
      actions: [{ id: 'go', label: 'Go', run: answer }],
    };
    const cloud = f.store.forSource('cloud');
    expect(Object.keys(cloud).sort()).toEqual(['fromError', 'notify', 'source']);
    cloud.notify(forged);
    expect(
      f.store
        .getSnapshot()
        .toasts.items.map(({ record, sticky }) => [record?.title, sticky, record?.run]),
    ).toEqual([
      ['Mine', false, undefined],
      ['Upgrade a', true, 'a'],
    ]);
    await f.clock.advance(60_000);
    expect(f.toasts()).toEqual(['Upgrade a']);
    f.store.run('run:a', 'answer');
    expect(answer).toHaveBeenCalledTimes(1);
    expect(f.read).not.toHaveBeenCalled();
    expect(f.toasts()).toEqual(['Upgrade a']);
  });

  it('have their question in sight while others pour in, and closing the summary or reading the list does not take it away', () => {
    const many = Array.from({ length: 50 }, (_, index) =>
      run(String(index), { at: START + index + 1 }),
    );
    const question = run('q', {
      asks: true,
      severity: 'warning',
      at: START - 9 * 86_400_000,
      rank: 0,
    });
    const f = drawn(question);
    f.store.toastRun('q');
    f.say(question, ...many);
    many.forEach(({ id }) => {
      f.store.toastRun(id);
    });
    expect(f.toasts()).toEqual([49, 'Upgrade 49', 'Upgrade q']);
    f.store.dismissSummary();
    expect(f.toasts()).toEqual(['Upgrade 49', 'Upgrade q']);
    f.store.readAll();
    expect(f.toasts()).toEqual(['Upgrade q']);
    f.store.dismiss('run:q');
    expect(f.toasts()).toEqual([]);
  });

  it('do not lose the questions behind a summary of them', () => {
    const many = Array.from({ length: 5 }, (_, index) =>
      run(String(index), { asks: true, severity: 'warning', rank: 0 }),
    );
    const f = drawn(...many);
    many.forEach(({ id }) => {
      f.store.toastRun(id);
    });
    expect(f.toasts()).toEqual([3, 'Upgrade 3', 'Upgrade 4']);
    expect(f.store.dismissSummary()).toBe(0);
    expect(f.toasts()).toEqual([3, 'Upgrade 3', 'Upgrade 4']);
  });

  it('leave a plugin its rate', () => {
    const f = drawn(run('a'));
    const cloud = f.store.forSource('cloud');
    for (let index = 0; index < 30; index += 1) {
      cloud.notify({ title: `Notice ${String(index)}` });
    }

    expect(f.titles().some((title) => title.includes('posting many'))).toBe(true);
  });

  it('are silent for a muted source, in the list too, and no news when it is heard again', () => {
    const f = drawn(run('a', { source: 'cloud' }), run('b'));
    f.store.mute('cloud');
    f.store.toastRun('a');
    f.store.toastRun('b');
    expect([f.toasts(), f.store.getSnapshot().counts.unread, f.titles().length]).toEqual([
      ['Upgrade b'],
      1,
      2,
    ]);
    f.store.unmute('cloud');
    expect(f.toasts()).toEqual(['Upgrade b']);
  });

  it('have no row for a success, whose toast goes by itself', async () => {
    const f = drawn(run('a', { severity: 'success', toastOnly: true }));
    f.store.toastRun('a');
    expect([f.toasts(), f.titles(), f.store.getSnapshot().bell.unread]).toEqual([
      ['Upgrade a'],
      [],
      0,
    ]);
    await f.clock.advance(8100);
    expect(f.toasts()).toEqual([]);
  });
});
