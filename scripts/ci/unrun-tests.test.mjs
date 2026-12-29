// A `node:test` file that no workflow names never runs, and rots unseen (18 files had). Vitest finds its own files; `node --test` runs only what a command lists.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { globSync, readFileSync } from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { parse } from 'yaml';

const root = fileURLToPath(new URL('../..', import.meta.url));

/** Every `run` of every workflow, a continued line joined. */
const commands = globSync('.github/workflows/*.{yml,yaml}', { cwd: root })
  .flatMap((file) => Object.values(parse(readFileSync(path.join(root, file), 'utf8')).jobs))
  .flatMap((job) => job.steps ?? [])
  .flatMap((step) => (step.run ?? '').replaceAll('\\\n', ' ').split('\n'));

/** The files a Vitest file starts itself (`execFile(node, ['--test', file])`). */
const spawned = execFileSync('git', ['grep', '-h', "'--test', '", '--', '*.test.ts'], {
  cwd: root,
  encoding: 'utf8',
}).replaceAll(/.*'--test', '([^']+)'.*/g, 'node --test $1');

/** The files of `files` that no `node --test` command names. */
function unrun(files, lines) {
  const named = new Set(
    lines
      // A shell comment or an `echo` only talks about a command.
      .map((line) => line.replace(/(^|\s)#.*/, '').replace(/^\s*echo\b.*/, ''))
      .flatMap((line) => /\bnode --test (.+)/.exec(line)?.[1].split(/\s+/) ?? [])
      .filter((word) => word.endsWith('.mjs'))
      .flatMap((pattern) => globSync(pattern, { cwd: root }))
      .map((file) => file.replaceAll('\\', '/')),
  );
  return files.filter((file) => !named.has(file));
}

const files = execFileSync('git', ['ls-files', '-z', '*.test.mjs'], { cwd: root, encoding: 'utf8' })
  .split('\0')
  .filter(
    (file) => file && /from ['"]node:test['"]/.test(readFileSync(path.join(root, file), 'utf8')),
  );

test('every `*.test.mjs` of node:test is run by a workflow or started by a Vitest file', () => {
  assert.ok(files.length > 0);
  assert.deepEqual(unrun(files, [...commands, ...spawned.split('\n')]), []);
});

test('a file that no command names is reported, and a comment or another runner does not name it', () => {
  const file = 'scripts/ci/unrun-tests.test.mjs';
  const talk = [`# node --test ${file}`, `true # node --test ${file}`, `echo node --test ${file}`];
  assert.deepEqual(unrun([file], [`node ${file}`, ...talk]), [file]);
  assert.deepEqual(unrun([file], ['node --test scripts/ci/*.test.mjs']), []);
});
