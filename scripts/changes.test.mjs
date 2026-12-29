// scripts/changes.mjs runs the commands on this repository, whatever folder it is called from.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { cpSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';

const here = fileURLToPath(new URL('..', import.meta.url));
const root = mkdtempSync(path.join(tmpdir(), 'shim-'));
after(() => rmSync(root, { recursive: true, force: true }));

const git = (...args) => {
  const who = ['-c', 'user.name=t', '-c', 'user.email=t@t', '-c', 'commit.gpgsign=false'];
  const result = spawnSync('git', ['-C', root, ...who, ...args], { encoding: 'utf8' });
  assert.equal(result.status, 0, result.stderr);
};

test('a wrong change file that is on main already stops no other pull request', () => {
  for (const part of ['scripts/changes.mjs', 'packages/omniviewdev-vite-plugin/changes'])
    cpSync(path.join(here, part), path.join(root, part), { recursive: true });
  mkdirSync(path.join(root, '.changes/next'), { recursive: true });
  writeFileSync(
    path.join(root, '.changes/areas.json'),
    '{"a":{"label":"A","icon":"b","paths":["a/"]}}',
  );
  writeFileSync(
    path.join(root, '.changes/next/broken.md'),
    '---\nkind: fixed\narea: a\ntitle: No since\n---\n\nWords.\n',
  );
  git('init', '-q', '-b', 'main');
  git('add', '-A');
  git('commit', '-qm', 'main');
  writeFileSync(path.join(root, 'other'), '');
  git('add', '-A');
  git('commit', '-qm', 'test: mine');
  const { status, stdout, stderr } = spawnSync(
    process.execPath,
    [path.join(root, 'scripts/changes.mjs'), 'check', '--base', 'HEAD~1'],
    { cwd: tmpdir(), encoding: 'utf8', env: { ...process.env, GITHUB_EVENT_PATH: '' } },
  );
  assert.equal(status, 0, stdout + stderr);
  assert.match(stdout + stderr, /(?<!\/)\.changes\/next\/broken\.md: fixed needs since/);
});
