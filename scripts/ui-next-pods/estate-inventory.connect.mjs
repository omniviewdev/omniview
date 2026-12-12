import assert from 'node:assert/strict';
import { detailHref, linkTo } from './detail.mjs';
import { FOREGROUND_POD, inventoryDisk, isInventoryConfigMapList as inventoryList, PRIMARY, until, WAIT } from './estate-inventory.lib.mjs';
import { choosePods, openFromLanding } from './parity.mjs';

const envInt = (name, fallback, low, high) => {
  const value = Number(process.env[name] ?? fallback);
  assert(Number.isSafeInteger(value) && value >= low && value <= high, `${name} must be an integer from ${low} to ${high}`);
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
  return call?.args?.[0] === 'kubernetes' &&
    (call.methodID === 3276991559 || call.methodName?.endsWith('.StartConnection'));
}

const fixtureList = (event) => event.fixturePod && !event.watch && event.status === 200 && event.done !== undefined;

function peakInFlight(requests, since, until, endOf) {
  const edges = [];
  for (const event of requests) {
    if (event.watch) continue;
    const ended = endOf(event) ?? until;
    if (event.at >= until || ended <= since) continue;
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

const ms = (at, start) => at === undefined ? null : Math.round(at - start);
const evidence = (event, start) => event && {
  started: ms(event.at, start), kindHeaders: ms(event.headersAt, start),
  forwarded: ms(event.done, start), parked: ms(event.parkedAt, start), closed: ms(event.closed, start),
};

async function connectTrial({ page, gates, state }, { disabled = false, hold = false } = {}) {
  const [gate] = gates;
  const requested = page.waitForRequest(connectionStart, { timeout: WAIT }).then(() => performance.now());
  const connected = page.waitForResponse((response) => connectionStart(response.request()), { timeout: WAIT }).then(async (response) => {
    assert(response.ok(), `StartConnection returned HTTP ${response.status()}`);
    assert((await response.json()).status === 'CONNECTED', 'StartConnection did not report a connected route');
    return performance.now();
  });
  const start = performance.now();
  const [, requestAt, connectedAt] = await Promise.all([openFromLanding(page, PRIMARY), requested, connected]);
  let parked;
  if (hold) {
    parked = await until(() => gate.requests.find((event) => inventoryList(event) && event.parkedAt !== undefined),
      'a real background ConfigMap page parked at the loopback gate');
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
  await selected.getByRole('heading', { level: 1, name: FOREGROUND_POD.name, exact: true }).waitFor();
  await selected.getByText(FOREGROUND_POD.container, { exact: true }).first().waitFor();
  const detailAt = performance.now();
  const detailRead = gate.requests.find((event) => event.at >= choosingAt && fixtureList(event) && event.done <= detailAt);
  assert(detailRead, 'No live, exact Pod snapshot completed for the selected foreground detail');

  if (hold) {
    assert(parked.parkedAt <= detailRead.at && parked.done === undefined && (parked.closed ?? Infinity) > detailAt,
      'The Pod foreground action did not finish while the background response was still parked');
  }
  const background = disabled ? null : await until(() => gate.requests.find(inventoryList), 'automatic ConfigMap inventory request');
  if (disabled) {
    assert(!gate.requests.some(inventoryList), 'Disabled trial still fetched a background ConfigMap page');
    assert.equal(await inventoryDisk(state), null, 'Disabled trial created an inventory index');
  }
  const acquired = gate.requests.filter((event) => inventoryList(event) && event.at <= detailAt);
  const metrics = {
    startRequested: ms(requestAt, start), connected: ms(connectedAt, start), choosePods: ms(choosingAt, start),
    usableList: ms(listAt, start), nativeDetail: ms(detailAt, start),
    peakFiniteRequests: peakInFlight(gate.requests, start, detailAt, (event) => event.closed ?? event.done),
    peakFiniteWaitingForKindHeaders: peakInFlight(gate.requests, start, detailAt, (event) => event.headersAt ?? event.closed),
    backgroundBeforeDetail: acquired.length, loadedPartitionBeforeDetail: acquired.filter((event) => event.fixtureConfigMaps).length,
    firstBackground: evidence(background, start), parkedBackground: evidence(parked, start), foregroundSnapshot: evidence(detailRead, start),
  };
  console.log(`Foreground ${hold ? 'parked' : disabled ? 'off' : 'on'} (ms from click dispatch): ${JSON.stringify(metrics)}`);
  return metrics;
}

function distribution(values) {
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  const median = sorted.length % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
  return { median, min: sorted[0], max: sorted.at(-1) };
}

export async function checkForeground(trial, { pairs, listDelay, loadRows }) {
  console.log(`Foreground fixture: ${loadRows} synthetic ConfigMaps (4 KiB each in the first namespace; 128-row inventory pages), one fixture Pod, ${listDelay} ms per paged List in both measured modes, ${pairs} counterbalanced pairs. Fresh host/window per trial.`);
  const pairsOf = [];
  for (let i = 0; i < pairs; i += 1) {
    const samples = {};
    for (const state of (i % 2 ? ['on', 'off'] : ['off', 'on'])) {
      const disabled = state === 'off';
      samples[state] = await trial(`connect-${i + 1}-${state}`, { disabled, gate: { listDelay } }, (session) => connectTrial(session, { disabled }));
    }
    pairsOf.push(samples);
  }
  for (const metric of ['connected', 'usableList', 'nativeDetail']) {
    const off = pairsOf.map((pair) => pair.off[metric]);
    const on = pairsOf.map((pair) => pair.on[metric]);
    const deltas = on.map((time, index) => time - off[index]);
    console.log(`Foreground ${metric} milliseconds: ${JSON.stringify({ off: distribution(off), on: distribution(on), pairedOnMinusOff: deltas, delta: distribution(deltas) })}`);
  }
  await trial('connect-parked', { gate: { holdInventory: true } }, (session) => connectTrial(session, { hold: true }));
  console.log('Foreground stall check passed. The gate never released the parked ConfigMap response; the same connection loaded and selected a live Pod. Compare timestamps for the observed start ordering.');
}
