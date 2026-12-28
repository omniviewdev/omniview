// The format check (`pnpm format:check`, part of `pnpm lint`), and the check of a formatting commit.
//
//   node scripts/ci/format-check.mjs              the tree is formatted, outside what oxfmt.pending.json lists
//   node scripts/ci/format-check.mjs write        formats the same files
//   node scripts/ci/format-check.mjs pure <ref>   <ref> holds the formatter's output and nothing else
//
// Run it from the root of the repository.
import { execFileSync, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';

const PENDING = 'oxfmt.pending.json';
const PRESET = 'packages/omniviewdev-vite-plugin/oxfmt.json';
const oxfmt = path.resolve('node_modules/.bin/oxfmt');

const git = (...args) => execFileSync('git', args, { encoding: 'utf8', maxBuffer: 1 << 28 });
const paths = (...args) =>
  git(...args, '-z')
    .split('\0')
    .filter(Boolean);
const run = (args, options) => spawnSync(oxfmt, args, { stdio: 'inherit', ...options }).status;

function fail(message) {
  console.error(message);
  process.exit(1);
}

/** The commit that a change is compared with: the base of a pull request in CI, where this branch left main elsewhere. */
function base() {
  if (process.env.OXFMT_BASE) return process.env.OXFMT_BASE;
  // A pull request is checked out as the merge into its base, two commits deep.
  if (process.env.GITHUB_ACTIONS) return 'HEAD^1';
  return git('merge-base', 'HEAD', 'origin/main').trim();
}

function check() {
  const { pending } = JSON.parse(readFileSync(PENDING, 'utf8'));
  const stale = pending.filter(
    (entry) => !existsSync(entry.replace(/^\//, '').replace(/\/\*\*$/, '')),
  );
  if (stale.length > 0) {
    fail(
      `${PENDING} lists paths that do not exist. Remove or rename them:\n  ${stale.join('\n  ')}`,
    );
  }

  if (oxfmtOnTree('--check') !== 0) fail('Run `pnpm format`.');
}

/** Oxfmt over the tree, and over the files that this change adds, also where their folder is still pending. */
function oxfmtOnTree(mode) {
  const all = run(['--disable-nested-config', mode]);
  const added = [
    ...paths('diff', '--name-only', '--diff-filter=A', '--find-renames', base()),
    ...paths('ls-files', '--others', '--exclude-standard'),
  ];
  const fresh =
    added.length === 0
      ? 0
      : run(['--disable-nested-config', mode, '--no-error-on-unmatched-pattern', ...added], {
          env: { ...process.env, OXFMT_NEW_FILES: '1' },
        });
  return all || fresh;
}

/** Formats what `ref` changed as it was before, with the version and rules of that time, and compares. */
function pure(ref) {
  const before = `${ref}~1`;
  const pinned = JSON.parse(git('show', `${before}:package.json`)).devDependencies.oxfmt;
  const installed = execFileSync(oxfmt, ['--version'], { encoding: 'utf8' })
    .replace('Version:', '')
    .trim();
  if (installed !== pinned)
    fail(`${before} pins oxfmt ${pinned}, ${installed} is installed: pnpm install.`);

  const problems = [];
  const formatted = [];
  const records = paths('diff', '--raw', '--no-renames', before, ref);
  for (let index = 0; index < records.length; index += 2) {
    const [from, to, , , status] = records[index].slice(1).split(' ');
    const file = records[index + 1];
    if (status !== 'M' || from !== to) problems.push(`${file}: added, deleted or its mode changed`);
    else if (file === PENDING) {
      const list = (commit) =>
        Object.values(JSON.parse(git('show', `${commit}:${PENDING}`))).flat();
      const had = new Set(list(before));
      if (list(ref).some((entry) => !had.has(entry))) problems.push(`${file}: an entry was added`);
    } else if (!/\/api\/[^/]+\.api\.md$/.test(file)) formatted.push(file); // API reports are regenerated; CI checks them
  }

  const scratch = mkdtempSync(path.join(tmpdir(), 'format-pure-'));
  try {
    const extract = (commit, name) => {
      const folder = path.join(scratch, name);
      mkdirSync(folder);
      git('archive', '-o', `${folder}.tar`, commit, '--', ...formatted);
      execFileSync('tar', ['-xf', `${folder}.tar`, '-C', folder]);
      return folder;
    };
    if (formatted.length > 0) {
      const output = extract(before, 'before');
      const committed = extract(ref, 'after');
      const preset = path.join(scratch, 'preset.json');
      writeFileSync(preset, git('show', `${before}:${PRESET}`));
      const status = run(
        ['--disable-nested-config', '-c', preset, '--no-error-on-unmatched-pattern', ...formatted],
        { cwd: output },
      );
      if (status !== 0) fail(`oxfmt could not format the files of ${before}.`);
      for (const file of formatted) {
        if (
          !readFileSync(path.join(output, file)).equals(readFileSync(path.join(committed, file)))
        ) {
          problems.push(`${file}: not the formatter's output`);
        }
      }
    }
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }

  if (problems.length > 0) {
    fail(
      `${ref} is not a pure formatting commit. Do not use the recipe of CONTRIBUTING.md with it:\n  ${problems.join('\n  ')}`,
    );
  }
  console.log(`${ref} is the formatter's output: ${formatted.length} files.`);
}

const [command, ref] = process.argv.slice(2);
if (command === undefined) check();
else if (command === 'write') process.exit(oxfmtOnTree('--write'));
else if (command === 'pure' && ref !== undefined) pure(ref);
else fail('usage: node scripts/ci/format-check.mjs [write | pure <ref>]');
