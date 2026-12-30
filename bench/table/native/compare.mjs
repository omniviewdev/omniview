#!/usr/bin/env node
// Sets several captures of pods.wkperf.js side by side, phase by phase: for each group of captures, the median of each number over the captures and, in brackets, the smallest and the largest.
// The numbers are the ones phases.mjs reads: the page's own animation-frame loop (`ntc.<phase>.stats`) and the Timeline's metrics of the phase's window.
//
//   node bench/table/native/compare.mjs before=<capture-dir>,<capture-dir>,... after=<capture-dir>,... [--no-timeline]
//
// A group is `label=dir,dir,...`; a capture directory is what run.sh wrote (webkit.json and events.ndjson in it). The marks other than the phases' (the page's columns, the drag's follow, the open) are listed
// once per group at the end.
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import path from 'node:path';

const here = import.meta.dirname;
const flags = process.argv.slice(2).filter((entry) => entry.startsWith('--'));
const groups = process.argv
  .slice(2)
  .filter((entry) => !entry.startsWith('--'))
  .map((entry) => {
    const [label, dirs] = entry.split('=');
    return { label, dirs: (dirs ?? '').split(',').filter((dir) => dir !== '') };
  });
if (groups.length === 0 || groups.some((group) => group.dirs.length === 0)) {
  console.error('usage: compare.mjs label=dir,dir,... label=dir,... [--no-timeline]');
  process.exit(2);
}

const round = (value) => Math.round(value * 100) / 100;
const median = (values) => {
  const sorted = values.toSorted((a, b) => a - b);
  const middle = sorted.length >> 1;
  return sorted.length % 2 === 1 ? sorted[middle] : (sorted[middle - 1] + sorted[middle]) / 2;
};
const cell = (values) =>
  values.length === 0
    ? '-'
    : `${round(median(values))}${values.length > 1 ? ` [${round(Math.min(...values))}-${round(Math.max(...values))}]` : ''}`;

const readCapture = (dir) =>
  JSON.parse(
    execFileSync(
      'node',
      [
        path.join(here, 'phases.mjs'),
        dir,
        '--json',
        ...(flags.includes('--no-timeline') ? [] : ['--metrics']),
      ],
      { encoding: 'utf8', maxBuffer: 64 << 20 },
    ),
  );
const data = groups.map((group) => ({
  ...group,
  captures: group.dirs.map((dir) => ({ dir, ...readCapture(dir) })),
}));

// The phases of the groups in the order the first capture that has them took them.
const phases = [];
for (const group of data) {
  for (const capture of group.captures) {
    for (const row of capture.phases) {
      if (!phases.includes(row.phase)) {
        phases.push(row.phase);
      }
    }
  }
}

const PREFERRED = [
  'frames',
  'p50',
  'p95',
  'p99',
  'max',
  'over20',
  'workp95',
  'px',
  'steps',
  'seenP95',
  'stepP50',
  'stepP95',
  'stepMax',
  'moves',
  'peak',
  'presses',
  'pressP50',
  'pressP95',
  'pressMax',
  'firstRowMs',
  'rows',
  'mounted',
];
for (const phase of phases) {
  const rowsOf = (group) =>
    group.captures
      .map((capture) => capture.phases.find((row) => row.phase === phase))
      .filter((row) => row !== undefined);
  const pageKeys = [
    ...new Set(data.flatMap((group) => rowsOf(group).flatMap((row) => Object.keys(row.page)))),
  ].sort(
    (a, b) =>
      (PREFERRED.indexOf(a) < 0 ? 99 : PREFERRED.indexOf(a)) -
        (PREFERRED.indexOf(b) < 0 ? 99 : PREFERRED.indexOf(b)) || a.localeCompare(b),
  );
  const timelineKeys = [
    ...new Set(
      data.flatMap((group) => rowsOf(group).flatMap((row) => Object.keys(row.timeline ?? {}))),
    ),
  ];
  console.log(
    `\n#### ${phase}\n\n| number | ${data.map((group) => `${group.label} (${rowsOf(group).length} of ${group.captures.length} captures)`).join(' | ')} |\n|---|${data.map(() => '---').join('|')}|`,
  );
  console.log(
    `| length of the window, s | ${data.map((group) => cell(rowsOf(group).map((row) => row.seconds))).join(' | ')} |`,
  );
  for (const key of pageKeys) {
    console.log(
      `| page: ${key} | ${data
        .map((group) =>
          cell(
            rowsOf(group)
              .map((row) => row.page[key])
              .filter((value) => typeof value === 'number'),
          ),
        )
        .join(' | ')} |`,
    );
  }

  for (const key of timelineKeys) {
    console.log(
      `| Timeline: ${key} | ${data
        .map((group) =>
          cell(
            rowsOf(group)
              .map((row) => row.timeline?.[key])
              .filter((value) => typeof value === 'number'),
          ),
        )
        .join(' | ')} |`,
    );
  }
}

// Marks outside the phases: the columns, the drag's follow, the open and the prelude.
console.log('\n#### other marks (one line a capture)\n');
for (const group of data) {
  for (const capture of group.captures) {
    const marks = new Map();
    for (const line of readFileSync(path.join(capture.dir, 'events.ndjson'), 'utf8').split('\n')) {
      if (!line.startsWith('{"') || !line.includes('"stage":"ntc.')) {
        continue;
      }

      const row = JSON.parse(line);
      if (
        /^ntc\.(columns|prelude\.ready|resize\.follow|open\.stats|done)$/.test(row.stage) ||
        /\.skipped$/.test(row.stage)
      ) {
        marks.set(row.stage.slice(4), row.detail ?? {});
      }
    }

    console.log(
      `- ${group.label} ${path.basename(capture.dir)}: ${[...marks.entries()].map(([stage, detail]) => `${stage} ${JSON.stringify(detail)}`).join('; ')}`,
    );
  }
}
