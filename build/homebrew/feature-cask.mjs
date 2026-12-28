import { createHash, createPublicKey, verify } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { setTimeout as sleep } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { keyIdForPublicKey } from '../updater/envelope.mjs';
import { publicKeysCSV } from '../updater/public-keys.mjs';

const updates = 'https://updates.omniview.dev';
const tap = 'https://api.github.com/repos/omniviewdev/homebrew-tap/contents/Casks';
const feature = /^feature-([a-z][a-z0-9-]{0,30}[a-z0-9])$/;
const number = '(0|[1-9][0-9]*)';
const utf8 = new TextDecoder('utf-8', { fatal: true });
class Retryable extends Error {}

// Every component that varies within a channel is numeric, including run and attempt.
function versionParts(channel, version) {
  const pattern = new RegExp(
    `^${number}\\.${number}\\.${number}-${channel}\\.${number}\\.${number}$`,
  );
  const match = typeof version === 'string' && pattern.exec(version);
  if (!match) throw new Error('Invalid feature channel version');
  return match.slice(1).map(BigInt);
}

function activeChannels(index) {
  if (index.schema !== 'omniview-channel-index/v1' || !Array.isArray(index.channels))
    throw new Error('Invalid channel index');
  const active = new Map();
  const seen = new Set();
  for (const { channel, branch, status, desktopVersion } of index.channels) {
    const slug = typeof channel === 'string' && feature.exec(channel)?.[1];
    if (!slug || branch !== `feature/${slug}` || seen.has(channel))
      throw new Error('Invalid or duplicate feature channel');
    seen.add(channel);
    if (status !== 'active' || !desktopVersion) continue;
    versionParts(channel, desktopVersion);
    active.set(channel, desktopVersion);
  }
  return active;
}

// A ready release may not have reached every CDN edge yet. Check discovery
// and the runner that actually compares the tap, not just the first index.
function requirePublished(active, channel, version) {
  if (!feature.test(channel)) throw new Error('Invalid expected feature channel');
  const minimum = versionParts(channel, version);
  const current = active.get(channel);
  if (current) {
    const actual = versionParts(channel, current);
    const difference = actual.findIndex((part, i) => part !== minimum[i]);
    if (difference < 0 || actual[difference] > minimum[difference]) return;
  }
  throw new Retryable(`Waiting for ${version} in the public channel index`);
}

function decode(value) {
  if (typeof value !== 'string') throw new Error('Invalid base64 payload or signature');
  const bytes = Buffer.from(value, 'base64');
  if (bytes.toString('base64') !== value) throw new Error('Invalid base64 payload or signature');
  return bytes;
}

function signedInstaller(envelope, publicKeys, channel, version) {
  if (envelope.schema !== 'omniview-update-envelope/v1' || !Array.isArray(envelope.signatures))
    throw new Error('Invalid update envelope');
  const payload = decode(envelope.payload);
  // Match the desktop updater: at least one trusted Ed25519 key must verify the exact payload bytes.
  const trusted = publicKeysCSV(publicKeys)
    .split(',')
    .some((hex) => {
      const raw = Buffer.from(hex, 'hex');
      const id = keyIdForPublicKey(raw);
      const key = createPublicKey({
        format: 'jwk',
        key: { kty: 'OKP', crv: 'Ed25519', x: raw.toString('base64url') },
      });
      return envelope.signatures.some(
        (sig) =>
          sig.keyId === id &&
          sig.algorithm === 'ed25519' &&
          verify(null, payload, key, decode(sig.signature)),
      );
    });
  if (!trusted) throw new Error('No trusted update signature');
  const manifest = JSON.parse(utf8.decode(payload));
  if (
    manifest.schema !== 'omniview-update-manifest/v1' ||
    manifest.product !== 'omniview' ||
    manifest.channel !== channel ||
    !/^[0-9a-f]{40}$/.test(manifest.gitSha) ||
    !Array.isArray(manifest.artifacts)
  )
    throw new Error('Invalid update manifest identity');
  if (manifest.version !== version)
    throw new Retryable('Signed manifest version and active channel index disagree');
  const matches = manifest.artifacts.filter(
    (item) => item.platform === 'darwin' && item.kind === 'installer',
  );
  const [dmg] = matches;
  const filename = `Omniview_${version}_darwin_universal.dmg`;
  if (
    matches.length !== 1 ||
    dmg.arch !== 'universal' ||
    dmg.filename !== filename ||
    dmg.url !== `${updates}/releases/${channel}/${version}/${filename}` ||
    !Number.isSafeInteger(dmg.size) ||
    dmg.size < 1 ||
    dmg.size > 2 ** 30 ||
    typeof dmg.sha256 !== 'string' ||
    !/^[0-9a-f]{64}$/.test(dmg.sha256)
  )
    throw new Error('Invalid universal macOS installer');
  return dmg;
}

function render(channel, version, sha256) {
  return `cask "omniview-${channel}" do
  version "${version}"
  sha256 "${sha256}"

  url "${updates}/releases/${channel}/#{version}/Omniview_#{version}_darwin_universal.dmg"
  name "Omniview (${channel})"
  desc "Open-source, pluggable IDE for Kubernetes and DevOps (${channel} build)"
  homepage "https://omniview.dev/"

  livecheck do
    skip "Updated automatically from the signed desktop feed"
  end

  depends_on macos: :ventura
  app "Omniview.app", target: "Omniview (${channel}).app"

  zap trash: "~/.omniview-${channel}"
end
`;
}

// Treat Ruby as data. Don't overwrite local tap policy or another channel's cask.
function shouldUpdate(current, channel, version, sha256) {
  if (!current) return true;
  if (
    current.type !== 'file' ||
    current.encoding !== 'base64' ||
    !/^[0-9a-f]{40}$/.test(current.sha)
  )
    throw new Error('Invalid tap file');
  const source = utf8.decode(decode(current.content.replaceAll('\n', '')));
  const prior = /^  version "([^"\r\n]+)"\n  sha256 "([a-f0-9]{64})"$/m.exec(source);
  if (!prior || source !== render(channel, prior[1], prior[2]))
    throw new Error('Unexpected feature cask layout');
  const previous = versionParts(channel, prior[1]);
  const next = versionParts(channel, version);
  for (let i = 0; i < next.length; i++) {
    if (next[i] < previous[i]) throw new Error('Refusing an older feature cask version');
    if (next[i] > previous[i]) return true;
  }
  if (sha256 !== prior[2])
    throw new Error('Refusing a changed installer digest for the same version');
  return false;
}

// Only the fixed GitHub Contents endpoint receives authorization. Neither server can
// redirect the request. Stream the DMG; never execute release or tap code here.
async function transfer(request, url, { token, body, dmg } = {}) {
  const method = body ? 'PUT' : 'GET';
  const headers = {};
  if (token) headers.Authorization = `Bearer ${token}`;
  if (body) headers['Content-Type'] = 'application/json';
  const response = await request(url, {
    method,
    headers,
    redirect: 'error',
    signal: AbortSignal.timeout(dmg ? 300_000 : 30_000),
    body: body && JSON.stringify(body),
  });
  if (!response.ok || body) {
    await response.body?.cancel();
    if (response.ok) return;
    const status = response.status;
    if (status === 404 && !body && url.startsWith(`${tap}/`)) return null;
    const message = `${method} ${url} returned HTTP ${status}`;
    if (
      status >= 500 ||
      status === 408 ||
      status === 429 ||
      (status === 404 && !body) ||
      (body && (status === 409 || (status === 422 && !body.sha)))
    )
      throw new Retryable(message);
    throw new Error(message);
  }
  const hash = dmg && createHash('sha256');
  const chunks = [];
  let size = 0;
  for await (const chunk of response.body) {
    size += chunk.length;
    if (size > (dmg?.size ?? 2 ** 20)) throw new Error('Response exceeds expected size');
    if (hash) hash.update(chunk);
    else chunks.push(chunk);
  }
  if (!dmg) return JSON.parse(utf8.decode(Buffer.concat(chunks, size)));
  if (size !== dmg.size || hash.digest('hex') !== dmg.sha256)
    throw new Error('Installer size or SHA-256 mismatch');
}

// Reconcile from the active feed on every attempt, including after a lost PUT
// response or a concurrent tap edit. GitHub checks the previous blob SHA atomically.
export async function featureCask({
  action,
  channel,
  publicKeys,
  token,
  source,
  request = fetch,
  delays = [2000, 5000, 15000],
  expectedChannel,
  expectedVersion,
}) {
  if (!['channels', 'generate', 'publish'].includes(action))
    throw new Error('Expected channels, generate or publish');
  if (action === 'publish' && !token) throw new Error('HOMEBREW_TAP_TOKEN is required');
  for (let attempt = 0; ; attempt++) {
    try {
      const active = activeChannels(await transfer(request, `${updates}/channels/index.json`));
      if (
        (expectedChannel || expectedVersion) &&
        (action === 'channels' || channel === expectedChannel)
      ) {
        requirePublished(active, expectedChannel, expectedVersion);
      }
      if (action === 'channels') return JSON.stringify([...active.keys()]);
      const version = active.get(channel);
      if (!version) throw new Error('Not an active, published feature channel');
      // The CDN caches a feed for 60 seconds, but not a request with a query. The index is never cached.
      const feed = await transfer(request, `${updates}/channels/${channel}.json?fresh`);
      const dmg = signedInstaller(feed, publicKeys, channel, version);
      const candidate = render(channel, version, dmg.sha256);
      if (action === 'publish' && source !== candidate)
        throw new Error('Staged cask no longer matches the active signed release');
      const path = `${tap}/omniview-${channel}.rb`;
      const current = await transfer(request, `${path}?ref=main`, { token });
      if (!shouldUpdate(current, channel, version, dmg.sha256)) return '';
      if (action === 'generate') {
        await transfer(request, dmg.url, { dmg });
        return candidate;
      }
      await transfer(request, path, {
        token,
        body: {
          branch: 'main',
          message: `Update omniview-${channel} to ${version}`,
          content: Buffer.from(candidate).toString('base64'),
          sha: current?.sha,
        },
      });
      return `Published omniview-${channel} ${version}\n`;
    } catch (error) {
      const transient =
        error instanceof Retryable ||
        error.name === 'TimeoutError' ||
        (error instanceof TypeError && error.cause);
      if (!transient || attempt === delays.length) throw error;
      await sleep(delays[attempt]);
    }
  }
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const [action, channel] = process.argv.slice(2);
  try {
    process.stdout.write(
      await featureCask({
        action,
        channel,
        publicKeys: process.env.UPDATER_PUBLIC_KEYS,
        expectedChannel: process.env.EXPECTED_CHANNEL,
        expectedVersion: process.env.EXPECTED_VERSION,
        token: action === 'publish' ? process.env.HOMEBREW_TAP_TOKEN : process.env.GITHUB_TOKEN,
        source: action === 'publish' ? readFileSync(0, 'utf8') : undefined,
      }),
    );
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
