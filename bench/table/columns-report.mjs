// Markdown tables of column runs already made (the trial files `columns.mjs` leaves under results/<tag>/): one table a run, one row a config.
//
//   node bench/table/columns-report.mjs cam1-chromium-cr0[,cam1-chromium-cr1,...]
//
// POOLED figures take every action (or frame) of every round of a config and read the percentile of all of them: a tail is a thing that happened to
// some frame, and ten rounds of 120 moves say more about it than the median of ten p95s. PER-TRIAL figures (the engine's layout, style and script time,
// the heap, long tasks) are one number a round: they print as the median and, in brackets, the range between the quartiles. Percentiles are nearest-rank.
import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { finiteSorted, quantileSorted } from '../app/stats.mjs';
import { here } from './lib.mjs';

const tags = (process.argv[2] ?? '').split(',').filter((tag) => tag !== '');
if (tags.length === 0) {
  throw new Error('usage: node bench/table/columns-report.mjs tag[,tag...]');
}

const round1 = (value) => Math.round(value * 10) / 10;
const quantile = (values, p) => {
  const q = quantileSorted(finiteSorted(values), p);
  return q === null ? null : round1(q);
};

const pct = (values) => ({
  p50: quantile(values, 0.5),
  p95: quantile(values, 0.95),
  p99: quantile(values, 0.99),
  max: quantile(values, 1),
  n: finiteSorted(values).length,
});

/** `median (q1-q3)` of one number a trial. */
function spread(values, digits = 1) {
  const sorted = finiteSorted(values);
  if (sorted.length === 0) {
    return '-';
  }

  const at = (p) => quantileSorted(sorted, p);
  const fixed = (value) =>
    digits === 0
      ? String(Math.round(value))
      : String(Math.round(value * 10 ** digits) / 10 ** digits);
  return sorted.length < 3
    ? fixed(at(0.5))
    : `${fixed(at(0.5))} (${fixed(at(0.25))}-${fixed(at(0.75))})`;
}

const f = (value) => (value === null || value === undefined ? '-' : String(value));

for (const tag of tags) {
  const directory = path.join(here, 'results', tag);
  const trials = readdirSync(directory)
    .filter((file) => file.startsWith('trial-'))
    .sort()
    .map((file) => JSON.parse(readFileSync(path.join(directory, file), 'utf8')));
  const meta = JSON.parse(readFileSync(path.join(directory, 'meta.json'), 'utf8'));
  const names = meta.configs?.map((config) => config.name) ?? [
    ...new Set(trials.map((trial) => trial.config)),
  ];
  const loads = trials.flatMap((trial) => [trial.load.before, trial.load.after]);
  const counting = trials.some((trial) => trial.count === true);
  process.stdout.write(
    `\n### ${tag}\n\n\`${meta.command}\`: ${trials.length} trials, ${meta.environment?.browsers ? JSON.stringify(meta.environment.browsers) : ''}, 1-minute load during the trials ${f(quantile(loads, 0))} to ${f(quantile(loads, 1))} (median ${f(quantile(loads, 0.5))}); ${trials.filter((trial) => trial.attempts > 1).length} trials repeated.\n\n`,
  );
  if (counting) {
    process.stdout.write(
      '| config | trials | commits | during the drag | after the release | per press | rows rendered | cell renders |\n|---|---|---|---|---|---|---|---|\n',
    );
    for (const name of names) {
      const list = trials.filter((trial) => trial.config === name && trial.skipped === undefined);
      if (list.length === 0) {
        process.stdout.write(
          `| ${name} | ${trials.find((trial) => trial.config === name)?.skipped ?? 'no trial'} ||||||\n`,
        );
        continue;
      }

      process.stdout.write(
        `| ${name} | ${list.length} | ${spread(
          list.map((trial) => trial.counts?.commits),
          0,
        )} | ${spread(
          list.map((trial) => trial.counts?.duringDrag),
          0,
        )} | ${spread(
          list.map((trial) => trial.counts?.afterRelease),
          0,
        )} | ${spread(
          list.map((trial) => trial.counts?.perOp),
          1,
        )} | ${spread(
          list.map((trial) => trial.counts?.rows),
          0,
        )} | ${spread(
          list.map((trial) => trial.counts?.cells),
          0,
        )} |\n`,
      );
    }

    continue;
  }

  const chromium = trials.some((trial) => trial.cdp !== null && trial.cdp !== undefined);
  const dragging = trials.some((trial) => trial.resize !== null && trial.resize !== undefined);
  // A drag of a header (CO-DRAG) has moves to read, and no width to follow.
  const moving =
    dragging || trials.some((trial) => trial.reorder !== null && trial.reorder !== undefined);
  const acting = trials.some((trial) => Object.keys(trial.ops ?? {}).length > 0);
  const header = ['config', 'trials'];
  if (acting) {
    header.push('actions', 'handled-to-frame p50', 'p95', 'p99', 'max');
  }

  if (dragging) {
    header.push('follow p50 (per-trial median)', 'follow p95', 'release max');
  }

  header.push('frames', 'interval p50', 'p95', 'p99', 'max', 'over 20 ms %', 'work p95', 'p99');
  if (chromium) {
    header.push(
      'layout ms',
      'style ms',
      'script ms',
      'layouts',
      'style recalcs',
      'long tasks',
      'heap Δ KB',
    );
  }

  process.stdout.write(`| ${header.join(' | ')} |\n|${header.map(() => '---').join('|')}|\n`);
  for (const name of names) {
    const list = trials.filter((trial) => trial.config === name && trial.skipped === undefined);
    if (list.length === 0) {
      process.stdout.write(
        `| ${name} | ${trials.find((trial) => trial.config === name)?.skipped ?? 'no trial'} |${' |'.repeat(header.length - 2)}\n`,
      );
      continue;
    }

    const cells = [name, String(list.length)];
    if (acting) {
      const kind = moving ? 'pointermove' : 'click';
      const latencies = list.flatMap((trial) =>
        (trial.opRecords ?? [])
          .filter((op) => op.type === kind && op.doneFrame >= 0)
          .map((op) => op.done - op.arrival),
      );
      const stats = pct(latencies);
      cells.push(String(stats.n), f(stats.p50), f(stats.p95), f(stats.p99), f(stats.max));
    }

    if (dragging) {
      cells.push(
        spread(list.map((trial) => trial.resize?.follow?.lag?.p50)),
        spread(list.map((trial) => trial.resize?.follow?.lag?.p95)),
        spread(list.map((trial) => trial.ops?.pointerup?.fromArrival.max)),
      );
    }

    const intervals = list.flatMap((trial) => trial.frames.active.intervals);
    const work = list.flatMap((trial) => trial.frames.active.work);
    const frames = pct(intervals);
    const stalls =
      intervals.length === 0
        ? null
        : round1((100 * intervals.filter((value) => value > 20).length) / intervals.length);
    const frameWork = pct(work);
    cells.push(
      String(intervals.length),
      f(frames.p50),
      f(frames.p95),
      f(frames.p99),
      f(frames.max),
      f(stalls),
      f(frameWork.p95),
      f(frameWork.p99),
    );
    if (chromium) {
      cells.push(
        spread(list.map((trial) => trial.cdp?.LayoutDuration)),
        spread(list.map((trial) => trial.cdp?.RecalcStyleDuration)),
        spread(list.map((trial) => trial.cdp?.ScriptDuration)),
        spread(
          list.map((trial) => trial.cdp?.LayoutCount),
          0,
        ),
        spread(
          list.map((trial) => trial.cdp?.RecalcStyleCount),
          0,
        ),
        spread(
          list.map((trial) => trial.longTasks?.count),
          0,
        ),
        spread(
          list.map((trial) =>
            trial.heap === null || trial.heap === undefined ? null : trial.heap.deltaUsed / 1024,
          ),
          0,
        ),
      );
    }

    process.stdout.write(`| ${cells.join(' | ')} |\n`);
  }
}
