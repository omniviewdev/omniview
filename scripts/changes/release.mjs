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

import { documents } from './document.mjs';
import { markdown } from './markdown.mjs';
import { ancestry, isQuietTitle, load, VERSION } from './notes.mjs';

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

const isRelease = (version) => VERSION.test(version) && !version.includes('-');

/** The release that `version` is made from: what its release.json names, or the newest one under it. */
export function before(dir, version) {
  if (!VERSION.test(version)) return undefined;
  return ancestry(load(dir).releases, version)[0];
}

const files = (folder) =>
  existsSync(folder) ? readdirSync(folder).filter((name) => name.endsWith('.md')) : [];

/** Puts a folder in place at once. A run that is stopped leaves all of it or nothing. */
function place(dir, version, contents) {
  const draft = join(dir, `.${version}.draft`);
  rmSync(draft, { recursive: true, force: true });
  mkdirSync(draft);
  for (const [name, text] of contents) writeFileSync(join(draft, name), text);
  renameSync(draft, join(dir, version));
}

/** `next/` stays when it is emptied: Git reads a folder that is gone as one that was renamed, and puts the next change file into the release. */
function clear(dir, names) {
  for (const name of names) rmSync(join(dir, 'next', name));
  mkdirSync(join(dir, 'next'), { recursive: true });
  writeFileSync(join(dir, 'next/.gitkeep'), '');
}

/** Moves what waits into the folder of `version`. */
export function prepare(dir, version, { date, upkeep }) {
  if (!isRelease(version)) throw new Error('Name the version, such as 0.38.0.');
  const next = join(dir, 'next');
  const folder = join(dir, version);
  if (existsSync(folder)) {
    // Where a run was stopped between the folder and the clearing of next/.
    const twice = files(next).filter(
      (name) =>
        existsSync(join(folder, name)) &&
        readFileSync(join(folder, name)).equals(readFileSync(join(next, name))),
    );
    clear(dir, twice);
    throw new Error(
      `${version} is prepared already.${twice.length > 0 ? ` An earlier run had left ${twice.length} of its files in next/: they are gone now.` : ''}`,
    );
  }
  const changes = documents(dir).find((release) => release.version === 'next')?.changes ?? [];
  const base = before(dir, version);
  if (base === undefined) throw new Error(`There is no release before ${version}.`);
  const breaking = changes.filter((change) => change.breaking).map(({ id }) => id);
  if (isPatch(version) && breaking.length > 0)
    throw new Error(
      `A patch breaks nothing: ${breaking.join(', ')}. Make the patch on the branch of its minor release, with the fixes alone, or release the next minor.`,
    );
  const names = files(next);
  place(dir, version, [
    ...names.map((name) => [name, readFileSync(join(next, name))]),
    ['release.json', json({ date, base, headline: '', summary: '', maintenance: upkeep })],
  ]);
  clear(dir, names);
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

/** The release as its notes tell it. A pre-release has no folder: it tells what waits, and nothing is moved. */
export function releaseOf(dir, version) {
  const all = documents(dir);
  const found = all.find((one) => one.version === version);
  if (found || !VERSION.test(version) || isRelease(version)) return found;
  const next = all.find((one) => one.version === 'next');
  return next && { ...next, version };
}

export function notes(root, version) {
  const dir = join(root, '.changes');
  const release = releaseOf(dir, version);
  if (release === undefined) throw new Error(`There is no .changes/${version}.`);
  return markdown(release, { previous: release.base, picture: pictureInTag(root, version) });
}

// Written when a release is prepared, on its branch.
const PREPARED = /^(?:highlight|media|alt|callouts|metric|keys):.*\n/gm;

/**
 * Copies the folder of a release from `ref`, and takes what it told out of what waits: `{ told, kept }`. A change that a newer release here has not told waits on, for the people who have that one.
 */
export function settle(dir, version, ref, git) {
  if (!isRelease(version) || !ref)
    throw new Error('Name the release and its branch, such as 0.38.0 --from release/0.38.');
  const prefix = `.changes/${version}/`;
  const show = (at) => {
    try {
      return git(['show', at]);
    } catch {
      return undefined;
    }
  };
  const names = git(['ls-tree', '-r', '--name-only', ref, '--', prefix])
    .split('\n')
    .filter(Boolean)
    .map((file) => file.slice(prefix.length));
  if (names.length === 0) throw new Error(`${ref} has no ${prefix}`);
  const contents = names.map((name) => [name, git(['show', `${ref}:${prefix}${name}`])]);

  const cut = git(['merge-base', 'HEAD', ref]).trim();
  const both = files(join(dir, 'next')).filter((name) => names.includes(name));
  const edited = both.filter((name) => {
    const here = readFileSync(join(dir, 'next', name), 'utf8');
    const same = (text) => text?.replace(PREPARED, '') === here.replace(PREPARED, '');
    return here !== show(`${cut}:.changes/next/${name}`) && !same(new Map(contents).get(name));
  });
  if (edited.length > 0)
    throw new Error(
      `${version} told these as they were when it was cut, and they were edited here since:\n${edited.map((name) => `  .changes/next/${name}`).join('\n')}\nPut what is new into a change file with a name of its own, delete these, and run this again.`,
    );

  const folder = join(dir, version);
  if (!existsSync(folder)) place(dir, version, contents);
  else if (
    contents.some(
      ([name, text]) =>
        !existsSync(join(folder, name)) || readFileSync(join(folder, name), 'utf8') !== text,
    )
  )
    throw new Error(`${version} is here already, and is not what ${ref} has.`);
  // Read as they are written: next/ still holds what the release told, which `load` calls a problem.
  const line = ancestry(load(dir).releases, 'next');
  const told = line.includes(version) ? both : [];
  clear(dir, told);
  const plain = (list) => list.map((name) => name.slice(0, -3));
  return { told: plain(told), kept: plain(both.filter((name) => !told.includes(name))) };
}

/** Whether the tag of `version` can go out: one line for each thing that is left. */
export function ready(root, version) {
  const dir = join(root, '.changes');
  const release = releaseOf(dir, version);
  if (release === undefined || release.handwritten) return [];
  const file = `.github/release-notes/v${version}.md`;
  const written = existsSync(join(root, file)) ? readFileSync(join(root, file), 'utf8') : '';
  return [
    ...(isRelease(version) ? unfinished(release) : []),
    ...(written === notes(root, version)
      ? []
      : [`${file} is not what the change files say: node scripts/changes.mjs notes ${version}`]),
  ];
}
