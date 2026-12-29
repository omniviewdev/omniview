import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { createServer } from 'node:http';
import { dirname, join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

import { signEnvelope } from './envelope.mjs';
import {
  merged,
  notesPayload,
  picturesOf,
  picturesUnder,
  publishNotes,
  unsaid,
} from './publish-notes.mjs';

const root = join(dirname(fileURLToPath(import.meta.url)), '../..');
const keys = ['00'.repeat(32)];

/** An update service that keeps what it is sent. `knows` says whether it has the two endpoints, `refuse` gives the status of a request that it does not take. */
async function service(t, knows = true, refuse = () => undefined) {
  const kept = new Map();
  const server = createServer(async (request, response) => {
    const chunks = [];
    for await (const chunk of request) chunks.push(chunk);
    assert.equal(request.headers.authorization, 'Bearer secret');
    const refused = refuse(request);
    if (refused !== undefined) {
      response.writeHead(refused).end('refused');
      return;
    }
    const tag = (at) => `"${createHash('sha256').update(kept.get(at)).digest('hex')}"`;
    if (request.method === 'PUT' && knows) {
      const { 'if-match': from, 'if-none-match': none } = request.headers;
      const isThere = kept.has(request.url);
      if ((none === '*' && isThere) || (from !== undefined && from !== tag(request.url))) {
        response.writeHead(409).end('crossed');
        return;
      }
      kept.set(request.url, Buffer.concat(chunks));
    }
    if (kept.has(request.url)) response.writeHead(200, { ETag: tag(request.url) });
    else response.writeHead(404);
    response.end(kept.get(request.url));
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  return { url: `http://127.0.0.1:${server.address().port}`, kept };
}

test('the notes of this repository are sent with the pictures that they name, each picture once', async (t) => {
  const { url, kept } = await service(t);
  const payload = notesPayload(join(root, '.changes'));
  assert.ok(payload.releases.every(({ version }) => version !== 'next'));
  const pictures = picturesUnder(join(root, '.github/release-notes'));
  const said = [];
  const send = () =>
    publishNotes({
      payload,
      pictures,
      keys,
      service: url,
      token: 'secret',
      log: (line) => said.push(line),
    });
  await send();
  for (const hash of picturesOf(payload)) {
    const bytes = kept.get(`/v1/publish/media/${hash}.webp`);
    assert.equal(createHash('sha256').update(bytes).digest('hex'), hash);
  }
  const envelope = JSON.parse(kept.get('/v1/publish/notes/stable'));
  assert.equal(envelope.signatures.length, 1);
  const { issuedAt, ...sent } = JSON.parse(Buffer.from(envelope.payload, 'base64'));
  assert.ok(Math.abs(Date.now() - Date.parse(issuedAt)) < 60_000);
  assert.deepEqual(sent, JSON.parse(JSON.stringify(payload)));
  assert.equal(said.length, 1);

  const size = kept.size;
  pictures.clear();
  await send();
  assert.equal(kept.size, size);
});

test('a picture that is nowhere is said, and the notes still go', async (t) => {
  const { url, kept } = await service(t);
  const said = [];
  const releases = [{ version: '0.38.0', changes: [{ media: { sha256: 'a'.repeat(64) } }, {}] }];
  await publishNotes({
    payload: { channel: 'stable', releases },
    pictures: new Map(),
    keys,
    service: url,
    token: 'secret',
    log: (line) => said.push(line),
  });
  assert.match(said[0], /No file for the picture aaaaaaaaaaaa/);
  assert.ok(kept.has('/v1/publish/notes/stable'));
});

test('a service without the endpoints is named', async (t) => {
  const { url } = await service(t, false);
  await assert.rejects(
    publishNotes({
      payload: { channel: 'stable', releases: [{ version: '0.38.0', changes: [] }] },
      pictures: new Map(),
      keys,
      service: url,
      token: 'secret',
    }),
    /takes no release notes yet/,
  );
});

const NOTES = '/v1/publish/notes/stable';
const told = (version, revision, title) => ({ version, revision, changes: [], title });
const sentBy = (kept) =>
  JSON.parse(Buffer.from(JSON.parse(kept.get(NOTES)).payload, 'base64')).releases;
const send = (url, releases, more = {}) =>
  publishNotes({
    payload: { channel: 'stable', releases },
    pictures: new Map(),
    keys,
    service: url,
    token: 'secret',
    log: () => undefined,
    ...more,
  });

test('a patch from an older branch keeps the newer releases, and the higher revision of each counts', async (t) => {
  const { url, kept } = await service(t);
  await send(url, [told('0.38.0', 2, 'corrected'), told('0.39.0', 1, 'main')]);
  await send(url, [told('0.38.0', 1, 'as it was'), told('0.38.1', 1, 'patch')]);
  assert.deepEqual(
    sentBy(kept).map(({ version, title }) => `${version} ${title}`),
    ['0.38.0 corrected', '0.38.1 patch', '0.39.0 main'],
  );
  await send(url, [told('0.38.1', 1, 'this tree')], { out: '0.38.1' });
  assert.equal(sentBy(kept)[1].title, 'this tree');
  await send(url, [told('0.38.1', 1, 'alone')], { replace: true });
  assert.equal(sentBy(kept).length, 1);
});

test('the newest twelve are sent', () => {
  const all = Array.from({ length: 14 }, (_, i) => told(`0.${i + 30}.0`, 1));
  const versions = merged(all.slice(0, 7), all.slice(7)).map(({ version }) => version);
  assert.deepEqual([versions.length, versions[0], versions.at(-1)], [12, '0.32.0', '0.43.0']);
});

test('what somebody else signed is not taken over', async (t) => {
  const { url, kept } = await service(t);
  const stranger = Buffer.from(JSON.stringify({ releases: [told('9.9.9', 1)] }));
  kept.set(NOTES, signEnvelope(stranger, ['11'.repeat(32)]));
  await assert.rejects(send(url, [told('0.38.0', 1)]), /none of these keys signed.*--replace/);
  assert.equal(sentBy(kept)[0].version, '9.9.9');
});

test('notes that crossed those of another run are made again, and not for ever', async (t) => {
  let crossed = 2;
  const { url, kept } = await service(t, true, ({ method }) => {
    if (method !== 'PUT' || crossed === 0) return undefined;
    crossed -= 1;
    return 409;
  });
  await send(url, [told('0.38.0', 1)]);
  assert.ok(kept.has(NOTES));
  crossed = 9;
  await assert.rejects(send(url, [told('0.38.0', 1)]), /HTTP 409/);
  assert.equal(crossed, 6);
});

test('notes that cannot be read are not written over', async (t) => {
  const { url, kept } = await service(t, true, ({ method, url: at }) =>
    method === 'GET' && at === NOTES ? 502 : undefined,
  );
  await assert.rejects(send(url, [told('0.38.0', 1)]), /could not be read: HTTP 502/);
  assert.ok(!kept.has(NOTES));
});

test('a picture that cannot be sent holds up no words', async (t) => {
  const { url, kept } = await service(t, true, ({ url: at }) =>
    at.includes('/media/') ? 500 : undefined,
  );
  const said = [];
  const hash = 'a'.repeat(64);
  const release = { ...told('0.38.0', 1), changes: [{ media: { sha256: hash } }] };
  await send(url, [release], { pictures: new Map([[hash, 'x']]), log: (line) => said.push(line) });
  assert.match(said[0], /::warning::The picture aaaaaaaaaaaa was not sent/);
  assert.ok(kept.has(NOTES));
});

test('two runs that read the same notes both end up in them', async (t) => {
  let reads = 0;
  let open;
  const both = new Promise((resolve) => (open = resolve));
  const { url, kept } = await service(t);
  await send(url, [told('0.38.0', 1)]);
  const real = globalThis.fetch;
  t.after(() => (globalThis.fetch = real));
  globalThis.fetch = async (at, options) => {
    const answer = await real(at, options);
    if (options.method === undefined && (reads += 1) <= 2) {
      if (reads === 2) open();
      await both;
    }
    return answer;
  };
  await Promise.all([
    send(url, [told('0.38.0', 1), told('0.38.1', 1)]),
    send(url, [told('0.38.0', 1), told('0.39.0', 1)]),
  ]);
  assert.deepEqual(
    sentBy(kept).map(({ version }) => version),
    ['0.38.0', '0.38.1', '0.39.0'],
  );
});

test('a run whose clock is behind the last one still sends newer notes', async (t) => {
  const { url, kept } = await service(t);
  const ahead = new Date(Date.now() + 9 * 60_000).toISOString();
  const before = { issuedAt: ahead, releases: [told('0.38.0', 1)] };
  kept.set(NOTES, signEnvelope(Buffer.from(JSON.stringify(before)), keys));
  await send(url, [told('0.38.1', 1)]);
  const { issuedAt } = JSON.parse(Buffer.from(JSON.parse(kept.get(NOTES)).payload, 'base64'));
  assert.ok(Date.parse(issuedAt) > Date.parse(ahead));
});

test('nothing is written over where the service does not say what it has', async (t) => {
  let sent = 0;
  const server = createServer((request, response) => {
    if (request.method === 'PUT') sent += 1;
    response.writeHead(200).end(signEnvelope(Buffer.from('{"releases":[]}'), keys));
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  const payload = { ...notesPayload(join(root, '.changes')), releases: [] };
  await assert.rejects(
    publishNotes({
      payload,
      pictures: new Map(),
      keys,
      service: `http://127.0.0.1:${server.address().port}`,
      token: 'secret',
      log: () => {},
    }),
    /no ETag/,
  );
  assert.equal(sent, 0);
});

test('a copy that a branch kept since before the release does not take its place, and the tag does', () => {
  const [old, out] = ['early', 'out'].map((headline) => ({ ...told('0.38.0', 1), headline }));
  assert.equal(merged([old], [out], 'main')[0].headline, 'out');
  assert.equal(merged([out], [old], '0.38.0')[0].headline, 'out');
  assert.equal(merged([{ ...old, revision: 2 }], [out], 'main')[0].headline, 'early');
  assert.deepEqual(unsaid([old], merged([old], [out], 'main')), ['0.38.0']);
  assert.deepEqual(unsaid([{ ...out, why: undefined }], [out]), []);
  assert.deepEqual(unsaid([{ ...old, revision: 2 }], [{ ...old, revision: 2 }]), []);
});

test('pictures that take too long do not hold up the words', async (t) => {
  const { url, kept } = await service(t);
  const hashes = ['a', 'b'].map((one) => one.repeat(64));
  const release = {
    ...told('0.38.0', 1),
    changes: hashes.map((sha256) => ({ media: { sha256 } })),
  };
  const said = [];
  const payload = { ...notesPayload(join(root, '.changes')), releases: [release] };
  const pictures = new Map(hashes.map((hash) => [hash, Buffer.from('x')]));
  const log = (line) => said.push(line);
  await publishNotes({ payload, pictures, keys, service: url, token: 'secret', log, wait: 0 });
  assert.equal(said.filter((line) => /took too long/.test(line)).length, 2);
  assert.equal(sentBy(kept)[0].version, '0.38.0');
});
