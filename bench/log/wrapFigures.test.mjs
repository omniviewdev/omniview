// node --test bench/log/wrapFigures.test.mjs
import assert from 'node:assert/strict';
import test from 'node:test';
import { SWEEP_WIDTHS, giantFigures, layoutBytesPerLine, sweepFigures } from './wrapFigures.mjs';

const step = (phase, rebuildMs, overrides = {}) => ({
  phase,
  px: 800,
  columns: 100,
  rebuildMs,
  intervals: [16.7, 16.7],
  work: [1, 2],
  first: { n: 42 },
  following: phase === 'end',
  atEnd: phase === 'end',
  ...overrides,
});

test('SWEEP_WIDTHS: ten widths, each one different from the one before it (and from the 1,390 px the stage starts at)', () => {
  assert.equal(SWEEP_WIDTHS.length, 10);
  const all = [1390, ...SWEEP_WIDTHS];
  assert.ok(all.every((width, index) => index === 0 || Math.abs(width - all[index - 1]) >= 50));
});

test('sweepFigures: the rebuild time of every step, the frames over the budget, the first line kept while scrolled back and the end pinned while following', () => {
  const steps = [
    ...[3, 4, 5, 6, 7, 8, 9, 10, 11, 40].map((ms) => step('back', ms)),
    ...[2, 2, 2, 2, 2, 2, 2, 2, 2, 2].map((ms) => step('end', ms)),
  ];
  steps[1] = step('back', 4, { first: { n: 43 }, intervals: [16.7, 25, 40] });
  steps[12] = step('end', 2, { following: false });
  steps[13] = step('end', 2, { atEnd: false });
  const figures = sweepFigures(steps, 42);
  assert.equal(figures.rebuild.max, 40);
  assert.equal(figures.rebuild.count, 20);
  assert.deepEqual(figures.keptFirstLine, { kept: 9, of: 10 });
  assert.deepEqual(figures.pinnedEnd, { pinned: 8, of: 10 });
  assert.equal(figures.frames.over20, 2);
  assert.equal(figures.frames.over33, 1);
  assert.equal(figures.frames.intervalMax, 40);
  assert.equal(figures.frames.workMax, 2);
});

test('sweepFigures: a scrolled-back step that shows no first line did not keep it', () => {
  const figures = sweepFigures([step('back', 5, { first: undefined })], 42);
  assert.deepEqual(figures.keptFirstLine, { kept: 0, of: 1 });
});

test('giantFigures: the row is bounded when the text in the DOM is no more than the characters of its rows and the control', () => {
  const bounded = giantFigures({
    rowTextLength: 6_200,
    bodyTextLength: 6_000,
    columns: 120,
    cap: 50,
  });
  assert.equal(bounded.limit, 50 * 120);
  assert.equal(bounded.bounded, true);
  assert.equal(
    giantFigures({ rowTextLength: 1_048_700, bodyTextLength: 1_048_576, columns: 120, cap: 50 })
      .bounded,
    false,
  );
});

test('layoutBytesPerLine: the bytes of the index and of the per-line measures over the lines held, and what they add to the heap per line', () => {
  // A buffer of 100,000 lines has 131,072 slots: the heights (8 B) and the tree (8 B and one slot more), the flags (1 B) and the measures (4 B).
  const figures = layoutBytesPerLine(
    { indexBytes: 131_072 * 8 + 131_073 * 8, measureBytes: 131_072 * 5 },
    100_000,
    188,
  );
  assert.equal(figures.index, 21);
  assert.equal(figures.measures, 7);
  assert.equal(figures.layout, 28);
  assert.equal(figures.total, 216);
});
