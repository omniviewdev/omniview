// What the view says of the lines of each source (LOGS-MS 4.3): how many it holds, how many it gave up for want of room, and how many the feed dropped before it read them. Three arrays of 32-bit integers indexed
// by slot (the order the view heard of its sources in, one more; slot 0 is the lines that name none), so a count is a read and a count of a hundred sources is a few hundred bytes. The picker and the strip read
// them, and they are the place a later policy of fairness between sources would look to see which source fills the buffer.

/** The counts of one source. */
export type SourceCounts = {
  /** Lines of the source the buffer holds. */
  readonly retained: number;
  /** Lines of the source the buffer gave up to make room for newer ones. */
  readonly evicted: number;
  /** Lines the feed dropped before the view read them, as far as they can be told to a source (see `drop`). */
  readonly dropped: number;
};

const INITIAL_SLOTS = 32;

export class SourceCounters {
  private retained = new Int32Array(INITIAL_SLOTS);
  private evicted = new Int32Array(INITIAL_SLOTS);
  private dropped = new Int32Array(INITIAL_SLOTS);

  /** The buffer took a line of the source. */
  add(slot: number): void {
    this.room(slot);
    this.retained[slot] = (this.retained[slot] ?? 0) + 1;
  }

  /** The buffer gave up a line of the source. */
  evict(slot: number): void {
    this.room(slot);
    this.retained[slot] = (this.retained[slot] ?? 0) - 1;
    this.evicted[slot] = (this.evicted[slot] ?? 0) + 1;
  }

  /**
   * The feed told of `lines` lines it dropped before the first line of a batch, whose source is `slot`. The feed does not say whose lines it dropped (they were the oldest it held, from whichever source), so
   * this is an estimate: the source of the line that follows the gap, which is the one most likely to be filling the feed. Slot 0 takes what no line follows.
   */
  drop(slot: number, lines: number): void {
    this.room(slot);
    this.dropped[slot] = (this.dropped[slot] ?? 0) + lines;
  }

  /** The view forgot everything it made (Clear): nothing is held, evicted or dropped any more. */
  clear(): void {
    this.retained.fill(0);
    this.evicted.fill(0);
    this.dropped.fill(0);
  }

  /** The counts of the source in a slot. */
  at(slot: number): SourceCounts {
    return { retained: this.retained[slot] ?? 0, evicted: this.evicted[slot] ?? 0, dropped: this.dropped[slot] ?? 0 };
  }

  /** The lines the buffer holds of the source in a slot: what is read for every shown source when the list is empty, so it is its own read. */
  retainedAt(slot: number): number {
    return this.retained[slot] ?? 0;
  }

  /** Whether the buffer has taken a line of the source since the last Clear, whether it holds it still or gave it up: the source has a line in the log. */
  seen(slot: number): boolean {
    return (this.retained[slot] ?? 0) + (this.evicted[slot] ?? 0) > 0;
  }

  /** Makes room for `slot`, doubling the arrays: a source is heard of rarely and a line often. */
  private room(slot: number): void {
    if (slot < this.retained.length) {
      return;
    }

    const size = Math.max(slot + 1, this.retained.length * 2);
    for (const name of ['retained', 'evicted', 'dropped'] as const) {
      const grown = new Int32Array(size);
      grown.set(this[name]);
      this[name] = grown;
    }
  }
}
