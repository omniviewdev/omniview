import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash, generateKeyPairSync } from 'node:crypto';
import test from 'node:test';
import { buildManifest, signEnvelope } from '../updater/envelope.mjs';
import { featureCask } from './feature-cask.mjs';

const channel = 'feature-ui-next';
const version = `0.36.1-${channel}.10.1`;
const root = 'https://updates.omniview.dev';
const tap = `https://api.github.com/repos/omniviewdev/homebrew-tap/contents/Casks/omniview-${channel}.rb`;
const image = Buffer.from('signed disk image');
const digest = createHash('sha256').update(image).digest('hex');
const { privateKey, publicKey } = generateKeyPairSync('ed25519');
const seed = privateKey.export({ format: 'der', type: 'pkcs8' }).subarray(-32).toString('hex');
const publicKeys = JSON.stringify([
  publicKey.export({ format: 'der', type: 'spki' }).subarray(-32).toString('hex'),
]);
const entry = { channel, branch: 'feature/ui-next', desktopVersion: version, status: 'active' };
const filename = `Omniview_${version}_darwin_universal.dmg`;
const installer = {
  platform: 'darwin',
  kind: 'installer',
  arch: 'universal',
  filename,
  url: `${root}/releases/${channel}/${version}/${filename}`,
  sha256: digest,
  size: image.length,
};

function signed(overrides = {}) {
  const payload = buildManifest({
    channel,
    version,
    gitSha: 'b'.repeat(40),
    issuedAt: '2026-01-01T12:00:00Z',
    releaseUrl: '',
    artifacts: [{ platform: 'darwin', kind: 'update', arch: 'universal' }, installer],
    ...overrides,
  });
  return JSON.parse(signEnvelope(payload, [seed]));
}

// Exercise the same HTTPS requests as the job, without using the network or a real tap credential.
function fixture({
  entries = [entry],
  envelope = signed(),
  dmg = image,
  current,
  put,
  delays = [],
} = {}) {
  let downloads = 0;
  const writes = [];
  async function request(url, options) {
    assert.equal(options.redirect, 'error');
    if (url.startsWith(tap)) {
      if (options.method === 'PUT') {
        assert.equal(url, tap);
        assert.equal(options.headers.Authorization, 'Bearer tap-write');
        const body = JSON.parse(options.body);
        writes.push(body);
        return put ? put(body) : Response.json({}, { status: 201 });
      }
      assert.equal(url, `${tap}?ref=main`);
      const content = typeof current === 'function' ? current() : current;
      if (!content) return new Response(null, { status: 404 });
      return Response.json({
        type: 'file',
        sha: 'c'.repeat(40),
        encoding: 'base64',
        content: Buffer.from(content).toString('base64'),
      });
    }
    assert.equal(options.headers?.Authorization, undefined, 'tap credential on a public request');
    if (url === `${root}/channels/index.json`)
      return Response.json({
        schema: 'omniview-channel-index/v1',
        channels: typeof entries === 'function' ? entries() : entries,
      });
    if (url === `${root}/channels/${channel}.json?fresh`) return Response.json(envelope);
    assert.equal(url, installer.url);
    downloads++;
    return typeof dmg === 'function' ? dmg() : new Response(dmg);
  }
  const run = (action, options = {}) =>
    featureCask({
      action,
      channel,
      publicKeys,
      request,
      delays,
      token: action === 'publish' ? 'tap-write' : 'tap-read',
      ...options,
    });
  return { run, writes, downloads: () => downloads };
}

test('a release dispatch waits for its public version and accepts a newer release', async () => {
  const expected = { expectedChannel: channel, expectedVersion: version };
  const old = { ...entry, desktopVersion: `0.36.1-${channel}.9.1` };
  const responses = [[], [old], [entry]];
  const delayed = fixture({ entries: () => responses.shift(), delays: [0, 0] });
  assert.deepEqual(JSON.parse(await delayed.run('channels', expected)), [channel]);
  assert.equal(responses.length, 0);
  await assert.rejects(fixture({ entries: [old] }).run('channels', expected), /Waiting for/);
  for (const action of ['generate', 'publish']) {
    await assert.rejects(fixture({ entries: [old] }).run(action, expected), /Waiting for/);
  }
  await assert.rejects(fixture().run('channels', { expectedChannel: channel }), /version/);
  await assert.rejects(fixture().run('channels', { expectedVersion: version }), /channel/);
  const newer = fixture({ entries: [{ ...entry, desktopVersion: `0.36.1-${channel}.10.2` }] });
  assert.deepEqual(JSON.parse(await newer.run('channels', expected)), [channel]);
});

test('only active, built, exactly mapped feature channels are eligible', async () => {
  const entries = [
    entry,
    { ...entry, channel: 'feature-other', branch: 'feature/other', desktopVersion: '' },
    { ...entry, channel: 'feature-beta', branch: 'feature/beta', status: 'archived' },
  ];
  assert.deepEqual(JSON.parse(await fixture({ entries }).run('channels')), [channel]);
  for (const bad of [
    'stable',
    'nightly',
    'feature-x',
    'feature-../bad',
    'feature-a/b',
    'feature-ui-next\n',
  ]) {
    const f = fixture({ entries: [{ ...entry, channel: bad }] });
    await assert.rejects(f.run('generate', { channel: bad }), /channel/);
    assert.equal(f.downloads(), 0);
  }
  for (const invalid of [
    [entry, entry],
    [{ ...entry, branch: 'feature/other' }],
    [{ ...entry, status: 'archived' }],
    [{ ...entry, desktopVersion: '0.36.1-feature-other.10.1' }],
    [{ ...entry, desktopVersion: `0.36.1-${channel}.010.1` }],
  ]) {
    await assert.rejects(fixture({ entries: invalid }).run('generate'), /channel|version/);
  }
});

test('only the signed, active version for the exact product and channel can supply the universal installer', async () => {
  const original = signed();
  const wrongProduct = Buffer.from(
    JSON.stringify({ ...JSON.parse(Buffer.from(original.payload, 'base64')), product: 'other' }),
  );
  for (const envelope of [
    { ...original, payload: signed({ gitSha: 'a'.repeat(40) }).payload },
    { ...original, payload: original.payload + '!' },
    { ...original, signatures: [] },
    { ...original, signatures: [{ ...original.signatures[0], algorithm: 'other' }] },
    { ...original, signatures: [{ ...original.signatures[0], keyId: 'a'.repeat(16) }] },
    JSON.parse(signEnvelope(wrongProduct, [seed])),
    signed({ channel: 'feature-beta' }),
    signed({ version: `0.36.1-${channel}.9.1` }),
    signed({ artifacts: [installer, installer] }),
    signed({ artifacts: [] }),
    ...[
      { url: 'https://example.org/other.dmg' },
      { url: installer.url + '?mirror=1' },
      { kind: 'update' },
      { filename: 'unrelated.dmg' },
      { arch: 'arm64' },
      { size: 0 },
      { size: 2 ** 30 + 1 },
      { sha256: 'bad' },
    ].map((override) => signed({ artifacts: [{ ...installer, ...override }] })),
  ]) {
    const f = fixture({ envelope });
    await assert.rejects(f.run('generate'), /payload|signature|manifest|installer|version/);
    assert.equal(f.downloads(), 0);
    assert.deepEqual(f.writes, []);
  }
  await assert.rejects(
    fixture().run('generate', { publicKeys: JSON.stringify(['55'.repeat(32)]) }),
    /signature/,
  );
  await assert.rejects(fixture().run('generate', { publicKeys: '[]' }), /UPDATER_PUBLIC_KEYS/);
});

test('a truncated, oversized or same-size tampered DMG never generates a cask', async () => {
  for (const dmg of [
    image.subarray(1),
    Buffer.concat([image, image]),
    Buffer.alloc(image.length),
  ]) {
    await assert.rejects(fixture({ dmg }).run('generate'), /size|SHA-256/);
  }
});

test('retry transient CDN failure and generate valid Ruby without affecting stable or nightly installs', async () => {
  let attempt = 0;
  const f = fixture({
    delays: [0],
    dmg: () => (++attempt === 1 ? new Response(null, { status: 503 }) : new Response(image)),
  });
  const source = await f.run('generate');
  assert.equal(f.downloads(), 2);
  const syntax = spawnSync('ruby', ['-c'], { input: source, encoding: 'utf8' });
  assert.equal(syntax.status, 0, syntax.stderr);
  assert.ok(source.includes('cask "omniview-feature-ui-next" do'));
  assert.ok(source.includes(`  sha256 "${digest}"`));
  assert.ok(source.replaceAll('#{version}', version).includes(`  url "${installer.url}"`));
  assert.ok(source.includes('  app "Omniview.app", target: "Omniview (feature-ui-next).app"'));
  assert.ok(source.includes('  zap trash: "~/.omniview-feature-ui-next"'));
  assert.doesNotMatch(source, /\bbinary\b|~\/\.omniview"|\.omniview-nightly/);
  assert.deepEqual(f.writes, []);
  await f.run('publish', { source });
  assert.equal(f.writes.length, 1);
  assert.equal(f.writes[0].branch, 'main');
  assert.equal(f.writes[0].sha, undefined);
  assert.equal(Buffer.from(f.writes[0].content, 'base64').toString(), source);
});

test('publication rechecks signed bytes and refuses edits, rollback, digest reuse and unfamiliar tap policy', async () => {
  const source = await fixture().run('generate');
  const changed = source.replace(digest, 'f'.repeat(64));
  const f = fixture();
  await assert.rejects(f.run('publish', { source: changed }), /signed/);
  await assert.rejects(f.run('publish', { source: source + 'puts "extra"\n' }), /signed/);
  assert.deepEqual(f.writes, []);
  for (const current of [
    changed,
    source.replace(version, `0.36.1-${channel}.10.2`),
    source.replace(version, `0.36.2-${channel}.1.1`),
    source.replace(version, `0.36.1-${channel}.9007199254740993.1`),
    source.replace(':ventura', ':sonoma'),
  ]) {
    const g = fixture({ current });
    await assert.rejects(g.run('publish', { source }), /digest|older|layout/);
    assert.deepEqual(g.writes, []);
  }
  const same = fixture({ current: source });
  assert.equal(await same.run('generate'), '');
  await same.run('publish', { source });
  assert.equal(same.downloads(), 0);
  assert.deepEqual(same.writes, []);
});

test('advance numerically using the previous blob SHA; a concurrent newer release wins the retry', async () => {
  const source = await fixture().run('generate');
  let current = source.replace(version, `0.36.1-${channel}.9.20`);
  const f = fixture({
    current: () => current,
    delays: [0],
    put: () => {
      current = source.replace(version, `0.36.1-${channel}.11.1`);
      return new Response(null, { status: 409 });
    },
  });
  await assert.rejects(f.run('publish', { source }), /older/);
  assert.equal(f.writes.length, 1);
  assert.equal(f.writes[0].sha, 'c'.repeat(40));
});

test('a successful write with a lost response does not create a second commit', async () => {
  const source = await fixture().run('generate');
  let current;
  const f = fixture({
    current: () => current,
    delays: [0],
    put: () => {
      current = source;
      return new Response(null, { status: 502 });
    },
  });
  await f.run('publish', { source });
  assert.equal(f.writes.length, 1);
});
