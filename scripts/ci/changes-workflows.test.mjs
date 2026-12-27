// The two workflows that read the path classifier (.github/workflows/pr.yml, pr-checks.yml): which job reads which flag, the repository guard that runs on every pull request, and the gate
// (`UI checks`) that stays green when the classifier skipped its parts and red in every other case.
//
// The classifier itself is tested in changes.test.mjs, which needs no installed dependency and runs in the repository guard. This file reads the workflows with `yaml`, so it runs where the
// dependencies are installed (the job `UI lint and kit contracts`). Every "negative control" feeds the gate or the table the mistake it exists for; each was also seen to go red with the
// rule it names taken out (docs/ui-next/status/N24-D1.md).
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { parse } from 'yaml';

import { ALWAYS, GATED } from './changes.mjs';

const repo = fileURLToPath(new URL('../..', import.meta.url));
const WORKFLOWS = { 'pr.yml': '.github/workflows/pr.yml', 'pr-checks.yml': '.github/workflows/pr-checks.yml' };
// The path classifier and its table belong to PR Checks; pr.yml is the nightly workflow (N34).
const TABLE_FILES = ['pr-checks.yml'];
const text = Object.fromEntries(Object.entries(WORKFLOWS).map(([name, file]) => [name, readFileSync(path.join(repo, file), 'utf8')]));
const workflow = Object.fromEntries(Object.entries(text).map(([name, source]) => [name, parse(source)]));

const roots = [];
after(() => {
  for (const root of roots) rmSync(root, { recursive: true, force: true });
});

const jobOf = (file, id) => workflow[file].jobs[id];
const stepsOf = (file, id) => jobOf(file, id).steps ?? [];
const needsOf = (job) => (Array.isArray(job.needs) ? job.needs : job.needs === undefined ? [] : [job.needs]);

// The frontend a release or a channel build ships comes from the `ui` input of desktop-build.yml, and the host's Go tags follow it.
test('the desktop build ships the new UI with its Go tag unless a caller asks for the old one', () => {
  const read = (file) => parse(readFileSync(path.join(repo, '.github/workflows', file), 'utf8'));
  const desktop = read('desktop-build.yml');
  const shippedBy = (ui) => {
    // GitHub's `==`, `&&`, `||` and single-quoted strings read the same in JavaScript.
    const expression = desktop.env.HOST_BUILD_TAGS.match(/^\$\{\{(.+)\}\}$/)[1];
    return new Function('inputs', `return ${expression}`)({ ui });
  };
  const fallback = desktop.on.workflow_call.inputs.ui.default;
  assert.equal(fallback, 'next');
  assert.equal(shippedBy(fallback), 'production,ui_next');
  assert.equal(shippedBy('current'), 'production');
  assert.equal(read('release.yaml').jobs.build.with.ui ?? fallback, 'next', 'the release build');
  assert.equal(read('nightly.yaml').jobs.build.with.ui ?? fallback, 'next', 'the nightly build');

  const channel = read('feature-channel.yaml').jobs.build.with.ui;
  const of = (name, uiSha) => new Function('needs', `return ${channel.match(/^\$\{\{(.+)\}\}$/)[1]}`)({ resolve: { outputs: { channel: name, ui_sha: uiSha } } });
  assert.equal(of('feature-ui-next', ''), 'next');
  assert.equal(of('feature-other', ''), 'next');
  assert.equal(of('feature-other', 'a'.repeat(40)), 'current', 'a pinned Base UI is a library of the old UI');
  assert.equal(of('feature-ui-next', 'a'.repeat(40)), 'next', 'never the old UI on the new UI\'s channel: the install step refuses the pair');

  for (const file of ['main-windows.yml', 'pr.yml']) {
    const hostBuilds = readFileSync(path.join(repo, '.github/workflows', file), 'utf8').split('\n').filter((line) => /-o bin\/Omniview |build-universal\.sh bin\/Omniview /.test(line));
    assert.ok(hostBuilds.length > 0, file);
    for (const line of hostBuilds) assert.match(line, /-tags "?production,ui_next"? /, `${file} builds the new frontend, so its host needs ui_next`);
  }
});

// The Go a build ships carries ui_next, so vet and lint read those files. The build stays untagged: it is what still compiles the old UI's files.
test('vet and lint read the shipping Go code, and the build still compiles the old UI\'s', () => {
  assert.deepEqual(parse(readFileSync(path.join(repo, '.golangci.yml'), 'utf8')).run?.['build-tags'], ['ui_next']);
  const { tasks } = parse(readFileSync(path.join(repo, 'Taskfile.yml'), 'utf8'));
  const command = (name, verb) => tasks[name].cmds.join('\n').split('\n').find((line) => line.includes(`go ${verb} `));
  assert.match(command('check:go-vet', 'vet'), / -tags ui_next /);
  assert.doesNotMatch(command('check:go-build', 'build'), /-tags/);
});

test('PR host checks can restore but not replace the default branch native snapshot', () => {
  const action = './.github/actions/host-go';
  const setup = parse(readFileSync(path.join(repo, action, 'action.yml'), 'utf8')).runs.steps;
  assert.equal(setup.find((step) => step.uses?.startsWith('actions/setup-go@')).with.cache, false);
  assert.ok(setup.some((step) => step.uses?.startsWith('actions/cache/restore@')));
  const primer = stepsOf('pr.yml', 'cache-primer-go');
  for (const id of ['go-checks', 'go-lint', 'c02-corpus']) {
    const steps = stepsOf('pr-checks.yml', id);
    assert.ok(steps.some((step) => step.uses === action), id);
    assert.equal([...steps, ...setup].some((step) => /^actions\/(?:cache(?:\/save)?|setup-go)@/.test(step.uses) && step.with?.cache !== false), false, id);
  }
  assert.ok(primer.some((step) => step.uses === action));
  const guard = primer.findIndex((step) => step.id === 'snapshot');
  const save = primer.findIndex((step) => step.uses?.startsWith('actions/cache/save@'));
  const vet = primer.findIndex((step) => step.run?.includes('task check:go-vet'));
  const full = primer.findIndex((step) => step.run?.includes('task check:go-test ') && step.run.includes('-count=1'));
  assert.ok(vet >= 0 && vet < guard && guard < save && save < full);
  assert.match(primer[guard].if, /github\.ref == format\('refs\/heads\/\{0\}', github\.event\.repository\.default_branch\)/);
  assert.match(primer[save].if, /steps\.snapshot\.outputs\.publish == 'true'/);
  assert.equal(primer[full]['continue-on-error'], undefined);
});

test('native cache budget counts both trees and rejects oversized snapshots before upload', () => {
  const root = mkdtempSync(path.join(tmpdir(), 'native cache-'));
  roots.push(root);
  const paths = ['build', 'downloads'].map((name) => path.join(root, name));
  for (const dir of paths) mkdirSync(dir);
  const output = path.join(root, 'output');
  const { run } = stepsOf('pr.yml', 'cache-primer-go').find((step) => step.id === 'snapshot');
  function decision() {
    writeFileSync(output, '');
    const child = spawnSync('bash', ['-eo', 'pipefail', '-c', run], {
      env: { ...process.env, CACHE_PATHS: paths.join('\n'), GITHUB_OUTPUT: output, LIMIT_KIB: '1024' }, encoding: 'utf8',
    });
    assert.equal(child.status, 0, child.stderr);
    return readFileSync(output, 'utf8').trim();
  }
  const payload = Buffer.alloc(640 * 1024, 1);
  writeFileSync(path.join(paths[0], 'object'), payload);
  assert.equal(decision(), 'publish=true');
  writeFileSync(path.join(paths[1], 'archive'), payload);
  assert.equal(decision(), '');
});
const SKIP = { host: "${{ needs.changes.outputs.skip_host != 'true' }}", ui: "${{ needs.changes.outputs.skip_ui != 'true' }}", code: "${{ needs.changes.outputs.skip_code != 'true' }}", lint: "${{ needs.changes.outputs.skip_lint != 'true' }}" };

// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------
// The table and the workflows agree
// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------

test('every job of PR Checks is either gated by a flag of the table or one of the jobs that always run: none is left to chance', () => {
  for (const file of TABLE_FILES) {
    const listed = [...GATED, ...ALWAYS].filter((entry) => entry.workflow === file).map((entry) => entry.job).sort();
    assert.deepEqual(Object.keys(workflow[file].jobs).sort(), listed, `${file}: a job that is not in scripts/ci/changes.mjs (GATED or ALWAYS), or a listed job that is gone`);
  }
});

test('each gated job waits for the classifier and runs unless its flag is "true": the check is `!= \'true\'`, so that a classifier that wrote nothing skips nothing', () => {
  for (const entry of GATED) {
    const job = jobOf(entry.workflow, entry.job);
    assert.ok(job, `${entry.workflow}: ${entry.job}`);
    assert.ok(needsOf(job).includes('changes'), `${entry.job} must need the classifier`);
    assert.equal(job.if, SKIP[entry.flag], `${entry.workflow}: ${entry.job}`);
  }
});

test('NEGATIVE: no job runs only when a flag says "run": the classifier writes skip flags, and `== \'true\'` on one would skip a job whose flag is missing', () => {
  for (const file of Object.keys(WORKFLOWS)) {
    for (const [id, job] of Object.entries(workflow[file].jobs)) {
      const conditions = [job.if, ...(job.steps ?? []).map((step) => step.if)].filter((value) => typeof value === 'string');
      for (const condition of conditions) {
        if (!/needs\.changes\.outputs/.test(condition)) continue;
        assert.match(condition, /needs\.changes\.outputs\.skip_(host|ui|code|lint) != 'true'/, `${file}: ${id}: ${condition}`);
        assert.doesNotMatch(condition, /==/, `${file}: ${id}: ${condition}`);
        assert.doesNotMatch(condition, /outputs\.class/, `${file}: ${id}: a job is gated by a flag, never by the name of a class`);
      }
    }
  }
});

test('the classifier job: a checkout of two commits, the pinned Node, the script, and five outputs, the class and four skip flags', () => {
  const one = jobOf('pr-checks.yml', 'changes');
  assert.equal(one.name, 'Changed paths');
  assert.equal(one['runs-on'], 'ubuntu-slim', 'the smallest runner: the job reads two commits and runs one script (N30)');
  assert.equal(one['timeout-minutes'], 5);
  assert.equal(one.needs, undefined);
  assert.equal(one.if, undefined, 'the classifier runs on every pull request');
  assert.deepEqual(Object.keys(one.outputs).sort(), ['class', 'skip_code', 'skip_host', 'skip_lint', 'skip_ui']);
  for (const name of ['class', 'skip_code', 'skip_host', 'skip_lint', 'skip_ui']) assert.equal(one.outputs[name], `\${{ steps.classify.outputs.${name} }}`);
  const [checkout, node, classify] = one.steps;
  assert.equal(checkout.uses, 'actions/checkout@v4');
  assert.equal(checkout.with['fetch-depth'], 2, 'HEAD^1 is the base of the merge commit: two commits are all it needs');
  assert.equal(node.uses, 'actions/setup-node@v4');
  assert.equal(node.with['node-version'], '${{ env.NODE_VERSION }}');
  assert.equal(classify.id, 'classify');
  assert.equal(classify.run, 'node scripts/ci/changes.mjs --base HEAD^1');
  assert.equal(one.steps.length, 3);
  for (const file of Object.keys(WORKFLOWS)) assert.equal(workflow[file].env.NODE_VERSION, '26.13.0');
});

// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------
// The repository guard
// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------

test('the repository guard runs on every pull request, with nothing before it: no needs, no condition, two commits of history, the tracked-outputs guard and the classifier\'s own tests', () => {
  const guard = jobOf('pr-checks.yml', 'repo-guard');
  assert.equal(guard.name, 'Repo guard');
  assert.equal(guard.needs, undefined);
  assert.equal(guard.if, undefined);
  assert.equal(guard['timeout-minutes'], 5);
  assert.equal(guard['runs-on'], 'ubuntu-latest');
  assert.equal(guard.steps[0].uses, 'actions/checkout@v4');
  assert.equal(guard.steps[0].with['fetch-depth'], 2);
  const commands = guard.steps.map((step) => step.run ?? '').join('\n');
  assert.match(commands, /node --test scripts\/check-tracked-outputs\.test\.mjs/);
  assert.match(commands, /node scripts\/check-tracked-outputs\.mjs --base HEAD\^1/);
  assert.match(commands, /node --test scripts\/ci\/changes\.test\.mjs/, 'a classifier that skipped its own tests would be a classifier nobody checks');
  assert.ok(guard.steps.every((step) => !step.run?.includes('pnpm')), 'the guard needs node and git, not an install: it is the 15-second job');
});

test('the tracked-outputs guard runs in the repository guard and nowhere else, and Go checks no longer fetches history for it', () => {
  for (const file of Object.keys(WORKFLOWS)) {
    for (const [id, job] of Object.entries(workflow[file].jobs)) {
      const uses = (job.steps ?? []).some((step) => /check-tracked-outputs/.test(step.run ?? ''));
      assert.equal(uses, file === 'pr-checks.yml' && id === 'repo-guard', `${file}: ${id}`);
    }
  }
  const checkout = stepsOf('pr-checks.yml', 'go-checks').find((step) => step.uses?.startsWith('actions/checkout'));
  assert.equal(checkout.with?.['fetch-depth'], undefined);
});

test('CI scripts run with dependencies installed, and all shards use the same workspace build', () => {
  const commands = stepsOf('pr-checks.yml', 'ui-build').map((step) => step.run ?? '');
  const install = commands.findIndex(command => command.includes('pnpm install'));
  assert.ok(install >= 0 && install < commands.findIndex(command => command.includes('node --test scripts/ci/*.test.mjs')));
  const producer = stepsOf('pr-checks.yml', 'ui-packages').find(step => step.uses?.startsWith('actions/upload-artifact'));
  assert.ok(producer?.with.name);
  for (const id of ['ui-build', 'ui-test']) {
    const job = jobOf('pr-checks.yml', id);
    assert.ok(needsOf(job).includes('ui-packages'));
    const download = job.steps.find(step => step.uses?.startsWith('actions/download-artifact'));
    assert.equal(download?.with.name, producer.with.name);
    assert.ok(!job.steps.some(step => step.run?.includes('task packages')));
  }
});

test('the test matrix covers every shard once and runs all siblings on failure', () => {
  const job = jobOf('pr-checks.yml', 'ui-test');
  const shards = job.strategy.matrix.shard;
  assert.ok(shards.length > 0);
  assert.equal(job.strategy['fail-fast'], false);
  assert.deepEqual(shards, Array.from({ length: shards.length }, (_, index) => index + 1));
  assert.ok(job.steps.find(step => step.name === 'Component tests').run.includes('--shard=${{ matrix.shard }}/${{ strategy.job-total }}'));
});

// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------
// What the other jobs keep
// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------

// The Windows build is not a job of a pull request (N31): main-windows.yml builds it at night and on request.
test('the Windows build runs at night and on request, on Windows, and is not a job of a pull request', () => {
  const windows = parse(readFileSync(path.join(repo, '.github/workflows/main-windows.yml'), 'utf8'));
  assert.equal(workflow['pr.yml'].jobs['build-artifacts-windows'], undefined);
  assert.deepEqual(Object.keys(windows.on).sort(), ['schedule', 'workflow_dispatch']);
  assert.equal(windows.concurrency['cancel-in-progress'], false);
  const job = windows.jobs['build-windows'];
  assert.deepEqual([job.name, job['runs-on'], job['timeout-minutes'], job.container], ['build-artifacts (windows/amd64)', 'windows-latest', 30, undefined]);
  assert.match(job.steps.find((step) => step.name === 'Build Omniview').run, /-ldflags "-w -s -H windowsgui /);
});

test('the checks that start for the new UI\'s own tooling are the ones that read it: the Pods check for its scripts; the kit probes do not start on a pull request at all (N34, the owner\'s order)', () => {
  const on = (file) => parse(readFileSync(path.join(repo, `.github/workflows/${file}`), 'utf8')).on;
  assert.equal(on('ui-next-pods.yml').pull_request, undefined, 'the Pods cluster check is a nightly check (N34)');
  assert.equal(on('ui-next-kit-probes.yml').pull_request, undefined, 'no probe job, plan or aggregate is on a pull request');
  assert.equal(on('ui-next-kit-probes.yml').push, undefined, 'and none on a push to main');
  // and the UI jobs, which read the rest of the tooling (scripts/ui-next-bundle.mjs, bench/table, bench/log), are not skipped for the new UI
  assert.deepEqual(GATED.filter((entry) => entry.flag === 'ui').map((entry) => entry.job).filter((job) => !needsOf(jobOf('pr-checks.yml', job)).includes('changes')), []);
});

test('N34: nothing waits on a probe result: no workflow lists the kit probes in a `needs`, a `workflow_run` or a gate, and the nightly run stays in the list of `ci-main-red`', () => {
  const directory = path.join(repo, '.github/workflows');
  for (const file of readdirSync(directory).filter((name) => /\.ya?ml$/.test(name) && name !== 'ui-next-kit-probes.yml' && name !== 'ci-main-red.yml')) {
    const text = readFileSync(path.join(directory, file), 'utf8');
    const workflow = parse(text);
    assert.equal(/Kit probes|ui-next-kit-probes/.test(JSON.stringify(workflow.on ?? {})), false, `${file}: a trigger names the probes`);
    for (const [id, job] of Object.entries(workflow.jobs ?? {})) assert.equal(/kit-probes|Kit probes/i.test(JSON.stringify(job.needs ?? [])), false, `${file}: ${id} needs the probes`);
    assert.equal(/needs\.[a-z-]*probe/i.test(text), false, `${file} reads a probe job's result`);
  }
  assert.ok(parse(readFileSync(path.join(directory, 'ci-main-red.yml'), 'utf8')).on.workflow_run.workflows.includes('UI next kit probes'), 'the nightly probes stay in the list');
});

// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------
// The gates, run by bash as the runner does
// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------

assert.equal(spawnSync('jq', ['--version']).status, 0, 'jq is needed for these tests (GitHub runners have it)');

/** Runs a step as the runner does (`bash -e <file>`) with `env`, and returns what it would see: exit status, output, and the job summary it wrote. */
function runStep(step, env) {
  const directory = mkdtempSync(path.join(tmpdir(), 'changes-gate-'));
  roots.push(directory);
  writeFileSync(path.join(directory, 'step.sh'), step.run);
  const summary = path.join(directory, 'summary.md');
  const outcome = spawnSync('/bin/bash', ['-e', path.join(directory, 'step.sh')], { encoding: 'utf8', env: { PATH: process.env.PATH, HOME: directory, GITHUB_STEP_SUMMARY: summary, ...env } });
  let written = '';
  try {
    written = readFileSync(summary, 'utf8');
  } catch {
    // no summary
  }
  return { ...outcome, output: `${outcome.stdout}${outcome.stderr}`, summary: written };
}

/** Runs the verdict of a gate job, its first step, with `env` for exactly the variables the workflow gives it (each is an expression of the `needs` context: the test stands for the runner). */
function runGate(file, id, env) {
  const [step] = stepsOf(file, id);
  const resolved = {};
  for (const [name, value] of Object.entries(step.env ?? {})) {
    const match = /^\$\{\{ (needs\.[A-Za-z0-9_.-]+|toJSON\(needs\)) \}\}$/.exec(value);
    assert.ok(match, `${id}: env ${name} is ${value}`);
    resolved[name] = env[name];
  }
  assert.deepEqual(Object.keys(resolved).sort(), Object.keys(env).sort(), `${id}: the test feeds the step what the workflow gives it, and nothing else`);
  return runStep(step, resolved);
}

/** The parts of the UI gate, from the table: the jobs of the UI flag. */
const UI_PARTS = GATED.filter((entry) => (entry.flag === 'ui' || entry.flag === 'code') && entry.workflow === 'pr-checks.yml').map((entry) => entry.job);

/** `toJSON(needs)` of the UI gate: the classifier's result and outputs, and each part's result. `null` leaves a job, or the classifier's outputs, out altogether. */
function uiNeeds({ changes = 'success', skip = 'false', klass = 'all', parts = {} } = {}) {
  const needs = {};
  if (changes !== null) needs.changes = { result: changes, outputs: skip === null ? {} : { class: klass, skip_host: 'x', skip_ui: skip } };
  for (const part of UI_PARTS) {
    const result = part in parts ? parts[part] : 'success';
    if (result !== null) needs[part] = { result, outputs: part === 'c02-corpus' ? { c02_corpus_name: result === 'success' ? 'c02-error-corpus-1' : '' } : {} };
  }
  return JSON.stringify(needs);
}
const uiGate = (options) => runGate('pr-checks.yml', 'ui-checks', { NEEDS: uiNeeds(options) });
const allSkipped = Object.fromEntries(UI_PARTS.map((part) => [part, 'skipped']));

test('the check named `UI checks` is the one gate job: the only job of that name, after the classifier and every UI part, run unless the whole run was cancelled', () => {
  const named = Object.entries(workflow['pr-checks.yml'].jobs).filter(([, job]) => job.name === 'UI checks');
  assert.deepEqual(named.map(([id]) => id), ['ui-checks']);
  const gate = jobOf('pr-checks.yml', 'ui-checks');
  assert.deepEqual([...needsOf(gate)].sort(), ['changes', ...UI_PARTS].sort());
  assert.equal(gate.if, '${{ !cancelled() }}');
  assert.equal(gate.steps.length, 1);
  assert.equal(gate.steps[0].env.NEEDS, '${{ toJSON(needs) }}');
});

test('UI checks passes when every part succeeded', () => {
  const outcome = uiGate();
  assert.equal(outcome.status, 0, outcome.output);
  for (const part of UI_PARTS) assert.match(outcome.summary, new RegExp(`\\| ${part} \\| success \\|`));
});

for (const result of ['failure', 'cancelled', 'skipped']) {
  test(`NEGATIVE: UI checks fails when a part finished as ${result} and the classifier did not skip the UI jobs, and names that part and no other`, () => {
    for (const part of UI_PARTS) {
      const outcome = uiGate({ parts: { [part]: result } });
      assert.equal(outcome.status, 1, `${part}: ${outcome.output}`);
      assert.match(outcome.output, new RegExp(`^::error::${part} finished as ${result}$`, 'm'));
      for (const other of UI_PARTS.filter((name) => name !== part)) assert.doesNotMatch(outcome.output, new RegExp(`::error::${other} `));
    }
  });
}

test('NEGATIVE: a code path does not reach the skip: with the UI jobs not skipped by path, UI checks fails when all of them were skipped', () => {
  for (const options of [{ skip: 'false' }, { skip: null }, { skip: '' }, { skip: 'yes' }, { skip: 'TRUE' }, { skip: '1' }]) {
    const outcome = uiGate({ ...options, parts: allSkipped });
    assert.equal(outcome.status, 1, `${JSON.stringify(options)}: ${outcome.output}`);
    for (const part of UI_PARTS) assert.match(outcome.output, new RegExp(`^::error::${part} finished as skipped$`, 'm'));
    assert.doesNotMatch(outcome.summary, /skipped by path/);
  }
});

test('UI checks passes, saying why, when the classifier skipped the UI jobs and every part was skipped: a documentation-only change', () => {
  const outcome = uiGate({ skip: 'true', klass: 'docs', parts: allSkipped });
  assert.equal(outcome.status, 0, outcome.output);
  for (const part of UI_PARTS) assert.match(outcome.summary, new RegExp(`\\| ${part} \\| skipped by path: docs \\|`));
  assert.match(outcome.summary, /\| changes \| success \|/);
  assert.doesNotMatch(outcome.output, /::error::/);
});

test('NEGATIVE: a skip by path hides nothing else: a part that ran and failed, or was cancelled, fails the gate even when the classifier said skip', () => {
  for (const result of ['failure', 'cancelled']) {
    const outcome = uiGate({ skip: 'true', klass: 'docs', parts: { ...allSkipped, 'ui-build': result } });
    assert.equal(outcome.status, 1, outcome.output);
    assert.match(outcome.output, new RegExp(`^::error::ui-build finished as ${result}$`, 'm'));
    assert.doesNotMatch(outcome.output, /::error::c02-corpus/);
  }
  const ran = uiGate({ skip: 'true', klass: 'docs', parts: { ...allSkipped, 'ui-build': 'success' } });
  assert.equal(ran.status, 0, 'a part that ran and succeeded is a success whatever the classifier said');
  assert.match(ran.summary, /\| ui-build \| success \|/);
});

test('NEGATIVE: UI checks fails when the classifier did not succeed, whatever the parts say: nothing says whether they had to run', () => {
  for (const changes of ['failure', 'cancelled', 'skipped', null]) {
    for (const parts of [{}, allSkipped]) {
      const outcome = uiGate({ changes, skip: 'true', klass: 'docs', parts });
      assert.equal(outcome.status, 1, `${changes} ${JSON.stringify(parts)}: ${outcome.output}`);
      assert.match(outcome.output, /::error::changes finished as (failure|cancelled|skipped|unknown)/);
    }
  }
});

test('NEGATIVE: UI checks fails on no parts at all, on a missing part and on a result nobody knows', () => {
  assert.equal(runGate('pr-checks.yml', 'ui-checks', { NEEDS: '{}' }).status, 1);
  assert.equal(runGate('pr-checks.yml', 'ui-checks', { NEEDS: JSON.stringify({ changes: { result: 'success', outputs: { skip_ui: 'true', class: 'docs' } } }) }).status, 1);
  assert.equal(uiGate({ parts: { 'ui-build': null } }).status, 0, 'the gate reads the parts it is given: the table test above holds the workflow to its `needs`');
  assert.equal(uiGate({ parts: { 'ui-build': 'startup_failure' } }).status, 1);
  assert.equal(uiGate({ parts: { 'ui-build': 'something-new' } }).status, 1);
  assert.equal(uiGate({ parts: { 'ui-build': '' } }).status, 1);
  assert.equal(uiGate({ skip: 'true', klass: 'docs', parts: { ...allSkipped, 'ui-build': 'startup_failure' } }).status, 1);
});


// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------
// The seam workflow names the scenario that failed (.github/workflows/ui-next-seam.yml, the step "The seam")
//
// A failed run of the seam is annotated with the id of the last marker (`// <id>.` or ` * <id>.` in a doc comment) above the line of the failing scenario function, and the function. The step's own awk program is run here, over
// the check and over a small file: until O1b-2 it knew the letters a to n, so scenario o (`checkToasts`) was reported as the last marker before it, `i`, and a scenario with a digit (h2) could not be named at all.
// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------

const SEAM_WORKFLOW = parse(readFileSync(path.join(repo, '.github/workflows/ui-next-seam.yml'), 'utf8'));
const SEAM_CHECK = path.join(repo, 'ui-next/plugins/e2e/seam.check.mjs');
const SEAM_STEP = Object.values(SEAM_WORKFLOW.jobs).flatMap((job) => job.steps ?? []).find((step) => typeof step.name === 'string' && step.name.startsWith('The seam ('));
/** The program of the step, as it is written in it. */
const LABEL_PROGRAM = /letter="\$\(awk -v n="\$line" '([^']+)' "\$check"\)"/.exec(SEAM_STEP?.run ?? '')?.[1];
/** The program the step had before O1b-2: the letters a to n, one character. */
const LETTERS_A_TO_N = String.raw`NR > n { exit } match($0, /^[ ]*(\/\/|\*|\/\*\*) [a-n]\. [A-Za-z]/) { s = $0; sub(/^[ ]*(\/\/|\*|\/\*\*) /, "", s); l = substr(s, 1, 1) } END { print l }`;

/** What a program names for a failure at `line` of `file`. */
function labelAt(program, file, line) {
  const ran = spawnSync('awk', ['-v', `n=${String(line)}`, program, file], { encoding: 'utf8' });
  assert.equal(ran.status, 0, ran.stderr);
  return ran.stdout.trim();
}

/** A small check of the shape the real one has: doc comments with a marker, scenario functions after them, and one line of work in each (`await <id>;`). */
function sampleCheck() {
  const dir = mkdtempSync(path.join(tmpdir(), 'seam-label-'));
  roots.push(dir);
  const file = path.join(dir, 'seam.check.mjs');
  const scenarios = ['a', 'n', 'o', 'h2', 'q', 'z'];
  const lines = ['// the header of the check', ''];
  for (const id of scenarios) {
    lines.push('/**', ` * ${id}. the scenario ${id}, in a page of its own.`, ' */', `async function check${id.toUpperCase()}(page) {`, `  await ${id};`, '}', '');
  }

  writeFileSync(file, `${lines.join('\n')}\n`);
  return { file, at: (id) => lines.indexOf(`  await ${id};`) + 1 };
}

test('the seam workflow has a step that names the scenario, with the program that reads the check', () => {
  assert.ok(SEAM_STEP, 'the step "The seam (<engine>)" is in a job of ui-next-seam.yml');
  assert.ok(LABEL_PROGRAM, 'the step has `letter="$(awk -v n="$line" \'<program>\' "$check")"`');
});

test('a scenario is named by the id of its own marker: a letter past n, and a letter with a digit', () => {
  const sample = sampleCheck();
  for (const id of ['a', 'n', 'o', 'h2', 'q', 'z']) assert.equal(labelAt(LABEL_PROGRAM, sample.file, sample.at(id)), id, `a failure inside scenario ${id}`);
});

test('NEGATIVE: the program the step had named scenario o as the marker before it, and h2 as nothing of its own: the case this test is for', () => {
  const sample = sampleCheck();
  assert.equal(labelAt(LETTERS_A_TO_N, sample.file, sample.at('o')), 'n', 'the old program stops at n: o was reported as n (as `checkToasts` was reported as i)');
  assert.equal(labelAt(LETTERS_A_TO_N, sample.file, sample.at('h2')), 'n', 'and a marker with a digit was not a marker at all');
  assert.notEqual(labelAt(LETTERS_A_TO_N, sample.file, sample.at('o')), labelAt(LABEL_PROGRAM, sample.file, sample.at('o')));
});

test('every scenario function of the seam check is named by the marker of its own doc comment, whatever the letter', () => {
  const lines = readFileSync(SEAM_CHECK, 'utf8').split('\n');
  const found = [];
  const wrong = [];
  for (const [index, text] of lines.entries()) {
    if (!/^async function check[A-Z]\w*\(/.test(text) || lines[index - 1]?.trim() !== '*/') continue;
    // The doc block above the function, and the first marker in it.
    let start = index - 1;
    while (start > 0 && /^\s*(\/\*\*|\*)/.test(lines[start - 1] ?? '')) start -= 1;
    const marker = lines.slice(start, index).map((line) => /^\s*\*\s+([a-z][0-9]*)\.\s+[A-Za-z]/.exec(line)?.[1]).find((id) => id !== undefined);
    if (marker === undefined) continue;
    found.push(marker);
    const named = labelAt(LABEL_PROGRAM, SEAM_CHECK, index + 2);
    if (named !== marker) wrong.push(`${text.slice(0, 40)} (line ${String(index + 1)}): the doc comment says ${marker}, the step says ${named}`);
  }

  assert.deepEqual(wrong, []);
  assert.ok(found.length >= 10, `the scenario functions with a marker: ${found.join(', ')}`);
  assert.ok(found.some((id) => id > 'n' && id.length === 1), `a scenario past n is in the check: ${found.join(', ')}`);
  assert.ok(found.some((id) => /\d/.test(id)), `a scenario with a digit is in the check: ${found.join(', ')}`);
});

// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------
// The merged jobs (N31): seven jobs where there were thirteen, and every check of the six that were merged still runs
// ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------

const commandsOf = (id) => stepsOf('pr-checks.yml', id).map((step) => `${step.run ?? ''}\n${step.uses ?? ''}`).join('\n');

test('N34: PR Checks runs the IDE checks and keeps the release checks in the nightly workflow', () => {
  assert.deepEqual(Object.keys(workflow['pr-checks.yml'].jobs), ['changes', 'repo-guard', 'go-checks', 'go-lint', 'c02-corpus', 'ui-packages', 'ui-build', 'ui-test', 'ui-checks']);
  const mustRun = {
    'go-checks': ['scripts/go-test-failures.test.mjs', 'task check:fmt-check', 'task check:go-build', 'task check:go-vet', 'task check:go-test GO_BUILD', 'task check:go-test-devcontrol', 'scripts/install-wails-cli.sh', 'task check:bindings-check', 'scripts/wails-tool.test.mjs'],
    'go-lint': ['git worktree add --detach', 'golangci/golangci-lint-action@v9'],
    // the C02 corpus and the UI runtime contract
    'c02-corpus': ['task check:c02-corpus', 'task check:c02-runtime', 'scripts/wails-call.test.mjs', 'scripts/vitest-failures.test.mjs', 'vitest/vitest.mjs run --configLoader runner', 'scripts/vitest-failures.mjs "Runtime contract='],
    // UI build, UI lint and kit contracts
    'ui-packages': ['task packages'],
    'ui-build': ['scripts/react-compiler.test.mjs', 'pnpm build', 'scripts/ui-flavour.test.mjs', 'node --test scripts/ci/*.test.mjs', 'task check:ui-typecheck', 'task check:ui-lint', '@omniviewdev/kit run generate:check', '@omniviewdev/kit run test', '@omniviewdev/kit run api:check', '@omniviewdev/runtime run api:check', '@omniviewdev/runtime run check:pages-v1'],
    // UI component tests
    'ui-test': ['ui/utils/ageClock.test.tsx', 'pnpm test --reporter', 'scripts/vitest-failures.mjs "Component tests='],
  };
  for (const [id, commands] of Object.entries(mustRun)) for (const command of commands) assert.ok(commandsOf(id).includes(command), `${id} lost: ${command}`);
  // What left the pull request is in the nightly workflow, whole.
  const nightly = (id) => stepsOf('pr.yml', id).map((step) => `${step.run ?? ''}\n${step.uses ?? ''}`).join('\n');
  for (const command of ['build/homebrew/update-cask.test.mjs', 'bash -n build/darwin/build-universal.sh', 'bash -n build/darwin/verify-release-package.sh']) assert.ok(nightly('release-contracts').includes(command), `release-contracts lost: ${command}`);
  for (const command of ['Test released-SDK connection profiles', 'go test']) assert.ok(JSON.stringify(stepsOf('pr.yml', 'windows-connection-profiles')).includes(command), `windows-connection-profiles lost: ${command}`);
  for (const id of ['go-checks', 'go-lint', 'c02-corpus', 'ui-build', 'ui-test']) assert.equal(/homebrew|build-universal/.test(commandsOf(id)), false, `${id} still runs a release contract`);
});

test('N31: a group that comes after another in a merged job runs whatever happened before it (`!cancelled()`), so that one push shows every failing group as separate jobs did, and a cancelled job runs nothing more', () => {
  // Diagnostics and source-dependent lint have their own conditions.
  const EXCEPTIONS = {
    'go-checks: Name the failed Go tests in the job summary': 'failure()',
    'ui-test: Name the failed vitest tests in the job summary': 'always()',
    'go-lint: Lint': "${{ !cancelled() && steps.lint-source.outcome == 'success' }}",
  };
  for (const [id, first] of [['go-checks', 'Install pinned private Wails CLI'], ['ui-build', 'Test the CI scripts'], ['ui-test', 'Component tests']]) {
    const steps = stepsOf('pr-checks.yml', id);
    const at = steps.findIndex((step) => step.name === first);
    assert.ok(at > 0, `${id}: ${first}`);
    for (const step of steps.slice(at)) {
      const want = EXCEPTIONS[`${id}: ${step.name}`] ?? '${{ !cancelled() }}';
      assert.equal(step.if, want, `${id}: the condition of "${step.name}"`);
    }
  }

  const lint = stepsOf('pr-checks.yml', 'go-lint').find((step) => step.name === 'Lint');
  assert.match(lint.if, /steps\.lint-source\.outcome == 'success'/, 'the lint reads its source: it does not run on a checkout that was not made');
  for (const id of ['go-checks', 'go-lint', 'c02-corpus', 'ui-build', 'ui-test']) assert.equal(jobOf('pr-checks.yml', id)['continue-on-error'], undefined, id);
  assert.ok(jobOf('pr-checks.yml', 'go-checks')['timeout-minutes'] >= 20 && jobOf('pr-checks.yml', 'ui-build')['timeout-minutes'] >= 20, 'a merged job is the sum of the jobs it replaced');
});

test('N34: a pull request runs PR Checks and nothing of the nightly workflow, including the action performance comparison', () => {
  assert.deepEqual(Object.keys(workflow['pr.yml'].on).sort(), ['schedule', 'workflow_dispatch']);
  assert.deepEqual(Object.keys(workflow['pr-checks.yml'].on), ['pull_request']);
  assert.deepEqual(Object.keys(workflow['pr.yml'].jobs), ['windows-connection-profiles', 'release-contracts', 'cache-primer-go', 'cache-primer-ui', 'build-artifacts', 'action-performance']);
  assert.equal(Object.hasOwn(workflow['pr.yml'].jobs, 'build-artifacts-windows'), false);
  assert.equal(workflow['pr.yml'].concurrency['cancel-in-progress'], false);
});

test('the nightly comparison rejects input drift in either sampled snapshot', () => {
  const step = stepsOf('pr.yml', 'action-performance').find(({ name }) => name === 'Verify the sampled source snapshots');
  const directory = mkdtempSync(path.join(tmpdir(), 'action-snapshots-'));
  roots.push(directory);
  const results = path.join(directory, 'evidence');
  const files = [];
  for (const [variant, input] of [['baseline', 'host/pnpm-lock.yaml'], ['candidate', 'sdk/go.sum']]) {
    const file = path.join(directory, 'action-sources', variant, input);
    const content = `locked ${variant} dependencies\n`;
    const hash = createHash('sha256').update(content).digest('hex');
    mkdirSync(path.dirname(file), { recursive: true });
    mkdirSync(path.join(results, variant), { recursive: true });
    writeFileSync(file, content);
    writeFileSync(path.join(results, variant, 'snapshot.sha256'), `${hash}  ${input}\n`);
    files.push({ file, input, content });
  }

  const verify = () => runStep(step, { GITHUB_WORKSPACE: directory, ACTION_RESULTS: results });
  const intact = verify();
  assert.equal(intact.status, 0, intact.output);
  for (const { file, input, content } of files) {
    writeFileSync(file, `${content}added during hydration or sampling\n`);
    const drift = verify();
    assert.ok(drift.status > 0, drift.output);
    assert.ok(drift.output.includes(`${input}: FAILED`), drift.output);
    writeFileSync(file, content);
  }
});

test('nightly UI timings fail closed when a passing Vitest run omitted a probe or left it incomplete', () => {
  const step = stepsOf('pr.yml', 'action-performance').find(({ name }) => name === 'Require the recorded UI timing probes');
  const directory = mkdtempSync(path.join(tmpdir(), 'action-ui-timings-'));
  roots.push(directory);
  const opening = { ms: 3, popups: 1 };
  const menu = { firstOpen: opening, laterOpens: Array(99).fill(opening), warmP95Ms: 3 };
  const projection = { samplesMs: Array(100).fill(1), p95Ms: 1 };
  const records = [
    { scenario: 'warm-row-menu-projection', ...projection },
    { scenario: 'warm-header-menu-projection', ...projection },
    { scenario: 'warm-palette-projection', ...projection },
    { scenario: 'warm-bulk-projection', ...projection },
    { scenario: 'warm-problems-projection', ...projection },
    { scenario: 'warm-retry-projection', ...projection },
    { scenario: 'warm-chords-projection', ...projection },
    { scenario: 'warm-extension-projection', ...projection },
    {
      scenario: 'jsdom-host-page-menus',
      fixture: { rows: 1000 },
      menus: menu,
      headerMenus: menu,
      progress: { updates: 100, elapsedMs: 24 },
    },
    {
      scenario: 'palette-local-store',
      candidates: { commands: 5000, goto: 3000, settings: 2000 },
      queries: Array(3).fill({ samplesMs: Array(30).fill(5) }),
    },
  ];
  const verdict = (samples, { palette = 'passed', projections = 'passed' } = {}) => {
    const assertionResults = [
      { title: 'answers keystrokes within budget with 10,000 local candidates including 2,000 host actions', status: palette },
      { title: 'action baseline: non-menu projections from retained action catalogs', status: projections },
    ];
    writeFileSync(path.join(directory, 'ui-report.json'), JSON.stringify({ testResults: [{ assertionResults }] }));
    writeFileSync(path.join(directory, 'ui-timing.log'), samples.map((record) => `ACTION_BASELINE ${JSON.stringify(record)}\n`).join(''));
    return runStep(step, { ACTION_RESULTS: directory });
  };

  const complete = verdict(records);
  assert.equal(complete.status, 0, complete.output);
  for (const omitted of records) {
    const result = verdict(records.filter((record) => record !== omitted));
    assert.ok(result.status > 0, result.output);
    assert.ok(result.output.includes(`expected one timing record for ${omitted.scenario}`), result.output);
  }
  const missingHeaderOpens = verdict(records.map((record) => record.menus ? { ...record, headerMenus: undefined } : record));
  assert.ok(missingHeaderOpens.status > 0, missingHeaderOpens.output);
  assert.ok(missingHeaderOpens.output.includes('incomplete timing samples for jsdom-host-page-menus'), missingHeaderOpens.output);
  const shortChords = verdict(records.map((record) => record.scenario === 'warm-chords-projection'
    ? { ...record, samplesMs: record.samplesMs.slice(1) } : record));
  assert.ok(shortChords.status > 0, shortChords.output);
  assert.ok(shortChords.output.includes('incomplete timing samples for warm-chords-projection'), shortChords.output);
  const skippedBudget = verdict(records, { palette: 'pending' });
  assert.ok(skippedBudget.status > 0, skippedBudget.output);
  assert.ok(skippedBudget.output.includes('action-inclusive palette budget test did not pass'), skippedBudget.output);
  const skippedProjections = verdict(records, { projections: 'pending' });
  assert.ok(skippedProjections.status > 0, skippedProjections.output);
  assert.ok(skippedProjections.output.includes('non-menu action projection timing test did not pass'), skippedProjections.output);
});
