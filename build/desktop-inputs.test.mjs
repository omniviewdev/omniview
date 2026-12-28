import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath, pathToFileURL } from 'node:url';

const helper = fileURLToPath(new URL('./desktop-inputs.mjs', import.meta.url));
const baseUI = '@omniviewdev/base-ui';

function workspace(t) {
  const cwd = mkdtempSync(join(tmpdir(), 'desktop inputs '));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  return cwd;
}

function dispatch(cwd, overrides, env = {}) {
  return spawnSync(process.execPath, [helper, 'resolve'], {
    cwd, encoding: 'utf8', env: {
      ...process.env,
      GITHUB_REPOSITORY: 'omniviewdev/omniview', GITHUB_EVENT_NAME: 'workflow_dispatch',
      GITHUB_REF: 'refs/heads/feature/desktop', CHANNEL: 'feature-desktop',
      BUILD_OVERRIDES: JSON.stringify(overrides), GITHUB_OUTPUT: join(cwd, 'outputs'),
      // Redirect exactly the public organization to disposable local repositories. No network access.
      GIT_ALLOW_PROTOCOL: 'file', GIT_CONFIG_COUNT: '1',
      GIT_CONFIG_KEY_0: `url.${pathToFileURL(`${cwd}/`).href}.insteadOf`,
      GIT_CONFIG_VALUE_0: 'https://github.com/omniviewdev/',
      ...env,
    },
  });
}

test('a stale head is rejected before building, the reviewed one is taken', t => {
  const cwd = workspace(t);
  function head(repository, branch) {
    const repo = join(cwd, repository);
    execFileSync('git', ['init', '-q', '--bare', repo]);
    const git = (...args) => execFileSync('git', ['-C', repo, '-c', 'user.name=fixture', '-c', 'user.email=fixture@example.com', ...args],
      { encoding: 'utf8', input: '' }).trim();
    const tree = git('mktree');
    const old = git('commit-tree', tree, '-m', 'previous head');
    const sha = git('commit-tree', tree, '-p', old, '-m', branch);
    git('update-ref', `refs/heads/${branch}`, sha);
    git('update-ref', 'refs/tags/previous', old);
    return { pin: { branch, sha }, old };
  }
  const sdk = head('plugin-sdk.git', 'feature/resources');
  const output = join(cwd, 'outputs');
  const stale = dispatch(cwd, { sdk: { ...sdk.pin, sha: sdk.old } });
  assert.notEqual(stale.status, 0);
  assert.match(stale.stderr, /plugin-sdk feature\/resources moved/);
  assert.equal(existsSync(output), false, 'do not expose a stale composition');

  const selected = dispatch(cwd, { sdk: sdk.pin });
  assert.equal(selected.status, 0, selected.stderr);
  assert.equal(readFileSync(output, 'utf8'), `sdk=${sdk.pin.sha}\n`);

  const next = { CHANNEL: 'feature-ui-next', GITHUB_REF: 'refs/heads/feature/ui-next' };
  const main = target => execFileSync('git', ['-C', join(cwd, 'plugin-sdk.git'), 'update-ref', 'refs/heads/main', target]);
  main(sdk.old);
  const unmerged = dispatch(cwd, { sdk: sdk.pin }, next);
  assert.notEqual(unmerged.status, 0);
  assert.match(unmerged.stderr, /is not on main of omniviewdev\/plugin-sdk/);
  main(sdk.pin.sha);
  const merged = dispatch(cwd, { sdk: sdk.pin }, next);
  assert.equal(merged.status, 0, merged.stderr);
});

test('a push, different desktop ref or fork cannot supply a feature override', t => {
  const cwd = workspace(t);
  for (const env of [{ GITHUB_EVENT_NAME: 'push' }, { GITHUB_REF: 'refs/heads/feature/other' }, { GITHUB_REPOSITORY: 'fork/omniview' }]) {
    const result = dispatch(cwd, { sdk: { branch: 'feature/resources', sha: '1'.repeat(40) } }, env);
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /manual dispatch on the matching Omniview feature branch/);
  }
});

test('an override of the removed window\'s UI is refused by name', t => {
  const cwd = workspace(t);
  const result = dispatch(cwd, { ui: { branch: 'feature/buttons', sha: '1'.repeat(40) } });
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /removed window/);
  assert.equal(existsSync(join(cwd, 'outputs')), false);
});
