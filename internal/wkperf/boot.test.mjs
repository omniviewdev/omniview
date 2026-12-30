import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { PerformanceObserver, performance } from 'node:perf_hooks';
import test from 'node:test';
import { pathToFileURL } from 'node:url';
import { runInNewContext } from 'node:vm';

const source = readFileSync(new URL('./boot.js', import.meta.url), 'utf8');
const boot = `${source}(false);`;
const callID = 'AbCdEf0123456789_xY-z';

function bootRecorder(Observer = PerformanceObserver, script = boot) {
  const window = { addEventListener() {}, location: { origin: 'https://wkperf.example' } };
  const document = { addEventListener() {} };
  runInNewContext(script, { window, document, performance, PerformanceObserver: Observer, console, setTimeout, clearTimeout });
  return { window, document, recorder: window.__omniviewWKPerf };
}

function captureCalls({ window, recorder }) {
  const rows = [];
  recorder.attach(async (method, tx) => {
    assert.notEqual(window.__wailsBridgeTrace, true, 'profiler call made while observing Wails stages');
    if (method.endsWith('.Echo')) return { tx, payload: '', ts: 4, clock: 'go.process_monotonic', unit: 'ns' };
    assert.ok(method.endsWith('.Record'));
    rows.push(...tx);
  });
  return rows;
}

test('persists overflow evidence, retries rejected batches, and delivers later marks', async () => {
  const { recorder } = bootRecorder();
  const rows = [];
  let firstBatch = false;
  let failedLoss = false;
  recorder.attach(async (method, batch) => {
    if (method.endsWith('.Echo')) return { tx: batch, payload: '', ts: 4, clock: 'go.process_monotonic', unit: 'ns' };
    assert.ok(method.endsWith('.Record'));
    if (firstBatch) {
      firstBatch = false;
      recorder.mark('lost.in.flight');
      throw new Error('initial batch failed');
    }
    if (!failedLoss && batch.some(({ stage }) => stage === 'js.queue.overflow')) {
      failedLoss = true;
      throw new Error('loss batch failed');
    }
    rows.push(...batch);
  });
  // Finish the startup anchor before filling the queue.
  await Promise.resolve();
  await recorder.flush();
  rows.length = 0;

  firstBatch = true;
  for (let i = 0; i < 4096; i++) recorder.mark('retained', { i });
  recorder.mark('lost.before.flush');
  await assert.rejects(recorder.flush(), /initial batch failed/);
  await assert.rejects(recorder.flush(), /loss batch failed/);
  recorder.mark('later');
  await recorder.flush();
  await recorder.flush();

  assert.equal(rows.length, 4098);
  for (let i = 0; i < 4096; i++) {
    assert.equal(rows[i].stage, 'retained');
    assert.equal(rows[i].detail.i, i);
  }
  assert.equal(rows[4096].stage, 'js.queue.overflow');
  assert.equal(rows[4096].detail.dropped, 2);
  assert.equal(rows[4097].stage, 'later');
});

test('collects only in-window validated measures, preserves unrelated entries and restores flag', async (t) => {
  const fixture = bootRecorder();
  const { window, recorder } = fixture;
  const written = captureCalls(fixture);
  const valid = `wails.bridge.serialize:${callID}`;
  const old = `wails.bridge.fetch:${callID}`;
  const foreign = `another.measure:${callID}`;
  const shortID = 'wails.bridge.fetch:short';
  const badStage = `wails.bridge.unknown:${callID}`;
  for (const name of [valid, old, foreign, shortID, badStage]) t.after(() => performance.clearMeasures(name));
  performance.measure(old, { start: performance.now(), end: performance.now() });

  const report = await recorder.traceWailsCalls(async () => {
    assert.equal(window.__wailsBridgeTrace, true);
    await assert.rejects(recorder.flush(), /cannot flush during a Wails trace workload/);
    for (const name of [valid, foreign, shortID, badStage]) {
      const start = performance.now();
      performance.measure(name, { start, end: performance.now(), detail: 'not captured' });
    }
  });
  assert.equal(report.status, 'observed');
  assert.equal(report.stages, 1);
  assert.equal(report.droppedStages, 0);
  assert.ok(!Object.hasOwn(window, '__wailsBridgeTrace'));
  const measures = written.filter(({ stage }) => stage.startsWith('wails.bridge.'));
  assert.deepEqual(measures.map(({ stage, phase, tx }) => ({ stage, phase, tx })), [
    { stage: 'wails.bridge.serialize', phase: 'begin', tx: callID },
    { stage: 'wails.bridge.serialize', phase: 'end', tx: callID },
  ]);
  assert.ok(measures.every(({ detail }) => detail === undefined));
  assert.ok(measures[0].ts <= measures[1].ts);
  assert.equal(performance.getEntriesByName(foreign).length, 1);
  assert.equal(performance.getEntriesByName(old).length, 1);

  window.__wailsBridgeTrace = 'previous';
  const workloadError = new Error('workload failed');
  await assert.rejects(recorder.traceWailsCalls(async () => { throw workloadError; }), error => error === workloadError);
  assert.equal(window.__wailsBridgeTrace, 'previous');
  assert.equal((await recorder.traceWailsCalls(async () => {})).status, 'no-stages-observed');
});

test('runs unsupported workload without claiming measurements', async () => {
  const fixture = bootRecorder(null);
  captureCalls(fixture);
  let ran = false;
  const report = await fixture.recorder.traceWailsCalls(async () => { ran = true; });
  await fixture.recorder.flush();
  assert.ok(ran);
  assert.equal(report.status, 'unsupported');
  assert.equal(report.stages, 0);
});

test('tells the page where the host records and listens and whether the Inspector was asked for, and nothing else the host sent', () => {
  const { recorder } = bootRecorder(PerformanceObserver, `${source}(true, {"trace":"/private/wkperf/trace.ndjson","listener":"http://127.0.0.1:50321","token":"capability"});`);
  assert.deepEqual(JSON.parse(JSON.stringify(recorder.status)), { trace: '/private/wkperf/trace.ndjson', listener: 'http://127.0.0.1:50321', inspector: true });
  assert.ok(Object.isFrozen(recorder.status));
  assert.doesNotMatch(JSON.stringify(recorder), /capability/);
});

test('a host with no listener leaves its address empty, and a status of the wrong type is not believed', () => {
  const none = bootRecorder(PerformanceObserver, `${source}(false, {"trace":"/private/wkperf/trace.ndjson","listener":""});`).recorder;
  assert.deepEqual(JSON.parse(JSON.stringify(none.status)), { trace: '/private/wkperf/trace.ndjson', listener: '', inspector: false });
  const wrong = bootRecorder(PerformanceObserver, `${source}(1, {"trace":7,"listener":null});`).recorder;
  assert.deepEqual(JSON.parse(JSON.stringify(wrong.status)), { trace: '', listener: '', inspector: false });
});

const patchedCalls = process.env.WKPERF_PATCHED_WAILS_CALLS;
test('collects real patched Wails ByName stages with the exact runtime IDs', { skip: !patchedCalls }, async (t) => {
  const { window, document, recorder } = bootRecorder();
  const previous = { window: globalThis.window, document: globalThis.document, fetch: globalThis.fetch };
  Object.assign(globalThis, { window, document });
  t.after(() => Object.assign(globalThis, previous));
  const persisted = [];
  const tracedRequests = [];
  const methodName = 'github.com/omniviewdev/omniview/internal/telemetry.TelemetryBinding.GetSharing';
  globalThis.fetch = async (url, { body, headers }) => {
    assert.equal(url.pathname, '/wails/runtime');
    const { args } = JSON.parse(body);
    const traceID = new Headers(headers).get('X-Wails-Bridge-Trace-ID');
    const name = args.methodName;
    if (name.endsWith('.Echo')) {
      assert.equal(traceID, null);
      return Response.json({ tx: args.args[0], payload: '', ts: 1, clock: 'go.process_monotonic', unit: 'ns' });
    }
    if (name.endsWith('.Record')) {
      assert.equal(traceID, null);
      persisted.push(...args.args[0]);
      return Response.json(null);
    }
    assert.equal(name, methodName);
    assert.equal(traceID, args['call-id']);
    assert.match(traceID, /^[A-Za-z0-9_-]{21}$/);
    tracedRequests.push(traceID);
    return Response.json('test transport result');
  };
  const { ByName } = await import(pathToFileURL(patchedCalls).href);
  recorder.attach(ByName);

  const report = await recorder.traceWailsCalls(async () => {
    await Promise.all([ByName(methodName), ByName(methodName)]);
  });
  assert.equal(report.status, 'observed');
  assert.equal(report.stages, 8);
  assert.equal(new Set(tracedRequests).size, 2);
  const stages = persisted.filter(({ stage }) => stage.startsWith('wails.bridge.'));
  assert.equal(stages.length, 16);
  for (const tx of tracedRequests) {
    assert.deepEqual(stages.filter(row => row.tx === tx && row.phase === 'begin').map(row => row.stage).sort(), [
      'wails.bridge.fetch', 'wails.bridge.parse-json', 'wails.bridge.receive-json', 'wails.bridge.serialize',
    ]);
  }
  assert.ok(!Object.hasOwn(window, '__wailsBridgeTrace'));
  assert.doesNotMatch(JSON.stringify(persisted), /test transport result|GetSharing/);
});
