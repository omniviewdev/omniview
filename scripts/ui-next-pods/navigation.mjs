// What a navigation looked like to a person, from what `navigation.recorder.js` recorded (docs/ui-next/status/FLK.md; the plan's section 4.1). Pure: frames and calls in, numbers out. No browser, no cluster, so each
// metric is a unit test with a control that fakes it (navigation.test.mjs, rule 28), and the check (`navigation.check.mjs`) only drives the page and prints.
//
// A recording holds `frames` (run-length encoded readings of the page: a record is a change, `n` is how many animation frames it lasted, `t` when it began on the page's clock), `calls`, `events` and `steps`.
// A step is one interaction: `t0` is the click (a record of the page as it was holds that time), `t1` the end of the step, `old` the heading on screen before it.

/** The page is settled when nothing it shows has changed for this long. */
export const SETTLE_MS = 500;
/** An indicator or a skeleton that is on screen for less than this is a flash. */
export const FLASH_MS = 100;

/** A frame with a heading and nothing a person can read under it: no row, no skeleton, no empty or error state, no detail. */
export const isBlank = (frame) => frame.heading !== null && frame.rows === 0 && !frame.skeleton && !frame.empty && !frame.error && !frame.detail;

/** How the page's calls are named: the last two parts of a method's path, `resource/servicewrapper.Catalog`; a bare id is looked up in `names` (`idNames`) and stays `#<id>` when it is not there. */
export function methodOf(name, names = {}) {
  if (name.startsWith('#')) {
    return names[name.slice(1)] ?? name;
  }

  return name.split('/').slice(-2).join('/');
}

/**
 * The names of the generated bindings by id: `{ '123': 'resource/servicewrapper.Catalog' }`, from the text of each binding file (`$Call.ByID(<id>, ...)` in `export function <Name>`). `files` is `[{ path, text }]`, the path as the generator wrote it
 * (the Go package's path: its last two parts and the function's name make the key of `methodOf`).
 */
export function idNames(files) {
  const names = {};
  for (const { path, text } of files) {
    const where = path.replace(/\.[jt]s$/, '').split('/').slice(-2).join('/');
    for (const part of text.split(/^export function /m).slice(1)) {
      const name = /^(\w+)/.exec(part)?.[1];
      const id = /\$Call\.ByID\((\d+)/.exec(part)?.[1];
      if (name !== undefined && id !== undefined) {
        names[id] = `${where}.${name}`;
      }
    }
  }

  return names;
}

const sum = (records, pick) => records.reduce((total, record) => total + pick(record), 0);

// A kind of indicator and what the frame says of it: its text, or null.
const INDICATORS = { chip: (frame) => frame.chip, footer: (frame) => frame.footer, pending: (frame) => frame.pending };

/** Runs of records for which `on` holds, each as `{ from, to, start, end, open }`: record indexes, when it began, and when it ended (`open` when it was still going at `until`). */
function runsOf(records, on, until) {
  const runs = [];
  let at = -1;
  records.forEach((record, index) => {
    if (on(record) && at < 0) {
      at = index;
    } else if (!on(record) && at >= 0) {
      runs.push({ from: at, to: index - 1, start: records[at].t, end: record.t, open: false });
      at = -1;
    }
  });
  if (at >= 0) {
    runs.push({ from: at, to: records.length - 1, start: records[at].t, end: until, open: true });
  }

  return runs;
}

/**
 * Per sidebar label, how many times a number went to nothing and came back; a frame with no sidebar at all says nothing, and neither does a frame of another plugin's sidebar (one that draws none of the labels
 * drawn beside this one: the page at the click of a tab of another plugin). A row of this sidebar that is gone for a frame is nothing. `before` is what each label last said before the records (a sidebar that is not
 * on screen at the click, another plugin's, and comes back with its counts blank is a blink of the counts it had).
 */
export function countBlinks(records, before = null) {
  const byLabel = {};
  const labels = new Set([...Object.keys(before ?? {}), ...records.flatMap((record) => Object.keys(record.counts ?? {}))]);
  for (const label of labels) {
    const beside = new Set(records.flatMap((record) => (record.counts && label in record.counts ? Object.keys(record.counts) : [])));
    let seen = /\d/.test(before?.[label] ?? '');
    let gone = false;
    let blinks = 0;
    for (const record of records) {
      if (record.counts === null || (!(label in record.counts) && !Object.keys(record.counts).some((other) => beside.has(other)))) {
        continue;
      }

      if (/\d/.test(record.counts[label] ?? '')) {
        if (seen && gone) {
          blinks += 1;
        }

        seen = true;
        gone = false;
      } else if (seen) {
        gone = true;
      }
    }

    if (blinks > 0) {
      byLabel[label] = blinks;
    }
  }

  return { total: sum(Object.values(byLabel), (blinks) => blinks), byLabel };
}

/**
 * The metrics of one step. `recording` is `{ frames, calls, events }`, `names` the generated bindings' names by id (`idNames`).
 * A step with no click (`t0` null) has `{ label, clicked: false }`.
 */
export function analyzeStep(step, recording, { names = {}, settleMs = SETTLE_MS, flashMs = FLASH_MS } = {}) {
  if (step.t0 === null || step.t0 === undefined) {
    return { n: step.n, label: step.label, clicked: false };
  }

  const { t0, t1 } = step;
  const records = recording.frames.filter((frame) => frame.t >= t0 && frame.t <= t1);
  const old = step.old ?? null;
  const oldSlot = step.oldSlot ?? null;
  // The new page: another heading or, for two pages of one heading (a kind in two connections), another tab's page.
  const arrived = records.findIndex((frame) => frame.heading !== null && (frame.heading !== old || (frame.slot ?? null) !== oldSlot) && (step.expect === undefined || frame.heading === step.expect));
  const rowsAt = arrived < 0 ? -1 : records.findIndex((frame, index) => index >= arrived && frame.rows > 0);
  const lastChange = records.length === 0 ? t0 : records[records.length - 1].t;
  const settled = t1 - lastChange >= settleMs;

  const before = arrived < 0 ? records : records.slice(0, arrived);
  const after = arrived < 0 ? [] : records.slice(arrived);

  const skeletons = runsOf(records, (frame) => frame.skeleton, t1);
  // A skeleton that was on screen when the click came is not one this step drew.
  const flashes = skeletons.filter((run) => run.from > 0 && !run.open && run.end - run.start < flashMs);

  const indicatorFlashes = [];
  for (const [kind, text] of Object.entries(INDICATORS)) {
    for (const run of runsOf(records, (frame) => text(frame) !== null, t1)) {
      if (run.from > 0 && !run.open && run.end - run.start < flashMs) {
        indicatorFlashes.push({ kind, text: text(records[run.from]), ms: Math.round(run.end - run.start) });
      }
    }
  }

  const end = settled ? lastChange + settleMs : t1;
  const calls = recording.calls.filter((call) => call.t >= t0 && call.t <= end);
  const byMethod = {};
  for (const call of calls) {
    const method = methodOf(call.name, names);
    byMethod[method] = (byMethod[method] ?? 0) + 1;
  }

  const events = recording.events.filter((event) => event.t >= t0 && event.t <= end);
  // What each label last said before the click, whichever sidebar said it (another plugin's sidebar between says nothing of this one's).
  const shown = {};
  for (const frame of recording.frames) {
    if (frame.t < t0) {
      Object.assign(shown, frame.counts ?? {});
    }
  }

  const blinks = countBlinks(records, shown);
  return {
    n: step.n,
    label: step.label,
    clicked: true,
    timeToTitle: arrived < 0 ? null : records[arrived].t - t0,
    timeToRows: rowsAt < 0 ? null : records[rowsAt].t - t0,
    timeToSettled: settled ? lastChange - t0 : null,
    holdFrames: sum(before.filter((frame) => frame.heading === old && (frame.slot ?? null) === oldSlot), (frame) => frame.n),
    blankFrames: sum(after.filter(isBlank), (frame) => frame.n),
    skeletonFrames: sum(records.filter((frame) => frame.skeleton), (frame) => frame.n),
    skeletonEpisodes: skeletons.length,
    skeletonFlashes: flashes.length,
    countBlinks: blinks.total,
    countBlinksByLabel: blinks.byLabel,
    indicatorFlashes: indicatorFlashes.length,
    indicatorFlashList: indicatorFlashes,
    calls: { total: calls.length, byMethod, bytesIn: sum(calls, (call) => call.resBytes ?? 0), bytesOut: sum(calls, (call) => call.reqBytes ?? 0) },
    events: { count: events.length, bytes: sum(events, (event) => event.bytes) },
    // Not budgeted: whether an empty or an error state was a fault depends on the cluster (a kind with no object is empty), which the scenario knows and this does not.
    emptyFrames: sum(after.filter((frame) => frame.empty), (frame) => frame.n),
    errorFrames: sum(after.filter((frame) => frame.error), (frame) => frame.n),
    stagedFrames: sum(records.filter((frame) => frame.staged), (frame) => frame.n),
  };
}

/** Every step of a recording, in order. */
export const analyze = (recording, options) => recording.steps.map((step) => analyzeStep(step, recording, options));

/** The number of calls of `method` (the end of its name, `Catalog`; `resource/servicewrapper.Catalog` for the host's own) in a step's metrics. */
export const callsOf = (metrics, method) => Object.entries(metrics.calls?.byMethod ?? {}).reduce((total, [name, count]) => total + (name === method || name.endsWith(`/servicewrapper.${method}`) || name.endsWith(`.${method}`) || name.endsWith(`/${method}`) ? count : 0), 0);

export function median(values) {
  const sorted = values.filter((value) => value !== null && value !== undefined && !Number.isNaN(value)).sort((a, b) => a - b);
  if (sorted.length === 0) {
    return null;
  }

  const middle = sorted.length >> 1;
  return sorted.length % 2 === 1 ? sorted[middle] : (sorted[middle - 1] + sorted[middle]) / 2;
}

const NUMERIC = ['timeToTitle', 'timeToRows', 'timeToSettled', 'holdFrames', 'blankFrames', 'skeletonFrames', 'skeletonEpisodes', 'skeletonFlashes', 'countBlinks', 'indicatorFlashes'];

/** Several runs of the same step (`runs` are `analyzeStep` results): the median of each number, the call and event counts of the median run's size, and the largest value that a budget of zero would catch. */
export function aggregate(runs) {
  const clicked = runs.filter((run) => run.clicked);
  const result = { label: runs[0]?.label ?? '', runs: runs.length, clicked: clicked.length };
  for (const key of NUMERIC) {
    result[key] = median(clicked.map((run) => run[key]));
    result[`${key}Max`] = clicked.length === 0 ? null : Math.max(...clicked.map((run) => run[key] ?? 0));
  }

  const methods = new Set(clicked.flatMap((run) => Object.keys(run.calls.byMethod)));
  result.calls = {
    total: median(clicked.map((run) => run.calls.total)),
    totalMax: clicked.length === 0 ? null : Math.max(...clicked.map((run) => run.calls.total)),
    byMethod: Object.fromEntries([...methods].map((method) => [method, median(clicked.map((run) => run.calls.byMethod[method] ?? 0))])),
    bytesIn: median(clicked.map((run) => run.calls.bytesIn)),
    bytesOut: median(clicked.map((run) => run.calls.bytesOut)),
  };
  result.events = { count: median(clicked.map((run) => run.events.count)), bytes: median(clicked.map((run) => run.events.bytes)) };
  return result;
}

const FIGURE = (value) => (value === null || value === undefined ? '-' : String(Math.round(value)));

/** The table of a scenario's aggregated steps, as Markdown. */
export function table(rows) {
  const head = ['step', 'title', 'rows', 'settled', 'hold', 'blank', 'skel fr/ep/flash', 'blinks', 'ind. flash', 'calls', 'events'];
  const lines = [`| ${head.join(' | ')} |`, `| ${head.map(() => '---').join(' | ')} |`];
  for (const row of rows) {
    lines.push(
      `| ${[
        row.label,
        FIGURE(row.timeToTitle),
        FIGURE(row.timeToRows),
        FIGURE(row.timeToSettled),
        FIGURE(row.holdFrames),
        FIGURE(row.blankFrames),
        `${FIGURE(row.skeletonFrames)}/${FIGURE(row.skeletonEpisodes)}/${FIGURE(row.skeletonFlashes)}`,
        FIGURE(row.countBlinks),
        FIGURE(row.indicatorFlashes),
        FIGURE(row.calls.total),
        FIGURE(row.events.count),
      ].join(' | ')} |`,
    );
  }

  return lines.join('\n');
}

/**
 * Where the baseline shows the signature of a root cause the plan names (section 4.1, acceptance of M0). `steps` is `{ <scenario>: [{ label, runs: [analyzeStep result] }] }`. Each entry says whether it
 * shows, with the evidence; a cause that does not show is reported as such and its root cause is downgraded in the plan.
 */
export function signatures(steps) {
  const flat = (scenario) => (steps[scenario] ?? []).flatMap((step) => step.runs.filter((run) => run.clicked).map((run) => ({ scenario, label: step.label, run })));
  const where = (items, test) => items.filter(({ run }) => test(run)).map(({ scenario, label, run }) => `${scenario} ${label} (n=${String(run.n)})`);
  const evidence = (cause, description, found) => ({ cause, description, shows: found.length > 0, evidence: [...new Set(found)].slice(0, 12) });
  const s1 = flat('S1');
  const returns = [...flat('S3'), ...flat('S4'), ...flat('S5')];
  const cold = [...flat('S10'), ...s1];
  return [
    evidence('RC1', 'a count blinks when its kind is opened (S1)', where(s1, (run) => run.countBlinks > 0)),
    evidence('RC2', 'counts blink when a page is hidden or revealed (S3, S5)', where([...flat('S3'), ...flat('S5')], (run) => run.countBlinks > 0)),
    evidence('RC3', 'a return across connections or plugins calls CheckConnection and Catalog again (S4, S5)', where([...flat('S4'), ...flat('S5')], (run) => callsOf(run, 'CheckConnection') > 0 && callsOf(run, 'Catalog') > 0)),
    evidence('RC4', 'a reveal after the linger, or after the cap, reads the collection again (S2, S3)', where([...flat('S2'), ...flat('S3')], (run) => callsOf(run, 'viewdata.Service.Open') > 0)),
    evidence('RC6', 'a revisit shows the footer refreshing (S1, S3)', where([...s1, ...flat('S3')], (run) => run.indicatorFlashList.some((flash) => flash.kind === 'footer'))),
    evidence('RC7', 'a load shows an indicator for under 100 ms (any scenario)', where([...s1, ...returns, ...cold], (run) => run.indicatorFlashes > 0 || run.skeletonFlashes > 0)),
    evidence('RC8', 'a fast load shows the new page with an empty body (S1, S10)', where(cold, (run) => run.blankFrames > 0)),
  ];
}

/** The CPU time `ps -o time` prints, `m:ss.cc`, `h:mm:ss` or `d-hh:mm:ss`, in seconds: two readings and the wall time between them make a CPU percentage. */
export function cpuSeconds(text) {
  const [days, rest] = text.includes('-') ? text.split('-') : [0, text];
  return rest.split(':').reduce((total, part) => total * 60 + Number(part), 0) + Number(days) * 86_400;
}
