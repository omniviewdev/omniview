import assert from 'node:assert/strict';
import { detailHref, linkTo } from './detail.mjs';
import {
  FOREGROUND_POD,
  inventoryDisk,
  isInventoryConfigMapList as inventoryList,
  PRIMARY,
  requestEnd,
  until,
  WAIT,
} from './estate-inventory.lib.mjs';
import { choosePods, openFromLanding } from './parity.mjs';

const envInt = (name, fallback, low, high) => {
  const value = Number(process.env[name] ?? fallback);
  assert(
    Number.isSafeInteger(value) && value >= low && value <= high,
    `${name} must be an integer from ${low} to ${high}`,
  );
  return value;
};

export function connectOptions() {
  return {
    pairs: envInt('OMNIVIEW_ESTATE_CONNECT_PAIRS', 4, 2, 8),
    listDelay: envInt('OMNIVIEW_ESTATE_CONNECT_LIST_DELAY_MS', 175, 0, 1000),
    loadRows: envInt('OMNIVIEW_ESTATE_CONNECT_CONFIGMAPS', 257, 129, 600),
  };
}

export function connectionStart(sent) {
  if (sent.method() !== 'POST' || new URL(sent.url()).pathname !== '/wails/runtime') return false;
  const call = sent.postDataJSON()?.args;
  // The generated StartConnection binding uses the stable Wails method ID.
  return (
    call?.args?.[0] === 'kubernetes' &&
    (call.methodID === 3276991559 || call.methodName?.endsWith('.StartConnection'))
  );
}

function podCollectionCall(sent) {
  if (sent.method() !== 'POST' || new URL(sent.url()).pathname !== '/wails/runtime') return null;
  const call = sent.postDataJSON()?.args;
  if (call?.methodName?.endsWith('viewdata.Service.Open')) {
    // The one service that opens data takes a binding as text, and names the plugin in it.
    let bound;
    try {
      bound = JSON.parse(call.args?.[0]?.binding);
    } catch {
      return null;
    }
    return bound?.plugin === 'kubernetes' && bound.type === FOREGROUND_POD.type
      ? 'open collection'
      : null;
  }
  if (call?.args?.[0] !== 'kubernetes') return null;
  const request = call.args[1];
  if (
    (call.methodID === 2601101110 || call.methodName?.endsWith('.ResolveTarget')) &&
    request?.type === FOREGROUND_POD.type
  )
    return 'resolve target';
  if (
    (call.methodID === 2187097109 || call.methodName?.endsWith('.Enumerate')) &&
    request?.request?.target?.type === FOREGROUND_POD.type
  )
    return 'enumerate';
  return null;
}

function observePodCollection(page) {
  const calls = new Map();
  page.on('request', (sent) => {
    const operation = podCollectionCall(sent);
    if (operation !== null) calls.set(sent, { operation, start: performance.now() });
  });
  page.on('response', (reply) => {
    const call = calls.get(reply.request());
    if (call) {
      call.status = reply.status();
      call.response = performance.now();
    }
  });
  return calls;
}

const fixtureList = (event) =>
  event.fixturePod && !event.watch && event.status === 200 && event.done !== undefined;

const overlaps = (event, since, until, ended = requestEnd(event)) =>
  Math.max(event.at, since) < Math.min(ended, until);

export function inventoryOverlap(requests, phases) {
  const loaded = requests.filter((event) => event.fixtureConfigMaps && inventoryList(event));
  return Object.entries(phases)
    .filter(([, [since, until]]) => loaded.some((event) => overlaps(event, since, until)))
    .map(([phase]) => phase);
}

function peakInFlight(requests, since, until, endOf = requestEnd) {
  const edges = [];
  for (const event of requests) {
    if (event.watch) continue;
    const ended = endOf(event) ?? Infinity;
    if (!overlaps(event, since, until, ended)) continue;
    edges.push([Math.max(event.at, since), 1], [Math.min(ended, until), -1]);
  }
  edges.sort(([a, da], [b, db]) => a - b || da - db);
  let active = 0;
  let peak = 0;
  for (const [, change] of edges) {
    active += change;
    peak = Math.max(active, peak);
  }
  return peak;
}

const ms = (at, start) => (at === undefined ? null : Math.round(at - start));
const evidence = (event, start) =>
  event && {
    started: ms(event.at, start),
    kindHeaders: ms(event.headersAt, start),
    forwarded: ms(event.done, start),
    parked: ms(event.parkedAt, start),
    closed: ms(event.closed, start),
  };

// A renderer sample was taken between local send and receive on the monotonic
// clock. Intersect those offset bounds, allowing the timer's 100 μs granularity.
async function rendererClockBounds(page, earliest = -Infinity, latest = Infinity) {
  for (let i = 0; i < 5; i += 1) {
    const sent = performance.now();
    const sample = await page.evaluate(() => performance.now());
    const arrived = performance.now();
    earliest = Math.max(earliest, sent - sample - 0.1);
    latest = Math.min(latest, arrived - sample + 0.1);
  }
  assert(earliest <= latest, 'Could not calibrate renderer and gate monotonic clocks');
  return [earliest, latest];
}

async function connectTrial(
  { page, gates, state, catalog },
  { disabled = false, hold = false } = {},
) {
  const [gate] = gates;
  const podCalls = observePodCollection(page);
  await page.evaluate(() => {
    window.addEventListener(
      'click',
      (event) => {
        if (event.isTrusted) performance.mark('estate-flow-click');
      },
      { capture: true },
    );
  });
  const before = await rendererClockBounds(page);
  const requested = page
    .waitForRequest(connectionStart, { timeout: WAIT })
    .then(() => performance.now());
  const connected = page
    .waitForResponse((response) => connectionStart(response.request()), { timeout: WAIT })
    .then(async (response) => {
      assert(response.ok(), `StartConnection returned HTTP ${response.status()}`);
      assert(
        (await response.json()).status === 'CONNECTED',
        'StartConnection did not report a connected route',
      );
      return performance.now();
    });
  const dispatchAt = performance.now();
  const [, requestAt, connectedAt] = await Promise.all([
    openFromLanding(page, PRIMARY),
    requested,
    connected,
  ]);
  let parked;
  if (hold) {
    parked = await until(
      () => gate.requests.find((event) => inventoryList(event) && event.parkedAt !== undefined),
      'a real background ConfigMap page parked at the loopback gate',
    );
    assert.equal(parked.done, undefined, 'The background response escaped the gate');
  }

  const choosingAt = performance.now();
  assert(await choosePods(page), 'Could not open the native Pods list');
  const list = page.getByRole('region', { name: 'Pods', exact: true });
  const row = list.locator(linkTo(detailHref(FOREGROUND_POD)));
  await row.waitFor();
  const listAt = performance.now();
  await row.click();
  const selected = page.locator('[data-page-slot]:visible');
  await selected
    .getByRole('heading', { level: 1, name: FOREGROUND_POD.name, exact: true })
    .waitFor();
  await selected.getByText(FOREGROUND_POD.container, { exact: true }).first().waitFor();
  const detailAt = performance.now();
  const detailRead = gate.requests.find(
    (event) => event.at >= choosingAt && fixtureList(event) && event.done <= detailAt,
  );
  assert(detailRead, 'No live, exact Pod snapshot completed for the selected foreground detail');

  if (hold) {
    assert(
      parked.parkedAt <= detailRead.at &&
        parked.done === undefined &&
        (parked.closed ?? Infinity) > detailAt,
      'The Pod foreground action did not finish while the background response was still parked',
    );
  }
  const clickTicks = await page.evaluate(() =>
    performance.getEntriesByName('estate-flow-click', 'mark').map((mark) => mark.startTime),
  );
  assert(
    clickTicks.length === 3 || clickTicks.length === 4,
    'Expected Connect, optional Workloads, Pods, and row clicks',
  );
  const [earliest, latest] = await rendererClockBounds(page, ...before);
  const offset = (earliest + latest) / 2;
  const start = clickTicks[0] + offset;
  const workloadsAt = clickTicks.length === 4 ? clickTicks[1] + offset : undefined;
  const podsAt = clickTicks.at(-2) + offset;
  const rowAt = clickTicks.at(-1) + offset;
  assert(
    start >= dispatchAt &&
      start <= connectedAt &&
      connectedAt <= podsAt &&
      podsAt <= listAt &&
      listAt <= rowAt &&
      rowAt <= detailAt,
    'Trusted browser click marks are outside the measured foreground phases',
  );
  // Use the latest possible click time to prove overlap despite clock
  // uncertainty. Driver gaps between actions cannot qualify a pair.
  const backgroundPhases = inventoryOverlap(gate.requests, {
    connection: [clickTicks[0] + latest, connectedAt],
    podsList: [clickTicks.at(-2) + latest, listAt],
    podDetail: [clickTicks.at(-1) + latest, detailAt],
  });
  const duringForeground = (event) => event.at >= start && event.at < detailAt;
  const acquired = gate.requests.filter((event) => duringForeground(event) && inventoryList(event));
  if (disabled) {
    assert(
      !gate.requests.some(inventoryList),
      'Disabled trial still fetched a background ConfigMap page',
    );
    assert.equal(await inventoryDisk(state), null, 'Disabled trial created an inventory index');
  }
  const metrics = {
    dispatchToClick: ms(start, dispatchAt),
    startRequested: ms(requestAt, start),
    startRPC: ms(connectedAt, requestAt),
    connected: ms(connectedAt, start),
    choosePods: ms(choosingAt, start),
    usableList: ms(listAt, start),
    nativeDetail: ms(detailAt, start),
    workloadsClick: ms(workloadsAt, start),
    podsClick: ms(podsAt, start),
    rowClick: ms(rowAt, start),
    connectedToPodsClick: ms(podsAt, connectedAt),
    podsClickToUsableList: ms(listAt, podsAt),
    podCollectionCalls: [...podCalls.values()]
      .filter((call) => call.start <= listAt)
      .map((call) => ({
        operation: call.operation,
        started: ms(call.start, start),
        response: ms(call.response, start),
        status: call.status,
      })),
    podCollectionAPI: gate.requests
      .filter(
        (event) =>
          event.at <= listAt &&
          !event.fixturePod &&
          (event.pathname === FOREGROUND_POD.collection || event.pathname === FOREGROUND_POD.list),
      )
      .map((event) => ({
        kind: event.watch ? 'watch' : 'list',
        limit: event.limit,
        status: event.status,
        ...evidence(event, start),
      })),
    clockUncertaintyMs: Math.round((latest - earliest) * 500) / 1000,
    registeredTypes: catalog()?.types ?? null,
    peakFiniteRequests: peakInFlight(gate.requests, start, detailAt),
    peakFiniteWaitingForKindHeaders: peakInFlight(
      gate.requests,
      start,
      detailAt,
      (event) => event.headersAt ?? event.closed,
    ),
    backgroundBeforeDetail: acquired.length,
    loadedPartitionBeforeDetail: acquired.filter((event) => event.fixtureConfigMaps).length,
    backgroundPhases,
    first128RowList: evidence(
      gate.requests.find((event) => duringForeground(event) && !event.watch && event.limit === 128),
      start,
    ),
    firstBackground: evidence(acquired[0], start),
    parkedBackground: evidence(parked, start),
    foregroundSnapshot: evidence(detailRead, start),
  };
  console.log(
    `Foreground ${hold ? 'parked' : disabled ? 'off' : 'on'} (ms from trusted browser click): ${JSON.stringify(metrics)}`,
  );
  return metrics;
}

function distribution(values) {
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  const median = sorted.length % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
  return { median, min: sorted[0], max: sorted.at(-1) };
}

export function summarizeForegroundPairs(pairs) {
  const included = [];
  const noOverlap = [];
  for (const [index, pair] of pairs.entries()) {
    if (pair.on.backgroundPhases.length === 0) noOverlap.push(index + 1);
    else included.push(pair);
  }
  const metrics = {};
  if (included.length > 0) {
    for (const metric of [
      'dispatchToClick',
      'startRequested',
      'startRPC',
      'connected',
      'connectedToPodsClick',
      'podsClickToUsableList',
      'usableList',
      'nativeDetail',
    ]) {
      const off = included.map((pair) => pair.off[metric]);
      const on = included.map((pair) => pair.on[metric]);
      const deltas = on.map((time, index) => time - off[index]);
      metrics[metric] = {
        off: distribution(off),
        on: distribution(on),
        pairedOnMinusOff: deltas,
        delta: distribution(deltas),
      };
    }
  }
  return { noOverlap, metrics };
}

export async function checkForeground(trial, { pairs, listDelay, loadRows }) {
  console.log(
    `Foreground fixture: ${loadRows} synthetic ConfigMaps (4 KiB each in the first namespace; 128-row inventory pages), one fixture Pod, ${listDelay} ms per paged List in both measured modes, ${pairs} counterbalanced pairs. Fresh host/window per trial.`,
  );
  const pairsOf = [];
  for (let i = 0; i < pairs; i += 1) {
    const samples = {};
    for (const state of i % 2 ? ['on', 'off'] : ['off', 'on']) {
      const disabled = state === 'off';
      samples[state] = await trial(
        `connect-${i + 1}-${state}`,
        { disabled, gate: { listDelay } },
        (session) => connectTrial(session, { disabled }),
      );
    }
    pairsOf.push(samples);
  }
  const { noOverlap, metrics } = summarizeForegroundPairs(pairsOf);
  console.log(
    `Foreground load overlap: ${pairs - noOverlap.length}/${pairs} pairs; pairs with no overlap excluded: ${JSON.stringify(noOverlap)}. See each on trial for the overlapping phases.`,
  );
  for (const [metric, summary] of Object.entries(metrics)) {
    console.log(`Foreground ${metric} milliseconds: ${JSON.stringify(summary)}`);
  }
  await trial('connect-parked', { gate: { holdInventory: true } }, (session) =>
    connectTrial(session, { hold: true }),
  );
  console.log(
    'Foreground stall check passed. The gate never released the parked ConfigMap response; the same connection loaded and selected a live Pod. Compare timestamps for the observed start ordering.',
  );
  assert(
    noOverlap.length < pairs,
    'No paired on trial overlapped a measured foreground phase with populated ConfigMap inventory',
  );
}
