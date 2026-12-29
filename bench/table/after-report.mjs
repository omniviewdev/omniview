// Markdown tables that set the AFTER runs of the column work beside their BEFORE (docs/ui-next/baseline/columns/AFTER.md). It reads the trial files the runners leave under results/<tag>/ and
// computes every figure itself, the same way for both sides: a number a trial, the median of those and the range between the smallest and the largest, and the change of the median.
//
//   node bench/table/after-report.mjs timing  [base15 after15] [--ranges]        run.mjs, S and C: the baseline's set 2 against the same runs on the page after the work
//   node bench/table/after-report.mjs counts  base-counts,base2-counts after-counts,after2-counts,after3-counts      counts.mjs: the exact counts, per engine
//   node bench/table/after-report.mjs fit     base-fit,base2-fit after-fit,after2-fit                                 fit.mjs: B5 plan time, B1 of w3.mjs with `b1`
//   node bench/table/after-report.mjs b1      base-w3,base2-w3 after-w3,after2-w3
//   node bench/table/after-report.mjs control <tag> <config> <other config>[,<other config>...]            columns.mjs --pages: kits built at different times measured in the same rounds: the figures of each
//                                                                                                            config and, round by round, what each other config costs against the first
//   node bench/table/after-report.mjs columns <before-tag|-> <after-tag> <b:cfg,a:cfg,...> [<cfg=cfg>,...]         columns.mjs: pooled actions and frames of one workload, the configs listed (b: of the BEFORE run, a: of the AFTER run), and per-trial changes of the pairs
//
// A change is `after / before - 1` of the medians of the per-trial figures; `p` is the two-sided Mann-Whitney test of the two sets of per-trial figures (normal approximation with the tie correction): a
// difference with p under 0.01 and over 15 % (the noise floor of this machine: it is shared, and a trial is a fresh browser) is a finding to explain, anything smaller is noise.
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { finiteSorted, quantileSorted } from '../app/stats.mjs';
import { readTrials } from './figures.mjs';
import { here } from './lib.mjs';

const [mode, ...rest] = process.argv.slice(2);
const flags = rest.filter((entry) => entry.startsWith('--'));
const args = rest.filter((entry) => !entry.startsWith('--'));
const ranges = flags.includes('--ranges');
const ENGINES = ['chromium', 'webkit'];

// ---- numbers ---------------------------------------------------------------------------------------------------------------------------------------

const round = (value, digits = 1) =>
  value === null || value === undefined ? null : Math.round(value * 10 ** digits) / 10 ** digits;
const mid = (values) => {
  const sorted = finiteSorted(values);
  return sorted.length === 0 ? null : quantileSorted(sorted, 0.5);
};

const erf = (x) => {
  const sign = x < 0 ? -1 : 1;
  const t = 1 / (1 + 0.3275911 * Math.abs(x));
  const poly =
    ((((1.061405429 * t - 1.453152027) * t + 1.421413741) * t - 0.284496736) * t + 0.254829592) * t;
  return sign * (1 - poly * Math.exp(-x * x));
};
const upperTail = (z) => 0.5 * (1 - erf(z / Math.SQRT2));

/** Two-sided Mann-Whitney U, normal approximation with continuity and tie corrections. Null when either side has fewer than three values. */
function mannWhitney(a, b) {
  const x = finiteSorted(a);
  const y = finiteSorted(b);
  if (x.length < 3 || y.length < 3) {
    return null;
  }

  const all = [
    ...x.map((value) => ({ value, group: 0 })),
    ...y.map((value) => ({ value, group: 1 })),
  ].sort((p, q) => p.value - q.value);
  const total = all.length;
  let rankSum = 0;
  let tieTerm = 0;
  for (let start = 0; start < total;) {
    let end = start;
    while (end + 1 < total && all[end + 1].value === all[start].value) {
      end += 1;
    }

    const size = end - start + 1;
    const rank = (start + end) / 2 + 1;
    for (let index = start; index <= end; index += 1) {
      if (all[index].group === 0) {
        rankSum += rank;
      }
    }

    tieTerm += size ** 3 - size;
    start = end + 1;
  }

  const u = rankSum - (x.length * (x.length + 1)) / 2;
  const mean = (x.length * y.length) / 2;
  const variance = ((x.length * y.length) / 12) * (total + 1 - tieTerm / (total * (total - 1)));
  if (variance === 0) {
    return 1;
  }

  return Math.min(1, 2 * upperTail((Math.abs(u - mean) - 0.5) / Math.sqrt(variance)));
}

const percentText = (p) => (p === null ? '' : p < 0.001 ? '<.001' : p.toFixed(3).replace(/^0/, ''));

/** `before -> after` as a change in percent, or the plain step when there is no ratio to take (before is 0). */
function change(before, after, digits = 1) {
  if (before === null || after === null) {
    return '-';
  }

  if (before === 0) {
    return after === 0 ? '0' : `0 -> ${round(after, digits)}`;
  }

  const percent = (after / before - 1) * 100;
  return `${percent > 0 ? '+' : ''}${round(percent, 1)}%`;
}

const fixed = (value, digits = 1) =>
  value === null || value === undefined ? '-' : String(round(value, digits));
const range = (values, digits) => {
  const sorted = finiteSorted(values);
  return sorted.length === 0
    ? ''
    : ` [${fixed(sorted[0], digits)}-${fixed(sorted.at(-1), digits)}]`;
};

// ---- the timing matrix of run.mjs ------------------------------------------------------------------------------------------------------------------

const workOf = (trial) => finiteSorted(trial.frames.work.filter((value) => value !== null));
const intervalsOf = (trial) => finiteSorted(trial.frames.intervals);
const cdp = (name) => (trial) => trial.cdp?.[name] ?? null;
const TIMING_METRICS = [
  ['rAF p50', 1, (trial) => quantileSorted(intervalsOf(trial), 0.5), false],
  ['rAF p95', 1, (trial) => quantileSorted(intervalsOf(trial), 0.95), false],
  ['rAF p99', 1, (trial) => quantileSorted(intervalsOf(trial), 0.99), false],
  ['idle rAF p95 (before the scroll)', 1, (trial) => trial.idle?.intervals?.p95 ?? null, false],
  [
    'frames >20 ms',
    0,
    (trial) => trial.frames.intervals.filter((value) => value > 20).length,
    false,
  ],
  ['work p95', 2, (trial) => quantileSorted(workOf(trial), 0.95), false],
  [
    'work mean',
    2,
    (trial) =>
      workOf(trial).reduce((total, value) => total + value, 0) / Math.max(1, workOf(trial).length),
    false,
  ],
  ['layout ms', 1, cdp('LayoutDuration'), true],
  ['style ms', 1, cdp('RecalcStyleDuration'), true],
  ['script ms', 1, cdp('ScriptDuration'), true],
  ['task ms', 1, cdp('TaskDuration'), true],
];

function timing(before, after) {
  const cells = [
    ['chromium', 'w0', 'chromium-w0', 'W0 1x'],
    ['chromium', 'w1', 'chromium-w1', 'W1 1x'],
    ['chromium', 'w1', 'chromium-w1-4x', 'W1 4x CPU'],
    ['webkit', 'w0', 'webkit-w0', 'W0 1x'],
    ['webkit', 'w1', 'webkit-w1', 'W1 1x'],
  ];
  for (const [engine, , suffix, name] of cells) {
    const was = readTrials(`${before}-${suffix}`);
    const now = readTrials(`${after}-${suffix}`);
    if (was.length === 0 || now.length === 0) {
      process.stdout.write(
        `\n(${engine} ${name}: ${was.length === 0 ? before : after}-${suffix} has no trials)\n`,
      );
      continue;
    }

    const loads = (trials) => trials.flatMap((trial) => [trial.load.before, trial.load.after]);
    process.stdout.write(
      `\n#### ${engine} ${name}: before ${before} (${was.length / 2} rounds, load ${fixed(Math.min(...loads(was)), 1)}-${fixed(Math.max(...loads(was)), 1)}, median ${fixed(mid(loads(was)), 1)}), after ${after} (${now.length / 2} rounds, load ${fixed(Math.min(...loads(now)), 1)}-${fixed(Math.max(...loads(now)), 1)}, median ${fixed(mid(loads(now)), 1)}); trials repeated: ${was.filter((trial) => trial.attempts > 1).length} before, ${now.filter((trial) => trial.attempts > 1).length} after\n\n`,
    );
    process.stdout.write(
      '| metric | S before | S after | change | p | C before | C after | change | p | S/C before | S/C after |\n|---|---|---|---|---|---|---|---|---|---|---|\n',
    );
    for (const [label, digits, read, chromiumOnly] of TIMING_METRICS) {
      if (chromiumOnly && engine !== 'chromium') {
        continue;
      }

      const row = [label];
      const medians = {};
      for (const config of ['s', 'c']) {
        const x = was.filter((trial) => trial.config === config).map(read);
        const y = now.filter((trial) => trial.config === config).map(read);
        medians[config] = [mid(x), mid(y)];
        row.push(
          `${fixed(mid(x), digits)}${ranges ? range(x, digits) : ''}`,
          `${fixed(mid(y), digits)}${ranges ? range(y, digits) : ''}`,
          change(mid(x), mid(y), digits),
          percentText(mannWhitney(x, y)),
        );
      }

      const sc = (index) =>
        medians.s[index] === null || medians.c[index] === null || medians.c[index] === 0
          ? '-'
          : fixed(medians.s[index] / medians.c[index], 2);
      row.push(sc(0), sc(1));
      process.stdout.write(`| ${row.join(' | ')} |\n`);
    }

    const loadMax = (trials, config) =>
      fixed(
        Math.max(
          ...trials
            .filter((trial) => trial.config === config)
            .flatMap((trial) => [trial.load.before, trial.load.after]),
        ),
        1,
      );
    process.stdout.write(
      `| load max in a trial | ${loadMax(was, 's')} | ${loadMax(now, 's')} | | | ${loadMax(was, 'c')} | ${loadMax(now, 'c')} | | | | |\n`,
    );
  }
}

// ---- counts.mjs, fit.mjs, w3.mjs -------------------------------------------------------------------------------------------------------------------

const readJson = (tag, file) => {
  const full = path.join(here, 'results', tag, file);
  return existsSync(full) ? JSON.parse(readFileSync(full, 'utf8')) : null;
};
const list = (text) => text.split(',').filter((entry) => entry !== '');

function counts(beforeTags, afterTags) {
  for (const engine of ENGINES) {
    const runs = [
      ...list(beforeTags).map((tag) => ['before', tag]),
      ...list(afterTags).map((tag) => ['after', tag]),
    ]
      .map(([side, tag]) => ({ side, tag, data: readJson(`${tag}-${engine}`, 'counts.json') }))
      .filter((run) => run.data !== null);
    if (runs.length === 0) {
      continue;
    }

    process.stdout.write(
      `\n#### counts, ${engine}\n\n| quantity | ${runs.map((run) => `${run.side} ${run.tag}`).join(' | ')} |\n|---|${runs.map(() => '---').join('|')}|\n`,
    );
    const at = (run, rows) => run.data.results.find((entry) => entry.rows === rows);
    const pair = (value) =>
      value === null || value === undefined
        ? '-'
        : `${value.commits} commit${value.commits === 1 ? '' : 's'}, ${value.rowsRendered} row${value.rowsRendered === 1 ? '' : 's'}`;
    const quantities = [];
    for (const rows of ['25', '1025', '5025']) {
      quantities.push(
        [
          `elements per mounted row, ${rows} rows`,
          (run) => JSON.stringify(at(run, rows)?.shape.elementsPerRow),
        ],
        [`mounted rows, ${rows} rows`, (run) => at(run, rows)?.shape.mountedRows],
        [
          `elements in the document, ${rows} rows`,
          (run) => at(run, rows)?.shape.elementsInDocument,
        ],
        [`patch to a row in view, ${rows} rows`, (run) => pair(at(run, rows)?.patchInView)],
        [`patch to a row out of view, ${rows} rows`, (run) => pair(at(run, rows)?.patchOutOfView)],
        [`render of the parent, ${rows} rows`, (run) => pair(at(run, rows)?.parentRender)],
        [`click on one checkbox, ${rows} rows`, (run) => pair(at(run, rows)?.selectionClick)],
        [`hover over rows, ${rows} rows`, (run) => pair(at(run, rows)?.hover)],
        [
          `10 s of sparse updates, commits and rows an event, ${rows} rows`,
          (run) =>
            `${round(at(run, rows)?.live.commitsPerUpdate, 2)} / ${round(at(run, rows)?.live.rowsRenderedPerUpdate, 2)}`,
        ],
        [
          `addEventListener calls (after mount, scroll, sort, click), ${rows} rows`,
          (run) => at(run, rows)?.afterInteractions.adds,
        ],
        [`writes to html and body, ${rows} rows`, (run) => at(run, rows)?.rootWrites.length],
      );
    }

    for (const [label, read] of quantities) {
      process.stdout.write(
        `| ${label} | ${runs.map((run) => String(read(run) ?? '-')).join(' | ')} |\n`,
      );
    }
  }
}

function fit(beforeTags, afterTags) {
  for (const engine of ENGINES) {
    const runs = [
      ...list(beforeTags).map((tag) => ['before', tag]),
      ...list(afterTags).map((tag) => ['after', tag]),
    ]
      .map(([side, tag]) => ({ side, tag, data: readJson(`${tag}-${engine}`, 'fit.json') }))
      .filter((run) => run.data !== null);
    if (runs.length === 0) {
      continue;
    }

    process.stdout.write(
      `\n#### B5, ${engine}: plan time of 5,025 rows by 12 columns, ms (cold: a fresh measurer, 30 reps in one page)\n\n| dataset | ${runs.map((run) => `${run.side} ${run.tag}: cold p50 / p95 (rep 1; steady p50 / p95)`).join(' | ')} |\n|---|${runs.map(() => '---').join('|')}|\n`,
    );
    for (const dataset of ['5025', 'tail-5025', '1025', '25']) {
      const cells = runs.map((run) => {
        const entry = run.data.fit.find((candidate) => candidate.dataset === dataset);
        if (entry === undefined) {
          return '-';
        }

        const cold = `${fixed(entry.planMs.cold.p50, 2)} / ${fixed(entry.planMs.cold.p95, 2)}`;
        return entry.planMsSteady === undefined
          ? cold
          : `${cold} (${fixed(entry.rep1Ms, 1)}; ${fixed(entry.planMsSteady.p50, 2)} / ${fixed(entry.planMsSteady.p95, 2)})`;
      });
      process.stdout.write(`| ${dataset} | ${cells.join(' | ')} |\n`);
    }

    process.stdout.write(
      `\n| quantity | ${runs.map((run) => `${run.side} ${run.tag}`).join(' | ')} |\n|---|${runs.map(() => '---').join('|')}|\n`,
    );
    const quantities = [];
    for (const dataset of ['5025', 'tail-5025']) {
      quantities.push(
        [
          `warm plan p50, ${dataset}`,
          (run) =>
            fixed(run.data.fit.find((entry) => entry.dataset === dataset)?.planMs.warm.p50, 2),
        ],
        [
          `data change p50, ${dataset}`,
          (run) =>
            fixed(
              run.data.fit.find((entry) => entry.dataset === dataset)?.planMs.dataChange.p50,
              2,
            ),
        ],
        [
          `sampled text widths against the DOM oracle, worst px, ${dataset}`,
          (run) =>
            String(
              Math.max(
                ...(run.data.fit
                  .find((entry) => entry.dataset === dataset)
                  ?.sampleVsOracle.map((column) => Math.abs(column.textDiff)) ?? [0]),
              ),
            ),
        ],
        [
          `plan width against the oracle's, worst px, ${dataset}`,
          (run) =>
            String(
              Math.max(
                ...(run.data.fit
                  .find((entry) => entry.dataset === dataset)
                  ?.plans.flatMap((plan) => plan.diff.map(Math.abs)) ?? [0]),
              ),
            ),
        ],
        [
          `width changes in a scroll sweep of the real table (201 positions), ${dataset}`,
          (run) =>
            String(run.data.table.find((entry) => entry.rows === dataset)?.changesDuringSweep),
        ],
        [
          `width changed by a wheel, ${dataset}`,
          (run) => String(run.data.table.find((entry) => entry.rows === dataset)?.changedByWheel),
        ],
      );
    }

    for (const [label, read] of quantities) {
      process.stdout.write(`| ${label} | ${runs.map((run) => read(run)).join(' | ')} |\n`);
    }
  }
}

function b1(beforeTags, afterTags) {
  process.stdout.write(
    '\n#### B1: bulk re-mount of a 60-row window, ms (150 runs: 30 jumps by 5 pages; budget p50 at most 16.7, p95 at most 33.4)\n\n| engine | run | p50 | p95 | max | page p50s | load |\n|---|---|---|---|---|---|---|\n',
  );
  for (const engine of ENGINES) {
    for (const [side, tag] of [
      ...list(beforeTags).map((entry) => ['before', entry]),
      ...list(afterTags).map((entry) => ['after', entry]),
    ]) {
      const data = readJson(`${tag}-${engine}`, 'w3.json');
      if (data === null) {
        continue;
      }

      const summary = data.summary.s.b1;
      const loads = data.b1.map((entry) => entry.load);
      process.stdout.write(
        `| ${engine} | ${side} ${tag} | ${fixed(summary.p50)} | ${fixed(summary.p95)} | ${fixed(summary.max)} | ${data.summary.s.b1Pages.map((page) => fixed(page.p50)).join(', ')} | ${fixed(Math.min(...loads), 1)}-${fixed(Math.max(...loads), 1)} |\n`,
      );
    }
  }
}

// ---- the column workloads --------------------------------------------------------------------------------------------------------------------------

/** What `columns.mjs` left of one run: its trials. */
function readColumns(tag) {
  const directory = path.join(here, 'results', tag);
  if (!existsSync(directory)) {
    return [];
  }

  return readdirSync(directory)
    .filter((file) => file.startsWith('trial-'))
    .sort()
    .map((file) => JSON.parse(readFileSync(path.join(directory, file), 'utf8')));
}

/** The figures of one config of one run: pooled over every action and frame of every round, or one number a round (`trial`: the median of those). */
function columnFigures(trials) {
  const done = trials.filter((trial) => trial.skipped === undefined);
  if (done.length === 0) {
    return null;
  }

  const kind =
    done.some((trial) => trial.resize !== null && trial.resize !== undefined) ||
    done.some((trial) => trial.reorder !== null && trial.reorder !== undefined)
      ? 'pointermove'
      : 'click';
  const acted = done.some((trial) => Object.keys(trial.ops ?? {}).length > 0);
  const handled = done.flatMap((trial) =>
    (trial.opRecords ?? [])
      .filter((op) => op.type === kind && op.doneFrame >= 0)
      .map((op) => op.done - op.arrival),
  );
  const intervals = done.flatMap((trial) => trial.frames.active.intervals);
  const work = done.flatMap((trial) => trial.frames.active.work);
  const pooled = (values, p) => quantileSorted(finiteSorted(values), p);
  const ops = acted
    ? done
        .map(
          (trial) => Object.values(trial.opRecords ?? []).filter((op) => op.type === kind).length,
        )
        .reduce((total, value) => Math.max(total, value), 0)
    : 0;
  return {
    trials: done.length,
    handled:
      acted && handled.length > 0
        ? [pooled(handled, 0.5), pooled(handled, 0.95), pooled(handled, 0.99), pooled(handled, 1)]
        : null,
    followP50: mid(done.map((trial) => trial.resize?.follow?.lag?.p50)),
    followP95: mid(done.map((trial) => trial.resize?.follow?.lag?.p95)),
    releaseMax: mid(done.map((trial) => trial.ops?.pointerup?.fromArrival.max)),
    frames: intervals.length,
    intervalP50: pooled(intervals, 0.5),
    intervalP95: pooled(intervals, 0.95),
    intervalP99: pooled(intervals, 0.99),
    intervalMax: pooled(intervals, 1),
    over20:
      intervals.length === 0
        ? null
        : (100 * intervals.filter((value) => value > 20).length) / intervals.length,
    workP95: pooled(work, 0.95),
    workP99: pooled(work, 0.99),
    layoutMs: mid(done.map(cdp('LayoutDuration'))),
    styleMs: mid(done.map(cdp('RecalcStyleDuration'))),
    scriptMs: mid(done.map(cdp('ScriptDuration'))),
    layouts: mid(done.map(cdp('LayoutCount'))),
    styles: mid(done.map(cdp('RecalcStyleCount'))),
    longTasks: mid(done.map((trial) => trial.longTasks?.count)),
    heapKB: mid(
      done.map((trial) =>
        trial.heap === null || trial.heap === undefined ? null : trial.heap.deltaUsed / 1024,
      ),
    ),
    commits: mid(done.map((trial) => trial.counts?.commits)),
    duringDrag: mid(done.map((trial) => trial.counts?.duringDrag)),
    afterRelease: mid(done.map((trial) => trial.counts?.afterRelease)),
    perOp: mid(done.map((trial) => trial.counts?.perOp)),
    rows: mid(done.map((trial) => trial.counts?.rows)),
    cells: mid(done.map((trial) => trial.counts?.cells)),
    ops,
    perTrial: {
      handledP95: done.map((trial) =>
        quantileSorted(
          finiteSorted(
            (trial.opRecords ?? [])
              .filter((op) => op.type === kind && op.doneFrame >= 0)
              .map((op) => op.done - op.arrival),
          ),
          0.95,
        ),
      ),
      workP95: done.map((trial) => quantileSorted(finiteSorted(trial.frames.active.work), 0.95)),
      over20: done.map((trial) => trial.frames.active.over20),
      scriptMs: done.map(cdp('ScriptDuration')),
      styleMs: done.map(cdp('RecalcStyleDuration')),
      layoutMs: done.map(cdp('LayoutDuration')),
    },
  };
}

/**
 * One table for one workload of the column bench, before and after: `rows` is a comma list of `b:<config>` (a config of the BEFORE run) and `a:<config>` (of the AFTER run), in the order they are printed;
 * `pairs` is a comma list of `<before config>=<after config>`, for the table of per-trial changes under it.
 */
function columns(beforeTag, afterTag, rows, pairs) {
  const before = beforeTag === '-' ? [] : readColumns(beforeTag);
  const after = readColumns(afterTag);
  const loads = (trials) =>
    trials
      .flatMap((trial) => [trial.load?.before, trial.load?.after])
      .filter((value) => typeof value === 'number');
  const loadText = (trials) =>
    loads(trials).length === 0
      ? ''
      : `load ${fixed(Math.min(...loads(trials)), 1)}-${fixed(Math.max(...loads(trials)), 1)}, median ${fixed(mid(loads(trials)), 1)}`;
  process.stdout.write(
    `\n#### ${afterTag} against ${beforeTag}\n\nbefore: ${before.length} trials (${loadText(before)}); after: ${after.length} trials (${loadText(after)}).\n\n`,
  );
  const counting =
    after.some((trial) => trial.count === true) || before.some((trial) => trial.count === true);
  const chromium = [...before, ...after].some(
    (trial) => trial.cdp !== null && trial.cdp !== undefined,
  );
  const header = counting
    ? [
        'run',
        'config',
        'trials',
        'commits',
        'during the drag',
        'after the release',
        'per press',
        'rows rendered',
        'cell renders',
      ]
    : [
        'run',
        'config',
        'trials',
        'handled-to-frame p50',
        'p95',
        'p99',
        'max',
        'follow p50',
        'follow p95',
        'frames',
        'interval p99',
        'max',
        'over 20 ms %',
        'work p95',
        'p99',
        ...(chromium ? ['layout ms', 'style ms', 'script ms', 'long tasks', 'heap KB'] : []),
      ];
  process.stdout.write(`| ${header.join(' | ')} |\n|${header.map(() => '---').join('|')}|\n`);
  for (const entry of rows) {
    const [side, config] = entry.split(':');
    const trials = (side === 'b' ? before : after).filter((trial) => trial.config === config);
    const figures = columnFigures(trials);
    const label = side === 'b' ? 'before' : 'after';
    if (figures === null) {
      process.stdout.write(
        `| ${label} | ${config} | ${trials.find((trial) => trial.skipped !== undefined)?.skipped ?? 'no trial'} |${' |'.repeat(header.length - 3)}\n`,
      );
      continue;
    }

    const cells = counting
      ? [
          figures.trials,
          figures.commits,
          figures.duringDrag,
          figures.afterRelease,
          figures.perOp,
          figures.rows,
          figures.cells,
        ].map((value) => (value === null || value === undefined ? '-' : String(value)))
      : [
          String(figures.trials),
          ...(figures.handled === null
            ? ['-', '-', '-', '-']
            : figures.handled.map((value) => fixed(value))),
          fixed(figures.followP50),
          fixed(figures.followP95),
          String(figures.frames),
          fixed(figures.intervalP99),
          fixed(figures.intervalMax),
          fixed(figures.over20, 2),
          fixed(figures.workP95, 2),
          fixed(figures.workP99, 2),
          ...(chromium
            ? [
                fixed(figures.layoutMs),
                fixed(figures.styleMs),
                fixed(figures.scriptMs),
                fixed(figures.longTasks, 0),
                fixed(figures.heapKB, 0),
              ]
            : []),
        ];
    process.stdout.write(`| ${label} | ${config} | ${cells.join(' | ')} |\n`);
  }

  if (!counting && pairs.length > 0) {
    process.stdout.write(
      '\nper-trial changes, before -> after (the median of one number a trial; p is Mann-Whitney):\n\n| pair | work p95 | frames >20 ms | script ms | style ms | layout ms |\n|---|---|---|---|---|---|\n',
    );
    for (const [was, now] of pairs) {
      const x = columnFigures(before.filter((trial) => trial.config === was));
      const y = columnFigures(after.filter((trial) => trial.config === now));
      if (x === null || y === null) {
        continue;
      }

      const cell = (key) =>
        `${change(mid(x.perTrial[key]), mid(y.perTrial[key]))} (${percentText(mannWhitney(x.perTrial[key], y.perTrial[key]))})`;
      process.stdout.write(
        `| ${was} -> ${now} | ${cell('workP95')} | ${cell('over20')} | ${cell('scriptMs')} | ${cell('styleMs')} | ${cell('layoutMs')} |\n`,
      );
    }
  }
}

/**
 * The control of a run that has two kits in it: the figures of every config as `columns` gives them, and then, for each config against the first, the change round by round (both ran in the same browser, one
 * after the other, in an order that rotates): the median of the per-round changes with their range, how many rounds went up, and the Mann-Whitney p of the two sets of per-trial figures.
 */
function control(tag, baseline, others) {
  columns(
    '-',
    tag,
    [baseline, ...others].map((config) => `a:${config}`),
    [],
  );
  const trials = readColumns(tag).filter((trial) => trial.skipped === undefined);
  const chromium = trials.some((trial) => trial.cdp !== null && trial.cdp !== undefined);
  const metrics = [
    [
      'handled p50',
      (trial) =>
        mid(trial.opRecords.filter((op) => op.doneFrame >= 0).map((op) => op.done - op.arrival)),
      1,
    ],
    ['work p95', (trial) => quantileSorted(finiteSorted(trial.frames.active.work), 0.95), 2],
    ...(chromium
      ? [
          ['layout ms', cdp('LayoutDuration'), 1],
          ['style ms', cdp('RecalcStyleDuration'), 1],
          ['script ms', cdp('ScriptDuration'), 1],
        ]
      : []),
  ];
  const byRound = (config) =>
    new Map(trials.filter((trial) => trial.config === config).map((trial) => [trial.round, trial]));
  const base = byRound(baseline);
  process.stdout.write(
    `\nround by round against ${baseline} (the same browser, the rotation of the order in \`order\`): the median change of the per-round ratios [smallest, largest], rounds up/rounds, Mann-Whitney p of the per-trial figures\n\n| config | ${metrics.map(([name]) => name).join(' | ')} |\n|---|${metrics.map(() => '---').join('|')}|\n`,
  );
  for (const config of others) {
    const other = byRound(config);
    const cells = metrics.map(([, read]) => {
      const rounds = [...base.keys()].filter((round) => other.has(round));
      const ratios = rounds
        .map((round) => read(other.get(round)) / read(base.get(round)) - 1)
        .filter(Number.isFinite);
      const x = rounds.map((round) => read(base.get(round)));
      const y = rounds.map((round) => read(other.get(round)));
      const sorted = finiteSorted(ratios);
      const percent = (value) => `${value > 0 ? '+' : ''}${round(value * 100, 1)}%`;
      return `${percent(quantileSorted(sorted, 0.5))} [${percent(sorted[0])}, ${percent(sorted.at(-1))}], ${ratios.filter((value) => value > 0).length}/${ratios.length}, p ${percentText(mannWhitney(x, y))}`;
    });
    process.stdout.write(`| ${config} | ${cells.join(' | ')} |\n`);
  }
}

switch (mode) {
  case 'control':
    control(
      args[0],
      args[1],
      (args[2] ?? '').split(',').filter((entry) => entry !== ''),
    );
    break;
  case 'timing':
    timing(args[0] ?? 'base15', args[1] ?? 'after15');
    break;
  case 'counts':
    counts(
      args[0] ?? 'base-counts,base2-counts',
      args[1] ?? 'after-counts,after2-counts,after3-counts',
    );
    break;
  case 'fit':
    fit(args[0] ?? 'base-fit,base2-fit', args[1] ?? 'after-fit,after2-fit');
    break;
  case 'b1':
    b1(args[0] ?? 'base-w3,base2-w3', args[1] ?? 'after-w3,after2-w3');
    break;
  case 'columns':
    columns(
      args[0],
      args[1],
      (args[2] ?? 'a:s').split(','),
      (args[3] ?? '')
        .split(',')
        .filter((entry) => entry !== '')
        .map((entry) => entry.split('=')),
    );
    break;
  default:
    throw new Error('usage: after-report.mjs timing|counts|fit|b1|columns|control ...');
}
