#!/usr/bin/env node
// Gets a change ready to be submitted. It holds what an author has to know at that moment, so that no file an agent loads at the start has to:
//
//   node scripts/submit.mjs [--base <ref>]
//
// It formats, checks what is quick to check, asks what people notice, and starts the description. What is left to do is printed with the exact command; run it again until it says "Ready". It never commits, pushes or opens anything.
//
//   node scripts/submit.mjs --hook     before an agent's `git push` (.claude/settings.json): silent if the change says what people notice,
//                                      else it stops the push once and names this command. It never stops the same branch twice.
import { spawnSync } from 'node:child_process';
import { existsSync, readFileSync, realpathSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

import { answer, isQuietTitle } from './changes/notes.mjs';
import { changeNames, context, git, ways } from './changes.mjs';

const ROOT = resolve(fileURLToPath(new URL('..', import.meta.url)));
const SELF = 'node scripts/submit.mjs';
const PLACE = 'TODO';

const OPEN = new RegExp(`^Change:[ \\t]*${PLACE}.*$`, 'm');

const DESCRIPTION = (
  change,
) => `**Before:** ${PLACE} what a person saw or could not do, in plain words

**After:** ${PLACE} what they see now

**How:** ${PLACE} the cause and the change, in a few sentences

**Verified:** ${PLACE} each command you ran and what it showed

**Not verified:** ${PLACE} what a reviewer should not take for granted
${change === undefined ? '' : `\nChange: ${change}\n`}`;

/** The checks for what changed, most of them too slow to run here. Each is a rule of AGENTS.md or docs/ui-next/AGENTS.md. */
export function checksFor(paths) {
  const any = (rule) => paths.some((path) => rule.test(path) && !path.endsWith('.md'));
  const packages = new Set(
    paths
      .filter((path) => path.endsWith('.go'))
      .map((path) => `./${path.split('/').slice(0, -1).join('/')}`),
  );
  const out = [];
  if (packages.size > 0)
    out.push(
      `GOWORK=off GOTOOLCHAIN=local go test -short ${packages.size > 8 ? './...' : [...packages].join(' ')}`,
    );
  if (any(/^(?:ui-next|packages\/kit)\//)) out.push('pnpm --filter @omniviewdev/kit run verify');
  if (any(/^(?:ui-next|consent-ui|packages\/[^/]+\/src)\/.*\.tsx?$/)) {
    const folders = new Set(
      paths
        .filter((path) => /^ui-next\/.*\.tsx?$/.test(path))
        .map((path) => path.split('/').slice(0, -1).join('/')),
    );
    if (folders.size > 0)
      out.push(`pnpm test ${folders.size > 8 ? 'ui-next' : [...folders].join(' ')}`);
    out.push('task check:ui-typecheck');
  }
  if (any(/^packages\/omniviewdev-runtime\/src\//))
    out.push('pnpm --filter @omniviewdev/runtime run api:check');
  if (any(/\/probes\//)) out.push('task local:probes -- --changed');
  if (any(/^(?:scripts\/ci|\.github\/workflows)\//)) out.push('node --test scripts/ci/*.test.mjs');
  return out;
}

const lines = (output) => output.split('\n').filter(Boolean);

/** What this branch changes since it left `base`, and what it says about it. */
function read(root, base) {
  const branch = git(root, ['branch', '--show-current']).trim();
  const from = git(root, ['merge-base', base, 'HEAD']).trim();
  const changed = (filter) =>
    git(root, ['diff', '--name-only', '-z', `--diff-filter=${filter}`, from, 'HEAD'])
      .split('\0')
      .filter(Boolean);
  const subjects = lines(git(root, ['log', '--reverse', '--format=%s', `${from}..HEAD`]));
  const paths = changed('ACDMRT');
  // *.local is ignored by Git, and each branch has its own.
  const description = `pull-request.${branch.replace(/[^\w.-]+/g, '-')}.local`;
  const body = existsSync(join(root, description))
    ? readFileSync(join(root, description), 'utf8')
    : undefined;
  const added = changeNames(changed('AM'));
  const known = context(root, paths);
  const said = subjects.map((title) =>
    answer({
      title,
      body: (body ?? '').replace(OPEN, ''),
      added,
      known: known.waiting.map(({ id }) => id),
      paths,
    }),
  );
  // One commit that people notice is enough to ask.
  const verdict = said.find(({ ok }) => !ok) ?? said[0];
  return { branch, from, subjects, paths, description, body, added, known, verdict };
}

function tidy(root) {
  const formatter = join(root, 'scripts/ci/format-check.mjs');
  const run = (command, args) => spawnSync(command, args, { cwd: root, encoding: 'utf8' });
  const todo = [];
  if (!existsSync(join(root, 'node_modules/.bin/oxfmt'))) {
    todo.push('`pnpm install`, then run this again: without it nothing is formatted or linted.');
    return todo;
  }
  const formatted = run(process.execPath, [formatter, 'write']);
  if (formatted.status !== 0) todo.push(`Formatting failed:\n${formatted.stderr.trim()}`);
  return todo;
}

function lint(root, paths) {
  const linter = join(root, 'node_modules/.bin/oxlint');
  const files = paths.filter(
    (path) =>
      /^(?:ui-next|consent-ui|bench|packages)\/.*\.(?:[cm]?[jt]sx?)$/.test(path) &&
      existsSync(join(root, path)),
  );
  if (files.length === 0 || !existsSync(linter)) return [];
  const result = spawnSync(linter, ['--quiet', ...files], { cwd: root, encoding: 'utf8' });
  return result.status === 0
    ? []
    : [`Fix the lint errors:\n${lines(result.stdout).slice(0, 40).join('\n')}`];
}

function gofmt(root, paths) {
  const files = paths.filter((path) => path.endsWith('.go') && existsSync(join(root, path)));
  if (files.length > 0) spawnSync('gofmt', ['-w', ...files], { cwd: root });
}

export function submit(root, { base = 'origin/main' } = {}) {
  const state = read(root, base);
  if (state.branch === '' || state.subjects.length === 0) {
    const dirty = git(root, ['status', '--porcelain']).trim() !== '';
    console.log(
      `Nothing to submit: ${state.branch || 'this checkout'} has no commit that ${base} does not have.${dirty ? ' Commit your change on a branch first.' : ''}`,
    );
    return 1;
  }
  const todo = tidy(root);
  gofmt(root, state.paths);
  todo.push(...lint(root, state.paths));

  const size = spawnSync(
    process.execPath,
    [join(ROOT, 'scripts/changes.mjs'), 'size', '--base', state.from, '--root', root],
    { encoding: 'utf8' },
  );
  if (size.status !== 0) todo.push(size.stderr.trim());
  const files = spawnSync(
    process.execPath,
    [join(ROOT, 'scripts/changes.mjs'), 'check', '--root', root],
    { encoding: 'utf8', env: { ...process.env, GITHUB_EVENT_PATH: '' } },
  );
  if (files.status !== 0) todo.push(`Repair the change files:\n${files.stderr.trim()}`);

  // The first commit can be the test that failed: the title is of what people notice.
  const title = state.subjects.find((subject) => !isQuietTitle(subject)) ?? state.subjects[0];
  const { verdict } = state;
  const told = state.added.join(', ');
  const file = join(root, state.description);
  if (state.body === undefined)
    writeFileSync(file, DESCRIPTION(told || (verdict.ok ? undefined : PLACE)));
  else if (told) writeFileSync(file, state.body.replace(OPEN, `Change: ${told}`));
  state.body = readFileSync(file, 'utf8');
  if (!verdict.ok)
    todo.push(
      `Say what people notice.${verdict.said ? ` ${verdict.said}` : ''} One of:\n${ways(state.known)}`,
    );
  const dirty = lines(git(root, ['status', '--porcelain']));
  if (dirty.length > 0)
    todo.push(
      `Commit what is not committed (formatting may have changed files):\n${dirty.slice(0, 10).join('\n')}`,
    );
  const checks = checksFor(state.paths);
  if (state.body.includes(PLACE)) {
    const run =
      checks.length > 0
        ? ` Run these first and give their results under Verified; what you did not run goes under Not verified:\n${checks.join('\n')}`
        : '';
    todo.push(
      `Write the description in ${state.description}: replace each ${PLACE}, and leave out a part that has nothing to say.${run}`,
    );
  }

  if (todo.length > 0) {
    console.log(
      `${todo.length} to do, then run \`${SELF}\` again.\n\n${todo.map((item) => `- ${item.replaceAll('\n', '\n  ')}`).join('\n')}`,
    );
    return 1;
  }
  const target = base.replace(/^origin\//, '');
  console.log(
    [
      `Ready: this change ${verdict.said}.`,
      `  git push -u origin ${state.branch}`,
      `  gh pr create --base ${target} --title ${JSON.stringify(title)} --body-file ${state.description}`,
      'The title says what changes for a person; a reader who knows nothing of the work should understand it.',
    ].join('\n'),
  );
  return 0;
}

const PUSH = /(?:^|[\s;&|(])git((?:\s+-[cC]\s+\S+)*)\s+push\b([^;&|\n]*)/;
const NOT_FOR_REVIEW = /\s(?:--delete|-d|--tags|--dry-run|-n)\b|[\s:]\S*\bwip\//;

/** The directory a command pushes from, if it pushes a branch that is meant to be reviewed. Agents work in worktrees: `cd ../worktrees/x && git push`, or `git -C`. */
export function pushedFrom(command, cwd) {
  const push = PUSH.exec(command);
  if (push === null || NOT_FOR_REVIEW.test(push[2])) return undefined;
  const moved = [...command.slice(0, push.index).matchAll(/(?:^|[;&|(\n]\s*)cd\s+([^\s;&|]+)/g)];
  const given = /-C\s+(\S+)/.exec(push[1]);
  return [...moved, ...(given ? [given] : [])].reduce(
    (at, [, to]) => resolve(at, to.replace(/^(["'])(.*)\1$/, '$2')),
    cwd,
  );
}

/** 2 stops the call and shows the agent what stderr says; anything else lets it run. A fault of this hook never stops work. */
export function hook(input) {
  const { cwd, tool_input: call } = JSON.parse(input);
  const from = pushedFrom(call?.command ?? '', cwd);
  if (from === undefined) return 0;
  const root = git(from, ['rev-parse', '--show-toplevel']).trim();
  if (!existsSync(join(root, 'scripts/submit.mjs'))) return 0;
  const { branch, paths, verdict } = read(root, 'origin/main');
  if (/^(?:wip\/|main$|release\/|$)/.test(branch) || paths.length === 0) return 0;
  if (verdict.ok) return 0;
  const seen = resolve(root, git(root, ['rev-parse', '--git-path', 'submit-asked']).trim());
  const asked = existsSync(seen) ? lines(readFileSync(seen, 'utf8')) : [];
  if (asked.includes(branch)) return 0;
  writeFileSync(seen, `${[...asked, branch].join('\n')}\n`);
  console.error(
    `Not pushed yet: this branch does not say what people notice. Run \`${SELF}\`: it formats, checks and says what is left. To push work in progress, use a wip/ branch. This stops you once.`,
  );
  return 2;
}

if (
  process.argv[1] !== undefined &&
  import.meta.url === pathToFileURL(realpathSync(process.argv[1])).href
) {
  const args = process.argv.slice(2);
  if (args.includes('--hook')) {
    try {
      process.exitCode = hook(readFileSync(0, 'utf8'));
    } catch {
      process.exitCode = 0;
    }
  } else {
    try {
      const at = args.indexOf('--base');
      const root = git(process.cwd(), ['rev-parse', '--show-toplevel']).trim();
      process.exitCode = submit(root, at < 0 ? {} : { base: args[at + 1] });
    } catch (error) {
      console.error(error.message);
      process.exitCode = 1;
    }
  }
}
