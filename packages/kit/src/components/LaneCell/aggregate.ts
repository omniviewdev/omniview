import { WORST_FIRST, type Tone } from '../../shared/severity';
import type { TimelineSpan } from '../Timeline';

export type LaneRuns = {
  /** One path for each tone of work, in a box `width` by 8. */
  readonly work: ReadonlyArray<readonly [Tone, string]>;
  /** The waits, where no work covers them: half as high. */
  readonly waits: string;
  /** How many spans cover each column of pixels. */
  readonly counts: Uint32Array;
};

/**
 * The spans of a lane with more spans than pixels, one column of pixels at a time: a column takes the worst tone of what covers it, and
 * neighbours of one tone are one rectangle. Linear in the spans and the pixels: each span is two entries in its tone's difference array.
 */
export function laneRuns(
  spans: readonly TimelineSpan[],
  [start, end]: readonly [number, number],
  width: number,
): LaneRuns {
  const scale = width / (end - start);
  const counts = new Int32Array(width + 1);
  // One difference array for each tone of work that is used, and one for the waits (the last key).
  const covers = new Map<Tone | 'wait', Int32Array>();
  if (end > start) {
    for (const span of spans) {
      const from = Math.min(span.from, span.to);
      const to = span.open ? end : Math.max(span.from, span.to);
      if (!(to >= start && from <= end)) {
        continue;
      }

      const first = Math.min(width - 1, Math.max(0, Math.floor((from - start) * scale)));
      const last = Math.min(width, Math.max(first + 1, Math.ceil((to - start) * scale)));
      const key = span.shape === 'hatch' ? 'wait' : (span.tone ?? 'blue');
      let cover = covers.get(key);
      if (cover === undefined) {
        cover = new Int32Array(width + 1);
        covers.set(key, cover);
      }

      cover[first]! += 1;
      cover[last]! -= 1;
      counts[first]! += 1;
      counts[last]! -= 1;
    }
  }

  const order = WORST_FIRST.filter((tone) => covers.has(tone));
  const paths = order.map(() => '');
  const running = order.map(() => 0);
  let waiting = 0;
  let waits = '';
  let held: number | 'wait' | undefined;
  let since = 0;
  const totals = new Uint32Array(width);
  let total = 0;
  const flush = (column: number) => {
    const box = (y: number, height: number) =>
      `M${String(since)} ${String(y)}h${String(column - since)}v${String(height)}h${String(since - column)}z`;
    if (held === 'wait') {
      waits += box(2, 4);
    } else if (held !== undefined) {
      paths[held] += box(0, 8);
    }
  };

  for (let column = 0; column <= width; column += 1) {
    let next: number | 'wait' | undefined;
    if (column < width) {
      total += counts[column]!;
      totals[column] = total;
      order.forEach((tone, index) => {
        running[index]! += covers.get(tone)![column]!;
      });
      waiting += covers.get('wait')?.[column] ?? 0;
      const worst = running.findIndex((count) => count > 0);
      next = worst >= 0 ? worst : waiting > 0 ? 'wait' : undefined;
    }

    if (next !== held) {
      flush(column);
      held = next;
      since = column;
    }
  }

  return {
    work: order.flatMap((tone, index) =>
      paths[index] === '' ? [] : [[tone, paths[index]!] as const],
    ),
    waits,
    counts: totals,
  };
}
