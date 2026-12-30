import { describe, expect, it, vi } from 'vitest';
import { createPushLogFeed } from './pushFeed';
import type { LogFeedLine } from './types';

const line = (seq: number, text = `line ${String(seq)}`): LogFeedLine => ({
  seq,
  source: '',
  timestamp: '2026-12-08T10:30:00Z',
  text,
  level: undefined,
});
const lines = (from: number, to: number): LogFeedLine[] =>
  Array.from({ length: to - from + 1 }, (_, index) => line(from + index));
const seqs = (batch: { readonly lines: readonly LogFeedLine[] }): number[] =>
  batch.lines.map((entry) => entry.seq);

describe('createPushLogFeed reading', () => {
  it('gives the lines pushed, oldest first, at most the number asked, and says how many are still held', () => {
    const feed = createPushLogFeed();
    feed.push(lines(1, 5));
    const first = feed.read(2);
    expect(seqs(first)).toEqual([1, 2]);
    expect(first.held).toBe(3);
    const rest = feed.read(100);
    expect(seqs(rest)).toEqual([3, 4, 5]);
    expect(rest.held).toBe(0);
    expect(feed.read(100)).toEqual({ lines: [], dropped: 0, held: 0 });
  });

  it('gives the very line objects it was given: the view compares them by identity', () => {
    const feed = createPushLogFeed();
    const given = line(1);
    feed.push([given]);
    expect(feed.read(10).lines[0]).toBe(given);
  });

  it('keeps the order across pushes and reads that interleave and wrap the ring', () => {
    const feed = createPushLogFeed({ maxHeld: 8 });
    const read: number[] = [];
    let next = 1;
    for (let round = 0; round < 200; round += 1) {
      const pushed = (round % 5) + 1;
      feed.push(lines(next, next + pushed - 1));
      next += pushed;
      read.push(...seqs(feed.read((round % 3) + 1)));
    }

    read.push(...seqs(feed.read(1000)));
    // The bound is 8 and a round pushes more than it reads, so the oldest were let go of along the way: what was read is in order and once each, and with what was dropped it accounts for every line.
    const dropped = feed.stats().dropped;
    expect(dropped).toBeGreaterThan(0);
    expect(read).toEqual([...read].sort((a, b) => a - b));
    expect(new Set(read).size).toBe(read.length);
    expect(read.length + dropped).toBe(next - 1);
  });

  it('floors a bound that is less than one line to one line', () => {
    const feed = createPushLogFeed({ maxHeld: 0 });
    feed.push(lines(1, 3));
    expect(seqs(feed.read(10))).toEqual([3]);
    expect(feed.stats().dropped).toBe(2);
  });
});

describe('createPushLogFeed waking the reader', () => {
  it('wakes once for a batch of lines, and again only after a read', () => {
    const feed = createPushLogFeed();
    const listener = vi.fn();
    feed.subscribe(listener);
    feed.push(lines(1, 3));
    feed.push(lines(4, 6));
    expect(listener).toHaveBeenCalledTimes(1);
    feed.read(2);
    feed.push(lines(7, 7));
    expect(listener).toHaveBeenCalledTimes(2);
  });

  it('does not wake for a push of nothing, nor for a drop, which holds no line', () => {
    const feed = createPushLogFeed();
    const listener = vi.fn();
    feed.subscribe(listener);
    feed.push([]);
    feed.drop(3);
    expect(listener).not.toHaveBeenCalled();
  });

  it('stops telling a listener that unsubscribed, and a listener that unsubscribes while it is told does not hide the call from the others', () => {
    const feed = createPushLogFeed();
    const second = vi.fn();
    const stopFirst = feed.subscribe(() => {
      stopFirst();
    });
    feed.subscribe(second);
    feed.push(lines(1, 1));
    expect(second).toHaveBeenCalledTimes(1);
    feed.read(1);
    feed.push(lines(2, 2));
    expect(second).toHaveBeenCalledTimes(2);
  });
});

describe('createPushLogFeed bounding what it holds', () => {
  it('keeps the newest lines past the bound, and counts the ones it let go of: the view is told with the first line it reads after', () => {
    const feed = createPushLogFeed({ maxHeld: 3 });
    feed.push(lines(1, 5));
    expect(feed.stats()).toEqual({ received: 5, dropped: 2, held: 3, live: undefined });
    const batch = feed.read(10);
    expect(seqs(batch)).toEqual([3, 4, 5]);
    expect(batch.dropped).toBe(2);
    feed.push(lines(6, 6));
    expect(feed.read(10).dropped).toBe(0);
  });

  it('says lines were dropped across several pushes as one count, and no more than once', () => {
    const feed = createPushLogFeed({ maxHeld: 2 });
    feed.push(lines(1, 3));
    feed.push(lines(4, 5));
    const batch = feed.read(10);
    expect(seqs(batch)).toEqual([4, 5]);
    expect(batch.dropped).toBe(3);
    expect(feed.stats().dropped).toBe(3);
  });

  it('counts lines the producer lost as received and dropped, and tells the view ahead of the first line that comes after', () => {
    const feed = createPushLogFeed();
    feed.push(lines(1, 2));
    expect(seqs(feed.read(10))).toEqual([1, 2]);
    feed.drop(40);
    // A read that takes no line has nothing to say the drop ahead of: it is kept for the one that does.
    expect(feed.read(10)).toEqual({ lines: [], dropped: 0, held: 0 });
    feed.push([line(43)]);
    const batch = feed.read(10);
    expect(seqs(batch)).toEqual([43]);
    expect(batch.dropped).toBe(40);
    expect(feed.stats()).toMatchObject({ received: 43, dropped: 40 });
  });

  it('reads a stream of a million lines as it comes, the ring wrapping over and over, with nothing held and nothing dropped', () => {
    const feed = createPushLogFeed({ maxHeld: 1_000_000 });
    let next = 1;
    for (let round = 0; round < 20_000; round += 1) {
      feed.push(lines(next, next + 49));
      next += 50;
      expect(feed.read(50).lines).toHaveLength(50);
    }

    expect(feed.stats()).toMatchObject({ received: 1_000_000, dropped: 0, held: 0 });
  });
});

describe('createPushLogFeed pausing', () => {
  it('holds the lines back while it is paused and gives them when it is resumed, telling the listeners at each change', () => {
    const feed = createPushLogFeed();
    const listener = vi.fn();
    feed.subscribe(listener);
    feed.pause();
    expect(feed.getSnapshot()).toEqual({ state: 'paused', paused: true, cause: undefined });
    expect(listener).toHaveBeenCalledTimes(1);
    feed.push(lines(1, 3));
    expect(feed.read(10)).toEqual({ lines: [], dropped: 0, held: 3 });
    expect(feed.stats().held).toBe(3);
    feed.resume();
    expect(listener).toHaveBeenCalledTimes(3);
    expect(feed.getSnapshot()).toEqual({ state: 'streaming', paused: false, cause: undefined });
    expect(seqs(feed.read(10))).toEqual([1, 2, 3]);
  });

  it('still drops the oldest past the bound while it is paused, and says so when it is resumed', () => {
    const feed = createPushLogFeed({ maxHeld: 2 });
    feed.pause();
    feed.push(lines(1, 4));
    feed.resume();
    const batch = feed.read(10);
    expect(seqs(batch)).toEqual([3, 4]);
    expect(batch.dropped).toBe(2);
  });

  it('says nothing for a pause that is on, or a resume that is not needed', () => {
    const feed = createPushLogFeed();
    const listener = vi.fn();
    feed.subscribe(listener);
    feed.resume();
    feed.pause();
    feed.pause();
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it("stays paused when its stream ends while the reader holds it: the pause is the reader's, whatever the state says", () => {
    const feed = createPushLogFeed();
    feed.pause();
    feed.push(lines(1, 1));
    feed.setState('ended');
    expect(feed.getSnapshot()).toEqual({ state: 'ended', paused: true, cause: undefined });
    expect(feed.read(10).lines).toEqual([]);
    feed.resume();
    expect(feed.getSnapshot()).toEqual({ state: 'ended', paused: false, cause: undefined });
    expect(seqs(feed.read(10))).toEqual([1]);
  });
});

describe('createPushLogFeed saying where the stream is', () => {
  it('starts where it is told and says each change to every listener, with the same snapshot object until one', () => {
    const feed = createPushLogFeed({ state: 'starting' });
    const listener = vi.fn();
    feed.subscribe(listener);
    const before = feed.getSnapshot();
    expect(before).toEqual({ state: 'starting', paused: false, cause: undefined });
    expect(feed.getSnapshot()).toBe(before);
    feed.setState('streaming');
    expect(listener).toHaveBeenCalledTimes(1);
    expect(feed.getSnapshot()).not.toBe(before);
    expect(feed.getSnapshot()).toEqual({ state: 'streaming', paused: false, cause: undefined });
  });

  it('says nothing when the state it is told is the one it has', () => {
    const feed = createPushLogFeed();
    const listener = vi.fn();
    feed.subscribe(listener);
    const before = feed.getSnapshot();
    feed.setState('streaming');
    expect(listener).not.toHaveBeenCalled();
    expect(feed.getSnapshot()).toBe(before);
  });

  it('carries the cause of a failure, and drops it when the stream moves on', () => {
    const feed = createPushLogFeed();
    const listener = vi.fn();
    feed.subscribe(listener);
    const cause = { stage: 'session', message: 'The stream was lost.' } as const;
    feed.setState('failed', cause);
    expect(feed.getSnapshot()).toEqual({ state: 'failed', paused: false, cause });
    feed.setState('failed', { stage: 'session', message: 'Lost again.' });
    expect(listener).toHaveBeenCalledTimes(2);
    feed.setState('streaming', cause);
    expect(feed.getSnapshot().cause).toBeUndefined();
  });

  it('keeps the lines it holds when the stream ends: they are read as before', () => {
    const feed = createPushLogFeed();
    feed.push(lines(1, 2));
    feed.setState('ended');
    expect(seqs(feed.read(10))).toEqual([1, 2]);
  });

  it('says no line is live: the producer says nothing of replays, so the view has no rate to show', () => {
    const feed = createPushLogFeed();
    feed.push(lines(1, 10));
    expect(feed.stats().live).toBeUndefined();
  });
});
