import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const checkout = fileURLToPath(new URL('../../', import.meta.url));
const runner = fileURLToPath(new URL('./action-benchmarks.sh', import.meta.url));
const comparator = fileURLToPath(new URL('./action-budgets.mjs', import.meta.url));
const variants = ['baseline', 'candidate'];

// Emit an actual executable when Go is asked to compile a package. Its bytes
// and execution trace let the tests distinguish compile, measure and reuse.
const fakeGo = `#!/usr/bin/env bash
set -euo pipefail
variant=baseline
if [[ $PWD == "$CANDIDATE_ROOT/"* ]]; then variant=candidate; fi
case "$*" in
  version)
    printf 'go version test-toolchain linux/arm64\\n'
    ;;
  *TestActionBaselineKubernetesCatalogFixture*)
    printf '%s catalog export\\n' "$variant" >> "$PROBE_LOG"
    if [[ $SCENARIO != skip-export ]]; then
      catalog='fresh fixture'
      if [[ $SCENARIO == changed-catalog && $variant == candidate ]]; then catalog='changed fixture'; fi
      printf '{"catalog":"%s"}\\n' "$catalog" > "$OMNIVIEW_ACTION_BASELINE_CATALOG_OUT"
    fi
    ;;
  *TestActionBaselineKubernetesRBACPages*)
    printf '%s RBAC export\\n' "$variant" >> "$PROBE_LOG"
    if [[ $SCENARIO != skip-rbac-export ]]; then
      printf '{"pages":"fresh fixture"}\\n' > "$OMNIVIEW_ACTION_RBAC_PAGES_OUT"
    fi
    ;;
  *TestActionBaselineColdCatalogP95*)
    printf '%s cold catalog\\n' "$variant" >> "$PROBE_LOG"
    grep -q 'fixture' "$OMNIVIEW_ACTION_BASELINE_CATALOG"
    if [[ $SCENARIO == failed-probe && $variant == baseline ]]; then
      printf 'seeded cold catalog p95 failure\\n'
      exit 1
    fi
    printf '%s\\n' '--- PASS: TestActionBaselineColdCatalogP95 (0.00s)'
    ;;
  *TestActionBaselineWarmPageP95*)
    printf '%s warm RBAC\\n' "$variant" >> "$PROBE_LOG"
    grep -q 'fixture' "$OMNIVIEW_ACTION_RBAC_PAGES"
    printf '%s\\n' '--- PASS: TestActionBaselineWarmPageP95 (0.00s)'
    ;;
  'test -c -trimpath -buildvcs=false -o '*)
    [[ $# == 7 ]]
    package=\${7#./}
    report="$REPORTS/$package/benchmark.txt"
    if [[ $variant == candidate && -s $REPORTS/$package/candidate.txt ]]; then
      report="$REPORTS/$package/candidate.txt"
    fi
    [[ -s $report ]]
    {
      printf '%s\\n' '#!/usr/bin/env bash' 'set -euo pipefail'
      printf 'package=%q\\nreport=%q\\nrun_log=%q\\nfixture_log=%q\\nSCENARIO=%q\\n' "$package" "$report" "$RUN_LOG" "$FIXTURE_LOG" "$SCENARIO"
      cat <<'TEST_PROGRAM'
arguments=" $* "
[[ "$arguments" == *' -test.benchtime=500ms '* &&
   "$arguments" == *' -test.cpu=2 '* && "$arguments" == *' -test.run=^$ '* &&
   "$arguments" == *' -test.short '* && "$arguments" == *' -test.benchmem '* ]]
selection= skip= count=
for arg; do
  case $arg in
    -test.bench=*) selection=\${arg#*=} ;;
    -test.skip=*) skip=\${arg#*=} ;;
    -test.count=*) count=\${arg#*=} ;;
  esac
done
# Five samples from one run, or one of them from each of five runs.
[[ $count == 5 || $count == 1 ]]
[[ -n $selection ]]
if [[ \${SCENARIO-} == held ]]; then
  # A process that goes on executing the program of this round: a copy of bash, which is bash under any name, waiting at a pipe.
  cp -- "$BASH" "$0.held" && mv -f -- "$0.held" "$0"
  [[ -p $0.pipe ]] || mkfifo -- "$0.pipe"
  "$0" -c 'read -r -t 30 <>"$1"' held "$0.pipe" </dev/null >/dev/null 2>&1 &
  printf '%s\\n' "$!" >> "$run_log.holders"
  for ((i = 0; i < 100; i++)); do [[ /proc/$!/exe -ef $0 ]] && break; sleep 0.05; done
  [[ /proc/$!/exe -ef $0 ]] || { echo 'the holder does not execute the program' >&2; exit 1; }
fi
printf '%s %s\\n' "$package" "\${report##*/}" >> "$run_log"
if [[ $package == backend/pkg/plugin/resource ]]; then
  cat -- "$OMNIVIEW_ACTION_BASELINE_CATALOG" >> "$fixture_log"
else
  [[ -z \${OMNIVIEW_ACTION_BASELINE_CATALOG-} ]]
fi
# Translate Go's anchored slash components into full-name patterns for these fixtures.
BENCH_SELECTION="$selection" BENCH_SKIP="$skip" BENCH_COUNT="$count" awk '
  BEGIN {
    selection = ENVIRON["BENCH_SELECTION"]
    skip = ENVIRON["BENCH_SKIP"]
    gsub(/\\$\\/\\^/, "/", selection)
    gsub(/\\$\\/\\^/, "/", skip)
  }
  function matches(name, pattern) {
    do {
      if (name ~ pattern) return 1
    } while (sub("/[^/]+$", "", name))
    return 0
  }
  /^Benchmark/ {
    name = $1
    sub(/-2$/, "", name)
    if (!matches(name, selection) || (skip != "" && matches(name, skip))) next
    if (++printed[name] > ENVIRON["BENCH_COUNT"]) next
  }
  { print }
' "$report"
TEST_PROGRAM
    } > "$6"
    chmod +x "$6"
    ;;
  *)
    printf 'Unexpected go invocation: %s\\n' "$*" >&2
    exit 1
    ;;
esac
`;

const host = 'github.com/omniviewdev/omniview';
const sdk = 'github.com/omniviewdev/plugin-sdk';
const kube = 'github.com/omniview/kubernetes';
const kubePackage = 'pkg/plugin/resource';
const resourcePackage = 'backend/pkg/plugin/resource';
const registryPackage = 'backend/pkg/actions';
const pageLatency = 'BenchmarkActionBaselineKubernetesRBACPageLatency';
const pageEight = `${pageLatency}/page-size=8`;
const family = (name, ...leaves) => leaves.map((leaf) => `${name}/${leaf}`);
const packages = [
  [
    kube,
    kubePackage,
    [
      ...family('BenchmarkActionBaselineKubernetesDiscovery', 'assemble', 'lookup'),
      ...family(pageLatency, 'page-size=8', 'page-size=32', 'page-size=64'),
      ...family('BenchmarkRBACPermissionsProjection', '32-rules', '256-rules'),
    ],
  ],
  [
    sdk,
    'pkg/action',
    [
      'BenchmarkValidate',
      'BenchmarkDescriptorDigest',
      ...family(
        'BenchmarkActionBaselineCatalogValidation',
        'Single',
        'Catalog500',
        'Catalog500RejectLastDepth',
      ),
      ...family('BenchmarkActionBaselineDescriptorDigest', 'Single', 'Catalog500', 'RejectDepth'),
      ...family(
        'BenchmarkD4Validation',
        'AdmitSchema',
        'RejectInvertedExactBounds',
        'ValidateRawExact',
        'ValidateCompiledRawExact',
        'ValidateTaggedExact',
        'ValidateCompiledTaggedExact',
        'RejectInstanceWorkBudget',
        'RejectNumberBudget',
      ),
    ],
  ],
  [
    sdk,
    'pkg/signals',
    [
      'BenchmarkFrameBuildValidate/series-10000-grid',
      'BenchmarkFrameProto/series-10000-grid/marshal',
      'BenchmarkFrameWindowJSON/series-10000-grid/encode',
    ],
  ],
  [host, 'backend/pkg/access', ['BenchmarkReach/targets=50/clusters=5']],
  [
    host,
    'backend/pkg/agentout',
    [
      ...family('BenchmarkFit', 'list-whole/rows=170', 'list-cut/rows=5000', 'object/pods=170'),
      ...family('BenchmarkQuote', 'tags/32KiB', 'plain/32KiB', 'colors/32KiB'),
      ...family('BenchmarkRedact', 'clean/32KiB', 'credentials/32KiB'),
    ],
  ],
  [
    host,
    'backend/pkg/checks',
    [
      'BenchmarkIncremental/checks=50',
      'BenchmarkFullPass/objects=100000/workers=2',
      'BenchmarkRelist',
      'BenchmarkStoreApply/clear-of-a-subject-with-no-finding',
      'BenchmarkStoreFindings/nothing-changed',
    ],
  ],
  [
    host,
    'backend/pkg/graphextract',
    family('BenchmarkSelectorChange', 'indexed/distinct', 'scan/distinct'),
  ],
  [
    host,
    'backend/pkg/graphquery',
    [
      ...[
        'History/page=1000',
        'Neighbourhood/now/depth=2',
        'Neighbourhood/at-7d/depth=2',
        'Find/with-removed',
        'Changes/first-page',
        'Changes/next-page',
        'Statement/names',
        'Statement/relationships',
        'ActionRuns/page=50',
      ].map((read) => `BenchmarkGraphRead/${read}/seam`),
      'BenchmarkWatchCommitted/idle=1000',
      'BenchmarkWatchFanout/watches=1000',
      'BenchmarkWatchCommitToNudge',
      'BenchmarkWatchCommitToNext',
      ...family('BenchmarkWatchMemory/watches=1000', 'distinct-entries', 'one-entry'),
      'BenchmarkWatchBurst/connection',
    ],
  ],
  [
    host,
    registryPackage,
    [
      'BenchmarkRegistryLookup',
      'BenchmarkRegistryList',
      ...family('BenchmarkCatalogAdmit', '64-types', '512-types'),
    ],
  ],
  [
    host,
    'backend/pkg/activity',
    [
      ...family('BenchmarkActivityProgressPersist', 'runs=1', 'runs=4'),
      ...family('BenchmarkActionBaselineProgressPersistence', 'runs=1', 'runs=4'),
    ],
  ],
  [
    host,
    'internal/mcprelay',
    [
      'BenchmarkActionBaselineMCPProjection',
      'BenchmarkMCPProjection',
      ...family('BenchmarkActionBaselineGroupedDiscovery', 'ToolList', 'Catalog'),
      'BenchmarkActionBaselineListedBytes',
      'BenchmarkPolicyUpdate',
    ],
  ],
  [
    host,
    resourcePackage,
    [
      ...family('BenchmarkInvokePrepared', 'Unary', 'Stream', 'TrackedUnary', 'TrackedStream'),
      ...family(
        'BenchmarkActionBaselineRPC',
        'Readiness/WarmCheck',
        'Unary/ColdDiscovery',
        'Stream/ColdDiscovery',
        'TrackedUnary/ColdDiscovery',
        'TrackedStream/ColdDiscovery',
        'Unary/StaleDescriptor',
        'Stream/OpenAndCancel',
      ),
      ...family('BenchmarkActionBaselineCatalogAdmission', 'ColdFetch', 'Fetched'),
      ...family(
        'BenchmarkActionBaselineCatalogDiscovery',
        'ColdObservation',
        'RetainedObservation',
      ),
      ...family('BenchmarkGraphIngest', 'upsertOf', 'edges', 'project'),
      'BenchmarkGraphIngestSelectors/relabel/distinct',
    ],
  ],
];

function benchmarkReport(module, pkg, names, scenario) {
  const lines = ['goos: linux', 'goarch: arm64', `pkg: ${module}/${pkg}`];
  if (pkg !== kubePackage || scenario !== 'no-cpu') lines.push('cpu: test CPU');
  const unlisted = {
    'pkg/signals': ['BenchmarkFrameProto/series-10000-grid-3-decimals/marshal'],
    'backend/pkg/checks': ['BenchmarkIncremental/checks=50/prefilter=off'],
  };
  for (const name of names.concat(unlisted[pkg] ?? [])) {
    const repetitions = name === pageEight && scenario === 'short-family' ? 4 : 5;
    const ns =
      name === 'BenchmarkRegistryLookup' && scenario === 'regression'
        ? 111
        : name === 'BenchmarkMCPProjection' && scenario === 'high-mcp'
          ? 5_000_001
          : 100;
    for (let trial = 0; trial < repetitions; trial++) {
      const fault = trial === 2 && name === pageEight;
      const metrics = [ns, 'ns/op', 0, 'B/op', 0, 'allocs/op'];
      if (name.startsWith(`${pageLatency}/`) && !(fault && scenario === 'missing-p95')) {
        metrics.push(fault && scenario === 'high-p95' ? 200_000_001 : 200_000_000, 'p95-ns/page');
      }
      lines.push([`${name}-2`, 10, ...metrics].join('\t'));
    }
  }
  return `${lines.join('\n')}\nPASS\n`;
}

function runScenario(t, scenario, { paired = false, status = 1 } = {}) {
  const dir = mkdtempSync(path.join(tmpdir(), 'action-benchmarks-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(path.join(dir, 'go'), fakeGo, { mode: 0o755 });
  writeFileSync(path.join(dir, 'benchstat'), '#!/bin/sh\nexit 0\n', { mode: 0o755 });
  const reports = path.join(dir, 'reports');
  for (const [module, pkg, names] of packages) {
    const packageDir = path.join(reports, pkg);
    mkdirSync(packageDir, { recursive: true });
    const seeded = pkg === registryPackage && ['regression', 'new-row', 'held'].includes(scenario);
    // `new-row`: the candidate has a benchmark that the baseline's binary does not run yet.
    const older =
      seeded && scenario === 'new-row'
        ? names.filter((name) => name !== 'BenchmarkRegistryList')
        : names;
    writeFileSync(
      path.join(packageDir, 'benchmark.txt'),
      benchmarkReport(module, pkg, older, seeded ? '' : scenario),
    );
    if (seeded) {
      writeFileSync(
        path.join(packageDir, 'candidate.txt'),
        benchmarkReport(module, pkg, names, scenario),
      );
    }
  }
  const output = path.join(dir, 'benchmark output');
  mkdirSync(output);
  const stale = path.join(output, 'kubernetes-catalog.json');
  const stalePages = path.join(output, 'kubernetes-rbac-pages.json');
  writeFileSync(stale, '{"catalog":"prior invocation"}\n');
  writeFileSync(stalePages, '{"pages":"prior invocation"}\n');
  const roots = variants.flatMap((variant) => {
    const variantRoot = path.join(dir, variant);
    mkdirSync(variantRoot);
    if (paired) {
      mkdirSync(path.join(output, variant));
      writeFileSync(path.join(output, variant, 'source-manifest.txt'), `source=${variant}\n`);
    }
    return ['host', 'sdk', 'kubernetes'].map((repo) => {
      const root = path.join(variantRoot, repo);
      symlinkSync(checkout, root, 'dir');
      return root;
    });
  });

  const runLog = path.join(dir, 'runs.txt');
  const probeLog = path.join(dir, 'probes.txt');
  const fixtureLog = path.join(dir, 'fixtures.txt');
  const env = {
    ...process.env,
    PATH: `${dir}${path.delimiter}${process.env.PATH}`,
    OMNIVIEW_ACTION_BASELINE_CATALOG: stale,
    OMNIVIEW_ACTION_BASELINE_CATALOG_OUT: stale,
    OMNIVIEW_ACTION_RBAC_PAGES: stalePages,
    OMNIVIEW_ACTION_RBAC_PAGES_OUT: stalePages,
    CANDIDATE_ROOT: path.join(dir, 'candidate'),
    REPORTS: reports,
    RUN_LOG: runLog,
    PROBE_LOG: probeLog,
    FIXTURE_LOG: fixtureLog,
    SCENARIO: scenario,
    ...(scenario === 'held' && { GITHUB_ACTIONS: 'true' }),
  };
  const args = paired ? ['--paired', ...roots] : roots.slice(0, 3);
  const result = spawnSync('bash', [runner, ...args, output], {
    cwd: dir,
    encoding: 'utf8',
    timeout: 20_000,
    env,
  });
  if (result.error) throw result.error;
  assert.equal(result.status, status, result.stderr);

  const stage = readdirSync(output).find((name) => name.startsWith('incomplete.'));
  if (status !== 0) {
    assert.ok(stage, result.stderr);
    assert.equal(existsSync(path.join(output, paired ? 'candidate' : '', 'benchmarks.txt')), false);
  } else {
    assert.equal(stage, undefined, result.stderr);
  }
  return {
    stdout: result.stdout,
    stderr: result.stderr,
    incomplete: stage && path.join(output, stage),
    output,
    dir,
    env,
    runs: () => readFileSync(runLog, 'utf8').trim().split('\n').sort(),
    runsOf: (pkg) =>
      readFileSync(runLog, 'utf8')
        .split('\n')
        .filter((line) => line.startsWith(`${pkg} `)),
    probes: () => readFileSync(probeLog, 'utf8').trim().split('\n').sort(),
    fixtures: () =>
      readFileSync(fixtureLog, 'utf8')
        .trim()
        .split('\n')
        .map((line) => JSON.parse(line).catalog),
  };
}

function variantEvidence(run, variant, file) {
  return readFileSync(path.join(run.output, variant, file), 'utf8');
}

function manifestValue(run, variant, field) {
  const prefix = `${field}=`;
  return variantEvidence(run, variant, 'manifest.txt')
    .split('\n')
    .find((line) => line.startsWith(prefix))
    ?.slice(prefix.length);
}

function compare(run, status = 1) {
  const result = spawnSync(
    process.execPath,
    [
      comparator,
      path.join(run.output, 'baseline', 'benchmarks.txt'),
      path.join(run.output, 'candidate', 'benchmarks.txt'),
      path.join(run.output, 'candidate', 'required-benchmarks.txt'),
    ],
    { cwd: run.dir, encoding: 'utf8', timeout: 5_000, env: run.env },
  );
  if (result.error) throw result.error;
  assert.equal(result.status, status, result.stderr);
  return status === 0 ? result.stdout : result.stderr;
}

const allRuns = packages.map(([, pkg]) => `${pkg} benchmark.txt`);
const allProbes = variants
  .flatMap((variant) =>
    ['catalog export', 'RBAC export', 'cold catalog', 'warm RBAC'].map(
      (probe) => `${variant} ${probe}`,
    ),
  )
  .sort();

test('a skipped Kubernetes export cannot reuse a catalog from an earlier invocation', (t) => {
  assert.match(
    runScenario(t, 'skip-export').stderr,
    /Kubernetes catalog export produced no fixture/,
  );
});

test('a skipped Kubernetes RBAC export cannot reuse pages from an earlier invocation', (t) => {
  assert.match(
    runScenario(t, 'skip-rbac-export').stderr,
    /Kubernetes RBAC page export produced no fixture/,
  );
});

test('four benchmark samples do not pass when Go reports package success', (t) => {
  assert.match(
    runScenario(t, 'short-family').stderr,
    /BenchmarkActionBaselineKubernetesRBACPageLatency\/page-size=8: got 4 samples, want 5/,
  );
});

test('an RBAC sample without its page p95 does not pass', (t) => {
  assert.match(
    runScenario(t, 'missing-p95').stderr,
    /BenchmarkActionBaselineKubernetesRBACPageLatency\/page-size=8: missing or invalid p95-ns\/page/,
  );
});

test('one over-budget RBAC p95 fails despite a low iteration average and preserves the sample', (t) => {
  const { stderr, incomplete } = runScenario(t, 'high-p95');
  assert.match(
    stderr,
    /BenchmarkActionBaselineKubernetesRBACPageLatency\/page-size=8: p95 200000001 ns\/page exceeds 200000000 ns\/page/,
  );
  assert.match(
    readFileSync(path.join(incomplete, 'package.txt'), 'utf8'),
    /^BenchmarkActionBaselineKubernetesRBACPageLatency\/page-size=8-2[^\n]*200000001\tp95-ns\/page/m,
  );
});

test('standalone accepts a missing CPU header and page p95 at the limit', (t) => {
  const run = runScenario(t, 'no-cpu', { status: 0 });
  assert.match(
    variantEvidence(run, '', 'benchmarks.txt'),
    /^BenchmarkActionBaselineKubernetesDiscovery\/assemble-2\b/m,
  );
  assert.match(
    variantEvidence(run, '', 'manifest.txt'),
    /^cpu\.github\.com\/omniview\/kubernetes\/pkg\/plugin\/resource=unavailable$/m,
  );
  assert.deepEqual(run.runs(), [...allRuns].sort());
});

test('identical executables are measured once and still face the absolute MCP cap', (t) => {
  const run = runScenario(t, 'high-mcp', { paired: true, status: 0 });
  assert.deepEqual(run.runs(), [...allRuns].sort());
  assert.deepEqual(run.probes(), allProbes);
  assert.deepEqual(run.fixtures(), ['fresh fixture']);
  assert.equal(
    variantEvidence(run, 'baseline', 'benchmarks.txt'),
    variantEvidence(run, 'candidate', 'benchmarks.txt'),
  );
  assert.equal(variantEvidence(run, 'candidate', 'source-manifest.txt'), 'source=candidate\n');
  for (const [module, pkg] of packages) {
    const imported = `${module}/${pkg}`;
    const digest = manifestValue(run, 'candidate', `executable_sha256.${imported}`);
    assert.match(digest, /^[a-f0-9]{64}$/);
    assert.equal(digest, manifestValue(run, 'baseline', `executable_sha256.${imported}`));
    assert.equal(
      manifestValue(run, 'candidate', `measurement.${imported}`),
      'identical executable measured once; source=baseline/benchmarks.txt',
    );
    assert.ok(
      run.stderr.includes(
        `${imported}: identical executable measured once (sha256=${digest}; source=baseline/benchmarks.txt)`,
      ),
    );
  }
  assert.match(compare(run), /BenchmarkMCPProjection: median 5000001 ns\/op exceeds 5 ms/);
});

test('a benchmark the baseline does not have yet is sampled for the candidate alone and compared as new', (t) => {
  const run = runScenario(t, 'new-row', { paired: true, status: 0 });
  assert.match(compare(run, 0), /BenchmarkRegistryList: new, no baseline to compare with/);
});

test('a changed executable gets independent samples and exposes the seeded regression', (t) => {
  const run = runScenario(t, 'regression', { paired: true, status: 0 });
  assert.deepEqual(
    run.runsOf(registryPackage),
    Array(5)
      .fill([`${registryPackage} benchmark.txt`, `${registryPackage} candidate.txt`])
      .flat(),
    'one sample of each side in turn, so that a slow stretch of the machine falls on both',
  );
  assert.deepEqual(run.probes(), allProbes);
  const key = `${host}/${registryPackage}`;
  assert.notEqual(
    manifestValue(run, 'baseline', `executable_sha256.${key}`),
    manifestValue(run, 'candidate', `executable_sha256.${key}`),
  );
  assert.equal(
    manifestValue(run, 'candidate', `measurement.${key}`),
    'measured; executable differs',
  );
  const samples = variantEvidence(run, 'candidate', 'benchmarks.txt').match(
    /^BenchmarkRegistryLookup-2\t10\t111\tns\/op/gm,
  );
  assert.equal(samples?.length, 5);
  assert.match(
    compare(run),
    /BenchmarkRegistryLookup: median ns\/op 100 -> 111 \(\+11\.00%; limit \+10%\)/,
  );
});

// Only Linux refuses to write a program that a process executes, and tells which process does.
test(
  'a program that is still executed after its round is ended and named, and the rounds go on',
  { skip: process.platform !== 'linux' },
  (t) => {
    const run = runScenario(t, 'held', { paired: true, status: 0 });
    const named =
      /pid \d+ still executed the program after its run: .*benchmark\.test -c .*\(parent \d+: /;
    assert.match(run.stderr, named);
    assert.match(run.stderr, /action-benchmarks: ending it/);
    assert.match(run.stdout, /^::warning title=A benchmark program was still running::pid \d+ /m);
    // Ended, not only written past: none of them executes anything any more.
    const holders = readFileSync(path.join(run.dir, 'runs.txt.holders'), 'utf8').trim().split('\n');
    assert.deepEqual(
      holders.filter((pid) => existsSync(`/proc/${pid}/exe`)),
      [],
    );
    assert.equal(run.runsOf(registryPackage).length, 10);
  },
);

test('a changed catalog prevents reuse for the resource package even with the same executable', (t) => {
  const run = runScenario(t, 'changed-catalog', { paired: true, status: 0 });
  assert.equal(run.runsOf(resourcePackage).length, 10);
  assert.deepEqual(run.fixtures(), Array(5).fill(['fresh fixture', 'changed fixture']).flat());
  const key = `${host}/${resourcePackage}`;
  assert.equal(
    manifestValue(run, 'baseline', `executable_sha256.${key}`),
    manifestValue(run, 'candidate', `executable_sha256.${key}`),
  );
  assert.notEqual(
    manifestValue(run, 'baseline', 'catalog_sha256'),
    manifestValue(run, 'candidate', 'catalog_sha256'),
  );
  assert.equal(
    manifestValue(run, 'candidate', `measurement.${key}`),
    'measured; catalog fixture differs',
  );
});

test('an absolute probe failure preserves evidence and does not stop the other probes', (t) => {
  const run = runScenario(t, 'failed-probe', { paired: true });
  assert.match(run.stderr, /one or more absolute probes failed/);
  assert.deepEqual(run.probes(), allProbes);
  assert.match(
    readFileSync(path.join(run.incomplete, 'baseline', 'cold-catalog.txt'), 'utf8'),
    /seeded cold catalog p95 failure/,
  );
  assert.match(
    readFileSync(path.join(run.incomplete, 'candidate', 'warm-rbac-page.txt'), 'utf8'),
    /--- PASS: TestActionBaselineWarmPageP95/,
  );
  assert.equal(existsSync(path.join(run.incomplete, 'work')), false);
});
