import { createHash, createPrivateKey, createPublicKey, sign, verify } from 'node:crypto';

const PKCS8_PREFIX = Buffer.from('302e020100300506032b657004220420', 'hex');

export function keyIdForPublicKey(raw32) {
  if (!Buffer.isBuffer(raw32) || raw32.length !== 32)
    throw new Error('public key must be 32 bytes');
  return createHash('sha256').update(raw32).digest('hex').slice(0, 16);
}

export function signEnvelope(manifestBytes, seedsHex) {
  if (!Buffer.isBuffer(manifestBytes)) throw new Error('manifest must be a Buffer');
  if (!Array.isArray(seedsHex) || seedsHex.length === 0)
    throw new Error('signing keys must be a non-empty array');
  const seen = new Set();
  const signatures = seedsHex.map((seed) => {
    if (typeof seed !== 'string' || !/^[0-9a-f]{64}$/.test(seed))
      throw new Error('signing seed must be 64 lowercase hex characters');
    const key = createPrivateKey({
      key: Buffer.concat([PKCS8_PREFIX, Buffer.from(seed, 'hex')]),
      format: 'der',
      type: 'pkcs8',
    });
    const publicKey = createPublicKey(key).export({ format: 'der', type: 'spki' }).subarray(-32);
    const keyId = keyIdForPublicKey(publicKey);
    if (seen.has(keyId)) throw new Error(`duplicate signing key ID: ${keyId}`);
    seen.add(keyId);
    return {
      keyId,
      algorithm: 'ed25519',
      signature: sign(null, manifestBytes, key).toString('base64'),
    };
  });
  return Buffer.from(
    JSON.stringify({
      schema: 'omniview-update-envelope/v1',
      payload: manifestBytes.toString('base64'),
      signatures,
    }),
  );
}

/** What an envelope holds, if one of these keys signed it. */
export function openEnvelope(raw, seedsHex) {
  const { payload, signatures = [] } = JSON.parse(raw);
  const bytes = Buffer.from(payload, 'base64');
  const signed = seedsHex.some((seed) => {
    const key = createPublicKey(
      createPrivateKey({
        key: Buffer.concat([PKCS8_PREFIX, Buffer.from(seed, 'hex')]),
        format: 'der',
        type: 'pkcs8',
      }),
    );
    return signatures.some(({ signature }) =>
      verify(null, bytes, key, Buffer.from(String(signature), 'base64')),
    );
  });
  if (!signed) throw new Error('none of these keys signed the envelope');
  return bytes;
}

export function parseBuildOverrides(raw, channel) {
  if (raw === undefined || raw === '') return {};
  const overrides = JSON.parse(raw);
  if (!overrides || Array.isArray(overrides) || typeof overrides !== 'object')
    throw new Error('invalid build overrides');
  for (const [component, ref] of Object.entries(overrides)) {
    if (
      !/^feature-[a-z][a-z0-9-]{0,30}[a-z0-9]$/.test(channel) ||
      component !== 'sdk' ||
      !ref ||
      Object.keys(ref).length !== 2 ||
      typeof ref.branch !== 'string' ||
      !/^feature\/[a-z][a-z0-9-]{0,30}[a-z0-9]$/.test(ref.branch) ||
      typeof ref.sha !== 'string' ||
      !/^[a-f0-9]{40}$/.test(ref.sha)
    ) {
      throw new Error('invalid build override for channel');
    }
  }
  return overrides;
}

export function buildManifest({
  channel,
  version,
  gitSha,
  issuedAt,
  releaseUrl,
  artifacts,
  composition,
  changes,
}) {
  return Buffer.from(
    JSON.stringify({
      schema: 'omniview-update-manifest/v1',
      product: 'omniview',
      channel,
      version,
      gitSha,
      issuedAt,
      notes: '',
      releaseUrl,
      artifacts,
      composition,
      changes,
    }),
  );
}
