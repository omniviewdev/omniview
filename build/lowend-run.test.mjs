import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';

const root = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
const script = path.join(root, 'scripts/perf/lowend-run.sh');

function run(command, args, extra = {}) {
  const result = spawnSync(command, args, {
    cwd: root,
    encoding: 'utf8',
    env: { ...process.env, ...extra },
  });
  assert.equal(result.error, undefined);
  return { status: result.status, output: `${result.stdout}${result.stderr}` };
}

test(
  'run:lowend dry run builds a development app and runs it through the wrapper',
  { skip: process.platform !== 'linux' },
  () => {
    const { status, output } = run('task', ['--dry', 'run:lowend', 'PROFILE=low']);
    assert.equal(status, 0, output);
    assert.match(output, /scripts\/perf\/lowend-run\.sh low -- "bin\/Omniview"/);
    assert.match(output, /build:frontend \(DEV=true\)/);
  },
);

test('run:lowend refuses a profile that is not low or mid', () => {
  for (const args of [['PROFILE=high'], []]) {
    const { status, output } = run('task', ['--dry', 'run:lowend', ...args]);
    assert.notEqual(status, 0);
    assert.match(output, /PROFILE must be low or mid/);
  }
});

test('the wrapper plans the low scope on Linux', { skip: process.platform !== 'linux' }, () => {
  const { status, output } = run(script, ['--print', 'low', '--', 'app']);
  assert.equal(status, 0, output);
  assert.match(output, /OMNIVIEW_PERF_EMULATE=low GOMAXPROCS=2 systemd-run --user --scope/);
  assert.match(output, /CPUQuota=150%/);
  assert.match(output, /MemoryMax=6G/);
  assert.match(output, /MemorySwapMax=1G/);
  assert.match(output, /AllowedCPUs=0-1/);
});

test('the wrapper plans a milder mid scope', { skip: process.platform !== 'linux' }, () => {
  const { status, output } = run(script, ['--print', 'mid', '--', 'app']);
  assert.equal(status, 0, output);
  assert.match(output, /GOMAXPROCS=\d/);
  assert.match(output, /MemoryMax=14G/);
});

test('the wrapper rejects an unknown profile and a missing command', () => {
  assert.equal(run(script, ['high', '--', 'true']).status, 2);
  assert.equal(run(script, ['low']).status, 2);
});
