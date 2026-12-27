// Signs the build credential of one official desktop build. The ingest gateway
// (omniviewdev/telemetry-ingest-transport-service, internal/buildcred) checks it when an install registers.
// The credential is public once the build is; only the signing key is a secret.
import { createPrivateKey, sign } from 'node:crypto';
import { fileURLToPath } from 'node:url';

const DAY = 24 * 60 * 60;
// Installs update themselves, but a stable build is never removed from the feed. Two years covers a build that is
// left alone for a long time. After that the install still works; only its telemetry gets the limits of an unknown build.
export const LIFETIME_DAYS = 730;
const PKCS8_ED25519 = Buffer.from('302e020100300506032b657004220420', 'hex');

export function signCredential({ seed, version, channel, buildID, now = Date.now() }) {
  if (!/^[0-9a-f]{64}$/.test(seed ?? '')) throw new Error('INGEST_BUILD_CREDENTIAL_KEY must be a lowercase 64-hex Ed25519 seed');
  if (!/^[0-9A-Za-z][0-9A-Za-z.+-]{0,127}$/.test(version ?? '')) throw new Error('invalid build version');
  if (!/^[a-z][a-z0-9-]{0,63}$/.test(channel ?? '')) throw new Error('invalid build channel');
  if (!/^[0-9a-z][0-9a-z-]{0,39}$/.test(buildID ?? '')) throw new Error('invalid build ID');
  const claims = { version, channel, build_id: buildID, exp: Math.floor(now / 1000) + LIFETIME_DAYS * DAY };
  const signed = `v1.${Buffer.from(JSON.stringify(claims)).toString('base64url')}`;
  const key = createPrivateKey({ key: Buffer.concat([PKCS8_ED25519, Buffer.from(seed, 'hex')]), format: 'der', type: 'pkcs8' });
  return `${signed}.${sign(null, Buffer.from(`omniview-build-credential/${signed}`), key).toString('base64url')}`;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const { INGEST_BUILD_CREDENTIAL_KEY: seed, BUILD_VERSION: version, CHANNEL: channel, BUILD_ID: buildID } = process.env;
  try { console.log(signCredential({ seed, version, channel, buildID })); }
  catch (error) { console.error(error.message); process.exitCode = 1; }
}
