// The ordering stage of a log that follows several sources (LOGS-MS 4.2, D6): what the model reads from the feed passes through it on the way to the buffer, once a second source is known.
//
// The lines of one source are already in the order of its own clock; the lines of several are in the order they ARRIVED, which is not the order they were written (each source's lines come with their own delay, and
// each clock is its own). A live tail cannot wait for a line that may not come, so the stage waits for a little: it keeps one queue for each source (a source's lines are never reordered), holds a line for 150 ms after the
// frame that read it, and each time it is asked to release it merges the queues by key and lets go of every held line whose key is at most the largest key among the lines that are due. A line that comes later than
// its place is appended, in its own time: nothing already shown is moved.
//
//   key      the line's time in ms. A line with no time, or older than the line before it in its source, takes that line's key; a source's first line with no time takes the key of the line read before it. No key is
//            ever compared with the local clock: only with the other keys.
//   bound    the largest key among the lines that are due, from the sources that do not run ahead of the others. A source whose newest key is more than 150 ms after the median of the sources that hold lines (the upper
//            median, the source itself among them: with two sources none is ever ahead) does not set it: a clock that is seconds fast would release the lines of every other source before the lines that come between
//            can arrive. Its own lines are released when they are due, after the merge, in the order of their keys, so no line waits more than the hold and a frame, whatever clock it carries.
//   ties     among lines with the same key the source of the line released last goes first (what it wrote in the same millisecond stays together), then the line read first. A line with no time of its own has taken the
//            key of another and gives its source no such right: the lines that tie with it go in the order they were read.
//   cap      8,000 lines: past it the oldest by key go, due or not.
//   replay   a source that joins after the log began and has no line in the log yet (`late`) sends the lines it already holds first, flagged as its replay. They are not merged with the live lines: they are held until the
//            source says they are over (`settle`), or a line that is live comes, or 3 s, or the cap; then they go as ONE block, after a marker, ahead of everything that waits. The block is the flagged lines, from the first
//            of them: a line of the source before it that is not flagged (what the engine says of the source, an ordinary row) is not part of it and goes first, ahead of the marker.
//
// The stage knows no clock of its own: every call says what time it is, in the units the caller reads lines in. It makes no entry and parses no line: it hands each line to a sink, which makes the entry at that
// moment (ordinals are made at release).
import { lineInstant } from './time';
import type { LogFeedLine } from './types';

/** How long a line is held after the frame that read it, in ms (D6). */
export const HOLD_MS = 150;
/** How far ahead of the median of the sources that hold lines a source's clock may run before it stops setting the bound, in ms. */
export const SKEW_MS = 150;
/** The most lines the stage holds: past it the oldest by key are released, due or not. */
export const HELD_CAP = 8_000;
/** How long the replay of a source that joined late is collected before it is shown as it stands, in ms. */
export const REPLAY_BLOCK_MS = 3_000;

export type StageOptions = {
  /** Default `HOLD_MS`. */
  readonly hold?: number | undefined;
  /** Default `SKEW_MS`. */
  readonly skew?: number | undefined;
  /** Default `HELD_CAP`. */
  readonly cap?: number | undefined;
  /** Default `REPLAY_BLOCK_MS`. */
  readonly replayMs?: number | undefined;
};

/** Where the stage hands what it releases. `slot` is the number the caller gave the source: 0 for the lines that name none. */
export type StageSink = {
  readonly line: (line: LogFeedLine, slot: number) => void;
  /** The replay of a source that joined late goes now: `lines` lines, after this marker. */
  readonly joined: (slot: number, lines: number) => void;
};

/** `collecting`: its replay is coming and is held back from the merge. `pinned`: it is complete and goes next, as one block. `done`: the replay has been dealt with. */
type Block = 'none' | 'collecting' | 'pinned' | 'done';

/** The lines held for one source, oldest first, with each line's key, whether that key is its own (the line had a time) and the time it is due. */
class Queue {
  /** Slots of the lines that were released are cleared, so the stage keeps no line it has let go of. */
  lines: Array<LogFeedLine | undefined> = [];
  keys: number[] = [];
  /** Whether each line has a time of its own: a line that has none takes the key of another, and a tie it is in is settled by arrival. */
  stamps: boolean[] = [];
  due: number[] = [];
  /** The index of the oldest held line. */
  head = 0;
  /** The key, the arrival number and whether the key is its own, of the oldest held line: what a merge compares. */
  headKey = Number.POSITIVE_INFINITY;
  headSeq = 0;
  headStamped = false;
  /** Every line before this index is due, as far as the last pass looked: the lines of a queue are in the order they were read, so they are due in that order. */
  dueEnd = 0;
  /** The key of the newest line the source ever had in the stage. */
  newest = Number.NEGATIVE_INFINITY;
  block: Block = 'none';
  /** The lines of the replay that are held: those flagged, from the first of them. */
  blockLines = 0;
  /** The lines of the source that are held before its first flagged line: they are ordinary lines, and go ahead of the marker of the block. */
  prefix = 0;
  /** When the first line of the replay was read. */
  blockSince = 0;
  /** The marker of the block has gone. */
  markerSent = false;

  /** The number the caller gave the source. */
  readonly slot: number;
  /** The source's first line came after the log began. */
  readonly late: boolean;

  constructor(number: number, afterStart: boolean) {
    this.slot = number;
    this.late = afterStart;
  }

  get length(): number {
    return this.lines.length - this.head;
  }
}

const ascending = (a: number, b: number): number => a - b;

/** What `collecting` says when no replay is being collected: asked every frame, so it is not made every frame. */
const NONE: readonly number[] = [];

export class OrderStage {
  private readonly holdMs: number;
  private readonly skew: number;
  private readonly cap: number;
  private readonly replayMs: number;

  private readonly queues: Array<Queue | undefined> = [];
  /** The queues that hold lines, in the order they first held one. */
  private active: Queue[] = [];
  private count = 0;
  private collectingCount = 0;
  /** The key of the line taken in last: the first line of a source that has no time takes it. */
  private lastKey = 0;
  /** The source of the line released last: it wins a tie. */
  private lastSlot = -1;
  private holding = false;
  /** Lines with a key at most this go whether or not they are due: what a flush asks for. */
  private flushBound = Number.NEGATIVE_INFINITY;
  private readonly live: Queue[] = [];
  private readonly heap: Queue[] = [];
  private readonly tails: number[] = [];
  /** The sources that run ahead of the others in this pass, and have lines that are due. */
  private readonly ahead: Queue[] = [];

  constructor(options: StageOptions = {}) {
    this.holdMs = options.hold ?? HOLD_MS;
    this.skew = options.skew ?? SKEW_MS;
    this.cap = options.cap ?? HELD_CAP;
    this.replayMs = options.replayMs ?? REPLAY_BLOCK_MS;
  }

  /** Lines held. */
  get held(): number {
    return this.count;
  }

  /** The sources whose replay is being collected. */
  get collecting(): readonly number[] {
    if (this.collectingCount === 0) {
      return NONE;
    }

    const slots: number[] = [];
    for (const queue of this.active) {
      if (queue.block === 'collecting') {
        slots.push(queue.slot);
      }
    }

    return slots;
  }

  /**
   * Takes a line in. `readAt` is when the frame that read it began; the line is due `HOLD_MS` after it, or at once when `immediate` (the feed holds more: the view is catching up, and a hold is for a stream
   * that is going). `late` says the source's first line came after the log began: it is read when the source's queue is made, and not again.
   */
  ingest(line: LogFeedLine, slot: number, readAt: number, immediate: boolean, late: boolean): void {
    let queue = this.queues[slot];
    if (queue === undefined) {
      queue = new Queue(slot, late);
      this.queues[slot] = queue;
    }

    const instant = lineInstant(line);
    const key =
      instant === undefined
        ? queue.newest === Number.NEGATIVE_INFINITY
          ? this.lastKey
          : queue.newest
        : Math.max(instant, queue.newest);
    queue.newest = key;
    this.lastKey = key;
    const first = queue.length === 0;
    if (first) {
      this.active.push(queue);
    }

    queue.lines.push(line);
    queue.keys.push(key);
    queue.stamps.push(instant !== undefined);
    queue.due.push(immediate ? readAt : readAt + this.holdMs);
    this.count += 1;
    if (first) {
      this.refresh(queue);
    }

    if (queue.late && line.replay === true && queue.block === 'none') {
      queue.block = 'collecting';
      queue.blockSince = readAt;
      queue.blockLines = 0;
      queue.prefix = queue.length - 1;
      this.collectingCount += 1;
    }

    if (queue.block === 'collecting') {
      if (line.replay === true) {
        queue.blockLines += 1;
      } else {
        this.complete(queue);
      }
    }

    if (this.count > this.cap && this.collectingCount > 0 && !this.holding) {
      this.completeAll();
    }
  }

  /** Holds everything while on: the first screen. Nothing is released and nothing is due until it is off. */
  hold(on: boolean): void {
    this.holding = on;
  }

  /** The source says its replay is over: what it has collected goes as a block. */
  settle(slot: number): void {
    const queue = this.queues[slot];
    if (queue?.block === 'collecting') {
      this.complete(queue);
    }
  }

  /** Everything held goes, in the order of the keys, at the next releases: a pause, the end of the feed, the end of the first screen. Lines that are read after it are held as any other. */
  flush(): void {
    this.completeAll();
    for (const queue of this.active) {
      if (queue.newest > this.flushBound) {
        this.flushBound = queue.newest;
      }
    }
  }

  /** Forgets what is held (Clear). The keys go on from where they were, so a source's lines stay in the order they were written. */
  discard(): void {
    for (const queue of this.active) {
      queue.lines.length = 0;
      queue.keys.length = 0;
      queue.stamps.length = 0;
      queue.due.length = 0;
      queue.head = 0;
      queue.dueEnd = 0;
      if (queue.block === 'collecting' || queue.block === 'pinned') {
        queue.block = 'none';
      }

      queue.blockLines = 0;
      queue.prefix = 0;
      queue.markerSent = false;
    }

    this.active = [];
    this.count = 0;
    this.collectingCount = 0;
    this.flushBound = Number.NEGATIVE_INFINITY;
  }

  /**
   * When, on the clock of `ingest`, the next held line is due, or a replay that is being collected has waited long enough: the time a release can do something with no new line. Undefined when there is none
   * (nothing is held, or the stage holds for the first screen).
   */
  wake(): number | undefined {
    if (this.holding || this.count === 0) {
      return undefined;
    }

    let at = Number.POSITIVE_INFINITY;
    for (const queue of this.active) {
      if (queue.block === 'collecting') {
        at = Math.min(at, queue.blockSince + this.replayMs);
        continue;
      }

      const next = Math.max(queue.dueEnd, queue.head);
      if (next < queue.lines.length) {
        at = Math.min(at, queue.due[next] ?? at);
      }
    }

    return at === Number.POSITIVE_INFINITY ? undefined : at;
  }

  /**
   * Hands the sink the lines that go at `now`: the blocks that are complete, then, by key, every held line with a key at most the bound, and the oldest past the cap. Stops after `limit` lines and says so
   * (true): the caller asks again, in its next frame.
   */
  release(now: number, sink: StageSink, limit: number): boolean {
    if (this.holding || this.count === 0) {
      return false;
    }

    let released = 0;
    if (this.collectingCount > 0) {
      for (const queue of this.active) {
        if (queue.block === 'collecting' && now - queue.blockSince >= this.replayMs) {
          this.complete(queue);
        }
      }
    }

    for (const queue of this.active) {
      if (queue.block !== 'pinned') {
        continue;
      }

      while (queue.prefix > 0) {
        if (released >= limit) {
          this.tidy();
          return true;
        }

        this.take(queue, sink);
        queue.prefix -= 1;
        released += 1;
      }

      if (!queue.markerSent) {
        sink.joined(queue.slot, queue.blockLines);
        queue.markerSent = true;
      }

      while (queue.blockLines > 0) {
        if (released >= limit) {
          this.tidy();
          return true;
        }

        this.take(queue, sink);
        queue.blockLines -= 1;
        released += 1;
      }

      queue.block = 'done';
      queue.markerSent = false;
    }

    // The bound comes from the sources that hold lines, and a pass can empty one: the median moves, and a source that was ahead is not any more. Another pass looks again, until one empties none.
    for (;;) {
      const live = this.live;
      live.length = 0;
      for (const queue of this.active) {
        if (queue.length > 0 && queue.block !== 'collecting') {
          live.push(queue);
        }
      }

      if (live.length === 0) {
        break;
      }

      const bound = this.boundOf(live, now);
      let forced = Math.max(0, this.count - this.cap);
      let emptied = false;

      // The merge, by key. The queue of the line released last is kept in hand and out of the heap: it goes on while its next line is not after the lines of the others (a source that wrote several lines in one ms is not cut
      // by another's), and the heap, which orders the others by key and arrival alone, is never made stale by the source of the last line changing.
      let hand = this.arrange(live, false);
      for (;;) {
        const top = this.heap.at(0);
        const from =
          hand !== undefined && (top === undefined || this.leads(hand, top)) ? hand : top;
        if (from === undefined || (forced <= 0 && from.headKey > bound)) {
          break;
        }

        if (released >= limit) {
          this.tidy();
          return true;
        }

        if (from !== hand) {
          this.handOver(hand);
          hand = from;
        }

        this.take(from, sink);
        released += 1;
        forced -= 1;
        if (from.length === 0) {
          emptied = true;
          hand = undefined;
        }
      }

      // The lines of a source that runs ahead go when they are due. They set no bound, and what waited for the clocks of the others would wait for a clock that is not theirs: after the merge, by key.
      if (this.ahead.length > 0) {
        hand = this.arrange(this.ahead, true);
        for (;;) {
          const top = this.heap.at(0);
          const from =
            hand !== undefined && (top === undefined || this.leads(hand, top)) ? hand : top;
          if (from === undefined) {
            break;
          }

          if (released >= limit) {
            this.tidy();
            return true;
          }

          if (from !== hand) {
            this.handOver(hand);
            hand = from;
          }

          this.take(from, sink);
          released += 1;
          if (from.length === 0) {
            emptied = true;
          }

          if (from.head >= from.dueEnd) {
            hand = undefined;
          }
        }
      }

      if (!emptied) {
        break;
      }
    }

    // What the pass was asked to flush is gone: the lines that came after the flush are held as any other.
    this.flushBound = Number.NEGATIVE_INFINITY;
    this.tidy();
    return false;
  }

  /** The bound of this pass: the largest key among the lines that are due, from the sources that do not run ahead of the median; what a flush asks for counts too. The sources that run ahead, and have lines that are due, are noted. */
  private boundOf(live: readonly Queue[], now: number): number {
    const tails = this.tails;
    tails.length = 0;
    for (const queue of live) {
      tails.push(queue.newest);
    }

    if (tails.length > 1) {
      tails.sort(ascending);
    }

    const median = tails[tails.length >> 1] ?? 0;
    let bound = this.flushBound;
    const ahead = this.ahead;
    ahead.length = 0;
    for (const queue of live) {
      let due = Math.max(queue.dueEnd, queue.head);
      while (due < queue.lines.length && (queue.due[due] ?? Number.POSITIVE_INFINITY) <= now) {
        due += 1;
      }

      queue.dueEnd = due;
      if (due > queue.head) {
        if (queue.newest <= median + this.skew) {
          bound = Math.max(bound, queue.keys[due - 1] ?? bound);
        } else {
          ahead.push(queue);
        }
      }
    }

    return bound;
  }

  /** Hands the sink the oldest line of the queue. */
  private take(queue: Queue, sink: StageSink): void {
    const line = queue.lines[queue.head];
    queue.lines[queue.head] = undefined;
    queue.head += 1;
    this.count -= 1;
    this.lastSlot = queue.slot;
    if (queue.length > 0) {
      this.refresh(queue);
    }

    if (line !== undefined) {
      sink.line(line, queue.slot);
    }
  }

  /** Reads the oldest line of the queue for what a merge compares. */
  private refresh(queue: Queue): void {
    queue.headKey = queue.keys[queue.head] ?? Number.POSITIVE_INFINITY;
    queue.headSeq = queue.lines[queue.head]?.seq ?? 0;
    queue.headStamped = queue.stamps[queue.head] ?? false;
  }

  private complete(queue: Queue): void {
    queue.block = 'pinned';
    queue.markerSent = false;
    this.collectingCount -= 1;
  }

  private completeAll(): void {
    if (this.collectingCount === 0) {
      return;
    }

    for (const queue of this.active) {
      if (queue.block === 'collecting') {
        this.complete(queue);
      }
    }
  }

  /** Drops the queues that hold nothing from the list of those that do, and gives back the room of a queue that has been read through. */
  private tidy(): void {
    let kept = 0;
    for (const queue of this.active) {
      if (queue.length === 0) {
        queue.lines.length = 0;
        queue.keys.length = 0;
        queue.stamps.length = 0;
        queue.due.length = 0;
        queue.head = 0;
        queue.dueEnd = 0;
        continue;
      }

      if (queue.head >= 512 && queue.head * 2 >= queue.lines.length) {
        queue.lines = queue.lines.slice(queue.head);
        queue.keys = queue.keys.slice(queue.head);
        queue.stamps = queue.stamps.slice(queue.head);
        queue.due = queue.due.slice(queue.head);
        queue.dueEnd = Math.max(0, queue.dueEnd - queue.head);
        queue.head = 0;
      }

      this.active[kept] = queue;
      kept += 1;
    }

    this.active.length = kept;
  }

  /**
   * Makes the heap of the queues that are to be merged, in the order of their keys and then of arrival, and says which of them is in hand: the queue of the line released last, which is kept out of the heap. With `due`,
   * only the queues that have a line that is due are taken.
   */
  private arrange(queues: readonly Queue[], due: boolean): Queue | undefined {
    const heap = this.heap;
    heap.length = 0;
    let hand: Queue | undefined;
    for (const queue of queues) {
      if (due && queue.head >= queue.dueEnd) {
        continue;
      }

      if (queue.slot === this.lastSlot) {
        hand = queue;
      } else {
        heap.push(queue);
      }
    }

    for (let index = (heap.length >> 1) - 1; index >= 0; index -= 1) {
      this.siftDown(index);
    }

    return hand;
  }

  /** The queue at the top of the heap is about to go on in hand: it leaves the heap, and the queue that had the hand, if there is one, joins the others. */
  private handOver(old: Queue | undefined): void {
    const heap = this.heap;
    const last = heap.pop();
    if (heap.length > 0 && last !== undefined) {
      heap[0] = last;
      this.siftDown(0);
    }

    if (old !== undefined) {
      heap.push(old);
      this.siftUp(heap.length - 1);
    }
  }

  /**
   * Whether the queue in hand goes before `other`, which is in the heap: the earlier key; at a tie, a line with a time of its own goes on with the source of the line released last, and any other goes by arrival,
   * the line read first. A line with no time of its own has taken the key of another, and no source has the right to go on with it.
   */
  private leads(hand: Queue, other: Queue): boolean {
    if (hand.headKey !== other.headKey) {
      return hand.headKey < other.headKey;
    }

    return hand.headStamped || hand.headSeq < other.headSeq;
  }

  /** Whether the queue `a` goes before `b` among those in the heap: the earlier key, then the line read first. */
  private earlier(a: Queue, b: Queue): boolean {
    return a.headKey !== b.headKey ? a.headKey < b.headKey : a.headSeq < b.headSeq;
  }

  private siftUp(from: number): void {
    const heap = this.heap;
    let index = from;
    while (index > 0) {
      const parent = (index - 1) >> 1;
      const above = heap.at(parent);
      const current = heap.at(index);
      if (above === undefined || current === undefined || !this.earlier(current, above)) {
        return;
      }

      heap[parent] = current;
      heap[index] = above;
      index = parent;
    }
  }

  private siftDown(from: number): void {
    const heap = this.heap;
    let index = from;
    for (;;) {
      const left = index * 2 + 1;
      const first = heap.at(left);
      if (first === undefined) {
        return;
      }

      const second = heap.at(left + 1);
      const right = second !== undefined && this.earlier(second, first);
      const child = right ? second : first;
      const current = heap.at(index);
      if (current === undefined || !this.earlier(child, current)) {
        return;
      }

      const at = right ? left + 1 : left;
      heap[index] = child;
      heap[at] = current;
      index = at;
    }
  }
}
