// The ordering stage of a log that follows several sources (LOGS-MS 4.2): per-source queues, a k-way merge by the lines' own clocks, released a short hold after they were read. The stage is the model's, and
// these tests drive it alone: the clock is a number they pass, so every assertion is about which lines go when, never about time passing.
import { describe, expect, it } from 'vitest';
import {
  HELD_CAP,
  HOLD_MS,
  OrderStage,
  REPLAY_BLOCK_MS,
  SKEW_MS,
  type StageSink,
} from './orderStage';
import type { LogFeedLine } from './types';

const BASE = Date.UTC(2024, 0, 15, 10, 30, 0);
let sequence = 0;

/** A line of `slot`'s source, written `ms` after the base instant ('' for a line with no time). */
function line(
  slot: number,
  ms: number | undefined,
  text = `${String(slot)}@${String(ms)}`,
  extra: Partial<LogFeedLine> = {},
): LogFeedLine {
  sequence += 1;
  return {
    seq: sequence,
    source: `s${String(slot)}`,
    timestamp: ms === undefined ? '' : new Date(BASE + ms).toISOString(),
    text,
    level: undefined,
    ...extra,
  };
}

class Collector implements StageSink {
  readonly out: string[] = [];
  line = (given: LogFeedLine): void => {
    this.out.push(given.text);
  };

  joined = (slot: number, lines: number): void => {
    this.out.push(`[s${String(slot)} joined, ${String(lines)}]`);
  };
}

/** Releases what is due at `now`, as the model's frame does: until the stage has nothing more to give. */
function release(stage: OrderStage, now: number, limit = 10_000): string[] {
  const sink = new Collector();
  while (stage.release(now, sink, limit)) {
    // The limit stopped the pass: ask again, as the next frame does.
  }

  return sink.out;
}

describe('the hold', () => {
  it('holds a line for 150 ms after the frame that read it, and not a moment more', () => {
    expect(HOLD_MS).toBe(150);
    const stage = new OrderStage();
    stage.ingest(line(1, 100), 1, 1000, false, false);
    expect(stage.held).toBe(1);
    expect(release(stage, 1000 + HOLD_MS - 1)).toEqual([]);
    expect(stage.held).toBe(1);
    expect(release(stage, 1000 + HOLD_MS)).toEqual(['1@100']);
    expect(stage.held).toBe(0);
  });

  it('says when the next line is due, and nothing when none is held', () => {
    const stage = new OrderStage();
    expect(stage.wake()).toBeUndefined();
    stage.ingest(line(1, 100), 1, 1000, false, false);
    stage.ingest(line(2, 120), 2, 1040, false, false);
    expect(stage.wake()).toBe(1000 + HOLD_MS);
    release(stage, 1000 + HOLD_MS);
    expect(stage.wake()).toBe(1040 + HOLD_MS);
    release(stage, 1040 + HOLD_MS);
    expect(stage.wake()).toBeUndefined();
  });

  it('is skipped for lines read while the feed still holds more: they are due at once', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 100), 1, 1000, true, false);
    stage.ingest(line(2, 90), 2, 1000, true, false);
    expect(release(stage, 1000)).toEqual(['2@90', '1@100']);
  });
});

describe('the order of the lines', () => {
  it('puts lines that arrive within the hold in the order of their clocks, a line that is not due yet before one that is when its clock is earlier', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 200), 1, 0, false, false);
    // Read 100 ms later, so it is not due when the first is: its clock is earlier, and it goes first.
    stage.ingest(line(2, 100), 2, 100, false, false);
    expect(release(stage, HOLD_MS)).toEqual(['2@100', '1@200']);
  });

  it("never reorders the lines of a source: a line older than the one before it takes that line's place in the order", () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 100, 'first'), 1, 0, false, false);
    stage.ingest(line(1, 50, 'older'), 1, 0, false, false);
    stage.ingest(line(2, 75, 'other'), 2, 0, false, false);
    stage.ingest(line(1, 200, 'last'), 1, 0, false, false);
    expect(release(stage, HOLD_MS)).toEqual(['other', 'first', 'older', 'last']);
  });

  it('keeps a line that has no time next to the line before it in its source, and takes the key of the line read before it when it is the first of its source', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 100, 'a1'), 1, 0, false, false);
    stage.ingest(line(1, undefined, 'a2 unstamped'), 1, 0, false, false);
    stage.ingest(line(2, 150, 'b1'), 2, 0, false, false);
    stage.ingest(line(3, undefined, 'c1 unstamped, first of its source'), 3, 0, false, false);
    stage.ingest(line(1, 200, 'a3'), 1, 0, false, false);
    // c1 took the key of b1, the line read before it (150): it goes with it, after a2 (100) and before a3 (200).
    expect(release(stage, HOLD_MS)).toEqual([
      'a1',
      'a2 unstamped',
      'b1',
      'c1 unstamped, first of its source',
      'a3',
    ]);
  });

  it('breaks a tie by the source of the line released last, then by arrival', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 100, 'a1'), 1, 0, false, false);
    stage.ingest(line(2, 100, 'b1'), 2, 0, false, false);
    stage.ingest(line(1, 100, 'a2'), 1, 0, false, false);
    stage.ingest(line(2, 100, 'b2'), 2, 0, false, false);
    expect(release(stage, HOLD_MS)).toEqual(['a1', 'a2', 'b1', 'b2']);
  });

  it('keeps the order of arrival for lines that have no time of their own: their keys are alike, and they are not gathered by source', () => {
    const stage = new OrderStage();
    const first = ['a1', 'b1', 'a2', 'b2', 'a3', 'b3'];
    for (const text of first) {
      stage.ingest(
        line(text.startsWith('a') ? 1 : 2, undefined, text),
        text.startsWith('a') ? 1 : 2,
        0,
        false,
        false,
      );
    }

    expect(release(stage, HOLD_MS)).toEqual(first);
    // The source that wrote last is not given the next lines for it.
    const later = ['b4', 'a4', 'b5', 'a5'];
    for (const text of later) {
      stage.ingest(
        line(text.startsWith('a') ? 1 : 2, undefined, text),
        text.startsWith('a') ? 1 : 2,
        200,
        false,
        false,
      );
    }

    expect(release(stage, 200 + HOLD_MS)).toEqual(later);
  });

  it('follows the same rule for three sources that share a millisecond: the source of the line released last is not the source of the one released before it, and the lines of the others go by arrival', () => {
    // The first pass releases the lines of x and q that are due, q last. In the second pass x has the earliest key; then c and q tie at 300, and the source that was released last is x, whose lines have
    // another key: c arrived before q, so c goes first. Two more sources hold lines with later keys, so that the merge has more than three queues.
    const stage = new OrderStage();
    stage.ingest(line(1, 50, 'x_old'), 1, 0, false, false);
    stage.ingest(line(2, 100, 'q_old'), 2, 0, false, false);
    stage.ingest(line(4, 320, 'y1'), 4, 100, false, false);
    stage.ingest(line(3, 300, 'c1'), 3, 100, false, false);
    stage.ingest(line(5, 340, 'z1'), 5, 100, false, false);
    stage.ingest(line(2, 300, 'q_new'), 2, 100, false, false);
    stage.ingest(line(1, 250, 'x_new'), 1, 100, false, false);
    expect(release(stage, HOLD_MS)).toEqual(['x_old', 'q_old']);
    expect(release(stage, 100 + HOLD_MS)).toEqual(['x_new', 'c1', 'q_new', 'y1', 'z1']);
  });

  it('merges any number of sources into one sequence in the order of the clocks', () => {
    const stage = new OrderStage();
    const clocks = [[10, 40, 70, 100], [20, 30, 90], [5, 60, 65, 95, 110], [50]];
    clocks.forEach((list, index) => {
      list.forEach((ms) => {
        stage.ingest(line(index + 1, ms, String(ms)), index + 1, 0, false, false);
      });
    });
    expect(release(stage, HOLD_MS).map(Number)).toEqual([
      5, 10, 20, 30, 40, 50, 60, 65, 70, 90, 95, 100, 110,
    ]);
  });

  it('appends a line that comes too late for its place: it is released after the lines that went before it, in its own time', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 1000, 'on time'), 1, 0, false, false);
    expect(release(stage, HOLD_MS)).toEqual(['on time']);
    stage.ingest(line(2, 500, 'late'), 2, 160, false, false);
    expect(release(stage, 160 + HOLD_MS - 1)).toEqual([]);
    expect(release(stage, 160 + HOLD_MS)).toEqual(['late']);
  });

  it('releases a late line at once when a line that is due has a clock after it', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 1000, 'due'), 1, 0, false, false);
    stage.ingest(line(2, 900, 'late, read a moment ago'), 2, 100, false, false);
    expect(release(stage, HOLD_MS)).toEqual(['late, read a moment ago', 'due']);
  });

  it('holds a line whose clock is after every line that is due until it is due itself', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 100, 'early'), 1, 0, false, false);
    stage.ingest(line(2, 300, 'later'), 2, 100, false, false);
    expect(release(stage, HOLD_MS)).toEqual(['early']);
    expect(release(stage, 100 + HOLD_MS)).toEqual(['later']);
  });
});

describe("a source whose clock is not the others'", () => {
  it('does not set the bound when it runs more than 150 ms ahead of the median: the lines of the others are released in order and are not hurried, and its own go when they are due, after theirs', () => {
    expect(SKEW_MS).toBe(150);
    const stage = new OrderStage();
    stage.ingest(line(1, 1000, 'x1'), 1, 0, false, false);
    stage.ingest(line(2, 1010, 'y1'), 2, 0, false, false);
    stage.ingest(line(3, 6000, 'z1, five seconds ahead'), 3, 0, false, false);
    stage.ingest(line(1, 1100, 'x2'), 1, 100, false, false);
    stage.ingest(line(2, 1120, 'y2'), 2, 100, false, false);
    // x1 and y1 are due; z1 is too, and its clock would release x2 and y2 before they are due and before a line between them can come, so it does not set the bound. It goes because it is due, after the lines that go by the bound.
    expect(release(stage, HOLD_MS)).toEqual(['x1', 'y1', 'z1, five seconds ahead']);
    expect(stage.held).toBe(2);
    expect(release(stage, 100 + HOLD_MS)).toEqual(['x2', 'y2']);
    expect(stage.held).toBe(0);
  });

  it('releases a line of the source that runs ahead only when it is due, though the merge has just released an older line of it that was', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 1000, 'x1'), 1, 0, false, false);
    stage.ingest(line(2, 1010, 'y1'), 2, 0, false, false);
    stage.ingest(line(3, 900, 'z1, old'), 3, 0, false, false);
    stage.ingest(line(3, 700_000, 'z2, ten minutes ahead'), 3, 100, false, false);
    // z1 is before the bound and goes with the others; z2 is the line that makes the source run ahead, and is not due.
    expect(release(stage, HOLD_MS)).toEqual(['z1, old', 'x1', 'y1']);
    expect(stage.held).toBe(1);
    expect(release(stage, 100 + HOLD_MS)).toEqual(['z2, ten minutes ahead']);
  });

  describe('under load', () => {
    const FRAME = 16;

    /** Three sources write a line each every frame, the clock of the third ten minutes ahead; what the stage releases is noted with the time of the pass: how long each line waited, from its read to its release. */
    function simulate(options: ConstructorParameters<typeof OrderStage>[0]) {
      const stage = new OrderStage(options);
      const readAt = new Map<string, number>();
      const releasedAt = new Map<string, number>();
      const pass = (now: number) => {
        for (const text of release(stage, now)) {
          releasedAt.set(text, now);
        }
      };

      for (let step = 0; step < 80; step += 1) {
        const now = step * FRAME;
        for (const [slot, offset] of [
          [1, 0],
          [2, 7],
          [3, 600_000],
        ] as const) {
          const text = `s${String(slot)}#${String(step)}`;
          stage.ingest(line(slot, now + offset, text), slot, now, false, false);
          readAt.set(text, now);
        }

        pass(now);
      }

      for (let now = 80 * FRAME; now <= 80 * FRAME + HOLD_MS + FRAME; now += FRAME) {
        pass(now);
      }

      const waited = (slot: number) =>
        [...readAt]
          .filter(([text]) => text.startsWith(`s${String(slot)}#`))
          .map(([text, at]) => (releasedAt.get(text) ?? Number.NaN) - at);
      return { waited, lines: readAt.size, released: releasedAt.size };
    }

    it('holds no line of a source that runs ten minutes ahead for more than the hold and a frame, and the others wait the hold and no less', () => {
      const { waited, lines, released } = simulate({});
      expect(released).toBe(lines);
      for (const slot of [1, 2, 3]) {
        for (const wait of waited(slot)) {
          expect(wait).toBeGreaterThanOrEqual(HOLD_MS);
          expect(wait).toBeLessThanOrEqual(HOLD_MS + FRAME);
        }
      }
    });

    it('does not let the cap push out the lines of the others before they are due: the lines of the source ahead do not pile up to reach it', () => {
      // The lines that are held at any moment are those of the last 160 ms: 33 of them.
      const { waited } = simulate({ cap: 40 });
      for (const slot of [1, 2]) {
        for (const wait of waited(slot)) {
          expect(wait).toBeGreaterThanOrEqual(HOLD_MS);
        }
      }
    });
  });

  it('keeps the lines of the others in order while the ahead source goes on writing', () => {
    const stage = new OrderStage();
    const out: string[] = [];
    for (let step = 0; step < 6; step += 1) {
      const at = step * 100;
      stage.ingest(line(1, at + 10, `x${String(step)}`), 1, at, false, false);
      stage.ingest(line(2, at + 20, `y${String(step)}`), 2, at, false, false);
      stage.ingest(line(3, at + 5000, `z${String(step)}`), 3, at, false, false);
      out.push(...release(stage, at));
    }

    out.push(...release(stage, 5 * 100 + HOLD_MS));
    const others = out.filter((text) => !text.startsWith('z'));
    expect(others).toEqual([
      'x0',
      'y0',
      'x1',
      'y1',
      'x2',
      'y2',
      'x3',
      'y3',
      'x4',
      'y4',
      'x5',
      'y5',
    ]);
    expect(out.indexOf('z0')).toBeGreaterThan(-1);
  });

  it('does not hold a lagging source back or hurry the others: its lines carry clocks before the bound and are appended as they come', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 5000, 'x1'), 1, 0, false, false);
    stage.ingest(line(2, 5010, 'y1'), 2, 0, false, false);
    stage.ingest(line(3, 3000, 'w1, two seconds behind'), 3, 0, false, false);
    expect(release(stage, HOLD_MS)).toEqual(['w1, two seconds behind', 'x1', 'y1']);
    stage.ingest(line(1, 5100, 'x2'), 1, 200, false, false);
    stage.ingest(line(3, 3100, 'w2'), 3, 210, false, false);
    expect(release(stage, 200 + HOLD_MS)).toEqual(['w2', 'x2']);
  });
});

describe('the cap', () => {
  it('holds 8,000 lines at most and releases the oldest by clock past it', () => {
    expect(HELD_CAP).toBe(8000);
    const stage = new OrderStage({ cap: 3 });
    // Nothing is due, and the clocks of the second source are all after the first source's.
    for (const ms of [100, 200, 300]) {
      stage.ingest(line(1, ms), 1, 0, false, false);
    }

    stage.ingest(line(2, 150), 2, 0, false, false);
    stage.ingest(line(2, 250), 2, 0, false, false);
    expect(release(stage, 0)).toEqual(['1@100', '2@150']);
    expect(stage.held).toBe(3);
  });
});

describe('the whole of what is held', () => {
  it('goes at once, in the order of the clocks, when it is flushed (a pause, the end of the feed)', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 300), 1, 0, false, false);
    stage.ingest(line(2, 100), 2, 0, false, false);
    stage.ingest(line(1, 400), 1, 0, false, false);
    stage.flush();
    expect(release(stage, 0)).toEqual(['2@100', '1@300', '1@400']);
    expect(stage.held).toBe(0);
    // And the flush is over: a line read after it is held as any other.
    stage.ingest(line(2, 500), 2, 10, false, false);
    expect(release(stage, 10)).toEqual([]);
  });

  it('is forgotten by discard, and the clocks go on from where they were', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 300), 1, 0, false, false);
    stage.ingest(line(2, 100), 2, 0, false, false);
    stage.discard();
    expect(stage.held).toBe(0);
    expect(stage.wake()).toBeUndefined();
    expect(release(stage, 10_000)).toEqual([]);
    stage.ingest(line(1, 10, 'older than before the discard'), 1, 20_000, false, false);
    expect(release(stage, 20_000 + HOLD_MS)).toEqual(['older than before the discard']);
  });

  it('is kept back while the stage holds for the first screen, and goes in the order of the clocks when it stops', () => {
    const stage = new OrderStage();
    stage.hold(true);
    stage.ingest(line(1, 300), 1, 0, false, false);
    stage.ingest(line(2, 100), 2, 0, false, false);
    expect(release(stage, 100_000)).toEqual([]);
    expect(stage.wake()).toBeUndefined();
    stage.hold(false);
    stage.flush();
    expect(release(stage, 100_000)).toEqual(['2@100', '1@300']);
  });

  it('is released in slices when it is asked to, and says when more is left', () => {
    const stage = new OrderStage();
    for (let ms = 0; ms < 5; ms += 1) {
      stage.ingest(line(1, ms), 1, 0, false, false);
    }

    const sink = new Collector();
    expect(stage.release(HOLD_MS, sink, 2)).toBe(true);
    expect(sink.out).toEqual(['1@0', '1@1']);
    expect(stage.release(HOLD_MS, sink, 2)).toBe(true);
    expect(stage.release(HOLD_MS, sink, 2)).toBe(false);
    expect(sink.out).toEqual(['1@0', '1@1', '1@2', '1@3', '1@4']);
  });
});

describe('the replay of a source that joins after the log began', () => {
  /** A source that came after lines were shown (`late`), and whose lines say they are its replay. */
  const replay = (slot: number, ms: number, text: string) => line(slot, ms, text, { replay: true });

  it('is held back from the merge while it comes, and goes as one block after a marker when the source says it is over', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 1000, 'a1'), 1, 0, false, true);
    stage.ingest(replay(2, 100, 'r1'), 2, 0, false, true);
    stage.ingest(replay(2, 200, 'r2'), 2, 0, false, true);
    expect(stage.collecting).toEqual([2]);
    expect(release(stage, HOLD_MS)).toEqual(['a1']);
    stage.ingest(line(1, 1100, 'a2'), 1, 200, false, false);
    stage.settle(2);
    expect(stage.collecting).toEqual([]);
    // The block, as one, ahead of the lines that wait: a2 is not due yet, and the block does not wait for it.
    expect(release(stage, 200)).toEqual(['[s2 joined, 2]', 'r1', 'r2']);
    expect(release(stage, 200 + HOLD_MS)).toEqual(['a2']);
  });

  it('ends when a line of the source that is not flagged comes: what follows the replay is live, and merges with the others', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 1000, 'a1'), 1, 0, false, true);
    stage.ingest(replay(2, 100, 'r1'), 2, 0, false, true);
    stage.ingest(line(2, 1050, 'live'), 2, 0, false, true);
    expect(stage.collecting).toEqual([]);
    expect(release(stage, HOLD_MS)).toEqual(['[s2 joined, 1]', 'r1', 'a1', 'live']);
  });

  it('ends after 3 s even when the source never says it is over, and then what it sends is not held again', () => {
    expect(REPLAY_BLOCK_MS).toBe(3000);
    const stage = new OrderStage();
    stage.ingest(line(1, 1000, 'a1'), 1, 0, false, true);
    stage.ingest(replay(2, 100, 'r1'), 2, 0, false, true);
    expect(release(stage, REPLAY_BLOCK_MS - 1)).toEqual(['a1']);
    expect(stage.wake()).toBe(REPLAY_BLOCK_MS);
    expect(release(stage, REPLAY_BLOCK_MS)).toEqual(['[s2 joined, 1]', 'r1']);
    // The source goes on flagging its lines; it is still the replay it was, and is not collected again.
    stage.ingest(replay(2, 3100, 'r2'), 2, 3100, false, true);
    expect(stage.collecting).toEqual([]);
    expect(release(stage, 3100 + HOLD_MS)).toEqual(['r2']);
  });

  it('is not held for a source that was there when the log began: its flagged lines merge with the others', () => {
    const stage = new OrderStage();
    stage.ingest(replay(1, 200, 'p1'), 1, 0, false, false);
    stage.ingest(replay(2, 100, 'q1'), 2, 0, false, false);
    expect(stage.collecting).toEqual([]);
    expect(release(stage, HOLD_MS)).toEqual(['q1', 'p1']);
  });

  it('goes at once, block first, when the stage is flushed', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 1000, 'a1'), 1, 0, false, true);
    stage.ingest(replay(2, 100, 'r1'), 2, 0, false, true);
    stage.flush();
    expect(release(stage, 0)).toEqual(['[s2 joined, 1]', 'r1', 'a1']);
  });

  it('is cut at the cap: a replay that fills the stage is released as the block it has, and what the source sends after it merges with the rest', () => {
    const stage = new OrderStage({ cap: 2 });
    stage.ingest(line(1, 1000, 'a1'), 1, 0, false, true);
    for (const ms of [100, 200, 300]) {
      stage.ingest(replay(2, ms, `r${String(ms)}`), 2, 0, false, true);
    }

    expect(stage.collecting).toEqual([]);
    expect(release(stage, 0)).toEqual(['[s2 joined, 2]', 'r100', 'r200']);
    expect(stage.held).toBe(2);
  });

  it('is one block for a source: a later burst of flagged lines is a burst of lines', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 1000, 'a1'), 1, 0, false, true);
    stage.ingest(replay(2, 100, 'r1'), 2, 0, false, true);
    stage.settle(2);
    release(stage, 0);
    stage.ingest(replay(2, 1200, 'again'), 2, 500, false, true);
    expect(stage.collecting).toEqual([]);
    // a1 was not due before: it goes now, ahead of the burst by its clock, and the burst is no block.
    expect(release(stage, 500 + HOLD_MS)).toEqual(['a1', 'again']);
  });

  it('counts the block from its first flagged line: a line of the source before it that is not flagged is an ordinary line, and goes ahead of the marker', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 1000, 'a1'), 1, 0, false, true);
    stage.ingest(line(2, 90, 'its own word, not flagged'), 2, 0, false, true);
    for (const ms of [100, 110, 120]) {
      stage.ingest(replay(2, ms, `r${String(ms)}`), 2, 0, false, true);
    }

    stage.settle(2);
    // The block is the three flagged lines, all of them: the marker says three and three follow it.
    expect(release(stage, 0)).toEqual([
      'its own word, not flagged',
      '[s2 joined, 3]',
      'r100',
      'r110',
      'r120',
    ]);
    expect(stage.held).toBe(1);
  });

  it('keeps the lines of the source in the order it wrote them when the release stops inside the lines before the block and inside the block', () => {
    const stage = new OrderStage();
    stage.ingest(line(2, 80, 'w1'), 2, 0, false, true);
    stage.ingest(line(2, 85, 'w2'), 2, 0, false, true);
    for (const ms of [100, 110, 120]) {
      stage.ingest(replay(2, ms, `r${String(ms)}`), 2, 0, false, true);
    }

    stage.settle(2);
    const sink = new Collector();
    // The first two lines are the source's own; the marker follows them, and the block follows the marker, whichever call gives it.
    expect(stage.release(0, sink, 2)).toBe(true);
    expect(sink.out).toEqual(['w1', 'w2', '[s2 joined, 3]']);
    expect(stage.release(0, sink, 2)).toBe(true);
    expect(sink.out).toEqual(['w1', 'w2', '[s2 joined, 3]', 'r100', 'r110']);
    expect(stage.release(0, sink, 2)).toBe(false);
    expect(sink.out).toEqual(['w1', 'w2', '[s2 joined, 3]', 'r100', 'r110', 'r120']);
  });
});

describe('whatever the sources write', () => {
  /** A small seeded generator (mulberry32): the same seed makes the same input. */
  function seeded(seed: number): () => number {
    let state = seed >>> 0;
    return () => {
      state = (state + 0x6d2b79f5) >>> 0;
      let t = state;
      t = Math.imul(t ^ (t >>> 15), t | 1);
      t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }

  it.each([1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12])(
    'releases each line once, and the lines of each source in the order they were read, though the clocks are skewed, some lines have no time, the release is cut in slices and the stage is flushed (seed %i)',
    (seed) => {
      const random = seeded(seed);
      const sources = 2 + Math.floor(random() * 5);
      // One clock in three is far off: ten minutes fast, or three seconds slow.
      const offsets = Array.from({ length: sources }, () =>
        random() < 0.33 ? (random() < 0.5 ? 600_000 : -3000) : Math.floor(random() * 200) - 100,
      );
      const stage = new OrderStage({ cap: 40 });
      const read = new Map<number, string[]>();
      const out: Array<{ readonly slot: number; readonly text: string }> = [];
      const sink: StageSink = {
        line: (given, slot) => {
          out.push({ slot, text: given.text });
        },
        joined: () => undefined,
      };
      const drain = (now: number) => {
        while (stage.release(now, sink, 1 + Math.floor(random() * 7))) {
          // The slice stopped the pass: the next frame asks again.
        }
      };

      for (let frame = 0; frame < 150; frame += 1) {
        const now = frame * 16;
        const count = Math.floor(random() * 14);
        for (let index = 0; index < count; index += 1) {
          const slot = 1 + Math.floor(random() * sources);
          const ms =
            random() < 0.1 ? undefined : now + (offsets[slot - 1] ?? 0) + Math.floor(random() * 40);
          const text = `${String(slot)}:${String(frame)}.${String(index)}`;
          stage.ingest(line(slot, ms, text), slot, now, random() < 0.1, false);
          read.set(slot, [...(read.get(slot) ?? []), text]);
        }

        if (random() < 0.04) {
          stage.flush();
        }

        drain(now);
      }

      stage.flush();
      drain(150 * 16 + HOLD_MS);
      expect(stage.held).toBe(0);
      for (const [slot, texts] of read) {
        expect(
          out.filter((released) => released.slot === slot).map((released) => released.text),
        ).toEqual(texts);
      }

      expect(out).toHaveLength([...read.values()].reduce((sum, texts) => sum + texts.length, 0));
    },
  );
});

describe('what the stage keeps to its own rules (LOGS-MS review finding 7)', () => {
  it("keeps the key of a source level or rising: a line it writes older than the one before takes that line's place, and does not go ahead of the lines of the others that come with it", () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 300, 'a1'), 1, 0, false, false);
    expect(release(stage, HOLD_MS)).toEqual(['a1']);
    stage.ingest(line(1, 100, 'a2, older than a1'), 1, 200, false, false);
    stage.ingest(line(2, 200, 'b1'), 2, 200, false, false);
    expect(release(stage, 200 + HOLD_MS)).toEqual(['b1', 'a2, older than a1']);
  });

  it('is done with a flush when the lines it asked for have gone: a line read after it, with a key the flush covered, is held as any other', () => {
    const stage = new OrderStage();
    stage.ingest(line(1, 300), 1, 0, false, false);
    stage.ingest(line(2, 400), 2, 0, false, false);
    stage.flush();
    expect(release(stage, 0)).toEqual(['1@300', '2@400']);
    stage.ingest(line(2, 350, 'after the flush, with a key below its bound'), 2, 10, false, false);
    expect(release(stage, 10)).toEqual([]);
    expect(release(stage, 10 + HOLD_MS)).toEqual(['after the flush, with a key below its bound']);
  });
});
