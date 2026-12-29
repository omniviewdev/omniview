#!/usr/bin/env node
// What people are told about a change, and what may enter the repository. A plugin runs it from its node_modules.
//
//   node scripts/changes.mjs add <name> --kind <kind> --area <area> --title '...' --body '...' [--<field> '...']...
//   node scripts/changes.mjs check [--base <ref>]     the change files, and with --base whether this change says what people notice
//   node scripts/changes.mjs size --base <ref>        the files a change adds
//   node scripts/changes.mjs prepare <version>        makes the folder of a release from what waits, and its notes
//   node scripts/changes.mjs notes <version>          writes the notes again, after an edit
//   node scripts/changes.mjs ready <version>          whether its tag can go out
//   node scripts/changes.mjs settle <version> [--from <ref>]   brings the folder of a release back to main, from its tag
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
import { dirname, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

import { published, tooMuch } from './document.mjs';
import {
  answer,
  compareVersions,
  fieldHelp,
  isQuietPath,
  lint,
  load,
  parse,
  readAreas,
  readPages,
  VERSION,
} from './notes.mjs';
import {
  before,
  maintenance,
  notes,
  prepare,
  ready,
  releaseOf,
  revisionOf,
  settle,
  unfinished,
} from './release.mjs';
import { notesFile, picturesFolder, PLUGIN, readProfile } from './profile.mjs';
import { changedFiles, judge } from './size.mjs';

/** How these commands are run in the repository that they work on, for what they tell somebody to run. */
let CLI = 'node scripts/changes.mjs';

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
        if (path.startsWith(prefix) && prefix.length > (best?.length ?? -1))
          best = { id, length: prefix.length };
    if (best) count.set(best.id, (count.get(best.id) ?? 0) + 1);
  }
  return [...count].sort((a, b) => b[1] - a[1]).map(([id]) => id);
}

/** The three answers, ready to run. */
export function ways({ areas, waiting, likely, version, name = 'Omniview' }) {
  const isHost = name === 'Omniview';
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
    `3. Nobody who uses ${name} ${isHost ? 'or writes a plugin ' : ''}notices. A line in the description:  Change: none, <why>`,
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
    name: readProfile(join(root, '.changes')).name,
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
    ...(entry ? lint(entry, readAreas(dir), readPages(dir)) : []),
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
const hasTag = (root, version) =>
  succeeds(root, ['rev-parse', '--verify', '--quiet', `refs/tags/v${version}`]);
const isOut = (root, version) =>
  hasTag(root, version) ||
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
      ...problems.map(
        ({ where, text }) => `${relative(root, where).split(sep).join('/')}: ${text}`,
      ),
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
  const file = join(root, '.changes/large-files.json');
  const allowed = existsSync(file) ? JSON.parse(readFileSync(file, 'utf8')) : {};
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
  const file = notesFile(readProfile(join(root, '.changes')), version);
  mkdirSync(dirname(join(root, file)), { recursive: true });
  writeFileSync(join(root, file), notes(root, version));
  console.log(`Wrote ${file}.`);
  const left = version.includes('-')
    ? []
    : unfinished(release, readProfile(join(root, '.changes')));
  if (left.length === 0) return 0;
  console.log(
    `Left to do, then \`${CLI} notes ${version}\`:\n${left.map((item) => `  - ${item}`).join('\n')}`,
  );
  return 1;
}

// A change of these kinds in a patch is worth a second look.
const ADDS = ['new', 'removed', 'deprecated', 'changed'];

/** The folder that this package is installed in, by how it is run: a plugin's interface. */
const uiOf = ({ command }) => /^node '?([^']*?)node_modules\//.exec(command)?.[1];

/** The releases that are out at `origin`, or none where it cannot be asked. */
function elsewhere(root) {
  const asked = spawnSync('git', ['-C', root, 'ls-remote', '--tags', '--refs', 'origin', 'v*'], {
    encoding: 'utf8',
    timeout: 10_000,
  });
  return [...(asked.stdout ?? '').matchAll(/refs\/tags\/v(\S+)$/gm)]
    .map(([, version]) => version)
    .filter((version) => VERSION.test(version) && !version.includes('-'));
}

/** Whether notes are from here, of a run that somebody took back, and not a person's own. */
const isWritten = (text, previous, version) =>
  previous === undefined
    ? /^(?:## |> \*\*This release has breaking)/.test(text)
    : text.includes(`/compare/v${previous}...v${version})`);

function prepareRelease(root, version) {
  const dir = join(root, '.changes');
  const run = (args) => git(root, args);
  if (!VERSION.test(version)) throw new Error('Name the version, such as 0.38.0.');
  if (run(['rev-parse', '--is-shallow-repository']).trim() === 'true')
    throw new Error('This clone has only a part of the history: git fetch --unshallow --tags');
  const previous = before(dir, version);
  const all = run(['tag', '--list', 'v*'])
    .split('\n')
    .map((tag) => tag.slice(1))
    .filter((tag) => VERSION.test(tag));
  if (all.includes(version)) throw new Error(`${version} is out already.`);
  const missing = elsewhere(root).filter((tag) => !all.includes(tag));
  if (missing.length > 0)
    throw new Error(`This clone does not have the tag v${missing[0]}: git fetch origin --tags`);
  const newer = load(dir).releases.filter(
    (one) =>
      one.version !== 'next' &&
      compareVersions(one.version, version) > 0 &&
      // A candidate can still come out once its release is prepared.
      !(one.version === version.split('-')[0] && !all.includes(one.version)),
  );
  if (newer.length > 0)
    throw new Error(
      `${newer[0].version} is here, so what waits here came after it: prepare ${version} on the branch of ${version.split('.').slice(0, 2).join('.')}.`,
    );
  const tags = all.filter((tag) => !tag.includes('-'));
  const here = load(dir)
    .releases.map((release) => release.version)
    .filter((one) => VERSION.test(one))
    .sort(compareVersions);
  const older = tags.filter((tag) => compareVersions(tag, version) < 0).sort(compareVersions);
  if (previous === undefined && older.length > 0)
    throw new Error(
      `${older.at(-1)} is out and not here, so nobody can say what came after it. Its notes were written by hand: write .changes/${older.at(-1)}/release.json with {"handwritten": true}, commit it, and run this again.`,
    );
  const missed = tags
    .filter(
      (tag) =>
        previous &&
        compareVersions(tag, previous) > 0 &&
        compareVersions(tag, version) < 0 &&
        // The release that is being prepared can be made from an older one, and this one came out meanwhile.
        !here.includes(tag),
    )
    .sort(compareVersions);
  const hasFiles = (tag) => succeeds(root, ['cat-file', '-e', `v${tag}:.changes/${tag}`]);
  const unsettled = missed.filter((tag) => hasFiles(tag));
  const untold = missed.filter((tag) => !hasFiles(tag));
  if (unsettled.length > 0)
    throw new Error(
      `${unsettled.join(' and ')} came out and ${unsettled.length === 1 ? 'is' : 'are'} not here, so ${version} would tell it again:\n${unsettled.map((tag) => `  ${CLI} settle ${tag} --from v${tag}`).join('\n')}`,
    );
  for (const tag of untold) {
    const base = [...here, ...untold]
      .filter((one) => compareVersions(one, tag) < 0)
      .sort(compareVersions)
      .at(-1);
    console.log(
      `${tag} came out without change files, so ${version} tells again what it told. To prevent that, take this back, put what it told into .changes/${tag}/ and out of .changes/next/, and write .changes/${tag}/release.json: {"date": "<day>", "base": "${base}", "handwritten": true, "headline": "<...>", "summary": "<...>"}`,
    );
  }
  const behind =
    previous === undefined || !tags.includes(previous) ? [] : missingFrom(root, `v${previous}`);
  if (behind.length > 0)
    throw new Error(
      `v${previous} has what is not here, so ${version} could tell it again:\n${behind.map(({ version: one, ref }) => `  ${CLI} settle ${one} --from ${ref}`).join('\n')}`,
    );
  if (
    previous !== undefined &&
    !succeeds(root, ['rev-parse', '--verify', '--quiet', `v${previous}^{commit}`])
  )
    throw new Error(
      `${previous} has no tag here, so nobody can say what came after it: git fetch origin --tags. If it is not out yet, ${version} comes after it.`,
    );
  const late =
    previous === undefined || !tags.includes(previous) ? [] : intoReleased(root, `v${previous}`);
  if (late.length > 0)
    throw new Error(
      `${late.join('\n')}\nIf ${previous} was brought here before it came out, take what came out: ${CLI} settle ${previous}`,
    );
  const file = notesFile(readProfile(dir), version);
  if (
    !existsSync(join(dir, version)) &&
    run(['status', '--porcelain', '--untracked-files=all', '--', file]) !== '' &&
    existsSync(join(root, file)) &&
    !isWritten(readFileSync(join(root, file), 'utf8'), previous, version)
  )
    throw new Error(
      `${file} is not committed, and this writes the notes over it. Take what it says into the change files, or commit it first.`,
    );
  if (version.includes('-')) {
    console.log(`${version} is a pre-release: it tells what waits, and all of it waits on.`);
    return writeNotes(root, version);
  }
  const now = new Date();
  const two = (number) => String(number).padStart(2, '0');
  const isAgain = existsSync(join(dir, version));
  const changes = prepare(dir, version, {
    // The day of the person who makes the release.
    date: `${now.getFullYear()}-${two(now.getMonth() + 1)}-${two(now.getDate())}`,
    upkeep:
      previous === undefined ? undefined : maintenance(run, `v${previous}`, uiOf(readProfile(dir))),
  });
  console.log(
    isAgain
      ? `Added to ${version}: ${changes.map(({ id }) => id).join(', ')}.`
      : `Prepared ${version}: ${changes.length} changes${previous === undefined ? ', the first release' : ` since ${previous}`}.`,
  );
  const adds = changes.filter(({ kind }) => ADDS.includes(kind)).map(({ id }) => id);
  const breaks = changes.filter(({ breaking }) => breaking).map(({ id }) => id);
  if (!version.endsWith('.0') && breaks.length > 0)
    console.log(
      `A patch that breaks something: ${breaks.join(', ')}. Whoever updates a plugin does not expect that from a patch. If they can wait, make the patch on the branch of its minor release.`,
    );
  if (!version.endsWith('.0') && adds.length > 0)
    console.log(
      `A patch that does more than repair: ${adds.join(', ')}. If these can wait, make the patch on the branch of its minor release.`,
    );
  if (releaseOf(dir, version).handwritten) {
    console.log(
      `The notes of ${version} are written by hand: write what was added into ${notesFile(readProfile(dir), version)} too.`,
    );
    return 0;
  }
  return writeNotes(root, version);
}

/** The folders of releases that `ref` has and this tree has not, or has as they were before a correction. */
function missingFrom(root, ref) {
  const abouts = list(
    git(root, ['ls-tree', '-r', '-z', '--name-only', ref, '--', '.changes']),
  ).flatMap((path) => /^\.changes\/(\d[^/]*)\/release\.json$/.exec(path)?.[1] ?? []);
  return abouts.flatMap((version) => {
    const about = `.changes/${version}/release.json`;
    if (!existsSync(join(root, about)))
      return [{ version, ref: hasTag(root, version) ? `v${version}` : ref }];
    const here = revisionOf(readFileSync(join(root, about), 'utf8'));
    return revisionOf(git(root, ['show', `${ref}:${about}`])) > here ? [{ version, ref }] : [];
  });
}

function settleRelease(root, version, from) {
  if (!VERSION.test(version) || version.includes('-'))
    throw new Error('Name the release, such as 0.38.0.');
  const tag = `v${version}`;
  const isTagged = hasTag(root, version);
  if (!isTagged && elsewhere(root).includes(version))
    throw new Error(`This clone does not have the tag ${tag}: git fetch origin --tags`);
  if (from === undefined && !isTagged)
    throw new Error(
      `${version} has no tag yet. To bring it back before it is out, name where it is: --from origin/release/${version.split('.').slice(0, 2).join('.')}`,
    );
  const ref = from ?? tag;
  if (!succeeds(root, ['rev-parse', '--verify', '--quiet', `${ref}^{commit}`]))
    throw new Error(
      `${ref} is not here. ${isTagged ? `The release is: ${CLI} settle ${version}` : 'git fetch origin'}`,
    );
  // What came out is in the tag. A branch can be older here, or newer.
  const about = `.changes/${version}/release.json`;
  const read = (at) =>
    succeeds(root, ['cat-file', '-e', `${at}:${about}`])
      ? git(root, ['show', `${at}:${about}`])
      : undefined;
  if (
    isTagged &&
    !succeeds(root, ['diff', '--quiet', tag, ref, '--', `.changes/${version}`]) &&
    revisionOf(read(ref)) <= revisionOf(read(tag))
  )
    throw new Error(
      `${ref} does not have ${version} as it came out. The tag does: ${CLI} settle ${version}`,
    );
  const { told, kept, left, replaced } = settle(join(root, '.changes'), version, ref, (args) =>
    git(root, args),
  );
  console.log(`${version} is here. No longer waiting: ${told.join(', ') || 'nothing'}.`);
  if (replaced.length > 0)
    console.log(`Now as ${ref} has them, and no longer as they were here: ${replaced.join(', ')}.`);
  if (left.length > 0)
    console.log(`Waiting again, because ${ref} does not tell them: ${left.join(', ')}.`);
  if (kept.length > 0)
    console.log(`Still waiting, because a newer release here has not told it: ${kept.join(', ')}.`);
  const more = missingFrom(root, ref);
  if (more.length > 0)
    console.log(
      `${ref} also has:\n${more.map((one) => `  ${CLI} settle ${one.version} --from ${one.ref}`).join('\n')}`,
    );
  return 0;
}

/** Omniview says nothing of itself. */
const isPlugin = (dir) => existsSync(join(dir, 'config.json'));

function readyRelease(root, version) {
  const dir = join(root, '.changes');
  const profile = readProfile(dir);
  if (!VERSION.test(version)) throw new Error('Name the version, such as 0.38.0.');
  // The tag holds what is committed, and this reads what is on the disk.
  const open = list(
    git(root, [
      'status',
      '--porcelain',
      '--no-renames',
      '--untracked-files=all',
      '-z',
      '--',
      '.changes',
      dirname(notesFile(profile, version)),
      dirname(picturesFolder(profile, version)),
    ]),
  ).map((line) => line.slice(3));
  if (open.length > 0) {
    console.error(
      `Not committed, so the tag would not have it:\n${open.map((path) => `  ${path}`).join('\n')}`,
    );
    return 1;
  }
  if (releaseOf(dir, version) === undefined) {
    const waiting = load(dir).releases.find((one) => one.version === 'next')?.changes ?? [];
    if (waiting.length > 0) {
      console.error(
        `There is no .changes/${version}, and ${waiting.length} changes wait: ${CLI} prepare ${version}`,
      );
      return 1;
    }
    // The marketplace takes no version without notes, and Omniview's own releases have a way of their own.
    if (isPlugin(dir)) {
      console.error(`There is no .changes/${version}: ${CLI} prepare ${version}`);
      return 1;
    }
    console.log(
      `::warning title=Release notes::There is no .changes/${version}. ${profile.name} tells nobody what this release brings.`,
    );
    return 0;
  }
  const left = [
    ...ready(root, version),
    ...(isPlugin(dir) ? tooMuch(releaseOf(dir, version)) : []),
  ];
  for (const item of left) console.error(item);
  if (left.length === 0) console.log(`${version} is ready.`);
  return left.length === 0 ? 0 : 1;
}

// What each command takes besides names. `add` takes the fields of a change file, which are checked with it.
const FLAGS = {
  check: ['base'],
  size: ['base'],
  prepare: [],
  notes: [],
  ready: [],
  document: [],
  settle: ['from'],
};

/** One release as data, for whoever publishes it: the marketplace takes a plugin's with the version. Nothing where a person wrote its notes: then they are all there is. */
function printDocument(root, version) {
  const document = releaseOf(join(root, '.changes'), version);
  if (document === undefined || version === 'next')
    throw new Error(
      `.changes/${version || '<version>'} is not there: name a release that is prepared.`,
    );
  if (document.handwritten) {
    console.error(`The notes of ${version} were written by hand, so there is no data to publish.`);
    return 0;
  }
  const most = tooMuch(document);
  if (most.length > 0) throw new Error(most.join('\n'));
  console.log(published(document));
  return 0;
}

const OWN = 'node_modules/@omniviewdev/vite-plugin/changes/cli.mjs';
const asCommand = (path) =>
  `node ${/^[\w./@-]+$/.test(path) ? path : `'${path.replaceAll("'", "'\\''")}'`}`;

/** How this was run, seen from `root`, if that is how a plugin has it. By the name it was run by: a package manager keeps the file itself elsewhere. */
function asRun(root) {
  const path = relative(root, resolve(process.argv[1] ?? ''))
    .split(sep)
    .join('/');
  return path === OWN || path.endsWith(`/${OWN}`) ? asCommand(path) : undefined;
}

/** Where this package is installed in the repository, for people and pipelines to run it by. */
function commandIn(root) {
  const run = asRun(root);
  if (run !== undefined && !run.includes('../')) return run;
  const found = list(git(root, ['ls-files', '-z', '--', 'package.json', '*/package.json']))
    .map((file) => file.replace(/package\.json$/, OWN))
    .find((file) => existsSync(join(root, file)));
  return found === undefined ? PLUGIN.command : asCommand(found);
}

/** The first files of a repository that has no .changes yet. */
function init(root) {
  const dir = join(root, '.changes');
  if (existsSync(dir)) throw new Error('.changes is here already.');
  const { stdout } = spawnSync('git', ['-C', root, 'remote', 'get-url', 'origin'], {
    encoding: 'utf8',
  });
  const at = /github\.com[/:]([\w-]+\/[\w.-]+?)(?:\.git)?\/?$/.exec(stdout.trim())?.[1];
  const out = git(root, ['tag', '--list', 'v*'])
    .split('\n')
    .map((tag) => tag.slice(1))
    .filter((tag) => VERSION.test(tag) && !tag.includes('-'))
    .sort(compareVersions)
    .at(-1);
  CLI = commandIn(root);
  const write = (name, value) => {
    mkdirSync(dirname(join(dir, name)), { recursive: true });
    writeFileSync(join(dir, name), value);
  };
  const json = (value) => `${JSON.stringify(value, null, 2)}\n`;
  write(
    'config.json',
    json({
      name: '',
      repository: `https://github.com/${at ?? '<owner>/<repository>'}`,
      ...PLUGIN,
      command: CLI,
    }),
  );
  write('areas.json', json({ general: { label: 'General', icon: 'puzzle', paths: [''] } }));
  write('next/.gitkeep', '');
  // What came out before is told where it was: the next release begins after it.
  if (out !== undefined) write(`${out}/release.json`, json({ handwritten: true }));
  console.log(
    [
      `Made .changes${out === undefined ? '' : `. The first release told from it comes after ${out}`}. Left to do:`,
      `  - .changes/config.json: write "name", what people call it${at === undefined ? ', and "repository"' : ''}.`,
      '  - .changes/areas.json: name the parts of it that people know, each with the paths it is made from.',
    ].join('\n'),
  );
  return 0;
}

/** The repository somebody stands in. */
function here() {
  const { stdout, stderr, status, error } = spawnSync('git', ['rev-parse', '--show-toplevel'], {
    encoding: 'utf8',
  });
  if (status !== 0) throw error ?? new Error(stderr.trim());
  const root = resolve(stdout.trim());
  // One repository, one plugin: the tags, and what came between them, are of all of it.
  for (let at = process.cwd(); at !== root && dirname(at) !== at; at = dirname(at))
    if (existsSync(join(at, '.changes')))
      throw new Error(
        `${relative(root, at).split(sep).join('/')}/.changes is not in the root of the repository, where a release is made: move it there.`,
      );
  return root;
}

export async function main(argv, { root, env = process.env } = {}) {
  const [command, ...rest] = argv;
  CLI = asRun(process.cwd()) ?? CLI;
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
  const usage = () =>
    `usage: ${CLI} init | add | check [--base <ref>] | size --base <ref> | prepare <version> | notes <version> | ready <version> | document <version> | settle <version> [--from <ref>]`;
  if (command !== 'add' && 'help' in fields) {
    console.log(usage());
    return 0;
  }
  let at;
  try {
    at = resolve(fields.root ?? root ?? here());
  } catch (error) {
    console.error(error.message);
    return 1;
  }
  delete fields.root;
  const unknown = Object.keys(fields).find((flag) => !(FLAGS[command] ?? [flag]).includes(flag));
  if (unknown !== undefined) {
    console.error(`${command} does not know --${unknown}. Nothing was done.`);
    return 1;
  }
  try {
    if (command === 'init') return init(at);
    const isThere = existsSync(join(at, '.changes'));
    if (!isThere && command !== 'size' && (command === 'add' || Object.hasOwn(FLAGS, command)))
      throw new Error(`There is no .changes here yet: ${commandIn(at)} init`);
    if (isThere) CLI = readProfile(join(at, '.changes')).command;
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
    if (command === 'settle') return settleRelease(at, names[0] ?? '', fields.from);
    if (command === 'document') return printDocument(at, names[0] ?? '');
    if (command === 'ready') return readyRelease(at, names[0] ?? '');
    if (command !== 'help' && command !== '--help') throw new Error(usage());
    console.log(usage());
    return 0;
  } catch (error) {
    console.error(error.message.replaceAll(`${at}/`, ''));
    return 1;
  }
}

if (
  process.argv[1] !== undefined &&
  import.meta.url === pathToFileURL(realpathSync(process.argv[1])).href
)
  process.exitCode = await main(process.argv.slice(2));
