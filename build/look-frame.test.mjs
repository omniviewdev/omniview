import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { parse } from 'yaml';

const workflow = (name) =>
  parse(readFileSync(new URL(`../.github/workflows/${name}`, import.meta.url), 'utf8'));

test("only the feature-look channel's build asks for the new frame", () => {
  const { env } = workflow('desktop-build.yml');
  const expression = /^\$\{\{(.+)\}\}$/.exec(env.OMNIVIEW_NEW_FRAME)[1];
  // This expression means the same in JavaScript.
  const asked = new Function('inputs', `return ${expression}`);
  assert.equal(asked({ channel: 'feature-look' }), '1');
  for (const channel of ['stable', 'nightly', 'feature-ui-next', 'feature-look-two']) {
    assert.equal(asked({ channel }), '', channel);
  }
});

test('an app with the old frame is not published on feature-look', (t) => {
  const { steps } = workflow('feature-channel.yaml').jobs['publish-updates'];
  const at = steps.findIndex(({ name }) => name === 'Check that the app has the new frame');
  assert.ok(at >= 0 && at < steps.findIndex(({ name }) => name === 'Publish signed update'));

  const cwd = mkdtempSync(join(tmpdir(), 'look-frame-'));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  mkdirSync(join(cwd, 'dist'));
  const check = (linux, windows) => {
    writeFileSync(join(cwd, 'dist/Omniview_1_linux_amd64'), linux);
    writeFileSync(join(cwd, 'dist/Omniview_1_windows_amd64.exe'), windows);
    return spawnSync('bash', ['-e', '-c', steps[at].run], {
      cwd,
      encoding: 'utf8',
      env: { ...process.env, VERSION: '1' },
    }).status;
  };
  const old = '\0"data-shell-part":"tabs"\0';
  const next = '\0"data-shell-part":"homePlace"\0';
  assert.equal(check(next, next), 0);
  assert.notEqual(check(old, next), 0);
  assert.notEqual(check(next, old), 0);
});

test('feature-look publishes no npm packages, and the other channels still do', () => {
  const { jobs } = workflow('feature-channel.yaml');
  // This condition means the same in JavaScript.
  const publishes = new Function('needs', `return ${jobs['publish-npm'].if}`);
  const on = (channel) =>
    publishes({ resolve: { outputs: { enabled: 'true', sdk_sha: '', channel } } });
  assert.equal(on('feature-look'), false);
  assert.equal(on('feature-ui-next'), true);
  // A job that needs a skipped one is skipped too.
  for (const [name, { needs = [] }] of Object.entries(jobs)) {
    assert.ok(![needs].flat().includes('publish-npm'), name);
  }
});
