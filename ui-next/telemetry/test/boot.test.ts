import { afterEach, test } from 'vitest';
import assert from 'node:assert/strict';
import { bootUiTelemetry, consentLevelOf, type BootedTelemetry } from '../boot';
import type { FetchHost } from '../traceTransport';
import { installCallTracer } from '../wailsCall';
import { FakeEnv, FakeTime, tick } from './fakes';

let booted: BootedTelemetry | undefined;
afterEach(async () => {
  await booted?.dispose();
  booted = undefined;
});

function feed() {
  let listener: ((state: unknown) => void) | undefined;
  let answer!: (state: unknown) => void;
  let fail!: (error: unknown) => void;
  const read = new Promise<unknown>((resolve, reject) => {
    answer = resolve;
    fail = reject;
  });
  return {
    levels: {
      read: async () => read,
      subscribe: (l: (state: unknown) => void) => {
        listener = l;
        return () => {
          listener = undefined;
        };
      },
    },
    answer,
    fail,
    publish: (state: unknown) => listener?.(state),
    subscribed: () => listener !== undefined,
  };
}

function boot(levels: ReturnType<typeof feed>['levels']) {
  const time = new FakeTime();
  const env = new FakeEnv(time);
  const own = (): undefined => undefined;
  const fetchHost: FetchHost = { fetch: own };
  const ingested: string[] = [];
  booted = bootUiTelemetry({
    ingest: async (payload) => {
      ingested.push(payload);
    },
    levels,
    install: { env, clock: time, timers: time, fetchHost },
  });
  const level = () => (booted!.telemetry.stats() as { level: string }).level;
  return { time, env, fetchHost, own, ingested, level, booted };
}

test("starts off, before the host answers: no listeners, no rAF, no timers, the page's own fetch, nothing sent", async () => {
  const f = feed();
  const b = boot(f.levels);
  assert.equal(b.level(), 'off');
  assert.equal(b.env.listenerCount(), 0);
  assert.equal(b.env.pendingRaf(), 0);
  assert.equal(b.time.pendingTimers(), 0);
  assert.equal(b.fetchHost.fetch, b.own);
  assert.ok(b.booted.tracing, 'Call.ByID is held by this install');
  b.booted.telemetry.boundary({ source: 'root_boundary' })(new Error('before the level'));
  await b.booted.telemetry.flush();
  assert.deepEqual(b.ingested, []);
});

test('follows the host: the first read, then each published level', async () => {
  const f = feed();
  const b = boot(f.levels);
  f.answer({ level: 'local', locked: false, source: 'settings' });
  await tick();
  assert.equal(b.level(), 'local');
  assert.ok(b.env.listenerCount() > 0);
  assert.notEqual(b.fetchHost.fetch, b.own, 'the traceparent interceptor is installed');

  f.publish({ level: 'off', locked: true, source: 'policy' });
  assert.equal(b.level(), 'off');
  assert.equal(b.env.listenerCount(), 0);
  assert.equal(b.fetchHost.fetch, b.own);
  assert.equal(b.time.pendingTimers(), 0);
});

test('a level published before the first read answers wins over that older answer', async () => {
  const f = feed();
  const b = boot(f.levels);
  f.publish({ level: 'all', locked: false, source: 'settings' });
  f.answer({ level: 'off', locked: false, source: 'settings' });
  await tick();
  assert.equal(b.level(), 'all');
});

test('a missing, failed or unknown answer is off', async () => {
  const f = feed();
  const b = boot(f.levels);
  f.fail(new Error('no host'));
  await tick();
  assert.equal(b.level(), 'off');
  f.publish({ level: 'verbose' });
  assert.equal(b.level(), 'off');
  for (const state of [undefined, null, {}, { level: 1 }, 'everything', { level: 'ALL' }]) {
    assert.equal(consentLevelOf(state), 'off');
  }

  for (const level of ['off', 'local', 'crash', 'error', 'all']) {
    assert.equal(consentLevelOf({ level }), level);
  }
});

test('dispose stops following the host and frees Call.ByID; a second boot while one stands does not stack tracers', async () => {
  const f = feed();
  const b = boot(f.levels);
  const second = bootUiTelemetry({
    ingest: async () => undefined,
    levels: feed().levels,
    install: { env: new FakeEnv(new FakeTime()), fetchHost: { fetch: () => undefined } },
  });
  assert.equal(second.tracing, false);
  await second.dispose();
  assert.equal(
    installCallTracer((byID) => byID).installed,
    false,
    'the first install still holds Call.ByID',
  );

  await b.booted.dispose();
  booted = undefined;
  assert.equal(f.subscribed(), false);
  const next = installCallTracer((byID) => byID);
  assert.equal(next.installed, true);
  next.uninstall();
});
