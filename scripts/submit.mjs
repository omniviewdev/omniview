#!/usr/bin/env node
// Gets a change ready to be submitted. It holds what an author has to know at that moment, so that no file an agent loads at the start has to:
//
//   node scripts/submit.mjs [--base <ref>]
//
// It formats, checks what is quick to check, asks what people notice, and starts the description. What is left to do is printed with the exact command; run it again until it says "Ready". It never commits, pushes or opens anything.
//
//   node scripts/submit.mjs --hook     before an agent's `git push` (.claude/settings.json): silent if the change says what people notice,
//                                      else it stops the push once and names this command. It never stops the same branch twice.
// The hook runs these scripts as origin/main has them, never as the branch that is checked out has them.
import { spawnSync } from 'node:child_process';
import { existsSync, lstatSync, readFileSync, realpathSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

import { answer, isQuietTitle } from '../packages/omniviewdev-vite-plugin/changes/notes.mjs';
import { quoted } from '../packages/omniviewdev-vite-plugin/changes/size.mjs';
import {
  changeNames,
  context,
  git,
  ways,
} from '../packages/omniviewdev-vite-plugin/changes/cli.mjs';

const ROOT = resolve(fileURLToPath(new URL('..', import.meta.url)));
const SELF = 'node scripts/submit.mjs';
const PLACE = 'TODO';

/** A word for a shell: nothing in a commit subject or the name of a branch is run. */
export const sh = (word) =>
  /^[\w@%+=:,./-]+$/.test(word) ? word : `'${word.replaceAll("'", `'\\''`)}'`;
const isFile = (path) => existsSync(path) && lstatSync(path).isFile();

const OPEN = new RegExp(`^Change:[ \\t]*${PLACE}.*$`, 'm');
// A part that nobody wrote yet. The word can stand in the text of a change.
const UNWRITTEN = new RegExp(`^(?:\\*\\*[^*\\n]+\\*\\*|Change:)[ \\t]*${PLACE}\\b`, 'm');

const DESCRIPTION = (
  change,
) => `**Before:** ${PLACE} what a person saw or could not do, in plain words

**After:** ${PLACE} what they see now

**How:** ${PLACE} the cause and the change, in a few sentences

**Verified:** ${PLACE} each command you ran and what it showed

**Not verified:** ${PLACE} what a reviewer should not take for granted
${change === undefined ? '' : `\nChange: ${change}\n`}`;

/** The checks for what changed, most of them too slow to run here. Each is a rule of AGENTS.md or docs/ui-next/AGENTS.md. `has` says whether a folder is there and has tests. */
export function checksFor(paths, has = () => true, moduleOf = () => undefined) {
  const any = (rule) => paths.some((path) => rule.test(path) && !path.endsWith('.md'));
  const folder = (path) => path.split('/').slice(0, -1).join('/');
  const packages = new Set(
    paths
      .filter((path) => path.endsWith('.go') && !/(?:^|\/)testdata\//.test(path))
      .map(folder)
      .filter((at) => has(at, 'go')),
  );
  const out = [];
  // A module of its own is no package of this one.
  const modules = new Set([...packages].map((at) => moduleOf(at)).filter(Boolean));
  for (const at of modules) {
    out.push(`(cd ${sh(at)} && GOWORK=off GOTOOLCHAIN=local go test -short ./...)`);
    for (const inside of packages) if (moduleOf(inside) === at) packages.delete(inside);
  }
  if (packages.size > 0)
    out.push(
      `GOWORK=off GOTOOLCHAIN=local go test -short ${packages.size > 8 ? './...' : [...packages].map((at) => `./${at}`).join(' ')}`,
    );
  if (any(/^(?:ui-next|packages\/kit)\//)) out.push('pnpm --filter @omniviewdev/kit run verify');
  if (any(/^(?:ui-next|consent-ui|packages\/[^/]+\/src)\/.*\.tsx?$/)) {
    const folders = new Set(
      paths
        .filter((path) => /^ui-next\/.*\.tsx?$/.test(path))
        .map(folder)
        .filter((at) => has(at, 'ui')),
    );
    if (folders.size > 0)
      out.push(`pnpm test ${folders.size > 8 ? 'ui-next' : [...folders].map(quoted).join(' ')}`);
    out.push('task check:ui-typecheck');
  }
  if (any(/^packages\/omniviewdev-runtime\/src\//))
    out.push(
      'pnpm --filter @omniviewdev/runtime run test',
      'pnpm --filter @omniviewdev/runtime run api:check',
    );
  if (any(/\/probes\//)) out.push('task local:probes -- --changed');
  if (any(/^(?:scripts\/ci|\.github\/workflows)\//)) out.push('node --test scripts/ci/*.test.mjs');
  return out;
}

const lines = (output) => output.split('\n').filter(Boolean);
const records = (output) => output.split('\0').filter(Boolean);

/** What is not committed: `[{ path, untracked }]`. */
const uncommitted = (root) =>
  records(git(root, ['status', '--porcelain', '--no-renames', '--untracked-files=all', '-z'])).map(
    (line) => ({ path: line.slice(3), untracked: line.startsWith('??') }),
  );

const isRef = (root, name) =>
  spawnSync('git', ['-C', root, 'rev-parse', '--verify', '--quiet', name]).status === 0;
/** What a pull request goes into. In the clone of a fork, `origin` is the fork, and may be behind. */
const mainOf = (root) => (isRef(root, 'upstream/main') ? 'upstream/main' : 'origin/main');

/** The branch below this one, where it stands on another that is not in `base`: a stacked pull request is compared with that. */
function below(root, branch, base) {
  const own = new Set([branch, `origin/${branch}`, base]);
  const tip = git(root, ['rev-parse', 'HEAD']).trim();
  const ahead = (name) => Number(git(root, ['rev-list', '--count', `${base}..${name}`]));
  return lines(
    git(root, [
      'for-each-ref',
      '--merged=HEAD',
      `--no-merged=${base}`,
      '--format=%(objectname) %(refname:short)',
      'refs/remotes/origin',
      'refs/heads',
    ]),
  )
    .map((line) => line.split(' '))
    .filter(([commit, name]) => commit !== tip && !own.has(name))
    .map(([, name]) => ({ name, ahead: ahead(name) }))
    .sort((a, b) => b.ahead - a.ahead)[0]?.name;
}

/** The file of a branch: *.local is ignored by Git. Each name has one of its own, whatever is in it. */
export const descriptionOf = (branch) =>
  `pull-request.${encodeURIComponent(branch)
    .replace(/[!'()*]/g, (mark) => `%${mark.charCodeAt(0).toString(16)}`)
    .replaceAll('%2F', '+')}.local`;

/** What this branch changes since it left `base`, and what it says about it. `pending` is what a command is about to commit before it pushes: `{ branch, title }`. */
function read(root, base, pending) {
  const branch = pending?.branch ?? git(root, ['branch', '--show-current']).trim();
  const from = git(root, ['merge-base', base, 'HEAD']).trim();
  const changed = (filter) =>
    records(
      git(root, [
        'diff',
        '--name-only',
        '--no-renames',
        '-z',
        `--diff-filter=${filter}`,
        from,
        'HEAD',
      ]),
    );
  // A commit that is folded into the one before it has no title of its own.
  const subjects = lines(
    git(root, ['log', '--reverse', '--no-merges', '--format=%s', `${from}..HEAD`]),
  ).filter((title) => !/^(?:fixup|squash|amend)! /.test(title));
  const paths = changed('ACDMRT');
  const added = changeNames(changed('AM'));
  if (pending !== undefined) {
    if (pending.title !== undefined) subjects.push(pending.title);
    const waiting = uncommitted(root).map(({ path }) => path);
    paths.push(...waiting);
    added.push(...changeNames(waiting));
  }
  const description = descriptionOf(branch);
  const body = existsSync(join(root, description))
    ? readFileSync(join(root, description), 'utf8')
    : undefined;
  const known = context(root, paths);
  const said = subjects.map((title) =>
    answer({
      title,
      body: (body ?? '').replace(OPEN, ''),
      added,
      removed: changeNames(changed('D')),
      known: known.waiting.map(({ id }) => id),
      paths,
    }),
  );
  // One commit that people notice is enough to ask.
  const verdict = said.find(({ ok }) => !ok) ?? said[0];
  return { branch, from, subjects, paths, description, body, added, known, verdict };
}

const start = (root, command, args, env) =>
  spawnSync(command, args, { cwd: root, encoding: 'utf8', env: { ...process.env, ...env } });
/** What a tool that failed said, also when it did not start. */
const said = ({ error, stdout, stderr }) =>
  lines(`${error?.message ?? ''}\n${stdout ?? ''}\n${stderr ?? ''}`)
    .slice(0, 40)
    .join('\n');

/** Runs `tool` over `files` in parts that fit a command line. The first failure, or nothing. */
function over(files, tool) {
  for (let i = 0; i < files.length; i += 400) {
    const result = tool(files.slice(i, i + 400));
    if (result.status !== 0) return result;
  }
  return undefined;
}

/** Formats and lints `files`, those of this change that are committed. What somebody else has open in the same checkout is not touched. */
function tidy(root, files, added) {
  const todo = [];
  const tool = (name) => join(root, 'node_modules/.bin', name);
  if (!existsSync(tool('oxfmt')))
    todo.push('`pnpm install`, then run this again: without it nothing is formatted or linted.');
  else {
    const isNew = new Set(added);
    for (const [part, env] of [
      [files.filter((path) => !isNew.has(path)), {}],
      // As scripts/ci/format-check.mjs does: a new file is formatted, also where its folder is still pending.
      [files.filter((path) => isNew.has(path)), { OXFMT_NEW_FILES: '1' }],
    ]) {
      const failed = over(part, (some) =>
        start(
          root,
          tool('oxfmt'),
          ['--disable-nested-config', '--write', '--no-error-on-unmatched-pattern', '--', ...some],
          env,
        ),
      );
      if (failed) todo.push(`Formatting failed:\n${said(failed)}`);
    }
    const scripts = files.filter((path) =>
      /^(?:ui-next|consent-ui|bench|packages)\/.*\.(?:[cm]?[jt]sx?)$/.test(path),
    );
    const failed = over(scripts, (some) =>
      start(root, tool('oxlint'), [
        '--quiet',
        // Generated files are not linted, and a change can have no others.
        '--no-error-on-unmatched-pattern',
        '--',
        ...some,
      ]),
    );
    if (failed) todo.push(`Fix what the linter says:\n${said(failed)}`);
  }
  const go = files.filter((path) => path.endsWith('.go')).map((path) => `./${path}`);
  if (go.length > 0) {
    // CI uses goimports, which also sorts the imports.
    const name = ['goimports', 'gofmt'].find(
      (one) => start(root, one, ['-l', go[0]]).error === undefined,
    );
    if (name === undefined)
      todo.push('Install Go: gofmt is not here, so nothing formats the Go files.');
    else {
      const failed = over(go, (some) => start(root, name, ['-w', ...some]));
      if (failed) todo.push(`Fix the Go files:\n${said(failed)}`);
    }
  }
  return todo;
}

export function submit(root, { base: given } = {}) {
  const base = given ?? mainOf(root);
  if (!isRef(root, base)) {
    // A clone of one branch keeps no other one, so the fetch names where it goes. One with a part of the history can't say where a branch left main.
    const isShallow = git(root, ['rev-parse', '--is-shallow-repository']).trim() === 'true';
    const name = base.replace(/^origin\//, '');
    console.log(
      `${base} is not here: git fetch ${isShallow ? '--unshallow ' : ''}origin ${sh(name === base ? base : `+${name}:refs/remotes/${base}`)}`,
    );
    return 1;
  }
  const state = read(root, base);
  const ahead = state.subjects.length;
  if (/^(?:main)?$/.test(state.branch)) {
    console.log(
      `${state.branch === '' ? 'No branch is checked out' : 'This is main'}. ${ahead > 0 ? 'Take the commits to a branch' : 'Commit on a branch'}: git switch -c <type>/<name>`,
    );
    return 1;
  }
  if (ahead === 0) {
    console.log(
      `Nothing to submit: ${state.branch} has no commit that ${base} does not have.${uncommitted(root).length > 0 ? ' Commit your change first.' : ''}`,
    );
    return 1;
  }
  const again = `${SELF}${given === undefined ? '' : ` --base ${sh(given)}`}`;
  const lower = given === undefined ? below(root, state.branch, base) : undefined;
  if (lower !== undefined) {
    console.log(
      `${state.branch} stands on ${lower}, which is not in main. If that is a pull request of its own: ${SELF} --base ${sh(lower)}. If all of it is one pull request: ${SELF} --base ${base}`,
    );
    return 1;
  }

  const open = new Set(uncommitted(root).map(({ path }) => path));
  const files = state.paths.filter((path) => !open.has(path) && isFile(join(root, path)));
  const isNew = records(
    git(root, ['diff', '--name-only', '-z', '--diff-filter=A', state.from, 'HEAD']),
  );
  const todo = tidy(root, files, isNew);

  const run = (args) =>
    spawnSync(process.execPath, [join(ROOT, 'scripts/changes.mjs'), ...args, '--root', root], {
      encoding: 'utf8',
      env: { ...process.env, GITHUB_EVENT_PATH: '' },
    });
  const size = run(['size', '--base', state.from]);
  if (size.status !== 0) todo.push(said(size));
  const notes = run(['check', '--base', state.from]);
  // What somebody else has open in this checkout is not of this change.
  const theirs = uncommitted(root).filter(({ path }) => !state.paths.includes(path));
  const wrong = said(notes)
    .split('\n')
    .filter((line) => !theirs.some(({ path }) => line.startsWith(`${path}: `)));
  if (notes.status !== 0 && wrong.length > 0)
    todo.push(`Repair the change files:\n${wrong.join('\n')}`);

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

  const mine = new Set(state.paths);
  const left = uncommitted(root);
  const own = left.filter(({ path }) => mine.has(path));
  const others = left.filter(({ path }) => !mine.has(path));
  const names = (list) =>
    `${list
      .slice(0, 10)
      .map(({ path }) => quoted(path))
      .join('\n')}${list.length > 10 ? `\nand ${list.length - 10} more` : ''}`;
  if (own.length > 0)
    todo.push(`Commit what is not committed (formatting may have changed files):\n${names(own)}`);

  const has = (at, language) => {
    if (!existsSync(join(root, at))) return false;
    if (language === 'go') return true;
    return records(git(root, ['ls-files', '-z', '--', at])).some((path) =>
      /\.test\.tsx?$/.test(path),
    );
  };
  const moduleOf = (at) => {
    for (let part = at; part !== ''; part = part.split('/').slice(0, -1).join('/'))
      if (existsSync(join(root, part, 'go.mod'))) return part;
    return undefined;
  };
  const checks = checksFor(state.paths, has, moduleOf);
  if (UNWRITTEN.test(state.body)) {
    const run =
      checks.length > 0
        ? ` Run these first and give their results under Verified; what you did not run goes under Not verified:\n${checks.join('\n')}`
        : '';
    todo.push(
      `Write the description in ${state.description}: replace each ${PLACE}, and leave out a part that has nothing to say.${run}`,
    );
  }

  const apart =
    others.length > 0 ? `\n\nNot committed, so not part of this change:\n${names(others)}` : '';
  if (todo.length > 0) {
    console.log(
      `${todo.length} to do, then run \`${again}\` again.\n\n${todo.map((item) => `- ${item.replaceAll('\n', '\n  ')}`).join('\n')}${apart}`,
    );
    return 1;
  }
  const remote = ['origin', 'upstream', ...lines(git(root, ['remote']))].find((name) =>
    base.startsWith(`${name}/`),
  );
  const target = base.slice(remote === undefined ? 0 : remote.length + 1);
  console.log(
    `${[
      `Ready: this change ${verdict.said}. It is ${ahead === 1 ? 'one commit' : `${ahead} commits`} on ${base}.`,
      `  git push -u origin ${sh(state.branch)}`,
      `  gh pr create --base ${sh(target)} --title ${sh(title)} --body-file ${sh(state.description)}`,
      'The title says what changes for a person; a reader who knows nothing of the work should understand it.',
    ].join('\n')}${apart}`,
  );
  return 0;
}

/** The words without those that say where the output goes: `>/dev/null`, `2> log`, and what is left of `2>&1`. */
const redirected = (words) =>
  words.filter(
    (word, i) => !/^\d*[<>]/.test(word) && !(i > 0 && /^\d*(?:>>?|<)$/.test(words[i - 1])),
  );

/** The simple commands of a shell line, each as its words: `a "b c" && d` is [['a', 'b c'], ['d']]. What stands in quotes or in a here-document is no command. */
export function commandsOf(line) {
  const text = line
    // "$(cat <<'EOF' … EOF)", as agents write the message of a commit, is the text in it.
    .replace(
      /"\$\(cat <<-?[ \t]*(["']?)(\w+)\1[ \t]*\n([\s\S]*?)\n[ \t]*\2[ \t]*\n?[ \t]*\)"/g,
      (_, mark, end, body) => `'${body.replaceAll("'", `'\\''`)}'`,
    )
    .replace(/<<-?[ \t]*(["']?)(\w+)\1([^\n]*)\n[\s\S]*?(?:\n[ \t]*\2(?=\n|$)|$)/g, '$3');
  const commands = [[]];
  let word;
  const end = () => {
    if (word !== undefined) commands.at(-1).push(word);
    word = undefined;
  };
  for (const [part] of text.matchAll(
    /(?<=^|[\s;&|()])#[^\n]*|\\[\s\S]|\$(?=')|'[^']*'|"(?:\\[\s\S]|[^"\\])*"|[;&|()\n]|[ \t]+|[^\s\\'";&|()]+|["']/g,
  )) {
    if (part.startsWith('#') && word === undefined) continue;
    if (/^[;&|()\n]$/.test(part)) {
      end();
      if (commands.at(-1).length > 0) commands.push([]);
    } else if (/^[ \t]/.test(part)) end();
    else if (part === '\\\n' || part === '$') continue;
    else if (part.startsWith('\\')) word = (word ?? '') + part.slice(1);
    else if (/^["']./s.test(part))
      word = (word ?? '') + part.slice(1, -1).replace(/\\(["\\$`])/g, '$1');
    else word = (word ?? '') + part;
  }
  end();
  return commands.map(redirected).filter((words) => words.length > 0);
}

// Options of git, before its command, that take a word of their own.
const WITH_WORD = ['-C', '-c', '--git-dir', '--work-tree', '--namespace'];
const NOT_FOR_REVIEW = ['--delete', '-d', '--dry-run', '-n', '--help', '-h'];

// What can stand before a command and leaves it what it is.
const BEFORE =
  /^(?:\w+=.*|env|command|sudo|time|nohup|exec|if|elif|then|else|do|while|until|!|\{)$/s;
function bare(words) {
  let i = 0;
  while (i < words.length)
    if (words[i] === 'timeout') {
      i += 1;
      while (words[i]?.startsWith('-'))
        i += /^(?:-[ks]|--signal|--kill-after)$/.test(words[i]) ? 2 : 1;
      i += 1;
    } else if (BEFORE.test(words[i])) i += 1;
    else break;
  return words.slice(i);
}

/** The first line of the message a commit is given, or nothing where only the shell or a file knows it. */
function titleOf(args) {
  for (let i = 0; i < args.length; i += 1) {
    const [, given] = /^(?:--message=|-[a-ln-zA-Z]*m)(.*)$/s.exec(args[i]) ?? [];
    const text = args[i] === '--message' || given === '' ? args[i + 1] : given;
    if (text !== undefined) return /^\s*$|[$`]/.test(text) ? undefined : text.trim().split('\n')[0];
  }
  return undefined;
}

/**
 * What a command pushes for review, or nothing: `{ from, refs, pending }`. `from` is the directory: agents work in worktrees, `cd ../worktrees/x && git push` or `git -C`. `refs` are the branches it names.
 * `pending` is what it commits before: `{ title, message, branch }`, where `message` holds what the command says to Git about the commit.
 */
export function pushedFrom(command, cwd) {
  let at = cwd;
  let pending;
  let branch;
  for (const all of commandsOf(command)) {
    const [name, ...args] = bare(all);
    const program = name?.split('/').at(-1);
    if (program === 'cd' || program === 'pushd') {
      // A directory that only the shell knows: the hook looks where the session is.
      const to = (args[0] ?? '').replace(/^\$(?:PWD|\{PWD\})/, at);
      if (!/[$`~]|^-?$/.test(to)) at = resolve(at, to);
    } else if (['bash', 'sh', 'zsh'].includes(program) && args.some((arg) => /^-\w*c$/.test(arg))) {
      const inner = pushedFrom(args[args.findIndex((arg) => /^-\w*c$/.test(arg)) + 1] ?? '', at);
      if (inner !== undefined) return inner;
    } else if (program === 'git') {
      let i = 0;
      let from = at;
      while (args[i]?.startsWith('-')) {
        if (args[i] === '-C') from = resolve(from, (args[i + 1] ?? '').replace(/^\$PWD/, at));
        i += WITH_WORD.includes(args[i]) ? 2 : 1;
      }
      const [verb, ...rest] = args.slice(i);
      const after = (...flags) => rest[rest.findIndex((arg) => flags.includes(arg)) + 1];
      if (['checkout', 'switch'].includes(verb) && rest.some((arg) => /^-[bBcC]$/.test(arg)))
        branch = after('-b', '-B', '-c', '-C');
      if (verb === 'commit') pending = { title: titleOf(rest), message: rest.join('\n'), branch };
      if (verb !== 'push' || rest.some((arg) => NOT_FOR_REVIEW.includes(arg))) continue;
      const [, ...refs] = rest.filter((arg) => !arg.startsWith('-'));
      const forReview = refs.filter(
        (ref) => !/^(?::|v\d|refs\/tags\/)|:refs\/tags\/|(?:^|:|\/heads\/)wip\//.test(ref),
      );
      if (forReview.length === 0 && (refs.length > 0 || rest.includes('--tags'))) continue;
      return { from, refs: forReview.map((ref) => ref.replace(/^\+/, '').split(':')[0]), pending };
    }
  }
  return undefined;
}

/** 2 stops the call and shows the agent what stderr says; anything else lets it run. A fault of this hook never stops work. */
export function hook(input) {
  const { cwd, tool_input: call } = JSON.parse(input);
  const push = pushedFrom(call?.command ?? '', cwd);
  if (push === undefined) return 0;
  const root = git(push.from, ['rev-parse', '--show-toplevel']).trim();
  if (!existsSync(join(root, 'scripts/submit.mjs'))) return 0;
  const here = push.pending?.branch ?? git(root, ['branch', '--show-current']).trim();
  if (/^(?:wip\/|main$|release\/|$)/.test(here)) return 0;
  // A name that the shell works out is this branch: `git push origin "$(git branch --show-current)"`.
  const isHere = (ref) =>
    /^(?:HEAD|@)$|[$`]/.test(ref) || ref.replace(/^refs\/heads\//, '') === here;
  if (push.refs.length > 0 && !push.refs.some(isHere)) return 0;
  const pending = push.pending && { ...push.pending, branch: here };
  const main = mainOf(root);
  const { paths, verdict, from, known } = read(root, below(root, here, main) ?? main, pending);
  // No title that is known, or nothing changed: there is nothing to ask about.
  if (paths.length === 0 || (verdict?.ok ?? true)) return 0;
  // The answer can stand in a commit message, such as "Change: none, <why>".
  const messages = records(git(root, ['log', '-z', '--format=%B', `${from}..HEAD`]));
  const names = known.waiting.map(({ id }) => id);
  if ([...messages, pending?.message ?? ''].some((body) => answer({ body, known: names }).ok))
    return 0;
  const seen = resolve(root, git(root, ['rev-parse', '--git-path', 'submit-asked']).trim());
  const asked = existsSync(seen) ? lines(readFileSync(seen, 'utf8')) : [];
  if (asked.includes(here)) return 0;
  writeFileSync(seen, `${[...asked, here].join('\n')}\n`);
  console.error(
    `Not pushed yet: this branch does not say what people notice. ${pending ? 'Commit it, then run' : 'Run'} \`${SELF}\`: it formats, checks and says what is left. To push work in progress, use a wip/ branch. This stops you once.`,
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
    const line = args.join(' ');
    const base = /^--base[ =](\S+)$/.exec(line)?.[1];
    if (line !== '' && base === undefined) {
      console.log(`${SELF} [--base <ref>]   gets the commits of this branch ready to be submitted`);
      process.exitCode = line === '--help' ? 0 : 1;
    } else {
      try {
        const root = git(process.cwd(), ['rev-parse', '--show-toplevel']).trim();
        process.exitCode = submit(root, { base });
      } catch (error) {
        console.error(error.message);
        process.exitCode = 1;
      }
    }
  }
}
