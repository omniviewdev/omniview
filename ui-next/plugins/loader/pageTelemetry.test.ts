import { afterEach, describe, expect, it } from 'vitest';
import {
  createPluginTelemetryFactory,
  type PluginTelemetryManifest,
} from '../../telemetry/pluginAttribution';
import { ATTR, METRIC } from '../../telemetry/registry';
import { FakeTime, RecordingRecorder, seqRandom } from '../../telemetry/test/fakes';
import { ContextManager, IdGenerator } from '../../telemetry/traceContext';
import { pageTelemetry, providePageTelemetry, telemetryBlockOf } from './pageTelemetry';

// What `ownerRuntime` (importBundle.ts) gives a page as `telemetry`: the window's forPlugin, for the plugin the loader loaded, scoped to that load.

const UI: PluginTelemetryManifest = {
  spans: [
    {
      name: 'logs.search',
      attributes: [
        { key: 'plugin.result_bucket', type: 'enum', values: ['0', '1', '2-10', '11+'] },
      ],
    },
  ],
  metrics: [{ name: 'logs.render', instrument: 'histogram', unit: 'ms' }],
  events: [{ name: 'watch.reset' }],
};

function recorderIssuer() {
  const time = new FakeTime();
  const rec = new RecordingRecorder();
  const factory = createPluginTelemetryFactory({
    recorder: rec,
    clock: time,
    contexts: new ContextManager(() => time.now()),
    ids: new IdGenerator(seqRandom(3)),
    enabled: () => true,
    defineMetric: () => undefined,
  });
  return { rec, issue: factory.forPlugin };
}

let stop: (() => void) | undefined;
afterEach(() => {
  stop?.();
  stop = undefined;
});

describe('pageTelemetry', () => {
  it("issues the plugin's telemetry from its manifest block, under the id the loader gives", () => {
    const { rec, issue } = recorderIssuer();
    const asked: Array<[string, PluginTelemetryManifest | undefined]> = [];
    stop = providePageTelemetry((id, manifest) => {
      asked.push([id, manifest]);
      return issue(id, manifest);
    });
    const t = pageTelemetry('logs-viewer', UI, new AbortController().signal);
    t.startSpan('logs.search', { 'plugin.result_bucket': '2-10' }).end();
    t.event('watch.reset');
    t.event('watch.lost');
    expect(asked).toEqual([['logs-viewer', UI]]);
    expect(t.pluginId).toBe('logs-viewer');
    expect(rec.spans.map((s) => [s.name, s.attrs])).toEqual([
      [
        'plugin.logs-viewer.logs.search',
        { 'plugin.result_bucket': '2-10', [ATTR.PLUGIN_ID]: 'logs-viewer' },
      ],
    ]);
    expect(rec.events.map((e) => e.name)).toEqual(['plugin.logs-viewer.watch.reset']);
    expect(
      rec.countOf(METRIC.PLUGIN_REJECTED, (a) => a[ATTR.TELEMETRY_REASON] === 'undeclared'),
    ).toBe(1);
    expect(Object.isFrozen(t)).toBe(true);
  });

  it("records nothing once the page's load is withdrawn, a span begun before it included", () => {
    const { rec, issue } = recorderIssuer();
    stop = providePageTelemetry(issue);
    const load = new AbortController();
    const t = pageTelemetry('logs-viewer', UI, load.signal);
    const span = t.startSpan('logs.search');
    load.abort();
    span.end();
    t.event('watch.reset');
    t.observe('logs.render', 4);
    expect(rec.spans.length + rec.events.length + rec.hist.length + rec.counts.length).toBe(0);
  });

  it('gives a handle that records nothing when the window has no telemetry, or the issuer refuses the plugin', () => {
    const t = pageTelemetry('logs-viewer', UI, new AbortController().signal);
    t.event('watch.reset');
    expect(t.pluginId).toBe('logs-viewer');
    stop = providePageTelemetry(() => {
      throw new Error('invalid plugin id');
    });
    expect(() => {
      pageTelemetry('Logs Viewer', UI, new AbortController().signal).event('watch.reset');
    }).not.toThrow();
  });

  it('takes back only its own issuer', () => {
    const first = recorderIssuer();
    const second = recorderIssuer();
    const stopFirst = providePageTelemetry(first.issue);
    stop = providePageTelemetry(second.issue);
    stopFirst();
    pageTelemetry('logs-viewer', UI, new AbortController().signal).event('watch.reset');
    expect(second.rec.events).toHaveLength(1);
    expect(first.rec.events).toHaveLength(0);
  });
});

describe('telemetryBlockOf', () => {
  it('reads the telemetry.ui block of the manifest the host gives, and nothing else', () => {
    expect(
      telemetryBlockOf({
        id: 'logs-viewer',
        telemetry: { registry: 'telemetry/registry.yaml', ui: UI },
      }),
    ).toBe(UI);
    expect(
      telemetryBlockOf({ id: 'logs-viewer', telemetry: { registry: 'telemetry/registry.yaml' } }),
    ).toBeUndefined();
    expect(telemetryBlockOf({ id: 'logs-viewer', telemetry: null })).toBeUndefined();
    expect(telemetryBlockOf({ telemetry: { ui: 'spans' } })).toBeUndefined();
    expect(telemetryBlockOf(undefined)).toBeUndefined();
  });
});
