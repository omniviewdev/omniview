// The lines that a log session holds for a reader that reads at its own pace: a bounded buffer, what it dropped and what the host dropped between the lines it holds, and the batches that are read out of it. Both log sessions use it
// (`openLogSession`, src/logSession.ts, and `openSignalLogs`, src/signals/logs.ts).

import type { LogLine, LogSessionBatch } from './logSessionTypes';

/** Lines held unread: the viewer's own cap (docs/ui-next/optimisations.md, HLT-4 and HLT-6). */
export const DEFAULT_MAX_LINES = 100_000;
export const DEFAULT_MAX_CHARS = 32 * 1024 * 1024;
/** Past this many released slots, and once they are half of the array, the buffer is rebuilt without them. */
const COMPACT_AFTER = 4096;

/** Lines that the host dropped, which stood between lines that are held: before the line numbered `before`, the first that follows them, and how many of each source's. */
type Gap = {
  readonly before: number;
  readonly bySource: ReadonlyArray<readonly [source: string, lost: number]>;
};

export interface LineBuffer {
  /** Holds a line, numbered after the last, and answers it. The bounds are applied by `enforceBounds`, once a payload's lines are all pushed. */
  readonly push: (line: Omit<LogLine, 'seq'>) => LogLine;
  /**
   * Lines the host dropped, by source: they stood where its payload stood, after the lines held and before the lines of the payload (a jump in `seq` says where). With no line held they were lost before the next, as those the buffer drops are.
   */
  readonly dropByHost: (bySource: ReadonlyMap<string, number>) => void;
  /** Drops the oldest lines until the buffer is within both bounds. */
  readonly enforceBounds: () => void;
  /** At most `max` of the oldest lines, with what was lost before them. A batch ends where the host dropped lines, and the batch after it says them. */
  readonly read: (max: number) => LogSessionBatch;
  /** Something can be read: a line, or the count of lines that were lost, which a batch with no line says. */
  readonly readable: () => boolean;
  /** Lines held now. */
  readonly held: () => number;
  /** Lines accepted or lost since the session opened. */
  readonly received: () => number;
  /** Lines dropped for want of room, here or by the host. */
  readonly dropped: () => number;
  /** The number of the oldest line held, Infinity for none. */
  readonly oldestSeq: () => number;
  /** Lets go of every line and of every loss not yet said. The counts stay. */
  readonly clear: () => void;
}

export function createLineBuffer(maxLines: number, maxChars: number): LineBuffer {
  // Lines from `head` on are held; the slots before it are released, and the array is rebuilt once most of it is.
  let ring: LogLine[] = [];
  let head = 0;
  let heldChars = 0;
  let seq = 0;
  let dropped = 0;
  let droppedSinceRead = 0;
  const droppedBySource = new Map<string, number>();
  // What the host dropped between lines that are held, oldest first from `gapHead`: a read ends before the lines that follow a drop, and the batch that gives those says it, so the row that says it stands where the lines were lost. What stands before the first line held is counted
  // in `droppedSinceRead` and `droppedBySource`, with what the buffer dropped, which was the oldest.
  let gaps: Gap[] = [];
  let gapHead = 0;

  /** Releases the slots read or dropped; once most of the array is released, or all of it, the array is rebuilt. */
  const compact = (): void => {
    if (head === ring.length) {
      ring = [];
      head = 0;
      heldChars = 0;
    } else if (head > COMPACT_AFTER && head * 2 >= ring.length) {
      ring = ring.slice(head);
      head = 0;
    }
  };

  /** Says lines of a source that were lost before the first line held: the next batch says it before its first line. */
  const lostBeforeHeld = (source: string, lost: number): void => {
    droppedSinceRead += lost;
    droppedBySource.set(source, (droppedBySource.get(source) ?? 0) + lost);
  };

  /** The drops of the host that now stand before the first line held (the lines before them were read, or let go of), or before lines that have not come, were lost before everything the next batch gives: it says them. */
  const foldGaps = (): void => {
    while (
      gapHead < gaps.length &&
      (head === ring.length || (ring[head] as LogLine).seq >= (gaps[gapHead] as Gap).before)
    ) {
      for (const [source, lost] of (gaps[gapHead++] as Gap).bySource) {
        lostBeforeHeld(source, lost);
      }
    }
    if (gapHead === gaps.length) {
      gaps = [];
      gapHead = 0;
    } else if (gapHead > COMPACT_AFTER && gapHead * 2 >= gaps.length) {
      gaps = gaps.slice(gapHead);
      gapHead = 0;
    }
  };

  return {
    push: (line) => {
      const held: LogLine = { seq: ++seq, ...line };
      ring.push(held);
      heldChars += held.text.length;
      return held;
    },
    dropByHost: (bySource) => {
      let total = 0;
      for (const lost of bySource.values()) {
        total += lost;
      }
      if (total === 0) {
        return;
      }
      seq += total;
      dropped += total;
      if (head === ring.length) {
        for (const [source, lost] of bySource) {
          lostBeforeHeld(source, lost);
        }
      } else {
        // Losses with no line between them are one gap.
        const last = gaps.length > gapHead ? (gaps[gaps.length - 1] as Gap) : undefined;
        if (last !== undefined && last.before === seq - total + 1) {
          const merged = new Map(last.bySource);
          for (const [source, lost] of bySource) {
            merged.set(source, (merged.get(source) ?? 0) + lost);
          }
          gaps[gaps.length - 1] = { before: seq + 1, bySource: [...merged] };
        } else {
          gaps.push({ before: seq + 1, bySource: [...bySource] });
        }
      }
    },
    enforceBounds: () => {
      let held = ring.length - head;
      if (held <= maxLines && heldChars <= maxChars) {
        return;
      }
      while (held > 0 && (held > maxLines || heldChars > maxChars)) {
        const oldest = ring[head] as LogLine;
        heldChars -= oldest.text.length;
        ring[head++] = undefined as never;
        held--;
        dropped += 1;
        lostBeforeHeld(oldest.source, 1);
      }
      foldGaps();
      compact();
    },
    read: (max) => {
      const held = ring.length - head;
      const count = Math.min(max > 0 ? Math.floor(max) : 0, held);
      if (count === 0 && held > 0) {
        return { lines: [], dropped: 0, held };
      }
      // What was lost before the first line to give is this batch's to say. What the host dropped after it ends the batch, which does not pass the first line that follows the drop: the row that says it stands where the lines were lost, and the next batch says it.
      foldGaps();
      let end = head + count;
      const next = gaps[gapHead];
      if (next !== undefined) {
        let low = head;
        let high = end;
        while (low < high) {
          const middle = (low + high) >>> 1;
          if ((ring[middle] as LogLine).seq >= next.before) {
            high = middle;
          } else {
            low = middle + 1;
          }
        }
        end = low;
      }
      const lines = ring.slice(head, end);
      for (const line of lines) {
        heldChars -= line.text.length;
        ring[head++] = undefined as never;
      }
      compact();
      const batch: LogSessionBatch =
        droppedSinceRead === 0
          ? { lines, dropped: 0, held: ring.length - head }
          : {
              lines,
              dropped: droppedSinceRead,
              droppedBySource: Object.fromEntries(droppedBySource),
              held: ring.length - head,
            };
      droppedSinceRead = 0;
      droppedBySource.clear();
      return batch;
    },
    readable: () => ring.length > head || droppedSinceRead > 0 || gapHead < gaps.length,
    held: () => ring.length - head,
    received: () => seq,
    dropped: () => dropped,
    oldestSeq: () => (head < ring.length ? (ring[head] as LogLine).seq : Infinity),
    clear: () => {
      ring = [];
      head = 0;
      heldChars = 0;
      droppedSinceRead = 0;
      droppedBySource.clear();
      gaps = [];
      gapHead = 0;
    },
  };
}
