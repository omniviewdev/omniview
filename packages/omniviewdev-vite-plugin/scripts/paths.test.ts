import assert from 'node:assert/strict';
import { existsSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { authorConfig } from '../src/extensions/project';
import { inNodeModules, samePath, slashed } from '../src/paths';
import { ownModules } from '../src/workspace';

// The inputs are written as Windows writes them, so that this runs on every system.
test('a path is the same however its parts are separated', () => {
  assert.equal(slashed('C:\\a\\ui\\src\\extension.ts'), 'C:/a/ui/src/extension.ts');
  assert.ok(samePath('C:/a/ui/src/extension.ts', 'C:\\a\\ui\\src\\extension.ts'));
  assert.ok(!samePath('C:/a/ui/src/extension.ts', 'C:\\a\\ui\\src\\views.tsx'));
});

test('an installed file is known by either separator', () => {
  assert.ok(inNodeModules('C:/a/ui/node_modules/x/index.d.ts'));
  assert.ok(inNodeModules('C:\\a\\ui\\node_modules\\x\\index.d.ts'));
  assert.ok(!inNodeModules('C:\\a\\ui\\src\\node_modules.ts'));
});

// TypeScript lists the project's files with `/`; the descriptor comes from path.join, with `\` on Windows.
test('the project of src/extension.ts is found when the descriptor is written with backslashes', () => {
  const root = realpathSync(mkdtempSync(path.join(tmpdir(), 'omniview paths ')));
  try {
    mkdirSync(path.join(root, 'src'));
    writeFileSync(path.join(root, 'src/extension.ts'), 'export default {};\n');
    writeFileSync(
      path.join(root, 'tsconfig.json'),
      JSON.stringify({
        compilerOptions: { strict: true, exactOptionalPropertyTypes: true, noEmit: true },
        include: ['src'],
      }),
    );
    const descriptor = path.join(root, 'src/extension.ts').replaceAll('/', '\\');
    const config = authorConfig(root, descriptor, () => undefined);
    assert.deepEqual(config.fileNames.map(slashed), [slashed(path.join(root, 'src/extension.ts'))]);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

// A terminal may name the project's folder in another case than the disk does; Vite names modules as the disk does.
test('a module is the project’s own however its folder was typed', (t) => {
  const base = realpathSync.native(mkdtempSync(path.join(tmpdir(), 'omniview own ')));
  try {
    const root = path.join(base, 'Proj');
    mkdirSync(root);
    const typed = path.join(base, 'PROJ');
    if (!existsSync(typed)) {
      t.skip('this file system tells the cases apart');
      return;
    }

    const own = ownModules(typed);
    // The page's modules are Vite's, named as the disk does; the extension files are named as the folder was typed.
    assert.ok(own(path.join(root, 'src/page.tsx')));
    assert.ok(own(path.join(typed, 'src/extension.ts')));
    assert.ok(!own(path.join(typed, 'node_modules/x/index.js')));
    assert.ok(!own(path.join(root, 'node_modules/x/index.js')));
    assert.ok(!own(path.join(base, 'other.ts')));
    assert.ok(!own('\0virtual:module'));
  } finally {
    rmSync(base, { recursive: true, force: true });
  }
});
