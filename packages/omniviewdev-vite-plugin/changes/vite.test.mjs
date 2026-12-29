// What a build of the window reads of .changes/.
import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';

import { releases } from './vite.mjs';

const made = [];
after(() => made.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

const change = (front) => `---\nkind: new\narea: a\ntitle: Search\n${front}---\n\nIt finds.\n`;

function build(files) {
  const root = mkdtempSync(path.join(tmpdir(), 'vite-'));
  made.push(root);
  for (const [file, text] of Object.entries(files)) {
    mkdirSync(path.dirname(path.join(root, file)), { recursive: true });
    writeFileSync(path.join(root, file), text);
  }
  const warned = [];
  const plugin = releases(root);
  const module = plugin.load.call(
    { addWatchFile: () => undefined, warn: (text) => warned.push(text) },
    plugin.resolveId('virtual:releases'),
  );
  const read = () => JSON.parse(module.slice('export const releases = '.length, -1));
  return { read, warned };
}

const BASE = {
  '.changes/areas.json': '{"a":{"label":"A","icon":"a"}}',
  '.changes/0.37.0/release.json': '{"base":"0.36.0"}',
};

test('one wrong waiting file is left out of the build, and said', () => {
  const { read, warned } = build({
    ...BASE,
    '.changes/next/good.md': change(''),
    '.changes/next/bad.md': change('fixes: no-such-change\n'),
  });
  assert.deepEqual(
    read()
      .at(-1)
      .changes.map(({ id }) => id),
    ['good'],
  );
  assert.equal(warned.length, 1);
  assert.match(warned[0], /bad\.md: fixes names "no-such-change"/);
});

test('a wrong file of a release still stops the build', () => {
  assert.throws(
    () => build({ ...BASE, '.changes/0.37.0/bad.md': change('fixes: no-such-change\n') }),
    /no-such-change/,
  );
});
