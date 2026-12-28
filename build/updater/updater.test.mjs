import test from 'node:test';
import assert from 'node:assert/strict';
import { createPrivateKey, createPublicKey, verify } from 'node:crypto';
import { buildManifest, keyIdForPublicKey, parseBuildOverrides, signEnvelope } from './envelope.mjs';
import { publicKeysCSV } from './public-keys.mjs';

const seed = '000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f';
const publicKey = createPublicKey(createPrivateKey({ key: Buffer.from(`302e020100300506032b657004220420${seed}`, 'hex'), format: 'der', type: 'pkcs8' }));

test('cross-language signing vector', () => {
  const payload = Buffer.from('{"schema":"omniview-update-manifest/v1","product":"omniview","channel":"nightly","version":"0.0.0-nightly.20261112.1.1","artifacts":[]}');
  const envelope = JSON.parse(signEnvelope(payload, [seed]));
  assert.equal(keyIdForPublicKey(publicKey.export({ format: 'der', type: 'spki' }).subarray(-32)), '56475aa75463474c');
  assert.deepEqual(envelope.signatures, [{ keyId: '56475aa75463474c', algorithm: 'ed25519', signature: 'tbxUPKBag/bumf/HzNRVzUgoOgUTL2AtTfylGBAV8vowq+qWFgHYC5vwH2iLTRQejzliGakO4yk7HwM2OOnsCg==' }]);
  assert.deepEqual(Buffer.from(envelope.payload, 'base64'), payload);
});

test('build overrides name one feature head per component', () => {
  const sdk = { branch: 'feature/events', sha: 'b'.repeat(40) };
  assert.deepEqual(parseBuildOverrides('', 'nightly'), {});
  assert.deepEqual(parseBuildOverrides(JSON.stringify({ sdk }), 'feature-ui-next'), { sdk });
  for (const channel of ['stable', 'nightly']) assert.throws(() => parseBuildOverrides(JSON.stringify({ sdk }), channel), /invalid build override/);
  for (const invalid of [{ ide: sdk }, { sdk: { ...sdk, sha: 'main' } }, { sdk: { ...sdk, branch: 'feature/../bad' } }, { sdk: { ...sdk, url: 'other' } }, [], null]) {
    assert.throws(() => parseBuildOverrides(JSON.stringify(invalid), 'feature-work'), /invalid build override/);
  }
});

test('manifest envelope round trip and key validation', () => {
  const payload = buildManifest({ channel: 'stable', version: '1.4.0', gitSha: 'a'.repeat(40), issuedAt: '2026-11-12T00:00:00Z', releaseUrl: 'https://example.com', artifacts: [] });
  const envelope = JSON.parse(signEnvelope(payload, [seed]));
  assert.equal(envelope.schema, 'omniview-update-envelope/v1');
  assert.deepEqual(Buffer.from(envelope.payload, 'base64'), payload);
  assert.equal(JSON.parse(payload).notes, '');
  assert.ok(verify(null, payload, publicKey, Buffer.from(envelope.signatures[0].signature, 'base64')));
  assert.throws(() => signEnvelope(payload, []));
  assert.throws(() => signEnvelope(payload, [seed, seed]));
  assert.throws(() => signEnvelope(payload, ['invalid']));
});

test('public key configuration requires a non-empty array of lowercase keys', () => {
  const key = 'ab'.repeat(32);
  assert.equal(publicKeysCSV(JSON.stringify([key, '01'.repeat(32)])), `${key},${'01'.repeat(32)}`);
  for (const value of ['', '[]', '{}', 'null', '[""]', '["AB"]', JSON.stringify([key.toUpperCase()]), JSON.stringify([key, 42])]) {
    assert.throws(() => publicKeysCSV(value), /UPDATER_PUBLIC_KEYS/);
  }
});
