// The figures of the wrap cells (bench/log/README.md), made in Node from what the page recorded; wrapFigures.test.mjs pins them.
import { summarizeSeries } from '../app/stats.mjs';

const round2 = (value) => Math.round(value * 100) / 100;

/** The widths of the stage, in px, the width-change sweep goes through from the 1,390 px it starts at: each is another number of columns than the one before it, and the list gets both narrower and wider. */
export const SWEEP_WIDTHS = [1200, 980, 760, 560, 420, 700, 900, 1100, 1300, 1390];

/**
 * The sweep: `steps` are the width changes of two phases, `back` (the reader is scrolled into the middle: the line first in view must be the one they had, `anchorN`) and `end` (the list follows: it must stay at the end). Each step has the rebuild of the
 * index in ms (the time in `layout.rebuild`, every build of the step), the frame intervals and the frame work from the change to three frames after the layout, the first line the list shows, and whether it says it follows and is at the end.
 */
export function sweepFigures(steps, anchorN) {
  const back = steps.filter((step) => step.phase === 'back');
  const end = steps.filter((step) => step.phase === 'end');
  const intervals = steps.flatMap((step) => step.intervals);
  const work = steps.flatMap((step) => step.work);
  return {
    rebuild: summarizeSeries(steps.map((step) => step.rebuildMs)),
    rebuildBy: {
      back: summarizeSeries(back.map((step) => step.rebuildMs)),
      end: summarizeSeries(end.map((step) => step.rebuildMs)),
    },
    frames: {
      count: intervals.length,
      over20: intervals.filter((value) => value > 20).length,
      over33: intervals.filter((value) => value > 33.4).length,
      intervalMax: intervals.length === 0 ? null : round2(Math.max(...intervals)),
      workMax: work.length === 0 ? null : round2(Math.max(...work)),
    },
    keptFirstLine: {
      kept: back.filter((step) => step.first?.n === anchorN).length,
      of: back.length,
    },
    pinnedEnd: {
      pinned: end.filter((step) => step.following && step.atEnd).length,
      of: end.length,
    },
  };
}

/** What a character of a line that is cut may be at most, over and above the characters of its rows: the clock, the level and the control are in the row's text as well. */
const ROW_SLACK = 256;

/**
 * The line of a mebibyte: the DOM must hold no more of its text than the rows it draws while it is cut, which for ASCII is `cap` rows of `columns` characters, and the row's own text (its cells and its control) no more than that and a few
 * hundred characters.
 */
export function giantFigures({ rowTextLength, bodyTextLength, columns, cap }) {
  const limit = cap * columns;
  return {
    limit,
    rowTextLength,
    bodyTextLength,
    bounded: bodyTextLength <= limit && rowTextLength <= limit + ROW_SLACK,
  };
}

/**
 * What the layout of a wrapped list holds besides the lines, over the `lines` the buffer holds, in bytes a line: the height index (heights and tree) and the per-line flags and measures. They are typed arrays, which the JS heap CDP reads does
 * not count, so they are added to B4's bytes a line (`heapBytesPerLine`, the heap of the view that wraps) and not read from it.
 */
export function layoutBytesPerLine({ indexBytes, measureBytes }, lines, heapBytesPerLine) {
  const index = Math.round(indexBytes / lines);
  const measures = Math.round(measureBytes / lines);
  return {
    index,
    measures,
    layout: Math.round((indexBytes + measureBytes) / lines),
    total: heapBytesPerLine + Math.round((indexBytes + measureBytes) / lines),
  };
}
