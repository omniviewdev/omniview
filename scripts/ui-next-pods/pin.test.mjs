import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { ancestry, checkPin } from './pin.mjs';

// A host repository of three commits on `main` and one on a side branch, and a plugin checkout that vendors from one of them.
const base = fs.mkdtempSync(path.join(os.tmpdir(), 'pin-'));
const host = path.join(base, 'host');
const git = (...args) => execFileSync('git', ['-C', host, ...args], { encoding: 'utf8', env: { ...process.env, GIT_CONFIG_GLOBAL: '/dev/null', GIT_CONFIG_SYSTEM: '/dev/null' } }).trim();
fs.mkdirSync(host);
git('init', '-q', '-b', 'main');
git('config', 'user.email', 'pin@example.invalid');
git('config', 'user.name', 'pin');
git('config', 'commit.gpgsign', 'false');
const commit = (message) => {
  fs.writeFileSync(path.join(host, 'file'), message);
  git('add', 'file');
  git('commit', '-q', '-m', message);
  return git('rev-parse', 'HEAD');
};
const first = commit('first');
const second = commit('second');
git('checkout', '-q', '-b', 'side');
const side = commit('side');
git('checkout', '-q', 'main');
const third = commit('third');
test.after(() => {
  fs.rmSync(base, { recursive: true, force: true });
});

function plugin(hostCommit) {
  const dir = fs.mkdtempSync(path.join(base, 'plugin-'));
  fs.mkdirSync(path.join(dir, 'ui/vendor'), { recursive: true });
  if (hostCommit !== undefined) fs.writeFileSync(path.join(dir, 'ui/vendor/HOST_COMMIT'), `${hostCommit}\n`);
  return dir;
}

const check = (dir, hostRef = 'main') => checkPin({ pluginDir: dir, hostRepo: host, hostRef });

test('a plugin checkout whose host commit the host contains fits, with no list of shared names of its own', () => {
  assert.deepEqual(check(plugin(second)), []);
  assert.deepEqual(check(plugin(third)), [], 'the host commit itself fits');
});

test('negative control: a host commit the host does not contain is a problem, and so is one it has never seen', () => {
  assert.match(check(plugin(side)).join('\n'), /is not main or one of its ancestors/);
  assert.match(check(plugin(third), second).join('\n'), /is not .* or one of its ancestors/, 'a plugin packed from a newer host than the one under test');
  assert.match(check(plugin('f'.repeat(40))).join('\n'), /is not known to this checkout/);
  assert.match(check(plugin('not a commit')).join('\n'), /is not a full commit id/);
});

test('a missing host commit is a problem', () => {
  assert.match(check(plugin(undefined)).join('\n'), /cannot read .*HOST_COMMIT/);
});

test('ancestry tells yes, no and unknown', () => {
  assert.equal(ancestry(host, first, 'main'), 'yes');
  assert.equal(ancestry(host, third, 'main'), 'yes');
  assert.equal(ancestry(host, side, 'main'), 'no');
  assert.equal(ancestry(host, 'e'.repeat(40), 'main'), 'unknown');
});
