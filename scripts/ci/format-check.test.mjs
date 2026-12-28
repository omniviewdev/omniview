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
  const check = (...args) =>
    spawnSync(process.execPath, [script, ...args], {
      cwd: root,
      encoding: 'utf8',
      env: { ...process.env, OXFMT_BASE: start, GITHUB_ACTIONS: '' },
    });
  return { write, commit, check };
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

test('a new file is formatted even in a pending folder; a file that was there is left', () => {
  const { write, check } = repository();
  write('pending/new.ts', 'export const added = {a:1}\n');
  assert.equal(check().status, 1);
  assert.equal(check('write').status, 0);
  assert.equal(check().status, 0);
});

test('a formatting commit with one change by hand is refused', () => {
  const { write, commit, check } = repository();
  write('pending/old.ts', 'export const old = { a: 1 };\n');
  const clean = commit();
  assert.equal(check('pure', clean).status, 0);
  write('pending/old.ts', 'export const old = {b:2}\n');
  commit();
  write('pending/old.ts', 'export const old = { b: 3 };\n');
  const edited = check('pure', commit());
  assert.equal(edited.status, 1);
  assert.match(edited.stderr, /pending\/old\.ts: not the formatter's output/);
});
