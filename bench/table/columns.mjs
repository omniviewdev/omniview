// The COLUMN workloads of the table bench: what a change to the columns costs, in a real engine, on the real Pod rows (5,025) with real cells.
//
//   node bench/table/columns.mjs --engine chromium --workload cr0 --configs pa,pb,pc,pd --rounds 5 --tag chromium-cr0
//   node bench/table/columns.mjs --engine webkit --workload cv --configs s,p0 --rounds 1 --smoke --max-load 30
//
//   --workload   cr0  live resize: a pointer drag of one column's header edge +400 px, then -400 px, over 2 s at 60 moves a second (real
//                     mouse input through the browser's own input path), the table at rest
//                cr1  the same drag while the seeded sparse live updates (W1) run: 5 events a second, 2 rows each
//                cv   visibility: one column hidden and shown again, 20 presses of a control, 500 ms apart
//                co   reorder: one column moved 5 positions along the row and back, 20 presses, 500 ms apart
//                co-drag  header reorder: a pointer drag (real mouse input) of one column's header across 5 positions along the header row and back to where it
//                     was pressed, over 2 s at 60 moves a second, the table at rest; released there, nothing moves (`--drop` ends the drag at the far point instead:
//                     the column is dropped 5 places along). The built kit (`s`) is the only config with a draggable header
//                ch   horizontal scroll of the wide set: wheel deltaX at 1,200 px/s for 5 s (the direction turns at each end)
//   --configs    comma list of `config[+flag...]`:
//                s    the built kit's DataTable: visibility and order as the caller's memoised `columns` array, the widths and `onLayoutChange` in a layout the page keeps (so the header
//                     ends in resize handles and can be dragged); in campaign 1 (before the column work) it had no layout and no handle
//                sl   `s` with visibility and order kept in that layout, as the Columns chooser writes them (the table is handed every column): the path a person's choice takes in the product
//                sn   `s` with no layout and no `onLayoutChange`: no handle, no draggable header, as a caller that uses none of the column features gives the table (the BEFORE's `s` on the built kit)
//                p0   the fork of the kit's DataTable the prototypes are made in, with no handle: a control for the fork
//                pa   P-A  widths are React state, one set per animation frame
//                pb   P-B  the planner runs outside React and writes the `<col>`s and the `<table>`; one commit at the end
//                pc   P-C  TanStack v9 columnSizing + columnResizing ('onChange'), the table subscribed to no state, widths in CSS variables
//                pd   P-D  only a guide line moves; one commit at the end
//                pe   P-E  the naive caller: each step is a new `columns` array (not for the identity column)
//                flags  +cv content-visibility:auto with an intrinsic size on the ROWS, +cvc on the CELLS, +sync P-A commits inside each frame
//   --column     the column CR drags: `flex` (Namespace; the default), `identity` (Name, the pinned column) or a column id
//   --cols       wide (16 columns, the table scrolls sideways; default) or narrow (5)
//   --rounds     trials per config (default 3; 1 with --smoke). A round runs every config once, in an order that rotates
//   --smoke      the same workloads, short (0.8 s of drag, 4 presses, 1.5 s of scroll), no warm-up: it proves the harness runs, it measures nothing
//   --count      the counts run: the profiling build of React and a counted page; reports React commits, rows rendered (identity cell calls) and every
//                cell's render calls for the workload. The profiling build costs time, so this run never reports a frame time
//   --drag-px --drag-ms --ops --gap-ms --scroll-ms --distance --toggle --move   the workloads' own numbers (the defaults above)
//   --net-px     where a CR drag ends, from where it began (default 0: out +400 and back, as specified, so the column ends the width it began and the commit at
//                the release changes nothing visible). `--net-px 150` ends 150 px wider: a strategy that commits once at the end then has a real width to lay out
//   --drop       CO-DRAG: end the drag at the far point instead of back at the press, so that the release drops the column and the table commits once (the drop)
//   --trace      with --count: the diagnostic page (page/trace.ts, built without minifying): every state setter called, store notification and ResizeObserver callback of the run, in
//                order, in the trial file's `trace`, beside the Profiler's commits (`commitLog`). Answers who asked for a commit; never a timing page (.dist-columns-trace)
//   --pages      name=dist[,name=dist]: more built pages to take configs from, written `config@name` (`s@before`): kits built at different times measured in the same rounds, so that what a run does to a page
//                (its load, its order, its neighbours) is shared. A page of an earlier kit is built with OV_BENCH_KIT_DIR (vite.config.ts) and is campaign 1's (its `s` is the caller's `columns` array)
//   --css        a stylesheet put into the page once it is open, before anything is measured: to find which rule a cost comes from (`--css '[data-ov-resize]{display:none}'` takes the handles out of the
//                painted table without changing what React renders)
//   --max-load   1-minute load average above which a trial waits (bounded) and is repeated (default 12; the load is recorded with every trial)
//   --cpu        CPU throttle rate (Chromium only)
//   --tag --dist --no-build   as in run.mjs; the page is built to .dist-columns-normal (.dist-columns-profiling with --count)
//   --report tag[,tag]   print the summary of runs already made, from their trial files, and stop
import { mkdirSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { parseArgs } from 'node:util';
import {
  ENGINES,
  SPARSE,
  VIEWPORT,
  buildPage,
  calibrateX,
  cdpMetrics,
  dragSchedule,
  driveMoves,
  drivePresses,
  ensureCorpus,
  environment,
  heapUsed,
  here,
  load1,
  metricsDelta,
  openPage,
  pageIdentity,
  pointerOverTable,
  pressSchedule,
  serve,
  series,
  sleep,
  wheelX,
} from './lib.mjs';

const round1 = (value) => Math.round(value * 10) / 10;

/** The median of a trial-level number across rounds (null when no trial has it). */
function median(values) {
  const sorted = values
    .filter((value) => typeof value === 'number' && Number.isFinite(value))
    .sort((a, b) => a - b);
  if (sorted.length === 0) {
    return null;
  }

  const middle = sorted.length >> 1;
  return sorted.length % 2 === 1
    ? sorted[middle]
    : round1((sorted[middle - 1] + sorted[middle]) / 2);
}

/** One line a config: the median over its rounds of each figure. Smoke and one-round runs are one trial, so these are that trial's. */
function summarize(trials, names) {
  const rows = [];
  for (const name of names) {
    const list = trials.filter((entry) => entry.config === name);
    const done = list.filter((entry) => entry.skipped === undefined);
    if (done.length === 0) {
      rows.push({ config: name, trials: list.length, skipped: list[0]?.skipped ?? 'no trial' });
      continue;
    }

    const op = (entry) => entry.ops?.pointermove ?? entry.ops?.click;
    rows.push({
      config: name,
      trials: done.length,
      opP50: median(done.map((entry) => op(entry)?.fromArrival.p50)),
      opP95: median(done.map((entry) => op(entry)?.fromArrival.p95)),
      opMax: median(done.map((entry) => op(entry)?.fromArrival.max)),
      opFromEventP95: median(done.map((entry) => op(entry)?.latency.p95)),
      releaseMax: median(done.map((entry) => entry.ops?.pointerup?.fromArrival.max)),
      followP50: median(done.map((entry) => entry.resize?.follow?.lag?.p50)),
      followP95: median(done.map((entry) => entry.resize?.follow?.lag?.p95)),
      activeIntervalP95: median(done.map((entry) => entry.frames?.active.interval.p95)),
      activeIntervalMax: median(done.map((entry) => entry.frames?.active.interval.max)),
      over20: median(done.map((entry) => entry.frames?.active.over20)),
      workP95: median(done.map((entry) => entry.frames?.active.workSummary.p95)),
      layoutMs: median(done.map((entry) => entry.cdp?.LayoutDuration)),
      styleMs: median(done.map((entry) => entry.cdp?.RecalcStyleDuration)),
      scriptMs: median(done.map((entry) => entry.cdp?.ScriptDuration)),
      layoutCount: median(done.map((entry) => entry.cdp?.LayoutCount)),
      longTasks: median(done.map((entry) => entry.longTasks?.count)),
      heapDeltaKB: median(
        done.map((entry) =>
          entry.heap === null || entry.heap === undefined
            ? null
            : Math.round(entry.heap.deltaUsed / 1024),
        ),
      ),
      commits: median(done.map((entry) => entry.counts?.commits)),
      commitsPerOp: median(done.map((entry) => entry.counts?.perOp)),
      commitsDuringDrag: median(done.map((entry) => entry.counts?.duringDrag)),
      commitsAfterRelease: median(done.map((entry) => entry.counts?.afterRelease)),
      rowsRendered: median(done.map((entry) => entry.counts?.rows)),
      cellRenders: median(done.map((entry) => entry.counts?.cells)),
    });
  }

  return rows;
}

function printSummary(rows) {
  const keys = Object.keys(rows.find((row) => row.skipped === undefined) ?? { config: 0 });
  process.stdout.write(`\n${keys.join(' | ')}\n`);
  for (const row of rows) {
    process.stdout.write(
      `${row.skipped === undefined ? keys.map((key) => row[key] ?? '-').join(' | ') : `${row.config} | ${row.skipped}`}\n`,
    );
  }
}

const { values: args } = parseArgs({
  options: {
    engine: { type: 'string' },
    workload: { type: 'string', default: 'cr0' },
    configs: { type: 'string', default: 's,p0,pa,pb,pc,pd' },
    rounds: { type: 'string' },
    column: { type: 'string', default: 'flex' },
    cols: { type: 'string', default: 'wide' },
    rows: { type: 'string', default: '5025' },
    cells: { type: 'string', default: 'real' },
    cpu: { type: 'string', default: '1' },
    smoke: { type: 'boolean', default: false },
    count: { type: 'boolean', default: false },
    'drag-px': { type: 'string' },
    'net-px': { type: 'string', default: '0' },
    drop: { type: 'boolean', default: false },
    'drag-ms': { type: 'string' },
    ops: { type: 'string' },
    'gap-ms': { type: 'string' },
    'scroll-ms': { type: 'string' },
    distance: { type: 'string' },
    toggle: { type: 'string' },
    move: { type: 'string' },
    css: { type: 'string' },
    pages: { type: 'string' },
    trace: { type: 'boolean', default: false },
    'max-load': { type: 'string', default: '12' },
    tag: { type: 'string' },
    dist: { type: 'string' },
    'no-build': { type: 'boolean', default: false },
    report: { type: 'string' },
  },
});

// `--report tag[,tag]`: print the summary of runs already made (their trial files), and stop.
if (args.report !== undefined) {
  for (const name of args.report.split(',')) {
    const directory = path.join(here, 'results', name);
    const trials = readdirSync(directory)
      .filter((file) => file.startsWith('trial-'))
      .sort()
      .map((file) => JSON.parse(readFileSync(path.join(directory, file), 'utf8')));
    process.stdout.write(`${name}: ${trials.length} trials`);
    printSummary(summarize(trials, [...new Set(trials.map((trial) => trial.config))]));
  }

  process.exit(0);
}

const engine = args.engine;
if (!(engine in ENGINES)) {
  throw new Error('--engine must be chromium or webkit');
}

const workload = args.workload;
if (!['cr0', 'cr1', 'cv', 'co', 'co-drag', 'ch'].includes(workload)) {
  throw new Error('--workload must be cr0, cr1, cv, co, co-drag or ch');
}

if (!['wide', 'narrow'].includes(args.cols)) {
  throw new Error('--cols must be wide or narrow');
}

const cpu = Number(args.cpu);
if (cpu !== 1 && engine !== 'chromium') {
  throw new Error('CPU throttling exists only in Chromium (CDP); WebKit has none');
}

const smoke = args.smoke;
const counting = args.count;
if (args.trace && !counting) {
  throw new Error("--trace is read beside the Profiler's commits: it needs --count");
}

const number = (name, full, quick) => Number(args[name] ?? (smoke ? quick : full));
const spec = {
  dragPx: number('drag-px', 400, 200),
  netPx: Number(args['net-px']),
  dragMs: number('drag-ms', 2000, 800),
  hz: 60,
  ops: number('ops', 20, 4),
  gapMs: number('gap-ms', 500, 250),
  scrollMs: number('scroll-ms', 5000, 1500),
  scrollPxPerSec: 1200,
  // The page settles (fonts, the first measures) before anything is counted or timed: the count runs wait a full second even when smoke-sized.
  idleMs: smoke && !counting ? 300 : 1000,
  settleMs: smoke ? 500 : 1000,
  warmup: !smoke,
};
const rounds = Number(args.rounds ?? (smoke ? 1 : 3));
const maxLoad = Number(args['max-load']);
const tag =
  args.tag ?? `columns-${engine}-${workload}${counting ? '-count' : ''}${smoke ? '-smoke' : ''}`;
const out = path.join(here, 'results', tag);
mkdirSync(out, { recursive: true });

const KNOWN = {
  s: { variant: 'kc' },
  sl: { variant: 'kc', via: 'layout' },
  sn: { variant: 'kc', via: 'none' },
  p0: { variant: 'pf', resize: 'none' },
  pa: { variant: 'pf', resize: 'state' },
  pb: { variant: 'pf', resize: 'dom' },
  pc: { variant: 'pf', resize: 'tanstack' },
  pd: { variant: 'pf', resize: 'end' },
  pe: { variant: 'pf', resize: 'columns' },
};
const FLAGS = { cv: { cv: 'row' }, cvc: { cv: 'cell' }, sync: { flush: 'sync' } };
const configs = args.configs.split(',').map((token) => {
  const [spec, page = ''] = token.split('@');
  const [base, ...flags] = spec.split('+');
  const known = KNOWN[base];
  if (known === undefined || flags.some((flag) => !(flag in FLAGS))) {
    throw new Error(
      `bad config ${token}: ${Object.keys(KNOWN).join(', ')} with +${Object.keys(FLAGS).join(' +')}, and @page for a page of --pages`,
    );
  }

  return { name: token, page, ...known, ...Object.assign({}, ...flags.map((flag) => FLAGS[flag])) };
});

/** The column CR drags. */
const resizeId =
  args.column === 'flex'
    ? args.cols === 'narrow'
      ? 'name'
      : 'namespace'
    : args.column === 'identity'
      ? 'name'
      : args.column;

const dist = path.resolve(
  args.dist ??
    path.join(
      here,
      args.trace
        ? '.dist-columns-trace'
        : counting
          ? '.dist-columns-profiling'
          : '.dist-columns-normal',
    ),
);
if (!args['no-build']) {
  buildPage({ react: counting ? 'profiling' : 'normal', dist, trace: args.trace });
}

const corpus = ensureCorpus();
const kit = pageIdentity(dist);
// The pages a run takes its configs from: the main one (`dist`), and any a config names with `@name`.
const pageDirs = new Map([['', dist]]);
for (const entry of (args.pages ?? '').split(',').filter((token) => token !== '')) {
  const [name, directory] = entry.split('=');
  if (name === undefined || name === '' || directory === undefined || directory === '') {
    throw new Error(`bad --pages entry ${entry}: name=dist`);
  }

  pageDirs.set(name, path.resolve(directory));
}

for (const config of configs) {
  if (!pageDirs.has(config.page)) {
    throw new Error(
      `config ${config.name} names the page ${config.page}: --pages ${config.page}=<built page>`,
    );
  }
}

const pages = Object.fromEntries(
  [...pageDirs]
    .filter(([name]) => name !== '')
    .map(([name, directory]) => [name, pageIdentity(directory)]),
);
const servers = new Map();
for (const [name, directory] of pageDirs) {
  servers.set(name, await serve(directory));
}

const pageUrl = (config) => {
  const query = new URLSearchParams({
    variant: config.variant,
    rows: args.rows,
    cells: args.cells,
    cols: args.cols,
    count: counting ? '1' : '0',
  });
  for (const key of ['resize', 'flush', 'cv', 'via']) {
    if (config[key] !== undefined) {
      query.set(key, config[key]);
    }
  }

  for (const key of ['toggle', 'move', 'distance']) {
    if (args[key] !== undefined) {
      query.set(key, args[key]);
    }
  }

  return `${servers.get(config.page).url}?${query}`;
};

/** Wait (bounded) for the machine to be quieter than `maxLoad` before a trial starts. */
async function quiet() {
  const started = load1();
  let waited = 0;
  while (load1() > maxLoad && waited < 120_000) {
    await sleep(10_000);
    waited += 10_000;
  }

  return { started, waited };
}

// ---- reading what the page recorded -------------------------------------------------------------------------------------------------

/** Statistics of the frames at these indexes (relative to the start of the recording): the interval that led into each, and its work. */
function frameStats(record, indexes) {
  const intervals = [];
  const work = [];
  for (const index of indexes) {
    const interval = record.intervals[index - 1];
    if (index >= 1 && interval !== undefined) {
      intervals.push(round1(interval));
    }

    const frameWork = record.work[index];
    if (frameWork !== undefined && Number.isFinite(frameWork)) {
      work.push(Math.round(frameWork * 100) / 100);
    }
  }

  const over = (limit) => intervals.filter((value) => value > limit).length;
  return {
    frames: indexes.length,
    interval: series(intervals),
    workSummary: series(work, 2),
    over16_7: over(16.7),
    over20: over(20),
    over33_4: over(33.4),
    intervals,
    work,
  };
}

const span = (from, to) =>
  Array.from({ length: Math.max(0, to - from + 1) }, (_, index) => from + index);

/** The frames of one run of actions: from the first that could show the first action to a few after the last one closed (a commit can land a frame or two later). */
function drawnFrames(record, ops, from, tail = 3) {
  const closed = ops.filter((op) => op.doneFrame >= 0);
  if (closed.length === 0) {
    return [];
  }

  const first = Math.min(...closed.map((op) => op.afterFrame)) - from;
  const last = Math.max(...closed.map((op) => op.doneFrame)) - from + tail;
  return span(Math.max(1, first), Math.min(record.frames - 1, last));
}

/** The frames around each action (the one that closes it, and the one after): what a sparse run of presses did to the frames, apart from the idle between them. */
function pressFrames(record, ops, from) {
  const frames = new Set();
  for (const op of ops.filter((candidate) => candidate.doneFrame >= 0)) {
    for (const index of span(op.afterFrame - from, op.doneFrame - from + 2)) {
      if (index >= 1 && index < record.frames) {
        frames.add(index);
      }
    }
  }

  return [...frames].sort((a, b) => a - b);
}

/** The frames of the horizontal scroll itself: from the first frame whose scroll position moved to the last that did. */
function scrollFrames(record) {
  let first = -1;
  let last = -1;
  const lefts = record.scrollLefts;
  for (let index = 1; index < lefts.length; index += 1) {
    if (
      lefts[index] !== lefts[index - 1] &&
      !Number.isNaN(lefts[index]) &&
      !Number.isNaN(lefts[index - 1])
    ) {
      first = first < 0 ? index : first;
      last = index;
    }
  }

  return first < 0 ? [] : span(first, last);
}

function opStats(ops) {
  const byType = {};
  for (const type of [...new Set(ops.map((op) => op.type))]) {
    const of = ops.filter((op) => op.type === type);
    const closed = of.filter((op) => op.doneFrame >= 0);
    byType[type] = {
      count: of.length,
      closed: closed.length,
      // `fromArrival`: from the page's capture listener to the macrotask after the first frame that followed. `latency`: from the event's own time (the
      // engine made it), which in Chromium (input is dispatched at the start of a frame) adds up to a frame of waiting that depends on how the input's clock
      // happens to sit against the frame's: constant within a page, different from page to page.
      latency: series(closed.map((op) => op.done - op.event)),
      fromArrival: series(closed.map((op) => op.done - op.arrival)),
    };
  }

  return byType;
}

/**
 * For each pointer move of a drag: how long until the column's drawn width had caught up with the pointer. The width samples are a
 * ResizeObserver's (one callback in the rendering step of a frame in which the header cell's width changed), so this is the time from the
 * input to the frame that SHOWED it, whenever the strategy commits (the op's own latency closes at the end of the first frame after it,
 * which is too early for a commit that React schedules after that frame). A strategy that draws nothing but a guide until the release has no widths
 * to follow: `endOnly`.
 */
function followLag(ops, samples) {
  const down = ops.find((op) => op.type === 'pointerdown');
  const moves = ops.filter((op) => op.type === 'pointermove');
  const startWidth = samples[0]?.[1];
  if (down === undefined || moves.length === 0 || startWidth === undefined) {
    return null;
  }

  const changes = samples.slice(1);
  if (changes.length <= 3) {
    return { endOnly: true, samples: samples.length };
  }

  const lags = [];
  const lagsFromEvent = [];
  let missed = 0;
  let previous = startWidth;
  for (const move of moves) {
    const wanted = startWidth + (move.x - down.x);
    const rising = wanted >= previous;
    previous = wanted;
    const seen = changes.find(
      ([time, width]) =>
        time >= move.arrival && (rising ? width >= wanted - 1 : width <= wanted + 1),
    );
    if (seen === undefined) {
      missed += 1;
    } else {
      lags.push(seen[0] - move.arrival);
      lagsFromEvent.push(seen[0] - move.event);
    }
  }

  return {
    endOnly: false,
    lag: series(lags),
    lagFromEvent: series(lagsFromEvent),
    missed,
    moves: moves.length,
    samples: samples.length,
  };
}

// ---- one trial ---------------------------------------------------------------------------------------------------------------------

const profileOf = (page) =>
  page.evaluate(() => ({
    commits: window.__bench.profile.commits,
    mount: window.__bench.profile.mount,
    update: window.__bench.profile.update,
    nested: window.__bench.profile['nested-update'],
    actualMs: window.__bench.profile.actualMs,
    rows: window.__cellCalls ?? 0,
    cells: window.__cellRenders ?? 0,
    entries: window.__bench.profile.log.length,
  }));
const profileDelta = (before, after) =>
  Object.fromEntries(
    Object.keys(after)
      .filter((key) => key !== 'entries')
      .map((key) => [key, Math.round((after[key] - before[key]) * 100) / 100]),
  );

/**
 * Which of the run's commits belong to which part of it. A drag: the commits of its steps (between the press and the release) and what came after the
 * release. Presses: the commits between one press and the next (the page settles for a moment after it opens, so a commit before the first press or after
 * the last is the page's own, not a press's); `perOp` is the median of those.
 */
function commitsAround(ops, start, total) {
  const down = ops.find((op) => op.type === 'pointerdown');
  const up = ops.find((op) => op.type === 'pointerup');
  if (down !== undefined && up !== undefined) {
    return {
      beforePress: down.commits - start,
      duringDrag: up.commits - down.commits,
      afterRelease: start + total - up.commits,
      moves: ops.filter((op) => op.type === 'pointermove').length,
    };
  }

  const between = ops.slice(1).map((op, index) => op.commits - (ops[index]?.commits ?? 0));
  return {
    ops: ops.length,
    beforeFirst: ops.length === 0 ? null : ops[0].commits - start,
    afterLast: ops.length === 0 ? null : start + total - (ops.at(-1)?.commits ?? 0),
    between,
    perOp: median(between),
  };
}

async function trial(browser, config, round, order) {
  const before = await quiet();
  const loadStart = load1();
  const { context, page, cdp, info, problems } = await openPage(browser, pageUrl(config), { cpu });
  try {
    if (args.css !== undefined) {
      await page.addStyleTag({ content: args.css });
    }

    const facts = await page.evaluate(() => window.__bench.columns?.facts() ?? null);
    const base = {
      engine,
      workload,
      cpu,
      config: config.name,
      page: config.page,
      variant: config.variant,
      resize: config.resize ?? null,
      cols: args.cols,
      cells: args.cells,
      rows: args.rows,
      count: counting,
      smoke,
      spec,
      round,
      order,
      info,
      facts,
    };
    const finish = (extra) => ({
      ...base,
      ...extra,
      load: { before: loadStart, started: before.started, waitedMs: before.waited, after: load1() },
      problems,
    });

    // The workloads that drag need a handle: the built kit and the fork without one have none.
    const isResize = workload === 'cr0' || workload === 'cr1';
    if (
      isResize &&
      (await page.evaluate((id) => window.__bench.box('handle', id), resizeId)) === null
    ) {
      return finish({ skipped: `${config.name} has no resize handle on ${resizeId}` });
    }

    // A fixed column is not the identity: the naive caller turns the dragged column into one, and the planner then pins nothing.
    if (isResize && config.resize === 'columns' && resizeId === 'name') {
      return finish({
        skipped: `${config.name} turns the dragged column into a fixed one: not for the identity column`,
      });
    }

    // CO-DRAG drags a header: only the built kit, given `onLayoutChange`, makes one draggable (its facts say so).
    const isHeaderDrag = workload === 'co-drag';
    if (isHeaderDrag && facts?.headerDrag !== true) {
      return finish({ skipped: `${config.name} has no draggable header` });
    }

    const isDrag = isResize || isHeaderDrag;

    const idle = await page.evaluate((ms) => window.__bench.idle(ms), spec.idleMs);
    await pointerOverTable(page);
    let scale = 1;
    let calibration = null;
    if (workload === 'ch') {
      calibration = await calibrateX(page);
      scale = calibration.scale;
      await pointerOverTable(page);
    }

    const sparse = workload === 'cr1';
    const types = isDrag ? ['pointerdown', 'pointermove', 'pointerup'] : ['click'];
    let widthStart = null;

    /** One run of the workload from the page as it is; `scaleBy` and `ops` shorten it for the warm-up. */
    async function perform({ dragPx, dragMs, netPx, presses, gapMs, scrollMs }) {
      if (isResize) {
        const handle = await page.evaluate((id) => window.__bench.box('handle', id), resizeId);
        await page.mouse.move(handle.x, handle.y);
        await sleep(60);
        widthStart = await page.evaluate((id) => window.__bench.headerWidth(id), resizeId);
        await page.evaluate((id) => window.__bench.watchWidth(id), resizeId);
        await page.evaluate((armed) => window.__bench.armOps(armed), types);
        await page.mouse.down();
        const drive = await driveMoves(
          page,
          dragSchedule({ fromX: handle.x, dxPx: dragPx, durationMs: dragMs, hz: spec.hz, netPx }),
          handle.y,
        );
        await page.mouse.up();
        return { drive };
      }

      if (isHeaderDrag) {
        // Press on the word of the header that moves, not on the handle at its end edge, and go on to just past the middle of the header `distance` places along: a release there is a drop after it.
        const ids = await page.evaluate(() => window.__bench.columns.ids());
        const target = ids[Math.min(ids.length - 1, ids.indexOf(facts.move) + facts.distance)];
        const grab = await page.evaluate((id) => window.__bench.box('header', id), facts.move);
        const far = await page.evaluate((id) => window.__bench.box('header', id), target);
        const pressX = grab.left + Math.min(24, grab.width / 3);
        const farX = Math.min(VIEWPORT.width - 4, far.x + 8);
        await page.mouse.move(pressX, grab.y);
        await sleep(60);
        await page.evaluate((armed) => window.__bench.armOps(armed), types);
        await page.mouse.down();
        const reach = farX - pressX;
        const drive = await driveMoves(
          page,
          dragSchedule({
            fromX: pressX,
            dxPx: reach,
            durationMs: dragMs,
            hz: spec.hz,
            netPx: args.drop ? reach : netPx,
          }),
          grab.y,
        );
        // What the page shows while the button is still down: a header lifted, the row marked as sorting, the marker of the drop in the top layer.
        const held = await page.evaluate(() => {
          const row = document.querySelector('[data-bench-scroller] thead tr');
          const lifted = row?.querySelector('[data-ov-sortable-dragging]');
          return {
            sorting: row?.hasAttribute('data-ov-sorting') ?? false,
            lifted: lifted !== null && lifted !== undefined,
            translate: lifted?.style.translate ?? null,
            marker: document.querySelector('[popover]') !== null,
          };
        });
        await page.mouse.up();
        return {
          drive,
          held,
          reorder: { id: facts.move, target, pressX, farX, reach, drop: args.drop },
        };
      }

      if (workload === 'ch') {
        await page.evaluate((armed) => window.__bench.armOps(armed), []);
        return {
          drive: await wheelX(page, {
            durationMs: scrollMs,
            range: info.scrollRangeX,
            pxPerSec: spec.scrollPxPerSec,
            scale,
          }),
        };
      }

      const control = await page.evaluate(
        (id) => window.__bench.box('control', id),
        workload === 'cv' ? 'toggle' : 'move',
      );
      await page.evaluate((armed) => window.__bench.armOps(armed), types);
      return { drive: await drivePresses(page, pressSchedule({ count: presses, gapMs }), control) };
    }

    // Warm-up: the same workload, shorter, unmeasured; then the columns as they were and a second of quiet.
    if (spec.warmup) {
      if (sparse) {
        await page.evaluate((updates) => window.__bench.startUpdates(updates), SPARSE);
      }

      await perform({
        dragPx: 200,
        dragMs: 1000,
        netPx: 0,
        presses: 4,
        gapMs: spec.gapMs,
        scrollMs: 1500,
      });
      if (sparse) {
        await page.evaluate(() => window.__bench.stopUpdates());
      }

      await page.evaluate(() => {
        window.__bench.takeOps();
        window.__bench.stopWatchWidth();
      });
      await page.evaluate(() => window.__bench.resetRows());
      await page.evaluate(() => window.__bench.resetColumns());
      await page.evaluate(() => window.__bench.resetScroll());
      await page.evaluate(() => window.__bench.resetScrollX());
      await sleep(1000);
    }

    const idsBefore = await page.evaluate(() => window.__bench.columns?.ids() ?? []);
    const headersBefore = await page.evaluate(() => window.__bench.headers());
    const metricsBefore = counting ? null : await cdpMetrics(cdp);
    const heapBefore = counting ? null : await heapUsed(cdp);
    const profileBefore = counting ? await profileOf(page) : null;
    const from = await page.evaluate(() => window.__bench.begin());
    if (sparse) {
      await page.evaluate((updates) => window.__bench.startUpdates(updates), SPARSE);
    }

    const { drive, held, reorder } = await perform({
      dragPx: spec.dragPx,
      dragMs: spec.dragMs,
      netPx: spec.netPx,
      presses: spec.ops,
      gapMs: spec.gapMs,
      scrollMs: spec.scrollMs,
    });
    // A commit that React schedules at the release lands a frame or two later, and the last frames are recorded after it.
    await sleep(spec.settleMs);
    const record = await page.evaluate((index) => window.__bench.end(index), from);
    const ops = await page.evaluate(() => window.__bench.takeOps());
    const ledger = sparse ? await page.evaluate(() => window.__bench.stopUpdates()) : null;
    const widthSamples = isResize ? await page.evaluate(() => window.__bench.stopWatchWidth()) : [];
    const metricsAfter = counting ? null : await cdpMetrics(cdp);
    const profile = counting ? profileDelta(profileBefore, await profileOf(page)) : null;
    // Each commit of the window as the Profiler saw it: [phase, actual ms, base ms]
    const commitLog = counting
      ? await page.evaluate(
          (index) => window.__bench.profile.log.slice(index),
          profileBefore.entries,
        )
      : null;
    // With --trace: everything the page recorded of who asked for what (the whole run; `t` is the page's clock, as the log's times and the ops' `arrival` are).
    const trace = args.trace ? await page.evaluate(() => window.__trace ?? null) : null;
    const heapAfter = counting ? null : await heapUsed(cdp);
    const widthEnd = isResize
      ? await page.evaluate((id) => window.__bench.headerWidth(id), resizeId)
      : null;
    const idsAfter = await page.evaluate(() => window.__bench.columns?.ids() ?? []);
    const headersAfter = await page.evaluate(() => window.__bench.headers());
    const shape = await page.evaluate(() => window.__bench.shape());
    const scrollLeftEnd = await page.evaluate(() => window.__bench.scrollLeft());

    const all = frameStats(record, span(1, record.frames - 1));
    const active = frameStats(
      record,
      workload === 'ch'
        ? scrollFrames(record)
        : isDrag
          ? drawnFrames(
              record,
              ops.filter((op) => op.type !== 'pointerdown'),
              from,
            )
          : pressFrames(record, ops, from),
    );
    const longTasks = record.longTasks.map((task) => task.duration);
    const widths = widthSamples.map(([, width]) => width);
    return finish({
      timing: !counting,
      idle: counting
        ? null
        : { intervals: series(idle.intervals.map(round1)), frames: idle.frames },
      calibration,
      drive,
      ops: opStats(ops),
      opRecords: ops.map((op) => ({
        type: op.type,
        event: op.event,
        arrival: op.arrival,
        done: op.done,
        afterFrame: op.afterFrame - from,
        doneFrame: op.doneFrame - from,
        x: op.x,
        commits: op.commits,
      })),
      frames: { recorded: record.frames, all, active },
      // The width of the dragged header cell as the engine drew it, and how far behind the pointer it was.
      resize: isResize
        ? {
            id: resizeId,
            widthStart,
            widthEnd,
            widthMin: widths.length === 0 ? null : Math.min(...widths),
            widthMax: widths.length === 0 ? null : Math.max(...widths),
            widthSamples: widthSamples.length,
            expectedPeak: widthStart === null ? null : widthStart + spec.dragPx,
            expectedEnd: widthStart === null ? null : widthStart + spec.netPx,
            follow: followLag(ops, widthSamples),
          }
        : null,
      // The header that was dragged, where the pointer went, and what the page showed while the button was still down.
      reorder: isHeaderDrag ? { ...reorder, held, positions: facts.distance } : null,
      scroll:
        workload === 'ch'
          ? {
              range: info.scrollRangeX,
              endLeft: scrollLeftEnd,
              frames: scrollFrames(record).length,
            }
          : null,
      // What the page believes is shown, and what its header cells say (the selection column's cell is empty).
      columns: { before: idsBefore, after: idsAfter, headersBefore, headersAfter },
      coverage: record.coverage,
      mounted: series(record.mounted, 0),
      longTasks: {
        count: longTasks.length,
        maxMs: longTasks.length === 0 ? 0 : round1(Math.max(...longTasks)),
        totalMs: round1(longTasks.reduce((sum, value) => sum + value, 0)),
      },
      longFrames: record.longFrames.length,
      cdp: metricsDelta(metricsBefore, metricsAfter),
      heap:
        heapBefore === null || heapAfter === null
          ? null
          : {
              before: heapBefore,
              after: heapAfter,
              deltaUsed: heapAfter.usedSize - heapBefore.usedSize,
            },
      counts:
        profile === null
          ? null
          : { ...profile, ...commitsAround(ops, profileBefore.commits, profile.commits) },
      commitLog,
      trace,
      cellCalls: record.cellCalls,
      cellRenders: record.cellRenders,
      updates: ledger,
      shape,
    });
  } finally {
    await context.close();
  }
}

// ---- the run -----------------------------------------------------------------------------------------------------------------------

const describe = (result) => {
  if (result.skipped !== undefined) {
    return `skipped: ${result.skipped}`;
  }

  const moves = result.ops?.pointermove ?? result.ops?.click;
  const parts = [];
  if (result.timing) {
    parts.push(
      `active ${result.frames.active.frames} frames p50 ${result.frames.active.interval.p50} p95 ${result.frames.active.interval.p95} max ${result.frames.active.interval.max}, >20ms ${result.frames.active.over20}, work p95 ${result.frames.active.workSummary.p95}`,
    );
    if (moves !== undefined) {
      parts.push(
        `op ${moves.closed}/${moves.count} handled-to-frame p50 ${moves.fromArrival.p50} p95 ${moves.fromArrival.p95} max ${moves.fromArrival.max} (from event p95 ${moves.latency.p95})`,
      );
    }

    const follow = result.resize?.follow;
    if (follow !== null && follow !== undefined) {
      parts.push(
        follow.endOnly
          ? 'follow: end only'
          : `follow lag p50 ${follow.lag.p50} p95 ${follow.lag.p95} missed ${follow.missed}`,
      );
    }

    if (result.resize !== null) {
      parts.push(
        `width ${result.resize.widthStart} -> ${result.resize.widthMax} -> ${result.resize.widthEnd}`,
      );
    }

    if (result.cdp !== null) {
      parts.push(
        `layout ${result.cdp.LayoutDuration}ms (${result.cdp.LayoutCount}) style ${result.cdp.RecalcStyleDuration}ms (${result.cdp.RecalcStyleCount}) script ${result.cdp.ScriptDuration}ms`,
      );
    }
  } else {
    const { counts } = result;
    parts.push(
      `commits ${counts.commits} (update ${counts.update})${counts.duringDrag === undefined ? ` per op ${counts.perOp} (before the first press ${counts.beforeFirst}, from the last press on ${counts.afterLast})` : `: during the drag ${counts.duringDrag} of ${counts.moves} moves, after the release ${counts.afterRelease}`}; rows rendered ${counts.rows}, cell renders ${counts.cells}`,
    );
  }

  // CO-DRAG: the header that was dragged, and whether the engine held it while the button was down (a run that dragged nothing would show 0 commits too).
  if (result.reorder !== null) {
    const { held, id, target, drop } = result.reorder;
    parts.push(
      `${id} dragged toward ${target}${drop ? ' and dropped' : ' and back'}; held: lifted ${held.lifted}, sorting ${held.sorting}, marker ${held.marker}, translate ${held.translate}; place ${result.columns.before.indexOf(id)} -> ${result.columns.after.indexOf(id)}`,
    );
  }

  return parts.join('; ');
};

const trials = [];
const started = new Date().toISOString();
const TRIAL_TIMEOUT_MS = 180_000;
/** A trial that never answers (a page that froze, an engine that stopped) fails after this long, and the browser is made again. */
const withTimeout = (promise, what) => {
  let timer;
  return Promise.race([
    promise,
    new Promise((_, reject) => {
      timer = setTimeout(() => {
        reject(new Error(`${what} took more than ${TRIAL_TIMEOUT_MS} ms`));
      }, TRIAL_TIMEOUT_MS);
    }),
  ]).finally(() => {
    clearTimeout(timer);
  });
};

process.stdout.write(
  `${tag}: ${rounds} rounds of ${configs.map((config) => config.name).join(' ')}, load ${load1()}\n`,
);
for (let round = 0; round < rounds; round += 1) {
  const rotation = round % configs.length;
  const order = [...configs.slice(rotation), ...configs.slice(0, rotation)];
  let browser = await ENGINES[engine].launch();
  const browserVersion = browser.version();
  for (const config of order) {
    let result;
    let attempt = 0;
    const failures = [];
    for (; attempt < 4; attempt += 1) {
      try {
        result = await withTimeout(
          trial(
            browser,
            config,
            round,
            order.map((entry) => entry.name),
          ),
          `${config.name} round ${round}`,
        );
      } catch (error) {
        // A trial that threw (a page that never showed a row, an engine that stopped answering) is repeated in a new browser, and the record says so.
        failures.push(String(error?.stack ?? error).slice(0, 600));
        result = undefined;
        await browser.close().catch(() => undefined);
        browser = await ENGINES[engine].launch();
        continue;
      }

      if (result.load.before <= maxLoad && result.load.after <= maxLoad) {
        break;
      }
    }

    if (result === undefined) {
      throw new Error(
        `${config.name} round ${round} failed ${failures.length} times: ${failures.join(' | ')}`,
      );
    }

    result.failures = failures;
    result.attempts = attempt + 1;
    result.browserVersion = browserVersion;
    trials.push(result);
    writeFileSync(
      path.join(
        out,
        `trial-r${String(round).padStart(2, '0')}-${config.name.replace(/[+@/]/g, '_')}.json`,
      ),
      JSON.stringify(result),
    );
    process.stdout.write(
      `  r${round} ${config.name.padEnd(8)} ${describe(result)}  load ${result.load.before}/${result.load.after}${result.attempts > 1 ? `  (attempt ${result.attempts})` : ''}${result.problems.length > 0 ? `  PROBLEMS ${JSON.stringify(result.problems)}` : ''}\n`,
    );
  }

  await browser.close();
}

for (const server of servers.values()) {
  await server.close();
}

const summary = summarize(
  trials,
  configs.map((config) => config.name),
);
writeFileSync(path.join(out, 'summary.json'), `${JSON.stringify(summary, null, 2)}\n`);
printSummary(summary);

writeFileSync(
  path.join(out, 'meta.json'),
  `${JSON.stringify(
    {
      tag,
      started,
      finished: new Date().toISOString(),
      command: `node bench/table/columns.mjs ${process.argv.slice(2).join(' ')}`,
      args,
      spec,
      resizeId,
      configs,
      kit,
      pages,
      corpus: corpus.sources,
      environment: environment({ [engine]: trials[0]?.browserVersion }),
      trials: trials.length,
    },
    null,
    2,
  )}\n`,
);
process.stdout.write(`${tag}: done, ${trials.length} trials in ${out}\n`);
