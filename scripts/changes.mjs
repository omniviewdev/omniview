#!/usr/bin/env node
// What people are told about a change, and what may enter the repository. The rules are in scripts/changes/.
//
//   node scripts/changes.mjs add <name> --kind <kind> --area <area> --title '...' --body '...' [--<field> '...']...
//   node scripts/changes.mjs check [--base <ref>]     the change files, and with --base whether this change says what people notice
//   node scripts/changes.mjs size --base <ref>        the files a change adds
//   node scripts/changes.mjs prepare <version>        makes the folder of a release from what waits, and its notes
//   node scripts/changes.mjs notes <version>          writes the notes again, after an edit
//   node scripts/changes.mjs ready <version>          whether its tag can go out
//   node scripts/changes.mjs settle <version> --from <ref>   brings the folder of a release back to main
//
// Repo guard runs `check` and `size` with nothing installed but Node and Git.
import { spawnSync } from 'node:child_process';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

import {
  answer,
  compareVersions,
  fieldHelp,
  isQuietPath,
  lint,
  load,
  parse,
  readAreas,
  VERSION,
} from './changes/notes.mjs';
import {
  before,
  maintenance,
  notes,
  prepare,
  ready,
  releaseOf,
  settle,
  unfinished,
} from './changes/release.mjs';
import { changedFiles, judge } from './changes/size.mjs';

const ROOT = resolve(fileURLToPath(new URL('..', import.meta.url)));
const CLI = 'node scripts/changes.mjs';

export function git(root, args) {
  const result = spawnSync('git', ['-C', root, ...args], { encoding: 'utf8', maxBuffer: 1 << 28 });
  if (result.status !== 0)
    throw new Error(
      `git ${args.join(' ')}: ${result.stderr.trim() || 'found nothing. If this clone is shallow: git fetch --unshallow'}`,
    );
  return result.stdout;
}
const list = (output) => output.split('\0').filter(Boolean);
/** A text of somebody else on one line of the log, where the runner takes nothing in it for a command. */
const plain = (text) => text.replaceAll('##[', '# #[').replaceAll('::', ': :');

/** The names of the change files among `paths`. Only those that wait: a release that is out is history. */
export const changeNames = (paths) =>
  paths.flatMap((path) => /^\.changes\/next\/([^/]+)\.md$/.exec(path)?.[1] ?? []);

/** The areas whose `paths` in areas.json hold most of what changed. */
export function areasOf(areas, paths) {
  const count = new Map();
  for (const path of paths) {
    if (isQuietPath(path)) continue;
    let best;
    for (const [id, area] of Object.entries(areas))
      for (const prefix of area.paths ?? [])
        if (path.startsWith(prefix) && prefix.length > (best?.length ?? 0))
          best = { id, length: prefix.length };
    if (best) count.set(best.id, (count.get(best.id) ?? 0) + 1);
  }
  return [...count].sort((a, b) => b[1] - a[1]).map(([id]) => id);
}

/** The three answers, ready to run. */
export function ways({ areas, waiting, likely, version }) {
  const area = likely[0] ?? '<area>';
  const near = waiting.filter((change) => likely.includes(change.area));
  const show = (near.length > 0 ? near : waiting).slice(0, 6);
  return [
    '1. People notice it, and it is not told yet:',
    `     ${CLI} add <name> --kind <new|improved|changed|fixed|removed|security> --area ${area} --title '<what it is, as the app calls it>' --body '<what is different for the person who uses it>'`,
    `     A fault that a release had: --kind fixed --since '<the first release that had it, such as ${version}>'. Somebody has to act: --breaking true --action '<what to do>'. Gone: --kind removed --instead '<alternative, or None>'.`,
    `     Text with an apostrophe or a second paragraph: --body - <<'EOF'`,
    ...(likely.length > 1 ? [`     Areas this touches: ${likely.slice(0, 4).join(', ')}.`] : []),
    ...(likely.length === 0 ? [`     Areas: ${Object.keys(areas).join(', ')}.`] : []),
    '2. It is one more step of a change that waits for the release. A line in the description:  Change: <name>',
    ...(show.length > 0
      ? show.map(({ id, title }) => `     ${id}: ${title}`)
      : ['     (none waits yet)']),
    '3. Nobody who uses Omniview or writes a plugin notices. A line in the description:  Change: none, <why>',
  ].join('\n');
}

const newest = (releases) =>
  releases
    .map(({ version }) => version)
    .filter((version) => version !== 'next')
    .sort(compareVersions)
    .at(-1) ?? '<version>';

/** Everything `ways` needs, for the paths a change touches. */
export function context(root, paths) {
  const { areas, releases } = load(join(root, '.changes'));
  return {
    areas,
    likely: areasOf(areas, paths),
    waiting: releases.find(({ version }) => version === 'next')?.changes ?? [],
    version: newest(releases),
  };
}

// A re-run of a job gets the event of its first run, so the title and the description are read as they are now.
async function pullRequest(env) {
  if (!env.GITHUB_EVENT_PATH) return undefined;
  const pull = JSON.parse(readFileSync(env.GITHUB_EVENT_PATH, 'utf8')).pull_request;
  if (!pull) return undefined;
  try {
    const response = await fetch(pull.url, {
      headers: { authorization: `Bearer ${env.GITHUB_TOKEN}`, accept: 'application/json' },
      signal: AbortSignal.timeout(10_000),
    });
    if (response.ok) return await response.json();
  } catch {
    // The event's own copy is right on the first run.
  }
  return pull;
}

/** `since` names a release, and the next one is none yet: a fix of a fault that no release had is told to nobody. */
function notOut(root, releases, change) {
  const { since } = change;
  const latest = newest(releases);
  if (since === undefined || latest === '<version>' || !/^\d+\.\d+\.\d+/.test(since)) return [];
  return compareVersions(since, latest) <= 0 || isOut(root, since)
    ? []
    : [
        `since is the first release that had the fault, and ${since} is not out: the newest is ${latest}. If no release had it, it is no news`,
      ];
}

function add(root, given, fields) {
  const name = given.replace(/\.md$/, '');
  const dir = join(root, '.changes');
  const { body = '', ...front } = fields;
  const file = join(dir, 'next', `${name}.md`);
  if (existsSync(file))
    throw new Error(
      `.changes/next/${name}.md is there already. Edit it if what people notice has changed; else write "Change: ${name}" in the description.`,
    );
  const block = Object.entries(front).map(([key, value]) => `${key}: ${value}`);
  const text = `---\n${block.join('\n')}\n---\n\n${body.trim()}\n`;
  const { entry, problems } = parse(text, name);
  const { releases } = load(dir);
  const told = releases.find(({ changes }) => changes.some(({ id }) => id === name))?.version;
  const names = new Set(releases.flatMap(({ changes }) => changes.map(({ id }) => id)));
  const all = [
    ...problems,
    ...(entry ? lint(entry, readAreas(dir)) : []),
    ...(entry ? notOut(root, releases, entry) : []),
    ...(told ? [`"${name}" is already the name of a change in ${told}: take another`] : []),
    ...['fixes', 'replaces', 'removes']
      .filter((key) => entry?.[key] && !names.has(entry[key]))
      .map((key) => `${key} names "${entry[key]}", which is not a change here`),
  ];
  if (all.length > 0)
    throw new Error(`Not written:\n${all.map((problem) => `  - ${problem}`).join('\n')}`);
  mkdirSync(join(dir, 'next'), { recursive: true });
  writeFileSync(file, text);
  return `Wrote .changes/next/${name}.md. Commit it with the change.`;
}

const succeeds = (root, args) =>
  spawnSync('git', ['-C', root, ...args], { stdio: 'ignore', timeout: 10_000 }).status === 0;
const isOut = (root, version) =>
  succeeds(root, ['rev-parse', '--verify', '--quiet', `refs/tags/v${version}`]) ||
  succeeds(root, ['ls-remote', '--exit-code', 'origin', `refs/tags/v${version}`]);

/** A release that is out has told its changes. What is put into its folder afterwards, by hand or by a merge that Git resolved, would be told to nobody. */
function intoReleased(root, base) {
  const touched = new Map();
  const fields = list(
    git(root, ['diff', '--name-status', '--no-renames', '-z', base, 'HEAD', '--', '.changes']),
  );
  for (let i = 0; i + 1 < fields.length; i += 2) {
    const [, version, name] =
      /^\.changes\/(\d[^/]*)\/([^/]+\.md|release\.json)$/.exec(fields[i + 1]) ?? [];
    if (version !== undefined)
      touched.set(version, [...(touched.get(version) ?? []), { name, status: fields[i] }]);
  }
  return [...touched].flatMap(([version, files]) => {
    const about = `.changes/${version}/release.json`;
    // Not there before: this is the change that brings the folder of the release.
    if (!succeeds(root, ['cat-file', '-e', `${base}:${about}`]) || !isOut(root, version)) return [];
    const revision = (text) => JSON.parse(text).revision ?? 1;
    const raised =
      existsSync(join(root, about)) &&
      revision(readFileSync(join(root, about), 'utf8')) >
        revision(git(root, ['show', `${base}:${about}`]));
    return files.flatMap(({ name, status }) => {
      const file = `.changes/${version}/${name}`;
      if (status === 'A')
        return [
          `${file}: ${version} is out, so this would be told to nobody: git mv ${file} .changes/next/${name}`,
        ];
      return raised
        ? []
        : [
            `${file}: ${version} is out. Something new goes into .changes/next/ under a name of its own. To correct what was told, raise "revision" in ${about}.`,
          ];
    });
  });
}

/** Everything that is wrong with the change files, one line each. */
function problemsOf(root) {
  const { releases, problems } = load(join(root, '.changes'));
  const waiting = releases.find(({ version }) => version === 'next')?.changes ?? [];
  return {
    releases,
    problems: [
      ...problems.map(({ where, text }) => `${where.replace(`${root}/`, '')}: ${text}`),
      ...waiting.flatMap((change) =>
        notOut(root, releases, change).map((text) => `.changes/next/${change.id}.md: ${text}`),
      ),
    ],
  };
}

/** What was wrong in `base` already: two pull requests that are right alone can break main together, and the next one is not to blame. */
function problemsBefore(root, base) {
  const copy = mkdtempSync(join(tmpdir(), 'changes-'));
  try {
    for (const path of list(
      git(root, ['ls-tree', '-r', '-z', '--name-only', base, '--', '.changes']),
    )) {
      mkdirSync(dirname(join(copy, path)), { recursive: true });
      writeFileSync(join(copy, path), git(root, ['show', `${base}:${path}`]));
    }
    return new Set(problemsOf(copy).problems);
  } catch {
    return new Set();
  } finally {
    rmSync(copy, { recursive: true, force: true });
  }
}

async function check(root, { base }, env) {
  const { releases, problems } = problemsOf(root);
  const before = problems.length > 0 && base !== undefined ? problemsBefore(root, base) : new Set();
  const own = problems.filter((problem) => !before.has(problem));
  for (const problem of own) console.error(plain(problem));
  if (own.length > 0) return 1;
  for (const problem of problems)
    console.log(
      `::warning title=Change files::Not from this change, but it stops the next release. ${plain(problem)}`,
    );
  const count = releases.reduce((sum, { changes }) => sum + changes.length, 0);
  console.log(`changes: ok (${count} in ${releases.length} releases)`);
  const pull = await pullRequest(env);
  if (base === undefined) return 0;
  const late = intoReleased(root, base);
  for (const problem of late) console.error(problem);
  if (late.length > 0) return 1;
  if (pull === undefined) return 0;
  const touched = (...filter) =>
    list(git(root, ['diff', '--name-only', '--no-renames', ...filter, '-z', base, 'HEAD']));
  const paths = touched();
  const known = context(root, paths);
  const verdict = answer({
    title: pull.title,
    body: pull.body ?? '',
    added: changeNames(touched('--diff-filter=AM')),
    removed: changeNames(touched('--diff-filter=D')),
    known: known.waiting.map(({ id }) => id),
    paths,
  });
  if (verdict.ok) {
    console.log(`changes: this pull request ${plain(verdict.said)}`);
    return 0;
  }
  console.log(
    `This pull request does not say what people notice. ${plain(verdict.said)}\n${ways(known)}`,
  );
  // A warning for now. It becomes an error when the owner says so: return 1 here.
  console.log(
    '::warning title=Release notes::This pull request does not say what people notice: a change file, or a "Change:" line in the description. The log of this step has the three ways.',
  );
  return 0;
}

function size(root, { base }) {
  if (base === undefined) throw new Error('size needs --base <ref>');
  const allowed = JSON.parse(readFileSync(join(root, '.changes/large-files.json'), 'utf8'));
  const { files, gone } = changedFiles(root, base);
  const problems = judge(files, allowed, gone);
  for (const problem of problems) console.error(plain(problem));
  if (problems.length === 0) {
    console.log(`size: ok (${files.length} files)`);
    return 0;
  }
  console.error(
    'This check is newer than some open pull requests: the files may have been fine when they were added. If one has to stay, add it to .changes/large-files.json with the reason, and a reviewer decides.',
  );
  return 1;
}

/** The notes go where the release workflow reads them. A release from before the change files has notes that a person wrote: those are not written over. */
function writeNotes(root, version) {
  const release = releaseOf(join(root, '.changes'), version);
  if (release === undefined || version === 'next')
    throw new Error(`There is no .changes/${version}.`);
  if (release.handwritten) throw new Error(`The notes of ${version} were written by hand.`);
  const file = `.github/release-notes/v${version}.md`;
  mkdirSync(join(root, '.github/release-notes'), { recursive: true });
  writeFileSync(join(root, file), notes(root, version));
  console.log(`Wrote ${file}.`);
  const left = version.includes('-') ? [] : unfinished(release);
  if (left.length === 0) return 0;
  console.log(
    `Left to do, then \`${CLI} notes ${version}\`:\n${left.map((item) => `  - ${item}`).join('\n')}`,
  );
  return 1;
}

// A change of these kinds in a patch is worth a second look.
const ADDS = ['new', 'removed', 'deprecated', 'changed'];

function prepareRelease(root, version) {
  const dir = join(root, '.changes');
  if (/^\d.*-/.test(version)) {
    console.log(`${version} is a pre-release: it tells what waits, and all of it waits on.`);
    return writeNotes(root, version);
  }
  const run = (args) => git(root, args);
  if (run(['rev-parse', '--is-shallow-repository']).trim() === 'true')
    throw new Error('This clone has only a part of the history: git fetch --unshallow --tags');
  const previous = before(dir, version);
  const tags = run(['tag', '--list', 'v*'])
    .split('\n')
    .map((tag) => tag.slice(1))
    .filter((tag) => VERSION.test(tag) && !tag.includes('-'));
  if (tags.includes(version)) throw new Error(`${version} is out already.`);
  const unsettled = tags
    .filter(
      (tag) => previous && compareVersions(tag, previous) > 0 && compareVersions(tag, version) < 0,
    )
    .sort(compareVersions);
  if (unsettled.length > 0)
    throw new Error(
      `${unsettled.join(' and ')} came out and ${unsettled.length === 1 ? 'is' : 'are'} not here, so ${version} would tell it again:\n${unsettled.map((tag) => `  ${CLI} settle ${tag} --from v${tag}`).join('\n')}`,
    );
  const late =
    previous === undefined || !tags.includes(previous) ? [] : intoReleased(root, `v${previous}`);
  if (late.length > 0) throw new Error(late.join('\n'));
  const now = new Date();
  const two = (number) => String(number).padStart(2, '0');
  const changes = prepare(dir, version, {
    // The day of the person who makes the release.
    date: `${now.getFullYear()}-${two(now.getMonth() + 1)}-${two(now.getDate())}`,
    upkeep: previous === undefined ? undefined : maintenance(run, `v${previous}`),
  });
  console.log(`Prepared ${version}: ${changes.length} changes since ${previous}.`);
  const adds = changes.filter(({ kind }) => ADDS.includes(kind)).map(({ id }) => id);
  if (!version.endsWith('.0') && adds.length > 0)
    console.log(
      `A patch that does more than repair: ${adds.join(', ')}. If these can wait, make the patch on the branch of its minor release.`,
    );
  return writeNotes(root, version);
}

function readyRelease(root, version) {
  if (releaseOf(join(root, '.changes'), version) === undefined) {
    console.log(
      `::warning title=Release notes::There is no .changes/${version}. Omniview tells nobody what this release brings.`,
    );
    return 0;
  }
  const left = ready(root, version);
  for (const item of left) console.error(item);
  if (left.length === 0) console.log(`${version} is ready.`);
  return left.length === 0 ? 0 : 1;
}

export async function main(argv, { root = ROOT, env = process.env } = {}) {
  const [command, ...rest] = argv;
  const fields = {};
  const names = [];
  for (let i = 0; i < rest.length; i += 1) {
    const flag = /^--([a-z]+)(?:=(.*))?$/s.exec(rest[i]);
    if (!flag) names.push(rest[i]);
    else if (Object.hasOwn(fields, flag[1])) {
      console.error(`--${flag[1]} is there twice. A list is written as a,b.`);
      return 1;
    } else if (flag[2] !== undefined) fields[flag[1]] = flag[2];
    else fields[flag[1]] = rest[(i += 1)] ?? '';
  }
  const usage = `usage: ${CLI} add | check [--base <ref>] | size --base <ref> | prepare <version> | notes <version> | ready <version> | settle <version> --from <ref>`;
  if (command !== 'add' && 'help' in fields) {
    console.log(usage);
    return 0;
  }
  const at = fields.root ? resolve(fields.root) : root;
  delete fields.root;
  try {
    if (command === 'add') {
      if (names.length === 0 || 'help' in fields) {
        console.log(`${CLI} add <name> --body '<text>', or --body - to read it\n  ${fieldHelp()}`);
        return names.length === 0 && !('help' in fields) ? 1 : 0;
      }
      if (names.length > 1)
        throw new Error(
          `Not written: "${names[1]}" belongs to no field. Put the words of a field in quotes: --title '<words>'.`,
        );
      if (fields.body === '-') fields.body = readFileSync(0, 'utf8');
      console.log(add(at, names[0], fields));
      return 0;
    }
    if (command === 'check') return await check(at, fields, env);
    if (command === 'size') return size(at, fields);
    if (command === 'prepare') return prepareRelease(at, names[0] ?? '');
    if (command === 'notes') return writeNotes(at, names[0]);
    if (command === 'settle') {
      const { told, kept } = settle(join(at, '.changes'), names[0], fields.from, (args) =>
        git(at, args),
      );
      console.log(`${names[0]} is here. No longer waiting: ${told.join(', ') || 'nothing'}.`);
      if (kept.length > 0)
        console.log(
          `Still waiting, because a newer release here has not told it: ${kept.join(', ')}.`,
        );
      return 0;
    }
    if (command === 'ready') return readyRelease(at, names[0] ?? '');
    if (command !== 'help' && command !== '--help') throw new Error(usage);
    console.log(usage);
    return 0;
  } catch (error) {
    console.error(error.message);
    return 1;
  }
}

if (
  process.argv[1] !== undefined &&
  import.meta.url === pathToFileURL(realpathSync(process.argv[1])).href
)
  process.exitCode = await main(process.argv.slice(2));
