// The command itself, in a throwaway repository, and the change files of this one.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';

import { areasOf } from '../changes.mjs';
import { load } from './notes.mjs';

const script = fileURLToPath(new URL('../changes.mjs', import.meta.url));
const made = [];
after(() => made.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

function repository() {
  const root = mkdtempSync(path.join(tmpdir(), 'changes-'));
  made.push(root);
  const write = (file, content) => {
    mkdirSync(path.dirname(path.join(root, file)), { recursive: true });
    writeFileSync(path.join(root, file), content);
  };
  const git = (...args) => {
    const result = spawnSync('git', ['-C', root, ...args], { encoding: 'utf8' });
    assert.equal(result.status, 0, result.stderr);
  };
  const commit = () => {
    git('add', '-A');
    git('-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-qm', 'x', '--no-gpg-sign');
  };
  const run = (args, pull) => {
    const env = { ...process.env, GITHUB_EVENT_PATH: '' };
    if (pull) {
      env.GITHUB_EVENT_PATH = path.join(root, '.git/event.json');
      // Nothing listens there: the event's own copy is read.
      const pull_request = { url: 'http://127.0.0.1:9/', ...pull };
      writeFileSync(env.GITHUB_EVENT_PATH, JSON.stringify({ pull_request }));
    }
    const result = spawnSync(process.execPath, [script, ...args, '--root', root], {
      encoding: 'utf8',
      env,
    });
    return { status: result.status, said: result.stdout + result.stderr };
  };
  git('init', '-q');
  write(
    '.changes/areas.json',
    JSON.stringify({ terminal: { label: 'Terminal', paths: ['ui/terminal/'] }, shell: {} }),
  );
  write('.changes/large-files.json', '{}');
  write('.changes/0.37.0/release.json', '{}');
  write('ui/terminal/a.ts', '1');
  commit();
  return { root, write, commit, run };
}

const ADD = ['--kind', 'fixed', '--area', 'terminal', '--title', 'The prompt stays'];

test('add writes a file that check accepts, says what is wrong otherwise, and never writes twice', () => {
  const { root, run } = repository();
  const refused = run(['add', 'prompt', ...ADD, '--body', 'It was covered.']);
  assert.equal(refused.status, 1);
  assert.match(refused.said, /Not written:\n {2}- fixed needs since/);
  const args = ['add', 'prompt', ...ADD, '--since', '0.37.0', '--body', 'It was covered.'];
  assert.equal(run(args).status, 0);
  assert.match(readFileSync(path.join(root, '.changes/next/prompt.md'), 'utf8'), /since: 0\.37\.0/);
  assert.match(run(args).said, /there already/);
  assert.equal(run(['check']).status, 0);
});

test('a pull request that says nothing is told the three ways, with its area, and is not failed yet', () => {
  const { write, commit, run } = repository();
  write('ui/terminal/a.ts', '2');
  commit();
  const pull = { title: 'fix(terminal): the prompt', body: null };
  const { status, said } = run(['check', '--base', 'HEAD^1'], pull);
  assert.equal(status, 0);
  assert.match(said, /--area terminal .*\n.*--since 0\.37\.0/);
  assert.match(said, /::warning title=Release notes::/);
  const told = run(['check', '--base', 'HEAD^1'], {
    ...pull,
    body: 'Change: none, no release had it',
  });
  assert.match(told.said, /tells nothing: no release had it/);
  assert.doesNotMatch(told.said, /::warning/);
});

test('a malformed file, a picture among the files and an unknown folder fail', () => {
  const { write, run } = repository();
  write('.changes/next/bad.md', '---\nkind: new\n---\nx');
  write('.changes/next/a.png', 'x');
  write('.changes/soon/a.md', 'x');
  const { status, said } = run(['check']);
  assert.equal(status, 1);
  assert.match(said, /bad\.md: area is missing/);
  assert.match(said, /a\.png: does not belong here/);
  assert.match(said, /soon: is no release/);
});

test('size reads what the change adds, and its message helps a pull request that is older than the check', () => {
  const { write, commit, run } = repository();
  write('proof.png', Buffer.alloc(150 * 1024, 7));
  commit();
  const { status, said } = run(['size', '--base', 'HEAD^1']);
  assert.equal(status, 1);
  assert.match(said, /150 KB of pictures/);
  assert.match(said, /newer than some open pull requests/);
  write('.changes/large-files.json', '{"proof.png":"a fixture that is compared byte for byte"}');
  assert.equal(run(['size', '--base', 'HEAD^1']).status, 0);
});

test('the change files of this repository are right', () => {
  const dir = fileURLToPath(new URL('../../.changes', import.meta.url));
  const { areas, problems } = load(dir);
  assert.deepEqual(problems, []);
  assert.deepEqual(areasOf(areas, ['ui-next/shell/palette/Palette.tsx']), ['palette']);
  assert.deepEqual(areasOf(areas, ['ui-next/shell/Rail.test.tsx']), []);
});
