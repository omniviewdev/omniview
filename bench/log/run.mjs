// The timing matrix of the log bench (the rule written before any measurement; docs/ui-next/baseline/2026-11-19-log.md).
//
//   pnpm --filter @omniviewdev/kit run build                       # the page imports the BUILT kit
//   node bench/log/run.mjs --engine chromium --workload follow --configs kit:1000,control:1000,kit:10000,control:10000,kit:50000,control:50000 --rounds 10 --tag m1-chromium-follow
//   node bench/log/run.mjs --engine chromium --workload scroll --configs kit,control,kit/30 --rounds 10 --tag m1-chromium-scroll
//
// One ROUND runs every config once, in an order that rotates from round to round, so that machine drift hits every config alike: the paired trials
// of the rule. Every trial is a fresh browser context and page. The 1-minute load average is read at the start of every trial and at its end; a trial
// that started or ended above `--max-load` (default 12) is run ONCE more (the record says so, and the report counts it).
//
//   --engine     chromium | webkit
//   --workload   follow: the 100,000-line buffer is full, then the source runs at `rate` lines a second while the list follows the end (3 s warm-up, 10 s measured)
//                scroll: the full buffer, no source, the list scrolled 30 pages down by paced wheel input (60 events a second, 1,200 px/s), then the old viewer's
//                        own workload: 30 one-page jumps, 250 ms apart
//                backlog: a view of several sources that is hidden (React's `Activity`: its model lets go of the feed) while the feed is sent `--lines` lines (100,000), then shown again: the catch-up, from the frame the
//                        view comes back to the one that has read the lot (LOGS-MS S3). `--sources 100`
//                toggle: `--lines` lines (100,000) from `--sources` (100) sources are in the view, the reader has scrolled into the middle of them, and the host hides one source, then all but the one the reader's first
//                        line is of, then none, `--toggles` times (3): how long the view takes to rebuild its index (the model's own `applyFilter`) and whether the first line the reader sees is kept
//                sweep: (`--wrap`, LOGS-MS S8) `--lines` lines (100,000) of mixed length are in a wrapped list, the stage is made 10 widths in turn (wrapFigures.mjs `SWEEP_WIDTHS`), first with the reader scrolled into the middle (the line
//                        first in view must be kept) and then with the list following (the end must stay pinned): how long the layout takes to build its index again for each (p95, max), the frames over the budget
//                giant: (`--wrap`) one line of `--bytes` (1 MiB) among `--lines` (100,000) normal ones: the frames of its arrival, the mount of its row (the DOM text it holds must be bounded by the 50 rows it draws), and
//                        its expansion and cut, twice
//   --configs    comma list of `variant[:rate][/overscan]`: kit | control; rate in lines a second (follow); overscan in rows beyond the viewport (default 10).
//                The kit's overscan is a constant of its built package: another value is patched into a second build of the page (vite.config.ts).
//   --rounds     trials per config (default 10)
//   --height     the stage's height in px (default 596: 21 rows of 24 px in the list)
//   --warmup-ms, --measure-ms   3000 and 10000 (follow)
//   --tag        the output directory name under bench/log/results/
//   --sources    how many sources the feed follows (default 0: one, not listed; L2): 2 makes the kit draw its Source column and the control a plain source cell, with the names a real stream has; 20 and 100 are
//                the order cells' (LOGS-MS S3)
//   --disorder   a comma list of `jitter` and `skew`: the feed's lines reach it out of order (SyntheticFeed `jitter`: each line a delay between 0 and `--jitter-ms`, 100; `skew`: each source's clock off by up to
//                `--skew-ms`, 100) and the run reports what the ordering stage did with them besides the budgets: the most lines it held, the delay from a line's read to its release (p95), the inversions and the late
//                lines in 10,000, and the lines of one source shown in another order than it wrote them (it must be 0). It needs the tap build (below), and so do `--tap`, backlog and toggle
//   --tap        read the order figures without a disorder: the page is built with the tap (OV_BENCH_TAP in vite.config.ts), a call at the head of the model's `attach()` in the page's own copy of the built kit, so that the
//                harness can read the stage and the sink; its frames carry the cost of that call and a few array writes a line, so read the budgets of a plain run for the budgets
//   --lines, --toggles   the lines of backlog and toggle (100000) and the rounds of hide 1, hide 99, show all in a toggle trial (3)
//   --toolbar    mount the host's LogSession (the Logs tool's toolbar beside the kit's view, in the flex row the tool gives it) in the kit variant instead of the bare LogView; the control is unchanged. Tag such a run apart (--tag)
//   --wrap       mount the kit's LogView with `wrap` (the lines take the rows their characters make; at most 50 until expanded). A follow trial with it reads the time the height index spends in each frame, which needs the tap
//                build (below): its frames carry the cost of that call and of the timers around the index's calls, and the order figures are not read unless `--tap` or a disorder asks. The control and the scroll cells ignore it
//   --text       `mixed`: the feed's lines are 80 to 2,000 characters (page/mixedText.ts), the lines a wrapped list takes rows for; `normal` (default) is the feed's own, a few dozen characters
//   --tap-build  the tap build without reading anything of it: the control of a wrap cell (wrap off, the same page), whose frames carry the same call at the head of `attach()` as the wrapped cell's
//   --bytes      the length of the line of the giant cell, in characters (1048576)
//   --dist       the built page (default bench/log/.dist-matrix); a patched overscan is built beside it as <dist>-o<rows>, the tap build as <dist>-tap; --no-build reuses them
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { parseArgs } from 'node:util';
import {
  ENGINES,
  STAGE_HEIGHT,
  buildPage,
  calibrate,
  cdpMetrics,
  environment,
  here,
  load1,
  metricsDelta,
  openPage,
  pageIdentity,
  pointerOverList,
  quiet,
  scrollWindow,
  serve,
  series,
  sleep,
  wheel,
} from './lib.mjs';
import { orderMetrics } from './order.mjs';
import { SWEEP_WIDTHS, giantFigures, sweepFigures } from './wrapFigures.mjs';

const { values: args } = parseArgs({
  options: {
    engine: { type: 'string' },
    workload: { type: 'string', default: 'follow' },
    configs: { type: 'string' },
    rounds: { type: 'string', default: '10' },
    height: { type: 'string', default: String(STAGE_HEIGHT) },
    'warmup-ms': { type: 'string', default: '3000' },
    'measure-ms': { type: 'string', default: '10000' },
    'max-load': { type: 'string', default: '12' },
    cpu: { type: 'string', default: '1' },
    tag: { type: 'string' },
    sources: { type: 'string', default: '0' },
    toolbar: { type: 'boolean', default: false },
    dist: { type: 'string' },
    'no-build': { type: 'boolean', default: false },
    disorder: { type: 'string', default: '' },
    'jitter-ms': { type: 'string', default: '100' },
    'skew-ms': { type: 'string', default: '100' },
    tap: { type: 'boolean', default: false },
    lines: { type: 'string', default: '100000' },
    toggles: { type: 'string', default: '3' },
    wrap: { type: 'boolean', default: false },
    text: { type: 'string', default: 'normal' },
    'tap-build': { type: 'boolean', default: false },
    bytes: { type: 'string', default: String(2 ** 20) },
  },
});

const engine = args.engine;
if (!(engine in ENGINES)) {
  throw new Error('--engine must be chromium or webkit');
}

const workload = args.workload;
if (!['follow', 'scroll', 'backlog', 'toggle', 'sweep', 'giant'].includes(workload)) {
  throw new Error('--workload must be follow, scroll, backlog, toggle, sweep or giant');
}

const cpu = Number(args.cpu);
if (cpu !== 1 && engine !== 'chromium') {
  throw new Error('CPU throttling exists only in Chromium (CDP); WebKit has none');
}

const rounds = Number(args.rounds);
const warmupMs = Number(args['warmup-ms']);
const measureMs = Number(args['measure-ms']);
const maxLoad = Number(args['max-load']);
const height = Number(args.height);
const sources = Number(args.sources);
const toolbar = args.toolbar;
const disorder = new Set(args.disorder.split(',').filter(Boolean));
for (const kind of disorder) {
  if (kind !== 'jitter' && kind !== 'skew') {
    throw new Error(`--disorder is a comma list of jitter and skew, not ${kind}`);
  }
}

const jitterMs = disorder.has('jitter') ? Number(args['jitter-ms']) : 0;
const skewMs = disorder.has('skew') ? Number(args['skew-ms']) : 0;
/** The cells that drive the view as its host does: hide it and show it, tell it which sources to hide. */
const hosted = workload === 'backlog' || workload === 'toggle';
/** The order cells read the model the kit makes: the page is the tap build (vite.config.ts), built apart from the others. */
const orderTapped = args.tap || disorder.size > 0 || hosted;
const wrapped = args.wrap;
const text = args.text;
if (text !== 'normal' && text !== 'mixed') {
  throw new Error(`--text must be normal or mixed, not ${text}`);
}

/** The wrap cells read the layout of the model (its height index, its builds, its arrays): the same tap build. */
const layoutCell =
  wrapped && (workload === 'follow' || workload === 'sweep' || workload === 'giant');
if ((workload === 'sweep' || workload === 'giant') && !wrapped) {
  throw new Error(`the ${workload} workload is a cell of a list that wraps: --wrap`);
}

if (wrapped && toolbar) {
  throw new Error(
    "--wrap is the bare LogView's: the host's LogSession (--toolbar) does not take it",
  );
}

const tapped = orderTapped || args['tap-build'] || layoutCell;
const lines = Number(args.lines);
const toggles = Number(args.toggles);
const bytes = Number(args.bytes);
if (workload === 'giant' && lines > 100_000) {
  throw new Error(
    'the giant cell puts the line at a place of the buffer that it would lose its place in past the 100,000 lines the buffer holds: --lines at most 100000',
  );
}

if (hosted && sources < 2) {
  throw new Error(`the ${workload} workload is a log of several sources: --sources 100`);
}

const tag =
  args.tag ??
  `${engine}-${workload}${cpu === 1 ? '' : `-${cpu}x`}${sources > 0 ? `-${String(sources)}src` : ''}${disorder.size > 0 ? `-${[...disorder].join('-')}` : ''}${toolbar ? '-toolbar' : ''}${wrapped ? '-wrap' : ''}${text === 'mixed' ? '-mixed' : ''}`;
const out = path.join(here, 'results', tag);
mkdirSync(out, { recursive: true });

const configs = (args.configs ?? '')
  .split(',')
  .filter(Boolean)
  .map((token) => {
    const match = /^(kit|control)(?::(\d+))?(?:\/(\d+))?$/.exec(token);
    if (match === null) {
      throw new Error(`bad config ${token}`);
    }

    const rate = Number(match[2] ?? 0);
    if (workload === 'follow' && rate === 0) {
      throw new Error(`config ${token}: the follow workload needs a rate (kit:10000)`);
    }

    if (tapped && (match[1] !== 'kit' || Number(match[3] ?? 10) !== 10)) {
      throw new Error(
        `config ${token}: the cells that read the model (the order cells, --tap, --tap-build, --wrap's) read the model of the kit with its own overscan, so they have no control and no other overscan`,
      );
    }

    return { name: token, variant: match[1], rate, overscan: Number(match[3] ?? 10) };
  });
if (configs.length === 0) {
  throw new Error('--configs is required');
}

const baseDist = path.resolve(args.dist ?? path.join(here, '.dist-matrix'));
/** The page of a config: the kit's overscan is a property of the build; the control takes its overscan as a query parameter. */
const distOf = (config) =>
  config.variant !== 'kit'
    ? baseDist
    : tapped
      ? `${baseDist}-tap`
      : config.overscan !== 10
        ? `${baseDist}-o${config.overscan}`
        : baseDist;
if (!args['no-build']) {
  if (configs.some((config) => !tapped || config.variant !== 'kit')) {
    buildPage({ react: 'normal', dist: baseDist });
  }

  for (const rows of new Set(
    configs
      .filter((config) => config.variant === 'kit' && config.overscan !== 10)
      .map((config) => config.overscan),
  )) {
    buildPage({ react: 'normal', dist: `${baseDist}-o${rows}`, overscan: rows });
  }

  if (tapped) {
    buildPage({ react: 'normal', dist: `${baseDist}-tap`, tap: true });
  }
}

const servers = new Map();
for (const dist of new Set(configs.map(distOf))) {
  servers.set(dist, await serve(dist));
}

const pageUrl = (config) => {
  const query = new URLSearchParams({
    variant: config.variant,
    rate: String(config.rate),
    height: String(height),
    overscan: String(config.overscan),
    sources: String(sources),
    ...(toolbar ? { toolbar: '1' } : {}),
    ...(jitterMs > 0 ? { jitter: String(jitterMs) } : {}),
    ...(skewMs > 0 ? { skew: String(skewMs) } : {}),
    ...(hosted ? { host: '1' } : {}),
    ...(wrapped ? { wrap: '1' } : {}),
    ...(text === 'mixed' ? { text } : {}),
  });
  return `${servers.get(distOf(config)).url}?${query}`;
};

const histogram = (values) => {
  const out = {};
  for (const value of values) {
    out[value] = (out[value] ?? 0) + 1;
  }

  return out;
};

const round1 = (value) => Math.round(value * 10) / 10;
const sum = (values) => values.reduce((total, value) => total + value, 0);

/**
 * What an order cell needs of the page before it starts: the harness was told of the kit's model (the tap build, vite.config.ts). A page without it has nothing to read, and a cell that read nothing is an error and
 * not a clean run.
 */
async function requireModel(page) {
  const state = await page.evaluate(() => window.__bench.modelState());
  if (!state.tapped) {
    throw new Error(
      "the page did not tell of the kit's model: it is not the tap build (OV_BENCH_TAP=1, bench/log/vite.config.ts), or the head of `attach()` in the built kit is not what the patch looks for",
    );
  }

  return state;
}

/**
 * What a wrap cell needs of the page before it starts: the kit's model has a layout (the view was mounted with `wrap`) and the harness could time its height index. A page that does not say so has nothing to read, and a cell that read
 * nothing is an error and not a clean run.
 */
async function requireWrap(page) {
  const state = await page.evaluate(() => window.__bench.wrapState());
  if (!state.tapped) {
    throw new Error(
      "the page did not tell of the kit's model: it is not the tap build (OV_BENCH_TAP=1, bench/log/vite.config.ts), or the head of `attach()` in the built kit is not what the patch looks for",
    );
  }

  if (!state.wrapped) {
    throw new Error(
      "the kit's model has no layout: the view was not mounted with `wrap` (?wrap=1)",
    );
  }

  if (!state.instrumented) {
    throw new Error(
      `the layout of the kit's model could not be timed: ${state.problem ?? 'its members'} is not where the bench expects it (page/harness.ts instrumentLayout)`,
    );
  }

  return state;
}

async function followTrial(browser, config) {
  const { context, page, cdp, info, problems } = await openPage(browser, pageUrl(config), { cpu });
  try {
    if (layoutCell) {
      await requireWrap(page);
    }

    const idle = await page.evaluate(() => window.__bench.idle(1000));
    // The buffer is at its cap before anything is measured: the steady state of a long session, every new line evicting an old one.
    await page.evaluate(() => {
      window.__bench.fill(100_000);
    });
    const filled = await page.evaluate(() => window.__bench.drained());
    await sleep(1000);
    const geometry = await page.evaluate(() => window.__bench.geometry());
    await page.evaluate(() => {
      window.__bench.watchRoot();
      window.__bench.startStream();
    });
    await sleep(warmupMs);

    const metricsBefore = await cdpMetrics(cdp);
    const statsBefore = await page.evaluate(() => window.__bench.stats());
    if (orderTapped) {
      await requireModel(page);
      await page.evaluate(() => {
        window.__bench.orderBegin();
      });
    }

    const from = await page.evaluate(() => window.__bench.begin());
    await sleep(measureMs);
    const record = await page.evaluate((index) => window.__bench.end(index), from);
    const recorded = orderTapped ? await page.evaluate(() => window.__bench.orderEnd()) : undefined;
    const statsAfter = await page.evaluate(() => window.__bench.stats());
    const metricsAfter = await cdpMetrics(cdp);
    await page.evaluate(() => {
      window.__bench.stopStream();
    });
    // What the view had made of the stream: it must show the newest line and be following, and it must have caught up.
    await sleep(800);
    const final = await page.evaluate(() => window.__bench.finalState());
    const statsEnd = await page.evaluate(() => window.__bench.stats());
    const rootWrites = await page.evaluate(() => window.__bench.rootWrites());
    const shape = await page.evaluate(() => window.__bench.shape());

    const windowMs = sum(record.intervals);
    const emitted = statsAfter.received - statsBefore.received;
    const work = record.work.filter((value) => !Number.isNaN(value));
    return {
      engine,
      workload,
      cpu,
      sources,
      toolbar,
      disorder: { jitterMs, skewMs },
      tapped,
      wrap: wrapped,
      text,
      config: config.name,
      variant: config.variant,
      rate: config.rate,
      overscan: config.overscan,
      height,
      info,
      idle: { intervals: series(idle.intervals.map(round1)), frames: idle.frames },
      geometry,
      filled,
      frames: {
        window: record.frames,
        windowMs: round1(windowMs),
        intervals: record.intervals.map(round1),
        work: work.map((value) => Math.round(value * 100) / 100),
        interval: series(record.intervals.map(round1)),
        workSummary: series(work, 2),
        over20: record.intervals.filter((value) => value > 20).length,
        over33: record.intervals.filter((value) => value > 33.4).length,
      },
      rows: { ...series(record.rows, 0), histogram: histogram(record.rows) },
      commits: {
        total: record.commitsTotal,
        perSecond: round1(record.commitsTotal / (windowMs / 1000)),
        frames: record.commitsPerFrame.length,
        maxInAFrame: Math.max(...record.commitsPerFrame),
        perFrame: histogram(record.commitsPerFrame),
      },
      source: {
        requested: config.rate,
        emitted,
        perSecond: Math.round(emitted / (windowMs / 1000)),
        droppedBySource: statsAfter.dropped - statsBefore.dropped,
        heldMax: Math.max(...record.held.filter((value) => !Number.isNaN(value))),
        heldAtEnd: statsAfter.held,
        heldAfterStop: statsEnd.held,
      },
      following: { atEndSamples: record.atEndSamples, atEndTrue: record.atEndTrue, final },
      cdp: metricsDelta(metricsBefore, metricsAfter),
      heapUsedMB:
        metricsAfter === null
          ? null
          : Math.round((metricsAfter.JSHeapUsedSize / 2 ** 20) * 10) / 10,
      longTasks: record.longTasks.length,
      longTaskMaxMs:
        record.longTasks.length === 0
          ? 0
          : round1(Math.max(...record.longTasks.map((task) => task.duration))),
      longFrames: record.longFrames.length,
      rootWrites,
      shape,
      index: layoutCell ? indexFigures(record, windowMs) : undefined,
      layout: layoutCell ? await page.evaluate(() => window.__bench.wrapState()) : undefined,
      ordering: recorded === undefined ? undefined : orderMetrics(recorded),
      problems,
    };
  } finally {
    await context.close();
  }
}

async function scrollTrial(browser, config) {
  const { context, page, cdp, info, problems } = await openPage(browser, pageUrl(config), { cpu });
  try {
    const idle = await page.evaluate(() => window.__bench.idle(1000));
    await page.evaluate(() => {
      window.__bench.fill(100_000);
    });
    const filled = await page.evaluate(() => window.__bench.drained());
    await sleep(1000);
    const geometry = await page.evaluate(() => window.__bench.geometry());
    await page.evaluate(() => {
      window.__bench.sampleScroll = true;
    });
    // Leave the end (follow off) and start from the first line.
    await page.evaluate(() => window.__bench.scrollTo(0));
    await pointerOverList(page);
    const calibration = await calibrate(page);
    await pointerOverList(page);

    const pxPerSec = 1200;
    const pages = 30;
    const durationMs = Math.round(((pages * geometry.viewport) / pxPerSec) * 1000);
    // Warm-up: the same scroll for 3 s, unmeasured; back to the top and a second of quiet.
    await wheel(page, { durationMs: warmupMs, pxPerSec, scale: calibration.scale });
    await page.evaluate(() => window.__bench.scrollTo(0));
    await sleep(1000);

    await page.evaluate(() => {
      window.__bench.watchRoot();
    });
    const metricsBefore = await cdpMetrics(cdp);
    const from = await page.evaluate(() => window.__bench.begin());
    const startTop = await page.evaluate(() => window.__bench.scrollTop());
    const drive = await wheel(page, { durationMs, pxPerSec, scale: calibration.scale });
    // Two more frames' worth, so that the last wheel events have been scrolled and drawn.
    await sleep(120);
    const record = await page.evaluate((index) => window.__bench.end(index), from);
    const metricsAfter = await cdpMetrics(cdp);
    const endTop = await page.evaluate(() => window.__bench.scrollTop());
    const rootWrites = await page.evaluate(() => window.__bench.rootWrites());
    const shape = await page.evaluate(() => window.__bench.shape());

    // The old viewer's own workload: 30 one-page steps down from the top, 250 ms apart, each timed from its scroll event to the frame that shows it.
    await page.evaluate(() => window.__bench.scrollTo(0));
    await sleep(500);
    const jumps = await page.evaluate(() => window.__bench.jumps(30, 250));

    const scroll = scrollWindow(record);
    const work = scroll.work.filter((value) => !Number.isNaN(value));
    return {
      engine,
      workload,
      cpu,
      config: config.name,
      variant: config.variant,
      rate: 0,
      overscan: config.overscan,
      height,
      info,
      idle: { intervals: series(idle.intervals.map(round1)), frames: idle.frames },
      geometry,
      filled,
      calibration,
      drive: {
        requestedPx: drive.requestedPx,
        actualHz: drive.actualHz,
        lateness: drive.latenessMs,
        failures: drive.failures,
        pages,
        pxPerSec,
        durationMs,
      },
      scroll: {
        startTop,
        endTop,
        deliveredPx: endTop - startTop,
        deliveredPages: round1((endTop - startTop) / geometry.viewport),
      },
      frames: {
        window: scroll.frames,
        recorded: record.frames,
        intervals: scroll.intervals,
        work: work.map((value) => Math.round(value * 100) / 100),
        interval: series(scroll.intervals),
        workSummary: series(work, 2),
        over20: scroll.intervals.filter((value) => value > 20).length,
        over33: scroll.intervals.filter((value) => value > 33.4).length,
      },
      rows: { ...series(scroll.rows, 0), histogram: histogram(scroll.rows) },
      commits: {
        total: record.commitsTotal,
        frames: record.commitsPerFrame.length,
        maxInAFrame: Math.max(...record.commitsPerFrame),
      },
      jumps: {
        pages: jumps.samples.length,
        page: jumps.page,
        samples: jumps.samples.map((value) => Math.round(value * 100) / 100),
        summary: series(jumps.samples, 2),
        mounted: series(jumps.mounted, 0),
      },
      cdp: metricsDelta(metricsBefore, metricsAfter),
      longTasks: record.longTasks.length,
      longFrames: record.longFrames.length,
      rootWrites,
      shape,
      problems,
    };
  } finally {
    await context.close();
  }
}

/** The hidden view comes back to a feed that held 100,000 lines from 100 sources (LOGS-MS S3): the catch-up, frame by frame, and what the stage did with the lines. */
async function backlogTrial(browser, config) {
  const { context, page, cdp, info, problems } = await openPage(browser, pageUrl(config), { cpu });
  try {
    await requireModel(page);
    const idle = await page.evaluate(() => window.__bench.idle(1000));
    // The view goes behind another tab: its model lets go of the feed, which goes on holding what it is sent.
    const away = await page.evaluate(() => window.__bench.setVisible(false));
    if (away.attached) {
      throw new Error(
        'the view is still attached to the feed after it was hidden: the cell would measure a view that never left',
      );
    }

    await page.evaluate((count) => {
      window.__bench.fill(count);
    }, lines);
    const held = await page.evaluate(() => window.__bench.stats().held);
    const metricsBefore = await cdpMetrics(cdp);
    await page.evaluate(() => {
      window.__bench.orderBegin();
    });
    const from = await page.evaluate(() => window.__bench.begin());
    const back = await page.evaluate(() => window.__bench.comeBack());
    // The frames after the catch-up: the view goes on drawing what it has, and the window ends on a quiet one.
    await sleep(500);
    const record = await page.evaluate((index) => window.__bench.end(index), from);
    const recorded = await page.evaluate(() => window.__bench.orderEnd());
    const metricsAfter = await cdpMetrics(cdp);
    const strip = await page.evaluate(() => window.__bench.stripText());
    const statsEnd = await page.evaluate(() => window.__bench.stats());
    const ordering = orderMetrics(recorded);
    if (ordering.lines !== held) {
      throw new Error(
        `the stage released ${ordering.lines} of the ${held} lines the feed held: the cell lost lines`,
      );
    }

    const windowMs = sum(record.intervals);
    const work = record.work.filter((value) => !Number.isNaN(value));
    return {
      engine,
      workload,
      cpu,
      sources,
      disorder: { jitterMs, skewMs },
      tapped,
      config: config.name,
      variant: config.variant,
      height,
      lines,
      info,
      idle: { intervals: series(idle.intervals.map(round1)), frames: idle.frames },
      held,
      back: { drainMs: round1(back.drainMs), frames: back.frames },
      frames: {
        window: record.frames,
        windowMs: round1(windowMs),
        intervals: record.intervals.map(round1),
        work: work.map((value) => Math.round(value * 100) / 100),
        interval: series(record.intervals.map(round1)),
        workSummary: series(work, 2),
        over20: record.intervals.filter((value) => value > 20).length,
        over33: record.intervals.filter((value) => value > 33.4).length,
      },
      commits: {
        total: record.commitsTotal,
        frames: record.commitsPerFrame.length,
        maxInAFrame: Math.max(...record.commitsPerFrame),
      },
      ordering,
      strip,
      heldAfter: statsEnd.held,
      cdp: metricsDelta(metricsBefore, metricsAfter),
      longTasks: record.longTasks.length,
      longTaskMaxMs:
        record.longTasks.length === 0
          ? 0
          : round1(Math.max(...record.longTasks.map((task) => task.duration))),
      longFrames: record.longFrames.length,
      problems,
    };
  } finally {
    await context.close();
  }
}

/**
 * The reader's sources are hidden and shown in a log of 100,000 lines from 100 sources (LOGS-MS S3): the reader is in the middle of the log, one line first at the top of the list, and the host hides one source other
 * than that line's, then every source but that line's, then none. Each step is timed by the model's own rebuild of its index, and the first line the list shows after it is the line the reader had, or the cell fails.
 */
async function toggleTrial(browser, config) {
  const { context, page, cdp, info, problems } = await openPage(browser, pageUrl(config), { cpu });
  try {
    await requireModel(page);
    await page.evaluate((count) => {
      window.__bench.fill(count);
    }, lines);
    const filled = await page.evaluate(() => window.__bench.drained());
    // The last lines of the fill are held by the stage for 150 ms, and the view is at its end: let both be over.
    await sleep(1000);
    const geometry = await page.evaluate(() => window.__bench.geometry());
    // The reader scrolls away from the end into the middle of the log, and reads from there.
    await page.evaluate(
      (top) => window.__bench.scrollTo(top),
      Math.floor(lines / 2) * geometry.rowHeight,
    );
    await sleep(500);
    const anchor = await page.evaluate(() => window.__bench.firstVisible());
    const known = (await page.evaluate(() => window.__bench.modelState())).sources;
    if (anchor === undefined || anchor.source === '' || !known.includes(anchor.source)) {
      throw new Error(
        `the first line the list shows (${JSON.stringify(anchor)}) is of none of the ${known.length} sources the feed lists`,
      );
    }

    const other = known.find((id) => id !== anchor.source);
    const others = known.filter((id) => id !== anchor.source);
    const metricsBefore = await cdpMetrics(cdp);
    const steps = [];
    for (let round = 0; round < toggles; round += 1) {
      for (const [step, hide] of [
        ['hide 1', [other]],
        [`hide ${others.length}`, others],
        ['show all', []],
      ]) {
        const result = await page.evaluate((ids) => window.__bench.setHidden(ids), hide);
        steps.push({
          round,
          step,
          hidden: hide.length,
          rebuildMs: round1(result.rebuildMs),
          frameMaxMs: round1(result.frameMaxMs),
          first: result.first,
          kept: result.first?.n === anchor.n,
        });
      }
    }

    const metricsAfter = await cdpMetrics(cdp);
    const kinds = [...new Set(steps.map((entry) => entry.step))];
    return {
      engine,
      workload,
      cpu,
      sources,
      tapped,
      config: config.name,
      variant: config.variant,
      height,
      lines,
      toggles,
      info,
      filled,
      geometry,
      anchor,
      steps,
      rebuild: series(steps.map((entry) => entry.rebuildMs)),
      rebuildBy: Object.fromEntries(
        kinds.map((kind) => [
          kind,
          series(steps.filter((entry) => entry.step === kind).map((entry) => entry.rebuildMs)),
        ]),
      ),
      frameMax: series(steps.map((entry) => entry.frameMaxMs)),
      firstLineKept: { kept: steps.filter((entry) => entry.kept).length, of: steps.length },
      cdp: metricsDelta(metricsBefore, metricsAfter),
      problems,
    };
  } finally {
    await context.close();
  }
}

/** What the height index cost in a window of frames: the time it spent in each frame, the share of the window, and its calls. */
function indexFigures(record, windowMs) {
  return {
    frames: record.indexMs.length,
    perFrameMs: series(record.indexMs, 3),
    totalMs: Math.round(sum(record.indexMs) * 100) / 100,
    shareOfWindow: Math.round((sum(record.indexMs) / windowMs) * 100000) / 100000,
    calls: record.indexCalls,
    callsPerFrame: Math.round((record.indexCalls / Math.max(1, record.indexMs.length)) * 10) / 10,
  };
}

/**
 * The width-change sweep (LOGS-MS S8): `lines` lines of mixed length in a wrapped list, and the stage made `SWEEP_WIDTHS` wide in turn, twice: with the reader scrolled into the middle, where the line first in view must be the line they had, and
 * with the list following, where it must stay at the end. Each step is timed by the layout's own build of its index (every build of the step), and by the frames from the change to three frames after it.
 */
async function sweepTrial(browser, config) {
  const { context, page, cdp, info, problems } = await openPage(browser, pageUrl(config), { cpu });
  try {
    await requireWrap(page);
    await page.evaluate((count) => {
      window.__bench.fill(count);
    }, lines);
    const filled = await page.evaluate(() => window.__bench.drained());
    await sleep(1000);
    const geometry = await page.evaluate(() => window.__bench.geometry());
    const before = await page.evaluate(() => window.__bench.wrapState());
    const metricsBefore = await cdpMetrics(cdp);
    const steps = [];
    // The reader scrolls away from the end into the middle of the log, and reads from there.
    await page.evaluate(
      (top) => window.__bench.scrollTo(top),
      Math.floor(geometry.scrollHeight / 2),
    );
    await sleep(500);
    const anchor = await page.evaluate(() => window.__bench.firstVisible());
    const away = await page.evaluate(() => window.__bench.finalState());
    if (anchor === undefined || away.following) {
      throw new Error(
        `the reader is not scrolled back (first line ${JSON.stringify(anchor)}, following ${String(away.following)}): the cell would measure another reader`,
      );
    }

    for (const px of SWEEP_WIDTHS) {
      steps.push({
        phase: 'back',
        ...(await page.evaluate((width) => window.__bench.setWidth(width), px)),
      });
    }

    // Back to the end: the list follows it, and goes on following it through the widths.
    await page.evaluate(() => window.__bench.scrollToEnd());
    await sleep(500);
    const atEnd = await page.evaluate(() => window.__bench.finalState());
    if (!atEnd.following || !atEnd.atEnd) {
      throw new Error(
        `the list is not at its end and following it before the second half of the sweep (following ${String(atEnd.following)}, at the end ${String(atEnd.atEnd)})`,
      );
    }

    for (const px of SWEEP_WIDTHS) {
      steps.push({
        phase: 'end',
        ...(await page.evaluate((width) => window.__bench.setWidth(width), px)),
      });
    }

    const metricsAfter = await cdpMetrics(cdp);
    return {
      engine,
      workload,
      cpu,
      sources,
      tapped,
      wrap: wrapped,
      text,
      config: config.name,
      variant: config.variant,
      height,
      lines,
      widths: SWEEP_WIDTHS,
      info,
      filled,
      geometry,
      anchor: { n: anchor.n },
      before,
      steps,
      ...sweepFigures(steps, anchor.n),
      after: await page.evaluate(() => window.__bench.wrapState()),
      cdp: metricsDelta(metricsBefore, metricsAfter),
      problems,
    };
  } finally {
    await context.close();
  }
}

/**
 * One line of `--bytes` characters among normal ones (LOGS-MS S8, D11: a line shows at most 50 rows until expanded): it reaches the view as the `lines / 2`-th of `lines` lines (the frames of its arrival), the reader scrolls to it (the mount
 * of its row, and how much text the DOM holds of it), and expands it and cuts it again, twice (the click and the frames after it).
 */
async function giantTrial(browser, config) {
  const { context, page, cdp, info, problems } = await openPage(browser, pageUrl(config), { cpu });
  try {
    await requireWrap(page);
    const position = Math.floor(lines / 2);
    await page.evaluate((count) => {
      window.__bench.fill(count);
    }, position);
    await page.evaluate(() => window.__bench.drained());
    const arrival = await page.evaluate((count) => window.__bench.pushGiant(count), bytes);
    await page.evaluate(
      (count) => {
        window.__bench.fill(count);
      },
      lines - position - 1,
    );
    const filled = await page.evaluate(() => window.__bench.drained());
    await sleep(1000);
    const geometry = await page.evaluate(() => window.__bench.geometry());
    const metricsBefore = await cdpMetrics(cdp);
    const mount = await page.evaluate((place) => window.__bench.mountGiant(place), position);
    const figures = giantFigures(mount);
    if (mount.control !== 'Show more') {
      throw new Error(
        `the row of the line of ${bytes} characters is drawn with the control ${JSON.stringify(mount.control)}, and not cut with "Show more"`,
      );
    }

    const toggled = [];
    for (const expected of ['Show more', 'Show less', 'Show more', 'Show less']) {
      const result = await page.evaluate(() => window.__bench.toggleGiant());
      if (result.pressed !== expected) {
        throw new Error(
          `the control of the line of ${bytes} characters said ${JSON.stringify(result.pressed)} where ${JSON.stringify(expected)} was expected: the line did not go ${expected === 'Show more' ? 'open' : 'shut'}`,
        );
      }

      toggled.push({
        ...result,
        longTaskMaxMs: result.longTasks.length === 0 ? 0 : Math.max(...result.longTasks),
      });
    }

    const metricsAfter = await cdpMetrics(cdp);
    return {
      engine,
      workload,
      cpu,
      sources,
      tapped,
      wrap: wrapped,
      text,
      config: config.name,
      variant: config.variant,
      height,
      lines,
      bytes,
      info,
      filled,
      geometry,
      position,
      arrival: {
        ...arrival,
        longTaskMaxMs: arrival.longTasks.length === 0 ? 0 : Math.max(...arrival.longTasks),
      },
      mount: {
        ...mount,
        longTaskMaxMs: mount.longTasks.length === 0 ? 0 : Math.max(...mount.longTasks),
      },
      boundedText: figures,
      toggled,
      cdp: metricsDelta(metricsBefore, metricsAfter),
      problems,
    };
  } finally {
    await context.close();
  }
}

const trialOf = {
  follow: followTrial,
  scroll: scrollTrial,
  backlog: backlogTrial,
  toggle: toggleTrial,
  sweep: sweepTrial,
  giant: giantTrial,
};
const run = trialOf[workload];

const orderWords = (ordering) =>
  `  hold max ${ordering.heldMax}  release p95 ${ordering.releaseMs.p95} ms  inversions/10k ${ordering.inversionsPer10k}  late/10k ${ordering.lateLinesPer10k}  source order violations ${ordering.sourceOrderViolations}`;

/** What a trial says on one line, by workload: the frames of follow and scroll (follow with the order figures when the page was tapped), the catch-up of backlog, the rebuilds of toggle. */
const wordsOf = {
  follow: (result) =>
    `${frameWords(result)}${result.ordering === undefined ? '' : orderWords(result.ordering)}`,
  scroll: (result) => frameWords(result),
  backlog: (result) =>
    `held ${result.held}  drain ${result.back.drainMs} ms in ${result.back.frames} frames  frame p95 ${result.frames.interval.p95} max ${result.frames.interval.max}  work p95 ${result.frames.workSummary.p95} max ${result.frames.workSummary.max}  long tasks ${result.longTasks} (max ${result.longTaskMaxMs} ms)${orderWords(result.ordering)}`,
  toggle: (result) =>
    `rebuild p95 ${result.rebuild.p95} max ${result.rebuild.max} ms (${Object.entries(
      result.rebuildBy,
    )
      .map(([step, figures]) => `${step} ${figures.max}`)
      .join(
        ', ',
      )})  frame max ${result.frameMax.max} ms  first line kept ${result.firstLineKept.kept}/${result.firstLineKept.of}`,
  sweep: (result) =>
    `index rebuild p95 ${result.rebuild.p95} max ${result.rebuild.max} ms (scrolled back max ${result.rebuildBy.back.max}, following max ${result.rebuildBy.end.max})  frames over 20 ms ${result.frames.over20} of ${result.frames.count} (over 33 ms ${result.frames.over33}, longest ${result.frames.intervalMax} ms, work max ${result.frames.workMax} ms)  first line kept ${result.keptFirstLine.kept}/${result.keptFirstLine.of}  end pinned ${result.pinnedEnd.pinned}/${result.pinnedEnd.of}`,
  giant: (result) =>
    `arrival work max ${round1(result.arrival.workMax)} ms  mount ${round1(result.mount.toRowMs)} ms (frame work max ${round1(result.mount.workMax)}, interval max ${round1(result.mount.intervalMax)})  row text ${result.boundedText.rowTextLength} chars (limit ${result.boundedText.limit}, bounded ${String(result.boundedText.bounded)})  expand ${result.toggled
      .filter((entry) => entry.pressed === 'Show more')
      .map(
        (entry) =>
          `${round1(entry.renderedMs)} ms to render + ${round1(entry.layoutMs)} layout, frame work max ${round1(entry.workMax)}, ${entry.rowTextLength} chars`,
      )
      .join(' | ')}  cut ${result.toggled
      .filter((entry) => entry.pressed === 'Show less')
      .map(
        (entry) =>
          `${round1(entry.renderedMs)} ms to render + ${round1(entry.layoutMs)} layout, frame work max ${round1(entry.workMax)}`,
      )
      .join(' | ')}`,
};

function frameWords(result) {
  const f = result.frames;
  const index =
    result.index === undefined
      ? ''
      : `  index/frame p50 ${result.index.perFrameMs.p50} p95 ${result.index.perFrameMs.p95} max ${result.index.perFrameMs.max} ms (${round1(result.index.shareOfWindow * 100)}% of the window, ${result.index.callsPerFrame} calls/frame)`;
  return `p50 ${f.interval.p50} p95 ${f.interval.p95} max ${f.interval.max}  work p95 ${f.workSummary.p95} max ${f.workSummary.max}  rows max ${result.rows.max}${result.commits.perSecond === undefined ? '' : `  commits/s ${result.commits.perSecond}`}${index}`;
}
const trials = [];
const started = new Date().toISOString();
process.stdout.write(
  `${tag}: ${rounds} rounds of ${configs.map((config) => config.name).join(' ')}, load ${load1()}\n`,
);
for (let round = 0; round < rounds; round += 1) {
  const rotation = round % configs.length;
  const order = [...configs.slice(rotation), ...configs.slice(0, rotation)];
  const browser = await ENGINES[engine].launch();
  const browserVersion = browser.version();
  for (const config of order) {
    let result;
    let attempts = 0;
    const failures = [];
    const loads = [];
    // The trial runs once more when the machine was busier than `--max-load` at its start or its end (the rule: rerun once if high), or when it threw.
    for (; attempts < 2;) {
      attempts += 1;
      const waited = await quiet(maxLoad);
      const loadStart = load1();
      try {
        result = await run(browser, config);
      } catch (error) {
        failures.push(String(error?.message ?? error).slice(0, 300));
        result = undefined;
        loads.push({
          started: waited.started,
          waitedMs: waited.waited,
          before: loadStart,
          after: load1(),
          threw: true,
        });
        continue;
      }

      const loadEnd = load1();
      loads.push({
        started: waited.started,
        waitedMs: waited.waited,
        before: loadStart,
        after: loadEnd,
      });
      result.load = {
        before: loadStart,
        started: waited.started,
        waitedMs: waited.waited,
        after: loadEnd,
      };
      if (loadStart <= maxLoad && loadEnd <= maxLoad) {
        break;
      }
    }

    if (result === undefined) {
      throw new Error(
        `${config.name} round ${round} failed ${failures.length} times: ${failures.join(' | ')}`,
      );
    }

    result.round = round;
    result.order = order.map((entry) => entry.name);
    result.attempts = attempts;
    result.attemptLoads = loads;
    result.failures = failures;
    result.highLoad = result.load.before > maxLoad || result.load.after > maxLoad;
    result.browserVersion = browserVersion;
    trials.push(result);
    writeFileSync(
      path.join(
        out,
        `trial-r${String(round).padStart(2, '0')}-${config.name.replace(/[:/]/g, '_')}.json`,
      ),
      JSON.stringify(result),
    );
    process.stdout.write(
      `  r${round} ${config.name.padEnd(14)} ${wordsOf[workload](result)}  load ${result.load.before}/${result.load.after}${attempts > 1 ? `  (attempt ${attempts})` : ''}\n`,
    );
  }

  await browser.close();
}

for (const server of servers.values()) {
  await server.close();
}

const identities = Object.fromEntries(
  [...servers.keys()].map((dist) => [path.basename(dist), pageIdentity(dist)]),
);
writeFileSync(
  path.join(out, 'meta.json'),
  `${JSON.stringify(
    {
      tag,
      started,
      finished: new Date().toISOString(),
      command: `node bench/log/run.mjs ${process.argv.slice(2).join(' ')}`,
      args,
      configs,
      identities,
      environment: environment({ [engine]: trials[0]?.browserVersion }),
      trials: trials.length,
    },
    null,
    2,
  )}\n`,
);
process.stdout.write(`${tag}: done, ${trials.length} trials in ${out}\n`);
