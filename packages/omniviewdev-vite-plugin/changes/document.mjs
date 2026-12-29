// A release as data: what the change files of one version say, compiled into one document. The window, the update service, the plugins and the notes on GitHub are all drawn from it, so nothing is written twice.
import { existsSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';

import { ancestry, compareVersions, load, MEDIA } from './notes.mjs';

/** A reader takes a document whose major version it knows, and leaves out what it does not know in it. */
export const SCHEMA = 'omniview.release/v1';

/** What the marketplace takes with a version, and what Omniview draws of it: of a longer one it shows the Markdown. */
const MOST = { bytes: 64 * 1024, changes: 300 };

/** One release for whoever publishes it, on one line. Pictures stay out, for the marketplace has no place for them yet. */
export function published(release) {
  const changes = release.changes.map(({ media, alt, callouts, ...change }) => change);
  return JSON.stringify({ ...release, changes });
}

/** Why a release cannot be published as data, one line each. */
export function tooMuch(release) {
  const bytes = Buffer.byteLength(published(release));
  return [
    ...(bytes > MOST.bytes
      ? [
          `As data ${release.version} has ${Math.ceil(bytes / 1024)} KB, and the marketplace takes ${MOST.bytes / 1024}: shorten the longest texts.`,
        ]
      : []),
    ...(release.changes.length > MOST.changes
      ? [
          `${release.version} has ${release.changes.length} changes, and Omniview draws ${MOST.changes}: tell those that belong together as one.`,
        ]
      : []),
  ];
}

const split = (text, at) => text.split(at).map((part) => part.trim());

/** One change as the document holds it: what a file writes on one line, taken apart. */
function compile({ id, body, media, callouts, metric, keys, ...rest }) {
  const change = { id, ...rest, text: body };
  if (media !== undefined) {
    const [, file, width, height, bytes, sha256] = MEDIA.exec(media);
    change.media = { file, width: +width, height: +height, bytes: +bytes, sha256 };
  }
  if (callouts !== undefined)
    change.callouts = callouts.map((pin) => {
      const [, x, y, text] = /^(\d+) (\d+) (.*)$/.exec(pin);
      return { x: +x, y: +y, text };
    });
  if (metric !== undefined) {
    const [label, before, after, unit = ''] = split(metric, '|');
    change.metric = { label, before: +before, after: +after, unit };
  }
  if (keys !== undefined) {
    const [mac, other = mac] = split(keys, ' / ');
    change.keys = { mac, other };
  }
  return change;
}

/** The documents of every release under `dir`, the oldest first. What waits is `next`, the last one. */
export function documents(dir, { leftOut } = {}) {
  const { areas, releases, problems } = load(dir);
  // Given `leftOut`, a wrong file that waits is left out and handed to it: it is of one change, and must not stop every build. A release that is out is never read in part.
  const next = join(dir, 'next');
  const skipped = leftOut ? problems.filter(({ where }) => dirname(where) === next) : [];
  const fatal = problems.filter((problem) => !skipped.includes(problem));
  if (fatal.length > 0)
    throw new Error(fatal.map(({ where, text }) => `${where}: ${text}`).join('\n'));
  for (const problem of skipped) leftOut(problem);
  const without = new Set(skipped.map(({ where }) => where));
  const shown = Object.fromEntries(
    Object.entries(areas).map(([id, { label, icon }]) => [id, { label, icon }]),
  );
  return releases
    .map(({ version, changes: all }) => {
      const changes = all.filter(({ id }) => !without.has(join(dir, version, `${id}.md`)));
      const file = join(dir, version, 'release.json');
      const release = existsSync(file) ? JSON.parse(readFileSync(file, 'utf8')) : {};
      const used = new Set(changes.map(({ area }) => area));
      return {
        schema: SCHEMA,
        version,
        revision: 1,
        ...release,
        // A reader has nothing to work out: every release says what it was made from.
        base: ancestry(releases, version)[0],
        areas: Object.fromEntries(Object.entries(shown).filter(([id]) => used.has(id))),
        changes: changes.map(compile),
      };
    })
    .sort((a, b) =>
      a.version === 'next' ? 1 : b.version === 'next' ? -1 : compareVersions(a.version, b.version),
    );
}
