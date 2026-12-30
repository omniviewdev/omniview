import assert from 'node:assert/strict';
import test from 'node:test';
import { verify } from './verify.mjs';

const now = Date.parse('2026-12-21T12:05:00Z');
const args = ['1.8.0-feature.123+abc', '2026-12-21T12:00:00Z'];
const env = { GRAFANA_URL: 'https://grafana.example.org/team', GRAFANA_TOKEN: 'test-only' };
const labels = {
  os_type: 'darwin',
  omniview_machine_perf_tier: 'mid',
  omniview_webview_engine: 'wkwebview',
};
const sample = (metric = labels, value = '1') => ({ metric, value: [now / 1000, value] });
const response = (result, extra) =>
  Response.json({ status: 'success', data: { resultType: 'vector', result }, ...extra });

test('only reads the exact release and time window; queries each histogram in its wire format', async () => {
  const queries = [];
  const proof = await verify(
    args,
    env,
    async (url, options) => {
      assert.equal(
        url.origin + url.pathname,
        'https://grafana.example.org/team/api/datasources/proxy/uid/grafanacloud-prom/api/v1/query',
      );
      assert.equal(options.method, 'GET');
      assert.equal(options.redirect, 'error');
      assert.equal(options.headers.Authorization, 'Bearer test-only');
      assert.equal(url.searchParams.get('time'), String(now / 1000));
      const q = url.searchParams.get('query');
      assert.ok(q.includes('service_version="1.8.0-feature.123+abc"'));
      assert.ok(q.includes('omniview_channel="feature-ui-next"'));
      assert.ok(q.includes('[300s]'));
      queries.push(q);
      return response([sample()]);
    },
    now,
  );
  assert.deepEqual(proof.cohorts, [labels]);
  const expressions = queries.join('\n');
  assert.match(
    expressions,
    /histogram_count\(last_over_time\(omniview_startup_phase_duration_milliseconds\{.*omniview_startup_phase="ui_interactive"/,
  );
  assert.match(expressions, /omniview_process_cpu_utilization_percent\{/);
  assert.match(expressions, /omniview_ui_frame_duration_milliseconds_bucket\{.*le="\+Inf"/);
  assert.match(expressions, /omniview_session_count_total\{.*host_arch!=""/);
});

test('cannot assemble a pass from unrelated machine cohorts', async () => {
  const query = async (url) =>
    response([
      sample(
        url.searchParams.get('query').includes('session_count')
          ? { ...labels, omniview_machine_perf_tier: 'high' }
          : labels,
      ),
    ]);
  await assert.rejects(verify(args, env, query, now), /same cohort/);
});

test('empty, zero, nonfinite and missing-dimension observations are not evidence', async () => {
  for (const result of [[], [sample(labels, '0')], [sample(labels, 'NaN')], [sample({})]]) {
    await assert.rejects(
      verify(args, env, async () => response(result), now),
      /session/,
    );
  }
});

test('fails closed on partial responses and never prints remote errors or credentials', async () => {
  for (const send of [
    () => response([sample()], { warnings: ['test-only'] }),
    () => new Response('test-only', { status: 401 }),
    () => {
      throw Error('test-only');
    },
  ]) {
    await assert.rejects(verify(args, env, send, now), (e) => !e.message.includes('test-only'));
  }
});

test('dry run is offline; invalid targets, versions and stale time windows cannot send credentials', async () => {
  let sent = false;
  const send = () => {
    sent = true;
  };
  assert.ok((await verify([...args, '--dry-run'], {}, send, now)).queries.session);
  for (const [argv, config] of [
    [args, { ...env, GRAFANA_URL: 'http://example.org' }],
    [args, { ...env, GRAFANA_PROM_UID: '../other' }],
    [['x"}', args[1]], env],
    [[args[0], '2020-01-01T00:00:00Z'], env],
    [args, {}],
  ]) {
    await assert.rejects(verify(argv, config, send, now));
  }
  assert.equal(sent, false);
});
