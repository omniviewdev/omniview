import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const script = path.join(repo, 'scripts/ci/format-check.mjs');
const made = [];
after(() => {
  for (const folder of made) rmSync(folder, { recursive: true, force: true });
});

/** A repository with the real config, one formatted file, and `pending/` still to do. */
function repository() {
  const root = mkdtempSync(path.join(tmpdir(), 'format-check-'));
  made.push(root);
  const git = (...args) => execFileSync('git', args, { cwd: root, encoding: 'utf8' });
  const write = (file, text) => {
    mkdirSync(path.dirname(path.join(root, file)), { recursive: true });
    writeFileSync(path.join(root, file), text);
  };
  const commit = () => {
    git('add', '-A');
    git('-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-qm', 'c');
    return git('rev-parse', 'HEAD').trim();
  };
  git('init', '-q');
  symlinkSync(path.join(repo, 'node_modules'), path.join(root, 'node_modules'));
  write('.gitignore', 'node_modules\n');
  for (const file of ['oxfmt.config.ts', 'packages/omniviewdev-vite-plugin/oxfmt.json']) {
    mkdirSync(path.dirname(path.join(root, file)), { recursive: true });
    execFileSync('cp', [path.join(repo, file), path.join(root, file)]);
  }
  write(
    'package.json',
    JSON.stringify({ type: 'module', devDependencies: { oxfmt: '0.84.0' } }, null, 2) + '\n',
  );
  write('oxfmt.pending.json', '{ "pending": ["pending/**"], "notOnMain": [] }\n');
  write('pending/old.ts', 'export const old = {a:1}\n');
  const start = commit();
  git('update-ref', 'refs/remotes/origin/main', start);
  const spawn = (args, from) =>
    spawnSync(process.execPath, [script, ...args], {
      cwd: root,
      encoding: 'utf8',
      env: { ...process.env, OXFMT_BASE: from, GITHUB_ACTIONS: '' },
    });
  const check = (...args) => spawn(args, start);
  check.local = () => spawn([], '');
  return { git, write, commit, check };
}

test('a listed path that does not exist fails the check', () => {
  const { write, check } = repository();
  assert.equal(check().status, 0);
  write(
    'oxfmt.pending.json',
    '{ "pending": ["pending/**", "pending/gone.ts"], "notOnMain": [] }\n',
  );
  const result = check();
  assert.equal(result.status, 1);
  assert.match(result.stderr, /pending\/gone\.ts/);
});

test('a folder listed without /** fails the check', () => {
  const { write, check } = repository();
  write('oxfmt.pending.json', '{ "pending": ["pending"], "notOnMain": [] }\n');
  const result = check();
  assert.equal(result.status, 1);
  assert.match(result.stderr, /folders without \/\*\*[^]*pending/);
});

test('a new file is formatted even in a pending folder; a file that was there is left', () => {
  const { write, check } = repository();
  write('pending/new.ts', 'export const added = {a:1}\n');
  assert.equal(check().status, 1);
  assert.equal(check('write').status, 0);
  assert.equal(check().status, 0);
});

test('a formatting commit with one change by hand is refused', () => {
  const { git, write, commit, check } = repository();
  write('pending/old.ts', 'export const old = { a: 1 };\n');
  const clean = commit();
  assert.equal(check('pure', clean).status, 0);
  write('pending/old.ts', 'export const old = { b: 3 };\n');
  git('add', '-A');
  git('-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-qm', 'c', '--amend');
  const edited = check('pure', 'HEAD');
  assert.equal(edited.status, 1);
  assert.match(edited.stderr, /pending\/old\.ts: not the formatter's output/);
});

test('a change by hand in an earlier commit of the same pull request is refused', () => {
  const { write, commit, check } = repository();
  write('pending/old.ts', 'export const old = {b:2}\n');
  commit();
  write('pending/old.ts', 'export const old = { b: 2 };\n');
  const result = check('pure', commit());
  assert.equal(result.status, 1);
  assert.match(result.stderr, /2 commits ahead of origin\/main/);
});

test('the list may not grow, and a file it expects from a branch may not stay on it once it is here', () => {
  const { write, commit, check, git } = repository();
  const run = () => check.local();
  write('pending/two.ts', 'export const two = { a: 1 };\n');
  git('update-ref', 'refs/remotes/origin/main', commit());
  const list = (notOnMain, pending = ['pending/**']) =>
    write('oxfmt.pending.json', `${JSON.stringify({ pending, notOnMain }, null, 2)}\n`);
  // Listing a file by name would take it out of the rule for new files.
  write('pending/added.ts', 'export const added = {a:1};\n');
  list([], ['pending/**', 'pending/added.ts']);
  assert.match(run().stderr, /only shrinks[^]*pending\/added\.ts/);
  // The folder leaves the list and a file that was in it stays on: that is not growth.
  write('pending/added.ts', 'export const added = { a: 1 };\n');
  list([], ['pending/old.ts']);
  check('write'); // the list file itself is formatted too
  assert.equal(run().status, 0, run().stderr);
  list(['pending/old.ts']);
  assert.match(run().stderr, /notOnMain that are here now[^]*pending\/old\.ts/);
});

test('without origin/main the check says what to do', () => {
  const { git, check } = repository();
  git('update-ref', '-d', 'refs/remotes/origin/main');
  const result = check.local();
  assert.equal(result.status, 1);
  assert.match(result.stderr, /git fetch origin main/);
  assert.doesNotMatch(result.stderr, /\n\s+at /);
});
