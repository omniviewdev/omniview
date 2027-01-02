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

  return (disableRelative = false) => {
    const entry = disableRelative
      ? [
          '--input-type=module',
          '-e',
          `import { main } from ${JSON.stringify(script.href)};
process.exitCode = main(process.argv.slice(1), () => undefined);`,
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

test('a candidate sample that only ties the slowest of the baseline still overlaps it', (t) => {
  const result = invocation(t, {
    baseline: output({ host: ['100', '101', '102', '103', '184'] }),
    candidate: output({ host: ['184', '185', '186', '187', '188'] }),
  })();
  assert.equal(result.status, 0, result.stderr);
  assert.match(result.stdout, /^::warning .* 102 -> 186 .*, p=0\.016: the samples overlap/m);
});
