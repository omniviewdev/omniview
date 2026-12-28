import { test } from 'vitest';
import assert from 'node:assert/strict';
import { installUiTelemetry } from '../index';
import { parseTraceparent } from '../traceContext';
import { TRACEPARENT_HEADER, type FetchHost } from '../traceTransport';
import { ATTR, LOCAL, METRIC, SPAN } from '../registry';
import type { ConsentLevel, TelemetryRecord } from '../types';
import { FakeEnv, FakeTime, seqRandom, tick } from './fakes';

type Envelope = { v: number; dropped: number; records: TelemetryRecord[] };

function setup(level: ConsentLevel = 'local', batcher?: { maxBatchBytes?: number }) {
  const time = new FakeTime();
  const env = new FakeEnv(time);
  const fetchHost: FetchHost = { fetch: () => undefined };
  const requests: Array<{ headers: Record<string, string> }> = [];
  fetchHost.fetch = (_u, init) => {
    requests.push({ headers: (init?.headers ?? {}) as Record<string, string> });
    return undefined;
  };

  const origFetch = fetchHost.fetch;
  const settle: Array<() => void> = [];
  // Generated-binding stand-in: calls the (global) fetch synchronously, resolves when the test says so.
  const byId = async () => {
    fetchHost.fetch('http://wails.localhost/wails/runtime', {
      headers: { 'x-wails-client-id': 'c' },
      body: '{}',
    });
    return new Promise((r) =>
      settle.push(() => {
        r('ok');
      }),
    );
  };

  const envelopes: Envelope[] = [];
  const ingestCalls: string[] = [];
  let surface = '/clusters/x/widgets';
  const t = installUiTelemetry({
    bindings: {
      ResourceClient: { Get: byId },
      TelemetryClient: { IngestFrontend: async () => Promise.resolve() },
    },
    ingest: async (p) => {
      ingestCalls.push(p);
      envelopes.push(JSON.parse(p));
    },
    getSurface: () => surface,
    level,
    allow: { 'ResourceClient.Get': { domain: 'resource', name: 'get' } },
    env,
    clock: time,
    timers: time,
    fetchHost,
    random: seqRandom(42),
    sampleRatio: 1,
    resolvePlugin: (u) => (u.includes('omniview-plugin://acme/') ? 'acme' : undefined),
    batcher,
  });
  return {
    time,
    env,
    t,
    requests,
    settle,
    envelopes,
    ingestCalls,
    fetchHost,
    origFetch,
    setSurface: (s: string) => (surface = s),
  };
}

const records = (envs: Envelope[]) => envs.flatMap((e) => e.records);

test('click → binding → frames → error → one envelope with linked spans, aggregated metrics and a scrubbed error', async () => {
  const s = setup();
  s.setSurface('resource_list');
  s.env.emit('window', 'pointerdown');
  // React handles the click and, in an effect after the commit, calls a binding:
  await tick();
  const p = s.t.bindings.ResourceClient.Get();
  const tp = parseTraceparent(s.requests[0].headers[TRACEPARENT_HEADER])!;
  s.env.frame(16);
  s.time.advance(1); // post-frame task: interaction measured
  s.env.frame(70); // a long frame
  s.time.advance(20);
  s.settle[0]();
  await p;
  await tick();
  const err = new Error('widgets "billing-0" not found in /Users/sam/.acme/config');
  s.env.emit('window', 'error', { error: err, target: 'w', currentTarget: 'w' });
  await s.t.flush();

  assert.equal(s.envelopes.length, 1, 'one ingest call for everything');
  const all = records(s.envelopes);
  const interaction = all.find((r) => r.kind === 'span' && r.name === SPAN.INTERACTION)!;
  const binding = all.find((r) => r.kind === 'span' && r.name === SPAN.BINDING)!;
  assert.ok(interaction && binding && interaction.kind === 'span' && binding.kind === 'span');
  assert.equal(binding.traceId, interaction.traceId);
  assert.equal(binding.parentSpanId, interaction.spanId);
  assert.equal(tp.spanId, binding.spanId, 'Go receives the binding span as its parent');

  const metric = (name: string) => all.filter((r) => r.kind === 'metric' && r.name === name);
  assert.equal(metric(METRIC.BINDING_DURATION).length, 1);
  assert.equal(metric(METRIC.INTERACTION_LATENCY).length, 1);
  assert.ok(metric(METRIC.FRAME_DURATION).length >= 1);
  assert.equal(metric(METRIC.LONG_FRAME_COUNT)[0]?.attrs[ATTR.UI_SURFACE], 'resource_list');
  assert.ok(metric(METRIC.TELEMETRY_SELF).length === 1, 'the sampler reports its own cost');

  const ev = all.find((r) => r.kind === 'event')!;
  assert.ok(ev.kind === 'event');
  assert.equal(ev.attrs[ATTR.ERROR_MESSAGE], 'widgets "<str>" not found in <path>');
  assert.ok(
    ev.local?.[LOCAL.ERROR_RAW_MESSAGE].includes('billing-0'),
    'raw text travels only in the local field',
  );
  assert.ok(!JSON.stringify(ev.attrs).includes('sam'));
});

test('unknown surfaces become other', async () => {
  const s = setup();
  s.env.emit('window', 'pointerdown');
  s.env.frame(16);
  s.time.advance(1);
  await s.t.flush();
  const lat = records(s.envelopes).find(
    (r) => r.kind === 'metric' && r.name === METRIC.INTERACTION_LATENCY,
  )!;
  assert.equal(lat.attrs[ATTR.UI_SURFACE], 'other');
});

test('level off: no listeners, no timers, no headers, no ingest; switching on and off again', async () => {
  const s = setup('off');
  assert.equal(s.env.listenerCount(), 0);
  assert.equal(s.fetchHost.fetch, s.origFetch, 'at off the page keeps its own fetch');
  const p = s.t.bindings.ResourceClient.Get();
  assert.equal(s.requests[0].headers[TRACEPARENT_HEADER], undefined);
  s.settle[0]();
  await p;
  s.env.emit('window', 'pointerdown');
  s.time.advance(60_000);
  await s.t.flush();
  assert.equal(s.ingestCalls.length, 0);
  assert.equal(s.time.pendingTimers(), 0);

  s.t.setLevel('local');
  assert.ok(s.env.listenerCount() > 0);
  const q = s.t.bindings.ResourceClient.Get();
  assert.ok(s.requests[1].headers[TRACEPARENT_HEADER]);
  s.settle[1]();
  await q;
  await tick();
  s.t.setLevel('off');
  assert.equal(s.env.listenerCount(), 0);
  assert.equal(s.fetchHost.fetch, s.origFetch, 'going off gives the page its fetch back');
  await s.t.flush();
  assert.equal(s.ingestCalls.length, 0, 'what was queued before going off is discarded, not sent');
});

test('a binding begun before an off → on switch records nothing when it settles after it', async () => {
  const s = setup();
  const p = s.t.bindings.ResourceClient.Get();
  s.t.setLevel('off');
  s.t.setLevel('local');
  s.settle[0]();
  await p;
  await tick();
  await s.t.flush();
  const all = records(s.envelopes);
  assert.ok(
    !all.some((r) => r.kind === 'span' && r.name === SPAN.BINDING),
    'no span from the earlier period',
  );
  assert.ok(
    !all.some((r) => r.kind === 'metric' && r.name === METRIC.BINDING_DURATION),
    'no duration from the earlier period',
  );
  const q = s.t.bindings.ResourceClient.Get();
  s.settle[1]();
  await q;
  await tick();
  await s.t.flush();
  assert.ok(
    records(s.envelopes).some((r) => r.kind === 'span' && r.name === SPAN.BINDING),
    'a call of this period records',
  );
});

test('a boundary catch at off leaves no trace: the same error is reported once collection is back on', async () => {
  const s = setup();
  const report = s.t.boundary({ source: 'root_boundary' });
  const err = new Error('render failed');
  s.t.setLevel('off');
  report(err, { componentStack: '\n    at Widgets (x)' });
  s.t.setLevel('local');
  report(err, { componentStack: '\n    at Widgets (x)' });
  await s.t.flush();
  assert.equal(
    records(s.envelopes).filter((r) => r.kind === 'event').length,
    1,
    'not deduped against the off-period catch',
  );
  assert.deepEqual((s.t.stats() as { errors: { reported: number; deduped: number } }).errors, {
    reported: 1,
    deduped: 0,
    rateLimited: 0,
  });
});

test('plugin telemetry and runtime-hook spans flow through the same envelope', async () => {
  const s = setup();
  const acme = s.t.forPlugin('acme', {
    metrics: [{ name: 'decode.ms', instrument: 'histogram', unit: 'ms', bounds: [1, 10, 100] }],
    spans: [{ name: 'widgets.load' }],
  });
  acme.observe('decode.ms', 12);
  acme.recordSpan('widgets.load', {}, s.time.now() - 5, s.time.now(), false);
  s.t.runtimeRecorder('frontend.exec.open', { outcome: 'success', plugin_id: 'acme' }, 1, 2, false);
  await s.t.flush();
  const all = records(s.envelopes);
  const h = all.find((r) => r.kind === 'metric' && r.name === 'plugin.acme.decode.ms')!;
  assert.ok(h.kind === 'metric');
  assert.deepEqual(h.buckets, [0, 0, 1, 0]);
  assert.ok(all.some((r) => r.kind === 'span' && r.name === 'plugin.acme.widgets.load'));
  assert.ok(all.some((r) => r.kind === 'span' && r.name === 'frontend.exec.open'));
});

test('stats and dispose: final flush, fetch restored', async () => {
  const s = setup();
  assert.notEqual(s.fetchHost.fetch, s.origFetch, 'interceptor installed');
  s.t.recorder.event('ui.error', { x: 1 });
  await s.t.dispose();
  assert.equal(s.ingestCalls.length, 1);
  assert.equal(s.env.listenerCount(), 0);
  const st = s.t.stats() as { transport: { hits: number } };
  assert.equal(typeof st.transport.hits, 'number');
  assert.equal(s.fetchHost.fetch, s.origFetch, 'interceptor removed');
});

test('counts each attempt on the sealed runtime recorder', async () => {
  const s = setup();
  s.t.recorderAttempt('clear');
  s.t.recorderAttempt('replace');
  s.t.recorderAttempt('clear');
  assert.deepEqual((s.t.stats() as { recorderAttempts: unknown }).recorderAttempts, {
    replace: 1,
    clear: 2,
  });
  await s.t.dispose();
});

test('dispose drains every envelope, then ignores late writes and never restarts', async () => {
  const s = setup('local', { maxBatchBytes: 2048 });
  for (let i = 0; i < 40; i++) {
    s.t.recorder.event('ui.error', { i, pad: 'x'.repeat(100) });
  }

  const p = s.t.bindings.ResourceClient.Get(); // still pending when dispose begins
  const done = s.t.dispose();
  s.t.recorder.event('ui.error', { late: true }); // after dispose began, before its first await settles
  await done;
  assert.ok(s.ingestCalls.length > 1, 'more than one envelope');
  assert.equal(
    records(s.envelopes).filter((r) => r.kind === 'event').length,
    40,
    'everything queued went out, the late write did not',
  );
  const sent = s.ingestCalls.length;
  s.settle[0]();
  await p;
  await tick();
  s.t.setLevel('off');
  s.t.setLevel('local');
  assert.equal(s.env.listenerCount(), 0, 'no collector restarted');
  assert.equal(s.time.pendingTimers(), 0, 'no timer from the late binding');
  s.time.advance(60_000);
  await tick();
  assert.equal(s.ingestCalls.length, sent);
});

test('traceCallByID: the Call.ByID choke point uses the same allow-list, transport and exclusions', async () => {
  const s = setup();
  const settle: Array<() => void> = [];
  const realByID = async (_id: number, ..._a: unknown[]) => {
    s.fetchHost.fetch('http://wails.localhost/wails/runtime', { headers: {}, body: '{}' });
    return new Promise((r) =>
      settle.push(() => {
        r('ok');
      }),
    );
  };

  const byID = s.t.traceCallByID(realByID, {
    1: 'ResourceClient.Get',
    2: 'TelemetryClient.IngestFrontend',
  });
  const p = byID(1, 'widgets') as Promise<unknown>;
  assert.ok(
    parseTraceparent(s.requests.at(-1)!.headers[TRACEPARENT_HEADER]),
    'traceparent rides the runtime fetch',
  );
  settle.shift()!();
  await p;
  const q = byID(2, '{}') as Promise<unknown>;
  assert.equal(
    s.requests.at(-1)!.headers[TRACEPARENT_HEADER],
    undefined,
    'the telemetry binding itself is not traced',
  );
  settle.shift()!();
  await q;
  await s.t.flush();
  const h = records(s.envelopes).filter(
    (r) => r.kind === 'metric' && r.name === METRIC.BINDING_DURATION,
  );
  assert.equal(h.length, 1);
  assert.ok(h[0].kind === 'metric');
  assert.equal(h[0].attrs[ATTR.OP_DOMAIN], 'resource');
  assert.equal(h[0].attrs[ATTR.OP_NAME], undefined, 'op.name is not a metric attribute');
});
