import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';

const root = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
function dryRun(environment, ...args) {
  const result = spawnSync('task', ['--dry', ...args], {
    cwd: root,
    encoding: 'utf8',
    env: {
      ...process.env, GOWORK: 'off', GOFLAGS: '', GO_MODFILE: '', SDK_SOURCE: '',
      DEV: '', SERVER: '', RELEASE: '', WAILS_MCP: '', EXTRA_TAGS: '', BUILD_FLAGS: '', OMNIVIEW_UI: '',
      ...environment,
    },
  });
  assert.equal(result.error, undefined);
  const output = `${result.stdout}${result.stderr}`;
  assert.equal(result.status, 0, output);
  return output;
}
function tags(flags) {
  const match = [...flags.matchAll(/--?tags(?:=| )(?:'([^']*)'|"([^"]*)"|([^\s'"]+))/g)].at(-1);
  // Go reads a quoted `-tags` list separated by spaces as well as by commas.
  return (match?.[1] ?? match?.[2] ?? match?.[3] ?? '').split(/[,\s]+/).filter(Boolean).sort();
}
function backendCommand(output) {
  const match = output.match(/\bgo build ([^\n]+)/);
  assert.ok(match, output);
  return match[1];
}
function bindingFlags(output) {
  const match = output.match(/^BINDING_FLAGS=(.+)$/m);
  assert.ok(match, output);
  return match[1];
}

test('release package excludes ambient and caller-supplied control/MCP build tags', () => {
  const output = dryRun({
    DEV: 'true', WAILS_MCP: '1', EXTRA_TAGS: 'mcp,devcontrol', BUILD_FLAGS: '-tags mcp,devcontrol',
  }, 'package', 'BUILD_FLAGS=-tags mcp,devcontrol');
  assert.deepEqual(tags(backendCommand(output)), ['production', 'ui_next']);
  assert.deepEqual(tags(bindingFlags(output)), ['production', 'ui_next']);
});

test('explicit release bindings exclude ambient and caller-supplied control/MCP build tags', () => {
  const output = dryRun({
    WAILS_MCP: '1', EXTRA_TAGS: 'mcp,devcontrol', BUILD_FLAGS: '-tags mcp,devcontrol',
  }, 'bindings', 'RELEASE=true', 'DEV=true', 'BUILD_FLAGS=-tags mcp,devcontrol');
  assert.deepEqual(tags(bindingFlags(output)), ['production', 'ui_next']);
});

for (const [task, dev, extra, expected] of [
  ['build', 'true', [], ['ui_next']],
  ['build', 'false', ['BUILD_FLAGS=-tags production -trimpath'], ['production', 'ui_next']],
  ['build', 'false', ['BUILD_FLAGS=-tags="devcontrol production" -trimpath'], ['devcontrol', 'production', 'ui_next']],
  ['build:server', 'false', [], ['production', 'server', 'ui_next']],
  ['package', 'false', ['BUILD_FLAGS=-tags devcontrol,mcp'], ['production', 'ui_next']],
]) {
  test(`default ${task} builds the new UI's host: its selected tags and ui_next (${dev}, ${extra})`, () => {
    const output = dryRun({ DEV: dev }, task, ...extra);
    assert.deepEqual(tags(backendCommand(output)), expected);
    assert.deepEqual(tags(bindingFlags(output)), expected);
  });
  test(`OMNIVIEW_UI=current ${task} builds the old UI's host: no ui_next (${dev}, ${extra})`, () => {
    const output = dryRun({ OMNIVIEW_UI: 'current', DEV: dev }, task, ...extra);
    const old = expected.filter((tag) => tag !== 'ui_next');
    assert.deepEqual(tags(backendCommand(output)), old);
    assert.deepEqual(tags(bindingFlags(output)), old);
  });
}

// The profiling build is a task of macOS (`platforms: [darwin]`: elsewhere Task skips it and prints nothing). It starts a task process of its own, so the host's tags are composed from what that process starts with.
test('build:wkperf builds the new UI and the host with the wkperf tag, as a development build', { skip: process.platform !== 'darwin' && 'a macOS task' }, () => {
  const outer = dryRun({}, 'build:wkperf');
  const started = outer.match(/\] OMNIVIEW_WKPERF=1 OMNIVIEW_UI=(\S+) task (darwin:build( \S+)+)$/m);
  assert.ok(started, outer);
  assert.equal(started[1], 'next');

  const output = dryRun({ OMNIVIEW_WKPERF: '1', OMNIVIEW_UI: started[1] }, ...started[2].split(' '));
  assert.deepEqual(tags(backendCommand(output)), ['ui_next', 'wkperf']);
  assert.deepEqual(tags(bindingFlags(output)), ['ui_next', 'wkperf']);
  assert.match(output, /pnpm run build:dev/);
});
