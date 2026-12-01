// What the log bench says of the ORDER a view of several sources gives its lines (LOGS-MS 4.2): the numbers are made here, in Node, from what the page recorded of every line the model released while a window
// was open (page/harness.ts `orderEnd`), so the page does no arithmetic in the frames it is measuring.
//
//   hold         the most lines the ordering stage held at once (it is bounded at 8,000: `HELD_CAP`)
//   release      from the frame that read a line to the moment the stage released it into the buffer, in ms: nearest-rank percentiles of every line of the window (the hold is 150 ms, so a quiet stream reads 150 plus
//                what a frame costs; a line forced out by the cap or a flush reads less)
//   inversions   the pairs of lines the view shows in an order its clocks do not have (the earlier line is shown after the later one), per 10,000 lines. The order is by the lines' own timestamps: skew is the sources'
//                clocks being wrong, which the view cannot know, so a source whose clock is behind sends lines that are late by its clock
//   late lines   the lines that are shown after a line with a later time, per 10,000 lines (each is one the view appended where it arrived because its place had gone)
//   violations   the lines of one source that are shown in another order than the source wrote them (its `seq` goes down): a source's own lines are never reordered, so this must be 0
import { finiteSorted, quantileSorted } from '../app/stats.mjs';

/** The pairs `i < j` with `values[i] > values[j]` (equal values are not one), by a merge sort: O(n log n), and it leaves `values` as it was. */
export function inversions(values) {
  let work = Float64Array.from(values);
  let spare = new Float64Array(work.length);
  let count = 0;
  for (let width = 1; width < work.length; width *= 2) {
    for (let start = 0; start < work.length; start += 2 * width) {
      const middle = Math.min(start + width, work.length);
      const end = Math.min(start + 2 * width, work.length);
      let left = start;
      let right = middle;
      let out = start;
      while (left < middle && right < end) {
        if (work[left] <= work[right]) {
          spare[out++] = work[left++];
        } else {
          // Every line still waiting on the left is later than this one.
          count += middle - left;
          spare[out++] = work[right++];
        }
      }

      while (left < middle) spare[out++] = work[left++];
      while (right < end) spare[out++] = work[right++];
    }

    [work, spare] = [spare, work];
  }

  return count;
}

/** The lines that come after a line with a later time: `values[i]` is less than the largest of the values before it. */
export function lateLines(values) {
  let late = 0;
  let largest = Number.NEGATIVE_INFINITY;
  for (const value of values) {
    if (value < largest) {
      late += 1;
    } else {
      largest = value;
    }
  }

  return late;
}

/** How many times a source's `seq` goes down in the order its lines were shown: `slots[i]` is the source of the line that has `seqs[i]`. */
export function sourceViolations(slots, seqs) {
  const last = new Map();
  let violations = 0;
  for (let index = 0; index < slots.length; index += 1) {
    const before = last.get(slots[index]);
    if (before !== undefined && seqs[index] <= before) {
      violations += 1;
    }

    last.set(slots[index], seqs[index]);
  }

  return violations;
}

const round1 = (value) => (value === null ? null : Math.round(value * 10) / 10);

/**
 * The figures of a window from what the page recorded: for each line the model released, in the order it released them, the delay from its read (ms), its time (ms since the epoch), its source's slot and its `seq`;
 * and the most lines the stage held.
 */
export function orderMetrics({ delays, times, slots, seqs, heldMax }) {
  const lines = times.length;
  const sorted = finiteSorted(delays);
  const per10k = (count) => (lines === 0 ? null : round1((count * 10_000) / lines));
  const pairs = inversions(times);
  const late = lateLines(times);
  return {
    lines,
    heldMax,
    releaseMs: {
      count: sorted.length,
      p50: round1(quantileSorted(sorted, 0.5)),
      p95: round1(quantileSorted(sorted, 0.95)),
      max: round1(sorted.at(-1) ?? null),
    },
    inversions: pairs,
    inversionsPer10k: per10k(pairs),
    lateLines: late,
    lateLinesPer10k: per10k(late),
    sourceOrderViolations: sourceViolations(slots, seqs),
  };
}
