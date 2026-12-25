import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { all, follow, show, START, wait, type Take } from './testing';

beforeEach(() => {
  vi.useFakeTimers({ now: START });
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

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
    await wait(1200);
    expect(f.line()).toBeUndefined();
    await wait(500);
    expect(f.line()).toBe('one failed');
    expect(f.bar()).toEqual(['1 failed']);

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
    expect(f.bar()).toEqual(['1 failed']);
    await wait(3000);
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

  it('gives a notice up while nobody sees the window, and asks again when it is back', async () => {
    const take = vi.fn<Take>(async (ids, _question, isVisible) => (isVisible ? { mine: ids, later: [] } : { mine: [], later: ids }));
    const f = follow({ take });
    f.runs.attach();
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
    expect(f.said).toEqual([]);
    f.put({ id: 'seen', visibility: { read: true } });
    show(true);
    await wait(100);
    expect(f.said).toEqual(['bad failed']);
    expect(take.mock.lastCall).toEqual([['bad'], false, true, true]);
  });

  it('asks again soon, and after a call that failed', async () => {
    const take = vi.fn<Take>().mockRejectedValueOnce(new Error('gone')).mockImplementation(all);
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const f = follow({ take });
    f.runs.attach();
    f.begin('one');
    await wait(10_000);
    f.end('one');
    await wait(1600);
    expect(f.line()).toBe('one failed');
  });

  it('asks for many in parts that the host takes', async () => {
    const f = follow();
    f.runs.attach();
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
    expect(f.line()).toMatch(/^300 failed/u);
  });

  it('does not have the bar name for a moment what was just closed', async () => {
    const f = follow();
    f.runs.attach();
    f.begin('one');
    await wait(10_000);
    f.end('one');
    await wait(2000);
    const bars: string[][] = [];
    f.runs.subscribe(() => bars.push([...f.bar()]));
    f.markRead.mockImplementationOnce(async (id) => {
      await wait(20);
      f.put({ id, visibility: { read: true } });
    });
    f.runs.close(f.runs.getSnapshot()!);
    await wait(100);
    expect(bars).not.toContainEqual(['one']);
  });
});
