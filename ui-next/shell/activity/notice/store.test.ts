import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createActivityFeed, type ActivityFeed, type ActivityRecordLike } from '../../panel/activity';
import { createOperations } from '../../panel/operations';
import { names, task } from '../../panel/operations/testing';
import type { OpenSubject } from '../../panel/subject';
import { segmentsOf, tally } from '../model';
import { lineOf } from './model';
import { createRunNotices } from './store';

const START = Date.UTC(2026, 11, 25, 12);
const iso = (at: number): string => new Date(at).toISOString();

beforeEach(() => {
  vi.useFakeTimers({ now: START });
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

type Take = NonNullable<ActivityFeed['takeNotices']>;
const all: Take = async (ids) => ({ mine: ids, later: [] });

function follow({ take = vi.fn(all), sight = new Set<string>() }: { readonly take?: ReturnType<typeof vi.fn<Take>>; readonly sight?: Set<string> } = {}) {
  let records: readonly ActivityRecordLike[] = [];
  const nothing = async () => undefined;
  const markRead = vi.fn(async (id: string) => {
    put({ id, visibility: { read: true } });
  });
  const control = createActivityFeed({ cancel: nothing, markRead, clear: nothing, restore: nothing });
  const operations = createOperations({ feed: control.feed, resolve: names().resolve });
  operations.attach();
  const open = vi.fn<OpenSubject>();
  const runs = createRunNotices({ operations, take, inSight: ({ id }) => sight.has(id), open });
  const said: string[] = [];
  runs.subscribe(() => {
    const now = runs.getSnapshot();
    const line = now === undefined ? '' : lineOf(now);
    if (line !== (said.at(-1) ?? '')) {
      said.push(line);
    }
  });
  function put(change: Partial<ActivityRecordLike> & { readonly id: string }): void {
    records = records.map((record) => (record.id === change.id ? { ...record, ...change } : record));
    control.push(records);
  }

  return {
    runs, said, take, open, markRead, put,
    begin: (id: string, more: Partial<ActivityRecordLike> = {}) => {
      records = [...records, { ...task(id, { title: id, createdAt: iso(Date.now()) }), actor: { kind: 'you' }, ...more }];
      control.push(records);
    },
    end: (id: string, state: 'failed' | 'succeeded' | 'unknown' = 'failed') => {
      put({ id, finishedAt: iso(Date.now()), task: { state, cancellation: 'unsupported' } });
    },
    line: () => {
      const now = runs.getSnapshot();
      return now === undefined ? undefined : lineOf(now);
    },
    bar: () => segmentsOf(tally(operations.getSnapshot(), { count: 0, running: [], recent: [] } as never), runs.told()).map(({ text }) => text),
  };
}

const wait = async (ms: number) => vi.advanceTimersByTimeAsync(ms);

describe('the notice of a window', () => {
  it('tells once what ended together, and what ended before the window came not at all', async () => {
    const f = follow();
    f.begin('old');
    await wait(60_000);
    f.end('old');
    f.runs.attach();
    f.begin('one');
    f.begin('two');
    await wait(60_000);
    f.end('one');
    await wait(900);
    f.end('two');
    await wait(5000);
    expect(f.said).toEqual(['2 failed: two, one']);
    expect(f.take).toHaveBeenCalledTimes(1);
  });

  it('keeps a failure until it is seen, in any window, and does not tell it again', async () => {
    const f = follow();
    f.runs.attach();
    f.begin('one');
    await wait(10_000);
    f.end('one');
    await wait(600_000);
    expect(f.line()).toBe('one failed');
    f.put({ id: 'one', visibility: { read: true } });
    expect(f.line()).toBeUndefined();
    f.put({ id: 'one', visibility: { read: false } });
    await wait(60_000);
    expect(f.line()).toBeUndefined();
  });

  it('lets a success of minutes go, but not under the pointer', async () => {
    const f = follow();
    f.runs.attach();
    f.begin('one');
    await wait(180_000);
    f.end('one', 'succeeded');
    await wait(5000);
    expect(f.line()).toBe('one succeeded');
    f.runs.hold?.(true);
    await wait(60_000);
    expect(f.line()).toBe('one succeeded');
    f.runs.hold?.(false);
    await wait(8000);
    expect(f.said).toEqual(['one succeeded', '']);
  });

  it('leaves out a run that is on screen, though this window took it', async () => {
    const f = follow({ sight: new Set(['one']) });
    f.runs.attach();
    f.begin('one');
    await wait(10_000);
    f.end('one');
    await wait(5000);
    expect(f.take).toHaveBeenCalledTimes(1);
    expect(f.said).toEqual([]);
  });

  it('leaves it to another window, and asks again while that one may not come', async () => {
    const take = vi.fn<Take>().mockResolvedValueOnce({ mine: [], later: ['one'] }).mockImplementation(all);
    const f = follow({ take });
    f.runs.attach();
    f.begin('one');
    await wait(10_000);
    f.end('one');
    await wait(1500);
    expect(f.line()).toBeUndefined();
    expect(f.bar()).toEqual(['one']);
    await wait(3000);
    expect(f.line()).toBe('one failed');

    const other = follow({ take: vi.fn<Take>(async () => ({ mine: [], later: [] })) });
    other.runs.attach();
    other.begin('one');
    await wait(10_000);
    other.end('one');
    await wait(60_000);
    expect(other.said).toEqual([]);
    expect(other.take).toHaveBeenCalledTimes(1);
  });

  it('tells of a question after half a minute, once, and of its end on its own', async () => {
    const f = follow();
    f.runs.attach();
    f.begin('one', { asking: true, actor: { kind: 'agent' } });
    await wait(29_000);
    expect(f.line()).toBeUndefined();
    await wait(2000);
    expect(f.line()).toBe('one needs an answer');
    f.put({ id: 'one', asking: false });
    expect(f.line()).toBeUndefined();
    await wait(60_000);
    f.end('one');
    await wait(5000);
    expect(f.said).toEqual(['one needs an answer', '']);
  });

  it('has the bar only count what it names, from the end on', async () => {
    const f = follow();
    f.runs.attach();
    f.begin('one');
    await wait(10_000);
    f.end('one');
    expect(f.bar()).toEqual(['1 failed']);
    await wait(2000);
    expect(f.bar()).toEqual(['1 failed']);
    f.runs.open(f.runs.getSnapshot()!, {} as never);
    expect(f.bar()).toEqual(['one']);
    expect(f.open).toHaveBeenCalledWith({ kind: 'host', page: 'operations', params: { id: 'one' } }, {});
  });

  it('marks read what is closed', async () => {
    const f = follow();
    f.runs.attach();
    f.begin('one');
    await wait(10_000);
    f.end('one');
    await wait(2000);
    f.runs.close(f.runs.getSnapshot()!);
    await wait(10);
    expect(f.markRead).toHaveBeenCalledWith('one');
    expect(f.said).toEqual(['one failed', '']);
  });

  it('says whether it tells of the failed run of a command', async () => {
    const f = follow();
    f.runs.attach();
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
