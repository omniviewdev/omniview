// The data directory guard of `task dev:native-next` (scripts/native-next.mjs): what is the real application data must be refused, what is not must pass.
import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';

import { channelFor, guard, refusal } from './native-next.mjs';

const home = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-next-home-')));
after(() => rmSync(home, { recursive: true, force: true }));
for (const dir of ['.omniview', '.omniview-nightly', '.omniview-feature-x', 'Library/Application Support']) mkdirSync(path.join(home, dir), { recursive: true });

test('the real home, what holds it and every state root and Library under it are refused', () => {
  for (const dir of [home, path.dirname(home), path.join(home, '.omniview'), path.join(home, '.omniview-nightly/x'), path.join(home, '.omniview-feature-x'), path.join(home, 'Library/Application Support/Omniview'), path.join(home, '.OMNIVIEW-DEV'), path.join(home, '.Omniview-Dev/x'), path.join(home, 'LIBRARY/x')]) {
    assert.match(refusal(dir, home) ?? '', /real (application data|home)/, dir);
  }
});

test('a directory under .omniview-dev, beside the home or in the home is accepted', () => {
  for (const dir of [path.join(home, '.omniview-dev/native-next/default'), path.join(home, 'work/data'), path.join(home, '..cache'), path.join(home, '..cache/data'), path.join(home, '.omniview-dev'), path.join(path.dirname(home), 'elsewhere')]) assert.equal(refusal(dir, home), undefined, dir);
});

test('guard: a missing or empty directory and a marked one pass; CLEAN does not widen it to a directory the task did not make', () => {
  const fresh = path.join(home, 'work/fresh');
  const empty = path.join(home, 'work/empty');
  const marked = path.join(home, 'work/marked');
  const foreign = path.join(home, 'work/foreign');
  for (const dir of [empty, marked, foreign]) mkdirSync(dir, { recursive: true });
  writeFileSync(path.join(marked, '.native-next'), 'x\n');
  writeFileSync(path.join(foreign, 'notes.txt'), 'mine');
  for (const clean of [false, true]) for (const dir of [fresh, marked]) assert.doesNotThrow(() => guard(dir, home, clean), dir);
  assert.doesNotThrow(() => guard(empty, home, false));
  assert.throws(() => guard(foreign, home, false), /not empty and not a native-next directory/);
  assert.throws(() => guard(foreign, home, true), /not a native-next directory \(no \.native-next\): not removing it/);
  assert.throws(() => guard(empty, home, true), /not removing it/);
  assert.throws(() => guard(path.join(home, '.omniview'), home, true), /real application data/);
});

test('channelFor: each NAME has its own valid feature channel, and an override is kept only when valid', () => {
  const names = ['default', 'coexist', 'coexist2', 'My App', 'my-app', 'x'.repeat(60), `${'x'.repeat(60)}y`, '', '--'];
  const channels = names.map((name) => channelFor(name));
  assert.equal(new Set(channels).size, names.length);
  for (const channel of channels) assert.match(channel, /^feature-[a-z][a-z0-9-]{0,30}[a-z0-9]$/);
  assert.equal(channelFor('coexist'), 'feature-nn-coexist');
  // A long NAME's hashed channel is in its own namespace: a short NAME spelling that channel's tail does not meet it.
  const long = 'x'.repeat(60);
  const hashed = channelFor(long);
  assert.match(hashed, /^feature-nnh-/);
  assert.notEqual(channelFor(hashed.slice('feature-nnh-'.length)), hashed);
  assert.notEqual(channelFor(hashed.slice('feature-nn-'.length)), hashed);
  assert.equal(channelFor('coexist', 'feature-k5'), 'feature-k5');
  for (const bad of ['stable', 'nightly', 'local', 'feature-', 'Feature-x', 'feature-x_y']) assert.throws(() => channelFor('coexist', bad), /not a feature channel/, bad);
});
