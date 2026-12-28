// Makes a release of what waits: the folder of the version, what was only maintained, and the notes. Afterwards, brings the folder of a release that was made on a branch of its own back to main.
import { createHash } from 'node:crypto';
import {
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  renameSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { join } from 'node:path';

import { compareVersions, documents } from './document.mjs';
import { markdown } from './markdown.mjs';
import { isQuietTitle, VERSION } from './notes.mjs';

const json = (value) => `${JSON.stringify(value, null, 2)}\n`;
const isPatch = (version) => !/\.0$/.test(version);

/** The direct dependencies of a go.mod or a package.json, by name. */
function dependencies(file, text) {
  if (file.endsWith('.json')) {
    const { dependencies: own = {}, devDependencies: dev = {} } = JSON.parse(text);
    return new Map(Object.entries({ ...dev, ...own }));
  }
  return new Map(
    [...text.matchAll(/^(?:require\s+|\t)(\S+) v(\S+)$/gm)].map(([, name, version]) => [
      name,
      version,
    ]),
  );
}

/** What changed since `tag` that no person notices: how many commits, and the libraries that moved. `git` runs in the repository. */
export function maintenance(git, tag) {
  const subjects = git(['log', '--format=%s', `${tag}..HEAD`])
    .split('\n')
    .filter(isQuietTitle);
  const moved = ['go.mod', 'package.json'].flatMap((file) => {
    const read = (ref) => {
      try {
        return dependencies(file, git(['show', `${ref}:${file}`]));
      } catch {
        return new Map();
      }
    };
    const [before, now] = [read(tag), read('HEAD')];
    return [...now].flatMap(([name, to]) => {
      const from = before.get(name);
      return from === undefined || from === to ? [] : [{ name, from, to }];
    });
  });
  return subjects.length === 0 && moved.length === 0
    ? undefined
    : { changes: subjects.length, ...(moved.length > 0 ? { dependencies: moved } : {}) };
}

const released = (dir) =>
  documents(dir)
    .map(({ version }) => version)
    .filter((version) => version !== 'next');

/** The release before `version` by number, or by what its release.json names as its base. */
export function before(dir, version) {
  if (!VERSION.test(version)) return undefined;
  const base = documents(dir).find((release) => release.version === version)?.base;
  return base ?? released(dir).findLast((other) => compareVersions(other, version) < 0);
}

/** Moves what waits into the folder of `version`. */
export function prepare(dir, version, { date, upkeep }) {
  if (!VERSION.test(version)) throw new Error('Name the version, such as 0.38.0.');
  if (existsSync(join(dir, version))) throw new Error(`${version} is prepared already.`);
  const next = documents(dir).find((release) => release.version === 'next');
  const changes = next?.changes ?? [];
  const breaking = changes.filter((change) => change.breaking).map(({ id }) => id);
  if (isPatch(version) && breaking.length > 0)
    throw new Error(
      `A patch breaks nothing: ${breaking.join(', ')}. Make the patch on the branch of its minor release, with the fixes alone, or release the next minor.`,
    );
  if (changes.length > 0) renameSync(join(dir, 'next'), join(dir, version));
  else mkdirSync(join(dir, version));
  writeFileSync(
    join(dir, version, 'release.json'),
    json({ date, headline: '', summary: '', maintenance: upkeep }),
  );
  return changes;
}

/** What still has to be written by a person before the notes can go out. */
export function unfinished({ version, headline, summary, why, changes }) {
  const at = `.changes/${version}/release.json`;
  const people = changes.filter(({ audience }) => audience !== 'plugin-author');
  const out = [];
  if (people.length === 0) {
    if (!why)
      out.push(
        `${at}: write "why", one sentence on what this release is for. It changes nothing that people notice.`,
      );
    return out;
  }
  if (!headline) out.push(`${at}: write "headline", a few words that name the release.`);
  if (!summary) out.push(`${at}: write "summary", the first paragraph of the notes.`);
  if (/\.0$/.test(version) && !people.some(({ highlight }) => highlight))
    out.push(
      `.changes/${version}/: choose the highlights. Give each "highlight: <1, 2, ...>" and something to see: media and alt, metric or keys.`,
    );
  return out;
}

/** The address of a picture that is in the repository at the tag, if its bytes are those the change names. */
export function pictureInTag(root, version) {
  return ({ file, sha256 }) => {
    const path = `.github/release-notes/v${version}/${file}`;
    if (!existsSync(join(root, path))) return undefined;
    const same = createHash('sha256')
      .update(readFileSync(join(root, path)))
      .digest('hex');
    return same === sha256
      ? `https://raw.githubusercontent.com/omniviewdev/omniview/v${version}/${path}`
      : undefined;
  };
}

export function notes(root, version) {
  const dir = join(root, '.changes');
  const release = documents(dir).find((candidate) => candidate.version === version);
  if (release === undefined) throw new Error(`There is no .changes/${version}.`);
  const previous = before(dir, version);
  return markdown(release, { previous, picture: pictureInTag(root, version) });
}

/** Copies the folder of a release from `ref`, and takes what it told out of what waits: a name is told once. */
export function settle(dir, version, ref, git) {
  if (existsSync(join(dir, version))) throw new Error(`${version} is here already.`);
  const prefix = `.changes/${version}/`;
  const files = git(['ls-tree', '-r', '--name-only', ref, '--', prefix])
    .split('\n')
    .filter(Boolean);
  if (files.length === 0) throw new Error(`${ref} has no ${prefix}`);
  mkdirSync(join(dir, version));
  for (const file of files)
    writeFileSync(join(dir, version, file.slice(prefix.length)), git(['show', `${ref}:${file}`]));
  const waiting = existsSync(join(dir, 'next')) ? readdirSync(join(dir, 'next')) : [];
  const told = waiting.filter((file) => files.includes(prefix + file));
  for (const file of told) rmSync(join(dir, 'next', file));
  return told.map((file) => file.slice(0, -3));
}
