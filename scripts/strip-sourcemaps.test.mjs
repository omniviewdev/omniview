import assert from 'node:assert/strict';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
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
  const root = fixture({
    'assets/app.js': 'console.log(1)',
    'assets/app.js.map': '{}',
    'index.html': '<html/>',
  });
  try {
    assert.deepEqual(stripSourceMaps(path.join(root, 'dist'), path.join(root, 'kept')), []);
    assert.equal(existsSync(path.join(root, 'dist/assets/app.js.map')), false);
    assert.equal(existsSync(path.join(root, 'kept/assets/app.js.map')), true);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('a bundle that points at a map fails the check', () => {
  const root = fixture({ 'assets/app.js': 'x()\n//# sourceMappingURL=app.js.map\n' });
  try {
    assert.equal(checkNoSourceMaps(path.join(root, 'dist')).length, 1);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

// The workers of @omniviewdev/editors are published with a comment that names their map, and the build copies them as they are.
test('a comment that ends a bundle and names a map is removed; code that writes such a comment is left', () => {
  const emitter = 'write(`//# sourceMappingURL=${url}`);';
  const root = fixture({
    'assets/css.worker.js': `${emitter}\n//# sourceMappingURL=css.worker.js.map`,
    'assets/crlf.js': 'x()\r\n//# sourceMappingURL=crlf.js.map\r\n',
    'assets/app.css': 'a{}\n/*# sourceMappingURL=data:application/json;base64,e30= */\n',
  });
  const read = (name) => readFileSync(path.join(root, 'dist/assets', name), 'utf8');
  try {
    assert.deepEqual(stripSourceMaps(path.join(root, 'dist'), path.join(root, 'kept')), []);
    assert.equal(read('css.worker.js'), `${emitter}\n`);
    assert.equal(read('crlf.js'), 'x()\r\n');
    assert.equal(read('app.css'), 'a{}\n');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('removing a block comment stops at its end: the rules after it and a later comment stay', () => {
  const css = '/*# sourceMappingURL=x */a{color:red}/* keep */';
  const root = fixture({ 'assets/app.css': css });
  try {
    stripSourceMaps(path.join(root, 'dist'), path.join(root, 'kept'));
    assert.equal(readFileSync(path.join(root, 'dist/assets/app.css'), 'utf8'), css);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('a missing output directory fails', () => {
  assert.equal(stripSourceMaps('/nonexistent-dist', '/nonexistent-kept').length, 1);
});
