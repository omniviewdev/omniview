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
//   The window ends at its starting size. It needs a window wide enough that the table, at cfg.narrowWidth, has to scroll sideways (the script throws when it does not; with
//   cfg.requireOverflow false the hscroll phase is skipped instead, for a table of the default columns, which fits).
//   resize    (a table with resize handles: the kit's since the column work) a press on the cfg.resizeColumn header's resize handle, a drag of it out cfg.resizePx px and back over cfg.resizeMs at cfg.resizeHz
//             moves a second, and the release: pointer events dispatched on the handle from a timer, so the table's own handler and its own frames do the work. The closest native analogue
//             of the table bench's CR0. Skipped, with a mark, on a table that has no handle.
//   chooser   (a table with the Columns chooser) the panel opened, cfg.chooserColumn shown and hidden cfg.chooserPresses times, cfg.chooserGapMs apart, the panel closed: the table bench's CV.
//             Skipped, with a mark, on a table without the chooser.
//   cfg.columns 'all' first shows every declared column the chooser lists as hidden (Node, IP, Containers, Controlled By, QoS), so that the measured phases run on the same eleven columns a table with
//   no chooser draws (the build before the column work ignores `defaultHidden` and draws them all); 'default' leaves the table as the host draws it.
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
//   ntc.columns           { headers (cells of the header row, the selection cell included), revealed (columns shown from the chooser; -1: no chooser), withChooser (0 or 1) }
//   ntc.inspect.<n>       { elements, animations, then a count for each thing the engine composites or paints on its own, by what it is }, 8 a mark (cfg.inspect)
//   ntc.css               { rules } the number of rules of cfg.css, when it is set (an experiment: NTC_CONFIG='{"css":"[data-ov-resize]{display:none}"}')
//   ntc.resize.stats      { moves, frames, p50, p95, max, over20, workp95, peak (width the dragged header reached, px) } (the frames of the drag and its release)
//   ntc.resize.follow     { lagP50, lagP95 (ms from a move to the frame whose ResizeObserver saw the width it asked), missed (moves whose width was never drawn), startW, peakW, endW }
//   ntc.chooser.stats     { presses, pressP50, pressP95, pressMax (ms from the click on the box to the macrotask after the first frame after it), frames, p95, max, over20 (of the window's frames) }
//   ntc.<phase>.skipped   a phase that could not run on this build (resize, chooser, hscroll): { present: 0 }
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
  requireOverflow: true,
  columns: 'default',
  resizeColumn: 'namespace',
  resizePx: 400,
  resizeMs: 2000,
  resizeHz: 60,
  chooserColumn: 'node',
  chooserPresses: 10,
  chooserGapMs: 500,
  ...(typeof NTC === 'undefined' ? {} : NTC),
};

const probe = window.__omniviewWKPerf;
if (probe?.attached !== true) {
  throw new Error(
    'the page probe is not attached: launch a profiling build (task build:wkperf UI=next) through wkperf-wails or with the OMNIVIEW_WKPERF_* variables',
  );
}

const started = performance.now();
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const nextFrame = () => new Promise((resolve) => requestAnimationFrame(resolve));
// The recorder refuses a whole batch of marks for one detail that is not a finite number: a value that is not one goes out as -1.
const mark = (stage, detail) => {
  probe.mark(
    stage,
    detail === undefined
      ? undefined
      : Object.fromEntries(
          Object.entries(detail).map(([key, value]) => [key, Number.isFinite(value) ? value : -1]),
        ),
  );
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
const nameOf = (element) =>
  (element.getAttribute('aria-label') ?? element.textContent ?? '').trim();
const press = (element) => {
  if (element === undefined) {
    throw new Error('the element to press is not on screen');
  }

  element.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, view: window }));
};
const treeitem = (name) =>
  [...document.querySelectorAll('[role=tree] [role=treeitem]')].find((row) =>
    new RegExp(`^${name}(?: |$)`).test((row.children[1]?.textContent ?? '').trim()),
  );
const regionOf = () =>
  [...document.querySelectorAll('[role=region][tabindex="0"]')].find(
    (region) =>
      region.getAttribute('aria-label') === cfg.kind &&
      region.clientWidth > 0 &&
      region.querySelector('table[aria-rowcount]') !== null,
  );

// The native window, through the Wails runtime the page already runs on: the same request `Window.SetSize` of @wailsio/runtime sends (object 6 is the window, method 33 SetSize, 37 Size).
const windowCall = async (method, args) => {
  const response = await fetch(`${location.origin}/wails/runtime`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(args === undefined ? { object: 6, method } : { object: 6, method, args }),
  });
  if (!response.ok) {
    throw new Error(
      `window call ${String(method)} failed: ${String(response.status)} ${await response.text()}`,
    );
  }

  return response.json();
};
const setWidth = (width, height) => windowCall(33, { width, height });

// The Columns chooser and the resize handles of the table's header, where the build has them. A press is the click a person's does; the box is a native checkbox, so `click()` toggles it.
const columnsButton = () =>
  [...document.querySelectorAll('button')].find((button) => nameOf(button) === 'Columns');
const choice = (id) => document.querySelector(`li[data-ov-column="${id}"] input[type=checkbox]`);
const closeChooser = async (trigger) => {
  (document.activeElement ?? document.body).dispatchEvent(
    new KeyboardEvent('keydown', {
      key: 'Escape',
      code: 'Escape',
      bubbles: true,
      cancelable: true,
    }),
  );
  await pause(300);
  if (trigger.getAttribute('aria-expanded') === 'true') {
    press(trigger);
    await pause(300);
  }
};
// Shows the declared columns the table hides by default; returns how many it showed (-1: the build has no chooser, so its table draws every column already).
const revealColumns = async () => {
  const trigger = columnsButton();
  if (trigger === undefined) {
    return -1;
  }

  press(trigger);
  await until(() => document.querySelector('li[data-ov-column]'), 5000, 'the chooser panel');
  let revealed = 0;
  for (const item of document.querySelectorAll('li[data-ov-column]')) {
    const id = item.getAttribute('data-ov-column') ?? '';
    const box = item.querySelector('input[type=checkbox]');
    // A declared column is `movable` and has a plain id; the keys of labels and annotations the panel also offers are `labels:...` and `annotations:...`.
    if (
      box !== null &&
      !box.checked &&
      item.getAttribute('data-ov-kind') === 'movable' &&
      !id.includes(':')
    ) {
      box.click();
      revealed += 1;
      await pause(200);
    }
  }

  await closeChooser(trigger);
  return revealed;
};
// A pointer event of the mouse (WebKit's pointer 1 is always an active pointer, so the handle's setPointerCapture is granted to the events of a script).
const pointer = (target, type, x, y) => {
  target.dispatchEvent(
    new PointerEvent(type, {
      bubbles: true,
      cancelable: true,
      composed: true,
      view: window,
      pointerId: 1,
      pointerType: 'mouse',
      isPrimary: true,
      button: type === 'pointermove' ? -1 : 0,
      buttons: type === 'pointerup' ? 0 : 1,
      clientX: x,
      clientY: y,
    }),
  );
};
// The macrotask after the frame that follows: where the table bench closes an action.
const afterFrame = () =>
  new Promise((resolve) => {
    const channel = new MessageChannel();
    channel.port1.onmessage = () => {
      resolve();
    };
    channel.port2.postMessage(0);
  });

// Statistics of the animation frames of one measured window. Nearest-rank percentiles, as the table bench takes them.
const rank = (sorted, q) =>
  sorted.length === 0
    ? 0
    : sorted[Math.min(sorted.length - 1, Math.max(0, Math.ceil(q * sorted.length) - 1))];
const summarize = (stamps, works) => {
  const gaps = stamps
    .slice(1)
    .map((stamp, index) => stamp - stamps[index])
    .sort((a, b) => a - b);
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
const extent = (region, axis) =>
  axis === 'x'
    ? region.scrollWidth - region.clientWidth
    : region.scrollHeight - region.clientHeight;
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
    throw new Error(
      `the ${axis} scroll did not follow the script: asked for ${String(Math.round(last))}, at ${String(Math.round(region[property]))}`,
    );
  }

  return { ...stats, px: Math.round(travelled) };
};

// The drag of one header's handle: out and back, net zero, as the table bench's CR0. Every move is sent from a timer on its due time; the width each move asks for is looked for in the
// ResizeObserver's readings of the header cell, so that the lag is from the move to the frame that drew the width.
const resizeDrag = async (cell, handle) => {
  const box = handle.getBoundingClientRect();
  const x0 = box.left + box.width / 2;
  const y = box.top + box.height / 2;
  const startW = cell.getBoundingClientRect().width;
  const moves = Math.round((cfg.resizeMs / 1000) * cfg.resizeHz);
  const drawn = [];
  const observer = new ResizeObserver((entries) => {
    const entry = entries.at(-1);
    drawn.push([
      performance.now(),
      entry?.borderBoxSize?.[0]?.inlineSize ?? entry?.contentRect.width ?? 0,
    ]);
  });
  observer.observe(cell);
  const sampler = frames();
  const sent = [];
  pointer(handle, 'pointerdown', x0, y);
  const begun = performance.now();
  for (let index = 1; index <= moves; index += 1) {
    const wait = begun + (index * 1000) / cfg.resizeHz - performance.now();
    if (wait > 0) {
      await pause(wait);
    }

    const dx = cfg.resizePx * (1 - Math.abs((2 * index) / moves - 1));
    sent.push([performance.now(), startW + dx]);
    pointer(handle, 'pointermove', x0 + dx, y);
  }

  pointer(handle, 'pointerup', x0, y);
  await nextFrame();
  await nextFrame();
  await pause(150);
  sampler.stop();
  const stats = await sampler.done;
  observer.disconnect();
  const peak = Math.max(...drawn.map(([, width]) => width));
  const lags = [];
  let missed = 0;
  for (const [at, asked] of sent) {
    // A width past the column's limit is never drawn: it is the peak that was asked for then.
    const want = Math.min(asked, peak);
    const hit = drawn.find(([seen, width]) => seen >= at && Math.abs(width - want) <= 1);
    if (hit === undefined) {
      missed += 1;
    } else {
      lags.push(hit[0] - at);
    }
  }

  lags.sort((a, b) => a - b);
  mark('ntc.resize.follow', {
    lagP50: round(rank(lags, 0.5)),
    lagP95: round(rank(lags, 0.95)),
    missed,
    startW: round(startW),
    peakW: round(peak),
    endW: round(cell.getBoundingClientRect().width),
  });
  return {
    moves,
    frames: stats.frames,
    p50: stats.p50,
    p95: stats.p95,
    max: stats.max,
    over20: stats.over20,
    workp95: stats.workp95,
    peak: Math.round(peak),
  };
};

// The chooser's panel open, one column shown and hidden over and over, a press at a time as the table bench's CV does it.
const chooserToggles = async (trigger) => {
  press(trigger);
  await until(() => choice(cfg.chooserColumn), 5000, 'the chooser panel');
  await pause(500);
  const sampler = frames();
  const pressMs = [];
  for (let index = 0; index < cfg.chooserPresses; index += 1) {
    await pause(cfg.chooserGapMs);
    const at = performance.now();
    choice(cfg.chooserColumn)?.click();
    await nextFrame();
    await afterFrame();
    pressMs.push(performance.now() - at);
  }

  await pause(200);
  sampler.stop();
  const stats = await sampler.done;
  await closeChooser(trigger);
  const sorted = pressMs.toSorted((a, b) => a - b);
  return {
    presses: pressMs.length,
    pressP50: round(rank(sorted, 0.5)),
    pressP95: round(rank(sorted, 0.95)),
    pressMax: round(sorted.at(-1) ?? 0),
    frames: stats.frames,
    p95: stats.p95,
    max: stats.max,
    over20: stats.over20,
  };
};

mark('ntc.start', {
  innerW: window.innerWidth,
  innerH: window.innerHeight,
  dpr: window.devicePixelRatio,
  screenW: screen.width,
  screenH: screen.height,
});

// Prelude: the plugin's row, its connection, the Workloads group, Pods.
const opened = performance.now();
const sidebarReady = () =>
  [...document.querySelectorAll('[role=tree] [role=treeitem]')].find(
    (row) => (row.children[1]?.textContent ?? '').trim() === 'Workloads',
  );
if (!sidebarReady()) {
  const connectionRow = () =>
    [...document.querySelectorAll('button')].find(
      (button) =>
        nameOf(button) === cfg.connection ||
        nameOf(button) === `${cfg.connection} Disconnected` ||
        nameOf(button) === `${cfg.connection} Connected`,
    );
  if (connectionRow() === undefined) {
    press(
      await until(
        () =>
          [...document.querySelectorAll('button')].find((button) =>
            /^Kubernetes/.test(nameOf(button)),
          ),
        60000,
        'the plugin row',
      ),
    );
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
const region = await untilFrame(
  () => {
    const candidate = regionOf();
    return candidate !== undefined &&
      Number(candidate.querySelector('table').getAttribute('aria-rowcount')) > 1 &&
      candidate.querySelector('tbody tr[data-ov-index]') !== null
      ? candidate
      : undefined;
  },
  90000,
  `the first ${cfg.kind} rows`,
);
console.profileEnd('ntc.open');
mark('ntc.open.stats', {
  firstRowMs: Math.round(performance.now() - pressed),
  rows: Number(region.querySelector('table').getAttribute('aria-rowcount')) - 1,
  mounted: region.querySelectorAll('tbody tr[data-ov-index]').length,
});
// Its rows have all arrived when the count stops changing.
let count = -1;
let stableSince = performance.now();
await until(
  () => {
    const rows = Number(region.querySelector('table')?.getAttribute('aria-rowcount') ?? '0');
    if (rows !== count) {
      count = rows;
      stableSince = performance.now();
    }

    return rows > 1 && performance.now() - stableSince > 1500;
  },
  90000,
  `the ${cfg.kind} rows to settle`,
);
await pause(cfg.settleMs);
const withChooser = columnsButton() !== undefined;
let revealed = -1;
if (cfg.columns === 'all') {
  revealed = await revealColumns();
  await pause(cfg.settleMs);
}

mark('ntc.columns', {
  headers: region.querySelectorAll('thead th').length,
  revealed,
  withChooser: withChooser ? 1 : 0,
});
// cfg.sheetsOff: the style sheets whose address holds one of these words are switched off, with the columns shown and before anything is measured (an experiment: which sheet a number in the Timeline comes from).
if (Array.isArray(cfg.sheetsOff)) {
  let off = 0;
  for (const sheet of document.styleSheets) {
    if (sheet.href !== null && cfg.sheetsOff.some((part) => sheet.href.includes(part))) {
      sheet.disabled = true;
      off += 1;
    }
  }

  mark('ntc.sheetsOff', { off });
  await pause(cfg.settleMs);
}

// cfg.inspect: what in the page makes a layer or an animation (an experiment, for the Timeline's paint records: the export names no layer): the running animations, and the elements the engine composites
// or paints on its own (sticky, will-change, a transform, an opacity under 1, a filter, a containment, a scroller), counted by what they are.
if (cfg.inspect === true) {
  const signature = (element) =>
    `${element.tagName.toLowerCase()}${element.id === '' ? '' : `#${element.id}`}${typeof element.className === 'string' && element.className !== '' ? `.${element.className.split(' ')[0]}` : ''}`;
  const kinds = new Map();
  const note = (kind, element) => {
    const key = `${kind} ${signature(element)}`;
    kinds.set(key, (kinds.get(key) ?? 0) + 1);
  };

  for (const element of document.querySelectorAll('*')) {
    const style = getComputedStyle(element);
    if (style.position === 'sticky') note('sticky', element);
    if (style.position === 'fixed') note('fixed', element);
    if (style.position === 'relative' || style.position === 'absolute')
      note(style.position, element);
    if (style.zIndex !== 'auto') note(`z-index ${style.zIndex}`, element);
    if (style.isolation !== 'auto') note('isolation', element);
    if (
      ['hidden', 'clip'].includes(style.overflowX) ||
      ['hidden', 'clip'].includes(style.overflowY)
    )
      note('overflow-clip', element);
    if (style.willChange !== 'auto') note(`will-change ${style.willChange}`, element);
    if (style.transform !== 'none') note('transform', element);
    if (style.opacity !== '1') note(`opacity ${style.opacity}`, element);
    if (style.filter !== 'none' || style.backdropFilter !== 'none') note('filter', element);
    if (style.contain !== 'none') note(`contain ${style.contain}`, element);
    if (style.contentVisibility !== 'visible')
      note(`content-visibility ${style.contentVisibility}`, element);
    if (
      ['auto', 'scroll'].includes(style.overflowX) ||
      ['auto', 'scroll'].includes(style.overflowY)
    )
      note('scroller', element);
    if (style.touchAction !== 'auto') note(`touch-action ${style.touchAction}`, element);
    if (style.animationName !== 'none') note(`animation ${style.animationName}`, element);
    if (style.transitionDuration !== '0s') note('transition', element);
  }

  // A mark holds numbers: the counts are the values, and what they count is the key.
  const running = new Map();
  for (const animation of document.getAnimations()) {
    const key = `animation ${animation.constructor.name} ${animation.animationName ?? animation.transitionProperty ?? ''} ${animation.playState} on ${animation.effect?.target ? signature(animation.effect.target) : '?'}`;
    running.set(key, (running.get(key) ?? 0) + 1);
  }

  // The probe takes at most 8 keys an event, of letters, digits and `._-` only: the counts go out 8 a mark.
  const detail = {
    elements: document.querySelectorAll('*').length,
    animations: document.getAnimations().length,
  };
  for (const [key, count] of [
    ...running.entries(),
    ...[...kinds.entries()].toSorted((x, y) => y[1] - x[1]).slice(0, 56),
  ]) {
    const safe = key.replace(/[^A-Za-z0-9_.-]+/g, '_').slice(0, 80);
    detail[safe] = (detail[safe] ?? 0) + count;
  }

  for (const sheet of document.styleSheets) {
    const name = sheet.href === null ? 'inline' : (sheet.href.split('/').at(-1) ?? 'sheet');
    try {
      detail[`sheet.${name.replace(/[^A-Za-z0-9_.-]+/g, '_').slice(0, 70)}`] =
        sheet.cssRules.length;
    } catch {
      detail[`sheet.${name.replace(/[^A-Za-z0-9_.-]+/g, '_').slice(0, 70)}`] = -1;
    }
  }

  const entries = Object.entries(detail);
  for (let from = 0; from < entries.length; from += 8) {
    mark(`ntc.inspect.${String(from / 8)}`, Object.fromEntries(entries.slice(from, from + 8)));
  }
}
// cfg.css: a stylesheet put into the page once the columns are shown and before anything is measured, to find which rule a number in the Timeline comes from (an experiment: the captures of the
// AFTER have none).
if (typeof cfg.css === 'string' && cfg.css !== '') {
  const sheet = document.createElement('style');
  sheet.textContent = cfg.css;
  document.head.append(sheet);
  mark('ntc.css', { rules: sheet.sheet?.cssRules.length ?? -1 });
  await pause(cfg.settleMs);
}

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
if (overflow >= 50) {
  await scrollPhase(region, 'x', cfg.hspeed, cfg.hwarmMs);
  summary.hscroll = await phase('hscroll', () =>
    scrollPhase(region, 'x', cfg.hspeed, cfg.hscrollMs),
  );
  region.scrollLeft = 0;
} else if (cfg.requireOverflow) {
  throw new Error(
    `the ${cfg.kind} table does not scroll sideways at ${String(cfg.narrowWidth)} px (${String(region.scrollWidth)} px in a region of ${String(region.clientWidth)}): choose a narrower NTC.narrowWidth`,
  );
} else {
  mark('ntc.hscroll.skipped', { present: 0 });
}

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

// A drag of a column's edge, where the table has handles.
const grip = region.querySelector(`thead [data-ov-resize="${cfg.resizeColumn}"]`);
if (grip === null) {
  mark('ntc.resize.skipped', { present: 0 });
} else {
  summary.resize = await phase('resize', () => resizeDrag(grip.closest('th'), grip));
  await pause(500);
}

// The Columns chooser, where the table has one.
const chooser = columnsButton();
if (chooser === undefined) {
  mark('ntc.chooser.skipped', { present: 0 });
} else {
  summary.chooser = await phase('chooser', () => chooserToggles(chooser));
}

mark('ntc.done', { totalMs: Math.round(performance.now() - started) });
await probe.flush();
return JSON.stringify(summary);
