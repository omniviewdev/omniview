import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { releaseComposition } from './updater/publish-to-update-service.mjs';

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

test('reject stale heads before building but publish the reviewed snapshot after branches advance', async t => {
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
    return { pin: { branch, sha }, old, advance() {
      const next = git('commit-tree', tree, '-p', sha, '-m', 'later work');
      git('update-ref', `refs/heads/${branch}`, next);
    } };
  }
  const ui = head('ui.git', 'feature/buttons');
  const sdk = head('plugin-sdk.git', 'feature/resources');
  const output = join(cwd, 'outputs');
  const stale = dispatch(cwd, { ui: ui.pin, sdk: { ...sdk.pin, sha: sdk.old } });
  assert.notEqual(stale.status, 0);
  assert.match(stale.stderr, /plugin-sdk feature\/resources moved/);
  assert.equal(existsSync(output), false, 'do not expose a partial composition');

  const selected = dispatch(cwd, { ui: ui.pin, sdk: sdk.pin });
  assert.equal(selected.status, 0, selected.stderr);
  assert.deepEqual(readFileSync(output, 'utf8').trim().split('\n').sort(), [`sdk=${sdk.pin.sha}`, `ui=${ui.pin.sha}`]);
  ui.advance();
  sdk.advance();
  const composition = await releaseComposition('feature-desktop', '1.0.0-feature-desktop.1.1',
    JSON.stringify({ ui: ui.pin, sdk: sdk.pin }));
  assert.deepEqual(composition.ui, ui.pin);
  assert.deepEqual(composition.sdk, sdk.pin);
});

test('a push, different desktop ref or fork cannot supply a feature override', t => {
  const cwd = workspace(t);
  for (const env of [{ GITHUB_EVENT_NAME: 'push' }, { GITHUB_REF: 'refs/heads/feature/other' }, { GITHUB_REPOSITORY: 'fork/omniview' }]) {
    const result = dispatch(cwd, { sdk: { branch: 'feature/resources', sha: '1'.repeat(40) } }, env);
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /manual dispatch on the matching Omniview feature branch/);
  }
});

test('host and runtime import the built UI after the frontend frozen reinstall, without importing producer scripts', t => {
  const cwd = workspace(t);
  const runtime = join(cwd, 'packages/omniviewdev-runtime');
  const upstream = join(cwd, 'build-inputs/ui/packages/base-ui');
  mkdirSync(runtime, { recursive: true });
  mkdirSync(upstream, { recursive: true });
  writeFileSync(join(cwd, 'pnpm-workspace.yaml'), 'packages: ["packages/*"]\nlinkWorkspacePackages: false\n');
  writeFileSync(join(cwd, 'package.json'), JSON.stringify({ name: 'host', private: true, dependencies: { [baseUI]: '~0.1.0' } }));
  writeFileSync(join(runtime, 'package.json'), JSON.stringify({
    name: '@omniviewdev/runtime', devDependencies: { [baseUI]: '~0.1.0' }, peerDependencies: { [baseUI]: '~0.1.0' },
  }));
  writeFileSync(join(upstream, 'package.json'), JSON.stringify({
    name: baseUI, version: '0.1.0', type: 'module', scripts: { postinstall: 'exit 1' },
    bin: { vite: 'untrusted.js' }, devDependencies: { 'build-only-dependency': '1.0.0' },
    exports: {
      '.': { import: './dist/index.js', types: './dist/index.d.ts' },
      './metrics': { import: './dist/metrics.js', types: './dist/metrics.d.ts' },
      './styles.css': './dist/base-ui.css',
    },
  }));
  execFileSync(process.execPath, [helper, 'stage-ui'], { cwd });
  const pkg = JSON.parse(readFileSync(join(cwd, 'packages/base-ui/package.json'), 'utf8'));
  for (const field of ['scripts', 'bin', 'devDependencies']) assert.equal(Object.hasOwn(pkg, field), false);
  const options = { cwd, env: { ...process.env, PNPM_CONFIG_WORKSPACE_DIR: cwd, PNPM_CONFIG_STORE_DIR: join(cwd, 'store') } };
  execFileSync('pnpm', ['install', '--offline', '--lockfile-only', '--ignore-scripts', '--strict-peer-dependencies', '--no-frozen-lockfile'], options);
  execFileSync('pnpm', ['-r', 'peers', 'check', '--json', '--lockfile-only'], options);
  const dist = join(cwd, 'packages/base-ui/dist');
  mkdirSync(dist);
  for (const file of ['index.js', 'metrics.js', 'index.d.ts', 'metrics.d.ts', 'base-ui.css']) {
    writeFileSync(join(dist, file), file.endsWith('.js') ? 'export const source = "selected";' : '');
  }
  execFileSync('pnpm', ['install', '--offline', '--ignore-scripts', '--frozen-lockfile'], options);
  execFileSync(process.execPath, [helper, 'verify-ui'], { cwd });
  for (const root of [cwd, runtime]) {
    const source = execFileSync(process.execPath, ['--input-type=module', '-e',
      `import { source } from '${baseUI}'; console.log(source);`], { cwd: root, encoding: 'utf8' });
    assert.equal(source.trim(), 'selected');
  }

  const link = join(runtime, 'node_modules', baseUI);
  rmSync(link, { recursive: true });
  mkdirSync(link);
  const fallback = spawnSync(process.execPath, [helper, 'verify-ui'], { cwd, encoding: 'utf8' });
  assert.notEqual(fallback.status, 0);
  assert.match(fallback.stderr, /omniviewdev-runtime did not resolve the selected/);
});
