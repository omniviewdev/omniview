import { test } from 'vitest';
import assert from 'node:assert/strict';
import { FrameSampler } from '../frameSampler';
import { ATTR, METRIC } from '../registry';
import { FakeEnv, FakePerformanceObserver, FakeTime, RecordingRecorder } from './fakes';

function setup(
  opts: {
    types?: readonly string[];
    idleMs?: number;
    recorder?: RecordingRecorder;
    resolvePlugin?: (u: string) => string | undefined;
  } = {},
) {
  const time = new FakeTime();
  const env = new FakeEnv(time, { perfObserverTypes: opts.types });
  const rec = opts.recorder ?? new RecordingRecorder();
  let surface = 'logs';
  const s = new FrameSampler({
    env,
    recorder: rec,
    getSurface: () => surface,
    idleMs: opts.idleMs ?? 2000,
    resolvePlugin: opts.resolvePlugin,
  });
  return { time, env, rec, s, setSurface: (v: string) => (surface = v) };
}

const frames = (rec: RecordingRecorder) => rec.hist.filter((h) => h.name === METRIC.FRAME_DURATION);

test('records frame gaps while visible, focused and active; the first frame after (re)start has no gap', () => {
  const { env, rec, s } = setup();
  s.start();
  assert.equal(env.pendingRaf(), 1);
  env.frame(16); // first tick: baseline only
  env.frame(17);
  env.frame(16);
  assert.deepEqual(
    frames(rec).map((h) => h.value),
    [17, 16],
  );
  assert.deepEqual(frames(rec)[0].attrs, {
    [ATTR.UI_SURFACE]: 'logs',
    [ATTR.MEASURE_SOURCE]: 'raf',
    [ATTR.REFRESH_CLASS]: 'unknown',
  });
});

test('stable visible cadence labels both frame metrics without changing the fixed long frame threshold', () => {
  for (const [hz, expected] of [
    [60, 'r60'],
    [90, 'r90-120'],
    [120, 'r90-120'],
    [144, 'r144+'],
    [30, 'unknown'],
  ] as const) {
    const { env, rec, s } = setup();
    s.start();
    for (let i = 0; i < 40; i++) {
      env.frame(1000 / hz + (i % 2 ? 0.1 : -0.1));
    }

    assert.equal(frames(rec).at(-1)!.attrs[ATTR.REFRESH_CLASS], expected);
    env.frame(40);
    env.frame(51);
    assert.equal(rec.countOf(METRIC.LONG_FRAME_COUNT), 1);
    assert.equal(
      rec.countOf(METRIC.LONG_FRAME_COUNT, (a) => a[ATTR.REFRESH_CLASS] === expected),
      1,
    );
    s.stop();
  }
});

test('missed vsyncs cannot downgrade a fast display; a display change permits fresh calibration', () => {
  const { env, rec, s } = setup({ idleMs: 1e6 });
  const sample = (hz: number) => {
    for (let i = 0; i < 40; i++) {
      env.frame(1000 / hz);
    }

    return frames(rec).at(-1)!.attrs[ATTR.REFRESH_CLASS];
  };

  s.start();
  assert.equal(sample(120), 'r90-120');
  assert.equal(sample(60), 'unknown');
  env.emit('window', 'resize');
  assert.equal(sample(60), 'r60');
  assert.equal(sample(144), 'r144+');
  env.setVisible(false);
  env.setVisible(true);
  env.frame(16);
  env.frame(16);
  assert.equal(frames(rec).at(-1)!.attrs[ATTR.REFRESH_CLASS], 'unknown');
  for (let i = 0; i < 60; i++) {
    env.frame(i % 2 ? 8 : 16);
  }

  assert.equal(frames(rec).at(-1)!.attrs[ATTR.REFRESH_CLASS], 'unknown');
  s.stop();
});

test('a busy renderer with regular but late callbacks does not establish a refresh class', () => {
  const { env, rec, s, time } = setup();
  env.now = () => time.perf + 8;
  s.start();
  for (let i = 0; i < 40; i++) {
    env.frame(1000 / 60);
  }

  assert.equal(frames(rec).at(-1)!.attrs[ATTR.REFRESH_CLASS], 'unknown');
  s.stop();
});

test('stops when hidden or blurred and resumes on return', () => {
  const { env, rec, s } = setup();
  s.start();
  env.frame(16);
  env.frame(16);
  env.setVisible(false);
  assert.equal(env.pendingRaf(), 0, 'no rAF while hidden');
  env.frame(1000);
  env.setVisible(true);
  s.noteActivity();
  env.frame(16);
  env.frame(16);
  assert.deepEqual(
    frames(rec).map((h) => h.value),
    [16, 16],
    'the hidden second is not a 1000 ms frame',
  );
  env.isFocused = false;
  env.emit('window', 'blur');
  assert.equal(env.pendingRaf(), 0);
  env.isFocused = true;
  env.emit('window', 'focus');
  assert.equal(env.pendingRaf(), 1);
});

test('idle detection: stops after idleMs without input or DOM change; a mutation or input restarts it', () => {
  const { env, rec, s } = setup({ idleMs: 100 });
  s.start();
  for (let i = 0; i < 10; i++) {
    env.frame(16);
  }

  assert.equal(env.pendingRaf(), 0, 'stopped ~100 ms after the last activity');
  const n = frames(rec).length;
  assert.ok(n >= 5 && n <= 7, `measured only the active window (${n})`);
  env.frame(5000);
  env.mutate();
  assert.equal(env.pendingRaf(), 1, 'a DOM change re-arms');
  env.frame(16);
  env.frame(16);
  assert.equal(frames(rec).at(-1)!.value, 16);
  for (let i = 0; i < 10; i++) {
    env.frame(16);
  }

  env.emit('window', 'pointermove');
  assert.equal(env.pendingRaf(), 1, 'input re-arms');
});

test('long frames (>50 ms) are counted by surface; suspensions are dropped', () => {
  const { env, rec, s, setSurface } = setup();
  s.start();
  env.frame(16);
  env.frame(40);
  env.frame(80);
  setSurface('graph');
  s.noteActivity();
  env.frame(120);
  s.noteActivity();
  env.frame(20_000); // a gap no hang explains: machine slept while "active"
  assert.equal(
    rec.countOf(METRIC.LONG_FRAME_COUNT, (a) => a[ATTR.UI_SURFACE] === 'logs'),
    1,
  );
  assert.equal(
    rec.countOf(METRIC.LONG_FRAME_COUNT, (a) => a[ATTR.UI_SURFACE] === 'graph'),
    1,
  );
  assert.equal(s.stats().droppedGaps, 1);
  assert.equal(s.stats().longFrames, 2);
});

test('cost budget: a sampler over budget duty-cycles, then recovers', () => {
  const time = new FakeTime();
  // A recorder that costs 0.2 ms per observation (4x the default 0.05 ms budget).
  const slow = new RecordingRecorder();
  const orig = slow.histogram.bind(slow);
  slow.histogram = (n, v, a) => {
    time.perf += 0.2;
    orig(n, v, a);
  };

  const env = new FakeEnv(time);
  const s = new FrameSampler({
    env,
    recorder: slow,
    getSurface: () => 'logs',
    idleMs: 1e9,
    dutyOnMs: 500,
    dutyOffMs: 2000,
  });
  s.start();
  for (let i = 0; i < 125; i++) {
    env.frame(16);
  }

  assert.equal(s.stats().degraded, true);
  let ran = 0;
  for (let i = 0; i < 40 && env.pendingRaf(); i++, ran++) {
    env.frame(16);
  }

  assert.equal(env.pendingRaf(), 0, 'off phase after dutyOnMs');
  assert.ok(ran <= 33, `on-phase limited to ~500 ms (${ran} frames)`);
  time.advance(2000);
  assert.equal(env.pendingRaf(), 1, 'resumes after dutyOffMs');
  assert.ok(s.stats().selfMsMax >= 0.2);
  s.drainSelf();
  const self = slow.hist.find((h) => h.name === METRIC.TELEMETRY_SELF)!;
  assert.ok(self.value > 0.15, `mean self cost per tick ${self.value}`);
  assert.equal(self.attrs[ATTR.TELEMETRY_COMPONENT], 'frame_sampler');
});

test('a stop during the duty-off phase does not keep a restarted sampler off', () => {
  const time = new FakeTime();
  const slow = new RecordingRecorder();
  const orig = slow.histogram.bind(slow);
  slow.histogram = (n, v, a) => {
    time.perf += 0.2;
    orig(n, v, a);
  };

  const env = new FakeEnv(time);
  const s = new FrameSampler({
    env,
    recorder: slow,
    getSurface: () => 'logs',
    idleMs: 1e9,
    dutyOnMs: 500,
    dutyOffMs: 2000,
  });
  s.start();
  for (let i = 0; i < 200 && env.pendingRaf(); i++) {
    env.frame(16);
  }

  assert.equal(env.pendingRaf(), 0, 'in the duty-off phase');
  s.stop();
  s.start();
  assert.equal(env.pendingRaf(), 1, 'sampling again right after the restart');
  time.advance(2000);
  assert.equal(env.pendingRaf(), 1, 'the cancelled off-phase timer did not fire');
});

test('cheap path stays under budget and never degrades', () => {
  const { env, s } = setup({ idleMs: 1e9 });
  s.start();
  for (let i = 0; i < 500; i++) {
    env.frame(16);
  }

  assert.equal(s.stats().degraded, false);
  assert.equal(s.stats().selfMsTotal, 0, 'fake clock: no time passes inside a tick');
});

test('Long Animation Frames (WebView2): long frames from LoAF with host-attributed plugin; rAF gaps do not double count', () => {
  const { env, rec, s } = setup({
    types: ['long-animation-frame', 'event'],
    resolvePlugin: (u) => (u.startsWith('omniview-plugin://acme/') ? 'acme' : undefined),
  });
  s.start();
  assert.equal(s.stats().source, 'loaf');
  env.frame(16);
  env.frame(90); // rAF sees it, LoAF reports it
  FakePerformanceObserver.deliver('long-animation-frame', [
    {
      entryType: 'long-animation-frame',
      name: 'long-animation-frame',
      startTime: 0,
      duration: 90,
      scripts: [
        { sourceURL: 'omniview-plugin://acme/assets/widgets.js', duration: 70 },
        { sourceURL: 'wails://localhost/assets/index.js', duration: 10 },
      ],
    },
    {
      entryType: 'long-animation-frame',
      name: 'long-animation-frame',
      startTime: 0,
      duration: 60,
      scripts: [{ sourceURL: 'wails://localhost/assets/index.js', duration: 55 }],
    },
    { entryType: 'long-animation-frame', name: 'long-animation-frame', startTime: 0, duration: 50 },
  ]);
  const longs = rec.counts.filter((c) => c.name === METRIC.LONG_FRAME_COUNT);
  assert.equal(longs.length, 2);
  assert.deepEqual(
    longs.map((c) => c.attrs[ATTR.ATTRIBUTED_PLUGIN]),
    ['acme', 'host'],
  );
  assert.ok(longs.every((c) => c.attrs[ATTR.MEASURE_SOURCE] === 'loaf'));
  assert.ok(longs.every((c) => c.attrs[ATTR.REFRESH_CLASS] === 'unknown'));
  assert.equal(frames(rec).length, 1, 'frame histogram still from rAF');
  env.isVisible = false;
  FakePerformanceObserver.deliver('long-animation-frame', [
    { entryType: 'long-animation-frame', name: 'x', startTime: 0, duration: 500 },
  ]);
  assert.equal(
    rec.counts.filter((c) => c.name === METRIC.LONG_FRAME_COUNT).length,
    2,
    'hidden: ignored',
  );
});

test('stop removes every listener, observer and pending frame', () => {
  const { env, s } = setup({ types: ['long-animation-frame'] });
  s.start();
  assert.ok(env.listenerCount() > 0);
  s.stop();
  assert.equal(env.listenerCount(), 0);
  assert.equal(env.pendingRaf(), 0);
  assert.ok(FakePerformanceObserver.instances.every((o) => o.observing === undefined));
  s.noteActivity();
  assert.equal(env.pendingRaf(), 0, 'activity after stop does nothing');
});

test("stop discards the self cost not yet drained: an off → on switch does not emit the earlier period's figure", () => {
  const { env, rec, s } = setup();
  s.start();
  env.frame(16);
  env.frame(16);
  s.stop();
  s.start();
  s.drainSelf();
  assert.equal(rec.hist.filter((h) => h.name === METRIC.TELEMETRY_SELF).length, 0);
  env.frame(16);
  s.drainSelf();
  assert.equal(
    rec.hist.filter((h) => h.name === METRIC.TELEMETRY_SELF).length,
    1,
    "the new period's ticks still report",
  );
});

test('LoAF entries follow the rAF rule: ignored while blurred or idle, counted again on activity', () => {
  const { env, rec, s, time } = setup({ types: ['long-animation-frame'], idleMs: 2000 });
  s.start(); // activity at start
  const loaf = (startTime: number) => {
    FakePerformanceObserver.deliver('long-animation-frame', [
      { entryType: 'long-animation-frame', name: 'x', startTime, duration: 120 },
    ]);
  };

  const longs = () => rec.countOf(METRIC.LONG_FRAME_COUNT);
  loaf(time.perf);
  assert.equal(longs(), 1, 'focused and active: counted');
  env.isFocused = false;
  env.emit('window', 'blur');
  loaf(time.perf);
  assert.equal(longs(), 1, 'blurred: ignored');
  env.isFocused = true;
  env.emit('window', 'focus');
  time.advance(2500);
  loaf(time.perf);
  assert.equal(longs(), 1, 'no input or DOM change for idleMs: ignored');
  const frameStart = time.perf;
  s.noteActivity(); // input handled inside that frame
  loaf(frameStart);
  assert.equal(longs(), 2, 'activity during the frame: counted');
});
