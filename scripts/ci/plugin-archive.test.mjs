import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { parse } from 'yaml';
import { archiveUI } from '../../bench/app/archive-ui.mjs';

const repo = fileURLToPath(new URL('../..', import.meta.url));
const channel = 'refs/heads/feature/ui-next';

/** What `ov plugin pack` writes beside plugin.yaml; `surfaces` is what the package uses. */
const facts = (surfaces, format = 'omniview.plugin-facts/v1') =>
  JSON.stringify({ format, uses: surfaces.map((surface) => ({ surface, required: 0 })) });
const newUI = facts(['host/react@19', 'host/ui-contribution@1', 'sdk/manifest@1']);

function packageOf(t, contract, version = '0.22.0') {
  const root = mkdtempSync(path.join(tmpdir(), 'archive-ui-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  mkdirSync(path.join(root, 'assets'));
  writeFileSync(path.join(root, 'assets/entry.js'), 'entry');
  writeFileSync(path.join(root, 'plugin.yaml'), `id: kubernetes\nversion: ${version}\n`);
  if (contract !== undefined) writeFileSync(path.join(root, 'contract.json'), contract);
  return root;
}

test('a package built for the new UI is tried in it, whatever its version and ref', (t) => {
  for (const [version, ref] of [
    ['0.22.0', 'refs/tags/v0.22.0'],
    ['1.0.0-rc.1', 'refs/heads/main'],
    ['0.21.3-feature-ui-next.284.1', channel],
  ]) {
    assert.equal(archiveUI(packageOf(t, newUI, version), ref), 'next', version);
  }
  // A plugin that only extends other pages has host surfaces and no page of its own.
  assert.equal(archiveUI(packageOf(t, facts(['host/ui-extensions@2'])), undefined), 'next');
});

test('a package with no use of the new host is tried in the old shell, whatever its version', (t) => {
  for (const contract of [undefined, facts(['sdk/manifest@1'])]) {
    for (const version of ['0.21.3', '0.22.0']) {
      assert.equal(archiveUI(packageOf(t, contract, version), `refs/tags/v${version}`), 'current');
    }
  }
});

test('the new UI channel never passes on an old-UI package, and unreadable facts never pick a shell', (t) => {
  assert.throws(() => archiveUI(packageOf(t, undefined), channel), /feature\/ui-next/);
  assert.throws(
    () => archiveUI(packageOf(t, facts(['host/react@19'], 'omniview.plugin-facts/v2')), undefined),
    /omniview\.plugin-facts\/v2/,
  );
  assert.throws(() => archiveUI(packageOf(t, '{'), undefined), SyntaxError);
  assert.throws(() => archiveUI(packageOf(t, ''), undefined), SyntaxError);
  assert.throws(() => archiveUI(packageOf(t, facts([])), undefined), /names no use/);
});

// The workflow's own steps, run on a package of each layout: an old package has no contract.json, so the extraction must not name it.
const steps = parse(
  readFileSync(path.join(repo, '.github/workflows/plugin-archive-smoke.yml'), 'utf8'),
).jobs.smoke.steps;
const stepNamed = (name) => {
  const step = steps.find((candidate) => candidate.name === name);
  assert.ok(step, name);
  return step;
};

for (const [label, contract, ui] of [
  ['old', undefined, 'current'],
  ['new', newUI, 'next'],
]) {
  test(`the workflow extracts a ${label} package and reads ${ui} from it`, (t) => {
    const source = packageOf(t, contract);
    const temp = mkdtempSync(path.join(tmpdir(), 'archive-workflow-'));
    t.after(() => rmSync(temp, { recursive: true, force: true }));
    const candidates = path.join(temp, 'candidate-archives');
    mkdirSync(candidates);
    const archive = path.join(candidates, 'kubernetes-linux_amd64.tar.gz');
    const members = ['plugin.yaml', 'assets', ...(contract === undefined ? [] : ['contract.json'])];
    assert.equal(spawnSync('tar', ['-czf', archive, '-C', source, ...members]).status, 0);
    writeFileSync(
      path.join(candidates, 'checksums_sha256.txt'),
      `${createHash('sha256').update(readFileSync(archive)).digest('hex')}  kubernetes-linux_amd64.tar.gz\n`,
    );
    const output = path.join(temp, 'output');
    writeFileSync(output, '');
    const env = {
      ...process.env,
      RUNNER_TEMP: temp,
      GITHUB_OUTPUT: output,
      GITHUB_REF: 'refs/tags/v0.22.0',
    };
    for (const [name, cwd] of [
      ['Verify candidate archive integrity and extract frontend', candidates],
      ['Read which UI the package was built for', repo],
    ]) {
      const child = spawnSync('bash', ['-eo', 'pipefail', '-c', stepNamed(name).run], {
        cwd,
        env,
        encoding: 'utf8',
      });
      assert.equal(child.status, 0, child.stderr);
    }
    assert.equal(readFileSync(output, 'utf8'), `ui=${ui}\n`);
  });
}

test('an old-UI package is tried on the last host that shipped the old shell, unless the caller names a host', () => {
  const old = stepNamed('Check out the last host with the old shell');
  assert.equal(old.with.ref, 'v0.36.0');
  const runs = (ui, hostRef) =>
    new Function('steps', 'inputs', `return ${old.if}`)(
      { package: { outputs: { ui } } },
      { 'host-ref': hostRef },
    );
  assert.equal(runs('current', 'main'), true);
  assert.equal(runs('next', 'main'), false);
  assert.equal(
    runs(undefined, 'my-branch'),
    false,
    'the chooser does not run for a named host, which may not have it',
  );
  const names = steps.map((step) => step.name ?? step.uses);
  assert.ok(
    names.indexOf(old.name) <
      names.findIndex((name) => name === 'Verify production archive exports and launch'),
  );
  assert.ok(
    names.indexOf(old.name) < names.findIndex((name) => name.startsWith('pnpm/setup@')),
    'the host is chosen before anything is installed from it',
  );
});

test('chunk retirement is tested on the new shell, with a test file that this checkout holds', () => {
  const step = stepNamed('Verify installed plugin chunk retirement');
  const file = step.run.split(' ').at(-1);
  assert.ok(file.startsWith('ui-next/'), file);
  assert.ok(existsSync(path.join(repo, file)), file);
  // An old-UI package is tried on v0.36.0, which does not have this test.
  const runs = (ui) => new Function('steps', `return ${step.if}`)({ package: { outputs: { ui } } });
  assert.equal(runs('next'), true);
  assert.equal(runs(undefined), true);
  assert.equal(runs('current'), false);
});

// The Windows step reads archives only: a binary built for another machine than its archive name, or a file set that differs between architectures, must fail it.
function pe(machine) {
  const exe = Buffer.alloc(0x100);
  exe.write('MZ', 0, 'latin1');
  exe.writeUInt32LE(0x80, 0x3c);
  exe.write('PE\0\0', 0x80, 'latin1');
  exe.writeUInt16LE(machine, 0x84);
  return exe;
}

function windowsStep(t, archives) {
  const temp = mkdtempSync(path.join(tmpdir(), 'archive-windows-'));
  t.after(() => rmSync(temp, { recursive: true, force: true }));
  for (const [arch, { machine, extra }] of Object.entries(archives)) {
    const source = path.join(temp, `src-${arch}`);
    mkdirSync(path.join(source, 'bin'), { recursive: true });
    mkdirSync(path.join(source, 'assets'));
    writeFileSync(path.join(source, 'plugin.yaml'), 'id: kubernetes\n');
    writeFileSync(path.join(source, 'assets/entry.js'), 'entry');
    writeFileSync(path.join(source, 'bin/plugin.exe'), pe(machine));
    if (extra) writeFileSync(path.join(source, 'extra.txt'), 'x');
    const members = ['plugin.yaml', 'assets', 'bin', ...(extra ? ['extra.txt'] : [])];
    assert.equal(
      spawnSync('tar', [
        '-czf',
        path.join(temp, `kubernetes-windows_${arch}.tar.gz`),
        '-C',
        source,
        ...members,
      ]).status,
      0,
    );
  }
  return spawnSync(
    'bash',
    [
      '-eo',
      'pipefail',
      '-c',
      stepNamed('Verify Windows archives hold a binary for their architecture').run,
    ],
    { cwd: temp, encoding: 'utf8' },
  );
}

test('the Windows step accepts an amd64 and an arm64 archive whose binaries match their names', (t) => {
  const child = windowsStep(t, { amd64: { machine: 0x8664 }, arm64: { machine: 0xaa64 } });
  assert.equal(child.status, 0, child.stderr);
  assert.match(child.stdout, /kubernetes-windows_arm64\.tar\.gz: PE machine 0xaa64/);
});

test('the Windows step refuses an arm64 archive that holds an amd64 binary, and archives with different files', (t) => {
  const wrong = windowsStep(t, { amd64: { machine: 0x8664 }, arm64: { machine: 0x8664 } });
  assert.notEqual(wrong.status, 0);
  assert.match(wrong.stderr, /PE machine 0x8664, expected 0xaa64/);
  const differs = windowsStep(t, {
    amd64: { machine: 0x8664 },
    arm64: { machine: 0xaa64, extra: true },
  });
  assert.notEqual(differs.status, 0);
  assert.match(differs.stderr, /differ in file set/);
});
