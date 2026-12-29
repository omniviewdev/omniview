// The release notes of the newest stable releases for the apps that are not updated yet: one signed document, and the pictures that it names. An update never waits for it, and it can be sent again when a
// note is corrected.
//
//   node build/updater/publish-notes.mjs            signs and sends
//   node build/updater/publish-notes.mjs --check    says what would be sent
//   node build/updater/publish-notes.mjs --replace  does not read what is published: only where no key of today signed it
//
// A patch comes from the branch of its minor release, whose tree does not know the newer ones. So what is published is read first, and each release is told by whoever has the higher revision of it.
import { createHash } from 'node:crypto';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { isDeepStrictEqual } from 'node:util';

import { documents } from '../../packages/omniviewdev-vite-plugin/changes/document.mjs';
import { compareVersions } from '../../packages/omniviewdev-vite-plugin/changes/notes.mjs';
import { openEnvelope, signEnvelope } from './envelope.mjs';

export const NOTES_SCHEMA = 'omniview-release-notes/v1';
/** Whoever skipped more releases than this reads of the newest ones. */
const RELEASES = 12;
const MAX_ENVELOPE = 1024 * 1024;
/** The words wait this long for all the pictures together, however slow the service is. */
const PICTURES_MS = 120_000;

/** What the apps read (internal/updater/notes.go). `issuedAt`, which lets the service refuse an older one, is written when it is sent. */
export function notesPayload(dir) {
  // What waits is not sent, so a wrong file there must not keep the releases back.
  const releases = documents(dir, {
    leftOut: ({ where, text }) => console.warn(`${where}: ${text}`),
  })
    // What waits is no release, and a candidate is not offered on this channel.
    .filter(({ version }) => version !== 'next' && !version.includes('-'))
    .slice(-RELEASES);
  if (releases.length === 0) throw new Error(`${dir} has no release`);
  return { schema: NOTES_SCHEMA, product: 'omniview', channel: 'stable', releases };
}

/** The releases of both, the newest of them. For one that both have, the higher revision counts. Where they are the same, the release that `out` names is told as its tag has it, and every other one stays as it was sent: a branch can still have an older copy. */
export function merged(own, published, out) {
  const all = new Map(own.map((release) => [release.version, release]));
  for (const release of published) {
    const here = all.get(release.version);
    const ahead = (release.revision ?? 1) - (here?.revision ?? 1);
    if (here === undefined || ahead > 0 || (ahead === 0 && release.version !== out))
      all.set(release.version, release);
  }
  return [...all.values()].sort((a, b) => compareVersions(a.version, b.version)).slice(-RELEASES);
}

/** The releases whose words in this tree are not what is sent, although nobody said that they are corrected. */
export const unsaid = (own, sent) =>
  own
    .filter((release) => {
      const other = sent.find(({ version }) => version === release.version);
      return (
        other !== undefined &&
        (other.revision ?? 1) === (release.revision ?? 1) &&
        !isDeepStrictEqual(JSON.parse(JSON.stringify(release)), JSON.parse(JSON.stringify(other)))
      );
    })
    .map(({ version }) => version);

/** The pictures of the tree by their hashes, as the change files name them. */
export function picturesUnder(root) {
  const found = new Map();
  if (!existsSync(root)) return found;
  for (const entry of readdirSync(root, { recursive: true, withFileTypes: true }))
    if (entry.isFile() && entry.name.endsWith('.webp')) {
      const bytes = readFileSync(join(entry.parentPath, entry.name));
      found.set(createHash('sha256').update(bytes).digest('hex'), bytes);
    }
  return found;
}

export const picturesOf = ({ releases }) => [
  ...new Set(
    releases.flatMap(({ changes }) => changes.flatMap(({ media }) => media?.sha256 ?? [])),
  ),
];

class Refused extends Error {
  constructor(message, status) {
    super(message);
    this.status = status;
  }
}

async function published(url, token, keys) {
  const response = await fetch(url, {
    headers: { Authorization: `Bearer ${token}` },
    signal: AbortSignal.timeout(30_000),
  });
  const raw = await response.text();
  // None yet, or a service that is older than the notes.
  if (response.status === 404 || response.status === 405)
    return { releases: [], issuedAt: 0, condition: { 'If-None-Match': '*' } };
  if (!response.ok)
    throw new Error(`the published notes could not be read: HTTP ${response.status}`);
  const etag = response.headers.get('etag');
  // Without it two runs could write over each other, unseen.
  if (etag === null)
    throw new Error(
      'the update service did not say which notes it has (no ETag), so none were sent',
    );
  try {
    const { releases, issuedAt } = JSON.parse(openEnvelope(raw, keys));
    return { releases, issuedAt: Date.parse(issuedAt) || 0, condition: { 'If-Match': etag } };
  } catch (error) {
    throw new Error(
      `the published notes were not signed with these keys (${error.message}). If all signing keys were changed, run this with --replace`,
    );
  }
}

async function send(url, token, method, body, headers) {
  const response = await fetch(url, {
    method,
    headers: { Authorization: `Bearer ${token}`, ...headers },
    body,
    signal: AbortSignal.timeout(30_000),
  });
  const said = await response.text();
  if (!response.ok && response.status !== 404)
    throw new Refused(
      `${method} ${new URL(url).pathname} returned HTTP ${response.status}: ${said.slice(0, 300)}`,
      response.status,
    );
  return response.ok;
}

async function sendPictures({ payload, pictures, service, token, log, wait }) {
  const until = Date.now() + wait;
  for (const hash of picturesOf(payload)) {
    const url = `${service}/v1/publish/media/${hash}.webp`;
    const bytes = pictures.get(hash);
    // Without its picture a change is still told: the app draws what the picture shows, in words.
    try {
      if (Date.now() >= until) throw new Error('the pictures before it took too long');
      if (await send(url, token, 'GET')) continue;
      if (bytes === undefined) log(`::warning::No file for the picture ${hash.slice(0, 12)}`);
      else if (!(await send(url, token, 'PUT', bytes, { 'Content-Type': 'image/webp' })))
        throw new Error('this update service takes no pictures yet');
    } catch (error) {
      log(`::warning::The picture ${hash.slice(0, 12)} was not sent: ${error.message}`);
    }
  }
}

export async function publishNotes({
  payload,
  pictures,
  keys,
  service,
  token,
  replace = false,
  out,
  log = console.log,
  wait = PICTURES_MS,
}) {
  const url = `${service}/v1/publish/notes/${payload.channel}`;
  await sendPictures({ payload, pictures, service, token, log, wait });
  // Another run can send notes between the reading and the sending. The service refuses these then, and they are made again.
  for (let left = 2; ; left -= 1) {
    const there = replace
      ? { releases: [], issuedAt: 0, condition: {} }
      : await published(url, token, keys);
    const whole = {
      ...payload,
      // Later than the published ones also where the clock of the run that sent them was ahead of this one.
      issuedAt: new Date(Math.max(Date.now(), there.issuedAt + 1)).toISOString(),
      releases: merged(payload.releases, there.releases, out),
    };
    const envelope = signEnvelope(Buffer.from(JSON.stringify(whole)), keys);
    if (envelope.length > MAX_ENVELOPE) throw new Error('the notes exceed 1 MiB');
    try {
      const headers = { 'Content-Type': 'application/json', ...there.condition };
      if (!(await send(url, token, 'PUT', envelope, headers)))
        throw new Error('this update service takes no release notes yet');
      for (const version of unsaid(payload.releases, whole.releases))
        log(
          `::warning::${version} was sent before with other words, and keeps them. To correct them, raise "revision" in .changes/${version}/release.json, or run this on the tag v${version}`,
        );
      log(`Sent the notes of ${whole.releases.map(({ version }) => version).join(', ')}`);
      return;
    } catch (error) {
      if (error.status !== 409 || left === 0) throw error;
    }
  }
}

async function main() {
  const root = join(dirname(fileURLToPath(import.meta.url)), '../..');
  const payload = notesPayload(join(root, '.changes'));
  const pictures = picturesUnder(join(root, '.github/release-notes'));
  if (process.argv[2] === '--check') {
    const named = picturesOf(payload);
    console.log(
      `${payload.releases.map(({ version }) => version).join(', ')}: ${Buffer.byteLength(JSON.stringify(payload))} bytes, ${named.length} pictures, ${named.filter((hash) => !pictures.has(hash)).length} of them not here`,
    );
    return;
  }
  const {
    UPDATE_SERVICE_URL: service,
    UPDATE_SERVICE_PUBLISH_TOKEN: token,
    UPDATER_SIGNING_KEYS: keys,
  } = process.env;
  if (!service || !token || !keys)
    throw new Error(
      'UPDATE_SERVICE_URL, UPDATE_SERVICE_PUBLISH_TOKEN and UPDATER_SIGNING_KEYS are required',
    );
  let seeds;
  try {
    seeds = JSON.parse(keys);
  } catch {
    // The error of the parser quotes what it read.
    throw new Error('UPDATER_SIGNING_KEYS is no JSON');
  }
  await publishNotes({
    payload,
    pictures,
    replace: process.argv[2] === '--replace',
    // The release workflow runs for the tag.
    out: process.env.GITHUB_REF_NAME?.replace(/^v/, ''),
    keys: seeds,
    service: service.replace(/\/$/, ''),
    token,
  });
}

if (process.argv[1] === fileURLToPath(import.meta.url))
  main().catch((error) => {
    console.error(error.message);
    process.exitCode = 1;
  });
