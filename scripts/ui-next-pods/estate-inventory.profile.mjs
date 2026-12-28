import assert from 'node:assert/strict';
import { writeFile } from 'node:fs/promises';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import {
  checkListener,
  command,
  summarizeGateReads,
  until,
  WAIT,
} from './estate-inventory.lib.mjs';

const SECONDS = 5;
const READY_MS = 1500;
const QUIET_MS = 1500;
const POST_GC_AT_MS = 6000;
const MAX_START_SKEW_MS = 500;

async function endpoints(host) {
  const [h, plugins] = await Promise.all([host.call('hostStatus'), host.call('pluginStatus')]);
  const plugin = plugins.find((status) => status.pluginID === 'kubernetes');
  assert(
    plugin?.supported && plugin.pid > 0 && plugin.pid !== host.pid,
    'No distinct Kubernetes profiling process',
  );
  const parent = await command('ps', ['-o', 'ppid=', '-p', String(plugin.pid)], host.env);
  assert.equal(Number(parent), host.pid, 'Kubernetes profiler is not the isolated host’s child');
  const resolved = await Promise.all(
    [
      ['host', h, host.pid],
      ['plugin', plugin, plugin.pid],
    ].map(async ([name, status, pid]) => {
      assert(status.running && status.url, `${name} profiler did not start`);
      const url = new URL(status.url);
      assert(
        url.protocol === 'http:' &&
          url.hostname === '127.0.0.1' &&
          url.port &&
          url.pathname === '/debug/pprof/' &&
          !url.username &&
          !url.password &&
          !url.search &&
          !url.hash,
        `${name} profiler did not advertise a numeric loopback pprof URL`,
      );
      await checkListener(pid, url.port, host.env);
      return { name, pid, url };
    }),
  );
  assert.notEqual(resolved[0].url.port, resolved[1].url.port, 'Profilers shared a listener');
  return resolved;
}

async function get(endpoint, route, signal = AbortSignal.timeout(WAIT)) {
  const response = await fetch(new URL(route, endpoint.url), { redirect: 'error', signal });
  assert(response.ok, `${endpoint.name} pprof ${route} HTTP ${response.status}`);
  return Buffer.from(await response.arrayBuffer());
}

// Darwin reports the store mmap separately from heap space and disk blocks.
// Resident clean pages are reclaimable, but a snapshot does not show eviction.
export async function mappedFileMemory(pid, env, file) {
  const vm = String(await command('vmmap', ['-wide', '-pages', String(pid)], env));
  const pageBytes = Number(/^VM page size:\s*(\d+) bytes$/m.exec(vm)?.[1]);
  const footprint = /^Physical footprint:\s*(\S+)$/m.exec(vm)?.[1];
  assert(pageBytes > 0 && footprint, 'Could not read Darwin VM summary');
  const pages = [0, 0, 0, 0];
  let regions = 0;
  for (const line of file ? vm.split('\n') : []) {
    if (!line.endsWith(` ${file}`) && !line.endsWith(` ${file} (deleted)`)) continue;
    const counters = /\[\s*(\d+)\s+(\d+)\s+(\d+)\s+(\d+)\s*\]/.exec(line);
    assert(counters, 'Could not read storage mapping counters');
    regions += 1;
    pages.forEach((_, i) => {
      pages[i] += Number(counters[i + 1]);
    });
  }
  return { footprint, regions, pageBytes, pages };
}

async function reportProcessMemory(processes, host, label, diskSnapshot) {
  const output = await command(
    'ps',
    ['-o', 'pid=,rss=', '-p', processes.map(({ pid }) => pid).join(',')],
    host.env,
  );
  const rss = new Map(
    String(output)
      .trim()
      .split('\n')
      .map((line) => line.trim().split(/\s+/).map(Number)),
  );
  for (const { name, pid } of processes) {
    assert(rss.get(pid) > 0, `Missing process RSS for ${name}`);
    console.log(`${name} ${label}: ${rss.get(pid)} KiB RSS (point sample after heap request).`);
  }
  if (process.platform !== 'darwin') return;
  const disk = await diskSnapshot();
  const vm = await mappedFileMemory(host.pid, host.env, disk?.file);
  console.log(`host ${label}: ${vm.footprint} physical footprint (not RSS).`);
  if (!disk) {
    console.log(`host ${label}: no inventory database on disk.`);
    return;
  }
  assert(vm.regions > 0, 'Host has an inventory database but no matching mmap region');
  const [virtual, resident, dirty, swapped] = vm.pages.map((count) => count * vm.pageBytes);
  console.log(
    `host ${label}: ${disk.bytes} file bytes (${disk.allocated} allocated); inventory mmap ${virtual} virtual, ${resident} resident, ${dirty} dirty, ${swapped} swapped bytes.`,
  );
}

async function snapshots(processes, home, label, forceGC = false) {
  return Promise.all(
    processes.map(async (endpoint) => {
      const heap = path.join(home, `${endpoint.name}-${label}.heap`);
      const goroutines = path.join(home, `${endpoint.name}-${label}.goroutines`);
      const sampledAt = performance.now();
      if (forceGC) {
        await writeFile(heap, await get(endpoint, 'heap?gc=1'), { mode: 0o600 });
        return { endpoint, heap, sampledAt };
      }
      const [inUse, stacks] = await Promise.all([
        get(endpoint, 'heap'),
        get(endpoint, 'goroutine?debug=1'),
      ]);
      await Promise.all([
        writeFile(heap, inUse, { mode: 0o600 }),
        writeFile(goroutines, stacks, { mode: 0o600 }),
      ]);
      const count = /^goroutine profile: total (\d+)$/m.exec(String(stacks))?.[1];
      assert(count, `${endpoint.name} goroutine snapshot was not parseable`);
      return { endpoint, heap, count, sampledAt };
    }),
  );
}

async function top(file, env, ...flags) {
  const report = String(
    await command('go', ['tool', 'pprof', '-top', '-nodecount=6', ...flags, file], env),
  );
  const overall = report
    .split('\n')
    .find((line) => /Total samples =|Showing nodes accounting for/.test(line));
  assert(overall, 'Go tool did not decode pprof samples');
  const functions = report
    .split('\n')
    .filter((line) => /^\s*\S+\s+[\d.]+%\s+/.test(line))
    .slice(0, 3)
    .map((line) => line.trim());
  return [overall, ...functions].join(' | ');
}

async function decode({ kind, label, captured, dumps, host, home }) {
  for (const { endpoint, file } of captured) {
    if (kind === 'profile') {
      console.log(`${endpoint.name} ${label} CPU: ${await top(file, host.env)}`);
    } else {
      for (const flavor of ['sched', 'net', 'syscall']) {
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
    console.log(
      `${endpoint.name} ${label} inuse_space${count === undefined ? ' (forced GC)' : ''}: ${await top(heap, env, '-sample_index=inuse_space')}`,
    );
    if (count !== undefined)
      console.log(`${endpoint.name} ${label}: ${count} goroutines (captured during trace).`);
    if (count === undefined) {
      console.log(
        `${endpoint.name} ${label} alloc_space (sampled cumulative since process start): ${await top(heap, env, '-sample_index=alloc_space')}`,
      );
    }
  }
}

export async function timedCapture(processes, { kind, label, home, workload }) {
  const abort = new AbortController();
  const captureSignal = AbortSignal.any([abort.signal, AbortSignal.timeout(WAIT)]);
  const requestedAt = performance.now();
  // net/http/pprof starts recording before its timer. No successful recording
  // on these direct connections can stop before dispatch plus the duration.
  const recordingCutoff = requestedAt + SECONDS * 1000;
  const jobs = processes.map(async (endpoint) => {
    const file = path.join(home, `${endpoint.name}-${label}.${kind}`);
    const bytes = await get(endpoint, `${kind}?seconds=${SECONDS}`, captureSignal);
    const receivedAt = performance.now();
    assert(
      receivedAt >= recordingCutoff,
      `${endpoint.name} ${kind} ended before the requested duration`,
    );
    await writeFile(file, bytes, { mode: 0o600 });
    return { endpoint, file, receivedAt };
  });
  const captures = Promise.all(jobs);
  // A handler waiting in pprof.sleep is recording, not starting or flushing.
  const handler = kind === 'trace' ? 'Trace' : 'Profile';
  const recordingStack = new RegExp(
    `net/http/pprof\\.sleep\\+[^\\n]+\\n[^\\n]*\\bnet/http/pprof\\.${handler}\\+`,
  );
  const polls = processes.map((endpoint) =>
    until(
      async (signal) => {
        const stacks = await get(endpoint, 'goroutine?debug=1', signal);
        return recordingStack.test(stacks);
      },
      `${endpoint.name} recording ${kind}`,
      READY_MS,
      abort.signal,
    ),
  );
  try {
    const first = await Promise.race([
      Promise.all(polls).then(() => true),
      captures.then(() => false),
    ]);
    assert(first, `${kind} exited before the workload`);
    const began = performance.now();
    const [captured, observed] = await Promise.all([captures, workload?.(began)]);
    const transportEnded = Math.max(...captured.map(({ receivedAt }) => receivedAt));
    return { captured, ...observed, requestedAt, began, recordingCutoff, transportEnded };
  } finally {
    abort.abort();
    await Promise.allSettled([...jobs, ...polls]);
  }
}

export function completedInRecording({ at, done, status }, started, recordingCutoff) {
  return status === 200 && at >= started && done <= recordingCutoff;
}

export async function profileTrial({
  kind,
  disabled,
  pageSize,
  host,
  home,
  gates,
  start,
  prepareSearch,
  coldPath,
  inventoryPath,
  diskSnapshot,
}) {
  const state = disabled ? 'disabled' : 'enabled';
  const label = `startup-${state}`;
  const [gate] = gates;
  const processes = await endpoints(host);
  console.log(`${kind} ${label}: verified distinct host and plugin pprof listeners.`);
  const active = await timedCapture(processes, {
    kind,
    home,
    label,
    async workload() {
      const started = await start();
      const dumps = kind === 'trace' ? await snapshots(processes, home, label) : undefined;
      return { started, dumps };
    },
  });
  const { started, began, recordingCutoff } = active;
  assert(
    started >= began && started - began <= MAX_START_SKEW_MS,
    `${label} StartConnection missed the profile start bracket`,
  );
  assert(
    recordingCutoff - started >= SECONDS * 1000 - MAX_START_SKEW_MS,
    `${label} StartConnection fell too late in the shared recording`,
  );
  if (!disabled) {
    const anchor = gate.requests.find(
      (event) =>
        coldPath(event.pathname) &&
        event.limit > 0 &&
        !event.watch &&
        completedInRecording(event, started, recordingCutoff),
    );
    assert(anchor, `${kind} did not overlap a completed cold inventory List on both processes`);
    pageSize = anchor.limit;
  }
  assert(pageSize > 0, 'Missing the enabled capture’s observed inventory page size');
  const matchedPage = ({ pathname, watch, limit }) =>
    !watch && limit === pageSize && inventoryPath(pathname);
  const matched = gate.requests.filter(
    (event) => matchedPage(event) && event.at >= started && event.at <= recordingCutoff,
  );
  const completed = matched.filter((event) =>
    completedInRecording(event, started, recordingCutoff),
  );
  const bodyAges = active.captured.map(({ receivedAt }) => Math.round(receivedAt - started));
  console.log(
    `${kind} ${label}: ${SECONDS}s capture; StartConnection ${Math.round(started - began)} ms after both handlers observed, at least ${Math.round(recordingCutoff - started)} ms of shared recording remained. Bodies received ${bodyAges.join('/')} ms after start (host/plugin). ${completed.length}/${matched.length} reviewed-shape Lists completed before the recording cutoff (limit=${pageSize}).`,
  );

  let postGC = [];
  if (kind === 'profile') {
    await delay(Math.max(0, started + POST_GC_AT_MS - performance.now()));
    postGC = await snapshots(processes, home, `${label}-postgc`, true);
    const ages = postGC.map(({ sampledAt }) => Math.round(sampledAt - started));
    assert(
      ages.every((age) => Math.abs(age - POST_GC_AT_MS) <= 100),
      `${label} post-GC snapshots missed the matched cutoff`,
    );
    console.log(
      `${label}: post-GC heap requested ${ages.join('/')} ms after StartConnection (host/plugin).`,
    );
    await reportProcessMemory(processes, host, `${label} +${POST_GC_AT_MS} ms`, diskSnapshot);
  }

  if (!disabled && active.dumps) {
    const lastRead = Math.max(...completed.map(({ done }) => done));
    const overlapped = active.dumps.every(({ sampledAt }) => sampledAt <= lastRead);
    console.log(
      `Overview-triggered snapshots started ${overlapped ? 'before' : 'after'} the last observed reviewed-shape page completed.`,
    );
  }

  const teardownAt = performance.now();
  const workload = await prepareSearch();
  try {
    await until(() => {
      const quietBefore = performance.now() - QUIET_MS;
      return gates.every(({ requests }) =>
        requests.every(({ done, closed, watch }) => watch || (closed ?? done) <= quietBefore),
      );
    }, 'quiet upstream after closing provider pages');
  } catch (error) {
    const { unexpected } = summarizeGateReads(gates, teardownAt, performance.now());
    throw new Error(`${error.message}: ${unexpected || 'no new GETs after teardown began'}`, {
      cause: error,
    });
  }
  let retiredWatches = 0;
  for (const { requests } of gates) {
    for (const event of requests) {
      if (event.watch && event.at < teardownAt && event.closed >= teardownAt) retiredWatches += 1;
    }
  }
  console.log(
    `${label}: closed Overview and landing before idle/ranking; ${retiredWatches} existing Watch connection(s) closed during teardown/drain.`,
  );
  const idleLabel = `idle-${state}`;
  const idle = await timedCapture(processes, {
    kind,
    home,
    label: idleLabel,
    workload:
      kind === 'trace'
        ? async () => ({ dumps: await snapshots(processes, home, idleLabel) })
        : undefined,
  });
  // For absence claims, cover both recordings and their transport envelope.
  const idleReads = summarizeGateReads(gates, idle.requestedAt, idle.transportEnded, {
    allowSourceHealth: true,
  });
  assert(
    !idleReads.unexpected,
    `${kind} ${idleLabel} control observed unexpected upstream GETs: ${idleReads.unexpected}`,
  );
  console.log(
    `${kind} ${idleLabel}: ${SECONDS}s no-input control on the ranking surface; no resource reads; ${idleReads.sourceProbes} source liveness probe(s).`,
  );

  let ranking;
  const rankingLabel = `ranking-${state}`;
  if (kind === 'profile') {
    // Same open palette and live connections as idle; only the input changes.
    ranking = await timedCapture(processes, { kind, home, label: rankingLabel, workload });
    assert(
      ranking.started >= ranking.began &&
        ranking.started - ranking.began <= MAX_START_SKEW_MS &&
        ranking.finished <= ranking.recordingCutoff,
      `${rankingLabel} did not complete in the shared recording`,
    );
    const reads = summarizeGateReads(gates, ranking.requestedAt, ranking.transportEnded, {
      allowSourceHealth: true,
    });
    assert(
      !reads.unexpected,
      `${rankingLabel} observed unexpected upstream GETs: ${reads.unexpected}`,
    );
    console.log(
      `${kind} ${rankingLabel}: ${ranking.count} settled browser searches in ${Math.round(ranking.finished - ranking.started)} ms of ${SECONDS}s captures; no resource reads; ${reads.sourceProbes} source liveness probe(s). CPU samples are process-wide.`,
    );
  }

  if (disabled) {
    for (const { requests } of gates) {
      assert(
        !requests.some((event) => coldPath(event.pathname)),
        'Opt-out performed a cold inventory read',
      );
      assert(!requests.some(matchedPage), 'Opt-out performed a reviewed-shape inventory read');
    }
  }

  await decode({ kind, label, ...active, host, home });
  await reportMemory(postGC, `${label} +${POST_GC_AT_MS} ms`, host.env);
  await decode({ kind, label: idleLabel, ...idle, host, home });
  if (ranking) await decode({ kind, label: rankingLabel, ...ranking, host, home });
  return pageSize;
}
