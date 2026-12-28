import { test } from 'vitest';
import assert from 'node:assert/strict';
import { MetricAggregator, bucketIndex, seriesKey } from '../metrics';
import { Metrics } from '../../../telemetry/gen/ts/telemetry.gen';
import { ATTR, METRIC, METRICS } from '../registry';
import type { Attrs } from '../types';
import { FakeTime } from './fakes';

test('bucketIndex uses upper-inclusive bounds and +Inf', () => {
  const b = METRICS[METRIC.BINDING_DURATION].bounds!;
  assert.equal(bucketIndex(b, 0), 0);
  assert.equal(bucketIndex(b, 1), 0);
  assert.equal(bucketIndex(b, 1.0001), 1);
  assert.equal(bucketIndex(b, 5000), b.length - 1);
  assert.equal(bucketIndex(b, 5001), b.length);
});

test('series key is attribute-order independent', () => {
  assert.equal(seriesKey('m', { a: 1, b: 'x' }), seriesKey('m', { b: 'x', a: 1 }));
  assert.notEqual(seriesKey('m', { a: 1 }), seriesKey('m', { a: '1 ' }));
  assert.notEqual(seriesKey('m', { a: 1 }), seriesKey('m', { a: '1' }), 'a value keeps its type');
  assert.notEqual(seriesKey('m', { a: true }), seriesKey('m', { a: 'true' }));
});

test('series key is unambiguous: a value that spells the delimiters is not another attribute set', () => {
  const sets: Attrs[] = [
    { 'plugin.a': 'x\u0000plugin.b=y' },
    { 'plugin.a': 'x', 'plugin.b': 'y' },
    { 'plugin.a': 'x","plugin.b":"y' },
    { 'plugin.a': 'x,"plugin.b":"y"' },
  ];
  assert.equal(new Set(sets.map((a) => seriesKey('m', a))).size, sets.length);

  const agg = new MetricAggregator({ clock: new FakeTime() });
  for (const a of sets) {
    agg.count(METRIC.LONG_FRAME_COUNT, 1, a);
  }

  assert.deepEqual(
    agg.drain().map((p) => p.attrs),
    sets,
    'each set keeps its own series and attributes',
  );
});

test('aggregates histograms and counters per series and drains deltas', () => {
  const time = new FakeTime();
  const agg = new MetricAggregator({ clock: time });
  for (const v of [3, 3, 40, 7000]) {
    agg.histogram(METRIC.BINDING_DURATION, v, { d: 'resource' });
  }

  agg.count(METRIC.LONG_FRAME_COUNT, 1, { s: 'logs' });
  agg.count(METRIC.LONG_FRAME_COUNT, 2, { s: 'logs' });
  time.advance(5000);
  const pts = agg.drain();
  assert.equal(pts.length, 2);
  const h = pts.find((p) => p.instrument === 'histogram')!;
  assert.equal(h.count, 4);
  assert.equal(h.sum, 7046);
  assert.equal(h.min, 3);
  assert.equal(h.max, 7000);
  assert.equal(
    h.buckets!.reduce((a, b) => a + b, 0),
    4,
  );
  assert.equal(h.buckets![2], 2); // (2,5]
  assert.equal(h.buckets![h.buckets!.length - 1], 1); // +Inf
  assert.equal(h.endMs - h.startMs, 5000);
  const c = pts.find((p) => p.instrument === 'counter')!;
  assert.equal(c.sum, 3);
  assert.deepEqual(agg.drain(), [], 'delta: nothing left after a drain');
});

test('undeclared metrics and wrong instruments are dropped', () => {
  const agg = new MetricAggregator({ clock: new FakeTime() });
  agg.histogram('made.up', 1, {});
  agg.count(METRIC.BINDING_DURATION, 1, {}); // a histogram used as a counter
  agg.histogram(METRIC.BINDING_DURATION, NaN, {});
  assert.equal(agg.undeclared, 2);
  assert.equal(agg.drain().length, 0);
});

test('cardinality cap folds new series into one overflow series', () => {
  const agg = new MetricAggregator({ clock: new FakeTime(), maxSeriesPerMetric: 3 });
  for (let i = 0; i < 10; i++) {
    agg.count(METRIC.UI_ERROR_COUNT, 1, { k: `v${i}` });
  }

  const pts = agg.drain();
  assert.equal(pts.length, 4);
  const overflow = pts.find((p) => p.attrs[ATTR.TELEMETRY_OVERFLOW] === true)!;
  assert.equal(overflow.sum, 7);
});

test('define adds plugin metrics but never replaces a host one', () => {
  const agg = new MetricAggregator({ clock: new FakeTime() });
  assert.equal(
    agg.define('plugin.acme.x', { instrument: 'histogram', unit: 'ms', bounds: [1, 10] }),
    true,
  );
  assert.equal(agg.define(METRIC.BINDING_DURATION, { instrument: 'counter', unit: '1' }), false);
  agg.histogram('plugin.acme.x', 5, {});
  assert.deepEqual(agg.drain()[0].buckets, [0, 1, 0]);
});

test('every page metric is a registry counter or histogram, with the registry buckets as its bounds (the host refuses any other)', () => {
  for (const name of Object.values(METRIC)) {
    const def = METRICS[name];
    assert.ok(def, `${name} is a page metric`);
    assert.equal(def.instrument, Metrics[name].instrument, name);
    if (def.instrument === 'histogram') {
      assert.deepEqual(def.bounds, Metrics[name].buckets, name);
    }
  }
});

test('an idle aggregator opens its window at the next observation, never at the last drain', () => {
  const time = new FakeTime();
  const agg = new MetricAggregator({ clock: time });
  agg.drain();
  time.advance(30 * 3600_000); // a day and more with nothing recorded
  agg.count(METRIC.LONG_FRAME_COUNT, 1, {});
  time.advance(5000);
  const [p] = agg.drain();
  assert.equal(p.endMs - p.startMs, 5000);
});

test('a histogram series keeps one exemplar per window: the slowest observation that has a trace', () => {
  const time = new FakeTime();
  const agg = new MetricAggregator({ clock: time });
  const attrs = { [ATTR.OP_DOMAIN]: 'resource', [ATTR.OUTCOME]: 'success' };
  const other = { [ATTR.OP_DOMAIN]: 'plugin', [ATTR.OUTCOME]: 'success' };
  const a = { traceId: 'a'.repeat(32), spanId: 'a'.repeat(16) };
  const b = { traceId: 'b'.repeat(32), spanId: 'b'.repeat(16) };

  agg.histogram(METRIC.BINDING_DURATION, 50, attrs, a);
  time.advance(10);
  agg.histogram(METRIC.BINDING_DURATION, 900, attrs); // slower, but its trace is not kept: no exemplar
  agg.histogram(METRIC.BINDING_DURATION, 20, attrs, b); // kept, but not the slowest
  time.advance(10);
  agg.histogram(METRIC.BINDING_DURATION, 70, other);

  const points = agg.drain();
  const withExemplar = points.find((p) => p.attrs[ATTR.OP_DOMAIN] === 'resource')!;
  assert.deepEqual(withExemplar.exemplar, { ...a, value: 50, atMs: withExemplar.exemplar!.atMs });
  assert.equal(withExemplar.count, 3, 'the exemplar does not change the aggregate');
  assert.equal(withExemplar.max, 900);
  assert.equal(
    points.find((p) => p.attrs[ATTR.OP_DOMAIN] === 'plugin')!.exemplar,
    undefined,
    'no observation named a trace',
  );

  // The next window starts with no exemplar.
  agg.histogram(METRIC.BINDING_DURATION, 5, attrs);
  assert.equal(agg.drain()[0].exemplar, undefined);
});
