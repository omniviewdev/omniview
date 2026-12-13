// The workload of the native profile of the new UI's Kubernetes Pods list (bench/table/native/run.sh): the same script before and after a change to the table.
// An async function body for `wkperf-wails record --webkit --script` (the recorder wraps it in `(async () => { ... })()` and awaits it for at most 60 s), or for evalpage.mjs
// against a live app. run.sh puts `const NTC = { connection }` in front of it; every other setting is below and `NTC` may override it.
//
// What it does, from the empty window of a fresh profile (the staged HOME has the Kubernetes plugin and one connection, nothing open):
//   prelude   the plugin's row, then its connection, then the Workloads group and its Pods item: a person's four presses. Waits until the Pods table has all its rows.
//   vscroll   the table's scroll region down (and up again at the ends) at cfg.vspeed px/s (1,200: the table bench's W0 and the plan's B2), 2 s of warm-up and then 5 s measured. The
//             position is written every animation frame: a native wheel needs input events a page cannot make, so the async-scrolling path of a wheel is not exercised.
//   hscroll   the window made narrow (the native window's own width, through the Wails runtime's Window.SetSize: the table plans its widths for the new region and, below its
//             floors, scrolls sideways), then the region scrolled across at cfg.hspeed px/s, 1.5 s of warm-up and 5 s measured.
//   sweep     the window width swept from the narrow width up to the wide one and back in cfg.sweepStep px steps, each step a native resize and two animation frames: the closest
//             native analogue of dragging a column's edge (every step re-plans every column width, and the rows keep their identity). Measured: the frames and the time of each step.
//   The window ends at its starting size. It needs a window wide enough that the table, at cfg.narrowWidth, has to scroll sideways (the script throws when it does not).
//
// Marks (window.__omniviewWKPerf.mark: label [a-zA-Z0-9._-]{1,80}, a detail of at most 8 numbers, so the stats are numbers):
//   ntc.<phase>.start     before the phase, 150 ms ahead of it so that the probe's own flush of the mark is over when it begins
//   ntc.<phase>.stats     after it: { frames, p50, p95, p99, max (ms between animation frames), over20 (frames longer than 20 ms), workp95 (ms from the start of a frame's callback to the
//                         next message-channel task: the table bench's "frame work"), px (travelled) } (the sweep: { steps, frames, p95, over20 (of the frames), seenP95 (ms from the
//                         resize call until the page's innerWidth shows it), stepP50, stepP95, stepMax (ms of a whole step: the call, the page seeing it, two frames) })
//   ntc.start             { innerW, innerH, dpr, screenW, screenH }: the window and the screen the numbers were taken on
//   ntc.open.stats        { firstRowMs (from the press on Pods to its first rows), rows, mounted }
//   ntc.prelude.ready     { preludeMs (the plugin, its connection, the sidebar), openMs (from the press on Pods to the last change of its row count), rows, mounted, regionW, regionH, scrollH,
//                         scrollW }
//   ntc.done              { totalMs }
// and, around the exact window of ntc.open, ntc.vscroll, ntc.hscroll and ntc.sweep, a `console.profile('ntc.<phase>')` and its `console.profileEnd`: while the recorder runs, WebKit's Timeline
// keeps them as an interval marker (webkit.json `markers`, type `console-profile-recorded`, the title and the end time; `console.timeStamp` labels are dropped by the recorder unless they
// start with `wkperf.clock.`). phases.mjs turns the markers into windows for `wkperf analyze --from --to`.
// Frame statistics come from this script's own requestAnimationFrame loop, so they exist even when the Timeline export is lost (a loaded machine loses it now and then).
const cfg = {
  connection: 'kind-kind',
  kind: 'Pods',
  vspeed: 1200,
  vwarmMs: 2000,
  vscrollMs: 5000,
  hspeed: 600,
  hwarmMs: 1500,
  hscrollMs: 5000,
  narrowWidth: 1100,
  sweepStep: 32,
  sweepDwellMs: 60,
  settleMs: 1500,
  ...(typeof NTC === 'undefined' ? {} : NTC),
};

const probe = window.__omniviewWKPerf;
if (probe?.attached !== true) {
  throw new Error('the page probe is not attached: launch a profiling build (task build:wkperf UI=next) through wkperf-wails or with the OMNIVIEW_WKPERF_* variables');
}

const started = performance.now();
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const nextFrame = () => new Promise((resolve) => requestAnimationFrame(resolve));
// The recorder refuses a whole batch of marks for one detail that is not a finite number: a value that is not one goes out as -1.
const mark = (stage, detail) => {
  probe.mark(stage, detail === undefined ? undefined : Object.fromEntries(Object.entries(detail).map(([key, value]) => [key, Number.isFinite(value) ? value : -1])));
};
const round = (value, places = 1) => Math.round(value * 10 ** places) / 10 ** places;
const until = async (find, ms, what) => {
  const end = performance.now() + ms;
  for (;;) {
    const found = find();
    if (found) {
      return found;
    }

    if (performance.now() > end) {
      throw new Error(`timed out waiting for ${what}`);
    }

    await pause(50);
  }
};
// The same wait, looking once a frame: what the open window times.
const untilFrame = async (find, ms, what) => {
  const end = performance.now() + ms;
  for (;;) {
    const found = find();
    if (found) {
      return found;
    }

    if (performance.now() > end) {
      throw new Error(`timed out waiting for ${what}`);
    }

    await nextFrame();
  }
};
const nameOf = (element) => (element.getAttribute('aria-label') ?? element.textContent ?? '').trim();
const press = (element) => {
  if (element === undefined) {
    throw new Error('the element to press is not on screen');
  }

  element.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, view: window }));
};
const treeitem = (name) => [...document.querySelectorAll('[role=tree] [role=treeitem]')].find((row) => new RegExp(`^${name}(?: |$)`).test((row.children[1]?.textContent ?? '').trim()));
const regionOf = () => [...document.querySelectorAll('[role=region][tabindex="0"]')].find((region) => region.getAttribute('aria-label') === cfg.kind && region.clientWidth > 0 && region.querySelector('table[aria-rowcount]') !== null);

// The native window, through the Wails runtime the page already runs on: the same request `Window.SetSize` of @wailsio/runtime sends (object 6 is the window, method 33 SetSize, 37 Size).
const windowCall = async (method, args) => {
  const response = await fetch(`${location.origin}/wails/runtime`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(args === undefined ? { object: 6, method } : { object: 6, method, args }),
  });
  if (!response.ok) {
    throw new Error(`window call ${String(method)} failed: ${String(response.status)} ${await response.text()}`);
  }

  return response.json();
};
const setWidth = (width, height) => windowCall(33, { width, height });

// Statistics of the animation frames of one measured window. Nearest-rank percentiles, as the table bench takes them.
const rank = (sorted, q) => (sorted.length === 0 ? 0 : sorted[Math.min(sorted.length - 1, Math.max(0, Math.ceil(q * sorted.length) - 1))]);
const summarize = (stamps, works) => {
  const gaps = stamps.slice(1).map((stamp, index) => stamp - stamps[index]).sort((a, b) => a - b);
  const sortedWorks = [...works].sort((a, b) => a - b);
  return {
    frames: stamps.length,
    p50: round(rank(gaps, 0.5)),
    p95: round(rank(gaps, 0.95)),
    p99: round(rank(gaps, 0.99)),
    max: round(gaps.at(-1) ?? 0),
    over20: gaps.filter((gap) => gap > 20).length,
    workp95: round(rank(sortedWorks, 0.95)),
  };
};

// Runs `step(elapsedMs)` in every animation frame for `ms` (or until stop() when there is no `ms`) and records the frame times.
const frames = (step, ms) => {
  const stamps = [];
  const works = [];
  const channel = new MessageChannel();
  let frameStart = 0;
  let first;
  let live = true;
  let finish;
  channel.port1.onmessage = () => {
    works.push(performance.now() - frameStart);
  };
  const result = new Promise((resolve) => {
    finish = () => {
      live = false;
      resolve(summarize(stamps, works));
    };
  });
  const tick = (now) => {
    if (!live) {
      return;
    }

    frameStart = performance.now();
    first ??= now;
    if (ms !== undefined && now - first >= ms) {
      finish();
      return;
    }

    stamps.push(now);
    step?.(now - first);
    channel.port2.postMessage(0);
    requestAnimationFrame(tick);
  };
  requestAnimationFrame(tick);
  return { done: result, stop: finish };
};

// A phase: its start mark ahead, then the measured window as a console profile (the Timeline's interval marker), then its stats.
const phase = async (name, run) => {
  mark(`ntc.${name}.start`);
  await pause(150);
  await nextFrame();
  console.profile(`ntc.${name}`);
  const stats = await run();
  console.profileEnd(`ntc.${name}`);
  mark(`ntc.${name}.stats`, stats);
  return stats;
};

// A triangle wave of position over [0, max]: a scroll that turns round at the ends and never stops moving.
const fold = (position, max) => {
  if (max <= 0) {
    return 0;
  }

  const wrapped = position % (2 * max);
  return wrapped <= max ? wrapped : 2 * max - wrapped;
};
const extent = (region, axis) => (axis === 'x' ? region.scrollWidth - region.clientWidth : region.scrollHeight - region.clientHeight);
// The driver writes the position and never reads one back in a frame (a read after a write would flush layout inside the callback); the one read is after the last frame.
// A scrollTop write itself flushes layout when the last frame's commit left it dirty, so a scroll phase's `forced-layout` events are the driver's, not the table's.
const scrollPhase = async (region, axis, speed, ms) => {
  const property = axis === 'x' ? 'scrollLeft' : 'scrollTop';
  const max = extent(region, axis);
  const origin = region[property];
  let travelled = 0;
  let last = origin;
  const run = frames((elapsed) => {
    const position = fold(origin + (speed * elapsed) / 1000, max);
    region[property] = position;
    travelled += Math.abs(position - last);
    last = position;
  }, ms);
  const stats = await run.done;
  if (Math.abs(region[property] - last) > 4) {
    throw new Error(`the ${axis} scroll did not follow the script: asked for ${String(Math.round(last))}, at ${String(Math.round(region[property]))}`);
  }

  return { ...stats, px: Math.round(travelled) };
};

mark('ntc.start', { innerW: window.innerWidth, innerH: window.innerHeight, dpr: window.devicePixelRatio, screenW: screen.width, screenH: screen.height });

// Prelude: the plugin's row, its connection, the Workloads group, Pods.
const opened = performance.now();
const sidebarReady = () => [...document.querySelectorAll('[role=tree] [role=treeitem]')].find((row) => (row.children[1]?.textContent ?? '').trim() === 'Workloads');
if (!sidebarReady()) {
  const connectionRow = () => [...document.querySelectorAll('button')].find((button) => nameOf(button) === cfg.connection || nameOf(button) === `${cfg.connection} Disconnected` || nameOf(button) === `${cfg.connection} Connected`);
  if (connectionRow() === undefined) {
    press(await until(() => [...document.querySelectorAll('button')].find((button) => /^Kubernetes/.test(nameOf(button))), 60000, 'the plugin row'));
  }

  press(await until(connectionRow, 60000, `the connection row ${cfg.connection}`));
  await until(sidebarReady, 90000, 'the connected sidebar');
}

const workloads = sidebarReady();
if (workloads.getAttribute('aria-expanded') !== 'true') {
  press(workloads);
}

const podsItem = await until(() => treeitem(cfg.kind), 15000, `the ${cfg.kind} item`);
mark('ntc.open.start');
await pause(150);
await nextFrame();
const pressed = performance.now();
console.profile('ntc.open');
press(podsItem);
const region = await untilFrame(() => {
  const candidate = regionOf();
  return candidate !== undefined && Number(candidate.querySelector('table').getAttribute('aria-rowcount')) > 1 && candidate.querySelector('tbody tr[data-ov-index]') !== null ? candidate : undefined;
}, 90000, `the first ${cfg.kind} rows`);
console.profileEnd('ntc.open');
mark('ntc.open.stats', {
  firstRowMs: Math.round(performance.now() - pressed),
  rows: Number(region.querySelector('table').getAttribute('aria-rowcount')) - 1,
  mounted: region.querySelectorAll('tbody tr[data-ov-index]').length,
});
// Its rows have all arrived when the count stops changing.
let count = -1;
let stableSince = performance.now();
await until(() => {
  const rows = Number(region.querySelector('table')?.getAttribute('aria-rowcount') ?? '0');
  if (rows !== count) {
    count = rows;
    stableSince = performance.now();
  }

  return rows > 1 && performance.now() - stableSince > 1500;
}, 90000, `the ${cfg.kind} rows to settle`);
await pause(cfg.settleMs);
const table = region.querySelector('table');
mark('ntc.prelude.ready', {
  preludeMs: Math.round(pressed - opened),
  openMs: Math.round(stableSince - pressed),
  rows: count - 1,
  mounted: table.querySelectorAll('tbody tr[data-ov-index]').length,
  regionW: region.clientWidth,
  regionH: region.clientHeight,
  scrollH: region.scrollHeight,
  scrollW: region.scrollWidth,
});

const start = await windowCall(37);
const summary = { rows: count - 1, start, extentY: extent(region, 'y') };

// The vertical scroll, at the width the window has.
await scrollPhase(region, 'y', cfg.vspeed, cfg.vwarmMs);
summary.vscroll = await phase('vscroll', () => scrollPhase(region, 'y', cfg.vspeed, cfg.vscrollMs));
region.scrollTop = 0;

// The narrow window, and the horizontal scroll across what the table's floors leave out of the region.
await setWidth(cfg.narrowWidth, start.height);
await pause(cfg.settleMs);
await nextFrame();
const overflow = extent(region, 'x');
summary.extentX = overflow;
if (overflow < 50) {
  throw new Error(`the ${cfg.kind} table does not scroll sideways at ${String(cfg.narrowWidth)} px (${String(region.scrollWidth)} px in a region of ${String(region.clientWidth)}): choose a narrower NTC.narrowWidth`);
}

await scrollPhase(region, 'x', cfg.hspeed, cfg.hwarmMs);
summary.hscroll = await phase('hscroll', () => scrollPhase(region, 'x', cfg.hspeed, cfg.hscrollMs));
region.scrollLeft = 0;

// The sweep: narrow to wide and back to narrow, a native resize and two frames at every step.
const widths = [];
for (let width = cfg.narrowWidth; width < start.width; width += cfg.sweepStep) {
  widths.push(width);
}

widths.push(start.width);
const sweep = [...widths, ...widths.toReversed().slice(1)];
summary.sweep = await phase('sweep', async () => {
  const sampler = frames();
  const stepMs = [];
  const seenMs = [];
  for (const width of sweep) {
    const at = performance.now();
    await setWidth(width, start.height);
    // The page has the new width once its own window says so; two frames after that carry the table's re-plan, the rows' commit and their paint.
    while (Math.abs(window.innerWidth - width) > 1 && performance.now() - at < 2000) {
      await nextFrame();
    }

    seenMs.push(performance.now() - at);
    await nextFrame();
    await nextFrame();
    stepMs.push(performance.now() - at);
    await pause(cfg.sweepDwellMs);
  }

  sampler.stop();
  const frameStats = await sampler.done;
  const steps = stepMs.toSorted((a, b) => a - b);
  const seen = seenMs.toSorted((a, b) => a - b);
  return {
    steps: sweep.length,
    frames: frameStats.frames,
    p95: frameStats.p95,
    over20: frameStats.over20,
    seenP95: round(rank(seen, 0.95)),
    stepP50: round(rank(steps, 0.5)),
    stepP95: round(rank(steps, 0.95)),
    stepMax: round(steps.at(-1) ?? 0),
  };
});

await setWidth(start.width, start.height);
await pause(cfg.settleMs);
mark('ntc.done', { totalMs: Math.round(performance.now() - started) });
await probe.flush();
return JSON.stringify(summary);
