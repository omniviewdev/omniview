// What differs from one repository to the next. `.changes/config.json` says it; without the file it is Omniview's own.
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const OMNIVIEW = {
  /** As people call it, in what they read. */
  name: 'Omniview',
  repository: 'https://github.com/omniviewdev/omniview',
  /** How the commands are run here, from the root. */
  command: 'node scripts/changes.mjs',
  /** The notes on GitHub, and the folder of their pictures. */
  notes: '.github/release-notes/v{version}.md',
  pictures: '.github/release-notes/v{version}',
  /** Whether a release has files that people download. A plugin comes from the marketplace. */
  downloads: true,
  /** Whether a release x.y.0 has to have something to look at. */
  highlights: true,
};

/** What a plugin's file does not say. Its name and its repository it has to. */
export const PLUGIN = {
  // By its path: a package manager that does not find a command here can run a stranger's of that name.
  command: 'node ui/node_modules/@omniviewdev/vite-plugin/changes/cli.mjs',
  notes: 'docs/releases/{version}.md',
  pictures: 'docs/releases/{version}',
  downloads: false,
  highlights: false,
};

const KINDS = Object.fromEntries(
  Object.entries(OMNIVIEW).map(([key, value]) => [key, typeof value]),
);

/** `dir` is the .changes folder. */
export function readProfile(dir) {
  const file = join(dir, 'config.json');
  if (!existsSync(file)) return OMNIVIEW;
  const wrong = (text) => new Error(`.changes/config.json: ${text}`);
  let own;
  try {
    own = JSON.parse(readFileSync(file, 'utf8'));
  } catch (error) {
    throw new Error(`.changes/config.json cannot be read: ${error.message}`, { cause: error });
  }
  if (typeof own !== 'object' || own === null || Array.isArray(own))
    throw wrong(`it is an object with ${Object.keys(KINDS).join(', ')}`);
  for (const [key, value] of Object.entries(own))
    if (!Object.hasOwn(KINDS, key))
      throw wrong(`"${key}" means nothing here. It can say ${Object.keys(KINDS).join(', ')}.`);
    else if (typeof value !== KINDS[key]) throw wrong(`"${key}" is a ${KINDS[key]}`);
    else if (/[\p{Cc}\u2028\u2029]/u.test(value)) throw wrong(`"${key}" is one line`);
  const profile = { ...PLUGIN, ...own };
  if (!profile.name?.trim()) throw wrong('write "name", as people call it');
  if (
    !/^https:\/\/github\.com\/[\w-]+\/(?!\.+$)[\w.-]+$/.test(profile.repository ?? '') ||
    profile.repository.endsWith('.git')
  )
    throw wrong('"repository" is an address such as https://github.com/me/my-plugin');
  for (const key of ['notes', 'pictures'])
    if (
      !profile[key].includes('{version}') ||
      /^\/|\\|(?:^|\/)\.\.?(?:\/|$)|^\.(?:git|changes)(?:\/|$)/.test(profile[key])
    )
      throw wrong(
        `"${key}" is a path in this repository with {version} in it, such as docs/releases/{version}.md`,
      );
  return profile;
}

export const notesFile = ({ notes }, version) => notes.replaceAll('{version}', version);
/** A candidate has the pictures of its release. */
export const picturesFolder = ({ pictures }, version) =>
  pictures.replaceAll('{version}', version.split('-')[0]);
