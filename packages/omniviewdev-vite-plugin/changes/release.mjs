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
import { notesFile, picturesFolder, readProfile } from './profile.mjs';

const json = (value) => `${JSON.stringify(value, null, 2)}\n`;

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

/** What changed since `tag` that no person notices: how many commits, and the libraries that moved. `git` runs in the repository, `ui` is the folder of the interface. */
export function maintenance(git, tag, ui = '') {
  const subjects = git(['log', '--format=%s', `${tag}..HEAD`])
    .split('\n')
    .filter(isQuietTitle);
  const moved = [
    ...new Set(['go.mod', 'package.json', 'ui/package.json', `${ui}package.json`]),
  ].flatMap((file) => {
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

/** Line ends say nothing: a checkout on Windows has others, and some editors commit them. */
const plainEnds = (text) => text?.replaceAll('\r\n', '\n');
const textOf = (file) => plainEnds(readFileSync(file, 'utf8'));
/** How often what a release told was corrected. */
export const revisionOf = (text) => JSON.parse(text ?? '{}').revision ?? 1;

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
  const isThere = existsSync(folder);
  if (isThere && !existsSync(join(folder, 'release.json')))
    throw new Error(
      `.changes/${version} was not made by this command: move its files to .changes/next/, and run this again.`,
    );
  if (isThere) {
    // Where a run was stopped between the folder and the clearing of next/.
    const twice = files(next).filter((name) => existsSync(join(folder, name)));
    const other = twice.filter((name) => textOf(join(folder, name)) !== textOf(join(next, name)));
    if (other.length > 0)
      throw new Error(
        `${version} tells ${other.join(', ')} already, and next/ has another text: put what is new into .changes/${version}/, and delete the file in next/.`,
      );
    clear(dir, twice);
    if (files(next).length === 0)
      throw new Error(
        `${version} is prepared already.${twice.length > 0 ? ` An earlier run had left ${twice.length} of its files in next/: they are gone now.` : ''}`,
      );
  }
  const changes = documents(dir).find((release) => release.version === 'next')?.changes ?? [];
  const base = before(dir, version);
  const names = files(next);
  if (isThere) {
    // A fix that came after the preparation, and is in the tag: the release tells it too.
    for (const name of names) writeFileSync(join(folder, name), readFileSync(join(next, name)));
    const about = join(folder, 'release.json');
    const written = JSON.parse(readFileSync(about, 'utf8'));
    writeFileSync(about, json({ ...written, date, maintenance: upkeep }));
  } else
    place(dir, version, [
      ...names.map((name) => [name, readFileSync(join(next, name))]),
      ['release.json', json({ date, base, headline: '', summary: '', maintenance: upkeep })],
    ]);
  clear(dir, names);
  return changes;
}

/** What still has to be written by a person before the notes can go out. */
export function unfinished({ version, headline, summary, why, changes }, { highlights }) {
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
  if (highlights && /\.0$/.test(version) && !people.some(({ highlight }) => highlight))
    out.push(
      `.changes/${version}/: choose the highlights. Give each "highlight: <1, 2, ...>" and something to see: media and alt, metric or keys.`,
    );
  return out;
}

/** The address of a picture that is in the repository at the tag, if its bytes are those the change names. A candidate has the pictures of its release. */
export function pictureInTag(root, version) {
  const profile = readProfile(join(root, '.changes'));
  const folder = picturesFolder(profile, version);
  const raw = profile.repository.replace('//github.com/', '//raw.githubusercontent.com/');
  return ({ file, sha256 }) => {
    const path = `${folder}/${file}`;
    if (!existsSync(join(root, path))) return undefined;
    const same = createHash('sha256')
      .update(readFileSync(join(root, path)))
      .digest('hex');
    return same === sha256 ? `${raw}/v${version}/${path}` : undefined;
  };
}

/** The release as its notes tell it. A pre-release has no folder: it tells what waits, and nothing is moved. */
export function releaseOf(dir, version) {
  const all = documents(dir);
  const found = all.find((one) => one.version === version);
  if (found || !VERSION.test(version) || isRelease(version)) return found;
  // Once the release is prepared, its folder has what waited.
  const final = all.find((one) => one.version === version.split('-')[0]);
  const next = final ?? all.find((one) => one.version === 'next');
  return next && { ...next, version };
}

export function notes(root, version) {
  const dir = join(root, '.changes');
  const release = releaseOf(dir, version);
  if (release === undefined) throw new Error(`There is no .changes/${version}.`);
  const known = documents(dir)
    .find((one) => one.version === release.base)
    ?.changes.some(({ kind }) => kind === 'known');
  const { repository, downloads } = readProfile(dir);
  return markdown(release, {
    previous: release.base,
    known,
    repository,
    downloads,
    picture: pictureInTag(root, version),
  });
}

// Written when a release is prepared, on its branch.
const PREPARED = /^(?:highlight|media|alt|callouts|metric):.*\n/gm;

/**
 * Copies the folder of a release from `ref`, and takes what it told out of what waits: `{ told, kept }`. A change that a newer release here has not told waits on, for the people who have that one.
 * A folder that is here already gives way to one that was corrected since.
 */
export function settle(dir, version, ref, git) {
  if (!isRelease(version) || !ref)
    throw new Error('Name the release and its branch, such as 0.38.0 --from v0.38.0.');
  const prefix = `.changes/${version}/`;
  const show = (at) => {
    try {
      return plainEnds(git(['show', at]));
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

  const plain = (list) => list.map((name) => name.slice(0, -3));
  const content = new Map(contents);
  const releases = () => load(dir).releases;
  // Read as they are written: next/ still holds what the release told, which `load` calls a problem.
  const folder = join(dir, version);
  const about = join(folder, 'release.json');
  const isNew = !existsSync(folder);
  const isOther =
    !isNew &&
    (files(folder).some((name) => !content.has(name)) ||
      contents.some(
        ([name, text]) =>
          !existsSync(join(folder, name)) || textOf(join(folder, name)) !== plainEnds(text),
      ));
  const ahead =
    isOther && existsSync(about)
      ? revisionOf(content.get('release.json')) - revisionOf(textOf(about))
      : -1;
  // What came out counts over what was brought here before: a branch still changes until its tag.
  const isCorrected = ahead > 0 || (ahead === 0 && ref === `v${version}`);
  if (isOther && !isCorrected)
    throw new Error(
      `${version} is here already, and is not what ${ref} has. The one with the right words gets the higher "revision" in its release.json.`,
    );
  const { base } = JSON.parse(content.get('release.json') ?? '{}');
  const line = ancestry(
    [...releases(), ...(isNew ? [{ version, base, changes: [] }] : [])],
    'next',
  );

  // What the release was given to tell, before anybody wrote on it there: the file that waited on its branch, or where the branch left this one.
  const cut = git(['merge-base', 'HEAD', ref]).trim();
  const given = (name) => {
    const path = `.changes/next/${name}`;
    const moved = git([
      'log',
      '-1',
      '--format=%H',
      '--diff-filter=D',
      '--no-renames',
      ref,
      '--',
      path,
    ]);
    return (moved.trim() && show(`${moved.trim()}^:${path}`)) || show(`${cut}:${path}`);
  };
  const same = (a, b) =>
    plainEnds(a)?.replace(PREPARED, '') === plainEnds(b)?.replace(PREPARED, '');
  const waiting = files(join(dir, 'next'));
  const read = (name) => textOf(join(dir, 'next', name));
  const both = waiting.filter((name) => content.has(name));
  // The same change under another name, which it was given here since.
  const renamed = waiting.filter(
    (name) =>
      !content.has(name) &&
      names.some(
        (old) => old.endsWith('.md') && !waiting.includes(old) && given(old) === read(name),
      ),
  );
  const told = line.includes(version) ? [...both, ...renamed] : [];
  const edited = told.filter(
    (name) =>
      content.has(name) && !same(read(name), content.get(name)) && read(name) !== given(name),
  );
  if (edited.length > 0)
    throw new Error(
      `${version} told these as they were when it was cut, and they were edited here since:\n${edited.map((name) => `  .changes/next/${name}`).join('\n')}\nPut what is new into a change file with a name of its own, delete these, and run this again.`,
    );

  const open = isCorrected
    ? git(['status', '--porcelain', '--no-renames', '--untracked-files=all', '-z', '--', prefix])
        .split('\0')
        .filter(Boolean)
        .map((entry) => entry.slice(3))
    : [];
  if (open.length > 0)
    throw new Error(
      `Not committed, and this would replace it:\n${open.map((path) => `  ${path}`).join('\n')}`,
    );
  // Words that are nowhere else: they were brought here before the release came out, and it left them out.
  const left = isCorrected ? files(folder).filter((name) => !content.has(name)) : [];
  const again = left.filter(
    (name) =>
      !existsSync(join(dir, 'next', name)) &&
      // Told by a hotfix of an older line alone, the people who have this release did not read of it.
      !releases().some(
        (one) =>
          one.version !== version &&
          line.includes(one.version) &&
          one.changes.some(({ id }) => `${id}.md` === name),
      ) &&
      !contents.some(([, text]) => same(text, textOf(join(folder, name)))),
  );
  const replaced = isCorrected
    ? names.filter(
        (name) =>
          existsSync(join(folder, name)) &&
          textOf(join(folder, name)) !== plainEnds(content.get(name)),
      )
    : [];
  const kept = again.map((name) => [name, textOf(join(folder, name)).replace(PREPARED, '')]);
  if (isCorrected) rmSync(folder, { recursive: true });
  if (isNew || isCorrected) place(dir, version, contents);
  clear(dir, told);
  for (const [name, text] of kept) writeFileSync(join(dir, 'next', name), text);
  // An older line may have told a change of this branch before this newer release was here, which does not hold it: it waits again, for the people who have this one.
  const back = [];
  if (isNew && line[0] === version)
    for (const other of releases()) {
      if (other.version === 'next' || line.includes(other.version)) continue;
      const known = new Set(
        releases()
          .filter((one) => one.version === 'next' || line.includes(one.version))
          .flatMap(({ changes }) => changes.map(({ id }) => id)),
      );
      for (const { id } of other.changes) {
        const path = `.changes/next/${id}.md`;
        if (known.has(id) || git(['log', '-1', '--format=%H', 'HEAD', '--', path]).trim() === '')
          continue;
        const text = textOf(join(dir, other.version, `${id}.md`));
        writeFileSync(join(dir, 'next', `${id}.md`), text.replace(PREPARED, ''));
        back.push(id);
      }
    }
  return {
    told: plain(told),
    left: plain(again),
    replaced,
    kept: [...plain(both.filter((name) => !told.includes(name))), ...back],
  };
}

/** Whether the tag of `version` can go out: one line for each thing that is left. */
export function ready(root, version) {
  const dir = join(root, '.changes');
  const release = releaseOf(dir, version);
  if (release === undefined) return [];
  const profile = readProfile(dir);
  const { command } = profile;
  const file = notesFile(profile, version);
  const written = existsSync(join(root, file)) ? textOf(join(root, file)) : '';
  const late = isRelease(version) ? files(join(dir, 'next')) : [];
  if (release.handwritten)
    return [
      ...(late.length > 0
        ? [
            `The tag would hold what .changes/next/ has, and tell none of it: ${late.join(', ')}. Run \`${command} prepare ${version}\`, and write it into ${file}.`,
          ]
        : []),
      ...(written === ''
        ? [`${file} is missing: the notes of ${version} are written by hand.`]
        : []),
    ];
  const picture = pictureInTag(root, version);
  const lost = release.changes.filter(({ media }) => media && picture(media) === undefined);
  return [
    ...(late.length > 0
      ? [
          `The tag would hold what .changes/next/ has, and tell none of it: ${late.join(', ')}. Run \`${command} prepare ${version}\` again.`,
        ]
      : []),
    ...lost.map(
      ({ id, media }) =>
        `${id}: ${media.file} is not in ${picturesFolder(profile, version)}/ with the bytes that the file names.`,
    ),
    ...(isRelease(version) ? unfinished(release, profile) : []),
    ...(written === notes(root, version)
      ? []
      : [`${file} is not what the change files say: ${command} notes ${version}`]),
  ];
}
