import { test } from 'vitest';
import assert from 'node:assert/strict';
import {
  adaptRuntimeSpans,
  createPluginTelemetryFactory,
  declarationsOf,
  DEFAULT_BOUNDS,
  defaultBounds,
  noPluginTelemetry,
  type PluginRate,
  type PluginTelemetryManifest,
} from '../pluginAttribution';
import { ContextManager, IdGenerator, parseTraceparent } from '../traceContext';
import { BINDING_ALLOW_LIST } from '../bindingOps';
import { createRequestScopeTransport, type FetchHost } from '../traceTransport';
import { ATTR, METRIC } from '../registry';
import type { MetricDef } from '../registry';
import { FakeTime, RecordingRecorder, seqRandom } from './fakes';

// The manifest's `telemetry.ui` block as the SDK writes it (plugin-sdk config.UITelemetrySpec): lists, and attribute keys in full.
const MANIFEST: PluginTelemetryManifest = {
  spans: [
    {
      name: 'widgets.load',
      attributes: [
        { key: 'plugin.mode', type: 'enum', values: ['watch', 'list'] },
        { key: 'plugin.pages', type: 'int', min: 0, max: 100 },
        { key: 'plugin.cached', type: 'bool' },
      ],
    },
  ],
  events: [{ name: 'drawer.opened' }],
  metrics: [
    { name: 'cache.miss', instrument: 'counter' },
    { name: 'decode.ms', instrument: 'histogram', unit: 'ms', bounds: [1, 5, 10] },
    { name: 'render', instrument: 'histogram', unit: 'ms' },
    { name: 'rows', instrument: 'histogram', unit: '{row}' },
  ],
};
const SLOW: PluginRate = { perSecond: 1, burst: 5 };
const FAST: PluginRate = { perSecond: 100, burst: 100 };

function setup(enabled = true) {
  const time = new FakeTime();
  const rec = new RecordingRecorder();
  const contexts = new ContextManager(() => time.now());
  const defined: Array<[string, MetricDef]> = [];
  let on = enabled;
  let epoch = 0;
  const factory = createPluginTelemetryFactory({
    recorder: rec,
    clock: time,
    contexts,
    ids: new IdGenerator(seqRandom(11)),
    enabled: () => on,
    epoch: () => epoch,
    defineMetric: (n, d) => defined.push([n, d]),
  });
  // Like index.ts: switching off bumps the epoch.
  const setOn = (v: boolean) => {
    if (on && !v) {
      epoch++;
    }

    on = v;
  };

  return { time, rec, contexts, factory, defined, setOn };
}

const rejected = (rec: RecordingRecorder, reason: string) =>
  rec.countOf(METRIC.PLUGIN_REJECTED, (a) => a[ATTR.TELEMETRY_REASON] === reason);

test('the host stamps the plugin id; a plugin cannot set or spoof it', () => {
  const { rec, factory } = setup();
  const t = factory.forPlugin('acme', MANIFEST);
  t.recordSpan(
    'widgets.load',
    { 'plugin.mode': 'watch', [ATTR.PLUGIN_ID]: 'someone-else', 'omniview.outcome': 'success' },
    1,
    2,
    false,
  );
  const span = rec.spans[0];
  assert.equal(
    span.name,
    'plugin.acme.widgets.load',
    'namespaced: cannot collide with host or other plugins',
  );
  assert.deepEqual(span.attrs, { 'plugin.mode': 'watch', [ATTR.PLUGIN_ID]: 'acme' });
  assert.ok(Object.isFrozen(t));
});

test('only declared names, declared attribute keys and declared values are accepted', () => {
  const { rec, factory } = setup();
  const t = factory.forPlugin('acme', MANIFEST, FAST);
  t.recordSpan('widgets.delete', {}, 1, 2, false); // undeclared name
  t.event('frontend.startup'); // host name
  t.count('decode.ms'); // a histogram, not a counter
  t.recordSpan('widgets.load', { 'plugin.mode': 'stream' }, 1, 2, false); // value not in enum
  t.recordSpan('widgets.load', { 'plugin.project': 'payments' }, 1, 2, false); // undeclared key (free text)
  t.recordSpan('widgets.load', { mode: 'watch' }, 1, 2, false); // the key is the declared key, plugin. and all
  t.recordSpan('widgets.load', { 'plugin.pages': 101 }, 1, 2, false); // out of range
  t.recordSpan('widgets.load', { 'plugin.pages': 1.5 }, 1, 2, false); // not an int
  t.recordSpan('widgets.load', { 'plugin.cached': 'yes' }, 1, 2, false); // not a bool
  t.recordSpan(
    'widgets.load',
    { 'plugin.mode': 'list', 'plugin.pages': 3, 'plugin.cached': true },
    1,
    2,
    true,
  );
  t.event('drawer.opened');
  t.count('cache.miss', 2);
  t.observe('decode.ms', 7);
  assert.equal(rejected(rec, 'undeclared'), 3);
  assert.equal(rejected(rec, 'bad_attribute'), 6);
  assert.equal(rec.spans.length, 1);
  assert.equal(rec.spans[0].status, 'error');
  assert.deepEqual(rec.spans[0].attrs, {
    'plugin.mode': 'list',
    'plugin.pages': 3,
    'plugin.cached': true,
    [ATTR.PLUGIN_ID]: 'acme',
  });
  assert.deepEqual(
    rec.events.map((e) => e.name),
    ['plugin.acme.drawer.opened'],
  );
  assert.deepEqual(
    rec.counts.filter((c) => c.name.startsWith('plugin.')).map((c) => [c.name, c.value]),
    [['plugin.acme.cache.miss', 2]],
  );
  assert.deepEqual(
    rec.hist.map((h) => [h.name, h.value, h.attrs[ATTR.PLUGIN_ID]]),
    [['plugin.acme.decode.ms', 7, 'acme']],
  );
});

test("declared metrics are registered under the plugin, a histogram without bounds with its unit's defaults", () => {
  const { factory, defined } = setup();
  factory.forPlugin('acme', MANIFEST);
  assert.deepEqual(defined, [
    ['plugin.acme.decode.ms', { instrument: 'histogram', unit: 'ms', bounds: [1, 5, 10] }],
    ['plugin.acme.render', { instrument: 'histogram', unit: 'ms', bounds: DEFAULT_BOUNDS.ms }],
    ['plugin.acme.rows', { instrument: 'histogram', unit: '{row}', bounds: DEFAULT_BOUNDS['1'] }],
    ['plugin.acme.cache.miss', { instrument: 'counter', unit: '1' }],
  ]);
  for (const bounds of Object.values(DEFAULT_BOUNDS)) {
    assert.ok(
      bounds.length <= 20 && bounds.every((b, i) => i === 0 || b > bounds[i - 1]),
      'defaults are what the SDK would accept',
    );
  }

  assert.deepEqual(defaultBounds('s'), DEFAULT_BOUNDS.s);
  assert.deepEqual(defaultBounds('{event}'), DEFAULT_BOUNDS['1']);
});

test('the page checks the block again and leaves out each declaration it cannot use', () => {
  const d = declarationsOf({
    spans: [
      { name: 'ok' },
      { name: 'ok', attributes: [{ key: 'plugin.late', type: 'bool' }] }, // a repeated name: the first wins
      { name: 'plugin.mine' }, // under the host's prefix
      { name: 'omniview.mine' },
      { name: 'Bad Name' },
      { name: 'short.key', attributes: [{ key: 'mode', type: 'bool' }] }, // a key must start plugin.
      { name: 'bad.enum', attributes: [{ key: 'plugin.mode', type: 'enum', values: [] }] },
      { name: 'free.text', attributes: [{ key: 'plugin.text', type: 'string' }] },
      { name: 'bad.int', attributes: [{ key: 'plugin.n', type: 'int', min: 5, max: 1 }] },
      {
        name: 'repeated.key',
        attributes: [
          { key: 'plugin.a', type: 'bool' },
          { key: 'plugin.a', type: 'bool' },
        ],
      },
    ],
    metrics: [
      { name: 'unordered', instrument: 'histogram', bounds: [10, 1] },
      { name: 'counted.bounds', instrument: 'counter', bounds: [1] },
      { name: 'gauge', instrument: 'gauge' },
      { name: 'odd.unit', instrument: 'counter', unit: 'seconds' },
      { name: 'both', instrument: 'counter' },
      { name: 'both', instrument: 'histogram' }, // counters and histograms share one name space
    ],
    events: null,
  });
  assert.deepEqual([...d.spans.keys()], ['ok']);
  assert.equal(d.spans.get('ok')!.attributes.size, 0);
  assert.deepEqual([...d.counters.keys()], ['both']);
  assert.deepEqual([...d.histograms.keys()], []);
  assert.equal(d.events.size, 0);
  assert.equal(declarationsOf(undefined).spans.size, 0);
  assert.equal(declarationsOf(null).histograms.size, 0);
});

test('a plugin that declares nothing records nothing, and every record is undeclared', () => {
  const { rec, factory, defined } = setup();
  const t = factory.forPlugin('quiet', undefined);
  t.event('drawer.opened');
  t.observe('decode.ms', 1);
  assert.equal(rec.events.length + rec.hist.length, 0);
  assert.equal(rejected(rec, 'undeclared'), 2);
  assert.deepEqual(defined, []);
});

test('per-plugin token bucket, and a host cap over what the loader asks', () => {
  const { time, rec, factory } = setup();
  const t = factory.forPlugin('acme', MANIFEST, SLOW);
  for (let i = 0; i < 8; i++) {
    t.event('drawer.opened');
  }

  assert.equal(rec.events.length, 5, 'burst');
  assert.equal(rejected(rec, 'rate_limited'), 3);
  time.advance(1000);
  t.event('drawer.opened');
  t.event('drawer.opened');
  assert.equal(rec.events.length, 6, 'one token per second');
  const greedy = factory.forPlugin(
    'greedy',
    { events: [{ name: 'e' }] },
    { perSecond: 1e6, burst: 1e6 },
  );
  for (let i = 0; i < 1000; i++) {
    greedy.event('e');
  }

  assert.equal(
    rec.events.filter((e) => e.name === 'plugin.greedy.e').length,
    200,
    'host max burst',
  );
  const other = factory.forPlugin('quiet', { events: [{ name: 'e' }] });
  other.event('e');
  assert.equal(
    rec.events.at(-1)!.name,
    'plugin.quiet.e',
    'one plugin exhausting its bucket does not starve another',
  );
});

test('telemetry is issued only for valid ids; a page loaded again supersedes the old handle', () => {
  const { rec, factory } = setup();
  const first = factory.forPlugin('acme', MANIFEST);
  assert.throws(() => factory.forPlugin('Bad Id/..', MANIFEST), /invalid plugin id/);
  // `a` + `b.work` and `a.b` + `work` would both be `plugin.a.b.work`: a dotted id is refused.
  assert.throws(() => factory.forPlugin('acme.b', MANIFEST), /invalid plugin id/);
  const second = factory.forPlugin('acme', { events: [{ name: 'reloaded' }] });
  first.event('drawer.opened');
  second.event('drawer.opened');
  second.event('reloaded');
  assert.deepEqual(
    rec.events.map((e) => e.name),
    ['plugin.acme.reloaded'],
    'the old handle records nothing; the new one has the new block',
  );
  assert.equal(rejected(rec, 'undeclared'), 1, 'the old handle counts nothing either');
});

test('a span started with nothing active stays a root, even when it ends inside an interaction', () => {
  const { time, rec, contexts, factory } = setup();
  const t = factory.forPlugin('acme', MANIFEST);
  const h = t.startSpan('widgets.load');
  time.advance(10);
  const later = { traceId: '3'.repeat(32), spanId: '4'.repeat(16), sampled: true };
  contexts.setAmbient(later, 100);
  h.end();
  assert.equal(rec.spans.length, 1);
  assert.notEqual(rec.spans[0].traceId, later.traceId);
  assert.equal(rec.spans[0].parentSpanId, undefined);
});

test('startSpan parents on the context active when it began', () => {
  const { time, rec, contexts, factory } = setup();
  const t = factory.forPlugin('acme', MANIFEST);
  const ctx = { traceId: '1'.repeat(32), spanId: '2'.repeat(16), sampled: true };
  contexts.setAmbient(ctx, 100);
  const h = t.startSpan('widgets.load', { 'plugin.mode': 'watch' });
  time.advance(500); // ambient long gone
  h.end(false, { 'plugin.pages': 4 });
  h.end(); // idempotent
  assert.equal(rec.spans.length, 1);
  assert.equal(rec.spans[0].traceId, ctx.traceId);
  assert.equal(rec.spans[0].parentSpanId, ctx.spanId);
  assert.equal(rec.spans[0].endMs - rec.spans[0].startMs, 500);
  assert.equal(rec.spans[0].attrs['plugin.pages'], 4);
});

test('level off: nothing recorded and nothing counted as rejected', () => {
  const { rec, factory } = setup(false);
  const t = factory.forPlugin('acme', MANIFEST);
  t.event('drawer.opened');
  t.event('undeclared');
  assert.equal(rec.events.length + rec.counts.length, 0);
});

test('a span is fenced to the enabled period it began in', () => {
  const { time, rec, contexts, factory, setOn } = setup(false);
  const t = factory.forPlugin('acme', MANIFEST);
  const ctx = { traceId: '5'.repeat(32), spanId: '6'.repeat(16), sampled: true };
  contexts.setAmbient(ctx, 100);
  const begunOff = t.startSpan('widgets.load');
  setOn(true);
  time.advance(10);
  begunOff.end();
  assert.equal(rec.spans.length, 0, 'begun while off: inert, whenever it ends');

  const acrossSwitch = t.startSpan('widgets.load');
  setOn(false);
  setOn(true);
  acrossSwitch.end();
  assert.equal(
    rec.spans.length,
    0,
    'begun before an off → on switch: not recorded in the new period',
  );

  const same = t.startSpan('widgets.load');
  time.advance(500);
  same.end();
  assert.equal(rec.spans.length, 1, 'begun and ended in one enabled period: recorded');
  assert.equal(rec.spans[0].parentSpanId, ctx.spanId, 'with the parent active when it began');
  assert.equal(rec.countOf(METRIC.PLUGIN_REJECTED), 0, 'fenced spans are not rejections');
});

test('the no-op handle records nothing', () => {
  const t = noPluginTelemetry('acme');
  t.startSpan('widgets.load').end();
  t.event('drawer.opened');
  assert.equal(t.pluginId, 'acme');
  assert.ok(Object.isFrozen(t));
});

test('source dispatches retain the initiating interaction across awaits, without holding the context stack', async () => {
  const clock = new FakeTime();
  const contexts = new ContextManager(() => clock.now());
  const ids = new IdGenerator(seqRandom(4));
  const recorder = new RecordingRecorder();
  const transport = createRequestScopeTransport();
  const headers: Array<Record<string, string>> = [];
  const host: FetchHost = {
    fetch: async (_url, init) => {
      headers.push(init?.headers as Record<string, string>);
    },
  };
  const uninstall = transport.installFetchInterceptor(host);
  let epoch = 0;
  const tracer = {
    contexts,
    ids,
    clock,
    transport,
    enabled: () => true,
    epoch: () => epoch,
    allow: BINDING_ALLOW_LIST,
  };
  const adapt = adaptRuntimeSpans({
    ...tracer,
    tracer,
    recorder,
    sourceTelemetryKind: (id, type) =>
      id === 'acme' && type === 'native:widgets' ? 'widget' : undefined,
  });
  const input = { traceId: ids.traceId(), spanId: ids.spanId(), sampled: false };
  contexts.setAmbient(input, 1);
  const source = adapt.beginSourceView?.('acme', 'native:widgets');
  assert.ok(source);
  assert.equal(source.resourceKind, 'widget');
  const invoke = () => host.fetch('/wails/runtime');
  await source.call('Open', invoke);
  clock.advance(10);
  assert.equal(contexts.active(), undefined);
  contexts.setAmbient({ ...input, traceId: ids.traceId() }, 100);
  await source.call('Sync', invoke);
  source.finish(
    'frontend.source_view.sync',
    { [ATTR.OUTCOME]: 'error', [ATTR.ERROR_TYPE]: 'unknown' },
    clock.now() - 10,
    clock.now(),
    true,
  );
  const [open, sync, failure] = recorder.spans;
  assert.equal(failure.status, 'error');
  assert.equal(failure.traceId, input.traceId);
  assert.equal(failure.parentSpanId, input.spanId);
  assert.equal(failure.attrs[ATTR.OUTCOME], 'error');
  assert.equal(source.traceId, failure.traceId);
  for (const [i, span] of [open, sync].entries()) {
    assert.equal(span.parentSpanId, failure.spanId);
    assert.equal(parseTraceparent(headers[i].traceparent)?.spanId, span.spanId);
    assert.equal(parseTraceparent(headers[i].traceparent)?.traceId, failure.traceId);
  }

  const stale = adapt.beginSourceView?.('unknown', 'native:widgets');
  assert.equal(stale?.resourceKind, undefined);
  epoch++;
  stale?.finish('frontend.source_view.sync', {}, 1, 2, true);
  assert.equal(recorder.spans.length, 3, 'a consent change invalidates the pending trace');
  uninstall();
});

test('runtime hook spans are mapped onto the contract; the host plugin id wins over the claimed one', () => {
  const time = new FakeTime();
  const rec = new RecordingRecorder();
  const contexts = new ContextManager(() => time.now());
  let current: string | undefined = 'acme';
  const adapt = adaptRuntimeSpans({
    recorder: rec,
    contexts,
    ids: new IdGenerator(seqRandom(2)),
    enabled: () => true,
    currentPlugin: () => current,
  });
  adapt(
    'frontend.resource.call',
    {
      operation: 'get',
      plugin_id: 'acme',
      resource_type: 'apps::v1::Deployment',
      outcome: 'failure',
      error_class: 'NOT_FOUND',
    },
    1,
    5,
    true,
  );
  adapt(
    'frontend.resource.call',
    {
      operation: 'get',
      plugin_id: 'argocd',
      resource_type: 'argoproj.io::v1alpha1::Application',
      outcome: 'success',
      error_class: 'none',
    },
    1,
    5,
    false,
  );
  current = undefined;
  adapt('frontend.logs.session', { outcome: 'canceled', plugin_id: 'x' }, 1, 2, false);
  assert.deepEqual(rec.spans[0].attrs, {
    'omniview.frontend.operation': 'get',
    [ATTR.OUTCOME]: 'error',
    [ATTR.ERROR_TYPE]: 'not_found',
    [ATTR.ATTRIBUTED_PLUGIN]: 'acme',
  });
  assert.ok(
    !Object.keys(rec.spans[1].attrs).some((key) => key.includes('resource')),
    'the resource type is never recorded, not even as a class',
  );
  assert.equal(rec.spans[1].attrs[ATTR.ATTRIBUTED_PLUGIN], 'acme');
  assert.equal(rec.spans[1].attrs[ATTR.ERROR_TYPE], undefined);
  assert.equal(rejected(rec, 'plugin_id_mismatch'), 1);
  assert.equal(
    rec.spans[2].attrs[ATTR.ATTRIBUTED_PLUGIN],
    undefined,
    'no host attribution, no claimed id either',
  );
  assert.ok(
    !JSON.stringify(rec.spans).includes('Deployment') &&
      !JSON.stringify(rec.spans).includes('argoproj'),
    'raw kinds never recorded',
  );
});
