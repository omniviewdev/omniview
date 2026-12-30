// Compare the raw outputs and required-benchmarks.txt from action-benchmarks.sh.
// The pinned benchstat on PATH reports statistics; the gate uses exact medians.
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const USAGE = 'Usage: node scripts/ci/action-budgets.mjs BASELINE CANDIDATE REQUIRED_BENCHMARKS';
const MCP_PROJECTION = 'github.com/omniviewdev/omniview/internal/mcprelay BenchmarkMCPProjection';
// A row fails when its median is more than 10% above the baseline's AND every one of its samples is slower than every
// sample of the baseline: five samples on a shared runner can move a median by much more than 10% with nothing changed,
// and among some ninety rows overlapping samples reach benchstat's p < 0.05 (its Mann-Whitney U test) by chance on many
// nights: p = 0.016 or 0.032, where samples that do not overlap give p = 0.008. Such a row passes with a warning on the
// run, because the next night's baseline holds the change and no later run compares it. Logs rows allow no regression at
// all, not +10%: logs v2 is deleted only when signals is no slower on any of them (docs/signals/budgets.md), so a logs row
// that is slower at p < 0.05 fails however small the difference. A row the baseline does not have yet (main as it was a
// day before) is new and not compared.
const LOGS_PACKAGES = [
  'github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2',
  'github.com/omniviewdev/plugin-sdk/pkg/v2/logs',
];
const LOGS_TOOL = 'github.com/omniviewdev/omniview/internal/mcprelay BenchmarkTelemetryTool/logs/';
const ALPHA = 0.05;
const SAMPLE_COUNT = 5;
const BENCHMARK_NAME = /^Benchmark(?:\p{Lu}\S*)?$/u;
const DECIMAL = /^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?$/;

function readRequired(file) {
  const keys = new Set();
  for (const [index, raw] of readFileSync(file, 'utf8').split('\n').entries()) {
    const line = raw.trim();
    if (!line) continue;
    const [pkg, name, extra] = line.split(/\s+/);
    if (!BENCHMARK_NAME.test(name) || extra !== undefined) {
      throw new Error(`${file}:${index + 1}: expected a package and full benchmark name`);
    }
    const key = `${pkg} ${name}`;
    if (keys.has(key)) throw new Error(`${file}:${index + 1}: duplicate required benchmark ${key}`);
    keys.add(key);
  }
  if (!keys.has(MCP_PROJECTION))
    throw new Error(`${file}: missing required benchmark ${MCP_PROJECTION}`);
  return keys;
}

// Preserve the decimal printed by Go. IEEE-754 arithmetic around +10% can
// reject an exact boundary or accept the next value above it.
function exactDecimal(text) {
  const [mantissa, exponent = '0'] = text.split(/[eE]/);
  const point = mantissa.indexOf('.');
  const scale = Number(exponent) - (point < 0 ? 0 : mantissa.length - point - 1);
  const coefficient = BigInt(mantissa.replace('.', ''));
  return scale < 0
    ? { text, numerator: coefficient, denominator: 10n ** BigInt(-scale) }
    : { text, numerator: coefficient * 10n ** BigInt(scale), denominator: 1n };
}

// With `mayLack`, a required benchmark without a single sample is left out: a row that the baseline does not have yet.
function readMedians(file, required, mayLack = false) {
  const samples = new Map();
  const packages = new Set();
  let platform;
  let cpu;
  let block = {};
  for (const [index, raw] of readFileSync(file, 'utf8').split('\n').entries()) {
    const line = raw.trimEnd();
    if (!line) continue;
    const invalid = (message) => {
      throw new Error(`${file}:${index + 1}: ${message}`);
    };
    if (/^(FAIL(?:\s|$)|--- (?:FAIL|SKIP):|panic:|fatal error:)/.test(line)) {
      invalid(`failed or skipped Go output: ${line}`);
    }

    const header = /^(goos|goarch|pkg|cpu):[ \t]+(\S.*)$/.exec(line);
    if (header) {
      const [, key, value] = header;
      if (block.started)
        invalid(`missing successful package summary for ${block.pkg} before ${line}`);
      if (block[key] !== undefined) invalid(`duplicate ${key} header`);
      if (key !== 'cpu' && /\s/.test(value)) invalid(`invalid ${key} header: ${line}`);
      block[key] = value;
      continue;
    }

    if (line === 'PASS') {
      if (!block.started || block.passed) invalid('unexpected PASS');
      block.passed = true;
      continue;
    }
    const success = /^ok\s+(\S+)\s+\d+(?:\.\d+)?s$/.exec(line);
    if (success) {
      if (!block.started || success[1] !== block.pkg)
        invalid(`unexpected successful package summary: ${line}`);
      block = {};
      continue;
    }
    if (!line.startsWith('Benchmark')) invalid(`unexpected Go output: ${line}`);
    if (block.passed) invalid(`benchmark sample follows PASS for ${block.pkg}`);
    if (!block.started) {
      const { goos, goarch, pkg, cpu: model } = block;
      if (!goos || !goarch || !pkg)
        invalid('benchmark sample requires goos, goarch and pkg headers');
      if (packages.has(pkg)) invalid(`duplicate benchmark package ${pkg}`);
      packages.add(pkg);
      const current = `${goos}/${goarch}`;
      if (platform !== undefined && platform !== current) {
        invalid(`inconsistent GOOS/GOARCH: ${platform} and ${current} (${pkg})`);
      }
      platform = current;
      // Go can omit the CPU label when it cannot identify the model.
      if (model !== undefined) {
        if (cpu !== undefined && cpu !== model)
          invalid(`inconsistent CPU identity: ${cpu} and ${model} (${pkg})`);
        cpu = model;
      }
      block.started = true;
    }

    const [name, iterations, ...metrics] = line.split(/\s+/);
    const bareName = name.replace(/-\d+$/, '');
    const key = `${block.pkg} ${bareName}`;
    if (
      !BENCHMARK_NAME.test(bareName) ||
      !/^[1-9]\d*$/.test(iterations) ||
      metrics.length % 2 !== 0
    ) {
      invalid(`malformed benchmark sample: ${line}`);
    }
    if (!required.has(key)) invalid(`unknown benchmark ${key}`);
    const units = new Set();
    let ns;
    for (let i = 0; i < metrics.length; i += 2) {
      const value = metrics[i];
      const unit = metrics[i + 1];
      if (units.has(unit)) invalid(`${key}: duplicate ${unit} metric`);
      units.add(unit);
      const number = Number(value);
      if (unit === 'ns/op') {
        if (!DECIMAL.test(value) || !Number.isFinite(number) || number <= 0) {
          invalid(`${key}: expected finite positive ns/op, got ${value}`);
        }
        ns = value;
      } else if (!DECIMAL.test(value) || !Number.isFinite(number)) {
        invalid(`${key}: invalid ${unit} metric: ${value}`);
      }
    }
    if (ns === undefined) invalid(`${key}: missing ns/op metric`);

    let entry = samples.get(key);
    if (entry === undefined) {
      entry = { name, values: [] };
      samples.set(key, entry);
    } else if (entry.name !== name) {
      invalid(`${key}: duplicate CPU configurations ${entry.name} and ${name}`);
    }
    if (entry.values.length === SAMPLE_COUNT) invalid(`${key}: more than ${SAMPLE_COUNT} samples`);
    entry.values.push(exactDecimal(ns));
  }
  if (Object.keys(block).length > 0) {
    throw new Error(
      `${file}: missing successful package summary${block.pkg ? ` for ${block.pkg}` : ''}`,
    );
  }

  const medians = new Map();
  const numbers = new Map();
  for (const key of required) {
    const values = samples.get(key)?.values;
    if (values === undefined && mayLack) continue;
    if (values?.length !== SAMPLE_COUNT) {
      throw new Error(
        `${file}: ${key}: expected ${SAMPLE_COUNT} samples, found ${values?.length ?? 0}`,
      );
    }
    numbers.set(
      key,
      values.map((value) => Number(value.text)),
    );
    values.sort((a, b) => {
      const diff = a.numerator * b.denominator - b.numerator * a.denominator;
      return diff < 0n ? -1 : Number(diff > 0n);
    });
    medians.set(key, values[2]);
  }
  return { platform, cpu, medians, numbers };
}

function relativeFailure(key, baseline, candidate, baselineSamples, candidateSamples) {
  const before = baseline.numerator * candidate.denominator;
  const after = candidate.numerator * baseline.denominator;
  if (after * 10n <= before * 11n) return;
  const p = mannWhitneyP(baselineSamples, candidateSamples);
  if (p >= ALPHA) return;

  const scaled = (after - before) * 10_000n;
  const hundredths = scaled / before;
  const tail = scaled % before === 0n ? '' : '…';
  const increase = `${hundredths / 100n}.${String(hundredths % 100n).padStart(2, '0')}${tail}`;
  const row = `${key}: median ns/op ${baseline.text} -> ${candidate.text} (+${increase}%; limit +10%)`;
  if (Math.min(...candidateSamples) > Math.max(...baselineSamples)) return row;
  // A logs row is failed by its own rule, so it is not warned as passed. GitHub reads %25 in a workflow command as %.
  if (!isLogsRow(key)) {
    console.log(
      `::warning title=Action benchmark budget::${row.replaceAll('%', '%25')}, p=${p.toFixed(3)}: the samples overlap, not failed`,
    );
  }
}

const isLogsRow = (key) =>
  LOGS_PACKAGES.some((pkg) => key.startsWith(`${pkg} `)) || key.startsWith(LOGS_TOOL);

// Ranks of the values, a tie sharing the mean of the ranks it covers.
function midRanks(values) {
  const order = values.map((value, index) => [value, index]).sort((a, b) => a[0] - b[0]);
  const ranks = new Array(values.length);
  for (let first = 0; first < order.length;) {
    let last = first;
    while (last + 1 < order.length && order[last + 1][0] === order[first][0]) last += 1;
    for (let k = first; k <= last; k += 1) ranks[order[k][1]] = (first + last) / 2 + 1;
    first = last + 1;
  }
  return ranks;
}

// The two-sided p-value of the Mann-Whitney U test, counted exactly: the share of the ways to split the pooled samples
// in two that put the rank sum of the first group as far from its expectation as it is. Five samples and five make 252
// ways, so nothing is approximated, and ties are those of the data.
function mannWhitneyP(first, second) {
  const pooled = [...first, ...second];
  const ranks = midRanks(pooled);
  const size = first.length;
  const expected = (size * (pooled.length + 1)) / 2;
  const observed = Math.abs(ranks.slice(0, size).reduce((sum, rank) => sum + rank, 0) - expected);
  let splits = 0;
  let asFar = 0;
  const walk = (from, chosen, sum) => {
    if (chosen === size) {
      splits += 1;
      if (Math.abs(sum - expected) >= observed - 1e-9) asFar += 1;
      return;
    }
    for (let i = from; i <= pooled.length - (size - chosen); i += 1)
      walk(i + 1, chosen + 1, sum + ranks[i]);
  };
  walk(0, 0, 0);
  return asFar / splits;
}

function logsFailure(key, before, after) {
  if (!isLogsRow(key)) return;
  const median = (values) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)];
  const was = median(before);
  const now = median(after);
  if (now <= was) return;
  const p = mannWhitneyP(before, after);
  if (p >= ALPHA) return;
  return `${key}: logs row slower than the baseline (median ns/op ${was} -> ${now}, p=${p.toFixed(3)}; no regression allowed)`;
}

// The negative-control test replaces only the relative check, or only the logs check. The CLI always
// uses the fixed budget, with no flag or environment variable to turn it off.
export function main(argv, checkRelative = relativeFailure, checkLogs = logsFailure) {
  if (argv.length !== 3) {
    console.error(USAGE);
    return 2;
  }
  const [baselineFile, candidateFile, requiredFile] = argv;
  try {
    const required = readRequired(requiredFile);
    const baseline = readMedians(baselineFile, required, true);
    const candidate = readMedians(candidateFile, required);
    if (baseline.platform !== undefined && baseline.platform !== candidate.platform) {
      throw new Error(
        `GOOS/GOARCH mismatch: baseline ${baseline.platform}, candidate ${candidate.platform}`,
      );
    }
    if (
      baseline.cpu !== undefined &&
      candidate.cpu !== undefined &&
      baseline.cpu !== candidate.cpu
    ) {
      throw new Error(
        `CPU identity mismatch: baseline ${baseline.cpu}, candidate ${candidate.cpu}`,
      );
    }

    const report = spawnSync(
      'benchstat',
      [
        '-table',
        'goos,goarch,pkg',
        '-ignore',
        '/gomaxprocs',
        `baseline=${resolve(baselineFile)}`,
        `candidate=${resolve(candidateFile)}`,
      ],
      { encoding: 'utf8', stdio: ['ignore', 'inherit', 'pipe'] },
    );
    if (report.error)
      throw new Error(`cannot run pinned benchstat on PATH: ${report.error.message}`);
    // Benchstat writes dropped samples to stderr but can still exit zero.
    const diagnostics = report.stderr.trim();
    if (report.status !== 0 || diagnostics) {
      const failure =
        report.status === 0
          ? 'benchstat reported diagnostics'
          : `benchstat failed (${report.signal ?? `exit ${report.status}`})`;
      throw new Error(diagnostics ? `${failure}:\n${diagnostics}` : failure);
    }

    let failed = false;
    for (const [key, median] of candidate.medians) {
      if (!baseline.medians.has(key)) {
        console.log(`Action benchmark budget: ${key}: new, no baseline to compare with`);
        continue;
      }
      const issue = checkRelative(
        key,
        baseline.medians.get(key),
        median,
        baseline.numbers.get(key),
        candidate.numbers.get(key),
      );
      if (issue) {
        console.error(`Action benchmark budget: ${issue}`);
        failed = true;
      }
      const slower = checkLogs(key, baseline.numbers.get(key), candidate.numbers.get(key));
      if (slower) {
        console.error(`Action benchmark budget: ${slower}`);
        failed = true;
      }
    }
    const mcp = candidate.medians.get(MCP_PROJECTION);
    if (mcp.numerator > 5_000_000n * mcp.denominator) {
      console.error(
        `Action benchmark budget: ${MCP_PROJECTION}: median ${mcp.text} ns/op exceeds 5 ms for 500 actions`,
      );
      failed = true;
    }
    if (failed) return 1;
    console.log(
      `Action benchmark budgets passed (${required.size} benchmarks, ${candidate.platform}).`,
    );
    return 0;
  } catch (error) {
    console.error(`Action benchmark budget: ${error.message}`);
    return 1;
  }
}

if (process.argv[1] !== undefined && import.meta.url === pathToFileURL(process.argv[1]).href) {
  process.exitCode = main(process.argv.slice(2));
}
