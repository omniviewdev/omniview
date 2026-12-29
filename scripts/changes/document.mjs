// A release as data: what the change files of one version say, compiled into one document. The window, the update service, the plugins and the notes on GitHub are all drawn from it, so nothing is written twice.
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

import { ancestry, compareVersions, load, MEDIA } from './notes.mjs';

/** A reader takes a document whose major version it knows, and leaves out what it does not know in it. */
export const SCHEMA = 'omniview.release/v1';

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
export function documents(dir) {
  const { areas, releases, problems } = load(dir);
  if (problems.length > 0)
    throw new Error(problems.map(({ where, text }) => `${where}: ${text}`).join('\n'));
  const shown = Object.fromEntries(
    Object.entries(areas).map(([id, { label, icon }]) => [id, { label, icon }]),
  );
  return releases
    .map(({ version, changes }) => {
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
