import { afterEach, test } from 'vitest';
import assert from 'node:assert/strict';
import { bootUiTelemetry, type BootedTelemetry } from '../boot';
import { PageStartup, type StartupEnv, type StartupRecord } from '../startup';
import { FakeEnv, FakeTime, tick } from './fakes';

function harness() {
  const time = new FakeTime();
  const env = new FakeEnv(time);
  const startupEnv: StartupEnv = {
    timeOrigin: time.origin,
    now: () => env.now(),
    raf: (cb) => env.raf(cb),
    cancelRaf: (id) => {
      env.cancelRaf(id);
    },
  };
  const sent: StartupRecord[] = [];
  const startup = new PageStartup(startupEnv);
  startup.connect((record) => {
    sent.push(record);
  });
  return { time, env, startup, sent };
}

test('sends one app.startup record: the time origin as epoch ms and each mark after it', () => {
  const h = harness();
  h.startup.mark('js.main.start', 40);
  h.time.advance(200);
  h.startup.mark('js.first.commit'); // perf 1200
  h.startup.setLevel('local');
  h.time.advance(300);
  h.startup.settled(); // perf 1500
  h.env.frame(16); // the frame that paints the settled page: 1516
  assert.equal(h.sent.length, 0, 'the first rAF runs before that frame paints');
  h.env.frame(16); // 1532
  assert.deepEqual(h.sent, [
    {
      kind: 'startup',
      name: 'app.startup',
      timeOriginMs: 1_700_000_000_000,
      marks: { 'js.main.start': 40, 'js.first.commit': 1200, ui_interactive: 1532 },
    },
  ]);
  // The wall clock of a mark is the origin plus its offset.
  assert.equal(h.sent[0].timeOriginMs + h.sent[0].marks.ui_interactive, h.time.now());
});

test('sends once: later settles, marks and levels change nothing', () => {
  const h = harness();
  h.startup.setLevel('all');
  h.startup.settled();
  h.env.frame(16);
  h.env.frame(16);
  assert.equal(h.sent.length, 1);
  h.startup.settled();
  h.startup.mark('js.main.start');
  h.startup.setLevel('local');
  h.env.frame(16);
  h.env.frame(16);
  assert.equal(h.sent.length, 1);
  assert.equal(h.env.rafRequests, 2, 'one double rAF in all');
});

test('waits for a painted frame: no ui_interactive from the commit alone', () => {
  const h = harness();
  h.startup.setLevel('local');
  h.startup.mark('js.first.commit');
  h.env.frame(16);
  h.env.frame(16);
  assert.equal(h.sent.length, 0, 'nothing until the first page settles');
  assert.equal(h.env.rafRequests, 0);
  h.startup.settled();
  assert.equal(h.env.pendingRaf(), 1);
  h.env.frame(16);
  assert.equal(h.env.pendingRaf(), 1, 'the second rAF is asked for inside the first');
  h.env.frame(16);
  assert.equal(h.sent.length, 1);
  assert.equal(h.env.pendingRaf(), 0);
});

test('at off: no rAF, nothing sent, nothing held', () => {
  const h = harness();
  h.startup.setLevel('off');
  h.startup.mark('js.main.start');
  h.startup.mark('js.first.commit');
  h.startup.settled();
  h.env.frame(16);
  h.env.frame(16);
  assert.equal(h.env.rafRequests, 0);
  assert.deepEqual(h.sent, []);
  assert.deepEqual(h.startup.state().marks, {});
  // Off ends the marks for this document: a later level sends nothing.
  h.startup.setLevel('all');
  h.startup.settled();
  h.env.frame(16);
  h.env.frame(16);
  assert.equal(h.env.rafRequests, 0);
  assert.deepEqual(h.sent, []);
});

test('before the level is known: marks are held, no rAF; off drops them', () => {
  const h = harness();
  h.startup.mark('js.main.start', 12);
  h.startup.mark('js.first.commit', 300);
  h.startup.settled();
  assert.equal(h.env.rafRequests, 0, 'no rAF until the level is known');
  assert.deepEqual(h.startup.state().marks, { 'js.main.start': 12, 'js.first.commit': 300 });
  h.startup.setLevel('off');
  assert.deepEqual(h.startup.state().marks, {});
  assert.equal(h.startup.state().done, true);
  assert.equal(h.env.rafRequests, 0);
  assert.deepEqual(h.sent, []);
});

test('a page that settled before the level was known is timed at its settle, not at the level', () => {
  const h = harness();
  h.startup.mark('js.main.start', 12);
  h.time.advance(400);
  h.startup.settled(); // perf 1400
  const settledAt = h.env.now();
  assert.equal(h.env.rafRequests, 0, 'no rAF before the level is known');
  h.time.advance(2000); // the level answers late
  h.startup.setLevel('error');
  assert.equal(h.env.rafRequests, 0, 'the settle time is the mark: no rAF needed');
  assert.equal(h.sent.length, 1);
  assert.equal(h.sent[0].marks.ui_interactive, settledAt);
  assert.equal(h.sent[0].marks['js.main.start'], 12);
});

test('a page that settled before the level was known sends nothing at off', () => {
  const h = harness();
  h.startup.settled();
  h.startup.setLevel('off');
  assert.equal(h.env.rafRequests, 0);
  assert.deepEqual(h.sent, []);
  assert.deepEqual(h.startup.state().marks, {});
});

test('a switch to off while waiting for the frame cancels it', () => {
  const h = harness();
  h.startup.setLevel('local');
  h.startup.settled();
  h.env.frame(16);
  assert.equal(h.env.pendingRaf(), 1);
  h.startup.setLevel('off');
  assert.equal(h.env.pendingRaf(), 0, 'the pending rAF is cancelled');
  h.env.frame(16);
  assert.deepEqual(h.sent, []);
});

test('a record that is ready before the telemetry is connected goes once it is', () => {
  const time = new FakeTime();
  const env = new FakeEnv(time);
  const startup = new PageStartup({
    timeOrigin: time.origin,
    now: () => env.now(),
    raf: (cb) => env.raf(cb),
    cancelRaf: (id) => {
      env.cancelRaf(id);
    },
  });
  startup.setLevel('local');
  startup.settled();
  env.frame(16);
  env.frame(16);
  const sent: StartupRecord[] = [];
  startup.connect((record) => {
    sent.push(record);
  });
  assert.equal(sent.length, 1);
});

let booted: BootedTelemetry | undefined;
afterEach(async () => {
  await booted?.dispose();
  booted = undefined;
});

test('through the page telemetry: the record follows the host level and goes in one envelope at once', async () => {
  const time = new FakeTime();
  const env = new FakeEnv(time);
  const ingested: string[] = [];
  let answer!: (state: unknown) => void;
  const levels: string[] = [];
  const startup = new PageStartup({
    timeOrigin: time.origin,
    now: () => env.now(),
    raf: (cb) => env.raf(cb),
    cancelRaf: (id) => {
      env.cancelRaf(id);
    },
  });
  booted = bootUiTelemetry({
    ingest: async (payload) => {
      ingested.push(payload);
    },
    levels: {
      read: async () =>
        new Promise((resolve) => {
          answer = resolve;
        }),
      subscribe: () => () => undefined,
    },
    onLevel: (level) => {
      levels.push(level);
      startup.setLevel(level);
    },
    install: { env, clock: time, timers: time, fetchHost: { fetch: () => undefined } },
  });
  const telemetry = booted.telemetry;
  startup.connect((record) => {
    telemetry.startup(record);
  });
  startup.mark('js.main.start', 5);
  startup.settled();
  assert.equal(env.rafRequests, 0, 'the page telemetry starts off and so do the marks');
  answer({ level: 'local' });
  await tick();
  assert.deepEqual(levels, ['local']);
  env.frame(16);
  env.frame(16);
  await tick();
  const records = ingested.flatMap(
    (payload) =>
      (JSON.parse(payload) as { records: Array<{ kind: string; name: string; marks?: unknown }> })
        .records,
  );
  const startups = records.filter((r) => r.kind === 'startup');
  assert.equal(startups.length, 1, 'flushed without waiting for the interval');
  assert.equal(startups[0].name, 'app.startup');
});

test('the page telemetry drops a startup record at off', async () => {
  const time = new FakeTime();
  const env = new FakeEnv(time);
  const ingested: string[] = [];
  booted = bootUiTelemetry({
    ingest: async (payload) => {
      ingested.push(payload);
    },
    levels: { read: async () => ({ level: 'off' }), subscribe: () => () => undefined },
    install: { env, clock: time, timers: time, fetchHost: { fetch: () => undefined } },
  });
  await tick();
  booted.telemetry.startup({
    kind: 'startup',
    name: 'app.startup',
    timeOriginMs: time.origin,
    marks: { ui_interactive: 1 },
  });
  await booted.telemetry.flush();
  assert.deepEqual(ingested, []);
  assert.equal(time.pendingTimers(), 0);
});
