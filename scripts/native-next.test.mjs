// The data directory guard of `task dev:native-next` (scripts/native-next.mjs): what is the real application data must be refused, what is not must pass.
import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, realpathSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';

import { refusal } from './native-next.mjs';

const home = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-next-home-')));
after(() => rmSync(home, { recursive: true, force: true }));
for (const dir of ['.omniview', '.omniview-nightly', '.omniview-feature-x', 'Library/Application Support']) mkdirSync(path.join(home, dir), { recursive: true });

test('the real home, what holds it and every state root and Library under it are refused', () => {
  for (const dir of [home, path.dirname(home), path.join(home, '.omniview'), path.join(home, '.omniview-nightly/x'), path.join(home, '.omniview-feature-x'), path.join(home, 'Library/Application Support/Omniview')]) {
    assert.match(refusal(dir, home) ?? '', /real (application data|home)/, dir);
  }
});

test('a directory under .omniview-dev, beside the home or in the home is accepted', () => {
  for (const dir of [path.join(home, '.omniview-dev/native-next/default'), path.join(home, 'work/data'), path.join(path.dirname(home), 'elsewhere')]) assert.equal(refusal(dir, home), undefined, dir);
});
