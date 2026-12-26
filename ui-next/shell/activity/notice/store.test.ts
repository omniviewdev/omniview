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

  describe('of a run that stalls', () => {
    const stands = (f: ReturnType<typeof follow>, stalls: boolean) => {
      f.put({ id: 'one', run: { revision: 1, stalled: stalls } });
    };

    const stalled = async () => {
      const f = follow();
      f.runs.attach();
      f.begin('one');
      stands(f, true);
      await wait(29_000);
      expect(f.line()).toBeUndefined();
      await wait(2000);
      expect(f.line()).toBe('one stalled');
      return f;
    };

    it('comes after half a minute, goes when the run goes on, and does not come again', async () => {
      const f = await stalled();
      stands(f, false);
      expect(f.line()).toBeUndefined();
      stands(f, true);
      await wait(60_000);
      stands(f, false);
      await wait(1000);
      f.end('one', 'succeeded');
      await wait(5000);
      expect(f.said).toEqual(['one stalled', '']);
      expect(f.take).toHaveBeenCalledTimes(1);
    });

    it('stays closed, and leaves the end to a notice of its own', async () => {
      const f = await stalled();
      f.runs.close(f.runs.getSnapshot()!);
      stands(f, false);
      stands(f, true);
      await wait(60_000);
      expect(f.line()).toBeUndefined();
      f.end('one', 'unknown');
      await wait(2000);
      expect(f.said).toEqual(['one stalled', '', 'one outcome unknown']);
    });

    it('comes for a member of a batch once the batch goes on without it, and for its end', async () => {
      const f = follow();
      f.runs.attach();
      f.begin('all', { batchSize: 2 });
      f.begin('one', { batchChild: true, parentId: 'all' });
      stands(f, true);
      await wait(60_000);
      expect(f.line()).toBeUndefined();
      f.end('all', 'succeeded');
      await wait(31_000);
      expect(f.line()).toBe('one stalled');
      f.end('one');
      await wait(2000);
      expect(f.line()).toBe('one failed');
    });

    it('does not come for one that goes on by itself soon, nor for an agent', async () => {
      const f = follow();
      f.runs.attach();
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
      expect(f.line()).toBe('one stalled');
    });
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
    expect(f.markRead).toHaveBeenCalledWith(['one']);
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
    f.markRead.mockImplementationOnce(async ([id]) => {
      await wait(20);
      f.put({ id, visibility: { read: true } });
    });
    f.runs.close(f.runs.getSnapshot()!);
    await wait(100);
    expect(bars).not.toContainEqual(['one']);
  });
});

describe('the notice and a plugin that is muted', () => {
  const OWN = { actor: undefined };
  const fail = async (f: ReturnType<typeof follow>, id: string, more = {}) => {
    f.begin(id, more);
    await wait(10_000);
    f.end(id);
    await wait(2000);
  };

  it('says nothing of its own work, however often it fails, and nothing of it when it is heard again', async () => {
    const f = follow();
    f.runs.attach();
    f.mute(true);
    await fail(f, 'one', OWN);
    await fail(f, 'two', OWN);
    f.mute(false);
    await wait(20_000);
    expect(f.said).toEqual([]);
    expect(f.take).not.toHaveBeenCalled();
    await fail(f, 'three', OWN);
    expect(f.said).toHaveLength(1);
  });

  it('takes away what stands or waits when it is muted, for good', async () => {
    const f = follow();
    f.runs.attach();
    await fail(f, 'one', OWN);
    f.begin('two', OWN);
    await wait(10_000);
    f.end('two');
    f.mute(true);
    expect(f.line()).toBeUndefined();
    f.mute(false);
    await wait(20_000);
    expect(f.line()).toBeUndefined();
  });

  it('still tells of what a person started with it', async () => {
    const f = follow();
    f.runs.attach();
    f.mute(true);
    await fail(f, 'one');
    expect(f.line()).toBe('one failed');
  });

  it('names the plugin of its own work, alone and among several', async () => {
    const f = follow();
    f.runs.attach();
    await fail(f, 'one', OWN);
    expect(f.line()).toBe('one Alpha Cloud failed');
    await fail(f, 'two', OWN);
    expect(f.line()).toBe('2 failed Alpha Cloud: two, one');
    await fail(f, 'three');
    expect(f.line()).toBe('3 failed: three, two (Alpha Cloud), one (Alpha Cloud)');
  });
});

describe('the notice when things come out of order', () => {
  it('does not ask again for a run while its call is out', async () => {
    let answer: (turns: { mine: string[]; later: string[] }) => void = () => undefined;
    const take = vi.fn<Take>().mockImplementationOnce(async () => new Promise((done) => {
      answer = done;
    })).mockResolvedValue({ mine: [], later: [] });
    const f = follow({ take });
    f.runs.attach();
    f.begin('one');
    await wait(10_000);
    f.end('one');
    await wait(1100);
    show(false);
    show(true);
    await wait(100);
    answer({ mine: ['one'], later: [] });
    await wait(100);
    expect(take).toHaveBeenCalledTimes(1);
    expect(f.line()).toBe('one failed');
  });

  it('is not late when the clock is set back', async () => {
    const f = follow();
    f.runs.attach();
    f.begin('one');
    await wait(10_000);
    f.end('one');
    vi.setSystemTime(Date.now() - 3_600_000);
    await wait(1100);
    expect(f.line()).toBe('one failed');
  });

  it('answers a command at once when no run of it can be told of', async () => {
    const f = follow();
    f.runs.attach();
    f.begin('one');
    await wait(2000);
    const answers: boolean[] = [];
    void f.runs.tells('alpha', START).then((is) => answers.push(is));
    await wait(100);
    expect(answers).toEqual([]);
    f.end('one');
    await wait(10);
    expect(answers).toEqual([false]);
  });

  it('names five of many', async () => {
    const f = follow();
    f.runs.attach();
    const ids = Array.from({ length: 500 }, (_, index) => `r${String(index)}`);
    ids.forEach((id) => {
      f.begin(id);
    });
    await wait(10_000);
    ids.forEach((id) => {
      f.end(id);
    });
    await wait(1100);
    expect(f.line()).toMatch(/^500 failed: r\d+(?:, r\d+){4} and 495 more$/u);
  });
});
