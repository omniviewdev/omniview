#!/usr/bin/env node
// The phases of one capture of pods.wkperf.js: the window of each in the WebKit Timeline (seconds from the start of the recording, the flags of `wkperf analyze --from --to` and of
// `wkperf query window`) beside the numbers the page took itself (the `ntc.<phase>.stats` marks of events.ndjson).
//
//   node bench/table/native/phases.mjs <capture-dir>             a table of the phases
//   node bench/table/native/phases.mjs <capture-dir> --metrics   also the Timeline's own numbers of each window (composite cadence, where the frame time goes, layout and paint)
//   node bench/table/native/phases.mjs <capture-dir> --analyze   also `wkperf analyze --brief` of each window, into <capture-dir>/phase-<name>.txt
//   node bench/table/native/phases.mjs <capture-dir> --json
//
// The windows are the recording's `console-profile-recorded` markers: the script brackets each phase in console.profile/profileEnd, which the Timeline keeps as an interval marker.
// Function-level evidence (the sampled stacks) is not available per window: WebKit's samples carry no clock the recording can place, so wkperf reports them "untimed" and leaves them
// out of any window. Take hot functions from the whole recording (`wkperf analyze webkit.json`), and what each phase did from its window.
import { execFileSync } from 'node:child_process';
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';

const [capture, ...flags] = process.argv.slice(2);
if (!capture) {
  console.error('usage: phases.mjs <capture-dir> [--analyze] [--json]');
  process.exit(2);
}

const tools = process.env.NTC_TOOLS ?? '/tmp/perf-tools/bin';
const recording = JSON.parse(readFileSync(path.join(capture, 'webkit.json'), 'utf8'));
const body = recording.recording ?? recording;
const origin = body.startTime;
const windows = body.markers
  .filter(
    (marker) =>
      marker.type === 'console-profile-recorded' &&
      typeof marker.details?.title === 'string' &&
      marker.details.title.startsWith('ntc.'),
  )
  .map((marker) => ({
    phase: marker.details.title.slice(4),
    from: marker.time - origin,
    to: marker.details.endTime - origin,
  }));

const stats = new Map();
for (const line of readFileSync(path.join(capture, 'events.ndjson'), 'utf8').split('\n')) {
  if (!line.startsWith('{"') || !line.includes('"stage":"ntc.')) {
    continue;
  }

  const row = JSON.parse(line);
  stats.set(row.stage, row.detail ?? {});
}

// The keys of `wkperf query metrics` worth a column: how often the page composited and how evenly, where the active frame time went, how long styles, paint and composite took.
const metricKeys = [
  'cadence.composite.count',
  'cadence.composite.p50_ms',
  'cadence.composite.p95_ms',
  'cadence.composite.max_ms',
  'cadence.composite.missed_vsync_ratio',
  'breakdown.Script.pct',
  'breakdown.Style.pct',
  'breakdown.Layout.pct',
  'breakdown.Paint.pct',
  'breakdown.Composite.pct',
  'breakdown.Idle.pct',
  'layout.recalculate-styles.count',
  'layout.recalculate-styles.p95_ms',
  'layout.paint.count',
  'layout.paint.p95_ms',
  'layout.forced-layout.count',
  'layout.forced-layout.total_ms',
  'paint.records.tiny',
  'paint.records.rest',
  'script.animation-frame-fired.count',
  'script.animation-frame-fired.p95_ms',
  'cpu.main.mean_pct',
];
// What the Timeline's metrics do not split: how many of a window's paint records took under 10 us (a layer that paints nothing: the export has no rect and no layer to name it by) and how many took longer.
// The records are on the clock of the markers, not relative to the recording's start.
const TINY_MS = 0.01;
const paintRecords = body.records.filter(
  (record) => record.type === 'timeline-record-type-layout' && record.eventType === 'paint',
);
const paintsOf = (row) => {
  const inside = paintRecords.filter(
    (record) => record.startTime >= row.from + origin && record.startTime <= row.to + origin,
  );
  const tiny = inside.filter(
    (record) => (record.endTime - record.startTime) * 1000 < TINY_MS,
  ).length;
  return { 'paint.records.tiny': tiny, 'paint.records.rest': inside.length - tiny };
};
const metricsOf = (row) => {
  // The default byte limit of a query (128 KiB) cuts the alphabetical list of keys short of `script.*` in a busy window: ask for the most it allows.
  const out = execFileSync(
    path.join(tools, 'wkperf'),
    [
      'query',
      path.join(capture, 'webkit.json'),
      'metrics',
      '--from',
      String(row.from),
      '--to',
      String(row.to),
      '--format',
      'json',
      '--limit',
      '1000',
      '--max-bytes',
      '4194304',
    ],
    { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'], maxBuffer: 16 << 20 },
  );
  const byKey = new Map(JSON.parse(out).rows.map((entry) => [entry.key, entry.value]));
  return {
    ...Object.fromEntries(
      metricKeys
        .filter((key) => byKey.has(key))
        .map((key) => [key, Math.round(byKey.get(key) * 100) / 100]),
    ),
    ...paintsOf(row),
  };
};
const rows = windows.map((window) => ({
  ...window,
  seconds: window.to - window.from,
  page: stats.get(`ntc.${window.phase}.stats`) ?? {},
  ...(flags.includes('--metrics') ? { timeline: metricsOf(window) } : {}),
}));
if (flags.includes('--json')) {
  console.log(
    JSON.stringify(
      { ready: stats.get('ntc.prelude.ready'), done: stats.get('ntc.done'), phases: rows },
      null,
      2,
    ),
  );
  process.exit(0);
}

const fixed = (value, places = 2) => (typeof value === 'number' ? value.toFixed(places) : '');
console.log(
  [
    'phase',
    'from s',
    'to s',
    'length s',
    "page stats (the script's own animation-frame loop, ms)",
  ].join('\t'),
);
for (const row of rows) {
  const page = Object.entries(row.page)
    .map(([key, value]) => `${key}=${String(value)}`)
    .join(' ');
  console.log([row.phase, fixed(row.from), fixed(row.to), fixed(row.seconds), page].join('\t'));
}

if (flags.includes('--metrics')) {
  console.log(`\n${['phase', ...metricKeys].join('\t')}`);
  for (const row of rows) {
    console.log(
      [row.phase, ...metricKeys.map((key) => String(row.timeline[key] ?? ''))].join('\t'),
    );
  }
}

if (flags.includes('--analyze')) {
  for (const row of rows) {
    const out = path.join(capture, `phase-${row.phase}.txt`);
    const report = execFileSync(
      path.join(tools, 'wkperf'),
      [
        'analyze',
        path.join(capture, 'webkit.json'),
        '--from',
        String(row.from),
        '--to',
        String(row.to),
        '--ai=false',
        '--brief',
        '--max-bytes',
        '6000',
        '--no-color',
      ],
      { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] },
    );
    writeFileSync(out, report);
    console.log(`${row.phase}: ${out}`);
  }
}
