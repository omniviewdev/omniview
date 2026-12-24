import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { ancestry, checkPin, sourceCommit } from './pin.mjs';

// A host repository of three commits on `main` and one on a side branch, which lists the names it shares, and a plugin checkout that pins the host's npm packages.
const base = fs.mkdtempSync(path.join(os.tmpdir(), 'pin-'));
const host = path.join(base, 'host');
const git = (...args) => execFileSync('git', ['-C', host, ...args], { encoding: 'utf8', env: { ...process.env, GIT_CONFIG_GLOBAL: '/dev/null', GIT_CONFIG_SYSTEM: '/dev/null' } }).trim();
const list = path.join(host, 'ui-next/plugins/loader/specifiers.ts');
fs.mkdirSync(path.dirname(list), { recursive: true });
git('init', '-q', '-b', 'main');
git('config', 'user.email', 'pin@example.invalid');
git('config', 'user.name', 'pin');
git('config', 'commit.gpgsign', 'false');
const commit = (message, names) => {
  fs.writeFileSync(path.join(host, 'file'), message);
  if (names !== undefined) fs.writeFileSync(list, `export const SHARED_SPECIFIERS_V1 = ${JSON.stringify(names)} as const;\n`);
  git('add', '.');
  git('commit', '-q', '-m', message);
  return git('rev-parse', 'HEAD');
};
const first = commit('first', ['react']);
const second = commit('second', ['react', '@omniviewdev/kit']);
git('checkout', '-q', '-b', 'side');
const side = commit('side');
git('checkout', '-q', 'main');
const third = commit('third');
test.after(() => {
  fs.rmSync(base, { recursive: true, force: true });
});

const V = '0.36.1-feature-ui-next.7.1';
const pinned = { dependencies: { '@omniviewdev/kit': V, '@omniviewdev/runtime': V }, devDependencies: { '@omniviewdev/vite-plugin': V } };

function plugin(manifest) {
  const dir = fs.mkdtempSync(path.join(base, 'plugin-'));
  fs.mkdirSync(path.join(dir, 'ui'), { recursive: true });
  if (manifest !== null) fs.writeFileSync(path.join(dir, 'ui/package.json'), JSON.stringify(manifest));
  return dir;
}

/** The pin of a plugin whose packages were published from `from`, against the host at `hostRef`, which shares what `second` shares. */
const check = ({ from = second, hostRef = 'main', manifest = pinned, hostNames = ['@omniviewdev/kit', 'react'] } = {}) =>
  checkPin({ pluginDir: plugin(manifest), hostNames, hostRepo: host, hostRef, sourceOf: async () => from });

test('a plugin whose packages were published from a commit the host contains, with the names it shares, fits', async () => {
  assert.deepEqual(await check(), []);
  assert.deepEqual(await check({ from: third }), [], 'the host commit itself fits');
});

test('negative control: packages published from a commit the host does not contain are a problem, and so from one it has never seen', async () => {
  assert.match((await check({ from: side })).join('\n'), /not of main or one of its ancestors/);
  assert.match((await check({ from: third, hostRef: second })).join('\n'), /not of .* or one of its ancestors/, 'a plugin built against a newer host than the one under test');
  assert.match((await check({ from: 'f'.repeat(40) })).join('\n'), /is not known to this checkout/);
});

test('negative control: a list of shared names that is not the one the packages were published with is a problem', async () => {
  assert.match((await check({ from: first })).join('\n'), /shares "@omniviewdev\/kit", which the packages .* do not list/);
  assert.match((await check({ hostNames: ['react'] })).join('\n'), /list "@omniviewdev\/kit", which the host does not share/);
});

test('the packages are one exact published version', async () => {
  const problems = async (manifest) => (await check({ manifest })).join('\n');
  assert.match(await problems(null), /cannot read .*package\.json/);
  assert.match(await problems({ dependencies: { ...pinned.dependencies, '@omniviewdev/runtime': 'file:vendor/runtime.tgz' }, devDependencies: pinned.devDependencies }), /@omniviewdev\/runtime is not an exact published version/);
  assert.match(await problems({ dependencies: pinned.dependencies }), /@omniviewdev\/vite-plugin is not an exact published version/);
  assert.match(await problems({ dependencies: { ...pinned.dependencies, '@omniviewdev/kit': '0.36.0' }, devDependencies: pinned.devDependencies }), /not one version/);
});

test('a version whose source cannot be read is a problem', async () => {
  const problems = await checkPin({ pluginDir: plugin(pinned), hostNames: ['react'], hostRepo: host, hostRef: 'main', sourceOf: async () => { throw new Error('404'); } });
  assert.match(problems.join('\n'), /cannot read where @omniviewdev\/runtime@.* was published from: 404/);
});

test('the source of a published version is the commit its npm provenance names, of the host repository and no other', async () => {
  const answer = (repository) => async (url) => {
    assert.equal(url, `https://registry.npmjs.org/-/npm/v1/attestations/@omniviewdev%2fruntime@${V}`);
    const statement = { predicate: { buildDefinition: { externalParameters: { workflow: { repository } }, resolvedDependencies: [{ digest: { gitCommit: first } }] } } };
    const bundle = { dsseEnvelope: { payload: Buffer.from(JSON.stringify(statement)).toString('base64') } };
    return new Response(JSON.stringify({ attestations: [{ predicateType: 'https://slsa.dev/provenance/v1', bundle }] }));
  };
  assert.equal(await sourceCommit('@omniviewdev/runtime', V, answer('https://github.com/omniviewdev/omniview')), first);
  await assert.rejects(sourceCommit('@omniviewdev/runtime', V, answer('https://github.com/someone/else')), /someone\/else/);
  await assert.rejects(sourceCommit('@omniviewdev/runtime', V, async () => new Response('', { status: 404 })), /404/);
});

test('ancestry tells yes, no and unknown', () => {
  assert.equal(ancestry(host, first, 'main'), 'yes');
  assert.equal(ancestry(host, third, 'main'), 'yes');
  assert.equal(ancestry(host, side, 'main'), 'no');
  assert.equal(ancestry(host, 'e'.repeat(40), 'main'), 'unknown');
});
