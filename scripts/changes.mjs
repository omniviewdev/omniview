#!/usr/bin/env node
// What people are told about a change, and what may enter the repository. The rules are in scripts/changes/.
//
//   node scripts/changes.mjs add <name> --kind <kind> --area <area> --title "..." --body "..." [--<field> "..."]...
//   node scripts/changes.mjs check [--base <ref>]     the change files, and with --base whether this change says what people notice
//   node scripts/changes.mjs size --base <ref>        the files a change adds
//
// Repo guard runs `check` and `size` with nothing installed but Node and Git.
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

import { answer, fieldHelp, isQuietPath, lint, load, parse, readAreas } from './changes/notes.mjs';
import { changedFiles, judge } from './changes/size.mjs';

const ROOT = resolve(fileURLToPath(new URL('..', import.meta.url)));
const CLI = 'node scripts/changes.mjs';

export function git(root, args) {
  const result = spawnSync('git', ['-C', root, ...args], { encoding: 'utf8', maxBuffer: 1 << 28 });
  if (result.status !== 0) throw new Error(`git ${args.join(' ')}: ${result.stderr.trim()}`);
  return result.stdout;
}
const list = (output) => output.split('\0').filter(Boolean);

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
    `     ${CLI} add <name> --kind <new|improved|changed|fixed|removed|security> --area ${area} --title "<what it is, in the app's own words>" --body "<what is different for the person who uses it>"`,
    `     A fault that a release had: --kind fixed --since ${version}. Somebody has to act: --breaking true --action "<what to do>". Gone: --kind removed --instead "<alternative, or None>".`,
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
    .sort((a, b) => a.localeCompare(b, 'en', { numeric: true }))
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

function add(root, name, fields) {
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
  const all = [...problems, ...lint(entry, readAreas(dir))];
  if (all.length > 0)
    throw new Error(`Not written:\n${all.map((problem) => `  - ${problem}`).join('\n')}`);
  mkdirSync(join(dir, 'next'), { recursive: true });
  writeFileSync(file, text);
  return `Wrote .changes/next/${name}.md. Commit it with the change.`;
}

async function check(root, { base }, env) {
  const { releases, problems } = load(join(root, '.changes'));
  for (const { where, text } of problems)
    console.error(`${where.replace(`${root}/`, '')}: ${text}`);
  if (problems.length > 0) return 1;
  const count = releases.reduce((sum, { changes }) => sum + changes.length, 0);
  console.log(`changes: ok (${count} in ${releases.length} releases)`);
  const pull = await pullRequest(env);
  if (base === undefined || pull === undefined) return 0;
  const paths = list(git(root, ['diff', '--name-only', '-z', base, 'HEAD']));
  const known = context(root, paths);
  const verdict = answer({
    title: pull.title,
    body: pull.body ?? '',
    added: changeNames(
      list(git(root, ['diff', '--name-only', '--diff-filter=AM', '-z', base, 'HEAD'])),
    ),
    known: known.waiting.map(({ id }) => id),
    paths,
  });
  if (verdict.ok) {
    console.log(`changes: this pull request ${verdict.said}`);
    return 0;
  }
  console.log(`This pull request does not say what people notice. ${verdict.said}\n${ways(known)}`);
  // A warning for now. It becomes an error when the owner says so: return 1 here.
  console.log(
    '::warning title=Release notes::This pull request does not say what people notice: a change file, or a "Change:" line in the description. The log of this step has the three ways.',
  );
  return 0;
}

function size(root, { base }) {
  if (base === undefined) throw new Error('size needs --base <ref>');
  const allowed = JSON.parse(readFileSync(join(root, '.changes/large-files.json'), 'utf8'));
  const files = changedFiles(root, base);
  const problems = judge(files, allowed);
  for (const problem of problems) console.error(problem);
  if (problems.length === 0) {
    console.log(`size: ok (${files.length} files)`);
    return 0;
  }
  console.error(
    'This check is newer than some open pull requests: the files may have been fine when they were added. If one has to stay, add it to .changes/large-files.json with the reason, and a reviewer decides.',
  );
  return 1;
}

export async function main(argv, { root = ROOT, env = process.env } = {}) {
  const [command, ...rest] = argv;
  const fields = {};
  const names = [];
  for (let i = 0; i < rest.length; i += 1) {
    const flag = /^--([a-z]+)(?:=(.*))?$/s.exec(rest[i]);
    if (!flag) names.push(rest[i]);
    else if (flag[2] !== undefined) fields[flag[1]] = flag[2];
    else fields[flag[1]] = rest[(i += 1)] ?? '';
  }
  const at = fields.root ? resolve(fields.root) : root;
  delete fields.root;
  try {
    if (command === 'add') {
      if (names.length === 0 || 'help' in fields) {
        console.log(`${CLI} add <name> --body "<text>"\n  ${fieldHelp()}`);
        return names.length === 0 && !('help' in fields) ? 1 : 0;
      }
      console.log(add(at, names[0], fields));
      return 0;
    }
    if (command === 'check') return await check(at, fields, env);
    if (command === 'size') return size(at, fields);
    throw new Error(
      `usage: ${CLI} add <name> --kind ... | check [--base <ref>] | size --base <ref>`,
    );
  } catch (error) {
    console.error(error.message);
    return 1;
  }
}

if (process.argv[1] !== undefined && import.meta.url === pathToFileURL(process.argv[1]).href)
  process.exitCode = await main(process.argv.slice(2));
