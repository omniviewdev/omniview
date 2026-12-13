// Compare the raw outputs and required-benchmarks.txt from action-benchmarks.sh.
// The pinned benchstat on PATH reports statistics; the gate uses exact medians.
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const USAGE = 'Usage: node scripts/ci/action-budgets.mjs BASELINE CANDIDATE REQUIRED_BENCHMARKS';
const MCP_PROJECTION = 'github.com/omniviewdev/omniview/internal/mcprelay BenchmarkMCPProjection';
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
  if (!keys.has(MCP_PROJECTION)) throw new Error(`${file}: missing required benchmark ${MCP_PROJECTION}`);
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

function readMedians(file, required) {
  const samples = new Map();
  const packages = new Set();
  let platform;
  let cpu;
  let block = {};
  for (const [index, raw] of readFileSync(file, 'utf8').split('\n').entries()) {
    const line = raw.trimEnd();
    if (!line) continue;
    const invalid = (message) => { throw new Error(`${file}:${index + 1}: ${message}`); };
    if (/^(FAIL(?:\s|$)|--- (?:FAIL|SKIP):|panic:|fatal error:)/.test(line)) {
      invalid(`failed or skipped Go output: ${line}`);
    }

    const header = /^(goos|goarch|pkg|cpu):[ \t]+(\S.*)$/.exec(line);
    if (header) {
      const [, key, value] = header;
      if (block.started) invalid(`missing successful package summary for ${block.pkg} before ${line}`);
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
      if (!block.started || success[1] !== block.pkg) invalid(`unexpected successful package summary: ${line}`);
      block = {};
      continue;
    }
    if (!line.startsWith('Benchmark')) invalid(`unexpected Go output: ${line}`);
    if (block.passed) invalid(`benchmark sample follows PASS for ${block.pkg}`);
    if (!block.started) {
      const { goos, goarch, pkg, cpu: model } = block;
      if (!goos || !goarch || !pkg) invalid('benchmark sample requires goos, goarch and pkg headers');
      if (packages.has(pkg)) invalid(`duplicate benchmark package ${pkg}`);
      packages.add(pkg);
      const current = `${goos}/${goarch}`;
      if (platform !== undefined && platform !== current) {
        invalid(`inconsistent GOOS/GOARCH: ${platform} and ${current} (${pkg})`);
      }
      platform = current;
      // Go can omit the CPU label when it cannot identify the model.
      if (model !== undefined) {
        if (cpu !== undefined && cpu !== model) invalid(`inconsistent CPU identity: ${cpu} and ${model} (${pkg})`);
        cpu = model;
      }
      block.started = true;
    }

    const [name, iterations, ...metrics] = line.split(/\s+/);
    const bareName = name.replace(/-\d+$/, '');
    const key = `${block.pkg} ${bareName}`;
    if (!BENCHMARK_NAME.test(bareName) || !/^[1-9]\d*$/.test(iterations) || metrics.length % 2 !== 0) {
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
    throw new Error(`${file}: missing successful package summary${block.pkg ? ` for ${block.pkg}` : ''}`);
  }

  const medians = new Map();
  for (const key of required) {
    const values = samples.get(key)?.values;
    if (values?.length !== SAMPLE_COUNT) {
      throw new Error(`${file}: ${key}: expected ${SAMPLE_COUNT} samples, found ${values?.length ?? 0}`);
    }
    values.sort((a, b) => {
      const diff = a.numerator * b.denominator - b.numerator * a.denominator;
      return diff < 0n ? -1 : Number(diff > 0n);
    });
    medians.set(key, values[2]);
  }
  return { platform, cpu, medians };
}

function relativeFailure(key, baseline, candidate) {
  const before = baseline.numerator * candidate.denominator;
  const after = candidate.numerator * baseline.denominator;
  if (after * 10n <= before * 11n) return;

  const scaled = (after - before) * 10_000n;
  const hundredths = scaled / before;
  const tail = scaled % before === 0n ? '' : '…';
  const increase = `${hundredths / 100n}.${String(hundredths % 100n).padStart(2, '0')}${tail}`;
  return `${key}: median ns/op ${baseline.text} -> ${candidate.text} (+${increase}%; limit +10%)`;
}

// The negative-control test replaces only the relative check. The CLI always
// uses the fixed budget, with no flag or environment variable to turn it off.
export function main(argv, checkRelative = relativeFailure) {
  if (argv.length !== 3) {
    console.error(USAGE);
    return 2;
  }
  const [baselineFile, candidateFile, requiredFile] = argv;
  try {
    const required = readRequired(requiredFile);
    const baseline = readMedians(baselineFile, required);
    const candidate = readMedians(candidateFile, required);
    if (baseline.platform !== candidate.platform) {
      throw new Error(`GOOS/GOARCH mismatch: baseline ${baseline.platform}, candidate ${candidate.platform}`);
    }
    if (baseline.cpu !== undefined && candidate.cpu !== undefined && baseline.cpu !== candidate.cpu) {
      throw new Error(`CPU identity mismatch: baseline ${baseline.cpu}, candidate ${candidate.cpu}`);
    }

    const report = spawnSync('benchstat', [
      '-table', 'goos,goarch,pkg', '-ignore', '/gomaxprocs',
      `baseline=${resolve(baselineFile)}`, `candidate=${resolve(candidateFile)}`,
    ], { encoding: 'utf8', stdio: ['ignore', 'inherit', 'pipe'] });
    if (report.error) throw new Error(`cannot run pinned benchstat on PATH: ${report.error.message}`);
    // Benchstat writes dropped samples to stderr but can still exit zero.
    const diagnostics = report.stderr.trim();
    if (report.status !== 0 || diagnostics) {
      const failure = report.status === 0
        ? 'benchstat reported diagnostics'
        : `benchstat failed (${report.signal ?? `exit ${report.status}`})`;
      throw new Error(diagnostics ? `${failure}:\n${diagnostics}` : failure);
    }

    let failed = false;
    for (const [key, median] of candidate.medians) {
      const issue = checkRelative(key, baseline.medians.get(key), median);
      if (issue) {
        console.error(`Action benchmark budget: ${issue}`);
        failed = true;
      }
    }
    const mcp = candidate.medians.get(MCP_PROJECTION);
    if (mcp.numerator > 5_000_000n * mcp.denominator) {
      console.error(`Action benchmark budget: ${MCP_PROJECTION}: median ${mcp.text} ns/op exceeds 5 ms for 500 actions`);
      failed = true;
    }
    if (failed) return 1;
    console.log(`Action benchmark budgets passed (${required.size} benchmarks, ${candidate.platform}).`);
    return 0;
  } catch (error) {
    console.error(`Action benchmark budget: ${error.message}`);
    return 1;
  }
}

if (process.argv[1] !== undefined && import.meta.url === pathToFileURL(process.argv[1]).href) {
  process.exitCode = main(process.argv.slice(2));
}
