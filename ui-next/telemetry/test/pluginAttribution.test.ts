import { test } from 'vitest';
import assert from 'node:assert/strict';
import {
  adaptRuntimeSpans,
  createPluginTelemetryFactory,
  createSealedRecorderSlot,
  pluginFacingRuntime,
  type PluginTelemetryManifest,
} from '../pluginAttribution';
import { ContextManager, IdGenerator } from '../traceContext';
import { ATTR, METRIC } from '../registry';
import type { MetricDef } from '../registry';
import { FakeTime, RecordingRecorder, seqRandom } from './fakes';

const MANIFEST: PluginTelemetryManifest = {
  spans: {
    'widgets.load': { attributes: { mode: { type: 'enum', values: ['watch', 'list'] }, pages: { type: 'int', min: 0, max: 100 }, cached: { type: 'bool' } } },
  },
  events: { 'drawer.opened': {} },
  counters: { 'cache.miss': {} },
  histograms: { 'decode.ms': { bounds: [10, 1, 5], unit: 'ms' } },
  rate: { perSecond: 1, burst: 5 },
};

function setup(enabled = true) {
  const time = new FakeTime();
  const rec = new RecordingRecorder();
  const contexts = new ContextManager(() => time.now());
  const defined: Array<[string, MetricDef]> = [];
  let on = enabled;
  let epoch = 0;
  const factory = createPluginTelemetryFactory({
    recorder: rec, clock: time, contexts, ids: new IdGenerator(seqRandom(11)), enabled: () => on, epoch: () => epoch, defineMetric: (n, d) => defined.push([n, d]),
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

const rejected = (rec: RecordingRecorder, reason: string) => rec.countOf(METRIC.PLUGIN_REJECTED, (a) => a[ATTR.TELEMETRY_REASON] === reason);

test('the host stamps the plugin id; a plugin cannot set or spoof it', () => {
  const { rec, factory } = setup();
  const t = factory.forPlugin('acme', MANIFEST);
  t.recordSpan('widgets.load', { mode: 'watch', [ATTR.PLUGIN_ID]: 'someone-else', 'omniview.outcome': 'success' }, 1, 2, false);
  const span = rec.spans[0];
  assert.equal(span.name, 'plugin.acme.widgets.load', 'namespaced: cannot collide with host or other plugins');
  assert.deepEqual(span.attrs, { 'plugin.mode': 'watch', [ATTR.PLUGIN_ID]: 'acme' });
  assert.ok(Object.isFrozen(t));
});

test('only declared names, declared attribute keys and declared values are accepted', () => {
  const { rec, factory } = setup();
  const t = factory.forPlugin('acme', { ...MANIFEST, rate: { perSecond: 100, burst: 100 } });
  t.recordSpan('widgets.delete', {}, 1, 2, false); // undeclared name
  t.event('frontend.startup'); // host name
  t.recordSpan('widgets.load', { mode: 'stream' }, 1, 2, false); // value not in enum
  t.recordSpan('widgets.load', { project: 'payments' }, 1, 2, false); // undeclared key (free text)
  t.recordSpan('widgets.load', { pages: 101 }, 1, 2, false); // out of range
  t.recordSpan('widgets.load', { pages: 1.5 }, 1, 2, false); // not an int
  t.recordSpan('widgets.load', { cached: 'yes' }, 1, 2, false); // not a bool
  t.recordSpan('widgets.load', { mode: 'list', pages: 3, cached: true }, 1, 2, true);
  t.event('drawer.opened');
  t.count('cache.miss', 2);
  t.observe('decode.ms', 7);
  assert.equal(rejected(rec, 'undeclared'), 2);
  assert.equal(rejected(rec, 'bad_attribute'), 5);
  assert.equal(rec.spans.length, 1);
  assert.equal(rec.spans[0].status, 'error');
  assert.deepEqual(rec.events.map((e) => e.name), ['plugin.acme.drawer.opened']);
  assert.deepEqual(rec.counts.filter((c) => c.name.startsWith('plugin.')).map((c) => [c.name, c.value]), [['plugin.acme.cache.miss', 2]]);
  assert.deepEqual(rec.hist.map((h) => [h.name, h.value, h.attrs[ATTR.PLUGIN_ID]]), [['plugin.acme.decode.ms', 7, 'acme']]);
});

test('declared histograms are registered with sorted bounds under the plugin project', () => {
  const { factory, defined } = setup();
  factory.forPlugin('acme', MANIFEST);
  assert.deepEqual(defined, [
    ['plugin.acme.decode.ms', { instrument: 'histogram', unit: 'ms', bounds: [1, 5, 10] }],
    ['plugin.acme.cache.miss', { instrument: 'counter', unit: '1' }],
  ]);
});

test('per-plugin token bucket, and a host cap over what the manifest asks', () => {
  const { time, rec, factory } = setup();
  const t = factory.forPlugin('acme', MANIFEST);
  for (let i = 0; i < 8; i++) {
    t.event('drawer.opened');
  }

  assert.equal(rec.events.length, 5, 'burst');
  assert.equal(rejected(rec, 'rate_limited'), 3);
  time.advance(1000);
  t.event('drawer.opened');
  t.event('drawer.opened');
  assert.equal(rec.events.length, 6, 'one token per second');
  const greedy = factory.forPlugin('greedy', { events: { e: {} }, rate: { perSecond: 1e6, burst: 1e6 } });
  for (let i = 0; i < 1000; i++) {
    greedy.event('e');
  }

  assert.equal(rec.events.filter((e) => e.name === 'plugin.greedy.e').length, 200, 'host max burst');
  const other = factory.forPlugin('quiet', { events: { e: {} } });
  other.event('e');
  assert.equal(rec.events.at(-1)!.name, 'plugin.quiet.e', 'one plugin exhausting its bucket does not starve another');
});

test('telemetry is issued once per plugin, only for valid ids', () => {
  const { factory } = setup();
  factory.forPlugin('acme', MANIFEST);
  assert.throws(() => factory.forPlugin('acme', MANIFEST), /already issued/);
  assert.throws(() => factory.forPlugin('Bad Id/..', MANIFEST), /invalid plugin id/);
  // `a` + `b.work` and `a.b` + `work` would both be `plugin.a.b.work`: a dotted id is refused.
  assert.throws(() => factory.forPlugin('acme.b', MANIFEST), /invalid plugin id/);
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
  const h = t.startSpan('widgets.load', { mode: 'watch' });
  time.advance(500); // ambient long gone
  h.end(false, { pages: 4 });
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
  assert.equal(rec.spans.length, 0, 'begun before an off → on switch: not recorded in the new period');

  const same = t.startSpan('widgets.load');
  time.advance(500);
  same.end();
  assert.equal(rec.spans.length, 1, 'begun and ended in one enabled period: recorded');
  assert.equal(rec.spans[0].parentSpanId, ctx.spanId, 'with the parent active when it began');
  assert.equal(rec.countOf(METRIC.PLUGIN_REJECTED), 0, 'fenced spans are not rejections');
});

test('the runtime recorder slot is sealed: plugins can neither clear nor replace it', () => {
  const violations: string[] = [];
  const slot = createSealedRecorderSlot((a) => violations.push(a));
  const seen: string[] = [];
  slot.set((name) => seen.push(name));
  slot.seal();
  slot.set(null);
  slot.set(() => seen.push('stolen'));
  slot.record('frontend.resource.call', {}, 0, 1, false);
  assert.deepEqual(seen, ['frontend.resource.call']);
  assert.deepEqual(violations, ['clear', 'replace']);

  const runtime = { setFrontendSpanRecorder: (_: unknown) => {
    slot.set(null);
  }, recordFrontendSpan: () => 'kept', version: 3 };
  const forPlugins = pluginFacingRuntime(runtime, (a) => violations.push('shim:' + a));
  forPlugins.setFrontendSpanRecorder(null);
  assert.equal(forPlugins.recordFrontendSpan(), 'kept');
  assert.equal(forPlugins.version, 3);
  assert.ok(Object.isFrozen(forPlugins));
  assert.deepEqual(violations.slice(2), ['shim:clear']);
});

test('runtime hook spans are mapped onto the contract; the host plugin id wins over the claimed one', () => {
  const time = new FakeTime();
  const rec = new RecordingRecorder();
  const contexts = new ContextManager(() => time.now());
  let current: string | undefined = 'acme';
  const adapt = adaptRuntimeSpans({ recorder: rec, contexts, ids: new IdGenerator(seqRandom(2)), enabled: () => true, currentPlugin: () => current });
  adapt('frontend.resource.call', { operation: 'get', plugin_id: 'acme', resource_type: 'apps::v1::Deployment', outcome: 'failure', error_class: 'NOT_FOUND' }, 1, 5, true);
  adapt('frontend.resource.call', { operation: 'get', plugin_id: 'argocd', resource_type: 'argoproj.io::v1alpha1::Application', outcome: 'success', error_class: 'none' }, 1, 5, false);
  current = undefined;
  adapt('frontend.logs.session', { outcome: 'canceled', plugin_id: 'x' }, 1, 2, false);
  assert.deepEqual(rec.spans[0].attrs, {
    'omniview.frontend.operation': 'get', [ATTR.OUTCOME]: 'error', [ATTR.ERROR_TYPE]: 'not_found', [ATTR.ATTRIBUTED_PLUGIN]: 'acme',
  });
  assert.ok(!Object.keys(rec.spans[1].attrs).some((key) => key.includes('resource')), 'the resource type is never recorded, not even as a class');
  assert.equal(rec.spans[1].attrs[ATTR.ATTRIBUTED_PLUGIN], 'acme');
  assert.equal(rec.spans[1].attrs[ATTR.ERROR_TYPE], undefined);
  assert.equal(rejected(rec, 'plugin_id_mismatch'), 1);
  assert.equal(rec.spans[2].attrs[ATTR.ATTRIBUTED_PLUGIN], undefined, 'no host attribution, no claimed id either');
  assert.ok(!JSON.stringify(rec.spans).includes('Deployment') && !JSON.stringify(rec.spans).includes('argoproj'), 'raw kinds never recorded');
});

