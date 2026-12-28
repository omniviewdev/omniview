// The rules of a change file, with nothing of Git in them. No dependencies: Repo guard has only Node and Git.
//
// `.changes/next/<name>.md` holds one change that waits for a release, `.changes/<version>/` what a release told. A file is a front matter block and the text people read:
//
//   ---
//   kind: fixed
//   area: connections
//   title: Cancel stops a connection attempt
//   since: 0.37.0
//   ---
//   **Cancel** was ignored if you had tried to connect while Omniview was already connecting by itself.
//
// Every message says what to write instead: an agent repairs its own file from it, and no other text has to teach the format.
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const KINDS = ['new', 'improved', 'changed', 'fixed', 'removed', 'deprecated', 'security', 'known'];

// key: [type, allowed values]
const FIELDS = {
  kind: ['one', KINDS],
  area: ['text'],
  title: ['text'],
  // Who and where
  audience: ['one', ['user', 'plugin-author']],
  platforms: ['list', ['macos', 'windows', 'linux']],
  needs: ['list'],
  affects: ['list'],
  // What a person has to do
  breaking: ['bool'],
  action: ['text'],
  when: ['one', ['before', 'after']],
  instead: ['text'],
  severity: ['one', ['low', 'medium', 'high', 'critical']],
  // Where it is
  open: ['text'],
  keys: ['text'],
  settings: ['list'],
  // What it looks like: written when a release is prepared
  highlight: ['number'],
  media: ['media'],
  alt: ['text'],
  callouts: ['pins'],
  metric: ['text'],
  // How it relates to other changes
  since: ['text'],
  fixes: ['text'],
  replaces: ['text'],
  removes: ['text'],
};

const NAME = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
const VERSION = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/;
// The line names a picture by its bytes and never holds one: "time.webp 1500x941 78514 sha256:8b8d…"
const MEDIA = /^([\w-]+\.webp) (\d+)x(\d+) (\d+) sha256:([0-9a-f]{64})$/;
const COMMIT_SUBJECT = /^[a-z]+(?:\([^)]*\))?!?:\s/;
// A title is a heading: two lines in a list of highlights. The text has no length: it says what a person needs.
const TITLE = 60;

/** The fields a person writes, for the help of the command. */
export const fieldHelp = () =>
  Object.entries(FIELDS)
    .filter(([key]) => !['media', 'alt', 'callouts', 'highlight', 'metric'].includes(key))
    .map(([key, [type, allowed]]) => `--${key} ${allowed ? allowed.join('|') : type}`)
    .join('\n  ');

/** One file: `{ entry, problems }`. */
export function parse(text, name) {
  const problems = [];
  const match = /^---\n([\s\S]*?)\n---\n([\s\S]*)$/.exec(text.replace(/\r\n/g, '\n'));
  if (!match) return { problems: ['must start with a front matter block between two "---" lines'] };
  const entry = { id: name };
  for (const line of match[1].split('\n')) {
    if (line.trim() === '' || line.startsWith('#')) continue;
    const at = line.indexOf(':');
    const key = line.slice(0, at).trim();
    const raw = line
      .slice(at + 1)
      .trim()
      .replace(/^(["'])(.*)\1$/, '$2');
    if (at < 1 || !Object.hasOwn(FIELDS, key)) {
      problems.push(`unknown field "${key || line}". Known: ${Object.keys(FIELDS).join(', ')}`);
      continue;
    }
    const [type, allowed] = FIELDS[key];
    if (type === 'bool') {
      if (raw !== 'true' && raw !== 'false') problems.push(`${key} is true or false`);
      entry[key] = raw === 'true';
    } else if (type === 'number') {
      if (!/^[1-9]\d?$/.test(raw)) problems.push(`${key} is a whole number from 1`);
      entry[key] = Number(raw);
    } else if (type === 'list' || type === 'pins') {
      entry[key] = raw
        .replace(/^\[|\]$/g, '')
        .split(type === 'pins' ? '|' : ',')
        .map((value) => value.trim())
        .filter(Boolean);
    } else {
      entry[key] = raw;
      if (type === 'media' && !MEDIA.test(raw))
        problems.push(
          'media is written when a release is prepared: leave media, alt and highlight out',
        );
    }
    if (allowed)
      for (const value of [].concat(entry[key]))
        if (!allowed.includes(value))
          problems.push(`${key} "${value}" is not one of ${allowed.join(', ')}`);
  }
  entry.body = match[2].trim();
  return { entry, problems };
}

/** What is wrong with an entry, one line each. */
export function lint(entry, areas) {
  const out = [];
  const title = entry.title ?? '';
  const words = `${title}\n${entry.body}`;
  if (!NAME.test(entry.id))
    out.push('the file name is lowercase words with hyphens, such as topology-history.md');
  for (const key of ['kind', 'area', 'title']) if (!entry[key]) out.push(`${key} is missing`);
  if (areas && entry.area && !Object.hasOwn(areas, entry.area))
    out.push(
      `area "${entry.area}" is not in .changes/areas.json. Known: ${Object.keys(areas).join(', ')}`,
    );
  if (!entry.body && entry.kind !== 'removed')
    out.push('the text is missing: what changed, for the person who uses it');
  if (title.length > TITLE)
    out.push(`title is ${title.length} characters: name the feature in ${TITLE} at most`);
  if (title.endsWith('.')) out.push('title has no full stop');
  if (COMMIT_SUBJECT.test(title))
    out.push('title reads as a commit subject: name the feature as the app does');
  if (/#\d{2,}/.test(words))
    out.push('leave pull request numbers out: people who use Omniview do not know them');
  if (words.includes('\u2014')) out.push('no em dash');
  if (entry.breaking && !entry.action) out.push('breaking needs action: what the person has to do');
  if (entry.kind === 'removed' && !entry.instead)
    out.push('removed needs instead: the alternative, or "None"');
  if (entry.kind === 'fixed' && !entry.since && !entry.fixes)
    out.push(
      'fixed needs since: the first release that had the fault. If no release had it, it is no news: it belongs to the change that brought it',
    );
  if (MEDIA.test(entry.media) && !entry.alt) out.push('media needs alt: what the picture shows');
  if (entry.highlight && !entry.media && !entry.metric && !entry.keys)
    out.push('highlight is chosen when a release is prepared: leave it out');
  return out;
}

export const readAreas = (dir) => JSON.parse(readFileSync(join(dir, 'areas.json'), 'utf8'));

/** Every release under `dir`, and what is wrong: `{ areas, releases: [{ version, changes }], problems: [{ where, text }] }`. */
export function load(dir) {
  const areas = readAreas(dir);
  const releases = [];
  const problems = [];
  const named = new Map();
  const folders = readdirSync(dir, { withFileTypes: true }).filter((entry) => entry.isDirectory());
  for (const { name: version } of folders) {
    if (version !== 'next' && !VERSION.test(version)) {
      problems.push({
        where: join(dir, version),
        text: 'is no release: a folder is "next" or a version such as 0.37.0',
      });
      continue;
    }
    const changes = [];
    for (const file of readdirSync(join(dir, version)).sort()) {
      const where = join(dir, version, file);
      if (file === 'release.json') continue;
      if (!file.endsWith('.md')) {
        problems.push({
          where,
          text: 'does not belong here: a change is a .md file, and pictures stay outside this folder',
        });
        continue;
      }
      const name = file.slice(0, -3);
      const { entry, problems: bad } = parse(readFileSync(where, 'utf8'), name);
      const all = entry ? [...bad, ...lint(entry, areas)] : bad;
      if (named.has(name))
        all.push(`"${name}" is already the name of a change in ${named.get(name)}: take another`);
      named.set(name, version);
      problems.push(...all.map((text) => ({ where, text })));
      if (entry) changes.push(entry);
    }
    releases.push({ version, changes });
  }
  for (const { version, changes } of releases)
    for (const change of changes)
      for (const key of ['fixes', 'replaces', 'removes'])
        if (change[key] && !named.has(change[key]))
          problems.push({
            where: join(dir, version, `${change.id}.md`),
            text: `${key} names "${change[key]}", which is not a change here`,
          });
  if (!existsSync(join(dir, 'areas.json')))
    problems.push({ where: join(dir, 'areas.json'), text: 'is missing' });
  return { areas, releases, problems };
}

// --- does a change say what it is? -------------------------------------------------------------------------------------

// A type that says a person notices nothing. With `!` it does ask: somebody has to do something.
const QUIET_TYPE = /^(?:test|docs|build|ci|chore|refactor|style|revert)(?:\([^)]*\))?:/;
// Paths of the project itself: whatever changes there, nobody who uses Omniview or writes a plugin notices.
const QUIET_PATH = [
  /^(?:\.github|\.agents|\.claude|docs|scripts|bench|perf|fixtures|evidence|build\/ci)\//,
  /(?:^|\/)(?:testdata|probes|__tests__|fixtures?)\//,
  /(?:\.(?:test|spec|examples|bench)\.[cm]?[jt]sx?|_test\.go|\.md|\.examples\.module\.css)$/,
  /^(?:oxfmt\.|knip\.|\.oxlintrc|\.golangci|\.git|Taskfile|AGENTS|vitest\.)/,
];
export const isQuietTitle = (title) => QUIET_TYPE.test(title);
export const isQuietPath = (path) => QUIET_PATH.some((rule) => rule.test(path));

const LINE = /^Change:[ \t]*(.+)$/im;

/**
 * Whether a pull request says what people notice: `{ ok, said }`. `added` are the names of the change files it adds or edits, `known` those that wait, `paths` everything it touches.
 * Three answers are enough: a file; the name of a change that waits, for one more step of it; or "none" with a reason.
 */
export function answer({ title = '', body = '', added = [], known = [], paths = [] }) {
  if (added.length > 0) return { ok: true, said: `tells ${added.join(', ')}` };
  const line = LINE.exec(body.replace(/<!--[\s\S]*?-->/g, ''))?.[1].trim();
  if (line !== undefined) {
    const none = /^none\b[\s,.:;-]*(.*)$/i.exec(line);
    if (none)
      return none[1].length >= 4
        ? { ok: true, said: `tells nothing: ${none[1]}` }
        : { ok: false, said: 'Say why, such as "Change: none, no release had this fault".' };
    const names = line.split(/[\s,]+/).filter(Boolean);
    const unknown = names.filter((name) => !known.includes(name));
    return unknown.length === 0
      ? { ok: true, said: `is part of ${names.join(', ')}` }
      : {
          ok: false,
          said: `"${unknown[0]}" does not wait in .changes/next. Waiting: ${known.join(', ') || 'nothing'}`,
        };
  }
  if (isQuietTitle(title)) return { ok: true, said: 'tells nothing, by the type in its title' };
  if (paths.length > 0 && paths.every(isQuietPath))
    return { ok: true, said: 'tells nothing: only tests, documentation and tools change' };
  return { ok: false, said: '' };
}
