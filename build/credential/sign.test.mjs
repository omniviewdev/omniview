import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { signCredential } from './sign.mjs';

const script = fileURLToPath(new URL('./sign.mjs', import.meta.url));
const seed = '01'.repeat(32);
const publicKey = '8a88e3dd7409f195fd52db2d3cba5d72ca6709bf1d94121bf3748801b40f6f5c';
const build = {
  seed,
  publicKey,
  version: '1.8.2-feature.3+abc',
  channel: 'feature-ui-next',
  buildID: '20512345678-1',
  now: Date.UTC(2026, 11, 27),
};

// The gateway's test (internal/buildcred/buildcred_test.go in omniviewdev/telemetry-ingest-transport-service) verifies this same text.
test('the credential is what the gateway verifies', () => {
  assert.equal(
    signCredential(build),
    'v1.eyJ2ZXJzaW9uIjoiMS44LjItZmVhdHVyZS4zK2FiYyIsImNoYW5uZWwiOiJmZWF0dXJlLXVpLW5leHQiLCJidWlsZF9pZCI6IjIwNTEyMzQ1Njc4LTEiLCJleHAiOjE4NjE0MDE2MDB9.0ig291z8XQCBBB5HgIUUe3ySGevBpY-mDIjJqIuE_1Ft1FDgWe64MXcW3apsv-j2NxwL9Q-3SBl59tVZ71uMDA',
  );
});

test('a bad input fails and never shows the key', () => {
  for (const change of [
    { seed: undefined },
    { seed: seed.toUpperCase().replace('0', 'G') },
    { version: '1 2' },
    { channel: '' },
    { buildID: 'a|b' },
    { publicKey: 'ab'.repeat(32) },
    { publicKey: undefined },
  ]) {
    assert.throws(
      () => signCredential({ ...build, ...change }),
      (error) => !error.message.includes(change.seed ?? seed),
    );
  }
  const env = {
    ...process.env,
    INGEST_BUILD_CREDENTIAL_KEY: `${seed}x`,
    INGEST_BUILD_CREDENTIAL_PUBLIC_KEY: publicKey,
    BUILD_VERSION: '1.0.0',
    CHANNEL: 'stable',
    BUILD_ID: '1-1',
  };
  assert.throws(
    () => execFileSync(process.execPath, [script], { env, stdio: 'pipe' }),
    (error) => error.status === 1 && !String(error.stderr).includes(seed),
  );
});
