// What the view says of the lines of each source (LOGS-MS 4.3): how many it holds, how many it gave up for want of room, and how many the feed dropped before it read them. Three arrays of doubles indexed by slot
// (the order the view heard of its sources in, one more; slot 0 is the lines that name none), so a count is a read and a count of a hundred sources is a few hundred bytes. They are doubles and not 32-bit integers
// because a count that only goes up passes 2^31 in about 60 hours of one source at 10,000 lines a second, and a counter that wrapped would tell a reader a negative number of lines; a double is exact to 2^53. The
// picker and the strip read them through `LogViewControls.sourceCounts`, and they are the place a later policy of fairness between sources would look to see which source fills the buffer.

/** The counts of one source. */
export type LogSourceCounts = {
  /** Lines of the source the buffer holds. */
  readonly retained: number;
  /** Lines of the source the buffer gave up to make room for newer ones. */
  readonly evicted: number;
  /** Lines that are lost before the view read them: an estimate, as nobody knows whose they were. Each loss is told to the source of the line that follows it, so the sum over the sources is exact. */
  readonly dropped: number;
};

const INITIAL_SLOTS = 32;

export class SourceCounters {
  /** Rises with every change to a count: a reader that keeps the number knows whether anything moved since. */
  version = 0;
  private retained = new Float64Array(INITIAL_SLOTS);
  private evicted = new Float64Array(INITIAL_SLOTS);
  private dropped = new Float64Array(INITIAL_SLOTS);
  /** The buffer took a line of the source. */
  add(slot: number): void {
    this.room(slot);
    this.retained[slot] = (this.retained[slot] ?? 0) + 1;
    this.version += 1;
  }

  /** The buffer gave up a line of the source. */
  evict(slot: number): void {
    this.room(slot);
    this.retained[slot] = (this.retained[slot] ?? 0) - 1;
    this.evicted[slot] = (this.evicted[slot] ?? 0) + 1;
    this.version += 1;
  }

  /** `lines` lines are lost, and counted for the source in a slot: 0 for a loss that no line follows. */
  drop(slot: number, lines: number): void {
    this.room(slot);
    this.dropped[slot] = (this.dropped[slot] ?? 0) + lines;
    this.version += 1;
  }

  /** The view forgot everything it made (Clear): nothing is held, evicted or dropped any more. */
  clear(): void {
    this.retained.fill(0);
    this.evicted.fill(0);
    this.dropped.fill(0);
    this.version += 1;
  }

  /** The counts of the source in a slot. */
  at(slot: number): LogSourceCounts {
    return {
      retained: this.retained[slot] ?? 0,
      evicted: this.evicted[slot] ?? 0,
      dropped: this.dropped[slot] ?? 0,
    };
  }

  /** The lines the buffer holds of the source in a slot: what is read for every shown source when the list is empty, so it is its own read. */
  retainedAt(slot: number): number {
    return this.retained[slot] ?? 0;
  }

  /** Makes room for `slot`, doubling the arrays: a source is heard of rarely and a line often. */
  private room(slot: number): void {
    if (slot < this.retained.length) {
      return;
    }

    const size = Math.max(slot + 1, this.retained.length * 2);
    for (const name of ['retained', 'evicted', 'dropped'] as const) {
      const grown = new Float64Array(size);
      grown.set(this[name]);
      this[name] = grown;
    }
  }
}
