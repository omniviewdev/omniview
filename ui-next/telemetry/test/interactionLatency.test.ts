import { test } from 'vitest';
import assert from 'node:assert/strict';
import { InteractionLatency } from '../interactionLatency';
import { ContextManager, IdGenerator } from '../traceContext';
import { ATTR, METRIC, SPAN } from '../registry';
import { FakeEnv, FakePerformanceObserver, FakeTime, RecordingRecorder, seqRandom } from './fakes';

function setup(opts: { types?: readonly string[]; sampled?: boolean } = {}) {
  const time = new FakeTime();
  const env = new FakeEnv(time, { perfObserverTypes: opts.types });
  const rec = new RecordingRecorder();
  const contexts = new ContextManager(() => time.now());
  const il = new InteractionLatency({
    env, recorder: rec, getSurface: () => 'resource_list', clock: time, contexts, ids: new IdGenerator(seqRandom(5)), sample: () => opts.sampled ?? true,
  });
  il.start();
  return { time, env, rec, contexts, il };
}

const lat = (rec: RecordingRecorder) => rec.hist.filter((h) => h.name === METRIC.INTERACTION_LATENCY);

test('rAF fallback: input timeStamp → setTimeout(0) after the next frame', () => {
  const { time, env, rec, contexts } = setup();
  env.emit('window', 'pointerdown');
  const amb = contexts.active();
  assert.equal(amb?.via, 'ambient', 'binding calls from here on join the interaction');
  env.frame(30); // rAF runs at +30, queues setTimeout(0)
  assert.equal(lat(rec).length, 0, 'not before the post-frame task');
  time.advance(2); // the timeout task runs when due
  assert.equal(lat(rec).length, 1);
  assert.equal(lat(rec)[0].value, 30);
  assert.deepEqual(lat(rec)[0].attrs, { [ATTR.INTERACTION_TYPE]: 'pointer', [ATTR.UI_SURFACE]: 'resource_list', [ATTR.MEASURE_SOURCE]: 'raf' });
  const span = rec.spans[0];
  assert.equal(span.name, SPAN.INTERACTION);
  assert.equal(span.traceId, amb.ctx.traceId);
  assert.equal(span.spanId, amb.ctx.spanId);
  assert.equal(span.endMs - span.startMs, 30);
});

test('several inputs before one frame share a rAF, each from its own timestamp; key autorepeat is ignored', () => {
  const { time, env, rec } = setup();
  env.emit('window', 'keydown');
  time.advance(10);
  env.emit('window', 'keydown', { repeat: true });
  env.emit('window', 'pointerdown');
  assert.equal(env.pendingRaf(), 1);
  env.frame(6);
  time.advance(0);
  assert.deepEqual(lat(rec).map((h) => [h.attrs[ATTR.INTERACTION_TYPE], h.value]), [['key', 16], ['pointer', 6]]);
});

test('hidden window: no rAF ever fires, so measurements are dropped instead of hanging', () => {
  const { time, env, rec, il } = setup();
  env.isVisible = false;
  env.emit('window', 'pointerdown');
  assert.equal(env.pendingRaf(), 0);
  assert.equal(il.stats().dropped, 1);
  env.isVisible = true;
  env.emit('window', 'pointerdown');
  env.isVisible = false; // hidden before the frame: rAF never runs
  time.advance(2500);
  assert.equal(il.stats().pending, 0);
  assert.equal(il.stats().dropped, 2);
  assert.equal(lat(rec).length, 0);
});

test('a future-epoch timeStamp is not trusted', () => {
  const { time, env, rec } = setup();
  env.emit('window', 'pointerdown', { timeStamp: Date.now() });
  env.frame(20);
  time.advance(0);
  assert.equal(lat(rec)[0].value, 20);
});

test('Event Timing (WebView2): uses entry durations, max over the interaction; unseen fast interactions count as threshold/2', () => {
  const { time, env, rec, il } = setup({ types: ['event', 'long-animation-frame'] });
  assert.equal(il.stats().source, 'event_timing');
  const t0 = time.perf;
  env.emit('window', 'pointerdown');
  time.advance(300);
  env.emit('window', 'keydown'); // fast: Event Timing reports nothing below the 16 ms threshold
  FakePerformanceObserver.deliver('event', [
    { entryType: 'event', name: 'pointerdown', startTime: t0, duration: 120, interactionId: 7 },
    { entryType: 'event', name: 'pointerup', startTime: t0 + 60, duration: 152, interactionId: 7 },
    { entryType: 'event', name: 'mousemove', startTime: t0, duration: 400 },
  ]);
  assert.equal(env.pendingRaf(), 0, 'no rAF work when Event Timing exists');
  time.advance(1000);
  time.advance(1000);
  assert.deepEqual(lat(rec).map((h) => [h.attrs[ATTR.INTERACTION_TYPE], h.value, h.attrs[ATTR.MEASURE_SOURCE]]), [
    ['pointer', 152, 'event_timing'],
    ['key', 8, 'event_timing'],
  ]);
});

test('unsampled interactions keep their span only when slow', () => {
  const { time, env, rec } = setup({ sampled: false });
  env.emit('window', 'pointerdown');
  env.frame(40);
  time.advance(0);
  env.emit('window', 'pointerdown');
  env.frame(260);
  time.advance(0);
  assert.equal(lat(rec).length, 2);
  assert.equal(rec.spans.length, 1);
  assert.equal(rec.spans[0].attrs[ATTR.SAMPLING_REASON], 'slow');
});

test('stop removes listeners and pending work', () => {
  const { env, il } = setup({ types: ['event'] });
  env.emit('window', 'pointerdown');
  il.stop();
  assert.equal(env.listenerCount(), 0);
  assert.equal(il.stats().pending, 0);
  assert.equal(env.time.pendingTimers(), 0);
});
