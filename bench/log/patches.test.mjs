// node --test bench/log/patches.test.mjs
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { ATTACH_SITE, OVERSCAN_SITE, patchOverscan, patchTap } from './patches.ts';

const COMPUTE =
  'return this.view.length === 0 ? EMPTY : windowOf({ count: this.view.length, rowHeight: this.rowHeight, viewport: this.viewport, scrollTop: this.effectiveTop(), overscan: 10, step: 4 });';
const ATTACH =
  'attach() {\n\t\tif (this.unsubscribe !== void 0) return;\n\t\tthis.unsubscribe = this.stream.subscribe(this.wake);';

test('patchOverscan: the overscan of the list of one height is the one asked for', () => {
  const patched = patchOverscan(COMPUTE, 30);
  assert.match(patched, /scrollTop: this\.effectiveTop\(\), overscan: 30, step: 4/);
});

test('patchOverscan: the whitespace Babel leaves out is not what makes the site missed', () => {
  const compact = 'x({scrollTop:this.effectiveTop(),overscan:10,step:4});';
  assert.match(patchOverscan(compact, 7), /overscan:7,step:4/);
});

test('patchOverscan: a site that is missing or found twice is an error that names it', () => {
  assert.throws(
    () => patchOverscan('nothing', 30),
    /list of one row height.*exactly once, found 0/s,
  );
  assert.throws(
    () => patchOverscan(`${COMPUTE}\n${COMPUTE}`, 30),
    /list of one row height.*exactly once, found 2/s,
  );
});

test('patchTap: one call at the head of attach(), and a head that is not found once is an error', () => {
  const patched = patchTap(ATTACH);
  assert.match(
    patched,
    /attach\(\) \{ globalThis\.__benchModel\?\.\(this\);\s*if \(this\.unsubscribe !== void 0\) return;/,
  );
  assert.throws(() => patchTap('nothing'), /exactly once, found 0/);
  assert.throws(() => patchTap(`${ATTACH}\n${ATTACH}`), /exactly once, found 2/);
});

// The artefact the bench builds its page from: when the kit has been built, each site must be in it exactly once (the harness asserts it too, when it builds the page).
const dist = path.resolve(import.meta.dirname, '../../packages/kit/dist/index.js');
test(
  'the built kit holds each site of the patches exactly once',
  {
    skip: existsSync(dist)
      ? false
      : 'the kit is not built (pnpm --filter @omniviewdev/kit run build)',
  },
  () => {
    const code = readFileSync(dist, 'utf8');
    for (const site of [OVERSCAN_SITE, ATTACH_SITE]) {
      assert.equal([...code.matchAll(site)].length, 1, String(site));
    }
  },
);
