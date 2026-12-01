// node --test bench/log/order.test.mjs
import assert from 'node:assert/strict';
import test from 'node:test';
import { inversions, lateLines, orderMetrics, sourceViolations } from './order.mjs';

/** The count by definition, for a sequence short enough to compare every pair. */
const bruteForce = (values) => {
  let count = 0;
  for (let first = 0; first < values.length; first += 1) {
    for (let second = first + 1; second < values.length; second += 1) {
      if (values[first] > values[second]) count += 1;
    }
  }

  return count;
};

test('inversions: none in order, all of them in reverse, and equal values are not one', () => {
  assert.equal(inversions([1, 2, 3, 4]), 0);
  assert.equal(inversions([4, 3, 2, 1]), 6);
  assert.equal(inversions([2, 2, 2]), 0);
  assert.equal(inversions([2, 2, 1]), 2);
  assert.equal(inversions([]), 0);
  assert.equal(inversions([5]), 0);
});

test('inversions: agrees with the definition on sequences of every length up to a few merge widths, and leaves its input as it was', () => {
  let state = 12345;
  const next = () => {
    state = (Math.imul(state, 1103515245) + 12345) >>> 0;
    return state % 50;
  };

  for (let length = 0; length <= 40; length += 1) {
    const values = Array.from({ length }, next);
    const copy = [...values];
    assert.equal(inversions(values), bruteForce(values), `length ${length}`);
    assert.deepEqual(values, copy);
  }
});

test('lateLines: a line is late when a line before it has a later time, however many lines that is', () => {
  assert.equal(lateLines([1, 2, 3]), 0);
  assert.equal(lateLines([1, 3, 2]), 1);
  // One late line is behind three later ones: three inversions, one late line.
  assert.equal(lateLines([5, 6, 7, 1]), 1);
  assert.equal(inversions([5, 6, 7, 1]), 3);
  assert.equal(lateLines([3, 3, 3]), 0);
});

test('sourceViolations: a source whose seq goes down, or repeats, is a violation, and each source is read alone', () => {
  assert.equal(sourceViolations([0, 1, 0, 1], [1, 2, 3, 4]), 0);
  assert.equal(sourceViolations([0, 1, 0, 1], [3, 2, 1, 4]), 1);
  assert.equal(sourceViolations([0, 0], [2, 1]), 1);
  assert.equal(sourceViolations([0, 0], [2, 2]), 1);
  assert.equal(sourceViolations([], []), 0);
});

test('orderMetrics: rates per 10,000 lines, nearest-rank percentiles of the delays that exist, and the hold as it was recorded', () => {
  const metrics = orderMetrics({
    delays: [150, 160, 170, Number.NaN, 400],
    times: [10, 30, 20, 40, 50],
    slots: [0, 1, 0, 1, 0],
    seqs: [1, 2, 3, 4, 5],
    heldMax: 77,
  });
  assert.equal(metrics.lines, 5);
  assert.equal(metrics.heldMax, 77);
  assert.deepEqual(metrics.releaseMs, { count: 4, p50: 160, p95: 400, max: 400 });
  assert.equal(metrics.inversions, 1);
  assert.equal(metrics.inversionsPer10k, 2000);
  assert.equal(metrics.lateLines, 1);
  assert.equal(metrics.lateLinesPer10k, 2000);
  assert.equal(metrics.sourceOrderViolations, 0);
});

test('orderMetrics: a window with no line says nothing rather than zero', () => {
  const metrics = orderMetrics({ delays: [], times: [], slots: [], seqs: [], heldMax: 0 });
  assert.equal(metrics.lines, 0);
  assert.equal(metrics.inversionsPer10k, null);
  assert.equal(metrics.releaseMs.p95, null);
});
