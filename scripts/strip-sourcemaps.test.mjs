import assert from 'node:assert/strict';
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { checkNoSourceMaps, stripSourceMaps } from './strip-sourcemaps.mjs';

function fixture(files) {
  const root = mkdtempSync(path.join(tmpdir(), 'maps-'));
  for (const [name, body] of Object.entries(files)) {
    mkdirSync(path.dirname(path.join(root, 'dist', name)), { recursive: true });
    writeFileSync(path.join(root, 'dist', name), body);
  }
  return root;
}

test('maps move out of the output and the output passes', () => {
  const root = fixture({ 'assets/app.js': 'console.log(1)', 'assets/app.js.map': '{}', 'index.html': '<html/>' });
  try {
    assert.deepEqual(stripSourceMaps(path.join(root, 'dist'), path.join(root, 'kept')), []);
    assert.equal(existsSync(path.join(root, 'dist/assets/app.js.map')), false);
    assert.equal(existsSync(path.join(root, 'kept/assets/app.js.map')), true);
  } finally { rmSync(root, { recursive: true, force: true }); }
});

test('a bundle that points at a map fails the check', () => {
  const root = fixture({ 'assets/app.js': 'x()\n//# sourceMappingURL=app.js.map\n' });
  try {
    assert.equal(checkNoSourceMaps(path.join(root, 'dist')).length, 1);
  } finally { rmSync(root, { recursive: true, force: true }); }
});

test('a missing output directory fails', () => {
  assert.equal(stripSourceMaps('/nonexistent-dist', '/nonexistent-kept').length, 1);
});
