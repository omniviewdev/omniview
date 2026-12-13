import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const checkout = fileURLToPath(new URL('../../', import.meta.url));
const runner = fileURLToPath(new URL('./action-benchmarks.sh', import.meta.url));

// Go can return success for a skipped export or without all benchmark samples.
// Use synthetic stdout so these checks need neither external worktrees nor Go.
const fakeGo = `#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  version)
    printf 'go version test-toolchain linux/amd64\n'
    ;;
  *TestActionBaselineKubernetesCatalogFixture*)
    if [[ $SCENARIO != skip-export ]]; then
      printf '{"catalog":"fresh fixture"}\n' > "$OMNIVIEW_ACTION_BASELINE_CATALOG_OUT"
    fi
    ;;
  *TestActionBaselineKubernetesRBACPages*)
    if [[ $SCENARIO != skip-rbac-export ]]; then
      printf '{"pages":"fresh fixture"}\n' > "$OMNIVIEW_ACTION_RBAC_PAGES_OUT"
    fi
    ;;
  *' -bench '*)
    # These scenarios exercise the Kubernetes report gate, not later packages.
    [[ $2 == ./pkg/plugin/resource ]] || exit 99
    cat -- "$KUBERNETES_STDOUT"
    ;;
  *)
    printf 'Unexpected go invocation: %s\n' "$*" >&2
    exit 1
    ;;
esac
`;

const pageLatency = 'BenchmarkActionBaselineKubernetesRBACPageLatency/';
const pageEight = `${pageLatency}page-size=8`;
const kubeCases = [
  'BenchmarkActionBaselineKubernetesDiscovery/assemble',
  'BenchmarkActionBaselineKubernetesDiscovery/lookup',
  pageEight,
  `${pageLatency}page-size=32`,
  `${pageLatency}page-size=64`,
  'BenchmarkRBACPermissionsProjection/32-rules',
  'BenchmarkRBACPermissionsProjection/256-rules',
  'BenchmarkWorkloadRBACFilterWindows/all-targets-cached',
  'BenchmarkWorkloadRBACFilterWindows/search-group-state-cached',
  'BenchmarkWorkloadRBACFilterWindows/rotating-role-filters-cached',
  'BenchmarkWorkloadRBACFilterWindows/rotating-role-filters-fresh',
];

function kubeReport(scenario) {
  const pkg = 'github.com/omniview/kubernetes/pkg/plugin/resource';
  const lines = ['goos: linux', 'goarch: arm64', `pkg: ${pkg}`];
  if (scenario !== 'no-cpu') lines.push('cpu: test CPU');
  for (const name of kubeCases) {
    const repetitions = name === pageEight && scenario === 'short-family' ? 4 : 5;
    for (let trial = 0; trial < repetitions; trial++) {
      const fault = trial === 2 && name === pageEight;
      const metrics = [1, 'ns/op', 0, 'B/op', 0, 'allocs/op'];
      if (name.startsWith(pageLatency) && !(fault && scenario === 'missing-p95')) {
        metrics.push(fault && scenario === 'high-p95' ? 200_000_001 : 200_000_000, 'p95-ns/page');
      }
      lines.push([`${name}-2`, 10, ...metrics].join('\t'));
    }
  }
  lines.push(`ok\t${pkg}\t0.1s`);
  return `${lines.join('\n')}\n`;
}

function runScenario(t, scenario) {
  const dir = mkdtempSync(path.join(tmpdir(), 'action-benchmarks-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(path.join(dir, 'go'), fakeGo, { mode: 0o755 });
  const kubeStdout = path.join(dir, 'kube stdout');
  writeFileSync(kubeStdout, kubeReport(scenario));
  const output = path.join(dir, 'benchmark output');
  mkdirSync(output);
  const stale = path.join(output, 'kubernetes-catalog.json');
  const stalePages = path.join(output, 'kubernetes-rbac-pages.json');
  writeFileSync(stale, '{"catalog":"prior invocation"}\n');
  writeFileSync(stalePages, '{"pages":"prior invocation"}\n');
  const result = spawnSync('bash', [runner, checkout, checkout, checkout, output], {
    cwd: dir,
    encoding: 'utf8',
    timeout: 5_000,
    env: {
      ...process.env,
      PATH: `${dir}${path.delimiter}${process.env.PATH}`,
      OMNIVIEW_ACTION_BASELINE_CATALOG: stale,
      OMNIVIEW_ACTION_BASELINE_CATALOG_OUT: stale,
      OMNIVIEW_ACTION_RBAC_PAGES: stalePages,
      OMNIVIEW_ACTION_RBAC_PAGES_OUT: stalePages,
      KUBERNETES_STDOUT: kubeStdout,
      SCENARIO: scenario,
    },
  });
  if (result.error) throw result.error;
  assert.equal(result.status, 1, result.stderr);
  assert.equal(existsSync(path.join(output, 'benchmarks.txt')), false);
  const stage = readdirSync(output).find((name) => name.startsWith('incomplete.'));
  assert.ok(stage, result.stderr);
  return { stderr: result.stderr, incomplete: path.join(output, stage) };
}

test('a skipped Kubernetes export cannot reuse a catalog from an earlier invocation', (t) => {
  assert.match(runScenario(t, 'skip-export').stderr, /Kubernetes catalog export produced no fixture/);
});

test('a skipped Kubernetes RBAC export cannot reuse pages from an earlier invocation', (t) => {
  assert.match(runScenario(t, 'skip-rbac-export').stderr, /Kubernetes RBAC page export produced no fixture/);
});

test('four benchmark samples do not pass when Go reports package success', (t) => {
  assert.match(runScenario(t, 'short-family').stderr, /BenchmarkActionBaselineKubernetesRBACPageLatency\/page-size=8: got 4 samples, want 5/);
});

test('an RBAC sample without its page p95 does not pass', (t) => {
  assert.match(runScenario(t, 'missing-p95').stderr, /BenchmarkActionBaselineKubernetesRBACPageLatency\/page-size=8: missing or invalid p95-ns\/page/);
});

test('one over-budget RBAC p95 fails despite a low iteration average and preserves the sample', (t) => {
  const { stderr, incomplete } = runScenario(t, 'high-p95');
  assert.match(stderr, /BenchmarkActionBaselineKubernetesRBACPageLatency\/page-size=8: p95 200000001 ns\/page exceeds 200000000 ns\/page/);
  assert.match(readFileSync(path.join(incomplete, 'package.txt'), 'utf8'),
    /^BenchmarkActionBaselineKubernetesRBACPageLatency\/page-size=8-2[^\n]*200000001\tp95-ns\/page/m);
});

test('a package without a CPU header and with p95 at the limit reaches the next package', (t) => {
  const { stderr, incomplete } = runScenario(t, 'no-cpu');
  assert.match(stderr, /go test failed in .*: \.\/pkg\/action\b/);
  assert.match(readFileSync(path.join(incomplete, 'benchmarks.txt'), 'utf8'),
    /^BenchmarkActionBaselineKubernetesDiscovery\/assemble-2\b/m);
  assert.match(readFileSync(path.join(incomplete, 'manifest.txt'), 'utf8'),
    /^cpu\.github\.com\/omniview\/kubernetes\/pkg\/plugin\/resource=unavailable$/m);
});
