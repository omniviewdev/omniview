import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ActivityRecordLike } from '../../panel/activity';
import { all, follow, host, show, START, wait, type Take } from './testing';

beforeEach(() => {
  vi.useFakeTimers({ now: START });
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const fail = async (f: Pick<ReturnType<typeof host>, 'begin' | 'end'>, id: string, more = {}) => {
  f.begin(id, more);
  await wait(10_000);
  f.end(id);
  await wait(2000);
};

const OWN = { actor: undefined };

// A message of the host's own says that what the person asked for did not happen (a refused quit): the bell alone is not looked at.
describe("a message of the host's own", () => {
  const said = (more: Partial<ActivityRecordLike> = {}): Partial<ActivityRecordLike> => ({
    kind: 'message' as const,
    severity: 'error' as const,
    source: { pluginID: '' },
    via: 'host',
    presentation: { title: 'Not quit', message: 'The question could not be shown.' },
    createdAt: new Date(Date.now()).toISOString(),
    ...more,
  });

  it('has a toast when it is told, and another each time it is told again', async () => {
    const f = follow();
    f.begin('quit', said());
    await wait(2000);
    expect(f.toasts()).toEqual(['Not quit']);

    f.store.dismissToasts();
    f.put({ id: 'quit', visibility: { read: true, toastDismissed: true } });
    await wait(5000);
    f.put({
      id: 'quit',
      visibility: { read: false, toastDismissed: false },
      count: 2,
      repeatedAt: new Date(Date.now()).toISOString(),
    });
    await wait(2000);
    expect(f.toasts()).toEqual(['Not quit']);
  });

  it('has its toast in the one window that the host names', async () => {
    const on = host();
    const given = new Set<string>();
    const take = vi.fn<Take>(async (ids) => {
      const mine = ids.filter((id) => !given.has(id));
      mine.forEach((id) => given.add(id));
      return { mine, later: [] };
    });
    const first = follow({ on, take });
    const second = follow({ on, take });
    first.begin('quit', said());
    await wait(2000);
    expect([...first.toasts(), ...second.toasts()]).toEqual(['Not quit']);
  });

  it("has none where it was told before the window followed, and a plugin's message has none", async () => {
    const f = follow();
    f.begin('old', said({ createdAt: new Date(START - 60_000).toISOString() }));
    f.begin('theirs', said({ source: { pluginID: 'alpha' }, via: 'process' }));
    await wait(5000);
    expect(f.toasts()).toEqual([]);
  });
});

describe('a run that ended', () => {
  it('is a row at once, and has its toast a second later, once', async () => {
    const f = follow();
    f.begin('one');
    await wait(10_000);
    f.end('one');
    await wait(20);
    expect([f.rows(), f.toasts()]).toEqual([[['one', true]], []]);
    await wait(1100);
    expect(f.toasts()).toEqual(['one']);
    await wait(60_000);
    expect([f.rows(), f.toasts()]).toEqual([[['one', true]], ['one']]);
    expect(f.take).toHaveBeenCalledTimes(1);
  });

  it('is a row and has no toast when it ended before the window came, as after a reload', async () => {
    const on = host();
    await fail(on, 'before');
    const f = follow({ on });
    await wait(5000);
    expect([f.rows(), f.toasts(), f.take.mock.calls]).toEqual([[['before', true]], [], []]);
  });

  it('has a row and no toast when it failed at once, or for an agent, as the bar counts it, and nothing when it succeeded soon', async () => {
    const f = follow();
    f.begin('short');
    f.begin('good');
    f.begin('agent', { actor: { kind: 'agent' } });
    await wait(1000);
    f.end('short');
    await wait(5000);
    f.end('good', 'succeeded');
    f.end('agent');
    await wait(5000);
    expect([f.rows(), f.take.mock.calls, f.bar()]).toEqual([
      [
        ['agent', true],
        ['short', true],
      ],
      [],
      ['2 failed'],
    ]);
  });

  it('has a toast alone for a long success, which goes by itself', async () => {
    const f = follow();
    f.begin('good');
    await wait(200_000);
    f.end('good', 'succeeded');
    await wait(1500);
    expect([f.toasts(), f.rows()]).toEqual([['good'], []]);
    await wait(9000);
    expect(f.toasts()).toEqual([]);
    f.begin('other');
    await wait(100);
    expect(f.toasts()).toEqual([]);
  });

  it('has its toast when what a person ran had failed by the time it was first seen: a server can refuse at once', async () => {
    const f = follow();
    await wait(1000);
    const at = new Date(Date.now()).toISOString();
    f.begin('quick', {
      action: { id: 'scale', label: 'Scale', scope: 'instance', effect: 'write', digest: 'd' },
      finishedAt: at,
      task: { state: 'failed', cancellation: 'unsupported' },
    });
    await wait(2000);
    expect(f.toasts()).toEqual(['quick']);
  });

  it('has no toast for what is on screen in this window', async () => {
    const f = follow({ sight: new Set(['one']) });
    await fail(f, 'one');
    expect([f.toasts(), f.rows()]).toEqual([[], [['one', true]]]);
  });

  it('is 30 rows for 30 failures, and three toasts with the summary', async () => {
    const f = follow();
    const ids = Array.from({ length: 30 }, (_, index) => `r${String(index)}`);
    ids.forEach((id) => {
      f.begin(id);
    });
    await wait(10_000);
    for (const id of ids) {
      f.end(id);
      await wait(1);
    }

    await wait(1500);
    expect(f.rows()).toHaveLength(30);
    expect(f.toasts()).toEqual(['28 more', 'r28', 'r29']);
    expect(f.bar()).toEqual(['30 failed']);
  });

  it('asks for many in parts that the host takes', async () => {
    const f = follow();
    const ids = Array.from({ length: 300 }, (_, index) => `r${String(index)}`);
    ids.forEach((id) => {
      f.begin(id);
    });
    await wait(10_000);
    ids.forEach((id) => {
      f.end(id);
    });
    await wait(1100);
    expect(f.take.mock.calls.map(([part]) => part.length)).toEqual([256, 44]);
    expect(f.rows()).toHaveLength(300);
  });

  it('leaves the list when it is started again, and its next failure is news', async () => {
    const f = follow();
    await fail(f, 'one');
    f.store.dismiss('run:one');
    f.begin('two', { retryRootId: 'one', attempt: 2 });
    await wait(100);
    expect(f.rows()).toEqual([]);
    await wait(10_000);
    f.end('two');
    await wait(1200);
    expect([f.rows(), f.toasts()]).toEqual([[['two', true]], ['two']]);
  });
});

describe('a question', () => {
  it('has its half a minute from when it was asked, and not from when its run began', async () => {
    const f = follow();
    f.begin('one', { actor: { kind: 'agent' } });
    await wait(60_000);
    f.put({ id: 'one', asking: true });
    await wait(29_000);
    expect(f.toasts()).toEqual([]);
    await wait(2000);
    expect(f.toasts()).toEqual(['one']);
  });

  it('is a row at once and a toast after half a minute, brings itself up, and goes with the answer', async () => {
    const f = follow();
    f.begin('one', { asking: true, actor: { kind: 'agent' } });
    await wait(29_000);
    expect([f.rows(), f.toasts(), f.bar()]).toEqual([[['one', true]], [], ['1 needs an answer']]);
    await wait(2000);
    expect([f.rows(), f.toasts()]).toEqual([[['one', true]], ['one']]);
    await wait(60_000);
    expect(f.toasts()).toEqual(['one']);
    f.store.run('run:one', 'answer');
    await wait(100);
    expect(f.showQuestion).toHaveBeenCalledWith('one');
    expect([f.rows(), f.toasts(), f.markRead.mock.calls]).toEqual([[['one', true]], ['one'], []]);
    f.put({ id: 'one', asking: false });
    await wait(100);
    expect(f.rows()).toEqual([]);
  });

  it('is a row at once after a reload, with no second toast, and its end is told', async () => {
    const on = host();
    on.begin('one', { asking: true });
    await wait(31_000);
    const f = follow({
      on,
      take: vi.fn<Take>(async (ids, question) => ({ mine: question ? [] : ids, later: [] })),
    });
    await wait(100);
    expect([f.rows(), f.toasts()]).toEqual([[['one', true]], []]);
    f.put({ id: 'one', asking: false });
    await wait(10_000);
    f.end('one');
    await wait(1200);
    expect([f.rows(), f.toasts()]).toEqual([[['one', true]], ['one']]);
  });
});

describe('a run that stalls', () => {
  const stands = (f: ReturnType<typeof follow>, stalls: boolean) => {
    f.put({ id: 'one', run: { revision: 1, stalled: stalls } });
  };

  const words = (f: ReturnType<typeof follow>) =>
    f.store
      .getSnapshot()
      .toasts.items.map(
        ({ record }) => `${record?.title ?? ''} ${record?.text.split(' · ')[0] ?? ''}`,
      );
  const stalled = async () => {
    const f = follow();
    f.begin('one');
    stands(f, true);
    await wait(29_000);
    expect(f.toasts()).toEqual([]);
    await wait(2000);
    expect([words(f), f.rows()]).toEqual([['one Stalled'], []]);
    return f;
  };

  it('has a toast after half a minute, which goes when the run goes on, and does not come again', async () => {
    const f = await stalled();
    await wait(60_000);
    expect(f.toasts()).toEqual(['one']);
    stands(f, false);
    await wait(100);
    expect(f.toasts()).toEqual([]);
    stands(f, true);
    await wait(60_000);
    stands(f, false);
    await wait(1000);
    f.end('one', 'succeeded');
    await wait(5000);
    expect([f.toasts(), f.take.mock.calls.length]).toEqual([[], 1]);
  });

  it('stays closed and marks nothing read, and its end has a toast of its own', async () => {
    const f = await stalled();
    f.store.dismiss('run:one');
    stands(f, false);
    stands(f, true);
    await wait(60_000);
    expect([f.toasts(), f.markRead.mock.calls]).toEqual([[], []]);
    f.end('one', 'unknown');
    await wait(2000);
    expect([words(f), f.rows()]).toEqual([['one Outcome unknown'], [['one', true]]]);
  });

  it('is told of a member of a batch once the batch went on without it, and so is its end', async () => {
    const f = follow();
    f.begin('all', { batchSize: 2 });
    f.begin('one', { batchChild: true, parentId: 'all' });
    stands(f, true);
    await wait(60_000);
    expect(f.toasts()).toEqual([]);
    f.end('all', 'succeeded');
    await wait(31_000);
    expect(words(f)).toEqual(['one Stalled']);
    f.end('one');
    await wait(2000);
    expect([words(f), f.rows()]).toEqual([['one Failed'], [['one', true]]]);
  });

  it('has none when it goes on by itself soon, nor for an agent', async () => {
    const f = follow();
    f.begin('one');
    f.begin('two', { actor: { kind: 'agent' }, run: { revision: 1, stalled: true } });
    for (let turn = 0; turn < 5; turn += 1) {
      stands(f, true);
      await wait(20_000);
      stands(f, false);
      await wait(1000);
    }

    expect(f.take).not.toHaveBeenCalled();
    stands(f, true);
    await wait(31_000);
    expect(words(f)).toEqual(['one Stalled']);
  });
});

describe('two windows', () => {
  /** The host gives the toast to one. */
  const pair = () => {
    const on = host();
    const none = vi.fn<Take>(async () => ({ mine: [], later: [] }));
    return { on, a: follow({ on, take: vi.fn(all) }), b: follow({ on, take: none }) };
  };

  it('both have the row, and one the toast', async () => {
    const { on, a, b } = pair();
    await fail(on, 'one');
    expect([a.toasts(), b.toasts()]).toEqual([['one'], []]);
    expect([a.rows(), b.rows()]).toEqual([[['one', true]], [['one', true]]]);
    expect([a.bar(), b.bar()]).toEqual([['1 failed'], ['one']]);
  });

  it.each([
    ['the row', 'b'],
    ['the toast', 'a'],
  ] as const)('have it read when %s is read in one', async (_name, where) => {
    const { on, ...windows } = pair();
    await fail(on, 'one');
    windows[where].store.dismiss('run:one');
    await wait(100);
    expect(on.markRead.mock.calls).toEqual([[['one']]]);
    expect([windows.a.rows(), windows.b.rows(), windows.a.toasts()]).toEqual([
      [['one', false]],
      [['one', false]],
      [],
    ]);
  });

  it('have it read when the run is read on its page', async () => {
    const { on, a, b } = pair();
    await fail(on, 'one');
    on.put({ id: 'one', visibility: { read: true } });
    await wait(100);
    expect([a.rows(), b.rows(), a.toasts()]).toEqual([[['one', false]], [['one', false]], []]);
    expect(on.markRead).not.toHaveBeenCalled();
  });

  it('lose it when it is cleared in one, and have it again when that is taken back', async () => {
    const { on, a, b } = pair();
    await fail(on, 'one');
    b.store.remove('run:one');
    await wait(100);
    expect([a.rows(), b.rows(), a.toasts()]).toEqual([[], [], []]);
    expect(b.store.undo()).toBe(true);
    await wait(100);
    expect([a.rows(), b.rows(), a.toasts()]).toEqual([[['one', true]], [['one', true]], []]);
  });

  it('lose it when the history is cleared, and save nothing of it', async () => {
    const { on, a, b } = pair();
    await fail(on, 'one');
    expect(JSON.stringify([a.store.serialise(), b.store.serialise()])).not.toContain('one');
    on.remove('one');
    await wait(100);
    expect([a.rows(), b.rows(), a.toasts()]).toEqual([[], [], []]);
  });
});

describe('a plugin that is muted', () => {
  it('has a row of its own work that is no news, and a toast neither then nor after the mute', async () => {
    const f = follow();
    f.store.mute('alpha');
    await fail(f, 'one', OWN);
    expect([f.rows(), f.toasts()]).toEqual([[['one', false]], []]);
    f.store.unmute('alpha');
    await wait(20_000);
    expect([f.toasts(), f.take.mock.calls, f.markRead.mock.calls]).toEqual([[], [], []]);
  });

  it('loses the toast that stands or waits, for good', async () => {
    const f = follow();
    await fail(f, 'one', OWN);
    f.begin('two', OWN);
    await wait(10_000);
    f.end('two');
    f.store.mute('alpha');
    await wait(100);
    f.store.unmute('alpha');
    await wait(20_000);
    expect(f.toasts()).toEqual([]);
  });

  it('says nothing against what a person started with it', async () => {
    const f = follow();
    f.store.mute('alpha');
    await fail(f, 'one');
    expect([f.toasts(), f.rows()]).toEqual([['one'], [['one', true]]]);
  });
});

describe('which window has the toast', () => {
  it('asks again later when another may be first', async () => {
    const take = vi
      .fn<Take>()
      .mockResolvedValueOnce({ mine: [], later: ['one'] })
      .mockImplementation(all);
    const f = follow({ take });
    f.begin('one');
    await wait(10_000);
    f.end('one');
    await wait(1200);
    expect(f.toasts()).toEqual([]);
    await wait(500);
    expect(f.toasts()).toEqual(['one']);
  });

  it('asks again after a call that failed', async () => {
    const take = vi.fn<Take>().mockRejectedValueOnce(new Error('gone')).mockImplementation(all);
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const f = follow({ take });
    await fail(f, 'one');
    expect(f.toasts()).toEqual(['one']);
    expect(warn).toHaveBeenCalledWith(
      'The host did not say which window tells of a run',
      new Error('gone'),
    );
  });

  it('gives it up while nobody sees the window, and asks again when it is back', async () => {
    const take = vi.fn<Take>(async (ids, _question, isVisible) =>
      isVisible ? { mine: ids, later: [] } : { mine: [], later: ids },
    );
    const f = follow({ take });
    f.begin('bad');
    f.begin('good');
    f.begin('seen');
    await wait(200_000);
    show(false);
    f.end('bad');
    f.end('good', 'succeeded');
    f.end('seen');
    await wait(600_000);
    expect(take.mock.calls).toEqual([[['bad', 'good', 'seen'], false, false, false]]);
    expect(f.toasts()).toEqual([]);
    f.put({ id: 'seen', visibility: { read: true } });
    show(true);
    await wait(100);
    expect(f.toasts()).toEqual(['bad']);
    expect(take.mock.lastCall).toEqual([['bad'], false, true, true]);
  });
});

describe('what else of the window hears of it', () => {
  it('has the bar only count what a toast names, from the end on, and not name it for a moment when it is closed', async () => {
    const f = follow();
    f.begin('one');
    await wait(10_000);
    f.end('one');
    expect(f.bar()).toEqual(['1 failed']);
    await wait(2000);
    expect(f.bar()).toEqual(['1 failed']);
    const bars: string[][] = [];
    f.runs.subscribe(() => bars.push([...f.bar()]));
    f.markRead.mockImplementationOnce(async ([id = '']) => {
      await wait(20);
      f.put({ id, visibility: { read: true } });
    });
    f.store.dismiss('run:one');
    await wait(100);
    expect(bars).not.toContainEqual(['one']);
  });

  it('has the bar name it again when the read mark was refused', async () => {
    const f = follow();
    vi.spyOn(console, 'warn').mockReturnValue(undefined);
    await fail(f, 'one');
    f.markRead.mockRejectedValueOnce(new Error('disk full'));
    f.store.dismiss('run:one');
    await wait(100);
    expect(f.bar()).toEqual(['1 failed']);
    await wait(2000);
    expect(f.bar()).toEqual(['one']);
  });

  it('hears of a refused Clear, and of an Undo that is asked after it', async () => {
    const f = follow();
    await fail(f, 'one');
    f.clear.mockImplementationOnce(async () => {
      await wait(20);
      throw new Error('disk full');
    });
    f.store.clear();
    f.store.undo();
    expect(f.restore).not.toHaveBeenCalled();
    await wait(100);
    expect([f.refused.mock.calls, f.restore.mock.calls.length]).toEqual([[[1, 'clear']], 1]);
    f.restore.mockRejectedValueOnce(new Error('disk full'));
    f.store.clear();
    f.store.undo();
    await wait(100);
    expect(f.refused).toHaveBeenLastCalledWith(1, 'undo');
  });

  it('is not held up by a Clear that is never answered', async () => {
    const f = follow();
    await fail(f, 'one');
    f.clear.mockReturnValueOnce(new Promise<void>(() => undefined));
    f.store.clear();
    f.store.clear();
    await wait(9000);
    expect(f.clear).toHaveBeenCalledTimes(1);
    await wait(2000);
    expect([f.clear.mock.calls.length, f.refused.mock.calls, f.rows()]).toEqual([
      2,
      [[1, 'clear']],
      [],
    ]);
  });

  it('says whether a run of its own is told as failed, once its end is here', async () => {
    const f = follow();
    f.begin('one', { batchSize: 1 });
    f.begin('member', { batchChild: true, parentId: 'one' });
    const failed = f.runs.tellsEnd('one');
    await wait(100);
    f.end('member', 'unknown');
    f.end('one', 'unknown');
    await expect(failed).resolves.toBe(true);

    f.begin('two');
    f.end('two', 'succeeded');
    await expect(f.runs.tellsEnd('two')).resolves.toBe(false);
    const absent = f.runs.tellsEnd('gone');
    await wait(3000);
    await expect(absent).resolves.toBe(false);
  });

  it('says whether it tells of the failed run of a command', async () => {
    const f = follow();
    const since = Date.now();
    await expect(f.runs.tells('alpha', since)).resolves.toBe(false);
    f.begin('one');
    await wait(10_000);
    const told = f.runs.tells('alpha', since);
    f.end('one');
    await wait(1500);
    await expect(told).resolves.toBe(true);
    await expect(f.runs.tells('beta', since)).resolves.toBe(false);
    f.begin('two');
    const short = f.runs.tells('alpha', Date.now());
    f.end('two');
    await wait(3000);
    await expect(short).resolves.toBe(false);
  });
});
