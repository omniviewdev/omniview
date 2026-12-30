#!/usr/bin/env node
import { pathToFileURL } from 'node:url';

const help = `Usage: node scripts/ui-next-telemetry/verify.mjs VERSION SINCE [--dry-run]

Record SINCE (UTC, e.g. date -u +%FT%TZ) before launching an opted-in installed
feature-ui-next build. Use the exact service.version. Interact with a list and
open a detail view; keep the app active for at least two minutes and allow an
export cycle. Prefer a build and window not shared with other testers.

Set GRAFANA_URL (HTTPS Grafana base URL) and GRAFANA_TOKEN (read-only service
account with datasource query access). GRAFANA_PROM_UID defaults to
grafanacloud-prom. --dry-run prints PromQL without credentials or network access.

A pass means fresh positive samples in one release/OS/tier/engine cohort, not
proof of a particular install: metrics intentionally carry no install IDs.
Inspect the local sent ledger separately. No telemetry is sent by this tool.`;

const dimensions = ['os_type', 'omniview_machine_perf_tier', 'omniview_webview_engine'];

function expressions(version, seconds) {
  const match = `omniview_channel="feature-ui-next",service_version="${version}",os_type!="",omniview_machine_perf_tier=~"low|mid|high",omniview_webview_engine!=""`;
  const latest = (metric, extra = '') =>
    `last_over_time(omniview_${metric}{${match}${extra}}[${seconds}s])`;
  const native = (metric, extra) => `histogram_count(${latest(metric, extra)})`;
  const classic = (metric) => latest(`${metric}_milliseconds_bucket`, ',le="+Inf"');
  // A fresh install can produce a single sample. rate()/increase() would
  // silently hide it. Count observations, not a rate or an extrapolated total.
  const queries = {
    session: latest(
      'session_count_total',
      ',host_arch!="",omniview_machine_cpu_class!="",omniview_machine_mem_class!=""',
    ),
    startup: native(
      'startup_phase_duration_milliseconds',
      ',omniview_startup_phase="ui_interactive"',
    ),
    heartbeat: native('ipc_heartbeat_rtt_milliseconds'),
    rss: native('process_memory_rss_bytes', ',omniview_process_type="host"'),
    cpu: native('process_cpu_utilization_percent', ',omniview_process_type="host"'),
    binding: classic('binding_duration'),
    frame: classic('ui_frame_duration'),
    interaction: classic('ui_interaction_latency'),
  };
  for (const [name, value] of Object.entries(queries)) {
    queries[name] = `max by (${dimensions.join(', ')}) (${value}) > 0`;
  }
  return queries;
}

function endpoint(env) {
  if (!env.GRAFANA_TOKEN || !env.GRAFANA_URL)
    throw Error('Set GRAFANA_URL and GRAFANA_TOKEN or use --dry-run');
  const url = URL.parse(env.GRAFANA_URL);
  if (url?.protocol !== 'https:' || url.username || url.password || url.search || url.hash) {
    throw Error('GRAFANA_URL must be an HTTPS base URL without credentials, query or fragment');
  }
  const uid = env.GRAFANA_PROM_UID ?? 'grafanacloud-prom';
  if (!/^[a-zA-Z0-9_-]+$/.test(uid)) throw Error('Invalid GRAFANA_PROM_UID');
  url.pathname = `${url.pathname.replace(/\/$/, '')}/api/datasources/proxy/uid/${uid}/api/v1/query`;
  return url;
}

async function readVector(url, token, send) {
  let res, body;
  try {
    res = await send(url, {
      method: 'GET',
      redirect: 'error',
      signal: AbortSignal.timeout(15000),
      headers: { Authorization: `Bearer ${token}` },
    });
    if (res.ok) body = await res.json();
  } catch {
    throw Error('Grafana request failed; check network, URL and response format');
  }
  if (!res.ok)
    throw Error(`Grafana HTTP ${res.status}; check URL, datasource UID and read permission`);
  if (
    body?.status !== 'success' ||
    body.warnings?.length ||
    body.data?.resultType !== 'vector' ||
    !Array.isArray(body.data.result)
  ) {
    throw Error('Grafana returned an error, partial response or invalid vector');
  }
  const result = new Map();
  for (const { metric, value } of body.data.result) {
    const n = Number(value?.[1]);
    if (
      !Number.isFinite(n) ||
      n <= 0 ||
      !dimensions.every((key) => typeof metric?.[key] === 'string' && metric[key])
    )
      continue;
    const cohort = Object.fromEntries(dimensions.map((key) => [key, metric[key]]));
    result.set(JSON.stringify(cohort), cohort);
  }
  return result;
}

export async function verify(args, env, send = fetch, now = Date.now()) {
  const [version, since, option] = args;
  if (args.length < 2 || args.length > 3 || (option && option !== '--dry-run')) throw Error(help);
  if (!/^[a-zA-Z0-9][a-zA-Z0-9_.+-]{0,127}$/.test(version))
    throw Error('Use the exact release version');
  const seconds = Math.floor((now - Date.parse(since)) / 1000);
  if (
    !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$/.test(since) ||
    !(seconds >= 1 && seconds <= 86400)
  ) {
    throw Error('SINCE must be a UTC timestamp within the previous 24 hours');
  }
  const queries = expressions(version, seconds);
  const window = { version, since, until: new Date(now).toISOString() };
  if (option === '--dry-run') return { ...window, queries };
  const base = endpoint(env);
  base.searchParams.set('time', String(now / 1000));
  let common;
  const missing = [];
  for (const [name, query] of Object.entries(queries)) {
    const url = new URL(base);
    url.searchParams.set('query', query);
    const found = await readVector(url, env.GRAFANA_TOKEN, send);
    if (!found.size) missing.push(name);
    common ??= found;
    for (const key of common.keys()) if (!found.has(key)) common.delete(key);
  }
  if (missing.length)
    throw Error(
      `No fresh attributed samples: ${missing.join(', ')}. Check the export ledger, then inspect --dry-run queries.`,
    );
  if (!common.size) throw Error('Signals did not reach the same cohort; check resource dimensions');
  return { ...window, signals: Object.keys(queries), cohorts: [...common.values()] };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  if (process.argv[2] === '--help') console.log(help);
  else {
    try {
      console.log(JSON.stringify(await verify(process.argv.slice(2), process.env), null, 2));
    } catch (error) {
      console.error(error.message);
      process.exitCode = 1;
    }
  }
}
