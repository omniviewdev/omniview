// The first screen of a log that follows several sources (LOGS-MS 4.2, D6a): the view holds every line until each source that was started at open has caught up, ended or failed, or 3 s have gone, or 10,000
// lines are held; then the lines are shown in the order of their clocks. The hold is a decision over what the feed lists, and these tests give it the listing and the time.
import { describe, expect, it } from 'vitest';
import { OPENING_CAP, OPENING_MS, OpeningHold } from './openingHold';
import type { LogFeedSource } from './types';

const replaying = (id: string, over: Partial<LogFeedSource> = {}): LogFeedSource => ({
  id,
  state: 'connecting',
  replay: 'replaying',
  ...over,
});
const live = (id: string): LogFeedSource => ({ id, state: 'streaming', replay: 'live' });

describe('the decision', () => {
  it('is that there is nothing to wait for when lines were taken in and no source that was started is replaying, and it is made once', () => {
    const hold = new OpeningHold();
    expect(hold.look([{ id: 'a' }, { id: 'b' }], 0, 0, true)).toBe(false);
    expect(hold.holding).toBe(false);
    expect(hold.over).toBe(true);
    expect(hold.progress).toBeUndefined();
    expect(hold.deadline).toBeUndefined();
    // A source that replays after the decision is not the first screen's to wait for.
    expect(hold.look([replaying('a'), replaying('b')], 10, 0, true)).toBe(false);
    expect(hold.holding).toBe(false);
  });

  it('is not made before a line has been taken in: sources that say nothing of their replay yet are waited for when they say it before their first line', () => {
    const hold = new OpeningHold();
    expect(
      hold.look(
        [
          { id: 'a', state: 'connecting' },
          { id: 'b', state: 'connecting' },
        ],
        0,
        0,
        false,
      ),
    ).toBe(false);
    expect(hold.over).toBe(false);
    expect(hold.holding).toBe(false);
    expect(hold.look([replaying('a'), replaying('b')], 10, 0, false)).toBe(false);
    expect(hold.holding).toBe(true);
    expect(hold.progress).toEqual({ ready: 0, of: 2 });
  });

  it("is made by the first lines taken in: what the sources say after them is not the first screen's", () => {
    const hold = new OpeningHold();
    hold.look([{ id: 'a', state: 'connecting' }], 0, 0, false);
    expect(hold.look([{ id: 'a', state: 'connecting' }], 5, 0, true)).toBe(false);
    expect(hold.over).toBe(true);
    expect(hold.look([replaying('a')], 10, 0, true)).toBe(false);
    expect(hold.holding).toBe(false);
  });

  it('is that there is nothing to wait for when the feed lists nothing and lines were taken in', () => {
    const hold = new OpeningHold();
    expect(hold.look(undefined, 0, 0, true)).toBe(false);
    expect(hold.holding).toBe(false);
    expect(hold.over).toBe(true);
  });

  it('is to hold while a source that was started is replaying: connecting and streaming count, a source that waits, is not openable yet, is known only, or reconnects does not', () => {
    const hold = new OpeningHold();
    hold.look(
      [
        replaying('a'),
        replaying('b', { state: 'streaming' }),
        replaying('c', { state: 'waiting' }),
        replaying('d', { state: 'pending' }),
        replaying('e', { state: 'available' }),
        replaying('f', { state: 'reconnecting' }),
        { id: 'g', state: 'connecting' },
        { id: 'h', state: 'streaming', replay: 'unknown' },
      ],
      100,
      0,
      true,
    );
    expect(hold.holding).toBe(true);
    expect(hold.progress).toEqual({ ready: 0, of: 2 });
    expect(hold.deadline).toBe(100 + OPENING_MS);
  });

  it('waits for a source that is replaying and says nothing of its state', () => {
    const hold = new OpeningHold();
    hold.look([{ id: 'a', replay: 'replaying' }, { id: 'b' }], 0, 0, true);
    expect(hold.progress).toEqual({ ready: 0, of: 1 });
  });
});

describe('the end', () => {
  it('comes when every source has caught up, the look that sees it says so, and the hold does not come back', () => {
    const hold = new OpeningHold();
    hold.look([replaying('a'), replaying('b'), replaying('c')], 0, 0, true);
    expect(hold.look([live('a'), replaying('b'), replaying('c')], 50, 10, true)).toBe(false);
    expect(hold.progress).toEqual({ ready: 1, of: 3 });
    expect(hold.look([live('a'), live('b'), replaying('c')], 60, 20, true)).toBe(false);
    expect(hold.progress).toEqual({ ready: 2, of: 3 });
    expect(hold.look([live('a'), live('b'), live('c')], 70, 30, true)).toBe(true);
    expect(hold.holding).toBe(false);
    expect(hold.progress).toBeUndefined();
    expect(hold.look([live('a'), live('b'), replaying('c')], 80, 30, true)).toBe(false);
    expect(hold.holding).toBe(false);
  });

  it('counts a source as done when it has ended, failed or been removed, when it will say nothing of its replay, when it reconnects, and when the feed no longer lists it', () => {
    const hold = new OpeningHold();
    hold.look(
      [
        replaying('a'),
        replaying('b'),
        replaying('c'),
        replaying('d'),
        replaying('e'),
        replaying('f'),
      ],
      0,
      0,
      true,
    );
    expect(
      hold.look(
        [
          replaying('a', { state: 'ended' }),
          replaying('b', { state: 'failed' }),
          replaying('c', { state: 'removed' }),
          { id: 'd', state: 'streaming', replay: 'unknown' },
          replaying('e', { state: 'reconnecting' }),
        ],
        10,
        0,
        true,
      ),
    ).toBe(true);
  });

  it('comes at 3 s, and not a moment before, whatever the sources say', () => {
    const hold = new OpeningHold();
    hold.look([replaying('a')], 1000, 0, true);
    expect(hold.look([replaying('a')], 1000 + OPENING_MS - 1, 0, true)).toBe(false);
    expect(hold.holding).toBe(true);
    expect(hold.look([replaying('a')], 1000 + OPENING_MS, 0, true)).toBe(true);
    expect(hold.holding).toBe(false);
  });

  it('comes when 10,000 lines are held', () => {
    expect(OPENING_CAP).toBe(10_000);
    const hold = new OpeningHold({ cap: 3 });
    hold.look([replaying('a')], 0, 0, true);
    expect(hold.look([replaying('a')], 1, 2, true)).toBe(false);
    expect(hold.look([replaying('a')], 2, 3, true)).toBe(true);
  });

  it('comes when it is told to: a pause, a clear, the end of the feed, or lines that were shown already, and says whether it was holding', () => {
    const hold = new OpeningHold();
    hold.look([replaying('a')], 0, 0, true);
    expect(hold.end()).toBe(true);
    expect(hold.holding).toBe(false);
    expect(hold.end()).toBe(false);

    const idle = new OpeningHold();
    expect(idle.end()).toBe(false);
    // Told before it ever looked: there is no first screen to wait for.
    expect(idle.look([replaying('a')], 0, 0, true)).toBe(false);
    expect(idle.holding).toBe(false);
  });
});

describe('how far it is', () => {
  it('takes in a source that is listed and replaying while the hold lasts, and says the same object until a number changes', () => {
    const hold = new OpeningHold();
    hold.look([replaying('a')], 0, 0, true);
    const first = hold.progress;
    hold.look([replaying('a')], 10, 5, true);
    expect(hold.progress).toBe(first);
    hold.look([replaying('a'), replaying('b')], 20, 5, true);
    expect(hold.progress).toEqual({ ready: 0, of: 2 });
    expect(hold.progress).not.toBe(first);
    hold.look([live('a'), replaying('b')], 30, 5, true);
    expect(hold.progress).toEqual({ ready: 1, of: 2 });
  });
});
