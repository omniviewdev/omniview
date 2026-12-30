import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const script = new URL('./action-budgets.mjs', import.meta.url);
const HOST = 'github.com/omniviewdev/omniview/backend/pkg/actions';
const SDK = 'github.com/omniviewdev/plugin-sdk/pkg/action';
const RELAY = 'github.com/omniviewdev/omniview/internal/mcprelay';
const LEAF = 'BenchmarkCatalogAdmit/64-types';
const SIBLING = 'BenchmarkCatalogAdmit/512-types';
const MCP = 'BenchmarkMCPProjection';
const requiredNames = `${HOST} ${LEAF}\n${HOST} ${SIBLING}\n${SDK} ${LEAF}\n${RELAY} ${MCP}\n`;
const hostSamples = ['200', '90', '100', '300', '80'];
const repeat = (value) => Array(5).fill(value);

const sample = (name, ns, cpuSuffix = '-2') =>
  `${name}${cpuSuffix}\t1000\t${ns} ns/op\t0 catalogs/op\t64 B/op\t2 allocs/op`;
const samples = (name, ns, cpuSuffix) => ns.map((value) => sample(name, value, cpuSuffix));
const ok = (pkg) => `ok  \t${pkg}\t0.550s`;

function block(pkg, rows, pass = true) {
  return [
    'goos: linux',
    'goarch: amd64',
    `pkg: ${pkg}`,
    'cpu: CI CPU',
    ...rows,
    ...(pass ? ['PASS'] : []),
    ok(pkg),
    '',
  ].join('\n');
}

function output({
  host = hostSamples,
  sibling = repeat('1000'),
  sdk = repeat('4000'),
  mcp = repeat('2000000'),
  cpuSuffix = '-2',
} = {}) {
  return (
    block(HOST, [...samples(LEAF, host, cpuSuffix), ...samples(SIBLING, sibling, cpuSuffix)]) +
    block(SDK, samples(LEAF, sdk, cpuSuffix), false) +
    block(RELAY, samples(MCP, mcp, cpuSuffix))
  );
}

const baselineOutput = output();
const firstSample = sample(LEAF, hostSamples[0]);
const benchstatReport = 'sec/op  ~ (p=0.690 n=5)';

function invocation(
  t,
  {
    baseline = baselineOutput,
    candidate = baseline,
    required = requiredNames,
    benchstatExit = 0,
    benchstatDiagnostic = '',
  } = {},
) {
  const cwd = mkdtempSync(join(tmpdir(), 'action-budgets-'));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  const files = ['baseline.txt', 'candidate.txt', 'required-benchmarks.txt'];
  for (const [index, text] of [baseline, candidate, required].entries()) {
    writeFileSync(join(cwd, files[index]), text);
  }
  // Model benchstat output without a Go tool download in PR unit tests.
  const warning = benchstatDiagnostic ? `printf '%s\\n' '${benchstatDiagnostic}' >&2\n` : '';
  writeFileSync(
    join(cwd, 'benchstat'),
    `#!/bin/sh\nprintf '%s\\n' '${benchstatReport}'\n${warning}exit ${benchstatExit}\n`,
    { mode: 0o755 },
  );

  return (disableRelative = false, disableLogs = false) => {
    const entry =
      disableRelative || disableLogs
        ? [
            '--input-type=module',
            '-e',
            `import { main } from ${JSON.stringify(script.href)};
process.exitCode = main(process.argv.slice(1), ${disableRelative ? '() => undefined' : 'undefined'}, ${disableLogs ? '() => undefined' : 'undefined'});`,
          ]
        : [fileURLToPath(script)];
    const result = spawnSync(process.execPath, [...entry, ...files], {
      cwd,
      encoding: 'utf8',
      env: { ...process.env, PATH: cwd },
      timeout: 5000,
    });
    assert.ifError(result.error);
    return result;
  };
}

test('production CLI rejects a seeded +15% median by package and subbenchmark', (t) => {
  const run = invocation(t, {
    baseline: output({ host: ['100', '90', '101', '102', '80'] }),
    candidate: output({
      host: ['230', '103.5', '115', '345', '103'],
      sibling: repeat('500'),
      sdk: repeat('3000'),
    }),
  });
  const result = run();
  assert.equal(result.status, 1, result.stderr);
  assert.ok(result.stdout.includes(benchstatReport), result.stdout);
  assert.equal(
    result.stderr.trim(),
    `Action benchmark budget: ${HOST} ${LEAF}: median ns/op 100 -> 115 (+15.00%; limit +10%)`,
  );

  // Rule 28: replay the same files with only the relative assertion removed.
  const control = run(true);
  assert.equal(control.status, 0, control.stderr);
  assert.ok(control.stdout.includes(benchstatReport), control.stdout);
});

test('equal medians pass across Go CPU suffixes', (t) => {
  const result = invocation(t, { candidate: output({ cpuSuffix: '-8' }) })();
  assert.equal(result.status, 0, result.stderr);
});

test('exactly +10% passes regardless of decimal representation and near-tied sample order', (t) => {
  const result = invocation(t, {
    baseline: output({ host: repeat('0.3') }),
    candidate: output({
      host: ['3.30e-1', '0.33000000000000001', '0.32999999999999999', '0.9', '0.1'],
    }),
  })();
  assert.equal(result.status, 0, result.stderr);
});

test('a change above +10% fails even when a binary float would erase the difference', (t) => {
  const result = invocation(t, {
    baseline: output({ host: repeat('0.3') }),
    candidate: output({ host: repeat('0.33000000000000001') }),
  })();
  assert.equal(result.status, 1, result.stderr);
  assert.match(
    result.stderr,
    /median ns\/op 0\.3 -> 0\.33000000000000001 \(\+10\.00…%; limit \+10%\)/,
  );
});

test('MCP 500-action median at exactly 5 ms passes', (t) => {
  const result = invocation(t, {
    baseline: output({ mcp: repeat('5100000') }),
    candidate: output({ mcp: repeat('5e6') }),
  })();
  assert.equal(result.status, 0, result.stderr);
});

test('MCP above 5 ms fails independently of the relative regression check', (t) => {
  const result = invocation(t, {
    baseline: output({ mcp: repeat('5000000') }),
    candidate: output({ mcp: repeat('5000000.0000000001') }),
  })(true);
  assert.equal(result.status, 1, result.stderr);
  assert.equal(
    result.stderr.trim(),
    `Action benchmark budget: ${RELAY} ${MCP}: median 5000000.0000000001 ns/op exceeds 5 ms for 500 actions`,
  );
});

test('mismatched GOOS/GOARCH cannot be compared', (t) => {
  const candidate = baselineOutput.replaceAll('linux', 'darwin').replaceAll('amd64', 'arm64');
  const result = invocation(t, { candidate })();
  assert.equal(result.status, 1, result.stderr);
  assert.match(
    result.stderr,
    /GOOS\/GOARCH mismatch: baseline linux\/amd64, candidate darwin\/arm64/,
  );
});

test('a run without a CPU identity can be compared on the same platform', (t) => {
  const candidate = baselineOutput
    .replaceAll('goarch: amd64', 'goarch: arm64')
    .replaceAll('cpu: CI CPU\n', '');
  const baseline = baselineOutput.replaceAll('goarch: amd64', 'goarch: arm64');
  const result = invocation(t, { baseline, candidate })();
  assert.equal(result.status, 0, result.stderr);
});

test('different known CPU identities cannot be compared', (t) => {
  const candidate = baselineOutput.replaceAll('cpu: CI CPU', 'cpu: Different CPU');
  const result = invocation(t, { candidate })();
  assert.equal(result.status, 1, result.stderr);
  assert.match(result.stderr, /CPU identity mismatch: baseline CI CPU, candidate Different CPU/);
});

test('a row the baseline does not have yet is new and not compared, and the others still are', (t) => {
  const result = invocation(t, {
    baseline: output({ host: [] }),
    candidate: output({ sdk: repeat('9000') }),
  })();
  assert.equal(result.status, 1, result.stderr);
  assert.ok(
    result.stdout.includes(`${HOST} ${LEAF}: new, no baseline to compare with`),
    result.stdout,
  );
  assert.ok(result.stderr.includes(`${SDK} ${LEAF}: median ns/op 4000 -> 9000`), result.stderr);
  assert.ok(!result.stderr.includes(HOST), result.stderr);

  const alone = invocation(t, { baseline: output({ host: [] }), candidate: baselineOutput })();
  assert.equal(alone.status, 0, alone.stderr);
});

test('a required leaf missing from both logs still fails', (t) => {
  const result = invocation(t, { baseline: output({ host: [] }) })();
  assert.equal(result.status, 1, result.stderr);
  assert.ok(result.stderr.includes(`${HOST} ${LEAF}: expected 5 samples, found 0`), result.stderr);
});

for (const [label, candidate, diagnostic] of [
  [
    'mixed architectures in one log',
    baselineOutput.replace(`goarch: amd64\npkg: ${SDK}`, `goarch: arm64\npkg: ${SDK}`),
    /inconsistent GOOS\/GOARCH/,
  ],
  [
    'mixed known CPUs in one log',
    baselineOutput.replace('cpu: CI CPU', 'cpu: Different CPU'),
    /inconsistent CPU identity/,
  ],
  [
    'a missing header',
    baselineOutput.replace('goarch: amd64\n', ''),
    /requires goos, goarch and pkg headers/,
  ],
  [
    'an unknown leaf',
    baselineOutput.replace(firstSample, firstSample.replace(LEAF, `${LEAF}/unexpected`)),
    /unknown benchmark .*\/64-types\/unexpected/,
  ],
  [
    'a short sample set',
    baselineOutput.replace(`${firstSample}\n`, ''),
    /BenchmarkCatalogAdmit\/64-types: expected 5 samples, found 4/,
  ],
  [
    'a duplicate sample',
    baselineOutput.replace(firstSample, `${firstSample}\n${firstSample}`),
    /BenchmarkCatalogAdmit\/64-types: more than 5 samples/,
  ],
  [
    'a second CPU configuration in the same log',
    baselineOutput.replace(firstSample, firstSample.replace('-2\t', '-8\t')),
    /duplicate CPU configurations/,
  ],
  [
    'a duplicate package block',
    baselineOutput + block(HOST, samples(LEAF, hostSamples)),
    /duplicate benchmark package/,
  ],
  [
    'an extra ns/op metric',
    baselineOutput.replace(firstSample, `${firstSample}\t200 ns/op`),
    /duplicate ns\/op metric/,
  ],
  [
    'a different metric instead of ns/op',
    baselineOutput.replace(firstSample, firstSample.replace(' ns/op', ' dispatch-ns/op')),
    /missing ns\/op metric/,
  ],
  [
    'a truncated package completion',
    baselineOutput.replace(`${ok(RELAY)}\n`, ''),
    /missing successful package summary for .*\/internal\/mcprelay/,
  ],
  [
    'a failed Go command after otherwise complete samples',
    `${baselineOutput}FAIL\t${RELAY} [build failed]\n`,
    /failed or skipped Go output: FAIL/,
  ],
  [
    'a skipped benchmark after otherwise complete samples',
    baselineOutput.replace(`PASS\n${ok(RELAY)}`, `--- SKIP: ${MCP}\nPASS\n${ok(RELAY)}`),
    /failed or skipped Go output: --- SKIP/,
  ],
]) {
  test(`rejects ${label}`, (t) => {
    const result = invocation(t, { candidate })();
    assert.equal(result.status, 1, result.stderr);
    assert.match(result.stderr, diagnostic);
  });
}

for (const value of ['0', '-1', 'NaN', '+Inf', '1e999']) {
  test(`rejects ${value} ns/op`, (t) => {
    const result = invocation(t, {
      candidate: baselineOutput.replace(firstSample, sample(LEAF, value)),
    })();
    assert.equal(result.status, 1, result.stderr);
    assert.ok(
      result.stderr.includes(`expected finite positive ns/op, got ${value}`),
      result.stderr,
    );
  });
}

test('the required list cannot omit the real MCP benchmark', (t) => {
  const result = invocation(t, { required: requiredNames.replace(`${RELAY} ${MCP}\n`, '') })();
  assert.equal(result.status, 1, result.stderr);
  assert.ok(result.stderr.includes(`missing required benchmark ${RELAY} ${MCP}`), result.stderr);
});

test('the required list cannot contain duplicates', (t) => {
  const result = invocation(t, { required: `${requiredNames}${HOST} ${LEAF}\n` })();
  assert.equal(result.status, 1, result.stderr);
  assert.ok(result.stderr.includes(`duplicate required benchmark ${HOST} ${LEAF}`), result.stderr);
});

test('the comparison cannot pass when benchstat fails', (t) => {
  const result = invocation(t, { benchstatExit: 7 })();
  assert.equal(result.status, 1, result.stderr);
  assert.match(result.stderr, /benchstat failed \(exit 7\)/);
});

// Logs rows allow no regression at all. Their rows are named by package (the host's logsv2, the SDK's v2 logs) and by
// the logs operation of the telemetry tool.
const LOGS_HOST = 'github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2';
const LOGS_SDK = 'github.com/omniviewdev/plugin-sdk/pkg/v2/logs';
const LOGS_LEAF = 'BenchmarkWindowAppend/plain-120B';
const TOOL_LOGS = 'BenchmarkTelemetryTool/logs/lines=200';
const TOOL_EVENTS = 'BenchmarkTelemetryTool/events/limit=50';
const logsRequired = `${LOGS_HOST} ${LOGS_LEAF}\n${LOGS_SDK} ${LOGS_LEAF}\n${RELAY} ${TOOL_LOGS}\n${RELAY} ${TOOL_EVENTS}\n${HOST} ${LEAF}\n${RELAY} ${MCP}\n`;
const flat = ['100', '101', '102', '103', '104'];
// Every sample slower than every baseline sample, the median by under 5%: a change the +10% budget lets by.
const slower = ['105', '106', '107', '108', '109'];

function logsOutput({ logs = flat, sdk = flat, logsTool = flat, events = flat, host = flat } = {}) {
  return (
    block(LOGS_HOST, samples(LOGS_LEAF, logs)) +
    block(LOGS_SDK, samples(LOGS_LEAF, sdk)) +
    block(RELAY, [
      ...samples(TOOL_LOGS, logsTool),
      ...samples(TOOL_EVENTS, events),
      ...samples(MCP, repeat('2000000')),
    ]) +
    block(HOST, samples(LEAF, host))
  );
}

for (const [label, candidate, row] of [
  ['the host logsv2 rows', logsOutput({ logs: slower }), `${LOGS_HOST} ${LOGS_LEAF}`],
  ['the SDK v2 logs rows', logsOutput({ sdk: slower }), `${LOGS_SDK} ${LOGS_LEAF}`],
  [
    'the logs operation of the telemetry tool',
    logsOutput({ logsTool: slower }),
    `${RELAY} ${TOOL_LOGS}`,
  ],
]) {
  test(`${label} fail when every sample is slower, by under 5%, where +10% would pass them`, (t) => {
    const run = invocation(t, { baseline: logsOutput(), candidate, required: logsRequired });
    const result = run();
    assert.equal(result.status, 1, result.stderr);
    assert.equal(
      result.stderr.trim(),
      `Action benchmark budget: ${row}: logs row slower than the baseline (median ns/op 102 -> 107, p=0.008; no regression allowed)`,
    );

    // Rule 28: replay the same files with only the logs check removed.
    const control = run(false, true);
    assert.equal(control.status, 0, control.stderr);
  });
}

test('a candidate sample that only ties the slowest of the baseline still overlaps it', (t) => {
  const result = invocation(t, {
    baseline: output({ host: ['100', '101', '102', '103', '184'] }),
    candidate: output({ host: ['184', '185', '186', '187', '188'] }),
  })();
  assert.equal(result.status, 0, result.stderr);
  assert.match(result.stdout, /^::warning .* 102 -> 186 .*, p=0\.016: the samples overlap/m);
});

test('a logs row that its own rule fails is not also warned as passed', (t) => {
  const result = invocation(t, {
    baseline: logsOutput(),
    candidate: logsOutput({ logs: ['102.5', '115', '116', '117', '118'] }),
    required: logsRequired,
  })();
  assert.equal(result.status, 1, result.stderr);
  assert.match(result.stderr, /logs row slower than the baseline .*p=0\.032/);
  assert.ok(!result.stdout.includes('::warning'), result.stdout);
});

test('rows that are not logs rows are held to +10% only', (t) => {
  const result = invocation(t, {
    baseline: logsOutput(),
    candidate: logsOutput({ events: slower, host: slower }),
    required: logsRequired,
  })();
  assert.equal(result.status, 0, result.stderr);
});

test('a logs row whose samples overlap the baseline is not a regression, and nor is a faster one', (t) => {
  const baseline = logsOutput({
    logs: ['100', '104', '108', '112', '116'],
    sdk: ['100', '101', '102', '103', '104'],
  });
  const candidate = logsOutput({
    logs: ['102', '106', '110', '114', '118'],
    sdk: ['90', '91', '92', '93', '94'],
  });
  const result = invocation(t, { baseline, candidate, required: logsRequired })();
  assert.equal(result.status, 0, result.stderr);
});

test('a run measured once for both snapshots has no regression to report on a logs row', (t) => {
  const same = logsOutput({ logs: ['103', '101', '109', '100', '107'] });
  const result = invocation(t, { baseline: same, candidate: same, required: logsRequired })();
  assert.equal(result.status, 0, result.stderr);
});

// The three outcomes of a median above +10%. The overlapping samples with p=0.032 are those of the nightly run
// 52725922168; those with p=0.55 are of 52088400629.
test('a median above +10% fails where the samples are apart, warns where they overlap at p < 0.05, else says nothing', (t) => {
  const baseline = output({
    host: ['9038738', '9053784', '9178657', '9237607', '9061950'],
    sibling: ['12456', '11947', '12726', '11606', '12110'],
  });
  const rows = {
    host: ['11365336', '9606365', '10404917', '9170694', '11282340'],
    sibling: ['11597', '11684', '13535', '14463', '16301'],
  };
  const warning = `::warning title=Action benchmark budget::${HOST} ${LEAF}: median ns/op 9061950 -> 10404917 (+14.81…%25; limit +10%25), p=0.032: the samples overlap, not failed`;
  const warnings = (result) => result.stdout.split('\n').filter((line) => line.startsWith('::'));

  const red = invocation(t, { baseline, candidate: output({ ...rows, sdk: repeat('9000') }) })();
  assert.equal(red.status, 1, red.stderr);
  assert.equal(
    red.stderr.trim(),
    `Action benchmark budget: ${SDK} ${LEAF}: median ns/op 4000 -> 9000 (+125.00%; limit +10%)`,
  );
  assert.deepEqual(warnings(red), [warning]);

  const green = invocation(t, { baseline, candidate: output(rows) })();
  assert.equal(green.status, 0, green.stderr);
  assert.deepEqual(warnings(green), [warning]);
});

// The samples of the nightly run 52088400629, where six medians were more than 10% up: three of them by the spread of the
// runner alone (benchstat: p=0.55, 0.15, 0.69), and one by the eleven actions that the Kubernetes plugin gained (p=0.008).
test('a median above +10% fails only where every sample is slower than every baseline sample', (t) => {
  const SIGNALS = 'github.com/omniviewdev/plugin-sdk/pkg/signals';
  const RESOURCE = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource';
  const names = {
    marshal: 'BenchmarkFrameProto/series-10000-grid/marshal',
    projection: 'BenchmarkActionBaselineMCPProjection',
    stream: 'BenchmarkInvokePrepared/TrackedStream',
    fetch: 'BenchmarkActionBaselineCatalogAdmission/ColdFetch',
  };
  const night = (rows) =>
    block(SIGNALS, samples(names.marshal, rows.marshal)) +
    block(RELAY, [
      ...samples(names.projection, rows.projection),
      ...samples(MCP, repeat('2000000')),
    ]) +
    block(RESOURCE, [...samples(names.stream, rows.stream), ...samples(names.fetch, rows.fetch)]);
  const result = invocation(t, {
    required: `${SIGNALS} ${names.marshal}\n${RELAY} ${names.projection}\n${RELAY} ${MCP}\n${RESOURCE} ${names.stream}\n${RESOURCE} ${names.fetch}\n`,
    baseline: night({
      marshal: ['12456', '11947', '12726', '11606', '12110'],
      projection: ['2683327', '2696479', '2851260', '2781800', '2733742'],
      stream: ['6434019', '9090782', '5558693', '8227425', '4023263'],
      fetch: ['2588626', '2576765', '2647910', '2566007', '2637674'],
    }),
    candidate: night({
      marshal: ['11597', '11684', '13535', '14463', '16301'],
      projection: ['2742076', '2696853', '3194627', '3430026', '3422050'],
      stream: ['13516730', '19384789', '10247763', '3594368', '3783959'],
      fetch: ['2977430', '2957333', '2909408', '2922171', '2919844'],
    }),
  })();
  assert.equal(result.status, 1, result.stderr);
  assert.equal(
    result.stderr.trim(),
    `Action benchmark budget: ${RESOURCE} ${names.fetch}: median ns/op 2588626 -> 2922171 (+12.88…%; limit +10%)`,
  );
});

test('the comparison fails when benchstat drops a sample but exits zero', (t) => {
  const candidate = baselineOutput.replace(
    firstSample,
    firstSample.replace('\t1000\t', '\t9223372036854775808\t'),
  );
  const benchstatDiagnostic = 'candidate.txt:5: parsing iteration count: value out of range';
  const result = invocation(t, { candidate, benchstatDiagnostic })();
  assert.equal(result.status, 1, result.stderr);
  assert.match(result.stderr, /benchstat reported diagnostics/);
  assert.ok(result.stderr.includes(benchstatDiagnostic), result.stderr);
});
