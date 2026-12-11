import assert from 'node:assert/strict';
import { writeFile } from 'node:fs/promises';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { checkListener, command, until, WAIT } from './estate-inventory.lib.mjs';

const SECONDS = 5;
const QUIET_MS = 1500;
const POST_GC_AT_MS = 6000;
const MAX_START_SKEW_MS = 500;

async function endpoints(host) {
  const [h, plugins] = await Promise.all([host.call('hostStatus'), host.call('pluginStatus')]);
  const plugin = plugins.find((status) => status.pluginID === 'kubernetes');
  assert(plugin?.supported && plugin.pid > 0 && plugin.pid !== host.pid, 'No distinct Kubernetes profiling process');
  const parent = await command('ps', ['-o', 'ppid=', '-p', String(plugin.pid)], host.env);
  assert.equal(Number(parent), host.pid, 'Kubernetes profiler is not the isolated host’s child');
  const resolved = await Promise.all([
    ['host', h, host.pid], ['plugin', plugin, plugin.pid],
  ].map(async ([name, status, pid]) => {
    assert(status.running && status.url, `${name} profiler did not start`);
    const url = new URL(status.url);
    assert(url.protocol === 'http:' && url.hostname === '127.0.0.1' && url.port && url.pathname === '/debug/pprof/' &&
      !url.username && !url.password && !url.search && !url.hash, `${name} profiler did not advertise a numeric loopback pprof URL`);
    await checkListener(pid, url.port, host.env);
    return { name, pid, url };
  }));
  assert.notEqual(resolved[0].url.port, resolved[1].url.port, 'Profilers shared a listener');
  return resolved;
}

async function get(endpoint, route, signal) {
  const response = await fetch(new URL(route, endpoint.url), {
    redirect: 'error', signal: AbortSignal.any([AbortSignal.timeout(WAIT), ...(signal ? [signal] : [])]),
  });
  assert(response.ok, `${endpoint.name} pprof ${route} HTTP ${response.status}`);
  return Buffer.from(await response.arrayBuffer());
}

async function snapshots(processes, home, label, forceGC = false) {
  return Promise.all(processes.map(async (endpoint) => {
    const heap = path.join(home, `${endpoint.name}-${label}.heap`);
    const goroutines = path.join(home, `${endpoint.name}-${label}.goroutines`);
    const sampledAt = performance.now();
    if (forceGC) {
      await writeFile(heap, await get(endpoint, 'heap?gc=1'), { mode: 0o600 });
      return { endpoint, heap, sampledAt };
    }
    const [inUse, stacks] = await Promise.all([get(endpoint, 'heap'), get(endpoint, 'goroutine?debug=1')]);
    await Promise.all([
      writeFile(heap, inUse, { mode: 0o600 }), writeFile(goroutines, stacks, { mode: 0o600 }),
    ]);
    const count = /^goroutine profile: total (\d+)$/m.exec(String(stacks))?.[1];
    assert(count, `${endpoint.name} goroutine snapshot was not parseable`);
    return { endpoint, heap, count, sampledAt };
  }));
}

async function top(file, env, ...flags) {
  const report = String(await command('go', ['tool', 'pprof', '-top', '-nodecount=6', ...flags, file], env));
  const overall = report.split('\n').find((line) => /Total samples =|Showing nodes accounting for/.test(line));
  assert(overall, 'Go tool did not decode pprof samples');
  const functions = report.split('\n').filter((line) => /^\s*\S+\s+[\d.]+%\s+/.test(line)).slice(0, 3).map((line) => line.trim());
  return [overall, ...functions].join(' | ');
}

async function decode({ kind, label, captured, dumps, host, home }) {
  for (const { endpoint, file } of captured) {
    if (kind === 'profile') {
      console.log(`${endpoint.name} ${label} CPU: ${await top(file, host.env)}`);
    } else {
      for (const flavor of ['sched', 'net']) {
        const decoded = path.join(home, `${endpoint.name}-${label}.${flavor}`);
        const profile = await command('go', ['tool', 'trace', `-pprof=${flavor}`, file], host.env);
        await writeFile(decoded, profile, { mode: 0o600 });
        console.log(`${endpoint.name} ${label} trace ${flavor}: ${await top(decoded, host.env)}`);
      }
    }
  }
  await reportMemory(dumps ?? [], label, host.env);
}

async function reportMemory(dumps, label, env) {
  for (const { endpoint, heap, count } of dumps) {
    const note = count === undefined ? 'forced GC' : `${count} goroutines (no forced GC)`;
    console.log(`${endpoint.name} ${label} heap: ${await top(heap, env, '-sample_index=inuse_space')}; ${note}.`);
  }
}

async function timedCapture(processes, { kind, label, home, workload }) {
  const abort = new AbortController();
  const jobs = processes.map(async (endpoint) => {
    const file = path.join(home, `${endpoint.name}-${label}.${kind}`);
    const bytes = await get(endpoint, `${kind}?seconds=${SECONDS}`, abort.signal);
    const ended = performance.now();
    await writeFile(file, bytes, { mode: 0o600 });
    return { endpoint, file, ended };
  });
  const captures = Promise.all(jobs);
  try {
    // Both actual runtime handlers must be on-stack before browser activity.
    const activeStack = `net/http/pprof.${kind === 'trace' ? 'Trace' : 'Profile'}`;
    const ready = until(async () => (await Promise.all(processes.map(async (endpoint) => {
      const stacks = await get(endpoint, 'goroutine?debug=1');
      return stacks.includes(activeStack);
    }))).every(Boolean), `both active ${kind} handlers`, 1500);
    const first = await Promise.race([ready.then(() => true), captures.then(() => false)]);
    assert(first, `${kind} exited before the workload`);
    const began = performance.now();
    const [captured, observed] = await Promise.all([captures, workload?.()]);
    return { captured, ...observed, began, ended: Math.min(...captured.map(({ ended }) => ended)) };
  } finally {
    abort.abort();
    await Promise.allSettled(jobs);
  }
}

export async function profileTrial({ kind, disabled, pageSize, host, home, gate, start, coldPath, inventoryPath }) {
  const label = disabled ? 'startup-disabled' : 'startup-enabled';
  const processes = await endpoints(host);
  console.log(`${kind} ${label}: verified distinct host and plugin pprof listeners.`);
  const active = await timedCapture(processes, {
    kind, home, label,
    async workload() {
      const started = await start();
      const dumps = kind === 'trace' ? await snapshots(processes, home, label) : undefined;
      return { started, dumps };
    },
  });
  const { started, began, ended } = active;
  assert(started >= began && started - began <= MAX_START_SKEW_MS, `${label} StartConnection missed the profile start bracket`);
  assert(ended - started >= SECONDS * 1000 - MAX_START_SKEW_MS, `${label} StartConnection fell too late in the shared capture`);
  const inWindow = ({ at }, startAt, endAt) => at >= startAt && at <= endAt;
  if (!disabled) {
    const anchor = gate.requests.find((event) => coldPath(event.pathname) && event.limit > 0 && !event.watch && event.status === 200 &&
      inWindow(event, started, ended) && event.done <= ended);
    assert(anchor, `${kind} did not overlap a completed cold inventory List on both processes`);
    pageSize = anchor.limit;
  }
  assert(pageSize > 0, 'Missing the enabled capture’s observed inventory page size');
  const matchedPages = () => gate.requests.filter(({ pathname, watch, limit }) =>
    !watch && limit === pageSize && inventoryPath(pathname));
  const matched = matchedPages().filter((event) => inWindow(event, started, ended));
  console.log(`${kind} ${label}: ${SECONDS}s capture; StartConnection ${Math.round(started - began)} ms after both handlers observed, ${Math.round(ended - started)} ms to first capture response. ${matched.length} reviewed-shape Lists (limit=${pageSize}).`);

  let postGC = [];
  if (kind === 'profile') {
    await delay(Math.max(0, started + POST_GC_AT_MS - performance.now()));
    postGC = await snapshots(processes, home, `${label}-postgc`, true);
    const ages = postGC.map(({ sampledAt }) => Math.round(sampledAt - started));
    assert(ages.every((age) => Math.abs(age - POST_GC_AT_MS) <= 100), `${label} post-GC snapshots missed the matched cutoff`);
    console.log(`${label}: post-GC heap requested ${ages.join('/')} ms after StartConnection (host/plugin).`);
  }

  if (disabled) {
    assert.equal(gate.requests.filter((event) => coldPath(event.pathname)).length, 0, 'Opt-out performed a cold inventory read');
    assert.equal(matchedPages().length, 0, 'Opt-out performed a reviewed-shape inventory read');
  } else if (active.dumps) {
    const lastRead = Math.max(...matched.filter(({ done }) => done !== undefined).map(({ done }) => done));
    const overlapped = active.dumps.every(({ sampledAt }) => sampledAt <= lastRead);
    console.log(`Overview-triggered snapshots started ${overlapped ? 'before' : 'after'} the last observed reviewed-shape page completed.`);
  }

  let idle;
  if (!disabled) {
    const pagedRead = (event) => event.limit > 0 && !event.watch;
    await until(() => gate.requests.every((event) => !pagedRead(event) ||
      (event.done !== undefined && performance.now() - event.done >= QUIET_MS)), 'quiet enumeration period');
    idle = await timedCapture(processes, {
      kind, home, label: 'idle',
      workload: kind === 'trace' ? async () => ({ dumps: await snapshots(processes, home, 'idle') }) : undefined,
    });
    assert(!gate.requests.some((event) => pagedRead(event) && inWindow(event, idle.began, idle.ended)), `${kind} idle window picked up paged reads`);
    console.log(`${kind} idle: ${SECONDS}s captures; no paged GETs in shared window.`);
  }

  await decode({ kind, label, ...active, host, home });
  await reportMemory(postGC, `${label} +${POST_GC_AT_MS} ms`, host.env);
  if (idle) await decode({ kind, label: 'idle', ...idle, host, home });
  return pageSize;
}
