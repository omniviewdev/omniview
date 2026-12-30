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

import { readProfile } from './profile.mjs';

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

// Each names another change.
const LINKS = ['fixes', 'replaces', 'removes'];

// The second part names devices: Windows makes no file of that name.
const NAME = /^(?!(?:con|prn|aux|nul|com\d|lpt\d)$)[a-z0-9]+(?:-[a-z0-9]+)*$/;
export const VERSION = /^(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)(?:-[0-9A-Za-z.-]+)?$/;
// The line names a picture by its bytes and never holds one: "time.webp 1500x941 78514 sha256:8b8d…"
export const MEDIA = /^([\w-]+\.webp) (\d+)x(\d+) (\d+) sha256:([0-9a-f]{64})$/;
// The apps take none above 512 KB, and fetch each when it is first shown.
const PICTURE = 300 * 1024;
const COMMIT_SUBJECT = /^[a-z]+(?:\([^)]*\))?!?:\s/;
// A title is a heading: two lines in a list of highlights. The text has no length: it says what a person needs.
const TITLE = 60;

/** The fields a person writes, for the help of the command. */
export const fieldHelp = () =>
  Object.entries(FIELDS)
    .filter(([key]) => !['media', 'alt', 'callouts', 'highlight', 'metric'].includes(key))
    .map(([key, [type, allowed]]) => `--${key} ${allowed ? allowed.join('|') : type}`)
    .join('\n  ');

/** The value without the quotes around it. A title can begin and end with a word in quotes: those stay. */
function unquote(raw) {
  const [, mark, inner] = /^(["'])(.*)\1$/.exec(raw) ?? [];
  if (mark === undefined) return raw;
  const escaped = mark === '"' ? /\\"/g : /''/g;
  return inner.replace(escaped, '').includes(mark) ? raw : inner.replace(escaped, mark);
}

/** One file: `{ entry, problems }`. */
export function parse(text, name) {
  const problems = [];
  if (/^(?:<{7}|>{7}) /m.test(text))
    return { problems: ['has the marks of a merge conflict: resolve it'] };
  // Some editors on Windows begin a file with a mark that nobody sees.
  const match = /^---\n([\s\S]*?)\n---\n([\s\S]*)$/.exec(
    text.replace(/^\uFEFF/, '').replace(/\r\n/g, '\n'),
  );
  if (!match) return { problems: ['must start with a front matter block between two "---" lines'] };
  const entry = { id: name };
  for (const line of match[1].split('\n')) {
    if (line.trim() === '' || line.startsWith('#')) continue;
    const at = line.indexOf(':');
    const key = line.slice(0, at).trim();
    const raw = unquote(line.slice(at + 1).trim());
    if (at < 1 || !Object.hasOwn(FIELDS, key)) {
      problems.push(`unknown field "${key || line}". Known: ${Object.keys(FIELDS).join(', ')}`);
      continue;
    }
    if (Object.hasOwn(entry, key)) problems.push(`${key} is there twice`);
    if (/^(?:\[\s*\])?$/.test(raw) || (FIELDS[key][0] === 'list' && /^[[\],\s]*$/.test(raw))) {
      problems.push(`${key} is empty: write it, or leave the line out`);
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

// What the window and GitHub both draw in the same way: paragraphs, names in **bold**, and `code`.
const OTHER_MARKDOWN = [
  [/^\s*(?:[-*+]|\d+[.)])\s/m, 'a list'],
  [/^#{1,6}\s/m, 'a heading'],
  [/^\s*(?:```|~~~)/m, 'a code block'],
  [/^\s*[|>]/m, 'a table or a quote'],
  [/^(?: {4}|\t)\S/m, 'a line that is moved in, which is a code block'],
  [/^\s*(?:(?:[-_*]\s*){3,}|=+)$/m, 'a line of marks'],
  [/\]\(|\]\[|^\s*\[[^\]\n]+\]:|\bhttps?:\/\//im, 'a link or a picture'],
];
// The same, looked for outside of `code`.
const OTHER_MARKS = [
  [/(?:^|[^*\w])\*[^*\s](?:[^*\n]*[^*\s])?\*(?![*\w])/, 'words in *one star*'],
  [/(?:^|[^\w])_[^_\s](?:[^_\n]*[^_\s])?_(?!\w)|__/, 'words in _underscores_'],
  [/~~|(?:^|[^\w~])~[^~\s](?:[^~\n]*[^~\s])?~(?![\w~])/, 'struck words'],
  [/\bwww\.\w|[\w.+-]+@[\w-]+\.\w/i, 'an address, which GitHub makes a link'],
  [/\\[!-/:-@[-`{-~]/, 'a \\, which GitHub takes away'],
  [/&(?:#x?[\da-f]+|[a-z]\w+);/i, 'an HTML entity'],
];
function prose(name, text) {
  const words = text.replace(/`[^`\n]+`/g, '');
  const found =
    OTHER_MARKDOWN.find(([rule]) => rule.test(text))?.[1] ??
    OTHER_MARKS.find(([rule]) => rule.test(words))?.[1];
  return [
    ...(found
      ? [`${name} has ${found}: write sentences, with names in **bold** and \`code\``]
      : []),
    ...(/\*\*[^*\n]*`[^*\n]*\*\*/.test(text.replace(/\*\*[^*\n`]*\*\*/g, ''))
      ? [`${name} has \`code\` in **bold**: write one of them`]
      : []),
    ...(words.includes('`') ? [`${name} has a \` that is not closed`] : []),
    ...((words.match(/\*\*/g) ?? []).length % 2 === 1
      ? [`${name} has a ** that is not closed`]
      : []),
    ...(/(?:^|[^\w`/.])@[a-z\d]/im.test(words)
      ? [`${name} has an "@": GitHub would tell that person. Put it in backticks`]
      : []),
    ...(/<[a-z!/]/i.test(words)
      ? [`${name} has "<": GitHub reads it as HTML. Put it in backticks`]
      : []),
  ];
}

/** What is wrong with an entry, one line each. */
export function lint(entry, areas, pages) {
  const out = [];
  const title = entry.title ?? '';
  const words = [title, entry.body, entry.action, entry.instead].filter(Boolean).join('\n');
  if (!NAME.test(entry.id))
    out.push('the name is lowercase words with hyphens, such as topology-history');
  for (const key of ['kind', 'area', 'title']) if (!entry[key]) out.push(`${key} is missing`);
  if (areas && entry.area && !Object.hasOwn(areas, entry.area))
    out.push(
      `area "${entry.area}" is not in .changes/areas.json. Known: ${Object.keys(areas).join(', ')}`,
    );
  if (pages && entry.open && !Object.hasOwn(pages, entry.open))
    out.push(
      `open "${entry.open}" is not in .changes/pages.json. Known: ${Object.keys(pages).join(', ')}`,
    );
  if (!entry.body && entry.kind !== 'removed')
    out.push('the text is missing: what changed, for the person who uses it');
  if (title.length > TITLE)
    out.push(`title is ${title.length} characters: name the feature in ${TITLE} at most`);
  if (title.endsWith('.')) out.push('title has no full stop');
  if (COMMIT_SUBJECT.test(title))
    out.push('title reads as a commit subject: name the feature as the app does');
  for (const key of ['title', 'body', 'action', 'instead', 'alt', 'metric'])
    if (entry[key]) out.push(...prose(key === 'body' ? 'the text' : key, entry[key]));
  // A key can be a backtick or a bracket.
  if (/\]\(|<[a-z!/]|\bhttps?:|\bwww\.|@[a-z\d]/i.test(entry.keys ?? ''))
    out.push('keys are keys, such as "⌘⇧F / Ctrl+Shift+F"');
  if (/[*`]/.test(title)) out.push('title is plain words, with no ** and no `');
  if (/#\d{2,}\b/.test(words))
    out.push('leave pull request numbers out: whoever reads this does not know them');
  if (words.includes('\u2014')) out.push('no em dash');
  if (entry.breaking && !entry.action) out.push('breaking needs action: what the person has to do');
  if (entry.kind === 'removed' && !entry.instead)
    out.push('removed needs instead: the alternative, or "None"');
  if (entry.since && !VERSION.test(entry.since))
    out.push(`since is a version, such as 0.37.0: "${entry.since}" is none`);
  for (const key of LINKS) if (entry[key] === entry.id) out.push(`${key} names the change itself`);
  if (entry.kind === 'fixed' && !entry.since && !entry.fixes)
    out.push(
      'fixed needs since: the first release that had the fault. If no release had it, it is no news: it belongs to the change that brought it',
    );
  const [, , , , bytes] = MEDIA.exec(entry.media) ?? [];
  if (Number(bytes) > PICTURE)
    out.push(
      `the picture has ${Math.ceil(bytes / 1024)} KB: ${PICTURE / 1024} at most, and 150 for one that does not move`,
    );
  if (MEDIA.test(entry.media) && !entry.alt) out.push('media needs alt: what the picture shows');
  for (const pin of entry.callouts ?? [])
    if (!/^\d{1,2} \d{1,2} \S/.test(pin))
      out.push(
        `callout "${pin}" is written as "54 90 Drag to an earlier time": percent from the left, percent from the top, words`,
      );
  if (entry.metric && !/^[^|]+(?:\|\s*\d+(?:\.\d+)?\s*){2}(?:\|[^|]+)?$/.test(entry.metric))
    out.push(
      'metric is written as "Start with 40 clusters | 4.1 | 1.3 | s": what, before, now, unit',
    );
  else if (
    (entry.metric ?? '')
      .split('|')
      .slice(1, 3)
      .some((value) => Number(value) > 1e12)
  )
    out.push('metric has a number that nobody can read: take a larger unit');
  if (entry.highlight && !entry.media && !entry.metric && !entry.keys)
    out.push('highlight is chosen when a release is prepared: leave it out');
  return out;
}

export function readAreas(dir) {
  const wrong = (text) => new Error(`.changes/areas.json ${text}`);
  let areas;
  try {
    areas = JSON.parse(readFileSync(join(dir, 'areas.json'), 'utf8'));
  } catch (error) {
    throw wrong(error.code === 'ENOENT' ? 'is missing' : `cannot be read: ${error.message}`);
  }
  const isObject = (value) => typeof value === 'object' && value !== null && !Array.isArray(value);
  const isText = (value) => typeof value === 'string';
  if (!isObject(areas)) throw wrong('is an object: each area by a short name');
  for (const [id, area] of Object.entries(areas))
    if (
      !isObject(area) ||
      !isText(area.label) ||
      area.label.trim() === '' ||
      !(area.icon === undefined || isText(area.icon)) ||
      !(area.paths === undefined || (Array.isArray(area.paths) && area.paths.every(isText)))
    )
      throw wrong(
        `has "${id}" without what an area needs: {"label": "Logs", "icon": "log", "paths": ["pkg/logs/"]}`,
      );
  return areas;
}

/** The pages a change can offer to open, by the names the app uses. */
export const readPages = (dir) => {
  const file = join(dir, 'pages.json');
  return existsSync(file) ? JSON.parse(readFileSync(file, 'utf8')) : undefined;
};

/** Numbers first, and a pre-release before its release. */
export function compareVersions(a, b) {
  const [x, y] = [a, b].map((version) => version.split('-')[0].split('.').map(Number));
  for (let i = 0; i < 3; i += 1) if (x[i] !== y[i]) return x[i] - y[i];
  return (a.includes('-') ? 0 : 1) - (b.includes('-') ? 0 : 1);
}

/** The releases that `version` was made from, the nearest first. What waits is made from the newest. */
export function ancestry(releases, version) {
  const line = [];
  for (let at = version; at !== undefined;) {
    const own = releases.find((release) => release.version === at);
    const below = releases
      .map((release) => release.version)
      .filter((other) => other !== 'next' && (at === 'next' || compareVersions(other, at) < 0))
      .sort(compareVersions);
    const lower = (base) => VERSION.test(base) && at !== 'next' && compareVersions(base, at) < 0;
    at = own?.base !== undefined && lower(own.base) ? own.base : below.at(-1);
    if (at !== undefined) line.push(at);
  }
  return line;
}

function readRelease(file) {
  if (!existsSync(file)) return {};
  const release = JSON.parse(readFileSync(file, 'utf8'));
  if (release === null || typeof release !== 'object' || Array.isArray(release))
    throw new Error('it is not an object');
  return release;
}

/** What is wrong with the release.json of `version`. */
export function lintRelease({ base, revision, date, maintenance, ...rest }, version) {
  const out = [];
  if (version === 'next') return out;
  for (const key of ['headline', 'summary', 'why'])
    if (rest[key] !== undefined && typeof rest[key] !== 'string') out.push(`${key} is a text`);
  const isStep = (step) => ['name', 'from', 'to'].every((key) => typeof step?.[key] === 'string');
  const { changes, dependencies = [] } = maintenance ?? { changes: 0 };
  if (!Number.isInteger(changes) || !Array.isArray(dependencies) || !dependencies.every(isStep))
    out.push('maintenance is { "changes": 3, "dependencies": [{ "name", "from", "to" }] }');
  if (base !== undefined && !(VERSION.test(base) && compareVersions(base, version) < 0))
    out.push(`base is the release that ${version} was made from, an older one: "${base}" is none`);
  if (revision !== undefined && !(Number.isInteger(revision) && revision > 0))
    out.push('revision is a whole number from 1');
  if (date !== undefined && !/^\d{4}-\d\d-\d\d$/.test(date))
    out.push('date is written as 2026-12-28');
  return out;
}

/** Every release under `dir`, and what is wrong: `{ areas, releases: [{ version, base, changes }], problems: [{ where, text }] }`. */
export function load(dir) {
  const areas = readAreas(dir);
  const pages = readPages(dir);
  const releases = [];
  const problems = [];
  const named = new Map();
  const here = readdirSync(dir, { withFileTypes: true }).filter(
    ({ name }) => !name.startsWith('.'),
  );
  const folders = here.filter((entry) => entry.isDirectory());
  for (const { name } of here)
    if (name.endsWith('.md'))
      problems.push({
        where: join(dir, name),
        text: `is read by nobody here: move it to next/${name}`,
      });
  for (const { name: version } of folders) {
    if (version !== 'next' && (!VERSION.test(version) || version.includes('-'))) {
      problems.push({
        where: join(dir, version),
        text: 'is no release: a folder is "next" or a version such as 0.37.0',
      });
      continue;
    }
    const about = join(dir, version, 'release.json');
    if (version !== 'next' && !existsSync(about))
      problems.push({
        where: join(dir, version),
        text: `was not made by a release: \`${readProfile(dir).command} prepare\` does that. Move its files to next/`,
      });
    let release = {};
    try {
      release = readRelease(about);
      problems.push(...lintRelease(release, version).map((text) => ({ where: about, text })));
    } catch (error) {
      problems.push({ where: about, text: `cannot be read: ${error.message}` });
    }
    const changes = [];
    for (const file of readdirSync(join(dir, version)).sort()) {
      const where = join(dir, version, file);
      // next/.gitkeep keeps the folder when a release takes all of it: without it Git reads that as a rename, and puts the next change into the release that is out.
      if (file === 'release.json' || (file.startsWith('.') && !file.endsWith('.md'))) continue;
      if (!file.endsWith('.md')) {
        problems.push({
          where,
          text: 'does not belong here: a change is a .md file, and pictures stay outside this folder',
        });
        continue;
      }
      const name = file.slice(0, -3);
      const { entry, problems: bad } = parse(readFileSync(where, 'utf8'), name);
      const all = entry ? [...bad, ...lint(entry, areas, pages)] : bad;
      named.set(name, [...(named.get(name) ?? []), version]);
      problems.push(...all.map((text) => ({ where, text })));
      if (entry) changes.push(entry);
    }
    releases.push({ version, base: release.base, changes });
  }
  // A fix that came out on two lines is told by both. One line tells a change once.
  for (const { version } of releases) {
    const line = ancestry(releases, version);
    for (const [name, told] of named) {
      const before = told.includes(version) && line.find((other) => told.includes(other));
      if (before)
        problems.push({
          where: join(dir, version, `${name}.md`),
          text: `"${name}" was told in ${before}. If this is the same change, delete this file. If not, give it another name`,
        });
    }
  }
  for (const { version, changes } of releases)
    for (const change of changes)
      for (const key of LINKS)
        if (change[key] && !named.has(change[key]))
          problems.push({
            where: join(dir, version, `${change.id}.md`),
            text: `${key} names "${change[key]}", which is not a change here`,
          });
  return { areas, releases, problems };
}

// --- does a change say what it is? -------------------------------------------------------------------------------------

// A type that says a person notices nothing. With `!` it does ask: somebody has to do something.
const QUIET_TYPE = /^(?:test|docs|build|ci|chore|refactor|style)(?:\([^)]*\))?:/;
// Paths of the project itself: whatever changes there, nobody who uses Omniview or writes a plugin notices.
const QUIET_PATH = [
  /^(?:\.github|\.agents|\.claude|docs|scripts|bench|perf|fixtures|evidence|build\/ci)\//,
  /(?:^|\/)(?:testdata|probes|__tests__|fixtures?)\//,
  /(?:\.(?:test|spec|examples|bench)\.[cm]?[jt]sx?|_test\.go|\.md|\.examples\.module\.css)$/,
  /^(?:oxfmt\.|knip\.|\.oxlintrc|\.golangci|\.git|Taskfile|AGENTS|vitest\.)/,
];
export const isQuietTitle = (title) => QUIET_TYPE.test(title);
export const isQuietPath = (path) => QUIET_PATH.some((rule) => rule.test(path));

// Also in bold, in a list and in a quote.
const LINE = /^[ \t>*_-]*Change[ \t]*:[ \t*_]*(.+)$/im;

/**
 * Whether a pull request says what people notice: `{ ok, said }`. `added` are the names of the change files it adds or edits, `removed` those it takes back, `known` those that wait, `paths` everything it touches.
 * Three answers are enough: a file; the name of a change that waits, for one more step of it; or "none" with a reason.
 */
export function answer({
  title = '',
  body = '',
  added = [],
  removed = [],
  known = [],
  paths = [],
}) {
  if (added.length > 0) return { ok: true, said: `tells ${added.join(', ')}` };
  if (removed.length > 0) return { ok: true, said: `takes back ${removed.join(', ')}` };
  const line = LINE.exec(body.replace(/<!--[\s\S]*?-->/g, ''))?.[1].trim();
  if (line !== undefined) {
    const none = /^none\b[\s,.:;-]*(.*)$/i.exec(line);
    if (none)
      return none[1].length >= 4
        ? { ok: true, said: `tells nothing: ${none[1]}` }
        : { ok: false, said: 'Say why, such as "Change: none, no release had this fault".' };
    const names = line
      .replace(/[`*_.]+(?=[\s,]|$)|`/g, '')
      .split(/[\s,]+/)
      .filter(Boolean);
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
